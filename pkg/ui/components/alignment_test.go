package components_test

import (
	"image"
	"math"
	"testing"

	"github.com/NullPunktsystems/santokki/gpu/headless"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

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

	clicks := make([]widget.Clickable, 14)

	// Stack each canonical widget row at known y offsets with 6px vertical gaps:
	//   Row 0 (y=0,   h=26): MenuBarItem
	//   Row 1 (y=32,  h=24): DocTabBar
	//   Row 2 (y=62,  h=26): Button (ButtonStandard)
	//   Row 3 (y=94,  h=22): Button (ButtonCompact / ToolButton)
	//   Row 4 (y=122, h=24): StatusCell
	//   Row 5 (y=152, h=24): HRow with material.Body2 under layout.Exact
	//   Row 6 (y=182, h=26): SegmentedControl
	//   Row 7 (y=214, h=26): DockHeader
	//   Row 8 (y=246, h=28): CategoryHeader
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(W, 26)}.Op())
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
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(W, 26)}.Op())
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Button(gtx, th, &clicks[5], "BUILD CAD", components.ButtonSecondary, components.ButtonStandard, false, nil)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.Button(gtx, th, &clicks[6], "DELETE", components.ButtonDanger, components.ButtonStandard, false, nil)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(W, 22)}.Op())
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &clicks[7], "SINGLE 3D", true, nil)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &clicks[8], "GIZMO", false, nil)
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
			return components.SegmentedControl(gtx, th, []string{"EDGES", "SHADED", "WIRE"}, 0, clicks[9:12], components.SegmentedOpts{}, nil)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "INSPECTOR", nil)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CategoryHeader(gtx, th, &clicks[12], "WING GEOMETRY", true, nil)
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
		{"MenuBarItem", 0, 26, 6, 48},
		{"DocTabBar", 32, 24, 6, 84},
		{"Button(Standard)", 62, 26, 6, 86},
		{"Button(Compact)", 94, 22, 6, 86},
		{"StatusCell", 122, 24, 6, 110},
		{"HRow", 152, 24, 6, 140},
		{"SegmentedControl", 182, 26, 13, 50},
		{"DockHeader", 214, 26, 10, 120},
		{"CategoryHeader", 246, 28, 26, 160},
	}

	for _, r := range rows {
		minY, maxY := r.h, -1
		margin := 3
		for dy := margin; dy < r.h-margin; dy++ {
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
