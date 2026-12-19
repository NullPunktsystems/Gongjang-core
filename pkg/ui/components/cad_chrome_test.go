package components

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestCADSurfaceDarkAndDaylightZeroIdleRedraws(t *testing.T) {
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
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
			opts CADSurfaceOpts
		}{
			{
				name: "default_panel",
				opts: CADSurfaceOpts{Padding: layout.UniformInset(unit.Dp(8))},
			},
			{
				name: "translucent_top_indicator",
				opts: CADSurfaceOpts{
					Radius:       th.RadiusCADControl,
					Translucent:  true,
					IndicatorTop: true,
					Hovered:      true,
				},
			},
			{
				name: "elevated_bottom_indicator_no_shadow",
				opts: CADSurfaceOpts{
					Elevated:        true,
					NoShadow:        true,
					IndicatorBottom: true,
				},
			},
		}

		for _, tc := range cases {
			ops.Reset()
			dims := CADSurface(gtx, th, tc.opts, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(160, 32)}
			})
			if dims.Size.X < 160 || dims.Size.Y < 32 {
				t.Fatalf("dark=%v %s: unexpected dims %v", dark, tc.name, dims.Size)
			}
			router.Frame(&ops)
			if _, ok := router.WakeupTime(); ok {
				t.Fatalf("dark=%v %s: CADSurface scheduled unexpected idle wakeup", dark, tc.name)
			}
		}
	}
}

func TestSegmentedControlAutoFitNarrowInspectorNoClip(t *testing.T) {
	th := theme.New()
	labels := []string{"Props", "Airfoil", "Paint", "Moving", "Phys"}
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(280, 30)},
	}

	widths, padX := computeFullWidthSegmentWidths(gtx, th, labels, 0, 278, 24, unit.Dp(6))
	if len(widths) != len(labels) {
		t.Fatalf("got %d widths, want %d", len(widths), len(labels))
	}
	sum := 0
	for i, w := range widths {
		if w <= 0 {
			t.Fatalf("segment %d (%q) got non-positive width %d", i, labels[i], w)
		}
		sum += w
	}
	if sum != 278 {
		t.Fatalf("sum of segment widths = %d, want 278", sum)
	}
	if padX <= 0 {
		t.Fatalf("expected positive padX, got %v", padX)
	}

	clicks := make([]widget.Clickable, len(labels))
	dims := SegmentedControl(gtx, th, labels, 0, clicks, SegmentedOpts{
		FullWidth:    true,
		HeightDp:     unit.Dp(26),
		IndicatorTop: true,
	}, nil)
	if dims.Size.X != 280 || dims.Size.Y != 26 {
		t.Fatalf("unexpected dims %v, want 280x26", dims.Size)
	}
}

func TestSubTabStripAutoFitNarrowInspectorNoOverflow(t *testing.T) {
	th := theme.New()
	labels := []string{"Props", "Airfoil", "Paint", "Moving", "Phys"}
	clicks := make([]widget.Clickable, len(labels))
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(280, 24)),
	}
	dims := SubTabStrip(gtx, th, clicks, labels, 0, nil)
	if dims.Size.X != 280 || dims.Size.Y != 24 {
		t.Fatalf("unexpected dims %v, want 280x24", dims.Size)
	}
	if st := tabOverflowStateFor(clicks); st != nil && st.Open {
		t.Fatalf("expected no overflow popup open for 5 compact inspector tabs at 280dp")
	}
}

func TestFrameBackdropAndGlassDropdown(t *testing.T) {
	defer ClearFrameBackdrop()
	bg := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for i := 0; i < len(bg.Pix); i += 4 {
		bg.Pix[i+0] = 40
		bg.Pix[i+1] = 110
		bg.Pix[i+2] = 190
		bg.Pix[i+3] = 255
	}
	SetFrameBackdropVersion(bg, image.Rect(0, 28, 320, 228), 7)
	fb := FrameBackdrop()
	if fb.Img != bg || fb.Version != 7 || fb.ViewportRect != image.Rect(0, 28, 320, 228) {
		t.Fatalf("unexpected FrameBackdrop: %+v", fb)
	}

	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(220, 160)),
	}
	st := &MenuDropdownState{}
	dims := MenuDropdownWithStateAt(gtx, th, 200, []MenuItem{
		{Label: "New Aircraft", Shortcut: "Ctrl+N"},
		{Label: "Open...", Shortcut: "Ctrl+O"},
	}, st, image.Pt(12, 32))
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		t.Fatalf("MenuDropdownWithStateAt returned empty dims: %v", dims.Size)
	}

	ClearFrameBackdrop()
	if got := FrameBackdrop(); got.Img != nil {
		t.Fatalf("expected cleared FrameBackdrop, got %+v", got)
	}
}
