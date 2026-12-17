package swrast_test

import (
	"image"
	"image/color"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func TestClearBackgroundPureBlackRadialAndDaylightVellum(t *testing.T) {
	t.Parallel()

	fbDark := swrast.NewFramebuffer(64, 64)
	swrast.Render(fbDark, nil, swrast.Options{Camera: camera.DefaultIso(), DarkTheme: true})

	// Corner must be pure OLED black (#000000FF).
	corner := fbDark.Image.RGBAAt(0, 0)
	if corner != (color.RGBA{R: 0, G: 0, B: 0, A: 255}) {
		t.Fatalf("dark corner = %+v, want pure #000000FF", corner)
	}
	// Center must have subtle #090A0E radial lift.
	center := fbDark.Image.RGBAAt(32, 32)
	if center.R < 7 || center.R > 9 || center.G < 8 || center.G > 10 || center.B < 12 || center.B > 14 || center.A != 255 {
		t.Fatalf("dark center = %+v, want ~#090A0EFF", center)
	}

	fbLight := swrast.NewFramebuffer(64, 64)
	swrast.Render(fbLight, nil, swrast.Options{Camera: camera.DefaultIso(), DarkTheme: false})
	wantVellum := color.RGBA{R: 232, G: 230, B: 223, A: 255}
	if got := fbLight.Image.RGBAAt(0, 0); got != wantVellum {
		t.Fatalf("daylight corner = %+v, want %+v", got, wantVellum)
	}
	if got := fbLight.Image.RGBAAt(32, 32); got != wantVellum {
		t.Fatalf("daylight center = %+v, want %+v", got, wantVellum)
	}
}

func TestBlurredBackdropImageAndCache(t *testing.T) {
	if got := swrast.BlurredBackdropImage(nil); got != nil {
		t.Fatalf("BlurredBackdropImage(nil) = %v, want nil", got)
	}

	src := image.NewRGBA(image.Rect(0, 0, 128, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 128; x++ {
			if x < 64 {
				src.SetRGBA(x, y, color.RGBA{R: 200, G: 100, B: 40, A: 255})
			} else {
				src.SetRGBA(x, y, color.RGBA{R: 20, G: 40, B: 180, A: 255})
			}
		}
	}

	blur := swrast.BlurredBackdropImage(src)
	if blur == nil || blur.Bounds().Dx() != 32 || blur.Bounds().Dy() != 20 {
		t.Fatalf("BlurredBackdropImage bounds = %v, want 32x20", blur)
	}
	// Seam pixel should be blended between left orange and right blue.
	seam := blur.RGBAAt(16, 10)
	if seam.R <= 20 || seam.B <= 40 || seam.A != 255 {
		t.Fatalf("seam pixel not blurred as expected: %+v", seam)
	}

	var cache swrast.BackdropBlurCache
	first := cache.Get(src, 42)
	if first == nil || first.Bounds().Dx() != 32 || first.Bounds().Dy() != 20 {
		t.Fatalf("cache.Get initial bounds = %v, want 32x20", first)
	}
	second := cache.Get(src, 42)
	if second != first {
		t.Fatalf("cache.Get idle hit returned different image pointer")
	}

	// Idle cache hit must allocate 0 objects.
	allocs := testing.AllocsPerRun(20, func() {
		_ = cache.Get(src, 42)
	})
	if allocs != 0 {
		t.Fatalf("cache.Get idle hit allocs = %v, want 0", allocs)
	}

	// LightFrostedBackdropImage (1/2-res gentle 1-pass frost) + 0-alloc idle cache hit.
	light := swrast.LightFrostedBackdropImage(src)
	if light == nil || light.Bounds().Dx() != 64 || light.Bounds().Dy() != 40 {
		t.Fatalf("LightFrostedBackdropImage bounds = %v, want 64x40", light)
	}
	lf1 := cache.GetLightFrosted(src, 42)
	if lf1 == nil || lf1.Bounds().Dx() != 64 || lf1.Bounds().Dy() != 40 {
		t.Fatalf("cache.GetLightFrosted bounds = %v, want 64x40", lf1)
	}
	if lf2 := cache.GetLightFrosted(src, 42); lf2 != lf1 {
		t.Fatalf("cache.GetLightFrosted idle hit returned different pointer")
	}
	if lfAllocs := testing.AllocsPerRun(20, func() { _ = cache.GetLightFrosted(src, 42) }); lfAllocs != 0 {
		t.Fatalf("cache.GetLightFrosted idle hit allocs = %v, want 0", lfAllocs)
	}

	// Concurrent reads/updates must be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(v uint64) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				got := cache.Get(src, 42+v)
				if got == nil {
					t.Errorf("concurrent cache.Get returned nil")
				}
			}
		}(uint64(i))
	}
	wg.Wait()
}

func TestLightFrostedOddAndEvenExactness(t *testing.T) {
	t.Parallel()
	for _, sz := range []image.Point{{X: 144, Y: 90}, {X: 131, Y: 79}, {X: 3, Y: 5}} {
		src := image.NewRGBA(image.Rect(0, 0, sz.X, sz.Y))
		for y := 0; y < sz.Y; y++ {
			for x := 0; x < sz.X; x++ {
				src.SetRGBA(x, y, color.RGBA{
					R: uint8((x*37 + y*13) & 0xFF),
					G: uint8((x*11 + y*53) & 0xFF),
					B: uint8(((x ^ y) * 29) & 0xFF),
					A: 255,
				})
			}
		}
		got := swrast.LightFrostedBackdropImage(src)
		wantW, wantH := max(1, (sz.X+1)/2), max(1, (sz.Y+1)/2)
		if got == nil || got.Bounds().Dx() != wantW || got.Bounds().Dy() != wantH {
			t.Fatalf("size %v: got bounds %v, want %dx%d", sz, got, wantW, wantH)
		}
		// Reference scalar downsample + Kawase pass.
		half := image.NewRGBA(image.Rect(0, 0, wantW, wantH))
		for dy := 0; dy < wantH; dy++ {
			for dx := 0; dx < wantW; dx++ {
				var sr, sg, sb, cnt uint32
				for sy := dy * 2; sy < min(dy*2+2, sz.Y); sy++ {
					for sx := dx * 2; sx < min(dx*2+2, sz.X); sx++ {
						c := src.RGBAAt(sx, sy)
						sr += uint32(c.R)
						sg += uint32(c.G)
						sb += uint32(c.B)
						cnt++
					}
				}
				half.SetRGBA(dx, dy, color.RGBA{
					R: uint8((sr + cnt/2) / cnt),
					G: uint8((sg + cnt/2) / cnt),
					B: uint8((sb + cnt/2) / cnt),
					A: 255,
				})
			}
		}
		for y := 0; y < wantH; y++ {
			ym, yp := max(0, y-1), min(wantH-1, y+1)
			for x := 0; x < wantW; x++ {
				xm, xp := max(0, x-1), min(wantW-1, x+1)
				cC := half.RGBAAt(x, y)
				c0 := half.RGBAAt(xm, ym)
				c1 := half.RGBAAt(xp, ym)
				c2 := half.RGBAAt(xm, yp)
				c3 := half.RGBAAt(xp, yp)
				want := color.RGBA{
					R: uint8((uint32(cC.R)*2 + uint32(c0.R) + uint32(c1.R) + uint32(c2.R) + uint32(c3.R) + 3) / 6),
					G: uint8((uint32(cC.G)*2 + uint32(c0.G) + uint32(c1.G) + uint32(c2.G) + uint32(c3.G) + 3) / 6),
					B: uint8((uint32(cC.B)*2 + uint32(c0.B) + uint32(c1.B) + uint32(c2.B) + uint32(c3.B) + 3) / 6),
					A: 255,
				}
				if g := got.RGBAAt(x, y); g != want {
					t.Fatalf("size %v pixel (%d,%d): got %+v, want bit-exact %+v", sz, x, y, g, want)
				}
			}
		}
	}
}

func TestLightFrostedForRectsBitExactParity(t *testing.T) {
	t.Parallel()
	w, h := 640, 360
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			src.SetRGBA(x, y, color.RGBA{
				R: uint8((x*7 + y*3) & 0xFF),
				G: uint8((x*5 ^ y*11) & 0xFF),
				B: uint8((x*13 + y*17) & 0xFF),
				A: 255,
			})
		}
	}
	rects := []image.Rectangle{
		image.Rect(20, 12, 120, 348),
		image.Rect(500, 12, 628, 348),
	}
	full := swrast.LightFrostedBackdropImage(src)
	var cache swrast.BackdropBlurCache
	reg := cache.GetLightFrostedForRects(src, 1, rects)
	for _, r := range rects {
		x0, y0 := r.Min.X/2, r.Min.Y/2
		x1, y1 := (r.Max.X+1)/2, (r.Max.Y+1)/2
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if g, want := reg.RGBAAt(x, y), full.RGBAAt(x, y); g != want {
					t.Fatalf("region pixel (%d,%d): got %+v, want bit-exact %+v", x, y, g, want)
				}
			}
		}
	}
}

func TestLightFrostedForRectsSameVersionRectChange(t *testing.T) {
	w, h := 640, 360
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			src.SetRGBA(x, y, color.RGBA{
				R: uint8((x*7 + y*3 + 19) & 0xFF),
				G: uint8((x*5 ^ y*11 + 37) & 0xFF),
				B: uint8((x*13 + y*17 + 53) & 0xFF),
				A: 255,
			})
		}
	}
	full := swrast.LightFrostedBackdropImage(src)
	var cache swrast.BackdropBlurCache

	rectA := image.Rect(16, 12, 116, 348)
	rectB := image.Rect(500, 12, 624, 348)
	rectAResized := image.Rect(16, 12, 180, 348)

	// Initial call on idle sceneVersion=42 with only rectA.
	_ = cache.GetLightFrostedForRects(src, 42, []image.Rectangle{rectA})

	// Same sceneVersion=42, now adding rectB (e.g. toggling inspector sheet open on idle viewport).
	both := []image.Rectangle{rectA, rectB}
	reg := cache.GetLightFrostedForRects(src, 42, both)
	for _, r := range both {
		for y := r.Min.Y / 2; y < (r.Max.Y+1)/2; y++ {
			for x := r.Min.X / 2; x < (r.Max.X+1)/2; x++ {
				if g, want := reg.RGBAAt(x, y), full.RGBAAt(x, y); g != want {
					t.Fatalf("after adding rectB at same version (%d,%d): got %+v, want %+v", x, y, g, want)
				}
			}
		}
	}

	// Same sceneVersion=42, resizing rectA wider.
	resized := []image.Rectangle{rectAResized}
	reg2 := cache.GetLightFrostedForRects(src, 42, resized)
	for y := rectAResized.Min.Y / 2; y < (rectAResized.Max.Y+1)/2; y++ {
		for x := rectAResized.Min.X / 2; x < (rectAResized.Max.X+1)/2; x++ {
			if g, want := reg2.RGBAAt(x, y), full.RGBAAt(x, y); g != want {
				t.Fatalf("after resizing rectA at same version (%d,%d): got %+v, want %+v", x, y, g, want)
			}
		}
	}

	// True cache hit (same version + covered rect) must allocate 0 objects.
	allocs := testing.AllocsPerRun(20, func() {
		_ = cache.GetLightFrostedForRects(src, 42, resized)
	})
	if allocs != 0 {
		t.Fatalf("GetLightFrostedForRects cache hit allocs = %v, want 0", allocs)
	}
}

func TestLightFrostedForRectsOverlappingAndManyTilesRace(t *testing.T) {
	t.Parallel()
	// 1. Overlapping padded rects (20px apart < 2*28px pad) must merge and never race under -race.
	w, h := 1280, 720
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			src.SetRGBA(x, y, color.RGBA{
				R: uint8((x*3 + y*5) & 0xFF),
				G: uint8((x*7 ^ y*9) & 0xFF),
				B: uint8((x*11 + y*13) & 0xFF),
				A: 255,
			})
		}
	}
	full := swrast.LightFrostedBackdropImage(src)
	overlapRects := []image.Rectangle{
		image.Rect(40, 20, 200, 700),
		image.Rect(220, 20, 380, 700), // 20px gap -> padded half-rects overlap!
	}
	var cache swrast.BackdropBlurCache
	for iter := uint64(1); iter <= 4; iter++ {
		got := cache.GetLightFrostedForRects(src, iter, overlapRects)
		for _, r := range overlapRects {
			for y := r.Min.Y / 2; y < (r.Max.Y+1)/2; y++ {
				for x := r.Min.X / 2; x < (r.Max.X+1)/2; x++ {
					if g, want := got.RGBAAt(x, y), full.RGBAAt(x, y); g != want {
						t.Fatalf("overlap iter=%d (%d,%d): got %+v, want %+v", iter, x, y, g, want)
					}
				}
			}
		}
	}

	// 2. >64 tiles (6 tall disjoint strips on 2560x1600 -> 6 * 17 = 102 tiles at tileH=48)
	// must dynamically scale tileH so zero rects/rows are ever dropped.
	w2, h2 := 2560, 1600
	src2 := image.NewRGBA(image.Rect(0, 0, w2, h2))
	for y := 0; y < h2; y += 7 {
		for x := 0; x < w2; x += 7 {
			src2.SetRGBA(x, y, color.RGBA{R: 180, G: 110, B: 70, A: 255})
		}
	}
	full2 := swrast.LightFrostedBackdropImage(src2)
	manyRects := []image.Rectangle{
		image.Rect(20, 12, 100, h2-12),
		image.Rect(420, 12, 500, h2-12),
		image.Rect(820, 12, 900, h2-12),
		image.Rect(1220, 12, 1300, h2-12),
		image.Rect(1620, 12, 1700, h2-12),
		image.Rect(2440, 12, 2520, h2-12),
	}
	var cache2 swrast.BackdropBlurCache
	got2 := cache2.GetLightFrostedForRects(src2, 1, manyRects)
	for idx, r := range manyRects {
		for y := r.Min.Y / 2; y < (r.Max.Y+1)/2; y += 13 {
			for x := r.Min.X / 2; x < (r.Max.X+1)/2; x += 7 {
				if g, want := got2.RGBAAt(x, y), full2.RGBAAt(x, y); g != want {
					t.Fatalf("many-tiles rect=%d (%d,%d): got %+v, want %+v", idx, x, y, g, want)
				}
			}
		}
	}
}
