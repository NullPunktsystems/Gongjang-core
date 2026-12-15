package mcpcore_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
)

func TestServerBeforeToolCallGate(t *testing.T) {
	blocked := true
	srv := mcpcore.NewServer(mcpcore.ServerConfig{
		Name:    "test-mcp",
		Version: "1.0.0",
		BeforeToolCall: func(_ context.Context, toolName string, _ json.RawMessage) *mcpcore.RPCError {
			if blocked {
				return &mcpcore.RPCError{Code: mcpcore.CodeLicenseRequired, Message: "license required for " + toolName}
			}
			return nil
		},
	})
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        "ping_tool",
		Description: "test",
		Annotations: map[string]any{"risk": "read"},
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{"ok": true}, nil
	}); err != nil {
		t.Fatal(err)
	}

	req := &mcpcore.Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"ping_tool","arguments":{}}`),
	}
	resp := srv.HandleRequest(context.Background(), req)
	if resp == nil || resp.Error == nil || resp.Error.Code != mcpcore.CodeLicenseRequired {
		t.Fatalf("expected CodeLicenseRequired, got %+v", resp)
	}

	blocked = false
	resp2 := srv.HandleRequest(context.Background(), req)
	if resp2 == nil || resp2.Error != nil {
		t.Fatalf("expected success after unblocking, got %+v", resp2)
	}
}

func TestServerValidateInputSchemaAndProgressURI(t *testing.T) {
	srv := mcpcore.NewServer(mcpcore.ServerConfig{
		Name:                "test-mcp",
		Version:             "1.0.0",
		ProgressURIPrefix:   "app://runs/",
		ValidateInputSchema: true,
	})
	inputSchema := json.RawMessage(`{
		"type":"object",
		"required":["mode"],
		"properties":{
			"mode":{"type":"string","enum":["fast","full"]},
			"count":{"type":"number","minimum":1,"maximum":10}
		}
	}`)
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        "compute_job",
		Description: "compute",
		InputSchema: inputSchema,
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{"done": true}, nil
	}, mcpcore.Async()); err != nil {
		t.Fatal(err)
	}

	// Missing required field -> DomainError IsError=true.
	resp := srv.HandleRequest(context.Background(), &mcpcore.Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`2`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"compute_job","arguments":{}}`),
	})
	res, ok := resp.Result.(*mcpcore.CallToolResult)
	if !ok || !res.IsError {
		t.Fatalf("expected validation domain error, got %+v", resp)
	}

	// Invalid enum via schema.ValidateAgainstSchema.
	if err := schema.ValidateAgainstSchema(inputSchema, json.RawMessage(`{"mode":"bad"}`)); err == nil {
		t.Fatal("expected enum validation error")
	}
	if err := schema.ValidateAgainstSchema(inputSchema, json.RawMessage(`{"mode":"fast","count":25}`)); err == nil {
		t.Fatal("expected maximum bound error")
	}
	if err := schema.ValidateAgainstSchema(inputSchema, json.RawMessage(`{"mode":"fast","count":5}`)); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}

	// Async call includes progress_uri.
	respAsync := srv.HandleRequest(context.Background(), &mcpcore.Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`3`),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"compute_job","arguments":{"mode":"fast","execution":{"mode":"async"}}}`),
	})
	resAsync, ok := respAsync.Result.(*mcpcore.CallToolResult)
	if !ok || resAsync.IsError || len(resAsync.Content) == 0 {
		t.Fatalf("expected async result, got %+v", respAsync)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(resAsync.Content[0].Text), &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["progress_uri"].(string); !ok {
		t.Fatalf("expected progress_uri in async payload, got %+v", payload)
	}
	srv.Shutdown()
}
