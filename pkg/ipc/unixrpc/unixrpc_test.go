package unixrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func shortSocketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "urpc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "s", "ide.sock")
}

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	s := NewServer()
	s.Register("echo", func(_ context.Context, p json.RawMessage) (any, error) {
		var v map[string]any
		if err := json.Unmarshal(p, &v); err != nil {
			return nil, Errorf(CodeInvalidParams, "bad params: %v", err)
		}
		return v, nil
	})
	s.Register("add", func(_ context.Context, p json.RawMessage) (any, error) {
		var v struct{ A, B int }
		if err := json.Unmarshal(p, &v); err != nil {
			return nil, Errorf(CodeInvalidParams, "bad params: %v", err)
		}
		return map[string]int{"sum": v.A + v.B}, nil
	})
	s.Register("fail", func(context.Context, json.RawMessage) (any, error) {
		return nil, errors.New("boom")
	})
	s.Register("rpcfail", func(context.Context, json.RawMessage) (any, error) {
		return nil, fmt.Errorf("wrapped: %w", &RPCError{Code: -32042, Message: "custom"})
	})
	s.Register("panic", func(context.Context, json.RawMessage) (any, error) {
		panic("kaboom")
	})
	s.Register("nil", func(context.Context, json.RawMessage) (any, error) {
		return nil, nil
	})
	s.Register("slow", func(ctx context.Context, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	path := shortSocketPath(t)
	if err := s.Start(path); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	s, path := newTestServer(t)
	if s.SocketPath() != path {
		t.Fatalf("SocketPath = %q, want %q", s.SocketPath(), path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %v", info.Mode())
	}

	var got map[string]any
	if err := CallInto(context.Background(), path, "echo", map[string]any{"x": "y"}, &got); err != nil {
		t.Fatal(err)
	}
	if got["x"] != "y" {
		t.Fatalf("echo = %v", got)
	}

	raw, err := Call(context.Background(), path, "nil", nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{}" {
		t.Fatalf("nil result = %s, want {}", raw)
	}
}

func TestHandlerErrors(t *testing.T) {
	t.Parallel()
	_, path := newTestServer(t)
	tests := []struct {
		method string
		code   int
		substr string
	}{
		{"fail", CodeServerError, "boom"},
		{"rpcfail", -32042, "custom"},
		{"panic", CodeInternalError, "kaboom"},
		{"nope", CodeMethodNotFound, "nope"},
		{"echo", CodeInvalidParams, "bad params"},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			var params any
			if tt.method == "echo" {
				params = []int{1}
			}
			_, err := Call(context.Background(), path, tt.method, params)
			var rpcErr *RPCError
			if !errors.As(err, &rpcErr) {
				t.Fatalf("err = %v, want *RPCError", err)
			}
			if rpcErr.Code != tt.code || !strings.Contains(rpcErr.Message, tt.substr) {
				t.Fatalf("got %d %q, want %d containing %q", rpcErr.Code, rpcErr.Message, tt.code, tt.substr)
			}
		})
	}
}

func rawExchange(t *testing.T, conn net.Conn, r *bufio.Reader, line string) RPCResponse {
	t.Helper()
	if _, err := conn.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
	b, err := r.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var resp RPCResponse
	if err := json.Unmarshal(b, &resp); err != nil {
		t.Fatalf("decode %q: %v", b, err)
	}
	return resp
}

func TestInvalidFramesKeepConnection(t *testing.T) {
	t.Parallel()
	_, path := newTestServer(t)
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)

	if resp := rawExchange(t, conn, r, "{not json"); resp.Error == nil || resp.Error.Code != CodeParseError {
		t.Fatalf("parse error: %+v", resp)
	}
	if resp := rawExchange(t, conn, r, `{"jsonrpc":"2.0","id":1}`); resp.Error == nil || resp.Error.Code != CodeInvalidRequest {
		t.Fatalf("missing method: %+v", resp)
	}
	if resp := rawExchange(t, conn, r, `{"jsonrpc":"1.0","id":2,"method":"nil"}`); resp.Error == nil || resp.Error.Code != CodeInvalidRequest {
		t.Fatalf("bad version: %+v", resp)
	}
	resp := rawExchange(t, conn, r, `{"jsonrpc":"2.0","id":7,"method":"add","params":{"A":2,"B":3}}`)
	if resp.Error != nil {
		t.Fatalf("valid request after errors: %+v", resp.Error)
	}
	if id, _ := resp.ID.(float64); id != 7 {
		t.Fatalf("id = %v, want 7", resp.ID)
	}
}

func TestConcurrentClients(t *testing.T) {
	t.Parallel()
	_, path := newTestServer(t)
	const n = 32
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out struct{ Sum int }
			if err := CallInto(context.Background(), path, "add", map[string]int{"A": i, "B": i}, &out); err != nil {
				errs <- err
				return
			}
			if out.Sum != 2*i {
				errs <- fmt.Errorf("sum(%d) = %d", i, out.Sum)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestCallContextDeadline(t *testing.T) {
	t.Parallel()
	_, path := newTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := Call(ctx, path, "slow", nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
}

func TestCloseShutdown(t *testing.T) {
	t.Parallel()
	s, path := newTestServer(t)

	done := make(chan error, 1)
	go func() {
		_, err := Call(context.Background(), path, "slow", nil)
		done <- err
	}()
	// Give the slow call time to reach the handler.
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		n := len(s.conns)
		s.mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight call not released by Close")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("socket not removed: %v", err)
	}
	if _, err := Call(context.Background(), path, "nil", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("call after close: %v, want ErrUnavailable", err)
	}
	if err := s.Start(path); !errors.Is(err, ErrServerClosed) {
		t.Fatalf("Start after Close: %v", err)
	}
}

func TestStartTwice(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t)
	if err := s.Start(shortSocketPath(t)); err == nil {
		t.Fatal("second Start succeeded")
	}
}

func TestStartRejectsLiveSocket(t *testing.T) {
	t.Parallel()
	_, path := newTestServer(t)
	other := NewServer()
	defer other.Close()
	if err := other.Start(path); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("err = %v, want in-use error", err)
	}
}

func TestStartReplacesStaleSocket(t *testing.T) {
	t.Parallel()
	path := shortSocketPath(t)
	if err := EnsurePrivateSocketDir(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()

	s := NewServer()
	defer s.Close()
	if err := s.Start(path); err != nil {
		t.Fatalf("Start over stale socket: %v", err)
	}
}

func TestStartRejectsUnsafePaths(t *testing.T) {
	t.Parallel()
	path := shortSocketPath(t)
	dir := filepath.Dir(path)
	if err := EnsurePrivateSocketDir(dir); err != nil {
		t.Fatal(err)
	}
	regular := filepath.Join(dir, "regular")
	if err := os.WriteFile(regular, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{regular, link} {
		s := NewServer()
		if err := s.Start(p); err == nil {
			t.Errorf("Start(%q) succeeded", p)
		}
		_ = s.Close()
	}
	if b, _ := os.ReadFile(regular); string(b) != "keep" {
		t.Fatal("regular file clobbered")
	}
}

func TestEnsurePrivateSocketDir(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	loose := filepath.Join(root, "loose")
	if err := os.Mkdir(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePrivateSocketDir(loose); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(loose)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("perm = %o, want 700", info.Mode().Perm())
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(loose, link); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePrivateSocketDir(link); err == nil {
		t.Fatal("symlinked dir accepted")
	}
}

func TestDefaultSocketPath(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	pid := fmt.Sprintf("ide-%d.sock", os.Getpid())
	if got, want := DefaultSocketPath("trace"), filepath.Join("/run/user/1000", "trace", pid); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, bad := range []string{"", ".", "..", "../x", `a\b`} {
		if got := DefaultSocketPath(bad); got != filepath.Join("/run/user/1000", "app", pid) {
			t.Errorf("DefaultSocketPath(%q) = %q", bad, got)
		}
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	want := filepath.Join(os.TempDir(), fmt.Sprintf("aperture-%d", os.Getuid()), pid)
	if got := DefaultSocketPath("aperture"); got != want {
		t.Fatalf("fallback got %q, want %q", got, want)
	}
}

func TestServeConnPipe(t *testing.T) {
	t.Parallel()
	s := NewServer()
	s.Register("ping", func(context.Context, json.RawMessage) (any, error) {
		return map[string]string{"status": "ok"}, nil
	})
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		s.ServeConn(server)
		close(done)
	}()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	resp := rawExchange(t, client, bufio.NewReader(client), `{"jsonrpc":"2.0","id":"a","method":"ping"}`)
	if resp.Error != nil || resp.ID != "a" {
		t.Fatalf("resp = %+v", resp)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ServeConn did not return after Close")
	}
	_ = client.Close()
}

func TestRegisterPanics(t *testing.T) {
	t.Parallel()
	s := NewServer()
	cases := map[string]func(){
		"empty": func() { s.Register("", func(context.Context, json.RawMessage) (any, error) { return nil, nil }) },
		"nil":   func() { s.Register("x", nil) },
	}
	for name, fn := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected panic")
				}
			}()
			fn()
		})
	}
}
