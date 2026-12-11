package discordrpc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"time"
)

// Discord Local IPC v1 frame opcodes.
const (
	OpHandshake uint32 = 0
	OpFrame     uint32 = 1
	OpClose     uint32 = 2
	OpPing      uint32 = 3
	OpPong      uint32 = 4
)

// MaxPayloadSize caps incoming and outgoing IPC JSON payloads at 64 KiB
// to guard against corrupt length prefixes or unbounded allocations.
const MaxPayloadSize = 64 * 1024

const ipcHeaderSize = 8

// Sentinel errors returned by the Discord Local IPC transport.
var (
	ErrDiscordUnavailable = errors.New("discord ipc socket unavailable")
	ErrEmptyClientID      = errors.New("discord client id is empty")
	ErrPayloadTooLarge    = errors.New("discord ipc payload exceeds maximum size")
	ErrClosed             = errors.New("discord ipc connection closed")
	ErrHandshakeFailed    = errors.New("discord ipc handshake failed")
)

type handshakePayload struct {
	Version  int    `json:"v"`
	ClientID string `json:"client_id"`
}

type setActivityCommand struct {
	Cmd   string          `json:"cmd"`
	Args  setActivityArgs `json:"args"`
	Nonce string          `json:"nonce"`
}

type setActivityArgs struct {
	PID      int           `json:"pid"`
	Activity *wireActivity `json:"activity"`
}

type wireActivity struct {
	Details    string          `json:"details,omitempty"`
	State      string          `json:"state,omitempty"`
	Timestamps *wireTimestamps `json:"timestamps,omitempty"`
	Assets     *wireAssets     `json:"assets,omitempty"`
	Buttons    []wireButton    `json:"buttons,omitempty"`
}

type wireTimestamps struct {
	Start int64 `json:"start,omitempty"`
	End   int64 `json:"end,omitempty"`
}

type wireAssets struct {
	LargeImage string `json:"large_image,omitempty"`
	LargeText  string `json:"large_text,omitempty"`
	SmallImage string `json:"small_image,omitempty"`
	SmallText  string `json:"small_text,omitempty"`
}

type wireButton struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type ipcEnvelope struct {
	Cmd   string          `json:"cmd"`
	Evt   string          `json:"evt"`
	Nonce string          `json:"nonce"`
	Data  json.RawMessage `json:"data"`
}

type ipcErrorData struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func toWireActivity(act Activity) *wireActivity {
	w := &wireActivity{
		Details: act.Details,
		State:   act.State,
	}
	if act.Timestamps != nil {
		w.Timestamps = &wireTimestamps{
			Start: act.Timestamps.Start,
			End:   act.Timestamps.End,
		}
	}
	if act.Assets != nil {
		w.Assets = &wireAssets{
			LargeImage: act.Assets.LargeImage,
			LargeText:  act.Assets.LargeText,
			SmallImage: act.Assets.SmallImage,
			SmallText:  act.Assets.SmallText,
		}
	}
	if len(act.Buttons) > 0 {
		w.Buttons = make([]wireButton, 0, len(act.Buttons))
		for _, b := range act.Buttons {
			w.Buttons = append(w.Buttons, wireButton{
				Label: b.Label,
				URL:   b.URL,
			})
		}
	}
	return w
}

func writeFrame(w io.Writer, opcode uint32, payload []byte) error {
	if len(payload) > MaxPayloadSize {
		return fmt.Errorf("write frame: %w (%d > %d)", ErrPayloadTooLarge, len(payload), MaxPayloadSize)
	}

	buf := make([]byte, ipcHeaderSize+len(payload))
	binary.LittleEndian.PutUint32(buf[0:4], opcode)
	binary.LittleEndian.PutUint32(buf[4:8], uint32(len(payload)))
	copy(buf[ipcHeaderSize:], payload)

	if _, err := w.Write(buf); err != nil {
		return fmt.Errorf("write frame: %w", err)
	}
	return nil
}

func readFrame(r io.Reader) (uint32, []byte, error) {
	var header [ipcHeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, fmt.Errorf("read frame header: %w", err)
	}

	opcode := binary.LittleEndian.Uint32(header[0:4])
	length := binary.LittleEndian.Uint32(header[4:8])
	if length > MaxPayloadSize {
		return 0, nil, fmt.Errorf("read frame: %w (%d > %d)", ErrPayloadTooLarge, length, MaxPayloadSize)
	}

	payload := make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, fmt.Errorf("read frame payload: %w", err)
		}
	}
	return opcode, payload, nil
}

type ipcClient struct {
	conn      net.Conn
	ioTimeout time.Duration
	nonceSeq  uint64
}

func newIPCClient(conn net.Conn, ioTimeout time.Duration) *ipcClient {
	return &ipcClient{
		conn:      conn,
		ioTimeout: ioTimeout,
	}
}

func (c *ipcClient) nextNonce() string {
	c.nonceSeq++
	return strconv.Itoa(os.Getpid()) + "-" + strconv.FormatUint(c.nonceSeq, 10)
}

func (c *ipcClient) handshake(clientID string) error {
	payload, err := json.Marshal(handshakePayload{
		Version:  1,
		ClientID: clientID,
	})
	if err != nil {
		return fmt.Errorf("marshal handshake: %w", err)
	}

	if err := c.conn.SetDeadline(time.Now().Add(c.ioTimeout)); err != nil {
		return fmt.Errorf("set handshake deadline: %w", err)
	}
	if err := writeFrame(c.conn, OpHandshake, payload); err != nil {
		return fmt.Errorf("send handshake: %w", err)
	}

	op, reply, err := c.readHandlingPings()
	if err != nil {
		return fmt.Errorf("read handshake reply: %w", err)
	}
	if op == OpClose {
		return fmt.Errorf("%w: server closed connection", ErrHandshakeFailed)
	}
	if op != OpFrame {
		return fmt.Errorf("%w: unexpected opcode %d", ErrHandshakeFailed, op)
	}

	var env ipcEnvelope
	if err := json.Unmarshal(reply, &env); err != nil {
		return fmt.Errorf("%w: decode reply: %w", ErrHandshakeFailed, err)
	}
	if env.Evt == "ERROR" {
		var errData ipcErrorData
		_ = json.Unmarshal(env.Data, &errData)
		return fmt.Errorf("%w: %s", ErrHandshakeFailed, errData.Message)
	}
	if env.Evt != "READY" {
		return fmt.Errorf("%w: expected READY event, got %q", ErrHandshakeFailed, env.Evt)
	}
	return nil
}

func (c *ipcClient) setActivity(act *Activity) error {
	var wire *wireActivity
	if act != nil {
		wire = toWireActivity(*act)
	}

	cmd := setActivityCommand{
		Cmd: "SET_ACTIVITY",
		Args: setActivityArgs{
			PID:      os.Getpid(),
			Activity: wire,
		},
		Nonce: c.nextNonce(),
	}
	payload, err := json.Marshal(cmd)
	if err != nil {
		return fmt.Errorf("marshal set_activity: %w", err)
	}

	if err := c.conn.SetDeadline(time.Now().Add(c.ioTimeout)); err != nil {
		return fmt.Errorf("set activity deadline: %w", err)
	}
	if err := writeFrame(c.conn, OpFrame, payload); err != nil {
		return fmt.Errorf("send set_activity: %w", err)
	}

	op, reply, err := c.readHandlingPings()
	if err != nil {
		return fmt.Errorf("read set_activity reply: %w", err)
	}
	if op == OpClose {
		return ErrClosed
	}

	var env ipcEnvelope
	if err := json.Unmarshal(reply, &env); err == nil && env.Evt == "ERROR" {
		var errData ipcErrorData
		_ = json.Unmarshal(env.Data, &errData)
		return fmt.Errorf("discord rejected activity: %s", errData.Message)
	}
	return nil
}

func (c *ipcClient) ping() error {
	if err := c.conn.SetDeadline(time.Now().Add(c.ioTimeout)); err != nil {
		return fmt.Errorf("set ping deadline: %w", err)
	}
	if err := writeFrame(c.conn, OpPing, []byte("{}")); err != nil {
		return fmt.Errorf("send ping: %w", err)
	}
	op, _, err := readFrame(c.conn)
	if err != nil {
		return fmt.Errorf("read pong: %w", err)
	}
	if op == OpClose {
		return ErrClosed
	}
	if op != OpPong && op != OpFrame {
		return fmt.Errorf("unexpected ping reply opcode %d", op)
	}
	return nil
}

func (c *ipcClient) readHandlingPings() (uint32, []byte, error) {
	const maxPings = 4
	for range maxPings {
		op, payload, err := readFrame(c.conn)
		if err != nil {
			return 0, nil, err
		}
		if op == OpPing {
			if err := writeFrame(c.conn, OpPong, payload); err != nil {
				return 0, nil, fmt.Errorf("send pong: %w", err)
			}
			continue
		}
		return op, payload, nil
	}
	return 0, nil, errors.New("exceeded maximum consecutive ping frames")
}

func (c *ipcClient) close() {
	if c.conn == nil {
		return
	}
	_ = c.conn.SetDeadline(time.Now().Add(200 * time.Millisecond))
	_ = writeFrame(c.conn, OpClose, []byte("{}"))
	_ = c.conn.Close()
	c.conn = nil
}
