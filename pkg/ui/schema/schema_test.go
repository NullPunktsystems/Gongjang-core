package schema_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
)

func TestLoadDefaultAndValidate(t *testing.T) {
	s, err := schema.LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault failed: %v", err)
	}
	if len(s.Menus) != 10 {
		t.Fatalf("expected 10 top-level menus, got %d", len(s.Menus))
	}
	if len(s.Toolbar.Groups) < 5 {
		t.Fatalf("expected >=5 toolbar groups, got %d", len(s.Toolbar.Groups))
	}
	if len(s.Primitives) != 3 {
		t.Fatalf("expected 3 primitive categories, got %d", len(s.Primitives))
	}
	if len(s.Workspaces.DocTabs) != 9 {
		t.Fatalf("expected 9 workspace doc tabs, got %d", len(s.Workspaces.DocTabs))
	}
	if s.Workspaces.Docks == nil || !s.Workspaces.Docks.ShowLeft || !s.Workspaces.Docks.ShowBottom || !s.Workspaces.Docks.ShowRight {
		t.Fatalf("expected all 3 docks visible by default, got %+v", s.Workspaces.Docks)
	}

	// Count wing property rows (ensure 20+ real parameters across categories)
	wingRows := 0
	for _, cat := range s.PropertyGrid.Wing {
		wingRows += len(cat.Rows)
	}
	if wingRows < 20 {
		t.Fatalf("expected >=20 wing property grid rows, got %d", wingRows)
	}
}

func TestLoadWithOverrideAndReload(t *testing.T) {
	dir := t.TempDir()
	overPath := filepath.Join(dir, "ui_schema.json")
	overrideJSON := `{
		"workspaces": {
			"docks": {
				"show_left": true,
				"show_bottom": false,
				"show_right": true
			}
		}
	}`
	if err := os.WriteFile(overPath, []byte(overrideJSON), 0o644); err != nil {
		t.Fatalf("write override: %v", err)
	}

	s, err := schema.LoadWithOverride(overPath)
	if err != nil {
		t.Fatalf("LoadWithOverride failed: %v", err)
	}
	if s.Workspaces.Docks.ShowBottom {
		t.Fatalf("expected ShowBottom=false from override")
	}
	// Non-overridden sections must remain populated from embedded defaults
	if len(s.Menus) != 10 || len(s.Workspaces.DocTabs) != 9 {
		t.Fatalf("expected defaults preserved on partial override: menus=%d tabs=%d", len(s.Menus), len(s.Workspaces.DocTabs))
	}

	// Update override on disk and verify Reload() picks up the change
	updatedJSON := `{
		"workspaces": {
			"docks": {
				"show_left": false,
				"show_bottom": true,
				"show_right": true
			}
		}
	}`
	if err := os.WriteFile(overPath, []byte(updatedJSON), 0o644); err != nil {
		t.Fatalf("rewrite override: %v", err)
	}
	reloaded, err := s.Reload()
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if reloaded.Workspaces.Docks.ShowLeft || !reloaded.Workspaces.Docks.ShowBottom {
		t.Fatalf("expected Reload to reflect updated dock visibility, got %+v", reloaded.Workspaces.Docks)
	}
}

func TestEnvOverrideAndMissingExplicitError(t *testing.T) {
	dir := t.TempDir()
	if _, err := schema.LoadWithOverride(filepath.Join(dir, "does_not_exist.json")); err == nil {
		t.Fatalf("expected error for explicit non-existent override path")
	}

	envPath := filepath.Join(dir, "env_schema.json")
	if err := os.WriteFile(envPath, []byte(`{"workspaces":{"docks":{"show_left":true,"show_bottom":true,"show_right":false}}}`), 0o644); err != nil {
		t.Fatalf("write env override: %v", err)
	}
	t.Setenv("APERTURE_UI_SCHEMA", envPath)
	s, err := schema.LoadWithOverride("")
	if err != nil {
		t.Fatalf("LoadWithOverride with env failed: %v", err)
	}
	if s.Workspaces.Docks.ShowRight {
		t.Fatalf("expected ShowRight=false from $APERTURE_UI_SCHEMA")
	}
}

func TestWorkspaceSubTabsAndVisibleWorkspaces(t *testing.T) {
	all := []schema.WorkspaceDef{
		{
			ID: "design", Label: "Design", CommandID: "view_design", LayoutKey: "cad",
			SubTabs: []schema.SubTabDef{
				{ID: "3d", Label: "3D", CommandID: "sub_3d"},
				{ID: "stealth", Label: "Stealth", CommandID: "sub_stealth", PluginID: "builtin.stealth"},
			},
		},
		{
			ID: "sim", Label: "Simulation", CommandID: "view_sim", LayoutKey: "aero",
			PluginID: "builtin.sim",
			SubTabs: []schema.SubTabDef{
				{ID: "aero", Label: "Aero", CommandID: "sub_aero"},
				{ID: "prop", Label: "Prop", CommandID: "sub_prop", PluginID: "builtin.prop"},
			},
		},
	}

	// Nil callback keeps only core (empty PluginID) workspaces and sub-tabs.
	coreOnly := schema.VisibleWorkspaces(all, nil)
	if len(coreOnly) != 1 || coreOnly[0].ID != "design" {
		t.Fatalf("expected only design workspace when isEnabled=nil, got %+v", coreOnly)
	}
	if len(coreOnly[0].SubTabs) != 1 || coreOnly[0].SubTabs[0].ID != "3d" {
		t.Fatalf("expected only core sub-tab 3d, got %+v", coreOnly[0].SubTabs)
	}

	// Enable sim + stealth, keep prop disabled.
	enabled := map[string]bool{"builtin.sim": true, "builtin.stealth": true}
	vis := schema.VisibleWorkspaces(all, func(id string) bool { return enabled[id] })
	if len(vis) != 2 {
		t.Fatalf("expected 2 visible workspaces, got %d", len(vis))
	}
	if len(vis[0].SubTabs) != 2 || vis[0].SubTabs[1].ID != "stealth" {
		t.Fatalf("expected stealth sub-tab enabled, got %+v", vis[0].SubTabs)
	}
	if len(vis[1].SubTabs) != 1 || vis[1].SubTabs[0].ID != "aero" {
		t.Fatalf("expected only aero sub-tab in sim, got %+v", vis[1].SubTabs)
	}
	// Ensure caller slice was not mutated.
	if len(all[1].SubTabs) != 2 {
		t.Fatalf("VisibleWorkspaces mutated input slice")
	}

	// Override JSON with sub_tabs and plugin_id validates cleanly.
	dir := t.TempDir()
	overPath := filepath.Join(dir, "subtabs.json")
	overrideJSON := `{
		"workspaces": {
			"doc_tabs": [
				{
					"id": "design", "label": "Design", "command_id": "view_3d", "layout_key": "cad",
					"sub_tabs": [
						{"id": "3d", "label": "3D", "command_id": "view_3d"},
						{"id": "rcs", "label": "RCS", "command_id": "view_rcs", "plugin_id": "builtin.stealth"}
					]
				}
			]
		}
	}`
	if err := os.WriteFile(overPath, []byte(overrideJSON), 0o644); err != nil {
		t.Fatalf("write override: %v", err)
	}
	s, err := schema.LoadWithOverride(overPath)
	if err != nil {
		t.Fatalf("LoadWithOverride with sub_tabs failed: %v", err)
	}
	if len(s.Workspaces.DocTabs) != 1 || len(s.Workspaces.DocTabs[0].SubTabs) != 2 {
		t.Fatalf("expected 1 doc_tab with 2 sub_tabs, got %+v", s.Workspaces.DocTabs)
	}
	if s.Workspaces.DocTabs[0].SubTabs[1].PluginID != "builtin.stealth" {
		t.Fatalf("expected plugin_id=builtin.stealth, got %q", s.Workspaces.DocTabs[0].SubTabs[1].PluginID)
	}
}
