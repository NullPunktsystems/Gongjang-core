package components

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestGlassSurfaceDarkAndDaylight(t *testing.T) {
	backdropImg := image.NewRGBA(image.Rect(0, 0, 64, 36))
	backdropOp := paint.NewImageOp(backdropImg)

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.Dark = false
			th.Pal = theme.TechnicalDaylight()
		}
		var router input.Router
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(320, 120)},
		}

		cases := []struct {
			name string
			opts GlassOpts
		}{
			{
				name: "default_card",
				opts: GlassOpts{Padding: layout.UniformInset(unit.Dp(10))},
			},
			{
				name: "elevated_pill_hovered_with_backdrop",
				opts: GlassOpts{
					Radius:           th.RadiusPill,
					Elevated:         true,
					Hovered:          true,
					BackdropOp:       backdropOp,
					BackdropFullSize: image.Pt(1280, 720),
					BackdropOffset:   image.Pt(24, 16),
					Padding:          layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12), Top: unit.Dp(6), Bottom: unit.Dp(6)},
				},
			},
			{
				name: "override_no_shadow",
				opts: GlassOpts{
					Radius:       th.RadiusDock,
					FillOverride: color.NRGBA{R: 0x20, G: 0x22, B: 0x2A, A: 0xCC},
					NoShadow:     true,
				},
			},
		}

		for _, tc := range cases {
			ops.Reset()
			dims := GlassSurface(gtx, th, tc.opts, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(140, 36)}
			})
			if dims.Size.X < 140 || dims.Size.Y < 36 {
				t.Fatalf("dark=%v %s: unexpected dims %v", dark, tc.name, dims.Size)
			}
			// Zero idle redraws: GlassSurface must never schedule an invalidation.
			router.Frame(&ops)
			if _, ok := router.WakeupTime(); ok {
				t.Fatalf("dark=%v %s: GlassSurface scheduled unexpected idle wakeup", dark, tc.name)
			}
		}
	}
}

func TestClampRadiusPxStadiumSafe(t *testing.T) {
	if got := clampRadiusPx(999, 180, 28); got != 14 {
		t.Fatalf("expected stadium radius 14, got %d", got)
	}
	if got := clampRadiusPx(14, 100, 100); got != 14 {
		t.Fatalf("expected 14, got %d", got)
	}
	if got := clampRadiusPx(-5, 100, 100); got != 0 {
		t.Fatalf("expected 0 for negative radius, got %d", got)
	}
}

func TestTonalCardDarkAndDaylight(t *testing.T) {
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.Dark = false
			th.Pal = theme.TechnicalDaylight()
		}
		var router input.Router
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(320, 120)},
		}
		dims := TonalCard(gtx, th, layout.Inset{}, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(100, 40)}
		})
		if dims.Size.X < 124 || dims.Size.Y < 64 {
			t.Fatalf("dark=%v TonalCard unexpected dims %v", dark, dims.Size)
		}
		router.Frame(&ops)
		if _, ok := router.WakeupTime(); ok {
			t.Fatalf("dark=%v TonalCard scheduled unexpected idle wakeup", dark)
		}
	}
}

func TestGlassSurfaceBackdropBleedThrough(t *testing.T) {
	const W, H = 160, 80
	win, err := headless.NewWindow(W, H)
	if err != nil {
		t.Fatalf("headless.NewWindow: %v", err)
	}
	defer win.Release()

	// Create a bright orange/cyan blurred backdrop image so bleed-through is unmistakable.
	backdropImg := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 40; x++ {
			backdropImg.SetRGBA(x, y, color.RGBA{R: 255, G: 110, B: 40, A: 255})
		}
	}
	backdropOp := paint.NewImageOp(backdropImg)
	th := theme.New()

	for _, clearMode := range []bool{false, true} {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(W, H)),
		}
		paint.FillShape(gtx.Ops, th.Pal.BgWindow, clip.Rect{Max: image.Pt(W, H)}.Op())
		GlassSurface(gtx, th, GlassOpts{
			Radius:           th.RadiusCard,
			Clear:            clearMode,
			NoShadow:         true,
			BackdropOp:       backdropOp,
			BackdropFullSize: image.Pt(W, H),
			BackdropOffset:   image.Pt(0, 0),
		}, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(W, H)}
		})
		if err := win.Frame(&ops); err != nil {
			t.Fatalf("clear=%v win.Frame: %v", clearMode, err)
		}
		img := image.NewRGBA(image.Rect(0, 0, W, H))
		if err := win.Screenshot(img); err != nil {
			t.Fatalf("clear=%v win.Screenshot: %v", clearMode, err)
		}
		c := img.RGBAAt(W/2, H/2)
		if c.R <= c.B+25 || c.R < 55 {
			t.Fatalf("clear=%v expected blurred orange backdrop to visibly bleed through GlassSurface, got center pixel %+v", clearMode, c)
		}
	}
}

func TestSubTabStripInspectorFiveTabsFitAt288dp(t *testing.T) {
	th := theme.New()
	labels := []string{"Props", "Airfoil", "Paint", "Moving", "Phys"}
	clicks := make([]widget.Clickable, len(labels))
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(288, 24)},
	}
	widths, sumW := measureTabWidths(gtx, th, labels, 0, 288, 20, gtx.Dp(unit.Dp(7)))
	startIdx, endIdx := VisibleTabWindow(widths, 0, 284)
	if startIdx != 0 || endIdx != len(labels) {
		t.Fatalf("expected all 5 Inspector tabs to fit at 288dp without overflow (sumW=%d), got window [%d..%d)", sumW, startIdx, endIdx)
	}
	dims := SubTabStrip(gtx, th, clicks, labels, 0, nil)
	if dims.Size != image.Pt(288, 24) {
		t.Fatalf("SubTabStrip dims=%v, want (288,24)", dims.Size)
	}
}
