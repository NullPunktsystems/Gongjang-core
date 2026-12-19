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
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type peerConn struct {
	id      uint64
	conn    net.Conn
	writeMu sync.Mutex
	info    AppInfo
	subs    map[string]struct{}
}

func (p *peerConn) send(env Envelope) error {
	raw, err := fastjson.MarshalFast(env)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_, err = p.conn.Write(raw)
	return err
}

type pendingRPC struct {
	caller *peerConn
	reqID  string
}

// Broker is the in-process Unix domain socket message router hosted by the
// gongjang core launcher binary.
type Broker struct {
	sockPath string
	ln       net.Listener

	mu        sync.RWMutex
	peers     map[uint64]*peerConn
	byAppID   map[string]*peerConn
	artifacts map[string]Artifact
	pending   map[string]pendingRPC

	nextPeerID atomic.Uint64
	nextRPCSeq atomic.Uint64
	closed     atomic.Bool
	wg         sync.WaitGroup
}

// NewBroker creates a Broker bound to sockPath (or DefaultSocketPath if empty).
func NewBroker(sockPath string) *Broker {
	if strings.TrimSpace(sockPath) == "" {
		sockPath = DefaultSocketPath()
	}
	return &Broker{
		sockPath:  sockPath,
		peers:     map[uint64]*peerConn{},
		byAppID:   map[string]*peerConn{},
		artifacts: map[string]Artifact{},
		pending:   map[string]pendingRPC{},
	}
}

// SocketPath returns the broker's Unix socket path.
func (b *Broker) SocketPath() string {
	return b.sockPath
}

// Start binds the local user-owned Unix domain socket (0700 dir, 0600 sock)
// and begins accepting peer app connections until ctx is cancelled or Close is called.
func (b *Broker) Start(ctx context.Context) error {
	dir := filepath.Dir(b.sockPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("bus broker: create socket dir %q: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("bus broker: chmod socket dir %q: %w", dir, err)
	}
	if info, err := os.Lstat(b.sockPath); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("bus broker: refusing to overwrite non-socket file %q", b.sockPath)
		}
		_ = os.Remove(b.sockPath)
	}

	ln, err := net.Listen("unix", b.sockPath)
	if err != nil {
		return fmt.Errorf("bus broker: listen unix %q: %w", b.sockPath, err)
	}
	if err := os.Chmod(b.sockPath, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("bus broker: chmod socket %q: %w", b.sockPath, err)
	}
	b.ln = ln

	b.wg.Add(1)
	go b.acceptLoop()

	go func() {
		<-ctx.Done()
		_ = b.Close()
	}()
	return nil
}

// Close shuts down the listener, closes all peer connections, and removes the socket.
func (b *Broker) Close() error {
	if !b.closed.CompareAndSwap(false, true) {
		return nil
	}
	var closeErr error
	if b.ln != nil {
		closeErr = b.ln.Close()
	}

	b.mu.Lock()
	peers := make([]*peerConn, 0, len(b.peers))
	for _, p := range b.peers {
		peers = append(peers, p)
	}
	b.mu.Unlock()

	for _, p := range peers {
		_ = p.conn.Close()
	}
	b.wg.Wait()
	_ = os.Remove(b.sockPath)
	return closeErr
}

// ConnectedApps returns a sorted snapshot of all registered apps on the bus.
func (b *Broker) ConnectedApps() []AppInfo {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]AppInfo, 0, len(b.byAppID))
	for _, p := range b.byAppID {
		out = append(out, p.info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AppID < out[j].AppID })
	return out
}

func (b *Broker) acceptLoop() {
	defer b.wg.Done()
	for {
		conn, err := b.ln.Accept()
		if err != nil {
			if b.closed.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		peer := &peerConn{
			id:   b.nextPeerID.Add(1),
			conn: conn,
			subs: map[string]struct{}{},
		}
		b.mu.Lock()
		b.peers[peer.id] = peer
		b.mu.Unlock()

		b.wg.Add(1)
		go b.handlePeer(peer)
	}
}

func (b *Broker) handlePeer(p *peerConn) {
	defer b.wg.Done()
	defer b.disconnectPeer(p)

	reader := bufio.NewReaderSize(p.conn, 64*1024)
	for {
		line, err := readBoundedLine(reader, MaxMessageBytes)
		if err != nil {
			if errors.Is(err, io.EOF) || b.closed.Load() {
				return
			}
			return
		}
		if len(line) == 0 {
			continue
		}
		var env Envelope
		if err := fastjson.UnmarshalFast(line, &env); err != nil {
			_ = p.send(Envelope{Kind: "error", Error: "invalid json frame"})
			continue
		}
		b.dispatch(p, env)
	}
}

func (b *Broker) disconnectPeer(p *peerConn) {
	_ = p.conn.Close()

	var offlineInfo AppInfo
	var wasRegistered bool
	var orphaned []pendingRPC

	b.mu.Lock()
	delete(b.peers, p.id)
	if p.info.AppID != "" && b.byAppID[p.info.AppID] == p {
		delete(b.byAppID, p.info.AppID)
		offlineInfo = p.info
		wasRegistered = true
	}
	for fwdID, pend := range b.pending {
		if pend.caller == p {
			delete(b.pending, fwdID)
		} else if wasRegistered && strings.HasPrefix(fwdID, p.info.AppID+":") {
			orphaned = append(orphaned, pend)
			delete(b.pending, fwdID)
		}
	}
	b.mu.Unlock()

	for _, pend := range orphaned {
		_ = pend.caller.send(Envelope{
			Kind:  "rpc_result",
			ReqID: pend.reqID,
			Error: fmt.Sprintf("target app %q disconnected", offlineInfo.AppID),
		})
	}
	if wasRegistered {
		raw, _ := fastjson.MarshalFast(offlineInfo)
		b.broadcast(TopicAppOffline, offlineInfo.AppID, raw, p.id)
	}
}

func (b *Broker) dispatch(p *peerConn, env Envelope) {
	switch env.Kind {
	case "ping":
		_ = p.send(Envelope{Kind: "ack", ReqID: env.ReqID, SentAtNS: time.Now().UnixNano()})

	case "register":
		var info AppInfo
		if err := fastjson.UnmarshalFast(env.Payload, &info); err != nil || strings.TrimSpace(info.AppID) == "" {
			_ = p.send(Envelope{Kind: "error", ReqID: env.ReqID, Error: ErrInvalidAppID.Error()})
			return
		}
		info.AppID = strings.TrimSpace(info.AppID)
		info.ConnectedAt = time.Now().UTC()

		b.mu.Lock()
		p.info = info
		b.byAppID[info.AppID] = p
		b.mu.Unlock()

		ackPayload, _ := fastjson.MarshalFast(info)
		_ = p.send(Envelope{Kind: "ack", ReqID: env.ReqID, Payload: ackPayload})
		b.broadcast(TopicAppOnline, info.AppID, ackPayload, p.id)

	case "list_apps":
		raw, _ := fastjson.MarshalFast(b.ConnectedApps())
		_ = p.send(Envelope{Kind: "ack", ReqID: env.ReqID, Payload: raw})

	case "subscribe":
		topic := strings.TrimSpace(env.Topic)
		if topic == "" {
			_ = p.send(Envelope{Kind: "error", ReqID: env.ReqID, Error: "topic required"})
			return
		}
		b.mu.Lock()
		p.subs[topic] = struct{}{}
		b.mu.Unlock()
		_ = p.send(Envelope{Kind: "ack", ReqID: env.ReqID, Topic: topic})

	case "publish":
		topic := strings.TrimSpace(env.Topic)
		if topic == "" {
			_ = p.send(Envelope{Kind: "error", ReqID: env.ReqID, Error: "topic required"})
			return
		}
		from := p.info.AppID
		if from == "" {
			from = env.FromApp
		}
		b.broadcast(topic, from, env.Payload, p.id)
		if env.ReqID != "" {
			_ = p.send(Envelope{Kind: "ack", ReqID: env.ReqID, Topic: topic})
		}

	case "share_artifact":
		var art Artifact
		if err := fastjson.UnmarshalFast(env.Payload, &art); err != nil || strings.TrimSpace(art.ID) == "" {
			_ = p.send(Envelope{Kind: "error", ReqID: env.ReqID, Error: "artifact id required"})
			return
		}
		art.ID = strings.TrimSpace(art.ID)
		if art.OwnerAppID == "" {
			art.OwnerAppID = p.info.AppID
		}
		art.SHA256 = ComputePayloadDigest(art.PayloadJSON)
		art.UpdatedAt = time.Now().UTC()

		b.mu.Lock()
		prev := b.artifacts[art.ID]
		art.Revision = prev.Revision + 1
		b.artifacts[art.ID] = art
		b.mu.Unlock()

		raw, _ := fastjson.MarshalFast(art)
		_ = p.send(Envelope{Kind: "ack", ReqID: env.ReqID, Payload: raw})
		b.broadcast(TopicArtifactUpdate, art.OwnerAppID, raw, p.id)

	case "get_artifact":
		var req struct {
			ID string `json:"id"`
		}
		if err := fastjson.UnmarshalFast(env.Payload, &req); err != nil || strings.TrimSpace(req.ID) == "" {
			_ = p.send(Envelope{Kind: "error", ReqID: env.ReqID, Error: "artifact id required"})
			return
		}
		b.mu.RLock()
		art, ok := b.artifacts[strings.TrimSpace(req.ID)]
		b.mu.RUnlock()
		if !ok {
			_ = p.send(Envelope{Kind: "error", ReqID: env.ReqID, Error: ErrArtifactNotFound.Error()})
			return
		}
		raw, _ := fastjson.MarshalFast(art)
		_ = p.send(Envelope{Kind: "ack", ReqID: env.ReqID, Payload: raw})

	case "rpc_call":
		targetID := strings.TrimSpace(env.TargetApp)
		b.mu.Lock()
		target, ok := b.byAppID[targetID]
		if !ok {
			b.mu.Unlock()
			_ = p.send(Envelope{Kind: "rpc_result", ReqID: env.ReqID, Error: ErrTargetNotFound.Error()})
			return
		}
		fwdID := fmt.Sprintf("%s:%d", targetID, b.nextRPCSeq.Add(1))
		b.pending[fwdID] = pendingRPC{caller: p, reqID: env.ReqID}
		b.mu.Unlock()

		if err := target.send(Envelope{
			Kind:      "rpc_call",
			ReqID:     fwdID,
			FromApp:   p.info.AppID,
			TargetApp: targetID,
			Method:    env.Method,
			Payload:   env.Payload,
			SentAtNS:  time.Now().UnixNano(),
		}); err != nil {
			b.mu.Lock()
			delete(b.pending, fwdID)
			b.mu.Unlock()
			_ = p.send(Envelope{Kind: "rpc_result", ReqID: env.ReqID, Error: fmt.Sprintf("forward rpc: %v", err)})
		}

	case "rpc_result":
		b.mu.Lock()
		pend, ok := b.pending[env.ReqID]
		if ok {
			delete(b.pending, env.ReqID)
		}
		b.mu.Unlock()
		if !ok {
			return
		}
		_ = pend.caller.send(Envelope{
			Kind:     "rpc_result",
			ReqID:    pend.reqID,
			FromApp:  p.info.AppID,
			Error:    env.Error,
			Payload:  env.Payload,
			SentAtNS: time.Now().UnixNano(),
		})
	}
}

func (b *Broker) broadcast(topic, fromApp string, payload json.RawMessage, excludePeerID uint64) {
	b.mu.RLock()
	targets := make([]*peerConn, 0, len(b.peers))
	for _, peer := range b.peers {
		if peer.id == excludePeerID {
			continue
		}
		if _, matchExact := peer.subs[topic]; matchExact {
			targets = append(targets, peer)
			continue
		}
		if _, matchAll := peer.subs["*"]; matchAll {
			targets = append(targets, peer)
		}
	}
	b.mu.RUnlock()

	env := Envelope{
		Kind:     "event",
		Topic:    topic,
		FromApp:  fromApp,
		Payload:  payload,
		SentAtNS: time.Now().UnixNano(),
	}
	for _, t := range targets {
		_ = t.send(env)
	}
}

func readBoundedLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var out []byte
	for {
		frag, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		if len(out)+len(frag) > maxBytes {
			return nil, fmt.Errorf("bus: frame exceeds %d bytes", maxBytes)
		}
		out = append(out, frag...)
		if !isPrefix {
			return out, nil
		}
	}
}
