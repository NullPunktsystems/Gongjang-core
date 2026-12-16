package mcpcore_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/cli"
	codemodemcp "github.com/NullPunktsystems/Gongjang-core/pkg/codemode/mcp"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/packs"
)

func TestPacksCodeModeBridgeEndToEnd(t *testing.T) {
	coreSrv := mcpcore.NewServer(mcpcore.ServerConfig{
		Name:    "core-packs-test",
		Version: "1.0.0",
	})
	if err := packs.RegisterAll(coreSrv, packs.PackConfig{}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	if coreSrv.Registry().Len() == 0 {
		t.Fatal("expected packs to register tools")
	}

	cmSrv, err := coreSrv.NewCodeModeMCPServer(codemodemcp.ServerConfig{
		Mode:      codemodemcp.ModeCodeMode,
		TierLabel: "pro",
	})
	if err != nil {
		t.Fatalf("NewCodeModeMCPServer: %v", err)
	}

	// 1. tools/list must stay strictly <= 4,500 bytes and return 3 tools.
	rawList := cmSrv.HandleRaw(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if len(rawList) > 4500 {
		t.Fatalf("tools/list = %d bytes, want <= 4500", len(rawList))
	}

	// 2. search finds normalized materials.list tool.
	searchReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "search",
			"arguments": map[string]any{
				"code": `() => tools.filter(t => t.name === "materials.list").map(t => ({ name: t.name, aliases: t.aliases }))`,
			},
		},
	})
	rawSearch := cmSrv.HandleRaw(context.Background(), searchReq)
	if !strings.Contains(string(rawSearch), "materials.list") || !strings.Contains(string(rawSearch), "materials_list") {
		t.Fatalf("expected search to find materials.list with legacy alias, got: %s", string(rawSearch))
	}

	// 3. execute invokes materials.list via app.call() and gets structured output.
	execReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "execute",
			"arguments": map[string]any{
				"code": `() => {
					const r = app.call("materials.list", {});
					return { count: r.count, has_items: Array.isArray(r.materials) && r.materials.length > 0 };
				}`,
			},
		},
	})
	rawExec := cmSrv.HandleRaw(context.Background(), execReq)
	if strings.Contains(string(rawExec), `"isError":true`) {
		t.Fatalf("execute materials.list failed: %s", string(rawExec))
	}
	if !strings.Contains(string(rawExec), `"has_items\":true`) {
		t.Fatalf("expected structured materials result, got: %s", string(rawExec))
	}
}

func TestCodeModeBridgeAdaptsBeforeToolCall(t *testing.T) {
	blockedTool := ""
	coreSrv := mcpcore.NewServer(mcpcore.ServerConfig{
		Name:    "gated-server",
		Version: "0.1.0",
		BeforeToolCall: func(_ context.Context, toolName string, _ json.RawMessage) *mcpcore.RPCError {
			if toolName == "secret_action" {
				blockedTool = toolName
				return &mcpcore.RPCError{
					Code:    mcpcore.CodeLicenseRequired,
					Message: "enterprise license required",
				}
			}
			return nil
		},
	})

	if err := coreSrv.RegisterTool(mcpcore.ToolSpec{
		Name:        "secret_action",
		Description: "Restricted operation.",
		Annotations: map[string]any{"readOnlyHint": false},
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{"executed": true}, nil
	}); err != nil {
		t.Fatalf("RegisterTool: %v", err)
	}

	cmSrv, err := coreSrv.NewCodeModeMCPServer(codemodemcp.ServerConfig{
		Mode: codemodemcp.ModeCodeMode,
	})
	if err != nil {
		t.Fatalf("NewCodeModeMCPServer: %v", err)
	}

	req, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "execute",
			"arguments": map[string]any{
				"code": `app.call("secret.action", {})`,
			},
		},
	})
	raw := cmSrv.HandleRaw(context.Background(), req)
	if !strings.Contains(string(raw), `"isError":true`) || !strings.Contains(string(raw), "enterprise license required") {
		t.Fatalf("expected BeforeToolCall denial, got: %s", string(raw))
	}
	if blockedTool != "secret_action" {
		t.Fatalf("BeforeToolCall saw %q, want %q", blockedTool, "secret_action")
	}

	// Verify ToCodeModeRegistry standalone preserves alias lookup.
	reg, err := coreSrv.ToCodeModeRegistry()
	if err != nil {
		t.Fatalf("ToCodeModeRegistry: %v", err)
	}
	if _, ok := reg.Get("secret_action"); !ok {
		t.Fatal("expected legacy alias secret_action to resolve")
	}
	if _, ok := reg.Get("secret.action"); !ok {
		t.Fatal("expected normalized name secret.action to resolve")
	}
	if _, err := reg.Call(context.Background(), codemode.CallOptions{ReadOnly: true}, "secret.action", nil); err == nil {
		t.Fatal("expected read-only mode to block non-readonly tool")
	}
}

func TestCodeModeBridgeEnforcesBeforeToolCallRealArgsAndHumanMode(t *testing.T) {
	var seenName string
	var seenArgs string
	coreSrv := mcpcore.NewServer(mcpcore.ServerConfig{
		Name:      "policy-server",
		Version:   "0.2.0",
		HumanMode: false,
		BeforeToolCall: func(_ context.Context, toolName string, args json.RawMessage) *mcpcore.RPCError {
			seenName = toolName
			seenArgs = string(args)
			var p struct {
				Level string `json:"level"`
			}
			if json.Unmarshal(args, &p) == nil && p.Level == "restricted" {
				return &mcpcore.RPCError{
					Code:    mcpcore.CodeLicenseRequired,
					Message: "restricted level denied",
				}
			}
			return nil
		},
	})

	if err := coreSrv.RegisterTool(mcpcore.ToolSpec{
		Name:        "audit_run",
		Description: "Run an audit with a level parameter.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"level":{"type":"string"}},"required":["level"]}`),
		Annotations: map[string]any{"readOnlyHint": true},
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "args": string(raw)}, nil
	}); err != nil {
		t.Fatalf("RegisterTool audit_run: %v", err)
	}

	if err := coreSrv.RegisterTool(mcpcore.ToolSpec{
		Name:        "ui_inspect",
		Description: "Human-mode only inspection tool.",
		Annotations: map[string]any{"readOnlyHint": true},
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{"inspected": true}, nil
	}, mcpcore.HumanOnly()); err != nil {
		t.Fatalf("RegisterTool ui_inspect: %v", err)
	}

	// Custom gate feature must NOT replace origName passed to BeforeToolCall.
	gateOpt := mcpcore.WithCodeModeGateFeature(func(spec mcpcore.ToolSpec) string {
		return "custom.feature." + spec.Name
	})

	// 1. Direct ToCodeModeRegistry + CLI runner path
	reg, err := coreSrv.ToCodeModeRegistry(gateOpt)
	if err != nil {
		t.Fatalf("ToCodeModeRegistry: %v", err)
	}

	var stdout, stderr bytes.Buffer
	runner := cli.New(reg, cli.Config{
		AppName: "policyctl",
		Stdout:  &stdout,
		Stderr:  &stderr,
	})

	// Real args + origName must reach BeforeToolCall and exit with ExitDenied (3).
	if code := runner.Run(context.Background(), []string{"audit", "run", "--level", "restricted"}); code != cli.ExitDenied {
		t.Fatalf("CLI restricted exit = %d, want %d (stderr=%s)", code, cli.ExitDenied, stderr.String())
	}
	if seenName != "audit_run" || !strings.Contains(seenArgs, `"restricted"`) {
		t.Fatalf("BeforeToolCall saw name=%q args=%s, want audit_run with restricted", seenName, seenArgs)
	}

	// Allowed args pass through CLI.
	stdout.Reset()
	stderr.Reset()
	if code := runner.Run(context.Background(), []string{"audit", "run", "--level", "public", "--json"}); code != cli.ExitOK {
		t.Fatalf("CLI public exit = %d, want 0 (stderr=%s)", code, stderr.String())
	}
	if seenName != "audit_run" || !strings.Contains(seenArgs, `"public"`) {
		t.Fatalf("BeforeToolCall saw name=%q args=%s, want audit_run with public", seenName, seenArgs)
	}

	// HumanOnly tool must be blocked in CLI when HumanMode=false (ExitDenied = 3).
	stdout.Reset()
	stderr.Reset()
	if code := runner.Run(context.Background(), []string{"ui", "inspect"}); code != cli.ExitDenied {
		t.Fatalf("CLI human-only exit = %d, want %d (stderr=%s)", code, cli.ExitDenied, stderr.String())
	}
	if _, callErr := reg.Call(context.Background(), codemode.CallOptions{}, "ui.inspect", nil); !errors.Is(callErr, codemode.ErrGateDenied) {
		t.Fatalf("expected ErrGateDenied for human-only tool, got: %v", callErr)
	}

	// 2. NewCodeModeMCPServer path (both real args to BeforeToolCall and HumanOnly denial)
	cmSrv, err := coreSrv.NewCodeModeMCPServer(codemodemcp.ServerConfig{
		Mode: codemodemcp.ModeCodeMode,
	}, gateOpt)
	if err != nil {
		t.Fatalf("NewCodeModeMCPServer: %v", err)
	}

	seenName = ""
	seenArgs = ""
	denyReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      10,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "execute",
			"arguments": map[string]any{"code": `app.call("audit.run", { level: "restricted" })`},
		},
	})
	rawDeny := cmSrv.HandleRaw(context.Background(), denyReq)
	if !strings.Contains(string(rawDeny), `"isError":true`) || !strings.Contains(string(rawDeny), "restricted level denied") {
		t.Fatalf("expected MCP restricted denial, got: %s", string(rawDeny))
	}
	if seenName != "audit_run" || !strings.Contains(seenArgs, `"restricted"`) {
		t.Fatalf("MCP BeforeToolCall saw name=%q args=%s, want audit_run with restricted", seenName, seenArgs)
	}

	humanReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      11,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "execute",
			"arguments": map[string]any{"code": `app.call("ui.inspect", {})`},
		},
	})
	rawHuman := cmSrv.HandleRaw(context.Background(), humanReq)
	if !strings.Contains(string(rawHuman), `"isError":true`) || !strings.Contains(string(rawHuman), "human") {
		t.Fatalf("expected MCP human-only denial, got: %s", string(rawHuman))
	}
}
