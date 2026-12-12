package unixrpc

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type benchEchoPayload struct {
	Msg string `json:"msg"`
}

// BenchmarkUnixRPCRoundTrip measures end-to-end NDJSON JSON-RPC 2.0 round-trip
// latency and allocations over a live Unix domain socket using CallInto.
func BenchmarkUnixRPCRoundTrip(b *testing.B) {
	dir, err := os.MkdirTemp("", "urpc-bench")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = os.RemoveAll(dir) })

	s := NewServer()
	s.Register("echo", func(_ context.Context, p json.RawMessage) (any, error) {
		var v benchEchoPayload
		if err := json.Unmarshal(p, &v); err != nil {
			return nil, Errorf(CodeInvalidParams, "bad params: %v", err)
		}
		return v, nil
	})

	sockPath := filepath.Join(dir, "s", "ide.sock")
	if err := s.Start(sockPath); err != nil {
		b.Fatalf("Start: %v", err)
	}
	b.Cleanup(func() { _ = s.Close() })

	ctx := context.Background()
	req := benchEchoPayload{Msg: "ping"}
	var resp benchEchoPayload

	// Warm up before timing.
	if err := CallInto(ctx, sockPath, "echo", req, &resp); err != nil {
		b.Fatalf("warmup CallInto: %v", err)
	}
	if resp.Msg != req.Msg {
		b.Fatalf("warmup echo = %q, want %q", resp.Msg, req.Msg)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp.Msg = ""
		if err := CallInto(ctx, sockPath, "echo", req, &resp); err != nil {
			b.Fatalf("CallInto: %v", err)
		}
		if resp.Msg != req.Msg {
			b.Fatalf("echo = %q, want %q", resp.Msg, req.Msg)
		}
	}
}
