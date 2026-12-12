package plugins

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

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
