package components

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/gpu/headless"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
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

func TestStepPillSlideEaseAndZeroIdleWakeup(t *testing.T) {
	var key widget.Clickable
	var router input.Router
	var ops op.Ops
	t0 := time.Unix(2000, 0)
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Now:         t0,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(300, 30)},
	}
	// Initial frame snaps immediately with zero wakeup.
	x, w := stepPillSlide(gtx, &key, 0, 0, 80)
	if x != 0 || w != 80 {
		t.Fatalf("initial snap got (%d,%d), want (0,80)", x, w)
	}
	router.Frame(&ops)
	if _, ok := router.WakeupTime(); ok {
		t.Fatalf("initial idle frame must not schedule wakeup")
	}

	// Switch to tab 1 at t0+10ms -> midpoint at t0+90ms (80ms elapsed) should interpolate.
	ops.Reset()
	gtx.Now = t0.Add(10 * time.Millisecond)
	x0, _ := stepPillSlide(gtx, &key, 1, 100, 100)
	if x0 != 0 {
		t.Fatalf("start of slide expected x=0, got %d", x0)
	}
	router.Frame(&ops)

	ops.Reset()
	gtx.Now = t0.Add(90 * time.Millisecond)
	xMid, wMid := stepPillSlide(gtx, &key, 1, 100, 100)
	if xMid <= 50 || xMid >= 100 || wMid <= 80 || wMid >= 100 {
		t.Fatalf("midpoint easeOutCubic expected x in (50,100), w in (80,100), got (%d,%d)", xMid, wMid)
	}
	router.Frame(&ops)

	// After 160ms, animation settles cleanly with zero idle wakeup.
	var settledRouter input.Router
	ops.Reset()
	gtx.Source = settledRouter.Source()
	gtx.Now = t0.Add(200 * time.Millisecond)
	xEnd, wEnd := stepPillSlide(gtx, &key, 1, 100, 100)
	if xEnd != 100 || wEnd != 100 {
		t.Fatalf("settled slide expected (100,100), got (%d,%d)", xEnd, wEnd)
	}
	settledRouter.Frame(&ops)
	if _, ok := settledRouter.WakeupTime(); ok {
		t.Fatalf("settled slide must not schedule idle wakeup")
	}
}

func TestGlassSurfaceSnellLensCacheHitZeroAllocs(t *testing.T) {
	const W, H = 180, 64
	backdrop := image.NewRGBA(image.Rect(0, 0, 45, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 45; x++ {
			backdrop.SetRGBA(x, y, color.RGBA{R: 220, G: 130, B: 50, A: 255})
		}
	}
	th := theme.New()
	params := swrast.DefaultLiquidLensParams(true, true, th.Pal.GlassFillClear, 20)
	// Warm the cache for version 77.
	op1 := getCachedLiquidLensOp(backdrop, 77, image.Pt(W, H), image.Pt(0, 0), image.Pt(W, H), params, true)
	if op1.Size() != image.Pt(W, H) {
		t.Fatalf("expected lens ImageOp size (%d,%d), got %v", W, H, op1.Size())
	}
	allocs := testing.AllocsPerRun(50, func() {
		opHit := getCachedLiquidLensOp(backdrop, 77, image.Pt(W, H), image.Pt(0, 0), image.Pt(W, H), params, true)
		if opHit.Size() != image.Pt(W, H) {
			t.Fatalf("cache hit returned unexpected size %v", opHit.Size())
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on LiquidLens ImageOp cache hit, got %.1f", allocs)
	}

	// Verify headless GlassSurface renders refracted backdrop with 0 idle wakeups.
	win, err := headless.NewWindow(W, H)
	if err != nil {
		t.Fatalf("headless.NewWindow: %v", err)
	}
	defer win.Release()

	var router input.Router
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(W, H)),
	}
	paint.FillShape(gtx.Ops, color.NRGBA{R: 220, G: 130, B: 50, A: 255}, clip.Rect{Max: image.Pt(W, H)}.Op())
	GlassSurface(gtx, th, GlassOpts{
		Radius:           th.RadiusPill,
		Clear:            true,
		NoShadow:         true,
		BackdropImg:      backdrop,
		BackdropVersion:  77,
		BackdropFullSize: image.Pt(W, H),
		BackdropOffset:   image.Pt(0, 0),
	}, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(W, H)}
	})
	router.Frame(&ops)
	if _, ok := router.WakeupTime(); ok {
		t.Fatalf("GlassSurface Snell lens path must not schedule idle wakeup")
	}
	if err := win.Frame(&ops); err != nil {
		t.Fatalf("win.Frame: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("win.Screenshot: %v", err)
	}
	c := img.RGBAAt(W/2, H/2)
	if c.R <= c.B+20 || c.R < 50 {
		t.Fatalf("expected Snell LiquidLens orange backdrop bleed-through, got %+v", c)
	}

	// Verify backdrop==nil sculpted Fresnel lens path also caches with 0 allocs on hit.
	nilOp := getCachedLiquidLensOp(nil, 1, image.Pt(W, H), image.Point{}, image.Pt(W, H), params, false)
	if nilOp.Size() != image.Pt(W, H) {
		t.Fatalf("expected nil-backdrop lens ImageOp size (%d,%d), got %v", W, H, nilOp.Size())
	}
	nilAllocs := testing.AllocsPerRun(50, func() {
		hit := getCachedLiquidLensOp(nil, 1, image.Pt(W, H), image.Point{}, image.Pt(W, H), params, false)
		if hit.Size() != image.Pt(W, H) {
			t.Fatalf("nil-backdrop cache hit returned unexpected size %v", hit.Size())
		}
	})
	if nilAllocs != 0 {
		t.Fatalf("expected 0 allocs on nil-backdrop LiquidLens cache hit, got %.1f", nilAllocs)
	}
}

func TestFrameExternalBackdropLifecycle(t *testing.T) {
	ClearFrameBackdrop()
	defer ClearFrameBackdrop()

	h := &paint.ExternalImageHandle{Size: image.Pt(1280, 720)}
	vp := image.Rect(0, 28, 1280, 748)
	SetFrameExternalBackdrop(h, vp, 42)

	gotH, gotVP, gotVer := FrameExternalBackdrop()
	if gotH != h || gotVP != vp || gotVer != 42 {
		t.Fatalf("FrameExternalBackdrop = (%p, %v, %d), want (%p, %v, 42)", gotH, gotVP, gotVer, h, vp)
	}

	SetFrameExternalBackdrop(nil, image.Rectangle{}, 0)
	gotH, _, _ = FrameExternalBackdrop()
	if gotH != nil {
		t.Fatalf("expected nil handle after clearing external backdrop, got %v", gotH)
	}
}

func TestGlassActivePillAndConfirmModalUnifiedRadii(t *testing.T) {
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		activeFill := GlassActiveFill(th)
		hoverFill := GlassHoverFill(th)
		if dark && (activeFill.R != 255 || activeFill.A != 36 || hoverFill.A != 20) {
			t.Fatalf("dark GlassActiveFill/GlassHoverFill = %+v / %+v", activeFill, hoverFill)
		}
		if !dark && (activeFill.R != 0 || activeFill.A != 20 || hoverFill.A != 13) {
			t.Fatalf("light GlassActiveFill/GlassHoverFill = %+v / %+v", activeFill, hoverFill)
		}

		var router input.Router
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(640, 360)),
		}
		GlassActivePill(&ops, gtx, th, image.Rect(4, 3, 92, 31), 0, false)
		GlassActivePill(&ops, gtx, th, image.Rect(4, 3, 38, 37), 0, true)
		GlassHoverPill(&ops, th, image.Rect(96, 3, 180, 31), 0)

		var modal ConfirmModal
		dims, act := modal.Layout(gtx, th, ConfirmModalOpts{
			HeaderTitle:  "CONFIRMATION",
			BadgeLabel:   "UNSAVED",
			BadgeTone:    ToneCaution,
			Title:        "Unsaved Changes",
			Body:         "Discard unsaved edits before exiting?",
			ConfirmLabel: "Discard & Quit",
			CancelLabel:  "Cancel",
			Destructive:  true,
		})
		if act != ConfirmModalNone || dims.Size != image.Pt(640, 360) {
			t.Fatalf("dark=%v ConfirmModal unexpected dims=%v act=%v", dark, dims.Size, act)
		}
		router.Frame(&ops)
		if _, ok := router.WakeupTime(); ok {
			t.Fatalf("dark=%v GlassActivePill/ConfirmModal scheduled unexpected idle wakeup", dark)
		}
	}
}
