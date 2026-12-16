package gpuvk

import (
	"image"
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
