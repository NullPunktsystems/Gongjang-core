package hlr

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func buildBenchHLRMesh(nx, ny int) []Tri3D {
	tris := make([]Tri3D, 0, nx*ny*2)
	for ix := 0; ix < nx; ix++ {
		for iy := 0; iy < ny; iy++ {
			x0, x1 := float64(ix)*0.2, float64(ix+1)*0.2
			y0, y1 := float64(iy)*0.2, float64(iy+1)*0.2
			z00 := 0.3 * math.Sin(x0*0.6) * math.Cos(y0*0.5)
			z10 := 0.3 * math.Sin(x1*0.6) * math.Cos(y0*0.5)
			z11 := 0.3 * math.Sin(x1*0.6) * math.Cos(y1*0.5)
			z01 := 0.3 * math.Sin(x0*0.6) * math.Cos(y1*0.5)
			v00 := math3d.Vec3{X: x0, Y: y0, Z: z00}
			v10 := math3d.Vec3{X: x1, Y: y0, Z: z10}
			v11 := math3d.Vec3{X: x1, Y: y1, Z: z11}
			v01 := math3d.Vec3{X: x0, Y: y1, Z: z01}
			tris = append(tris,
				Tri3D{A: v00, B: v10, C: v11},
				Tri3D{A: v00, B: v11, C: v01},
			)
		}
	}
	return tris
}

func BenchmarkHLRTopologyAnd4Views(b *testing.B) {
	tris := buildBenchHLRMesh(50, 50) // 5,000 triangles
	cams := []Camera{StandardCamera(ViewSide), StandardCamera(ViewTop), StandardCamera(ViewFront), StandardCamera(ViewIso)}
	opts := MeshHLROptions{IncludeHidden: true, SubSamples: 4}
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		mp := NewMeshProjector(tris)
		views := mp.ProjectViews(cams, opts)
		for _, segs := range views {
			sink += len(segs)
		}
	}
	if sink == 0 {
		b.Fatal("expected projected segments")
	}
}

func BenchmarkBuildMeshTopology5k(b *testing.B) {
	tris := buildBenchHLRMesh(50, 50)
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		topo := buildMeshTopology(tris)
		sink += len(topo)
	}
	if sink == 0 {
		b.Fatal("expected topology edges")
	}
}
