package gpuvk

import (
	"image"
	"image/color"
	"testing"
	"time"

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

	durs := make([]int64, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		opts.Camera.YawRad = cam.YawRad + float64(i)*0.01
		if _, err := r.Render(dst, sc, opts, 1); err != nil {
			b.Fatalf("Render: %v", err)
		}
		durs[i] = time.Since(t0).Nanoseconds()
	}
	reportFrameMetrics(b, durs)
	st := r.MemoryStats()
	if st.DeviceLocalBytes > 0 {
		b.ReportMetric(float64(st.DeviceLocalBytes)/(1024*1024), "vram_mb")
	}
}

func BenchmarkRender1440x900(b *testing.B)  { benchRenderResolution(b, 1440, 900) }
func BenchmarkRender1920x1080(b *testing.B) { benchRenderResolution(b, 1920, 1080) }
func BenchmarkRender2560x1440(b *testing.B) { benchRenderResolution(b, 2560, 1440) }
func BenchmarkRender3840x2160(b *testing.B) { benchRenderResolution(b, 3840, 2160) }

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

	durs := make([]int64, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		opts.DarkTheme = !opts.DarkTheme
		if _, err := r.Render(dst, sc, opts, 1); err != nil {
			b.Fatalf("Render: %v", err)
		}
		durs[i] = time.Since(t0).Nanoseconds()
	}
	reportFrameMetrics(b, durs)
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

func benchOrbitSpecsScaled(w, h, scale int) []benchOrbitGlassSpec {
	if scale < 1 {
		scale = 1
	}
	s := func(v int) int { return v * scale }
	sheetH := h - s(24)
	return []benchOrbitGlassSpec{
		{origin: image.Pt(w-s(12)-s(320), s(12)), size: image.Pt(s(320), sheetH), radius: float32(s(20)), clear: false},
		{origin: image.Pt(s(62), s(12)), size: image.Pt(s(240), sheetH), radius: float32(s(20)), clear: false},
		{origin: image.Pt(s(12), (h-s(310))/2), size: image.Pt(s(42), s(310)), radius: float32(s(21)), clear: true},
		{origin: image.Pt((w-s(420))/2, s(10)), size: image.Pt(s(420), s(34)), radius: float32(s(17)), clear: true},
		{origin: image.Pt(s(310), s(10)), size: image.Pt(s(180), s(34)), radius: float32(s(17)), clear: true},
		{origin: image.Pt(w-s(340)-s(190), s(10)), size: image.Pt(s(190), s(34)), radius: float32(s(17)), clear: true},
		{origin: image.Pt(w-s(340)-s(124), s(52)), size: image.Pt(s(116), s(134)), radius: float32(s(12)), clear: true},
		{origin: image.Pt(s(310), h-s(46)), size: image.Pt(s(150), s(34)), radius: float32(s(17)), clear: true},
		{origin: image.Pt((w-s(408))/2, h-s(46)), size: image.Pt(s(260), s(34)), radius: float32(s(17)), clear: true},
		{origin: image.Pt((w-s(408))/2+s(268), h-s(46)), size: image.Pt(s(140), s(34)), radius: float32(s(17)), clear: true},
	}
}

func benchLiveOrbitEndToEnd(b *testing.B, w, h, scale int) {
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
	specs := benchOrbitSpecsScaled(w, h, scale)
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

	durs := make([]int64, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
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
		durs[i] = time.Since(t0).Nanoseconds()
	}
	reportFrameMetrics(b, durs)
	st := r.MemoryStats()
	if st.DeviceLocalBytes > 0 {
		b.ReportMetric(float64(st.DeviceLocalBytes)/(1024*1024), "vram_mb")
	}
}

func BenchmarkLiveOrbitEndToEnd_900p(b *testing.B)  { benchLiveOrbitEndToEnd(b, 1440, 900, 1) }
func BenchmarkLiveOrbitEndToEnd_1080p(b *testing.B) { benchLiveOrbitEndToEnd(b, 1920, 1080, 1) }
func BenchmarkLiveOrbitEndToEnd_1440p(b *testing.B) { benchLiveOrbitEndToEnd(b, 2560, 1440, 1) }
func BenchmarkLiveOrbitEndToEnd_4K(b *testing.B)    { benchLiveOrbitEndToEnd(b, 3840, 2160, 2) }
