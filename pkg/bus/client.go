package bus

import (
	"bufio"
	"context"
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// EventHandler receives pushed pub/sub events on subscribed topics.
type EventHandler func(topic, fromApp string, payload json.RawMessage)

// RPCHandler handles incoming direct app-to-app RPC calls routed by the core.
type RPCHandler func(ctx context.Context, fromApp string, payload json.RawMessage) (any, error)

// Client is a thread-safe Unix domain socket client for connecting any
// Nullpunkt app (aperture, trace, etc.) to the gongjang core bus.
type Client struct {
	conn    net.Conn
	writeMu sync.Mutex

	mu          sync.RWMutex
	pending     map[string]chan Envelope
	eventSubs   map[string][]EventHandler
	rpcHandlers map[string]RPCHandler
	info        AppInfo

	seq    atomic.Uint64
	closed atomic.Bool
	done   chan struct{}
}

// Connect dials the gongjang core Unix socket and registers info on the bus.
func Connect(ctx context.Context, sockPath string, info AppInfo) (*Client, error) {
	if strings.TrimSpace(sockPath) == "" {
		sockPath = DefaultSocketPath()
	}
	if strings.TrimSpace(info.AppID) == "" {
		return nil, ErrInvalidAppID
	}
	if info.PID == 0 {
		info.PID = os.Getpid()
	}

	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("bus client: dial %q: %w", sockPath, err)
	}

	c := &Client{
		conn:        conn,
		pending:     map[string]chan Envelope{},
		eventSubs:   map[string][]EventHandler{},
		rpcHandlers: map[string]RPCHandler{},
		info:        info,
		done:        make(chan struct{}),
	}
	go c.readLoop()

	rawInfo, err := fastjson.MarshalFast(info)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	resp, err := c.roundTrip(ctx, Envelope{Kind: "register", Payload: rawInfo})
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("bus client: register %q: %w", info.AppID, err)
	}
	if resp.Error != "" {
		_ = c.Close()
		return nil, fmt.Errorf("bus client: register rejected: %s", resp.Error)
	}
	return c, nil
}

// Close closes the connection cleanly and wakes any waiting callers.
func (c *Client) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	err := c.conn.Close()
	<-c.done
	return err
}

// Ping verifies instant round-trip health with the core broker.
func (c *Client) Ping(ctx context.Context) (time.Duration, error) {
	t0 := time.Now()
	resp, err := c.roundTrip(ctx, Envelope{Kind: "ping"})
	if err != nil {
		return 0, err
	}
	if resp.Error != "" {
		return 0, errors.New(resp.Error)
	}
	return time.Since(t0), nil
}

// ListApps returns all apps currently registered on the core bus.
func (c *Client) ListApps(ctx context.Context) ([]AppInfo, error) {
	resp, err := c.roundTrip(ctx, Envelope{Kind: "list_apps"})
	if err != nil {
		return nil, err
	}
	if resp.Error != "" {
		return nil, errors.New(resp.Error)
	}
	apps := []AppInfo{}
	if len(resp.Payload) > 0 {
		if err := fastjson.UnmarshalFast(resp.Payload, &apps); err != nil {
			return nil, fmt.Errorf("bus client: decode apps: %w", err)
		}
	}
	return apps, nil
}

// Subscribe subscribes to topic (or "*" for all topics) and invokes fn on each event.
func (c *Client) Subscribe(ctx context.Context, topic string, fn EventHandler) error {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return errors.New("bus client: topic required")
	}
	c.mu.Lock()
	c.eventSubs[topic] = append(c.eventSubs[topic], fn)
	c.mu.Unlock()

	resp, err := c.roundTrip(ctx, Envelope{Kind: "subscribe", Topic: topic})
	if err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	return nil
}

// Publish emits a fire-and-forget or acknowledged event onto topic.
func (c *Client) Publish(ctx context.Context, topic string, payload any) error {
	raw, err := marshalPayload(payload)
	if err != nil {
		return err
	}
	resp, err := c.roundTrip(ctx, Envelope{
		Kind:    "publish",
		Topic:   topic,
		FromApp: c.info.AppID,
		Payload: raw,
	})
	if err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	return nil
}

// HandleRPC registers a handler invoked when another app calls Method on this app.
func (c *Client) HandleRPC(method string, fn RPCHandler) {
	c.mu.Lock()
	c.rpcHandlers[strings.TrimSpace(method)] = fn
	c.mu.Unlock()
}

// Call invokes a direct RPC method on targetApp routed through the core broker.
func (c *Client) Call(ctx context.Context, targetApp, method string, reqPayload any, out any) error {
	raw, err := marshalPayload(reqPayload)
	if err != nil {
		return err
	}
	resp, err := c.roundTrip(ctx, Envelope{
		Kind:      "rpc_call",
		FromApp:   c.info.AppID,
		TargetApp: strings.TrimSpace(targetApp),
		Method:    strings.TrimSpace(method),
		Payload:   raw,
	})
	if err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	if out != nil && len(resp.Payload) > 0 {
		if err := fastjson.UnmarshalFast(resp.Payload, out); err != nil {
			return fmt.Errorf("bus client: decode rpc result for %s.%s: %w", targetApp, method, err)
		}
	}
	return nil
}

// ShareArtifact stores or updates a content-addressed live artifact in the core
// broker and automatically notifies subscribed peers on TopicArtifactUpdate.
func (c *Client) ShareArtifact(ctx context.Context, id, kind string, payload any) (Artifact, error) {
	raw, err := marshalPayload(payload)
	if err != nil {
		return Artifact{}, err
	}
	artReq, err := fastjson.MarshalFast(Artifact{
		ID:          id,
		Kind:        kind,
		OwnerAppID:  c.info.AppID,
		PayloadJSON: raw,
	})
	if err != nil {
		return Artifact{}, err
	}
	resp, err := c.roundTrip(ctx, Envelope{Kind: "share_artifact", Payload: artReq})
	if err != nil {
		return Artifact{}, err
	}
	if resp.Error != "" {
		return Artifact{}, errors.New(resp.Error)
	}
	var out Artifact
	if err := fastjson.UnmarshalFast(resp.Payload, &out); err != nil {
		return Artifact{}, fmt.Errorf("bus client: decode artifact ack: %w", err)
	}
	return out, nil
}

// GetArtifact retrieves the latest revision of a shared artifact by ID.
func (c *Client) GetArtifact(ctx context.Context, id string) (Artifact, error) {
	req, _ := fastjson.MarshalFast(struct {
		ID string `json:"id"`
	}{ID: id})
	resp, err := c.roundTrip(ctx, Envelope{Kind: "get_artifact", Payload: req})
	if err != nil {
		return Artifact{}, err
	}
	if resp.Error != "" {
		if resp.Error == ErrArtifactNotFound.Error() {
			return Artifact{}, ErrArtifactNotFound
		}
		return Artifact{}, errors.New(resp.Error)
	}
	var out Artifact
	if err := fastjson.UnmarshalFast(resp.Payload, &out); err != nil {
		return Artifact{}, fmt.Errorf("bus client: decode artifact: %w", err)
	}
	return out, nil
}

func (c *Client) roundTrip(ctx context.Context, env Envelope) (Envelope, error) {
	if c.closed.Load() {
		return Envelope{}, ErrNotConnected
	}
	reqID := fmt.Sprintf("r%d", c.seq.Add(1))
	env.ReqID = reqID
	env.SentAtNS = time.Now().UnixNano()

	ch := make(chan Envelope, 1)
	c.mu.Lock()
	c.pending[reqID] = ch
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, reqID)
		c.mu.Unlock()
	}()

	if err := c.sendRaw(env); err != nil {
		return Envelope{}, err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return Envelope{}, ErrNotConnected
		}
		return resp, nil
	case <-ctx.Done():
		return Envelope{}, ctx.Err()
	case <-c.done:
		return Envelope{}, ErrNotConnected
	}
}

func (c *Client) sendRaw(env Envelope) error {
	raw, err := fastjson.MarshalFast(env)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.conn.Write(raw)
	return err
}

func (c *Client) readLoop() {
	defer close(c.done)
	defer func() {
		c.mu.Lock()
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.mu.Unlock()
	}()

	reader := bufio.NewReaderSize(c.conn, 64*1024)
	for {
		line, err := readBoundedLine(reader, MaxMessageBytes)
		if err != nil {
			if errors.Is(err, io.EOF) || c.closed.Load() {
				return
			}
			return
		}
		if len(line) == 0 {
			continue
		}
		var env Envelope
		if err := fastjson.UnmarshalFast(line, &env); err != nil {
			continue
		}

		switch env.Kind {
		case "ack", "error", "rpc_result":
			c.mu.RLock()
			ch := c.pending[env.ReqID]
			c.mu.RUnlock()
			if ch != nil {
				select {
				case ch <- env:
				default:
				}
			}
		case "event":
			c.mu.RLock()
			exact := append([]EventHandler(nil), c.eventSubs[env.Topic]...)
			wild := append([]EventHandler(nil), c.eventSubs["*"]...)
			c.mu.RUnlock()
			for _, fn := range exact {
				if fn != nil {
					fn(env.Topic, env.FromApp, env.Payload)
				}
			}
			for _, fn := range wild {
				if fn != nil {
					fn(env.Topic, env.FromApp, env.Payload)
				}
			}
		case "rpc_call":
			go c.serveIncomingRPC(env)
		}
	}
}

func (c *Client) serveIncomingRPC(env Envelope) {
	c.mu.RLock()
	handler := c.rpcHandlers[env.Method]
	c.mu.RUnlock()

	if handler == nil {
		_ = c.sendRaw(Envelope{
			Kind:  "rpc_result",
			ReqID: env.ReqID,
			Error: fmt.Sprintf("unknown rpc method %q on app %q", env.Method, c.info.AppID),
		})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := handler(ctx, env.FromApp, env.Payload)
	if err != nil {
		_ = c.sendRaw(Envelope{
			Kind:  "rpc_result",
			ReqID: env.ReqID,
			Error: err.Error(),
		})
		return
	}
	raw, err := marshalPayload(res)
	if err != nil {
		_ = c.sendRaw(Envelope{
			Kind:  "rpc_result",
			ReqID: env.ReqID,
			Error: err.Error(),
		})
		return
	}
	_ = c.sendRaw(Envelope{
		Kind:    "rpc_result",
		ReqID:   env.ReqID,
		Payload: raw,
	})
}

func marshalPayload(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	if raw, ok := v.(json.RawMessage); ok {
		return raw, nil
	}
	b, err := fastjson.MarshalFast(v)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}
