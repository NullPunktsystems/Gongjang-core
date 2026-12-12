package schema_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
)

func sampleManifestFS() fstest.MapFS {
	return fstest.MapFS{
		"manifest/app.json": &fstest.MapFile{
			Data: []byte(`{
				"app_id": "trace",
				"display_name": "Trace EDA",
				"window_title": "Trace — PCB & Schematic IDE",
				"default_width_dp": 1440,
				"default_height_dp": 900,
				"min_width_dp": 1024,
				"min_height_dp": 700,
				"first_run_hint": "Press Ctrl+K for commands or hover left rail tools.",
				"default_workspace_mode": "standard",
				"discord": {
					"app_id": "1581062818608971828",
					"suite_client_id": "1581063260910657548",
					"app_name": "Trace",
					"enabled_by_default": true
				}
			}`),
		},
		"manifest/menus.json": &fstest.MapFile{
			Data: []byte(`[
				{
					"label": "View",
					"items": [
						{"label": "Command Palette", "shortcut": "Ctrl+K", "command_id": "ui.palette"},
						{"divider": true},
						{
							"label": "Workspace",
							"submenu": [
								{"label": "Standard", "command_id": "view.mode.standard", "check_key": "mode.standard"},
								{"label": "Expert", "command_id": "view.mode.expert", "check_key": "mode.expert"}
							]
						}
					]
				}
			]`),
		},
		"manifest/workspaces.json": &fstest.MapFile{
			Data: []byte(`[
				{
					"id": "pcb",
					"label": "PCB Layout",
					"command_id": "tab.pcb",
					"is_canvas": true,
					"show_tool_rail": true,
					"show_split_switcher": true,
					"show_explorer": true,
					"show_inspector": true,
					"show_bottom_drawer": true,
					"show_layer_strip": true
				},
				{
					"id": "export",
					"label": "DRC & Export",
					"command_id": "tab.export",
					"is_canvas": false,
					"show_tool_rail": false,
					"show_split_switcher": false,
					"show_explorer": false,
					"show_inspector": false,
					"show_bottom_drawer": false
				}
			]`),
		},
		"manifest/tool_rail.json": &fstest.MapFile{
			Data: []byte(`[
				{"id": "select", "icon": "select", "label": "Select", "tooltip": "Select and move items", "shortcut": "Esc", "command_id": "tool.select"},
				{"id": "route", "icon": "route", "label": "Route", "tooltip": "Route copper trace", "shortcut": "X", "command_id": "tool.route", "separator_before": true},
				{"id": "settings", "icon": "settings", "label": "Settings", "tooltip": "Board preferences", "command_id": "app.settings", "pin_bottom": true}
			]`),
		},
		"manifest/commands.json": &fstest.MapFile{
			Data: []byte(`[
				{"id": "tool.route", "category": "PCB", "title": "Route Trace", "subtitle": "Interactive 45-deg router", "keywords": ["copper", "track"], "shortcut": "X"},
				{"id": "export.gerber", "category": "Export", "title": "Export Gerber RS-274X", "shortcut": "Ctrl+Shift+G"}
			]`),
		},
		"manifest/exports.json": &fstest.MapFile{
			Data: []byte(`[
				{"id": "gerber", "label": "Gerber", "extension": ".gbr", "description": "RS-274X fab package", "command_id": "export.gerber", "primary": true},
				{"id": "bom", "label": "BOM CSV", "extension": ".csv", "command_id": "export.bom"},
				{"id": "step", "label": "STEP 3D", "extension": ".step", "command_id": "export.step"}
			]`),
		},
		"manifest/inspector.json": &fstest.MapFile{
			Data: []byte(`{
				"board": [
					{
						"title": "Stackup",
						"expanded": true,
						"rows": [
							{"key": "board.thickness", "label": "Thickness", "unit": "mm", "editor": "stepper", "min": 0.4, "max": 3.2, "step": 0.2},
							{"key": "board.impedance", "label": "Impedance Ctrl", "editor": "toggle"}
						]
					}
				],
				"component": [
					{
						"title": "Placement",
						"expanded": true,
						"rows": [
							{"key": "comp.ref", "label": "Reference", "editor": "readonly"},
							{"key": "comp.rot", "label": "Rotation", "unit": "deg", "editor": "slider", "min": 0, "max": 360, "step": 15}
						]
					}
				]
			}`),
		},
		"manifest/parts.json": &fstest.MapFile{
			Data: []byte(`[
				{
					"category": "Passives",
					"items": [
						{"id": "res_0603", "label": "0603 Resistor", "command_id": "part.res_0603", "role": "passive", "meta": "SMD", "tags": ["SMD", "RLC"]}
					]
				}
			]`),
		},
	}
}

func TestLoadManifestFS_Modular(t *testing.T) {
	m, err := schema.LoadManifestFS(sampleManifestFS(), "manifest")
	if err != nil {
		t.Fatalf("LoadManifestFS failed: %v", err)
	}
	if m.AppID != "trace" || m.DisplayName != "Trace EDA" {
		t.Fatalf("unexpected identity: %+v", m)
	}
	if m.Discord == nil || !m.Discord.EnabledByDefault || m.Discord.AppName != "Trace" {
		t.Fatalf("unexpected discord manifest: %+v", m.Discord)
	}
	if len(m.Menus) != 1 || len(m.Menus[0].Items[2].Submenu) != 2 {
		t.Fatalf("expected submenu with 2 items, got %+v", m.Menus)
	}
	if m.Menus[0].Items[2].Submenu[0].CheckKey != "mode.standard" {
		t.Fatalf("expected CheckKey mode.standard, got %q", m.Menus[0].Items[2].Submenu[0].CheckKey)
	}
	if len(m.Workspaces) != 2 || !m.Workspaces[0].ShowLayerStrip || m.Workspaces[1].IsCanvas {
		t.Fatalf("unexpected workspaces: %+v", m.Workspaces)
	}
	if len(m.ToolRail) != 3 || !m.ToolRail[2].PinBottom {
		t.Fatalf("unexpected tool rail: %+v", m.ToolRail)
	}
	if len(m.Commands) != 2 || len(m.Exports) != 3 {
		t.Fatalf("expected 2 commands & 3 exports, got %d & %d", len(m.Commands), len(m.Exports))
	}
	if len(m.Inspector["board"]) != 1 || len(m.Inspector["component"]) != 1 {
		t.Fatalf("unexpected inspector keys: %+v", m.Inspector)
	}
	if len(m.Parts) != 1 || len(m.Parts[0].Items[0].Tags) != 2 {
		t.Fatalf("expected part tags, got %+v", m.Parts)
	}
}

func TestLoadManifestWithOverride_MergeAndEnv(t *testing.T) {
	fsys := sampleManifestFS()
	dir := t.TempDir()
	overPath := filepath.Join(dir, "trace_override.json")
	overrideJSON := `{
		"default_workspace_mode": "expert",
		"inspector": {
			"board": [
				{
					"title": "Custom Board",
					"expanded": true,
					"rows": [
						{"key": "board.layers", "label": "Layers", "editor": "stepper", "min": 2, "max": 16, "step": 2}
					]
				}
			]
		}
	}`
	if err := os.WriteFile(overPath, []byte(overrideJSON), 0o644); err != nil {
		t.Fatalf("write override: %v", err)
	}

	// Via env var $<APPID>_UI_SCHEMA.
	t.Setenv("TRACE_UI_SCHEMA", overPath)
	if got := schema.ResolveOverridePathForApp("trace", ""); got != overPath {
		t.Fatalf("ResolveOverridePathForApp = %q, want %q", got, overPath)
	}

	m, err := schema.LoadManifestWithOverride(fsys, "manifest", "trace", "")
	if err != nil {
		t.Fatalf("LoadManifestWithOverride failed: %v", err)
	}
	if m.DefaultWorkspaceMode != "expert" {
		t.Fatalf("expected mode expert, got %q", m.DefaultWorkspaceMode)
	}
	if m.Inspector["board"][0].Title != "Custom Board" {
		t.Fatalf("expected overridden board inspector, got %+v", m.Inspector["board"])
	}
	// Non-overridden inspector key ("component") must be preserved.
	if len(m.Inspector["component"]) != 1 {
		t.Fatalf("expected component inspector preserved, got %+v", m.Inspector)
	}
	if !strings.HasPrefix(m.SourceLabel(), "override:") {
		t.Fatalf("expected override source label, got %q", m.SourceLabel())
	}
}

func TestLoadManifestWithOverride_SizeCapAndValidation(t *testing.T) {
	fsys := sampleManifestFS()
	dir := t.TempDir()

	// Oversized (> 4 MiB) override must be rejected.
	bigPath := filepath.Join(dir, "huge.json")
	huge := make([]byte, (4<<20)+16)
	for i := range huge {
		huge[i] = ' '
	}
	if err := os.WriteFile(bigPath, huge, 0o600); err != nil {
		t.Fatalf("write huge file: %v", err)
	}
	if _, err := schema.LoadManifestWithOverride(fsys, "manifest", "trace", bigPath); err == nil {
		t.Fatal("expected error for >4 MiB override")
	}

	// Explicit missing file must return error.
	if _, err := schema.LoadManifestWithOverride(fsys, "manifest", "trace", filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("expected error for missing explicit override")
	}

	// Invalid workspace mode must fail Validate().
	badMode := &schema.AppManifest{
		AppID:                "marine",
		DisplayName:          "Marine",
		DefaultWorkspaceMode: "cockpit",
	}
	if err := badMode.Validate(); err == nil {
		t.Fatal("expected validation error for invalid default_workspace_mode")
	}
}
