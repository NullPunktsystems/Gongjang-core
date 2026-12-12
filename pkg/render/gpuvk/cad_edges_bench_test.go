package gpuvk

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func buildBenchGridTriangles(nx, ny int) []CADTriangle {
	tris := make([]CADTriangle, 0, nx*ny*2)
	for ix := range nx {
		for iy := range ny {
			x0, x1 := float32(ix), float32(ix+1)
			y0, y1 := float32(iy), float32(iy+1)
			z00 := float32(0.2 * math.Sin(float64(ix)*0.3))
			z10 := float32(0.2 * math.Sin(float64(ix+1)*0.3))
			v00 := [3]float32{x0, y0, z00}
			v10 := [3]float32{x1, y0, z10}
			v11 := [3]float32{x1, y1, z10}
			v01 := [3]float32{x0, y1, z00}
			comp := uint32(1)
			if ix >= nx/2 {
				comp = 2
			}
			tris = append(tris,
				CADTriangle{V0: v00, V1: v10, V2: v11, ComponentID: comp},
				CADTriangle{V0: v00, V1: v11, V2: v01, ComponentID: comp},
			)
		}
	}
	return tris
}

func buildBenchMeshBuffer(nx, ny int) *scene.MeshBuffer {
	tris := buildBenchGridTriangles(nx, ny)
	mb := &scene.MeshBuffer{
		Positions:   make([]float32, 0, len(tris)*9),
		Indices:     make([]uint32, 0, len(tris)*3),
		ComponentID: make([]uint32, 0, len(tris)),
	}
	for i, tr := range tris {
		base := uint32(i * 3)
		mb.Positions = append(mb.Positions,
			tr.V0[0], tr.V0[1], tr.V0[2],
			tr.V1[0], tr.V1[1], tr.V1[2],
			tr.V2[0], tr.V2[1], tr.V2[2],
		)
		mb.Indices = append(mb.Indices, base, base+1, base+2)
		mb.ComponentID = append(mb.ComponentID, tr.ComponentID)
	}
	return mb
}

func BenchmarkExtractCADEdges(b *testing.B) {
	tris := buildBenchGridTriangles(40, 40) // 3,200 triangles
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		edges := ExtractCADHardEdges(tris, DefaultCADCreaseAngleDeg)
		sink += len(edges)
	}
	if sink == 0 {
		b.Fatal("expected non-empty extracted edges")
	}
}

func BenchmarkExtractMeshCADHardEdges(b *testing.B) {
	mb := buildBenchMeshBuffer(40, 40) // 3,200 triangles
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		edges := ExtractMeshCADHardEdges(mb, DefaultCADCreaseAngleDeg)
		sink += len(edges)
	}
	if sink == 0 {
		b.Fatal("expected non-empty extracted edges")
	}
}
