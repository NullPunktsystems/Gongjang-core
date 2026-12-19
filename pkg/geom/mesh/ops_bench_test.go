package mesh

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func makeBenchPanelMesh(grid int) *PanelMesh {
	verts := make([]math3d.Vec3, 0, (grid+1)*(grid+1))
	for j := 0; j <= grid; j++ {
		for i := 0; i <= grid; i++ {
			verts = append(verts, math3d.Vec3{
				X: float64(i) * 0.1,
				Y: float64(j) * 0.1,
				Z: 0.05 * math.Sin(float64(i+j)*0.2),
			})
		}
	}
	nf := grid * grid
	pm := &PanelMesh{
		Vertices:  verts,
		Faces:     make([][4]uint32, 0, nf),
		FaceIsTri: make([]bool, nf),
		Normals:   make([]math3d.Vec3, nf),
		Areas:     make([]float64, nf),
	}
	stride := uint32(grid + 1)
	for j := uint32(0); j < uint32(grid); j++ {
		for i := uint32(0); i < uint32(grid); i++ {
			v0 := j*stride + i
			pm.Faces = append(pm.Faces, [4]uint32{v0, v0 + 1, v0 + stride + 1, v0 + stride})
		}
	}
	RecomputeFaceNormalsAndAreas(pm)
	return pm
}

func BenchmarkRecomputeFaceNormalsAndAreas_4k(b *testing.B) {
	pm := makeBenchPanelMesh(64)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		RecomputeFaceNormalsAndAreas(pm)
	}
}

func BenchmarkRotateMeshRodrigues_4k(b *testing.B) {
	pm := makeBenchPanelMesh(64)
	orig := math3d.Vec3{X: 1, Y: 2, Z: 0}
	axis := math3d.Vec3{X: 0, Y: 1, Z: 0.25}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := RotateMeshRodrigues(pm, orig, axis, 0.45)
		if len(out.Vertices) != len(pm.Vertices) {
			b.Fatal("unexpected vertex count")
		}
	}
}

func BenchmarkInsetClosedRing2D_64(b *testing.B) {
	ring := make([][2]float64, 64)
	for i := range ring {
		a := 2.0 * math.Pi * float64(i) / 64.0
		ring[i] = [2]float64{math.Cos(a), math.Sin(a)}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := InsetClosedRing2D(ring, 0.05)
		if len(out) != 64 {
			b.Fatalf("got %d", len(out))
		}
	}
}
