package gpuvk

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func makeBoxMeshForScratchTest(compID uint32, ox, oy, oz float32) *scene.MeshBuffer {
	mb := &scene.MeshBuffer{}
	// 8 corners of a 1x1x1 box
	pts := [8][3]float32{
		{ox, oy, oz}, {ox + 1, oy, oz}, {ox + 1, oy + 1, oz}, {ox, oy + 1, oz},
		{ox, oy, oz + 1}, {ox + 1, oy, oz + 1}, {ox + 1, oy + 1, oz + 1}, {ox, oy + 1, oz + 1},
	}
	for _, p := range pts {
		mb.Positions = append(mb.Positions, p[0], p[1], p[2])
	}
	tris := [12][3]uint32{
		{0, 2, 1}, {0, 3, 2},
		{4, 5, 6}, {4, 6, 7},
		{0, 1, 5}, {0, 5, 4},
		{2, 3, 7}, {2, 7, 6},
		{0, 4, 7}, {0, 7, 3},
		{1, 2, 6}, {1, 6, 5},
	}
	for _, tri := range tris {
		mb.Indices = append(mb.Indices, tri[0], tri[1], tri[2])
		mb.ComponentID = append(mb.ComponentID, compID)
	}
	mb.BBox = math3d.BBox3{
		Min: math3d.Vec3{X: float64(ox), Y: float64(oy), Z: float64(oz)},
		Max: math3d.Vec3{X: float64(ox + 1), Y: float64(oy + 1), Z: float64(oz + 1)},
	}
	return mb
}

func makeManyPartBenchScene() *scene.Scene {
	sc := &scene.Scene{
		Primary:      makeBoxMeshForScratchTest(1, 0, 0, 0),
		SelectedComp: 1,
	}
	sc.HardwareParts = make([]scene.MovingPartMesh, 40)
	for i := range sc.HardwareParts {
		sc.HardwareParts[i] = scene.MovingPartMesh{
			Mesh:     makeBoxMeshForScratchTest(uint32(1000+i), float32(i)*1.5, 0, 0),
			Role:     "hw_avionics",
			External: true,
		}
	}
	return sc
}

func TestBuildSceneGeometryReuseEquivalence(t *testing.T) {
	sc := makeManyPartBenchScene()
	opts := swrast.Options{
		Width:     640,
		Height:    360,
		Camera:    camera.DefaultIso(),
		Shading:   swrast.ShadingMatte,
		DarkTheme: true,
	}
	ref, _ := buildSceneGeometryWithEdges(sc, opts, ShadingPBR, nil)
	var scratch geomBuildScratch
	for iter := 0; iter < 3; iter++ {
		got, _ := buildSceneGeometryWithEdgesReuse(sc, opts, ShadingPBR, nil, &scratch)
		if len(got.opaqueVerts) != len(ref.opaqueVerts) {
			t.Fatalf("iter %d: opaqueVerts len %d != %d", iter, len(got.opaqueVerts), len(ref.opaqueVerts))
		}
		for i := range ref.opaqueVerts {
			if got.opaqueVerts[i] != ref.opaqueVerts[i] {
				t.Fatalf("iter %d: opaqueVerts[%d] mismatch", iter, i)
			}
		}
		if len(got.overlayLines) != len(ref.overlayLines) {
			t.Fatalf("iter %d: overlayLines len %d != %d", iter, len(got.overlayLines), len(ref.overlayLines))
		}
		if got.selLineStart != ref.selLineStart {
			t.Fatalf("iter %d: selLineStart %d != %d", iter, got.selLineStart, ref.selLineStart)
		}
	}
}

func BenchmarkBuildSceneGeometry_ManyPartsReuse(b *testing.B) {
	sc := makeManyPartBenchScene()
	opts := swrast.Options{
		Width:     640,
		Height:    360,
		Camera:    camera.DefaultIso(),
		Shading:   swrast.ShadingMatte,
		DarkTheme: true,
	}
	var scratch geomBuildScratch
	// Warm up scratch buffers once.
	_, _ = buildSceneGeometryWithEdgesReuse(sc, opts, ShadingPBR, nil, &scratch)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = buildSceneGeometryWithEdgesReuse(sc, opts, ShadingPBR, nil, &scratch)
	}
}
