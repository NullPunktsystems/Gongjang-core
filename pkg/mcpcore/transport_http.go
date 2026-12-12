package mcpcore

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// HTTPTransportOptions configures the MCP Streamable HTTP/SSE endpoint.
type HTTPTransportOptions struct {
	// AuthToken, when set, is required as "Authorization: Bearer <token>".
	// Always set it for non-loopback binds.
	AuthToken string
	// AllowedOrigins is an exact Origin allowlist. When empty, only
	// http(s) origins on localhost, 127.0.0.1, and ::1 are accepted.
	AllowedOrigins []string
	MaxEvents      int           // per-session Last-Event-ID replay buffer (default 1024)
	MaxSessions    int           // concurrent sessions (default 256)
	SessionTTL     time.Duration // idle session expiry (default 30m)
}

type sseEvent struct {
	id   uint64
	data []byte
}

type httpSession struct {
	mu       sync.Mutex
	events   []sseEvent
	subs     map[chan sseEvent]struct{}
	done     chan struct{}
	lastUsed time.Time
	closed   bool
}

func (s *httpSession) closeLocked() {
	if !s.closed {
		s.closed = true
		close(s.done)
	}
}

// HTTPHandler implements MCP Streamable HTTP: POST delivers requests, GET
// opens an SSE stream of server notifications with Last-Event-ID replay, and
// DELETE ends a session. Sessions start with an "initialize" POST and are
// identified by the Mcp-Session-Id header.
type HTTPHandler struct {
	srv      *Server
	opts     HTTPTransportOptions
	mu       sync.RWMutex
	sessions map[string]*httpSession
	eventSeq atomic.Uint64
}

// NewHTTPHandler builds the handler and binds srv's notifier so every
// notification is broadcast to all session SSE streams.
func NewHTTPHandler(srv *Server, opts HTTPTransportOptions) *HTTPHandler {
	if opts.MaxEvents <= 0 {
		opts.MaxEvents = 1024
	}
	if opts.MaxSessions <= 0 {
		opts.MaxSessions = 256
	}
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = 30 * time.Minute
	}
	h := &HTTPHandler{srv: srv, opts: opts, sessions: make(map[string]*httpSession)}
	srv.SetNotifier(func(n Notification) {
		raw, err := marshalFrame(n)
		if err != nil {
			return
		}
		h.broadcast(sseEvent{id: h.eventSeq.Add(1), data: raw})
	})
	return h
}

func (h *HTTPHandler) broadcast(ev sseEvent) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, sess := range h.sessions {
		sess.mu.Lock()
		if !sess.closed {
			if len(sess.events) >= h.opts.MaxEvents {
				sess.events = slices.Delete(sess.events, 0, 1)
			}
			sess.events = append(sess.events, ev)
			for ch := range sess.subs {
				select {
				case ch <- ev:
				default: // slow subscriber; it can replay via Last-Event-ID
				}
			}
		}
		sess.mu.Unlock()
	}
}

// SessionCount returns the number of live sessions.
func (h *HTTPHandler) SessionCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.sessions)
}

// Close ends every session, terminating open SSE streams. Call it before
// http.Server.Shutdown, which otherwise waits on streaming requests.
func (h *HTTPHandler) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, sess := range h.sessions {
		sess.mu.Lock()
		sess.closeLocked()
		sess.mu.Unlock()
		delete(h.sessions, id)
	}
}

func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.checkAuth(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.checkOrigin(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodPost:
		h.handlePost(w, r)
	case http.MethodGet:
		h.handleSSE(w, r)
	case http.MethodDelete:
		h.handleDelete(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPHandler) checkAuth(r *http.Request) bool {
	if h.opts.AuthToken == "" {
		return true
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(tok), []byte(h.opts.AuthToken)) == 1
}

func (h *HTTPHandler) checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if len(h.opts.AllowedOrigins) > 0 {
		return slices.Contains(h.opts.AllowedOrigins, origin)
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (h *HTTPHandler) pruneExpiredLocked(now time.Time) {
	for id, sess := range h.sessions {
		sess.mu.Lock()
		expired := len(sess.subs) == 0 && now.Sub(sess.lastUsed) > h.opts.SessionTTL
		if expired {
			sess.closeLocked()
		}
		sess.mu.Unlock()
		if expired {
			delete(h.sessions, id)
		}
	}
}

func writeJSONResponse(w http.ResponseWriter, status int, resp *Response) {
	raw, err := marshalFrame(resp)
	if err != nil {
		http.Error(w, "encode response failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (h *HTTPHandler) handlePost(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxFrameBytes+1))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}
	if len(body) > MaxFrameBytes {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	req, errResp := ParseRequest(body)
	if errResp != nil {
		writeJSONResponse(w, http.StatusBadRequest, errResp)
		return
	}

	sessID := r.Header.Get("Mcp-Session-Id")
	now := time.Now()
	switch {
	case req.Method == "initialize":
		sessID = newSessionID()
		h.mu.Lock()
		h.pruneExpiredLocked(now)
		if len(h.sessions) >= h.opts.MaxSessions {
			h.mu.Unlock()
			http.Error(w, "too many active MCP sessions", http.StatusTooManyRequests)
			return
		}
		h.sessions[sessID] = &httpSession{
			subs:     make(map[chan sseEvent]struct{}),
			done:     make(chan struct{}),
			lastUsed: now,
		}
		h.mu.Unlock()
		w.Header().Set("Mcp-Session-Id", sessID)
	case sessID != "":
		if _, ok := h.touchSession(sessID, now); !ok {
			http.Error(w, "unknown Mcp-Session-Id", http.StatusNotFound)
			return
		}
	}

	resp := h.srv.Dispatch(WithSessionID(r.Context(), sessID), req)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSONResponse(w, http.StatusOK, resp)
}

func (h *HTTPHandler) touchSession(sessID string, now time.Time) (*httpSession, bool) {
	h.mu.RLock()
	sess, ok := h.sessions[sessID]
	h.mu.RUnlock()
	if !ok {
		return nil, false
	}
	sess.mu.Lock()
	if sess.closed {
		sess.mu.Unlock()
		return nil, false
	}
	if len(sess.subs) == 0 && now.Sub(sess.lastUsed) > h.opts.SessionTTL {
		sess.closeLocked()
		sess.mu.Unlock()
		h.mu.Lock()
		if h.sessions[sessID] == sess {
			delete(h.sessions, sessID)
		}
		h.mu.Unlock()
		return nil, false
	}
	sess.lastUsed = now
	sess.mu.Unlock()
	return sess, true
}

func (h *HTTPHandler) handleSSE(w http.ResponseWriter, r *http.Request) {
	sess, ok := h.touchSession(r.Header.Get("Mcp-Session-Id"), time.Now())
	if !ok {
		http.Error(w, "missing or unknown Mcp-Session-Id", http.StatusNotFound)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	var lastID uint64
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		lastID, _ = strconv.ParseUint(raw, 10, 64)
	}

	ch := make(chan sseEvent, 64)
	sess.mu.Lock()
	if sess.closed {
		sess.mu.Unlock()
		http.Error(w, "session closed", http.StatusNotFound)
		return
	}
	sess.lastUsed = time.Now()
	var backlog []sseEvent
	for _, ev := range sess.events {
		if ev.id > lastID {
			backlog = append(backlog, ev)
		}
	}
	sess.subs[ch] = struct{}{}
	sess.mu.Unlock()
	defer func() {
		sess.mu.Lock()
		delete(sess.subs, ch)
		sess.lastUsed = time.Now()
		sess.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	for _, ev := range backlog {
		if writeSSE(w, ev) != nil {
			return
		}
	}
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-sess.done:
			return
		case ev := <-ch:
			if ev.id <= lastID {
				continue
			}
			if writeSSE(w, ev) != nil {
				return
			}
			lastID = ev.id
			flusher.Flush()
		}
	}
}

func writeSSE(w io.Writer, ev sseEvent) error {
	_, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", ev.id, ev.data)
	return err
}

func (h *HTTPHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	sessID := r.Header.Get("Mcp-Session-Id")
	h.mu.Lock()
	sess, ok := h.sessions[sessID]
	if ok {
		delete(h.sessions, sessID)
		sess.mu.Lock()
		sess.closeLocked()
		sess.mu.Unlock()
	}
	h.mu.Unlock()
	if !ok {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func newSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
