package plugins

import (
	"image"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/userplugin"
)

func TestPluginsPanelHeadlessDarkAndLightLayout(t *testing.T) {
	root := t.TempDir()
	mgr := userplugin.NewManager(userplugin.ManagerConfig{
		AppID: "aperture",
		Roots: []string{root},
	})
	if _, err := mgr.ScaffoldPreset(root, "aero-guard", "aero-check"); err != nil {
		t.Fatalf("ScaffoldPreset: %v", err)
	}
	if err := mgr.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}

	p := NewPanel(mgr, root, nil)
	if p.ID() != "plugins_manager" || p.Title() != "Plugins" {
		t.Fatalf("unexpected panel metadata: id=%q title=%q", p.ID(), p.Title())
	}

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.Dark = false
			th.Pal = theme.TechnicalDaylight()
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(720, 520)),
		}
		dims := p.Layout(gtx, th)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("dark=%v produced empty dimensions %+v", dark, dims.Size)
		}
	}
	if p.SelectedID() != "aero-guard" {
		t.Fatalf("expected auto-selected 'aero-guard', got %q", p.SelectedID())
	}
}

func TestPluginsPanelBuiltinInspectorLayout(t *testing.T) {
	mgr := userplugin.NewManager(userplugin.ManagerConfig{AppID: "aperture"})
	mgr.RegisterBuiltin(userplugin.BuiltinSpec{
		Manifest: userplugin.Manifest{
			ID:          "builtin.stealth",
			Name:        "Stealth & RCS Suite",
			Description: "Opt-in radar cross-section and BVR observability workspaces.",
			Apps:        []string{"aperture"},
		},
		DefaultEnabled: false,
		Contributes:    []string{"Stealth", "RCS Polar"},
	})

	p := NewPanel(mgr, "", nil)
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.Dark = false
			th.Pal = theme.TechnicalDaylight()
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(720, 520)),
		}
		dims := p.Layout(gtx, th)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("dark=%v builtin panel produced empty dimensions %+v", dark, dims.Size)
		}
	}
	if p.SelectedID() != "builtin.stealth" {
		t.Fatalf("expected auto-selected 'builtin.stealth', got %q", p.SelectedID())
	}
}

func TestPluginsPanelFilterTabsAndExportArtifact(t *testing.T) {
	root := t.TempDir()
	exportDir := t.TempDir()

	mgr := userplugin.NewManager(userplugin.ManagerConfig{
		AppID:     "aperture",
		Roots:     []string{root},
		StateFile: "-",
	})
	mgr.RegisterBuiltin(userplugin.BuiltinSpec{
		Manifest: userplugin.Manifest{
			ID:          "observables-suite",
			Name:        "RF & RCS Observables",
			Description: "Built-in observables workspace",
			Apps:        []string{"aperture"},
		},
		DefaultEnabled: false,
		Contributes:    []string{"Simulate → Observables"},
	})
	if _, err := mgr.ScaffoldPreset(root, "aero-guard", "aero-check"); err != nil {
		t.Fatalf("ScaffoldPreset: %v", err)
	}
	if err := mgr.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}

	p := NewPanel(mgr, root, nil)
	p.SetExportDir(exportDir)
	th := theme.New()

	render := func() {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(720, 520)),
		}
		p.Layout(gtx, th)
	}

	// Tab 1 = Built-In -> selects observables-suite
	p.SetFilterTab(1)
	render()
	if p.SelectedID() != "observables-suite" {
		t.Fatalf("Built-In filter expected observables-suite, got %q", p.SelectedID())
	}

	// Tab 2 = User -> selects aero-guard
	p.SetFilterTab(2)
	render()
	if p.SelectedID() != "aero-guard" {
		t.Fatalf("User filter expected aero-guard, got %q", p.SelectedID())
	}

	// Tab 3 = Enabled -> observables-suite is disabled, aero-guard is enabled
	p.SetFilterTab(3)
	render()
	if p.SelectedID() != "aero-guard" {
		t.Fatalf("Enabled filter expected aero-guard, got %q", p.SelectedID())
	}

	// Safe export artifact writer sanitizes traversal basename and writes atomically.
	savedName, nBytes, err := p.writeExportArtifact(&userplugin.ExportArtifact{
		Filename: "../../reports/bom_export.csv",
		MimeType: "text/csv",
		Content:  "part,qty\nwing,2\n",
	})
	if err != nil {
		t.Fatalf("writeExportArtifact failed: %v", err)
	}
	if savedName != "bom_export.csv" || nBytes != len("part,qty\nwing,2\n") {
		t.Fatalf("unexpected export result: name=%q bytes=%d", savedName, nBytes)
	}
}

func TestPluginsPanelAsyncMultiCommandExecution(t *testing.T) {
	t.Parallel()

	mgr := userplugin.NewManager(userplugin.ManagerConfig{
		AppID:     "aperture",
		StateFile: "-",
	})
	mgr.RegisterBuiltin(userplugin.BuiltinSpec{
		Manifest: userplugin.Manifest{
			ID:      "builtin.multi",
			Name:    "Multi-Command Tool",
			Apps:    []string{"aperture"},
			Version: "1.0.0",
			Commands: []userplugin.CommandContrib{
				{ID: "cmd-alpha", Title: "Alpha"},
				{ID: "cmd-beta", Title: "Beta"},
			},
		},
		DefaultEnabled: true,
	})

	var invalidated atomic.Int32
	p := NewPanel(mgr, "", nil)
	p.SetInvalidate(func() { invalidated.Add(1) })

	// Layout renders both command buttons without blocking.
	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(720, 520)),
	}
	p.Layout(gtx, th)

	// Launch two commands asynchronously and verify non-blocking dispatch + completion.
	if !p.RunCommandAsync("builtin.multi", "cmd-alpha") {
		t.Fatalf("RunCommandAsync(cmd-alpha) returned false")
	}
	if !p.RunCommandAsync("builtin.multi", "cmd-beta") {
		t.Fatalf("RunCommandAsync(cmd-beta) returned false")
	}

	deadline := time.Now().Add(3 * time.Second)
	for p.RunningCount() > 0 && time.Now().Before(deadline) {
		ops.Reset()
		p.Layout(gtx, th)
		time.Sleep(5 * time.Millisecond)
	}
	if p.RunningCount() != 0 {
		t.Fatalf("expected all async commands to finish, still running=%d", p.RunningCount())
	}
	if invalidated.Load() < 2 {
		t.Fatalf("expected onInvalidate called for both commands, got %d", invalidated.Load())
	}
	if p.LastStatus() == "" {
		t.Fatalf("expected non-empty LastStatus after async command completion")
	}
}
