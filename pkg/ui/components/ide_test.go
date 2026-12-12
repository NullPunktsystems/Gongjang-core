package components_test

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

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

		if d := components.ToolButton(gtx, th, &clk, "Select", true, nil); d.Size.Y != 24 {
			t.Fatalf("ToolButton height = %d, want 24", d.Size.Y)
		}
		if d := components.ToolSep(gtx, th); d.Size.Y != 18 {
			t.Fatalf("ToolSep height = %d, want 18", d.Size.Y)
		}
		if d := components.MenuBarItem(gtx, th, &clk, "File", true, nil); d.Size.Y != 24 {
			t.Fatalf("MenuBarItem height = %d, want 24", d.Size.Y)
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
		}); d.Size.Y != 24 {
			t.Fatalf("DockHeader height = %d, want 24", d.Size.Y)
		}
		if d := components.BottomTabStrip(gtx, th, []string{"Project", "Primitives", "Loop 2D"}, 1, clicks, nil); d.Size.Y != 24 {
			t.Fatalf("BottomTabStrip height = %d, want 24", d.Size.Y)
		}
		if d := components.TreeRow(gtx, th, &clk, 2, true, true, true, "WNG", "Main Wing", "12.4 m", nil); d.Size.Y != 24 {
			t.Fatalf("TreeRow height = %d, want 24", d.Size.Y)
		}
		if d := components.PropCategoryHeader(gtx, th, &clk, "Planform Geometry", true, nil); d.Size.Y != 24 {
			t.Fatalf("PropCategoryHeader height = %d, want 24", d.Size.Y)
		}
		if d := components.PropRowText(gtx, th, "Airfoil", "NACA 2412", false); d.Size.Y != 24 {
			t.Fatalf("PropRowText height = %d, want 24", d.Size.Y)
		}
		if d := components.PropRowStepper(gtx, th, "Stations", "14", true, &clk, &clk2, nil, nil); d.Size.Y != 24 {
			t.Fatalf("PropRowStepper height = %d, want 24", d.Size.Y)
		}
		if d, _ := components.PropRowSlider(gtx, th, "Semi-Span", "6.200 m", false, &fl); d.Size.Y != 24 {
			t.Fatalf("PropRowSlider height = %d, want 24", d.Size.Y)
		}
		if d := components.PropRowToggle(gtx, th, "Symmetric", true, true, &clk, nil); d.Size.Y != 24 {
			t.Fatalf("PropRowToggle height = %d, want 24", d.Size.Y)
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
		if d := components.SegmentedControl(gtx, th, []string{"A", "B", "C"}, 1, clicks, nil); d.Size.X <= 0 || d.Size.Y <= 0 {
			t.Fatalf("SegmentedControl dims = %v, want non-zero", d.Size)
		}
		if d := components.SegmentedControlFull(gtx, th, []string{"A", "B", "C"}, 1, clicks, nil); d.Size.X != 320 || d.Size.Y <= 0 {
			t.Fatalf("SegmentedControlFull dims = %v, want width 320", d.Size)
		}
		if d, _ := components.SliderRow(gtx, th, "Sweep", "28 deg", &fl, 0, 60); d.Size.Y <= 0 {
			t.Fatalf("SliderRow dims = %v, want height > 0", d.Size)
		}
		if d := components.DataTable(gtx, th, []string{"Metric", "Value", "Status"}, []float32{1.2, 1, 0.8}, rows); d.Size.Y <= 0 {
			t.Fatalf("DataTable dims = %v, want height > 0", d.Size)
		}
		if d := components.ActionButton(gtx, th, &clk, "Confirm", false, color.NRGBA{R: 0xE8, G: 0x6F, B: 0x3A, A: 0xFF}, nil); d.Size.Y <= 0 {
			t.Fatalf("ActionButton(bgOverride) dims = %v, want height > 0", d.Size)
		}
		if d := components.ActionButton(gtx, th, &clk, "Abort", false, color.NRGBA{R: 0x8B, G: 0x1A, B: 0x1A, A: 0xFF}, nil); d.Size.Y <= 0 {
			t.Fatalf("ActionButton(dark bgOverride) dims = %v, want height > 0", d.Size)
		}
	}
}
