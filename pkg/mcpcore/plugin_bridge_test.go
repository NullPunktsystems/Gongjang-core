package mcpcore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/userplugin"
)

func TestPluginToolBridge_RegisterAndDispatch(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	pDir := filepath.Join(root, "calc-plugin")
	if err := os.MkdirAll(pDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	script := "hook calc_check:\n  compute_metric margin 42\n  log ok\n"
	if err := os.WriteFile(filepath.Join(pDir, "hook.npscript"), []byte(script), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	manifestJSON := `{
		"schema_version": 1,
		"id": "calc-plugin",
		"name": "Calc Plugin",
		"version": "1.0.0",
		"apps": ["aperture"],
		"runtime": "script",
		"entrypoint": "hook.npscript",
		"permissions": ["register_commands", "register_mcp_tool"],
		"commands": [{"id": "calc_check", "title": "Calc Check", "hook": "calc_check"}],
		"mcp_tools": [{"name": "plugin_calc_check", "description": "Run calc check", "hook": "calc_check"}]
	}`
	if err := os.WriteFile(filepath.Join(pDir, "plugin.json"), []byte(manifestJSON), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	mgr := userplugin.NewManager(userplugin.ManagerConfig{
		AppID:     "aperture",
		Roots:     []string{root},
		StateFile: "-",
	})
	if err := mgr.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}

	bridge, err := NewPluginToolBridge("test-mcp", "1.0.0", mgr, func(srv *Server, m *userplugin.Manager) error {
		return srv.RegisterTool(ToolSpec{
			Name:        "plugins_list_stub",
			Description: "List plugins",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}, func(ctx context.Context, raw json.RawMessage) (any, error) {
			return map[string]any{"count": len(m.List())}, nil
		})
	})
	if err != nil {
		t.Fatalf("NewPluginToolBridge: %v", err)
	}

	if !bridge.HasTool("plugins_list_stub") || !bridge.HasTool("plugin_calc_check") {
		t.Fatalf("expected both pack tool and plugin MCP tool, got specs=%+v", bridge.Specs())
	}

	res, err := bridge.CallMap(context.Background(), "plugin_calc_check", map[string]any{"x": 1})
	if err != nil {
		t.Fatalf("CallMap plugin_calc_check failed: %v", err)
	}
	hr, ok := res.(*userplugin.HookResult)
	if !ok || !hr.OK || hr.Metrics["margin"] != 42 {
		t.Fatalf("unexpected HookResult: %+v", res)
	}

	// Disabling plugin and calling Refresh removes its contributed MCP tool.
	if err := mgr.Disable("calc-plugin"); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	if err := bridge.Refresh(); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if bridge.HasTool("plugin_calc_check") {
		t.Fatalf("disabled plugin tool should not remain registered after Refresh")
	}
}
