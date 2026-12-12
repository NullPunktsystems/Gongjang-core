package packs

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/userplugin"
)

// RegisterPlugins registers the 7 shared User Plugin Platform MCP tools onto srv:
// plugins_list, plugins_inspect, plugins_enable, plugins_disable, plugins_reload,
// plugins_run_command, and plugins_scaffold.
func RegisterPlugins(srv *mcpcore.Server, cfg PackConfig) error {
	mgr := cfg.PluginManager
	requireMgr := func() (*userplugin.Manager, error) {
		if mgr == nil {
			return nil, schema.BackendUnavailable("userplugin.Manager not configured on MCP server")
		}
		return mgr, nil
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "plugins_list"),
		Description: "List all discovered user plugins, their runtime mode, enabled state, and verification status.",
		InputSchema: schema.Object().Build(),
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		m, err := requireMgr()
		if err != nil {
			return nil, err
		}
		list := m.List()
		return map[string]any{
			"count":   len(list),
			"plugins": list,
		}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "plugins_inspect"),
		Description: "Inspect a plugin's manifest, permissions, SHA-256 verification status, and fault log.",
		InputSchema: schema.Object().
			String("id", "Plugin ID", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, args json.RawMessage) (any, error) {
		m, err := requireMgr()
		if err != nil {
			return nil, err
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(args, &req); err != nil || req.ID == "" {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: "id is required"}
		}
		rec, ok := m.Get(req.ID)
		if !ok {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrNotFound, Message: fmt.Sprintf("plugin %q not found", req.ID)}
		}
		audit, _ := m.AuditPermissions(req.ID)
		return map[string]any{
			"plugin": rec,
			"audit":  audit,
		}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "plugins_enable"),
		Description: "Enable a verified user plugin by ID.",
		InputSchema: schema.Object().
			String("id", "Plugin ID", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, args json.RawMessage) (any, error) {
		m, err := requireMgr()
		if err != nil {
			return nil, err
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(args, &req); err != nil || req.ID == "" {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: "id is required"}
		}
		if err := m.Enable(req.ID); err != nil {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: err.Error()}
		}
		return map[string]any{"ok": true, "id": req.ID, "enabled": true}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "plugins_disable"),
		Description: "Disable a user plugin by ID without uninstalling it.",
		InputSchema: schema.Object().
			String("id", "Plugin ID", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, args json.RawMessage) (any, error) {
		m, err := requireMgr()
		if err != nil {
			return nil, err
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(args, &req); err != nil || req.ID == "" {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: "id is required"}
		}
		if err := m.Disable(req.ID); err != nil {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrNotFound, Message: err.Error()}
		}
		return map[string]any{"ok": true, "id": req.ID, "enabled": false}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "plugins_reload"),
		Description: "Hot-reload all user plugins from configured plugin roots.",
		InputSchema: schema.Object().Build(),
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		m, err := requireMgr()
		if err != nil {
			return nil, err
		}
		if err := m.Reload(); err != nil {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInternal, Message: err.Error()}
		}
		list := m.List()
		return map[string]any{"ok": true, "count": len(list)}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "plugins_run_command"),
		Description: "Execute a command contributed by an enabled user plugin with fault isolation.",
		InputSchema: schema.Object().
			String("plugin_id", "Plugin ID", schema.IsRequired()).
			String("command_id", "Command ID declared in plugin.json", schema.IsRequired()).
			Any("model_json", "Optional model JSON snapshot").
			Any("args", "Optional command arguments object").
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		m, err := requireMgr()
		if err != nil {
			return nil, err
		}
		var req struct {
			PluginID  string          `json:"plugin_id"`
			CommandID string          `json:"command_id"`
			ModelJSON json.RawMessage `json:"model_json"`
			Args      map[string]any  `json:"args"`
		}
		if err := json.Unmarshal(args, &req); err != nil || req.PluginID == "" || req.CommandID == "" {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: "plugin_id and command_id are required"}
		}
		res, err := m.RunCommand(ctx, req.PluginID, req.CommandID, req.ModelJSON, req.Args)
		if err != nil {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInternal, Message: err.Error()}
		}
		return res, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "plugins_scaffold"),
		Description: "Generate a ready-to-use starter user plugin (optional domain preset) with computed SHA-256 digest and README.",
		InputSchema: schema.Object().
			String("dir", "Parent directory where <id>/ will be created", schema.IsRequired()).
			String("id", "Plugin slug ID", schema.IsRequired()).
			String("name", "Human-readable plugin name").
			String("preset", "Optional domain preset", schema.Enum("aero-check", "pcb-drc-hook", "material-pack", "python-rpc")).
			String("runtime", "Runtime mode", schema.Enum("json-pack", "script", "exec-rpc"), schema.Default("script")).
			Array("apps", "Target app IDs or '*'", schema.StringItems()).
			Build(),
	}, func(_ context.Context, args json.RawMessage) (any, error) {
		m, err := requireMgr()
		if err != nil {
			return nil, err
		}
		var req struct {
			Dir     string   `json:"dir"`
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Preset  string   `json:"preset"`
			Runtime string   `json:"runtime"`
			Apps    []string `json:"apps"`
		}
		if err := json.Unmarshal(args, &req); err != nil || req.Dir == "" || req.ID == "" {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: "dir and id are required"}
		}
		var outDir string
		if req.Preset != "" {
			outDir, err = m.ScaffoldPreset(req.Dir, req.ID, req.Preset)
		} else {
			outDir, err = m.Scaffold(req.Dir, userplugin.ScaffoldSpec{
				ID:      req.ID,
				Name:    req.Name,
				Runtime: userplugin.RuntimeKind(req.Runtime),
				Apps:    req.Apps,
			})
		}
		if err != nil {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: err.Error()}
		}
		_ = m.Reload()
		return map[string]any{"ok": true, "dir": outDir, "id": req.ID, "preset": req.Preset}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "plugins_dispatch_hook"),
		Description: "Dispatch a lifecycle hook event (on_load, on_save, on_export, on_drc, on_solve, on_part_add, on_route) across all enabled plugins.",
		InputSchema: schema.Object().
			String("event", "Lifecycle event name", schema.IsRequired(), schema.Enum(
				"on_load", "on_save", "on_export", "on_drc", "on_solve", "on_part_add", "on_route",
			)).
			Any("payload_json", "Optional model/event JSON payload").
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		m, err := requireMgr()
		if err != nil {
			return nil, err
		}
		var req struct {
			Event       string          `json:"event"`
			PayloadJSON json.RawMessage `json:"payload_json"`
		}
		if err := json.Unmarshal(args, &req); err != nil || req.Event == "" {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: "event is required"}
		}
		results, err := m.DispatchHook(ctx, userplugin.HookEvent(req.Event), req.PayloadJSON)
		if err != nil {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: err.Error()}
		}
		return map[string]any{"ok": true, "event": req.Event, "count": len(results), "results": results}, nil
	}); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "plugins_set_param"),
		Description: "Update and persist a typed configuration parameter on a user plugin (or reset all params to defaults).",
		InputSchema: schema.Object().
			String("id", "Plugin ID", schema.IsRequired()).
			String("key", "Parameter key (ignored if reset=true)").
			Any("value", "New parameter value").
			Boolean("reset", "Reset all parameters on this plugin to manifest defaults").
			Build(),
	}, func(_ context.Context, args json.RawMessage) (any, error) {
		m, err := requireMgr()
		if err != nil {
			return nil, err
		}
		var req struct {
			ID    string `json:"id"`
			Key   string `json:"key"`
			Value any    `json:"value"`
			Reset bool   `json:"reset"`
		}
		if err := json.Unmarshal(args, &req); err != nil || req.ID == "" {
			return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: "id is required"}
		}
		if req.Reset {
			if err := m.ResetParams(req.ID); err != nil {
				return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: err.Error()}
			}
		} else {
			if req.Key == "" {
				return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: "key is required unless reset=true"}
			}
			if err := m.SetParam(req.ID, req.Key, req.Value); err != nil {
				return nil, &mcpcore.DomainError{Code: mcpcore.ErrInvalidParameter, Message: err.Error()}
			}
		}
		params, _ := m.GetParams(req.ID)
		return map[string]any{"ok": true, "id": req.ID, "params": params}, nil
	})
}
