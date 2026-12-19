package mcpcore

import (
	"context"
	"encoding/json"
	"testing"
)

func BenchmarkServerDispatchToolCall(b *testing.B) {
	s := NewServer(ServerConfig{Name: "bench-mcp", Version: "1.0.0"})
	if err := s.RegisterTool(ToolSpec{
		Name:        "math_add",
		Description: "Add two numbers",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"a":{"type":"number"},"b":{"type":"number"}},"required":["a","b"]}`),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		var in struct {
			A float64 `json:"a"`
			B float64 `json:"b"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		return map[string]float64{"sum": in.A + in.B}, nil
	}); err != nil {
		b.Fatal(err)
	}

	req := &Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"math_add","arguments":{"a":12.5,"b":29.5}}`),
	}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp := s.Dispatch(ctx, req)
		if resp == nil || resp.Error != nil {
			b.Fatalf("unexpected dispatch error: %+v", resp)
		}
	}
}

func BenchmarkServerDispatchToolsList(b *testing.B) {
	s := NewServer(ServerConfig{Name: "bench-mcp", Version: "1.0.0"})
	for i := range 32 {
		name := "tool_" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		if err := s.RegisterTool(ToolSpec{
			Name:        name,
			Description: "Benchmark tool",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}, func(_ context.Context, _ json.RawMessage) (any, error) {
			return map[string]bool{"ok": true}, nil
		}); err != nil {
			b.Fatal(err)
		}
	}
	req := &Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage("2"),
		Method:  "tools/list",
	}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp := s.Dispatch(ctx, req)
		if resp == nil || resp.Error != nil {
			b.Fatalf("unexpected tools/list error: %+v", resp)
		}
	}
}
