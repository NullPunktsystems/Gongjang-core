package cadexport

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/geom/mesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestPanelMeshToMMTrianglesAndBoxTrianglesMM(t *testing.T) {
	box := BoxTrianglesMM(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 1, Y: 2, Z: 3})
	if len(box) != 12 {
		t.Fatalf("expected 12 box triangles, got %d", len(box))
	}
	if bad := BoxTrianglesMM(math3d.Vec3{X: math.NaN()}, math3d.Vec3{X: 1, Y: 1, Z: 1}); len(bad) != 0 {
		t.Fatalf("expected nil for NaN box, got %d", len(bad))
	}

	ring0 := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 1}, {X: 0, Y: 0, Z: 1}}
	ring1 := []math3d.Vec3{{X: 1, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 1, Y: 1, Z: 1}, {X: 1, Y: 0, Z: 1}}
	pm := mesh.BuildClosedLoftMesh([][]math3d.Vec3{ring0, ring1}, 1, 0)
	tris := PanelMeshToMMTriangles(pm)
	if len(tris) < 12 {
		t.Fatalf("expected >=12 triangles from closed loft box, got %d", len(tris))
	}
}
