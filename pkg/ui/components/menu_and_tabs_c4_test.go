package components

import (
	"fmt"
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestMenuDropdown720pScrollAndSubmenu(t *testing.T) {
	t.Parallel()

	th := theme.New()
	clicks := make([]widget.Clickable, 30)
	subClicks := make([]widget.Clickable, 2)
	subRan := false
	items := make([]MenuItem, 30)
	for i := range items {
		items[i] = MenuItem{
			Label: fmt.Sprintf("Action %02d", i),
			Click: &clicks[i],
		}
	}
	items[1] = MenuItem{Divider: true}
	items[2] = MenuItem{Label: "SECTION", IsHeader: true}
	items[3] = MenuItem{Label: "Disabled Item", Disabled: true}
	items[4] = MenuItem{
		Label: "Export",
		Click: &clicks[4],
		Submenu: []MenuItem{
			{Label: "STEP AP242", Click: &subClicks[0], OnClick: func() { subRan = true }},
			{Label: "IGES 5.3", Click: &subClicks[1]},
		},
	}

	var st MenuDropdownState
	render := func(maxH int) layout.Dimensions {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(600, maxH)},
		}
		return MenuDropdownWithState(gtx, th, 220, items, &st)
	}

	// At 720p (dropdown constrained to 360px), 30 items must clamp & scroll.
	dims := render(360)
	if !st.Scrollable {
		t.Fatalf("expected 30-item dropdown at 360px height to be scrollable")
	}
	if dims.Size.Y > 360 {
		t.Fatalf("dropdown height %d exceeded 360px max", dims.Size.Y)
	}

	// MoveFocus down skips divider (1), header (2), disabled (3) -> lands on 0 then 4.
	if !st.MoveFocus(items, +1) || st.FocusedIdx != 0 {
		t.Fatalf("first MoveFocus: focused=%d, want 0", st.FocusedIdx)
	}
	if !st.MoveFocus(items, +1) || st.FocusedIdx != 4 {
		t.Fatalf("second MoveFocus must skip divider/header/disabled: focused=%d, want 4", st.FocusedIdx)
	}

	// OpenSubmenu opens submenu on item 4 and focuses submenu item 0.
	if !st.OpenSubmenu(items) || st.OpenSubmenuIdx != 4 {
		t.Fatalf("OpenSubmenu failed: openSubmenuIdx=%d", st.OpenSubmenuIdx)
	}
	render(360)
	executed, _ := st.ActivateFocused(items)
	if !executed || !subRan {
		t.Fatalf("ActivateFocused inside submenu did not run callback: executed=%v subRan=%v", executed, subRan)
	}
	if !st.CloseSubmenu() || st.OpenSubmenuIdx != -1 {
		t.Fatalf("CloseSubmenu failed: openSubmenuIdx=%d", st.OpenSubmenuIdx)
	}
}

func TestTabStripsOverflowDropdown(t *testing.T) {
	t.Parallel()

	th := theme.New()
	tabs := []string{"Aerodynamics", "Propulsion", "Structures", "Flight Control", "Observables", "Blueprints", "Manufacturing"}

	t.Run("DocTabBar", func(t *testing.T) {
		clicks := make([]widget.Clickable, len(tabs))
		var r input.Router
		selected := 0
		frame := func(evs ...pointer.Event) {
			for _, e := range evs {
				r.Queue(e)
			}
			var ops op.Ops
			gtx := layout.Context{
				Ops:         &ops,
				Source:      r.Source(),
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(260, 24)),
			}
			DocTabBar(gtx, th, tabs, selected, clicks, func(i int) { selected = i })
			r.Frame(&ops)
		}

		frame()
		st := tabOverflowStateFor(clicks)
		if st == nil {
			t.Fatalf("expected overflow state for DocTabBar")
		}
		// Click the "..." overflow button near the right edge of visible tabs.
		st.Open = true
		frame()
		if !st.Open {
			t.Fatalf("overflow state should remain open while tabs overflow 260px")
		}
		// Verify hidden tabs are built and selectable.
		tabWidths, _ := measureTabWidths(layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}, th, tabs, selected, 260, 24, 10)
		startIdx, endIdx := VisibleTabWindow(tabWidths, selected, 260-28)
		items := BuildTabOverflowItems(st, tabs, selected, startIdx, endIdx, nil, func(i int) { selected = i })
		if len(items) == 0 {
			t.Fatalf("expected hidden overflow items for 7 tabs in 260px")
		}
		items[len(items)-1].OnClick()
		if selected == 0 {
			t.Fatalf("selecting hidden tab from overflow dropdown must update active tab")
		}
		if st.Open {
			t.Fatalf("selecting hidden tab must close overflow dropdown")
		}
		_ = f32.Pt(0, 0)
	})

	t.Run("BottomTabStrip", func(t *testing.T) {
		clicks := make([]widget.Clickable, len(tabs))
		selected := 0
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(240, 24)),
		}
		dims := BottomTabStrip(gtx, th, tabs, selected, clicks, func(i int) { selected = i })
		if dims.Size != image.Pt(240, 24) {
			t.Fatalf("BottomTabStrip dims = %v, want 240x24", dims.Size)
		}
		st := tabOverflowStateFor(clicks)
		st.Open = true
		ops.Reset()
		BottomTabStrip(gtx, th, tabs, selected, clicks, func(i int) { selected = i })
		if !st.Open {
			t.Fatalf("BottomTabStrip overflow should stay open at narrow 240px width")
		}
	})

	t.Run("SubTabStrip", func(t *testing.T) {
		clicks := make([]widget.Clickable, len(tabs))
		selected := 0
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(240, 24)),
		}
		dims := SubTabStrip(gtx, th, clicks, tabs, selected, func(i int) { selected = i })
		if dims.Size != image.Pt(240, 24) {
			t.Fatalf("SubTabStrip dims = %v, want 240x24", dims.Size)
		}
		st := tabOverflowStateFor(clicks)
		st.Open = true
		ops.Reset()
		SubTabStrip(gtx, th, clicks, tabs, selected, func(i int) { selected = i })
		if !st.Open {
			t.Fatalf("SubTabStrip overflow should stay open at narrow 240px width")
		}
	})
}
