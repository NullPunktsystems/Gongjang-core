package pick_test

import (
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
