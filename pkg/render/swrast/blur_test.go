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
