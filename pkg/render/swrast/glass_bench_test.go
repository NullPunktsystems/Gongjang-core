package swrast_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func makeSyntheticViewport(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	pix := img.Pix
	stride := img.Stride
	for y := 0; y < h; y++ {
		row := pix[y*stride : y*stride+w*4]
		for x := 0; x < w; x++ {
			off := x * 4
			grid := uint8(0)
			if x%48 == 0 || y%48 == 0 {
				grid = 90
			}
			row[off] = uint8((x*180)/max(w, 1)) + grid/2
			row[off+1] = uint8((y*140)/max(h, 1)) + grid/2
			row[off+2] = uint8(40+((x^y)&63)) + grid
			row[off+3] = 255
		}
	}
	return img
}

type benchGlassSpec struct {
	origin image.Point
	size   image.Point
	radius float32
	clear  bool
}

func apertureOrbitSpecs(w, h int) []benchGlassSpec {
	sheetH := h - 24
	return []benchGlassSpec{
		{origin: image.Pt(w-12-320, 12), size: image.Pt(320, sheetH), radius: 20, clear: false}, // RightInspector
		{origin: image.Pt(62, 12), size: image.Pt(240, sheetH), radius: 20, clear: false},       // LeftExplorer
		{origin: image.Pt(12, (h-310)/2), size: image.Pt(42, 310), radius: 21, clear: true},     // LeftRail
		{origin: image.Pt((w-420)/2, 10), size: image.Pt(420, 34), radius: 17, clear: true},     // WorkspacePill
		{origin: image.Pt(310, 10), size: image.Pt(180, 34), radius: 17, clear: true},           // TopLeftPill
		{origin: image.Pt(w-340-190, 10), size: image.Pt(190, 34), radius: 17, clear: true},     // TopRightPill
		{origin: image.Pt(w-340-124, 52), size: image.Pt(116, 134), radius: 12, clear: true},    // ViewCube
		{origin: image.Pt(310, h-46), size: image.Pt(150, 34), radius: 17, clear: true},         // BottomLeftPill
		{origin: image.Pt((w-408)/2, h-46), size: image.Pt(260, 34), radius: 17, clear: true},   // BottomCenterPill
		{origin: image.Pt((w-408)/2+268, h-46), size: image.Pt(140, 34), radius: 17, clear: true}, // BottomSecondaryPill
	}
}

func benchmarkLightFrosted(b *testing.B, w, h int) {
	src := makeSyntheticViewport(w, h)
	var cache swrast.BackdropBlurCache
	_ = cache.GetLightFrosted(src, 1)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = cache.GetLightFrosted(src, uint64(i+2))
	}
}

func BenchmarkLightFrosted_900p(b *testing.B)  { benchmarkLightFrosted(b, 1440, 900) }
func BenchmarkLightFrosted_1080p(b *testing.B) { benchmarkLightFrosted(b, 1920, 1080) }
func BenchmarkLightFrosted_1440p(b *testing.B) { benchmarkLightFrosted(b, 2560, 1440) }

func apertureFrostedRects(w, h int) []image.Rectangle {
	specs := apertureOrbitSpecs(w, h)
	rects := make([]image.Rectangle, 0, len(specs))
	for _, sp := range specs {
		if !sp.clear {
			rects = append(rects, image.Rectangle{Min: sp.origin, Max: sp.origin.Add(sp.size)})
		}
	}
	return rects
}

func benchmarkLightFrostedRegion(b *testing.B, w, h int) {
	src := makeSyntheticViewport(w, h)
	rects := apertureFrostedRects(w, h)
	var cache swrast.BackdropBlurCache
	_ = cache.GetLightFrostedForRects(src, 1, rects)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = cache.GetLightFrostedForRects(src, uint64(i+2), rects)
	}
}

func BenchmarkLightFrostedRegion_1080p(b *testing.B) { benchmarkLightFrostedRegion(b, 1920, 1080) }
func BenchmarkLightFrostedRegion_1440p(b *testing.B) { benchmarkLightFrostedRegion(b, 2560, 1440) }

func BenchmarkBlurredBackdrop_1080p(b *testing.B) {
	src := makeSyntheticViewport(1920, 1080)
	var cache swrast.BackdropBlurCache
	_ = cache.Get(src, 1)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = cache.Get(src, uint64(i+2))
	}
}

func benchmarkOrbitAllLenses(b *testing.B, w, h int) {
	sharp := makeSyntheticViewport(w, h)
	var blurCache swrast.BackdropBlurCache
	frosted := blurCache.GetLightFrosted(sharp, 1)
	fullSz := image.Pt(w, h)
	specs := apertureOrbitSpecs(w, h)
	reqs := make([]swrast.LiquidLensRequest, len(specs))
	regularTint := color.NRGBA{R: 18, G: 20, B: 27, A: 173}
	clearTint := color.NRGBA{R: 22, G: 24, B: 30, A: 118}
	for i, sp := range specs {
		tint := regularTint
		if sp.clear {
			tint = clearTint
		}
		bg := frosted
		if sp.clear {
			bg = sharp
		}
		reqs[i] = swrast.LiquidLensRequest{
			Backdrop: bg,
			FullSize: fullSz,
			Origin:   sp.origin,
			Size:     sp.size,
			Params:   swrast.DefaultLiquidLensParams(true, sp.clear, tint, sp.radius),
			Clear:    sp.clear,
		}
	}
	// Warm destination buffers.
	swrast.RenderLiquidLensesBatch(reqs)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		swrast.RenderLiquidLensesBatch(reqs)
	}
}

func BenchmarkOrbitAllLenses_900p(b *testing.B)  { benchmarkOrbitAllLenses(b, 1440, 900) }
func BenchmarkOrbitAllLenses_1080p(b *testing.B) { benchmarkOrbitAllLenses(b, 1920, 1080) }
func BenchmarkOrbitAllLenses_1440p(b *testing.B) { benchmarkOrbitAllLenses(b, 2560, 1440) }

func benchmarkOrbitBlurPlusLenses(b *testing.B, w, h int) {
	sharp := makeSyntheticViewport(w, h)
	var blurCache swrast.BackdropBlurCache
	var lensCache swrast.LiquidLensCache
	fullSz := image.Pt(w, h)
	specs := apertureOrbitSpecs(w, h)
	frostedRects := apertureFrostedRects(w, h)
	reqs := make([]swrast.LiquidLensRequest, len(specs))
	regularTint := color.NRGBA{R: 18, G: 20, B: 27, A: 173}
	clearTint := color.NRGBA{R: 22, G: 24, B: 30, A: 118}
	for i, sp := range specs {
		tint := regularTint
		if sp.clear {
			tint = clearTint
		}
		reqs[i] = swrast.LiquidLensRequest{
			FullSize: fullSz,
			Origin:   sp.origin,
			Size:     sp.size,
			Params:   swrast.DefaultLiquidLensParams(true, sp.clear, tint, sp.radius),
			Clear:    sp.clear,
		}
	}
	// Warm double-buffered cache slots (2 frames) before steady-state orbit timing.
	for warmVer := uint64(1); warmVer <= 2; warmVer++ {
		frosted := blurCache.GetLightFrostedForRects(sharp, warmVer, frostedRects)
		for j, sp := range specs {
			if sp.clear {
				reqs[j].Backdrop = sharp
			} else {
				reqs[j].Backdrop = frosted
			}
		}
		lensCache.GetBatch(warmVer, reqs)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ver := uint64(i + 3)
		frosted := blurCache.GetLightFrostedForRects(sharp, ver, frostedRects)
		for j, sp := range specs {
			if sp.clear {
				reqs[j].Backdrop = sharp
			} else {
				reqs[j].Backdrop = frosted
			}
		}
		lensCache.GetBatch(ver, reqs)
	}
}

func BenchmarkOrbitBlurPlusLenses_900p(b *testing.B)  { benchmarkOrbitBlurPlusLenses(b, 1440, 900) }
func BenchmarkOrbitBlurPlusLenses_1080p(b *testing.B) { benchmarkOrbitBlurPlusLenses(b, 1920, 1080) }
func BenchmarkOrbitBlurPlusLenses_1440p(b *testing.B) { benchmarkOrbitBlurPlusLenses(b, 2560, 1440) }
