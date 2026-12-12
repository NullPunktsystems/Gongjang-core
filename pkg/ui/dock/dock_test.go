package dock_test

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

type stubPanel struct {
	id    dock.PanelID
	title string
	laid  bool
	size  image.Point
}

func (s *stubPanel) ID() dock.PanelID { return s.id }
func (s *stubPanel) Title() string    { return s.title }
func (s *stubPanel) Layout(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
	s.laid = true
	s.size = gtx.Constraints.Max
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func TestDefaultLayoutsSerializeRoundtrip(t *testing.T) {
	modes := []string{"cad", "aero", "struct_prop", "flight_fbw", "blueprint", "ai_mcp", "stealth_radar"}
	for _, mode := range modes {
		wl := dock.DefaultLayout(mode)
		if wl.Root == nil {
			t.Fatalf("mode %s returned nil root", mode)
		}
		raw, err := wl.Serialize()
		if err != nil {
			t.Fatalf("mode %s serialize failed: %v", mode, err)
		}
		back, err := dock.Deserialize(raw)
		if err != nil {
			t.Fatalf("mode %s deserialize failed: %v", mode, err)
		}
		if back.Mode != mode || back.Root == nil {
			t.Fatalf("mode %s roundtrip mismatch: %+v", mode, back)
		}
	}
}

func TestHideTabBarAndSafeFixedSizing(t *testing.T) {
	th := theme.New()
	left := &stubPanel{id: "left_p", title: "Left"}
	right := &stubPanel{id: "right_p", title: "Right"}
	reg := map[dock.PanelID]dock.Panel{
		left.id:  left,
		right.id: right,
	}

	root := &dock.Node{
		ID:           "root",
		IsSplit:      true,
		Axis:         dock.AxisHorizontal,
		FixedFirstDp: 260,
		First:        &dock.Node{ID: "l", Tabs: []dock.PanelID{"left_p"}, HideTabBar: true},
		Second: &dock.Node{
			ID:            "r_split",
			IsSplit:       true,
			Axis:          dock.AxisVertical,
			FixedSecondDp: 180,
			First:         &dock.Node{ID: "rt", Tabs: []dock.PanelID{"right_p"}, HideTabBar: true},
			Second:        &dock.Node{ID: "rb", Tabs: []dock.PanelID{"right_p"}},
		},
	}

	// Test normal, narrow, and tiny constraints to ensure no overflow or panic.
	for _, sz := range []image.Point{{1280, 720}, {300, 200}, {80, 50}, {0, 0}} {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
		}
		dims := root.Layout(gtx, th, reg)
		if dims.Size.X > sz.X || dims.Size.Y > sz.Y {
			t.Fatalf("layout overflowed %v: got %v", sz, dims.Size)
		}
		if sz.X == 1280 && left.size.Y != 720 {
			t.Fatalf("HideTabBar leaf should receive full height 720, got %d", left.size.Y)
		}
	}

	// Standalone single-tab and multi-tab leaves with visible tab bars must clamp cleanly
	// when constrained below the 32dp tab bar height (including {80, 12}, {80, 1}, and {0, 0}).
	leaves := []*dock.Node{
		{ID: "single_leaf", Tabs: []dock.PanelID{"left_p"}},
		{ID: "multi_leaf", Tabs: []dock.PanelID{"left_p", "right_p"}, Active: 1},
	}
	for _, leaf := range leaves {
		for _, sz := range []image.Point{{80, 12}, {80, 1}, {0, 0}} {
			var ops op.Ops
			gtx := layout.Context{
				Ops:         &ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(sz),
			}
			dims := leaf.Layout(gtx, th, reg)
			if dims.Size.X > sz.X || dims.Size.Y > sz.Y {
				t.Fatalf("leaf %s overflowed %v: got %v", leaf.ID, sz, dims.Size)
			}
		}
	}
}
