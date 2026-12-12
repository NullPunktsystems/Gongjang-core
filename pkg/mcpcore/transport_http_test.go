package mcpcore

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type httpFixture struct {
	t   *testing.T
	srv *Server
	h   *HTTPHandler
	ts  *httptest.Server
}

func newHTTPFixture(t *testing.T, opts HTTPTransportOptions) *httpFixture {
	t.Helper()
	s := NewServer(ServerConfig{Name: "http-test"})
	if err := s.RegisterTool(ToolSpec{Name: "work"}, func(ctx context.Context, _ json.RawMessage) (any, error) {
		ReportProgress(ctx, 1, 1, "done")
		return map[string]string{"status": "ok"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	h := NewHTTPHandler(s, opts)
	ts := httptest.NewServer(h)
	t.Cleanup(func() {
		h.Close()
		ts.Close()
	})
	return &httpFixture{t: t, srv: s, h: h, ts: ts}
}

func (f *httpFixture) do(method, body string, hdr map[string]string) (*http.Response, []byte) {
	f.t.Helper()
	req, err := http.NewRequest(method, f.ts.URL, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := f.ts.Client().Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func (f *httpFixture) initialize(hdr map[string]string) string {
	f.t.Helper()
	resp, body := f.do(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, hdr)
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("initialize status %d: %s", resp.StatusCode, body)
	}
	id := resp.Header.Get("Mcp-Session-Id")
	if len(id) != 32 {
		f.t.Fatalf("session id = %q", id)
	}
	return id
}

func TestHTTPTransportAuthAndOrigin(t *testing.T) {
	t.Parallel()
	f := newHTTPFixture(t, HTTPTransportOptions{AuthToken: "secret"})
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	auth := "Bearer secret"

	tests := []struct {
		name string
		hdr  map[string]string
		want int
	}{
		{"no auth", nil, http.StatusUnauthorized},
		{"wrong token", map[string]string{"Authorization": "Bearer nope"}, http.StatusUnauthorized},
		{"basic scheme", map[string]string{"Authorization": "Basic secret"}, http.StatusUnauthorized},
		{"ok", map[string]string{"Authorization": auth}, http.StatusOK},
		{"localhost origin", map[string]string{"Authorization": auth, "Origin": "http://localhost:5173"}, http.StatusOK},
		{"ipv6 origin", map[string]string{"Authorization": auth, "Origin": "http://[::1]:8080"}, http.StatusOK},
		{"evil origin", map[string]string{"Authorization": auth, "Origin": "https://evil.example"}, http.StatusForbidden},
		{"origin with path", map[string]string{"Authorization": auth, "Origin": "http://localhost/x"}, http.StatusForbidden},
		{"file origin", map[string]string{"Authorization": auth, "Origin": "file://localhost"}, http.StatusForbidden},
	}
	for _, tt := range tests {
		resp, body := f.do(http.MethodPost, ping, tt.hdr)
		if resp.StatusCode != tt.want {
			t.Errorf("%s: status %d (%s), want %d", tt.name, resp.StatusCode, body, tt.want)
		}
	}

	allow := newHTTPFixture(t, HTTPTransportOptions{AllowedOrigins: []string{"https://app.example"}})
	if resp, _ := allow.do(http.MethodPost, ping, map[string]string{"Origin": "https://app.example"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("allowlisted origin status %d", resp.StatusCode)
	}
	if resp, _ := allow.do(http.MethodPost, ping, map[string]string{"Origin": "http://localhost"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-allowlisted localhost status %d", resp.StatusCode)
	}
}

func TestHTTPTransportRequests(t *testing.T) {
	t.Parallel()
	f := newHTTPFixture(t, HTTPTransportOptions{})
	sess := f.initialize(nil)
	hdr := map[string]string{"Mcp-Session-Id": sess}

	resp, body := f.do(http.MethodPost, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"work"}}`, hdr)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("tools/call status %d: %s", resp.StatusCode, body)
	}
	w := decodeWire(t, body)
	var res CallToolResult
	if err := json.Unmarshal(w.Result, &res); err != nil || res.IsError {
		t.Fatalf("tools/call result = %s", body)
	}

	if resp, _ := f.do(http.MethodPost, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, hdr); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("notification status %d", resp.StatusCode)
	}
	if !f.srv.Initialized() {
		t.Fatal("notification not dispatched")
	}

	resp, body = f.do(http.MethodPost, `{nope`, nil)
	if resp.StatusCode != http.StatusBadRequest || decodeWire(t, body).Error.Code != CodeParseError {
		t.Fatalf("parse error: %d %s", resp.StatusCode, body)
	}
	if resp, _ := f.do(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Mcp-Session-Id": "bogus"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown session status %d", resp.StatusCode)
	}
	if resp, _ := f.do(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("sessionless request status %d", resp.StatusCode)
	}
	if resp, _ := f.do(http.MethodPut, ``, nil); resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") == "" {
		t.Fatalf("PUT status %d", resp.StatusCode)
	}

	if resp, _ := f.do(http.MethodDelete, ``, hdr); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE status %d", resp.StatusCode)
	}
	if resp, _ := f.do(http.MethodDelete, ``, hdr); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("second DELETE status %d", resp.StatusCode)
	}
	if resp, _ := f.do(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, hdr); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted session still accepted: %d", resp.StatusCode)
	}
	if resp, _ := f.do(http.MethodGet, ``, hdr); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("SSE on deleted session: %d", resp.StatusCode)
	}
}

func TestHTTPTransportBodyLimit(t *testing.T) {
	t.Parallel()
	f := newHTTPFixture(t, HTTPTransportOptions{})
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":"` + strings.Repeat("x", MaxFrameBytes) + `"}`
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(big)))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status %d", rec.Code)
	}
}

func TestHTTPTransportMaxSessions(t *testing.T) {
	t.Parallel()
	f := newHTTPFixture(t, HTTPTransportOptions{MaxSessions: 2})
	f.initialize(nil)
	f.initialize(nil)
	resp, _ := f.do(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, nil)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third session status %d", resp.StatusCode)
	}
	if f.h.SessionCount() != 2 {
		t.Fatalf("SessionCount = %d", f.h.SessionCount())
	}
}

func TestHTTPTransportSessionExpiry(t *testing.T) {
	t.Parallel()
	f := newHTTPFixture(t, HTTPTransportOptions{MaxSessions: 1, SessionTTL: time.Millisecond})
	old := f.initialize(nil)
	time.Sleep(10 * time.Millisecond)
	f.initialize(nil) // prunes the idle session instead of returning 429
	if resp, _ := f.do(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Mcp-Session-Id": old}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expired session status %d", resp.StatusCode)
	}
}

type sseStream struct {
	resp   *http.Response
	events chan string
	cancel context.CancelFunc
}

func openSSE(t *testing.T, f *httpFixture, sess, lastID string) *sseStream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, f.ts.URL, nil)
	req.Header.Set("Mcp-Session-Id", sess)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := f.ts.Client().Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		cancel()
		t.Fatalf("SSE status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	st := &sseStream{resp: resp, events: make(chan string, 16), cancel: cancel}
	go func() {
		defer close(st.events)
		r := bufio.NewReader(resp.Body)
		var id string
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\n")
			switch {
			case strings.HasPrefix(line, "id: "):
				id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "data: "):
				st.events <- id + " " + strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = resp.Body.Close()
	})
	return st
}

func (st *sseStream) next(t *testing.T) string {
	t.Helper()
	select {
	case ev, ok := <-st.events:
		if !ok {
			t.Fatal("SSE stream closed")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SSE event")
	}
	return ""
}

func TestHTTPTransportSSE(t *testing.T) {
	t.Parallel()
	f := newHTTPFixture(t, HTTPTransportOptions{})
	sess := f.initialize(nil)
	stream := openSSE(t, f, sess, "")

	f.do(http.MethodPost, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"work","_meta":{"progressToken":"p1"}}}`,
		map[string]string{"Mcp-Session-Id": sess})
	ev := stream.next(t)
	if !strings.HasPrefix(ev, "1 ") || !strings.Contains(ev, `"method":"notifications/progress"`) || !strings.Contains(ev, `"progressToken":"p1"`) {
		t.Fatalf("event = %q", ev)
	}

	// Reconnecting with Last-Event-ID 0 replays the buffered event.
	replay := openSSE(t, f, sess, "0")
	if ev := replay.next(t); !strings.HasPrefix(ev, "1 ") {
		t.Fatalf("replay = %q", ev)
	}

	// Deleting the session ends open streams.
	f.do(http.MethodDelete, ``, map[string]string{"Mcp-Session-Id": sess})
	select {
	case _, ok := <-stream.events:
		if ok {
			t.Fatal("unexpected event after delete")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream not closed after DELETE")
	}

	if resp, _ := f.do(http.MethodGet, ``, map[string]string{"Mcp-Session-Id": "nope"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("SSE unknown session status %d", resp.StatusCode)
	}
}

func TestHTTPTransportReplayBufferBounded(t *testing.T) {
	t.Parallel()
	f := newHTTPFixture(t, HTTPTransportOptions{MaxEvents: 2})
	sess := f.initialize(nil)
	for range 3 {
		f.srv.Notify("notifications/message", map[string]string{"level": "info"})
	}
	stream := openSSE(t, f, sess, "0")
	first, second := stream.next(t), stream.next(t)
	if !strings.HasPrefix(first, "2 ") || !strings.HasPrefix(second, "3 ") {
		t.Fatalf("replayed %q, %q; want events 2 and 3", first, second)
	}
}

func decodeWire(t *testing.T, body []byte) wireResp {
	t.Helper()
	var w wireResp
	if err := json.Unmarshal(body, &w); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return w
}
