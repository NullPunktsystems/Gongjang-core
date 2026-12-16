package pick_test

import (
	"math"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func TestRayMeshOutOfBoundsIndicesSafe(t *testing.T) {
	t.Parallel()

	mesh := &scene.MeshBuffer{
		Positions: []float32{0, 0, 0, 1, 0, 0, 0, 1, 0},
		Indices:   []uint32{0, 1, 999}, // out-of-bounds vertex index
	}
	hit := pick.RayMesh(mesh, math3d.Vec3{X: 0.2, Y: 0.2, Z: 1}, math3d.Vec3{X: 0, Y: 0, Z: -1})
	if hit.Found {
		t.Fatalf("expected no hit on out-of-bounds triangle, got %+v", hit)
	}

	if empty := pick.RayMesh(nil, math3d.Vec3{}, math3d.Vec3{Z: -1}); empty.Found {
		t.Fatal("expected no hit on nil mesh")
	}
}

func TestEncodeDecodePickID24NoWrap(t *testing.T) {
	t.Parallel()

	panels := []uint32{0, 65534, 65535, 65536, 100000, 16777215}
	for _, p := range panels {
		encoded := pick.EncodePickID24(42, p)
		comp, gotPanel := pick.DecodePickID24(encoded)
		if comp != 42 || gotPanel != p {
			t.Fatalf("EncodePickID24(42, %d) decoded to (%d, %d)", p, comp, gotPanel)
		}
	}
}

func TestPickMeshOver65535TrianglesAndConcurrentBVH(t *testing.T) {
	t.Parallel()

	const nTris = 70000
	const targetTri = 66123
	const cols = 300

	positions := make([]float32, 0, nTris*9)
	indices := make([]uint32, 0, nTris*3)
	compIDs := make([]uint32, nTris)
	panelIDs := make([]uint32, nTris)
	bbox := math3d.EmptyBBox3()

	for i := 0; i < nTris; i++ {
		col := float32(i % cols)
		row := float32(i / cols)
		base := uint32(i * 3)
		v0 := math3d.Vec3{X: float64(col), Y: float64(row), Z: 0}
		v1 := math3d.Vec3{X: float64(col) + 0.8, Y: float64(row), Z: 0}
		v2 := math3d.Vec3{X: float64(col), Y: float64(row) + 0.8, Z: 0}
		positions = append(positions,
			float32(v0.X), float32(v0.Y), float32(v0.Z),
			float32(v1.X), float32(v1.Y), float32(v1.Z),
			float32(v2.X), float32(v2.Y), float32(v2.Z),
		)
		indices = append(indices, base, base+1, base+2)
		compIDs[i] = 7
		panelIDs[i] = uint32(i)
		bbox.Expand(v0)
		bbox.Expand(v1)
		bbox.Expand(v2)
	}

	mesh := &scene.MeshBuffer{
		Positions:   positions,
		Indices:     indices,
		ComponentID: compIDs,
		PanelID:     panelIDs,
		BBox:        bbox,
	}

	tCol := float64(targetTri % cols)
	tRow := float64(targetTri / cols)
	origin := math3d.Vec3{X: tCol + 0.2, Y: tRow + 0.2, Z: 5.0}
	dir := math3d.Vec3{X: 0, Y: 0, Z: -1}

	linHit := pick.RayMesh(mesh, origin, dir)
	if !linHit.Found || linHit.TriangleIdx != targetTri || linHit.PanelID != targetTri || linHit.ComponentID != 7 {
		t.Fatalf("RayMesh >65535 tri hit = %+v, want tri=%d panel=%d comp=7", linHit, targetTri, targetTri)
	}

	bvh := pick.BuildMeshBVH(mesh)
	if bvh.TriangleCount() != nTris {
		t.Fatalf("BVH TriangleCount = %d, want %d", bvh.TriangleCount(), nTris)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hit := bvh.Raycast(origin, dir)
			if !hit.Found || hit.TriangleIdx != targetTri || hit.PanelID != targetTri || hit.ComponentID != 7 {
				t.Errorf("BVH Raycast hit = %+v, want tri=%d panel=%d comp=7", hit, targetTri, targetTri)
			}
			if math.Abs(hit.Distance-5.0) > 1e-6 {
				t.Errorf("BVH Raycast distance = %v, want 5.0", hit.Distance)
			}
		}()
	}
	wg.Wait()
}
