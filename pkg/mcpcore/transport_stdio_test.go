package mcpcore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStdioTransportRoundTrip(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{Name: "stdio-test"})
	if err := s.RegisterTool(ToolSpec{Name: "work"}, func(ctx context.Context, _ json.RawMessage) (any, error) {
		ReportProgress(ctx, 1, 2, "half")
		return map[string]string{"status": "ok"}, nil
	}); err != nil {
		t.Fatal(err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	tr := NewStdioTransport(inR, outW)
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- tr.Serve(context.Background(), s)
		_ = outW.Close()
	}()

	frames := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		``,
		`   `,
		`{garbage`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"work","_meta":{"progressToken":7}}}`,
		`{"jsonrpc":"2.0","id":"three","method":"ping"}`,
	}
	go func() {
		for _, f := range frames {
			if _, err := io.WriteString(inW, f+"\n"); err != nil {
				return
			}
		}
		_ = inW.Close()
	}()

	ids := map[string]bool{}
	var parseErrors, progress int
	sc := bufio.NewScanner(outR)
	for sc.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Error  *RPCError       `json:"error"`
			Params map[string]any  `json:"params"`
		}
		if err := json.Unmarshal(sc.Bytes(), &msg); err != nil {
			t.Fatalf("bad output frame %q: %v", sc.Text(), err)
		}
		switch {
		case msg.Method == "notifications/progress":
			progress++
			if msg.Params["progressToken"] != 7.0 {
				t.Errorf("progress token = %v", msg.Params["progressToken"])
			}
		case msg.Error != nil && msg.Error.Code == CodeParseError:
			parseErrors++
		case msg.Error != nil:
			t.Errorf("unexpected error frame: %s", sc.Text())
		default:
			ids[string(msg.ID)] = true
		}
	}
	if err := <-serveErr; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	for _, id := range []string{"1", "2", `"three"`} {
		if !ids[id] {
			t.Errorf("missing response for id %s (got %v)", id, ids)
		}
	}
	if parseErrors != 1 || progress != 1 {
		t.Fatalf("parseErrors=%d progress=%d", parseErrors, progress)
	}
	if !s.Initialized() {
		t.Fatal("initialized notification not processed")
	}
}

func TestStdioTransportContextCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tr := NewStdioTransport(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), io.Discard)
	if err := tr.Serve(ctx, NewServer(ServerConfig{})); !errors.Is(err, context.Canceled) {
		t.Fatalf("Serve = %v, want context.Canceled", err)
	}
}

func TestStdioTransportOversizedFrame(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("x", MaxFrameBytes+1)
	tr := NewStdioTransport(strings.NewReader(big+"\n"), io.Discard)
	if err := tr.Serve(context.Background(), NewServer(ServerConfig{})); !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("Serve = %v, want ErrTooLong", err)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestStdioTransportWriteError(t *testing.T) {
	t.Parallel()
	tr := NewStdioTransport(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), failingWriter{})
	if err := tr.Serve(context.Background(), NewServer(ServerConfig{})); err == nil || !strings.Contains(err.Error(), "broken pipe") {
		t.Fatalf("Serve = %v, want write error", err)
	}
}

func TestStdioTransportConcurrencyLimit(t *testing.T) {
	t.Parallel()
	s := NewServer(ServerConfig{})
	var active, peak atomic.Int32
	gate := make(chan struct{})
	if err := s.RegisterTool(ToolSpec{Name: "slow"}, func(context.Context, json.RawMessage) (any, error) {
		n := active.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		<-gate
		active.Add(-1)
		return "ok", nil
	}); err != nil {
		t.Fatal(err)
	}
	var in strings.Builder
	for range 6 {
		in.WriteString(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slow"}}` + "\n")
	}
	tr := NewStdioTransport(strings.NewReader(in.String()), io.Discard)
	tr.MaxConcurrent = 2
	done := make(chan error, 1)
	go func() { done <- tr.Serve(context.Background(), s) }()
	time.Sleep(50 * time.Millisecond)
	close(gate)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve hung")
	}
	if p := peak.Load(); p > 2 || p < 1 {
		t.Fatalf("peak concurrency = %d, want 1..2", p)
	}
}
