package swrast_test

import (
	"image"
	"image/color"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func TestRenderLiquidLensRefractionAndDirectionalRim(t *testing.T) {
	t.Parallel()

	// High-contrast vertical stripe backdrop: bright orange on the left, dark blue on the right.
	backdrop := image.NewRGBA(image.Rect(0, 0, 128, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 128; x++ {
			if x < 64 {
				backdrop.SetRGBA(x, y, color.RGBA{R: 220, G: 110, B: 40, A: 255})
			} else {
				backdrop.SetRGBA(x, y, color.RGBA{R: 15, G: 30, B: 140, A: 255})
			}
		}
	}

	tint := color.NRGBA{R: 18, G: 20, B: 26, A: 140}
	p := swrast.DefaultLiquidLensParams(true, true, tint, 16)
	out := swrast.RenderLiquidLens(nil, backdrop, image.Pt(128, 64), image.Pt(16, 12), image.Pt(96, 40), p)
	if out == nil || out.Bounds().Dx() != 96 || out.Bounds().Dy() != 40 {
		t.Fatalf("unexpected lens bounds: %v", out)
	}

	// Exterior corner pixel (outside rounded rect) must be fully transparent.
	if corner := out.RGBAAt(0, 0); corner.A != 0 {
		t.Fatalf("exterior corner alpha = %d, want 0", corner.A)
	}

	// Interior pixels must refract/composite the underlying backdrop color (left warmer than right).
	leftMid := out.RGBAAt(24, 20)
	rightMid := out.RGBAAt(72, 20)
	if leftMid.A != 255 || rightMid.A != 255 {
		t.Fatalf("interior alpha unexpected: left=%d right=%d", leftMid.A, rightMid.A)
	}
	if leftMid.R <= rightMid.R || rightMid.B <= leftMid.B {
		t.Fatalf("expected left interior warmer than right: left=%+v right=%+v", leftMid, rightMid)
	}

	// Directional Fresnel rim with lightAngle=-120deg: top-left rim must be brighter than flat interior
	// and brighter than the side/bottom-left rim facing perpendicular to the light.
	flat := swrast.RenderLiquidLens(nil, image.NewRGBA(image.Rect(0, 0, 64, 64)),
		image.Pt(64, 64), image.Pt(8, 8), image.Pt(48, 48),
		swrast.DefaultLiquidLensParams(true, true, color.NRGBA{R: 18, G: 20, B: 26, A: 173}, 14))
	topRim := flat.RGBAAt(24, 1)
	botRim := flat.RGBAAt(24, 46)
	center := flat.RGBAAt(24, 24)
	if topRim.R <= center.R {
		t.Fatalf("top rim (%+v) should be brighter than interior (%+v)", topRim, center)
	}
	if topRim.R <= botRim.R {
		t.Fatalf("top rim (%+v) facing -120deg key light should be brighter than bottom rim (%+v)", topRim, botRim)
	}

	// Edge refraction test: near the left rim of a lens placed right on a step edge,
	// convex Snell's Law bends the sample inward toward the center.
	stepBg := image.NewRGBA(image.Rect(0, 0, 100, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 100; x++ {
			if x >= 24 {
				stepBg.SetRGBA(x, y, color.RGBA{R: 240, G: 240, B: 240, A: 255})
			} else {
				stepBg.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 0, A: 255})
			}
		}
	}
	noTint := swrast.DefaultLiquidLensParams(true, true, color.NRGBA{A: 0}, 12)
	noTint.Specular = 0
	refr := swrast.RenderLiquidLens(nil, stepBg, image.Pt(100, 40), image.Pt(20, 4), image.Pt(60, 32), noTint)
	// Pixel x=2 inside lens is at screen x=22 (black in stepBg), but inward bend pulls white from x>=24!
	bentPx := refr.RGBAAt(2, 16)
	if bentPx.R < 80 {
		t.Fatalf("expected inward Snell refraction at rim pixel (screen x=22 -> bright x>=24), got %+v", bentPx)
	}

	// Nil-backdrop studio ambient mode must still render sculpted directional Fresnel glass.
	nilLens := swrast.RenderLiquidLens(nil, nil, image.Pt(100, 40), image.Pt(0, 0), image.Pt(64, 40),
		swrast.DefaultLiquidLensParams(true, false, color.NRGBA{R: 18, G: 20, B: 27, A: 138}, 14))
	if nilLens == nil || nilLens.RGBAAt(32, 1).R <= nilLens.RGBAAt(32, 20).R {
		t.Fatalf("nil-backdrop lens missing sculpted Fresnel top rim: top=%+v center=%+v", nilLens.RGBAAt(32, 1), nilLens.RGBAAt(32, 20))
	}
}

func TestLiquidLensCacheZeroAllocsAndLRU(t *testing.T) {
	backdrop := image.NewRGBA(image.Rect(0, 0, 64, 64))
	p := swrast.DefaultLiquidLensParams(true, true, color.NRGBA{R: 20, G: 22, B: 28, A: 140}, 16)
	var cache swrast.LiquidLensCache

	first := cache.Get(backdrop, 7, image.Pt(256, 256), image.Pt(12, 12), image.Pt(120, 34), p, true)
	if first == nil {
		t.Fatalf("cache.Get returned nil")
	}
	second := cache.Get(backdrop, 7, image.Pt(256, 256), image.Pt(12, 12), image.Pt(120, 34), p, true)
	if second != first {
		t.Fatalf("cache.Get idle hit returned different *image.RGBA")
	}

	allocs := testing.AllocsPerRun(20, func() {
		_ = cache.Get(backdrop, 7, image.Pt(256, 256), image.Pt(12, 12), image.Pt(120, 34), p, true)
	})
	if allocs != 0 {
		t.Fatalf("cache.Get idle hit allocs = %v, want 0", allocs)
	}

	// Evict beyond 32 slots and verify concurrent race safety.
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(base int) {
			defer wg.Done()
			for i := 0; i < 16; i++ {
				got := cache.Get(backdrop, uint64(10+base*16+i), image.Pt(256, 256), image.Pt(i, 12), image.Pt(64, 34), p, true)
				if got == nil {
					t.Errorf("concurrent cache.Get returned nil")
				}
			}
		}(g)
	}
	wg.Wait()

	// Steady-state interactive orbit (new backdropVersion every frame across 10 distinct widget sizes)
	// must reuse matching-size double-buffered RGBA backing arrays with 0 heap allocations.
	sizes := []image.Point{
		{X: 320, Y: 400}, {X: 240, Y: 400}, {X: 42, Y: 180}, {X: 220, Y: 34}, {X: 160, Y: 34},
		{X: 150, Y: 34}, {X: 116, Y: 134}, {X: 130, Y: 34}, {X: 190, Y: 34}, {X: 110, Y: 34},
	}
	fullBg := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for ver := uint64(100); ver <= 101; ver++ {
		for _, sz := range sizes {
			_ = cache.Get(fullBg, ver, image.Pt(640, 480), image.Pt(12, 12), sz, p, true)
		}
	}
	nextVer := uint64(102)
	orbitAllocs := testing.AllocsPerRun(10, func() {
		nextVer++
		for _, sz := range sizes {
			_ = cache.Get(fullBg, nextVer, image.Pt(640, 480), image.Pt(12, 12), sz, p, true)
		}
	})
	if orbitAllocs != 0 {
		t.Fatalf("steady-state interactive orbit allocs = %.1f, want 0", orbitAllocs)
	}
}

func TestRenderLiquidLensesBatchBitExactParityDarkAndDaylight(t *testing.T) {
	t.Parallel()
	w, h := 640, 360
	sharp := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sharp.SetRGBA(x, y, color.RGBA{
				R: uint8((x*9 + y*5) & 0xFF),
				G: uint8((x*3 ^ y*13) & 0xFF),
				B: uint8((x*11 + y*7) & 0xFF),
				A: 255,
			})
		}
	}
	frosted := swrast.LightFrostedBackdropImage(sharp)
	fullSz := image.Pt(w, h)

	for _, dark := range []bool{true, false} {
		regularTint := color.NRGBA{R: 18, G: 20, B: 27, A: 173}
		clearTint := color.NRGBA{R: 22, G: 24, B: 30, A: 118}
		if !dark {
			regularTint = color.NRGBA{R: 248, G: 250, B: 255, A: 184}
			clearTint = color.NRGBA{R: 248, G: 250, B: 255, A: 148}
		}
		reqs := []swrast.LiquidLensRequest{
			{Backdrop: frosted, FullSize: fullSz, Origin: image.Pt(12, 12), Size: image.Pt(140, 336), Params: swrast.DefaultLiquidLensParams(dark, false, regularTint, 20), Clear: false},
			{Backdrop: frosted, FullSize: fullSz, Origin: image.Pt(w-172, 12), Size: image.Pt(160, 336), Params: swrast.DefaultLiquidLensParams(dark, false, regularTint, 20), Clear: false},
			{Backdrop: sharp, FullSize: fullSz, Origin: image.Pt(180, 10), Size: image.Pt(240, 34), Params: swrast.DefaultLiquidLensParams(dark, true, clearTint, 17), Clear: true},
			{Backdrop: sharp, FullSize: fullSz, Origin: image.Pt(220, h-46), Size: image.Pt(180, 34), Params: swrast.DefaultLiquidLensParams(dark, true, clearTint, 17), Clear: true},
		}
		var cache swrast.LiquidLensCache
		cache.GetBatch(1, reqs)
		for i, r := range reqs {
			ref := swrast.RenderLiquidLens(nil, r.Backdrop, r.FullSize, r.Origin, r.Size, r.Params)
			if r.Dst == nil || len(r.Dst.Pix) != len(ref.Pix) {
				t.Fatalf("dark=%v req=%d: mismatched output dimensions", dark, i)
			}
			for k := range ref.Pix {
				if r.Dst.Pix[k] != ref.Pix[k] {
					t.Fatalf("dark=%v req=%d byte %d: got %d, want bit-exact %d", dark, i, k, r.Dst.Pix[k], ref.Pix[k])
				}
			}
		}
	}
}
