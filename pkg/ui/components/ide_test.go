package components_test

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func testContext(w, h int) layout.Context {
	var ops op.Ops
	return layout.Context{
		Ops: &ops,
		Metric: unit.Metric{
			PxPerDp: 1,
			PxPerSp: 1,
		},
		Constraints: layout.Constraints{
			Max: image.Pt(w, h),
		},
	}
}

func TestIDEWidgetsDarkAndLight(t *testing.T) {
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}

		gtx := testContext(320, 600)
		var clk, clk2 widget.Clickable
		clicks := make([]widget.Clickable, 3)
		var fl widget.Float
		fl.Value = 0.5

		if d := components.ToolButton(gtx, th, &clk, "Select", true, nil); d.Size.Y != 22 {
			t.Fatalf("ToolButton height = %d, want 22", d.Size.Y)
		}
		if d := components.ToolSep(gtx, th); d.Size.Y != 18 {
			t.Fatalf("ToolSep height = %d, want 18", d.Size.Y)
		}
		if d := components.MenuBarItem(gtx, th, &clk, "File", true, nil); d.Size.Y != 26 {
			t.Fatalf("MenuBarItem height = %d, want 26", d.Size.Y)
		}
		menuItems := []components.MenuItem{
			{Label: "New Aircraft", Shortcut: "Ctrl+N", Click: &clicks[0]},
			{Divider: true},
			{Label: "Show Grid", Shortcut: "G", Checked: true, Click: &clicks[1]},
		}
		if d := components.MenuDropdown(gtx, th, 200, menuItems); d.Size.X != 200 || d.Size.Y <= 0 {
			t.Fatalf("MenuDropdown dims = %v, want width 200 height > 0", d.Size)
		}
		if d := components.DocTabBar(gtx, th, []string{"3D CAD", "Airfoil", "Polars"}, 0, clicks, nil); d.Size.Y != 24 {
			t.Fatalf("DocTabBar height = %d, want 24", d.Size.Y)
		}
		if d := components.DockHeader(gtx, th, "Model Tree", func(gtx layout.Context) layout.Dimensions {
			return components.ToolButton(gtx, th, nil, "+", false, nil)
		}); d.Size.Y != 26 {
			t.Fatalf("DockHeader height = %d, want 26", d.Size.Y)
		}
		if d := components.BottomTabStrip(gtx, th, []string{"Project", "Primitives", "Loop 2D"}, 1, clicks, nil); d.Size.Y != 24 {
			t.Fatalf("BottomTabStrip height = %d, want 24", d.Size.Y)
		}
		if d := components.TreeRow(gtx, th, &clk, 2, true, true, true, "WNG", "Main Wing", "12.4 m", nil); d.Size.Y != 24 {
			t.Fatalf("TreeRow height = %d, want 24", d.Size.Y)
		}
		if d := components.CategoryHeader(gtx, th, &clk, "Planform Geometry", true, nil); d.Size.Y != 28 {
			t.Fatalf("CategoryHeader height = %d, want 28", d.Size.Y)
		}
		if d := components.PropCategoryHeader(gtx, th, &clk, "Planform Geometry", true, nil); d.Size.Y != 28 {
			t.Fatalf("PropCategoryHeader alias height = %d, want 28", d.Size.Y)
		}
		if d := components.PropRowText(gtx, th, "Airfoil", "NACA 2412", false); d.Size.Y != 32 {
			t.Fatalf("PropRowText height = %d, want 32", d.Size.Y)
		}
		if d := components.PropRowStepper(gtx, th, "Stations", "14", true, &clk, &clk2, nil, nil); d.Size.Y != 32 {
			t.Fatalf("PropRowStepper height = %d, want 32", d.Size.Y)
		}
		if d, _ := components.FlyoutSliderRowCoalesced(gtx, th, "Fuel Fraction", "100%", &fl, 1.0, 0.0, 1.0); d.Size.Y != 52 {
			t.Fatalf("FlyoutSliderRowCoalesced height = %d, want 52", d.Size.Y)
		}
		if d := components.PropRowToggle(gtx, th, "Symmetric", true, true, &clk, nil); d.Size.Y != 32 {
			t.Fatalf("PropRowToggle height = %d, want 32", d.Size.Y)
		}
		rows := [][]components.TableCell{
			{{Text: "CLmax"}, {Text: "1.42"}, {Text: "PASS", IsBadge: true, Tone: components.ToneNominal}},
			{{Text: "L/D"}, {Text: "18.6"}, {Text: "NOM", IsBadge: true, Tone: components.ToneAccent}},
		}
		if d := components.DenseGridTable(gtx, th, []string{"Metric", "Value", "Status"}, []float32{1.2, 1, 0.8}, rows); d.Size.Y != 26+2*24 {
			t.Fatalf("DenseGridTable height = %d, want %d", d.Size.Y, 26+2*24)
		}
		if d := components.StatusCell(gtx, th, "SOLVER READY", th.Pal.StatusNominal); d.Size.Y != 24 {
			t.Fatalf("StatusCell height = %d, want 24", d.Size.Y)
		}

		ctxItems := []components.ContextMenuItem{
			{Label: "Duplicate", Click: &clicks[0]},
			{Label: "Mirror Y", Click: &clicks[1], Disabled: true},
			{Label: "Delete", Click: &clicks[2], Danger: true},
		}
		if d := components.FloatingContextMenu(gtx, th, ctxItems); d.Size.X != 196 || d.Size.Y != 3*26+8 {
			t.Fatalf("FloatingContextMenu dims = %v, want (196, %d)", d.Size, 3*26+8)
		}
		if d := components.FloatingContextMenu(gtx, th, nil); d.Size != (image.Point{}) {
			t.Fatalf("empty FloatingContextMenu dims = %v, want zero", d.Size)
		}

		// Kit widgets & anti-slop invariants
		for _, tone := range []components.Tone{components.ToneNominal, components.TonePurple} {
			bg, fg := components.ToneColors(th, tone)
			if bg != th.Pal.BgElevated || fg != th.Pal.TextPrimary {
				t.Fatalf("ToneColors(%d) dark=%v = (%v, %v), want neutral machined graphite", tone, dark, bg, fg)
			}
			ibg, iborder, iaccent, ifg := components.IndustrialToneStyle(th, tone)
			if ibg != th.Pal.BgElevated || iborder != th.Pal.BorderSubtle || iaccent.A != 0 || ifg != th.Pal.TextPrimary {
				t.Fatalf("IndustrialToneStyle(%d) dark=%v = (%v,%v,%v,%v), want neutral graphite", tone, dark, ibg, iborder, iaccent, ifg)
			}
		}
		if d := components.StatusDot(gtx, th.Pal.StatusCaution, unit.Dp(8)); d.Size.X != 2 || d.Size.Y != 8 {
			t.Fatalf("StatusDot dims = %v, want (2, 8) vertical hairline", d.Size)
		}
		if d := components.SegmentedControl(gtx, th, []string{"A", "B", "C"}, 1, clicks, components.SegmentedOpts{}, nil); d.Size.X <= 0 || d.Size.Y != 26 {
			t.Fatalf("SegmentedControl dims = %v, want h=26", d.Size)
		}
		if d := components.SegmentedControl(gtx, th, []string{"A", "B", "C"}, 1, clicks, components.SegmentedOpts{FullWidth: true}, nil); d.Size.X != 320 || d.Size.Y != 26 {
			t.Fatalf("SegmentedControl(FullWidth) dims = %v, want (320, 26)", d.Size)
		}
		if d := components.DataTable(gtx, th, []string{"Metric", "Value", "Status"}, []float32{1.2, 1, 0.8}, rows); d.Size.Y <= 0 {
			t.Fatalf("DataTable dims = %v, want height > 0", d.Size)
		}

		// All 4 canonical Button variants x 2 sizes
		variants := []components.ButtonVariant{
			components.ButtonPrimary,
			components.ButtonSecondary,
			components.ButtonGhost,
			components.ButtonDanger,
		}
		for _, v := range variants {
			if d := components.Button(gtx, th, &clk, "Run", v, components.ButtonStandard, false, nil); d.Size.Y != 26 {
				t.Fatalf("Button(variant=%d, Standard) height = %d, want 26", v, d.Size.Y)
			}
			if d := components.Button(gtx, th, &clk, "Run", v, components.ButtonCompact, true, nil); d.Size.Y != 22 {
				t.Fatalf("Button(variant=%d, Compact) height = %d, want 22", v, d.Size.Y)
			}
		}
		if d := components.ActionButton(gtx, th, &clk, "Confirm", true, color.NRGBA{}, nil); d.Size.Y != 26 {
			t.Fatalf("ActionButton alias height = %d, want 26", d.Size.Y)
		}
		if d := components.ActionButton(gtx, th, &clk, "Delete", false, th.Pal.StatusCritical, nil); d.Size.Y != 26 {
			t.Fatalf("ActionButton(StatusCritical) height = %d, want 26", d.Size.Y)
		}
	}
}

// TestMenuBarSwitchingAndDismiss verifies Addendum Section 3:
// 1-click switch between menus while backdrop is active, hover-to-switch when
// a menu is open, same-item click toggle close, and outside click dismiss.
func TestMenuBarSwitchingAndDismiss(t *testing.T) {
	t.Parallel()

	th := theme.New()
	var router input.Router
	names := []string{"File", "Edit", "View"}
	clks := make([]widget.Clickable, len(names))
	var backdropClk widget.Clickable
	activeMenu := ""
	itemWidths := make([]int, len(names))
	const menuBarH = 26
	var dropClks [2]widget.Clickable
	itemClicked := 0

	render := func() {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(400, 200)),
		}
		// Render top menu bar strip (y = 0..26)
		layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d := components.MenuBarItemInteractive(gtx, th, &clks[0], names[0], activeMenu != "", activeMenu == names[0],
					func() { activeMenu = names[0] },
					func() { activeMenu = "" },
				)
				itemWidths[0] = d.Size.X
				return d
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d := components.MenuBarItemInteractive(gtx, th, &clks[1], names[1], activeMenu != "", activeMenu == names[1],
					func() { activeMenu = names[1] },
					func() { activeMenu = "" },
				)
				itemWidths[1] = d.Size.X
				return d
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d := components.MenuBarItemInteractive(gtx, th, &clks[2], names[2], activeMenu != "", activeMenu == names[2],
					func() { activeMenu = names[2] },
					func() { activeMenu = "" },
				)
				itemWidths[2] = d.Size.X
				return d
			}),
		)
		// Render dismiss backdrop ONLY below menuBarH when a menu is open,
		// followed by MenuDropdown on top of the backdrop.
		if activeMenu != "" {
			components.MenuDismissBackdrop(gtx, menuBarH, &backdropClk, func() {
				activeMenu = ""
			})
			st := op.Offset(image.Pt(0, menuBarH)).Push(gtx.Ops)
			dgtx := gtx
			dgtx.Constraints.Min = image.Point{}
			components.MenuDropdown(dgtx, th, 160, []components.MenuItem{
				{Label: "Section", IsHeader: true},
				{Label: "Action", Click: &dropClks[0], OnClick: func() { itemClicked++ }},
				{Divider: true},
				{Label: "Other", Click: &dropClks[1]},
			})
			st.Pop()
		}
		router.Frame(&ops)
	}

	ts := time.Millisecond
	clickAt := func(x, y float32) {
		ts += 10 * time.Millisecond
		router.Queue(
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, y), Time: ts},
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y), Time: ts + time.Millisecond},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Buttons: 0, Position: f32.Pt(x, y), Time: ts + 2*time.Millisecond},
		)
		render()
	}
	moveTo := func(x, y float32) {
		ts += 10 * time.Millisecond
		router.Queue(
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, y), Time: ts},
		)
		render()
	}

	// Initial frame registers hit areas.
	render()
	fileX := float32(itemWidths[0] / 2)
	editX := float32(itemWidths[0] + itemWidths[1]/2)
	viewX := float32(itemWidths[0] + itemWidths[1] + itemWidths[2]/2)

	// 1. Click "File" -> opens File menu.
	clickAt(fileX, 12)
	if activeMenu != "File" {
		t.Fatalf("after clicking File: activeMenu = %q, want %q", activeMenu, "File")
	}

	// 2. 1-click switch to "Edit" while backdrop is active below menuBarH.
	// Jump directly with press+release (no prior hover frame) to verify 1-click works without hover.
	ts += 10 * time.Millisecond
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: f32.Pt(editX, 12), Time: ts},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Buttons: 0, Position: f32.Pt(editX, 12), Time: ts + time.Millisecond},
	)
	render()
	if activeMenu != "Edit" {
		t.Fatalf("after 1-click switch to Edit: activeMenu = %q, want %q", activeMenu, "Edit")
	}

	// 3. Hover-to-switch to "View" without clicking.
	moveTo(viewX, 12)
	if activeMenu != "View" {
		t.Fatalf("after hovering View while Edit open: activeMenu = %q, want %q", activeMenu, "View")
	}

	// 4. Same-item click toggles "View" closed.
	clickAt(viewX, 12)
	if activeMenu != "" {
		t.Fatalf("after clicking open View menu: activeMenu = %q, want empty", activeMenu)
	}

	// 5. Re-open "File", click on header inside MenuDropdown -> must NOT leak to backdrop.
	clickAt(fileX, 12)
	if activeMenu != "File" {
		t.Fatalf("after re-opening File: activeMenu = %q, want %q", activeMenu, "File")
	}
	clickAt(40, float32(menuBarH+10))
	if activeMenu != "File" {
		t.Fatalf("clicking dropdown header leaked to backdrop: activeMenu = %q, want %q", activeMenu, "File")
	}
	// Click Action item inside dropdown -> executes callback.
	clickAt(40, float32(menuBarH+4+22+10))
	if itemClicked != 1 {
		t.Fatalf("dropdown Action click count = %d, want 1", itemClicked)
	}
	// Click outside below menuBarH and outside dropdown -> dismisses in 1 click.
	clickAt(300, 100)
	if activeMenu != "" {
		t.Fatalf("after outside click dismiss: activeMenu = %q, want empty", activeMenu)
	}
}
