package components_test

import (
	"image"
	"image/png"
	"os"
	"testing"

	"github.com/NullPunktsystems/santokki/gpu/headless"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestVerifyCoreTextCenterPNG(t *testing.T) {
	if os.Getenv("VERIFY_TEXT_CENTER_PNG") == "" {
		t.Skip("set VERIFY_TEXT_CENTER_PNG=1 to render visual verification PNG")
	}

	const W, H = 560, 260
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

	clicks := make([]widget.Clickable, 8)
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Row 1: 24dp MenuBar
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(W, 24)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, 23), Max: image.Pt(W, 24)}.Op())
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.MenuBarItem(gtx, th, &clicks[0], "File", false, nil)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.MenuBarItem(gtx, th, &clicks[1], "Edit", true, nil)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.MenuBarItem(gtx, th, &clicks[2], "View", false, nil)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.MenuBarItem(gtx, th, &clicks[3], "Geometry", false, nil)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		// Row 2: 24dp DocTabBar
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DocTabBar(gtx, th, []string{"3D", "Aero", "Prop", "Struct", "Stealth"}, 0, clicks, nil)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		// Row 3: 24dp ToolButton strip
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(W, 24)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, 23), Max: image.Pt(W, 24)}.Op())
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &clicks[0], "Single 3D", true, nil)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolSep(gtx, th)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &clicks[1], "Gizmo", false, nil)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolSep(gtx, th)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &clicks[2], "SEL", false, nil)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		// Row 4: 24dp StatusCell strip
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(W, 24)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, 0), Max: image.Pt(W, 1)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, 23), Max: image.Pt(W, 24)}.Op())
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.StatusCell(gtx, th, "SOLVER READY", th.Pal.StatusNominal)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.StatusCell(gtx, th, "SEL: MainWing", th.Pal.TextSecondary)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.StatusCell(gtx, th, "MACH 0.85", th.Pal.StatusCaution)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		// Row 5: CategoryHeader + PropRowText
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CategoryHeader(gtx, th, &clicks[4], "Planform Geometry", true, nil)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.PropRowText(gtx, th, "Airfoil Section", "NACA 2412", false)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		// Row 6: SegmentedControl, ActionButton, Badge
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.SegmentedControl(gtx, th, []string{"Wire", "Solid", "PBR"}, 1, clicks, components.SegmentedOpts{}, nil)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ActionButton(gtx, th, &clicks[5], "Run Solver", true, th.Pal.AccentPrimary, nil)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Badge(gtx, th, "NOMINAL", components.ToneAccent)
					}),
				)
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

	// Measure bright text pixel vertical bounds in each 24dp row (rows start at y=0, 30, 60, 90, 120, 144)
	rowStarts := []struct {
		name string
		y0   int
		x0   int
		x1   int
	}{
		{"MenuBar(File)", 0, 8, 45},
		{"DocTabBar(3D)", 30, 8, 40},
		{"ToolButton(Single 3D)", 60, 8, 70},
		{"StatusCell(SOLVER)", 90, 8, 95},
		{"FlyoutHeader", 120, 26, 150},
		{"PropRowText", 144, 8, 120},
	}
	for _, r := range rowStarts {
		minY, maxY := 999, -1
		for dy := 2; dy < 22; dy++ {
			for x := r.x0; x < r.x1; x++ {
				c := img.RGBAAt(x, r.y0+dy)
				// TextPrimary/TextSecondary is brighter than dark backgrounds (lum > 110)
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
		topGap := minY
		botGap := 23 - maxY
		t.Logf("%-22s y=[%2d..%2d] topGap=%2dpx botGap=%2dpx diff=%+dpx", r.name, minY, maxY, topGap, botGap, topGap-botGap)
	}

	const outPath = "/tmp/verify_core_text_center.png"
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("os.Create(%s): %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	t.Logf("wrote %s", outPath)
}
