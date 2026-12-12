package mcpcore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ipc/unixrpc"
)

func startIDE(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mcpipc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "ide.sock")

	srv := unixrpc.NewServer()
	srv.Register("ide.human_interact", func(_ context.Context, p json.RawMessage) (any, error) {
		var m map[string]any
		if err := json.Unmarshal(p, &m); err != nil {
			return nil, err
		}
		return map[string]any{"echo": m, "clicked": true}, nil
	})
	srv.Register("ide.fail", func(context.Context, json.RawMessage) (any, error) {
		return nil, &unixrpc.RPCError{Code: CodeInvalidParams, Message: "bad coords"}
	})
	srv.Register("ide.scalar", func(context.Context, json.RawMessage) (any, error) { return 5, nil })
	srv.Register("ide.slow", func(ctx context.Context, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if err := srv.Start(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return path
}

func TestIPCClientCall(t *testing.T) {
	t.Parallel()
	path := startIDE(t)
	c := &IPCClient{SocketPath: path, AppName: "Test IDE"}
	ctx := context.Background()

	out, err := c.Call(ctx, "ide.human_interact", map[string]any{"x": 3})
	if err != nil {
		t.Fatal(err)
	}
	if echo, _ := out["echo"].(map[string]any); echo["x"] != 3.0 || out["clicked"] != true {
		t.Fatalf("out = %v", out)
	}
	if out, err := c.Call(ctx, "ide.scalar", nil); err != nil || out["result"] != 5.0 {
		t.Fatalf("scalar = %v, %v", out, err)
	}

	_, err = c.Call(ctx, "ide.fail", nil)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != CodeInvalidParams || rpcErr.Message != "bad coords" {
		t.Fatalf("remote error = %v", err)
	}
	if _, err := c.Call(ctx, "ide.unknown", nil); !errors.As(err, &rpcErr) || rpcErr.Code != CodeMethodNotFound {
		t.Fatalf("unknown method = %v", err)
	}

	discovered := &IPCClient{Discover: func() (string, error) { return path, nil }}
	if _, err := discovered.Call(ctx, "ide.scalar", nil); err != nil {
		t.Fatalf("Discover path: %v", err)
	}
}

func TestIPCClientUnavailable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := map[string]*IPCClient{
		"missing socket":  {SocketPath: filepath.Join(t.TempDir(), "none.sock")},
		"no socket":       {},
		"discover failed": {Discover: func() (string, error) { return "", errors.New("no IDE running") }},
	}
	for name, c := range cases {
		_, err := c.Call(ctx, "ide.ping", nil)
		var de *DomainError
		if !errors.As(err, &de) || de.Code != ErrBackendUnavailable {
			t.Errorf("%s: err = %v, want BACKEND_UNAVAILABLE", name, err)
		}
	}
}

func TestIPCClientTimeouts(t *testing.T) {
	t.Parallel()
	path := startIDE(t)
	c := &IPCClient{SocketPath: path, Timeout: time.Hour, MethodTimeouts: map[string]time.Duration{"ide.slow": 50 * time.Millisecond}}
	start := time.Now()
	_, err := c.Call(context.Background(), "ide.slow", nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("per-method timeout ignored")
	}
	if got := (&IPCClient{}).timeout("x"); got != DefaultIPCTimeout {
		t.Fatalf("default timeout = %v", got)
	}
}

func TestIPCClientForwardTool(t *testing.T) {
	t.Parallel()
	path := startIDE(t)
	c := &IPCClient{AppName: "Test IDE"}
	ctx := context.Background()

	res := c.ForwardTool(ctx, "ide.human_interact", map[string]any{
		"action": "click", HumanModeArg: true, SocketPathArg: path,
	})
	if res.IsError {
		t.Fatalf("ForwardTool error: %+v", res)
	}
	var out map[string]any
	payload(t, *res, &out)
	echo, _ := out["echo"].(map[string]any)
	if echo["action"] != "click" || echo[HumanModeArg] != nil || echo[SocketPathArg] != nil {
		t.Fatalf("forwarded params = %v", echo)
	}
	if out["attached"] != true || out[HumanModeArg] != true || out[SocketPathArg] != path {
		t.Fatalf("annotations = %v", out)
	}

	res = c.ForwardTool(ctx, "ide.fail", map[string]any{SocketPathArg: path})
	var body struct {
		Error DomainError `json:"error"`
	}
	payload(t, *res, &body)
	if !res.IsError || body.Error.Code != ErrInvalidParameter || body.Error.Details["rpc_code"] != float64(CodeInvalidParams) {
		t.Fatalf("remote error result = %+v", body)
	}
	if !strings.Contains(body.Error.Remediation, "Test IDE") {
		t.Fatalf("remediation = %q", body.Error.Remediation)
	}

	res = c.ForwardTool(ctx, "ide.human_interact", map[string]any{})
	if code := errorCode(t, *res); code != ErrBackendUnavailable {
		t.Fatalf("unconfigured socket code = %s", code)
	}
}

func TestIPCClientToolHandlerWithServer(t *testing.T) {
	t.Parallel()
	path := startIDE(t)
	c := &IPCClient{SocketPath: path}
	s := NewServer(ServerConfig{HumanMode: true})
	if err := s.RegisterTool(ToolSpec{Name: "ide_human_interact"}, c.ToolHandler("ide.human_interact"), HumanOnly()); err != nil {
		t.Fatal(err)
	}
	res := callTool(t, s, "ide_human_interact", map[string]any{"key": "Escape"})
	var out map[string]any
	payload(t, res, &out)
	if res.IsError || out["attached"] != true {
		t.Fatalf("tool result = %+v", res)
	}
	if code := errorCode(t, callTool(t, s, "ide_human_interact", []int{1})); code != ErrInvalidParameter {
		t.Fatalf("non-object args code = %s", code)
	}
}
