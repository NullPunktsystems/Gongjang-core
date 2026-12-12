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
