package scene

import (
	"image/color"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestSceneOpsMergeTransformSliceAndWireframe(t *testing.T) {
	a := &MeshBuffer{
		Positions:   []float32{0, 0, 0, 2, 0, 0, 0, 2, 0},
		Normals:     []float32{0, 0, 1, 0, 0, 1, 0, 0, 1},
		Indices:     []uint32{0, 1, 2},
		ComponentID: []uint32{1},
		PanelID:     []uint32{1},
	}
	b := TransformBuffer(a, math3d.Vec3{Z: 1}, math3d.Vec3{}, math3d.Vec3{X: 1, Y: 1, Z: 1})

	merged := MergeBuffers(a, b)
	if merged.TriangleCount() != 2 {
		t.Fatalf("merged triangles = %d, want 2", merged.TriangleCount())
	}
	bb := ComputeBounds(a, b)
	if math.Abs(bb.Max.Z-1.0) > 1e-5 || math.Abs(bb.Max.X-2.0) > 1e-5 {
		t.Fatalf("unexpected ComputeBounds: %+v", bb)
	}

	RecalcSmoothNormals(merged, 42.0)
	if len(merged.SmoothNormals) != 6 {
		t.Fatalf("SmoothNormals len = %d, want 6", len(merged.SmoothNormals))
	}

	// Slice at X=1 cuts both triangles -> 2 segments.
	segs := SliceMeshByPlane(merged, math3d.Vec3{X: 1}, math3d.Vec3{X: 1}, color.RGBA{R: 232, G: 111, B: 58, A: 255})
	if len(segs) != 2 {
		t.Fatalf("SliceMeshByPlane expected 2 segments, got %d", len(segs))
	}

	wire := BuildWireframeEdges(merged, color.RGBA{R: 200, G: 200, B: 200, A: 255})
	if len(wire) != 6 {
		t.Fatalf("BuildWireframeEdges expected 6 edges, got %d", len(wire))
	}
}
