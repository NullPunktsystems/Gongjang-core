package components

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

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
