package swrast_test

import (
	"math"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func buildSWRASTBenchScene32k() *scene.Scene {
	const nx, ny = 128, 128 // 32,768 triangles
	nTris := nx * ny * 2
	mb := &scene.MeshBuffer{
		Positions:   make([]float32, 0, nTris*9),
		Indices:     make([]uint32, 0, nTris*3),
		ComponentID: make([]uint32, 0, nTris),
	}
	triIdx := 0
	for ix := range nx {
		for iy := range ny {
			x0, x1 := float32(ix), float32(ix+1)
			y0, y1 := float32(iy), float32(iy+1)
			z00 := float32(0.2 * math.Sin(float64(ix)*0.3))
			z10 := float32(0.2 * math.Sin(float64(ix+1)*0.3))
			comp := uint32(1)
			if ix >= nx/2 {
				comp = 2
			}
			base0 := uint32(triIdx * 3)
			mb.Positions = append(mb.Positions,
				x0, y0, z00,
				x1, y0, z10,
				x1, y1, z10,
			)
			mb.Indices = append(mb.Indices, base0, base0+1, base0+2)
			mb.ComponentID = append(mb.ComponentID, comp)
			triIdx++

			base1 := uint32(triIdx * 3)
			mb.Positions = append(mb.Positions,
				x0, y0, z00,
				x1, y1, z10,
				x0, y1, z00,
			)
			mb.Indices = append(mb.Indices, base1, base1+1, base1+2)
			mb.ComponentID = append(mb.ComponentID, comp)
			triIdx++
		}
	}
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(28.0)
	return &scene.Scene{
		Primary: mb,
		CompNames: map[uint32]string{
			1: "fuselage",
			2: "main_wing",
		},
	}
}

func BenchmarkSWRASTOrbitEdges_1080p(b *testing.B) {
	sc := buildSWRASTBenchScene32k()
	cam := camera.DefaultIso()
	fb := swrast.NewFramebuffer(1920, 1080)
	opts := swrast.Options{
		Width:       1920,
		Height:      1080,
		Camera:      cam,
		Shading:     swrast.ShadingWireframeHLR,
		DarkTheme:   true,
		ShowTriad:   true,
		ShowMarkers: true,
	}
	// Warm internal scratch buffers (tileBins, triBuf, depthOne).
	swrast.Render(fb, sc, opts)

	durs := make([]int64, b.N)
	b.ReportAllocs()
	cpuBefore := processCPUTimeSec()
	wallBefore := time.Now()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		opts.Camera.YawRad = cam.YawRad + float64(i)*0.01
		swrast.Render(fb, sc, opts)
		durs[i] = time.Since(t0).Nanoseconds()
	}
	wallSec := time.Since(wallBefore).Seconds()
	cpuAfter := processCPUTimeSec()
	reportFrameMetrics(b, durs)
	if wallSec > 0 && cpuAfter >= cpuBefore {
		b.ReportMetric(((cpuAfter-cpuBefore)/wallSec)*100.0, "cpu_pct")
	}
}
