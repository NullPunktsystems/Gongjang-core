package components_test

import (
	"image"
	"math"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestPixelCentering(t *testing.T) {
	const (
		W         = 560
		H         = 340
		maxDiffPx = 2
	)

	win, err := headless.NewWindow(W, H)
	if err != nil {
		t.Fatalf("headless.NewWindow: %v", err)
	}
	defer win.Release()

	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops: &ops,
		Metric: unit.Metric{
			PxPerDp: 1,
			PxPerSp: 1,
		},
		Constraints: layout.Exact(image.Pt(W, H)),
	}

	paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect{Max: image.Pt(W, H)}.Op())

	clicks := make([]widget.Clickable, 12)
	var toggleClick widget.Clickable

	// Stack each widget row at known y offsets with 6px vertical gaps:
	//   Row 0 (y=0,   h=24): MenuBarItem
	//   Row 1 (y=30,  h=24): DocTabBar
	//   Row 2 (y=60,  h=24): ToolButton
	//   Row 3 (y=90,  h=24): StatusCell
	//   Row 4 (y=120, h=24): HRow with material.Body2 under layout.Exact
	//   Row 5 (y=150, h=30): CommandPaletteRow (selected)
	//   Row 6 (y=186, h=30): CommandPaletteRow (unselected)
	//   Row 7 (y=222, h=24): BottomDrawerHeader
	//   Row 8 (y=252, h=32): ToolRail (1st item)
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(W, 24)}.Op())
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.MenuBarItem(gtx, th, &clicks[0], "FILE", false, nil)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.MenuBarItem(gtx, th, &clicks[1], "EDIT", true, nil)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DocTabBar(gtx, th, []string{"VIEWPORT", "AERO", "STRUCT"}, 0, clicks[2:5], nil)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(W, 24)}.Op())
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &clicks[5], "SINGLE 3D", true, nil)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &clicks[6], "GIZMO", false, nil)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(W, 24)}.Op())
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.StatusCell(gtx, th, "SOLVER READY", th.Pal.StatusNominal)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.StatusCell(gtx, th, "MACH 0.85", th.Pal.StatusCaution)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(W, 24)}.Op())
			// Deliberately pass layout.Exact to prove HRow clears Min.Y and centers cleanly.
			egtx := gtx
			egtx.Constraints = layout.Exact(image.Pt(W, 24))
			return components.HRow(egtx, 24, unit.Dp(10),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, "HROW CENTERED")
					lbl.TextSize = unit.Sp(12)
					lbl.Color = th.Pal.TextPrimary
					return components.CenteredLabel(gtx, 24, layout.W, lbl)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(W, 30)}.Op())
			return components.CommandPaletteRow(gtx, th, components.CommandItem{
				ID:       "view.fit",
				Category: "VIEW",
				Title:    "FIT ALL GEOMETRY",
				Shortcut: "F",
			}, true, &clicks[7], nil)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(W, 30)}.Op())
			return components.CommandPaletteRow(gtx, th, components.CommandItem{
				ID:       "file.export",
				Category: "FILE",
				Title:    "EXPORT STEP ASSEMBLY",
				Shortcut: "Ctrl+E",
			}, false, &clicks[8], nil)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.BottomDrawerHeader(
				gtx,
				th,
				[]string{"CONSOLE", "PROBLEMS"},
				0,
				clicks[9:11],
				true,
				&toggleClick,
				nil,
				nil,
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			rgtx := gtx
			rgtx.Constraints = layout.Exact(image.Pt(48, 32))
			return components.ToolRail(rgtx, th, unit.Dp(48), []components.ToolRailItem{
				{ID: "sel", Label: "SEL", Active: true, Click: &clicks[11]},
			})
		}),
	)

	if err := win.Frame(&ops); err != nil {
		t.Fatalf("win.Frame: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("win.Screenshot: %v", err)
	}

	rows := []struct {
		name string
		y0   int
		h    int
		x0   int
		x1   int
	}{
		{"MenuBarItem", 0, 24, 6, 48},
		{"DocTabBar", 30, 24, 6, 84},
		{"ToolButton", 60, 24, 6, 86},
		{"StatusCell", 90, 24, 6, 110},
		{"HRow", 120, 24, 6, 140},
		{"CommandPaletteRow(sel)", 150, 30, 90, 260},
		{"CommandPaletteRow(unsel)", 186, 30, 90, 260},
		{"BottomDrawerHeader", 222, 24, 6, 86},
		{"ToolRail", 252, 32, 6, 42},
	}

	for _, r := range rows {
		minY, maxY := r.h, -1
		// Skip 2px top/bottom edges so 1px/2px borders and active indicator bars
		// are excluded from ink glyph measurement.
		for dy := 2; dy < r.h-2; dy++ {
			for x := r.x0; x < r.x1; x++ {
				c := img.RGBAAt(x, r.y0+dy)
				lum := (int(c.R)*299 + int(c.G)*587 + int(c.B)*114) / 1000
				if lum > 110 {
					if dy < minY {
						minY = dy
					}
					if dy > maxY {
						maxY = dy
					}
				}
			}
		}
		if maxY < minY {
			t.Errorf("%s: no text ink pixels detected in x=[%d..%d] y=[%d..%d]", r.name, r.x0, r.x1, r.y0, r.y0+r.h)
			continue
		}
		topGap := minY
		botGap := (r.h - 1) - maxY
		diff := int(math.Abs(float64(topGap - botGap)))
		t.Logf("%-26s h=%2d inkY=[%2d..%2d] topGap=%2dpx botGap=%2dpx |diff|=%dpx",
			r.name, r.h, minY, maxY, topGap, botGap, diff)
		if diff > maxDiffPx {
			t.Errorf("%s: vertical centering drift |topGap(%d) - botGap(%d)| = %dpx > %dpx",
				r.name, topGap, botGap, diff, maxDiffPx)
		}
	}
}

func TestCommandPaletteFilterAndBottomDrawerState(t *testing.T) {
	t.Parallel()

	items := []components.CommandItem{
		{ID: "view.fit", Category: "View", Title: "Fit All", Shortcut: "F"},
		{ID: "file.export", Category: "File", Title: "Export STEP", Subtitle: "AP214 CAD", Shortcut: "Ctrl+E"},
		{ID: "solver.run", Category: "Aero", Title: "Run VLM Sweep"},
	}

	var pal components.CommandPalette
	pal.Show()
	if !pal.Open {
		t.Fatal("expected Show() to open palette")
	}
	if got := len(pal.Filtered(items)); got != 3 {
		t.Fatalf("empty query Filtered count = %d, want 3", got)
	}
	pal.Query.SetText("step")
	filtered := pal.Filtered(items)
	if len(filtered) != 1 || filtered[0].ID != "file.export" {
		t.Fatalf("query 'step' Filtered = %+v, want [file.export]", filtered)
	}
	pal.Close()
	if pal.Open {
		t.Fatal("expected Close() to close palette")
	}

	var drawer components.BottomDrawer
	if drawer.Open {
		t.Fatal("zero-value BottomDrawer must start collapsed (Nullpunkt Law 10)")
	}
	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(640, 300)),
	}
	collapsedDims := drawer.Layout(gtx, th, []string{"Console", "Problems"}, nil)
	if collapsedDims.Size.Y != 24 {
		t.Fatalf("collapsed BottomDrawer height = %d, want 24", collapsedDims.Size.Y)
	}
	drawer.Open = true
	ops.Reset()
	openDims := drawer.Layout(gtx, th, []string{"Console", "Problems"}, nil)
	if openDims.Size.Y <= 24 {
		t.Fatalf("expanded BottomDrawer height = %d, want > 24", openDims.Size.Y)
	}
}
