package pick_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func buildGridMesh(cols, rows int) *scene.MeshBuffer {
	nTris := cols * rows
	positions := make([]float32, 0, nTris*9)
	indices := make([]uint32, 0, nTris*3)
	compIDs := make([]uint32, nTris)
	panelIDs := make([]uint32, nTris)
	bbox := math3d.EmptyBBox3()

	for r := range rows {
		for c := range cols {
			t := r*cols + c
			x0, y0 := float32(c), float32(r)
			base := uint32(len(positions) / 3)
			positions = append(positions,
				x0, y0, 0,
				x0+0.9, y0, 0,
				x0, y0+0.9, 0,
			)
			indices = append(indices, base, base+1, base+2)
			compIDs[t] = uint32(1 + (r % 5))
			panelIDs[t] = uint32(t)
			bbox.Expand(math3d.Vec3{X: float64(x0), Y: float64(y0), Z: 0})
			bbox.Expand(math3d.Vec3{X: float64(x0 + 0.9), Y: float64(y0 + 0.9), Z: 0})
		}
	}
	return &scene.MeshBuffer{
		Positions:   positions,
		Indices:     indices,
		ComponentID: compIDs,
		PanelID:     panelIDs,
		BBox:        bbox,
	}
}

func TestMeshBVHDifferentialParity(t *testing.T) {
	mesh := buildGridMesh(32, 32)
	bvh := pick.BuildMeshBVH(mesh)

	dirs := []math3d.Vec3{
		{X: 0, Y: 0, Z: -1},
		{X: 0.15, Y: -0.1, Z: -1},
		{X: -0.2, Y: 0.25, Z: -1},
		{X: 1, Y: 0, Z: 0},
	}
	for i := range 64 {
		ox := float64((i*7)%32) + 0.2
		oy := float64((i*13)%32) + 0.2
		origin := math3d.Vec3{X: ox, Y: oy, Z: 4.0}
		dir := dirs[i%len(dirs)]
		want := pick.RayMesh(mesh, origin, dir)
		got := bvh.Raycast(origin, dir)
		if got.Found != want.Found {
			t.Fatalf("ray %d Found=%v want %v", i, got.Found, want.Found)
		}
		if got.Found {
			if got.TriangleIdx != want.TriangleIdx || got.ComponentID != want.ComponentID || got.PanelID != want.PanelID {
				t.Fatalf("ray %d hit=%+v want %+v", i, got, want)
			}
			if math.Abs(got.Distance-want.Distance) > 1e-9 {
				t.Fatalf("ray %d dist=%v want %v", i, got.Distance, want.Distance)
			}
		}
	}
}

func BenchmarkRayMesh_Small256(b *testing.B) {
	mesh := buildGridMesh(16, 16)
	orig := math3d.Vec3{X: 8.2, Y: 8.2, Z: 5.0}
	dir := math3d.Vec3{X: 0, Y: 0, Z: -1}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		hit := pick.RayMesh(mesh, orig, dir)
		if !hit.Found {
			b.Fatal("expected hit")
		}
	}
}

func BenchmarkMeshBVH_Small256(b *testing.B) {
	mesh := buildGridMesh(16, 16)
	bvh := pick.BuildMeshBVH(mesh)
	orig := math3d.Vec3{X: 8.2, Y: 8.2, Z: 5.0}
	dir := math3d.Vec3{X: 0, Y: 0, Z: -1}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		hit := bvh.Raycast(orig, dir)
		if !hit.Found {
			b.Fatal("expected hit")
		}
	}
}

func BenchmarkRayMesh_Large4096(b *testing.B) {
	mesh := buildGridMesh(64, 64)
	orig := math3d.Vec3{X: 32.2, Y: 32.2, Z: 5.0}
	dir := math3d.Vec3{X: 0, Y: 0, Z: -1}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		hit := pick.RayMesh(mesh, orig, dir)
		if !hit.Found {
			b.Fatal("expected hit")
		}
	}
}

func BenchmarkMeshBVH_Large4096(b *testing.B) {
	mesh := buildGridMesh(64, 64)
	bvh := pick.BuildMeshBVH(mesh)
	orig := math3d.Vec3{X: 32.2, Y: 32.2, Z: 5.0}
	dir := math3d.Vec3{X: 0, Y: 0, Z: -1}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		hit := bvh.Raycast(orig, dir)
		if !hit.Found {
			b.Fatal("expected hit")
		}
	}
}
