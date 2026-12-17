package gpuvk

import (
	"image"
	"image/color"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func buildBenchScene32k() *scene.Scene {
	mb := buildBenchMeshBuffer(128, 128) // 32,768 triangles
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(DefaultCADCreaseAngleDeg)
	return &scene.Scene{
		Primary: mb,
		CompNames: map[uint32]string{
			1: "fuselage",
			2: "main_wing",
		},
	}
}

func benchRenderResolution(b *testing.B, w, h int) {
	if !Available() {
		b.Skip("Vulkan unavailable")
	}
	r, err := New()
	if err != nil {
		b.Fatalf("gpuvk.New: %v", err)
	}
	defer r.Close()

	sc := buildBenchScene32k()
	cam := camera.DefaultIso()
	opts := swrast.Options{
		Width:       w,
		Height:      h,
		Camera:      cam,
		Shading:     swrast.ShadingMatte,
		DarkTheme:   true,
		ShowTriad:   true,
		ShowMarkers: true,
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	// Warm up VBO upload and targets.
	if _, err := r.Render(dst, sc, opts, 1); err != nil {
		b.Fatalf("warmup Render: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		opts.Camera.YawRad = cam.YawRad + float64(i)*0.01
		if _, err := r.Render(dst, sc, opts, 1); err != nil {
			b.Fatalf("Render: %v", err)
		}
	}
}

func BenchmarkRender1440x900(b *testing.B)  { benchRenderResolution(b, 1440, 900) }
func BenchmarkRender1920x1080(b *testing.B) { benchRenderResolution(b, 1920, 1080) }
func BenchmarkRender2560x1440(b *testing.B) { benchRenderResolution(b, 2560, 1440) }

func BenchmarkRenderThemeToggle1440x900(b *testing.B) {
	if !Available() {
		b.Skip("Vulkan unavailable")
	}
	r, err := New()
	if err != nil {
		b.Fatalf("gpuvk.New: %v", err)
	}
	defer r.Close()

	sc := buildBenchScene32k()
	opts := swrast.Options{
		Width:       1440,
		Height:      900,
		Camera:      camera.DefaultIso(),
		Shading:     swrast.ShadingMatte,
		DarkTheme:   true,
		ShowTriad:   true,
		ShowMarkers: true,
	}
	dst := image.NewRGBA(image.Rect(0, 0, 1440, 900))
	if _, err := r.Render(dst, sc, opts, 1); err != nil {
		b.Fatalf("warmup Render: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		opts.DarkTheme = !opts.DarkTheme
		if _, err := r.Render(dst, sc, opts, 1); err != nil {
			b.Fatalf("Render: %v", err)
		}
	}
}

func BenchmarkBuildSceneGeometry32k(b *testing.B) {
	sc := buildBenchScene32k()
	opts := swrast.Options{
		Shading:   swrast.ShadingMatte,
		DarkTheme: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		g := buildSceneGeometryWithMode(sc, opts, ShadingCADWithEdges)
		sink += len(g.opaqueVerts) + len(g.overlayLines)
	}
	if sink == 0 {
		b.Fatal("empty geometry")
	}
}

type benchOrbitGlassSpec struct {
	origin image.Point
	size   image.Point
	radius float32
	clear  bool
}

func benchOrbitSpecs(w, h int) []benchOrbitGlassSpec {
	sheetH := h - 24
	return []benchOrbitGlassSpec{
		{origin: image.Pt(w-12-320, 12), size: image.Pt(320, sheetH), radius: 20, clear: false},
		{origin: image.Pt(62, 12), size: image.Pt(240, sheetH), radius: 20, clear: false},
		{origin: image.Pt(12, (h-310)/2), size: image.Pt(42, 310), radius: 21, clear: true},
		{origin: image.Pt((w-420)/2, 10), size: image.Pt(420, 34), radius: 17, clear: true},
		{origin: image.Pt(310, 10), size: image.Pt(180, 34), radius: 17, clear: true},
		{origin: image.Pt(w-340-190, 10), size: image.Pt(190, 34), radius: 17, clear: true},
		{origin: image.Pt(w-340-124, 52), size: image.Pt(116, 134), radius: 12, clear: true},
		{origin: image.Pt(310, h-46), size: image.Pt(150, 34), radius: 17, clear: true},
		{origin: image.Pt((w-408)/2, h-46), size: image.Pt(260, 34), radius: 17, clear: true},
		{origin: image.Pt((w-408)/2+268, h-46), size: image.Pt(140, 34), radius: 17, clear: true},
	}
}

func benchLiveOrbitEndToEnd(b *testing.B, w, h int) {
	if !Available() {
		b.Skip("Vulkan unavailable")
	}
	r, err := New()
	if err != nil {
		b.Fatalf("gpuvk.New: %v", err)
	}
	defer r.Close()

	sc := buildBenchScene32k()
	cam := camera.DefaultIso()
	opts := swrast.Options{
		Width:       w,
		Height:      h,
		Camera:      cam,
		Shading:     swrast.ShadingMatte,
		DarkTheme:   true,
		ShowTriad:   true,
		ShowMarkers: true,
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	fullSz := image.Pt(w, h)
	specs := benchOrbitSpecs(w, h)
	frostedRects := make([]image.Rectangle, 0, 2)
	reqs := make([]swrast.LiquidLensRequest, len(specs))
	regularTint := color.NRGBA{R: 18, G: 20, B: 27, A: 173}
	clearTint := color.NRGBA{R: 22, G: 24, B: 30, A: 118}
	for i, sp := range specs {
		tint := regularTint
		if sp.clear {
			tint = clearTint
		} else {
			frostedRects = append(frostedRects, image.Rectangle{Min: sp.origin, Max: sp.origin.Add(sp.size)})
		}
		reqs[i] = swrast.LiquidLensRequest{
			FullSize: fullSz,
			Origin:   sp.origin,
			Size:     sp.size,
			Params:   swrast.DefaultLiquidLensParams(true, sp.clear, tint, sp.radius),
			Clear:    sp.clear,
		}
	}

	var blurCache swrast.BackdropBlurCache
	var lensCache swrast.LiquidLensCache
	// Warm Vulkan targets + double-buffered glass caches.
	for warmVer := uint64(1); warmVer <= 2; warmVer++ {
		if _, err := r.Render(dst, sc, opts, 1); err != nil {
			b.Fatalf("warmup Render: %v", err)
		}
		frosted := blurCache.GetLightFrostedForRects(dst, warmVer, frostedRects)
		for j, sp := range specs {
			if sp.clear {
				reqs[j].Backdrop = dst
			} else {
				reqs[j].Backdrop = frosted
			}
		}
		lensCache.GetBatch(warmVer, reqs)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		opts.Camera.YawRad = cam.YawRad + float64(i)*0.01
		if _, err := r.Render(dst, sc, opts, 1); err != nil {
			b.Fatalf("Render: %v", err)
		}
		ver := uint64(i + 3)
		frosted := blurCache.GetLightFrostedForRects(dst, ver, frostedRects)
		for j, sp := range specs {
			if sp.clear {
				reqs[j].Backdrop = dst
			} else {
				reqs[j].Backdrop = frosted
			}
		}
		lensCache.GetBatch(ver, reqs)
	}
}

func BenchmarkLiveOrbitEndToEnd_900p(b *testing.B)  { benchLiveOrbitEndToEnd(b, 1440, 900) }
func BenchmarkLiveOrbitEndToEnd_1080p(b *testing.B) { benchLiveOrbitEndToEnd(b, 1920, 1080) }
func BenchmarkLiveOrbitEndToEnd_1440p(b *testing.B) { benchLiveOrbitEndToEnd(b, 2560, 1440) }
