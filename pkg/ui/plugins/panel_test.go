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
	if _, err := mgr.Scaffold(root, userplugin.ScaffoldSpec{
		ID:      "demo-check",
		Name:    "Demo Check",
		Runtime: userplugin.RuntimeScript,
	}); err != nil {
		t.Fatalf("Scaffold: %v", err)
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
			Constraints: layout.Exact(image.Pt(640, 480)),
		}
		dims := p.Layout(gtx, th)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("dark=%v produced empty dimensions %+v", dark, dims.Size)
		}
	}
	if p.SelectedID() != "demo-check" {
		t.Fatalf("expected auto-selected 'demo-check', got %q", p.SelectedID())
	}
}
