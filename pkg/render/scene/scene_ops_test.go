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

func TestComputeSmoothNormals_AreaWeightedAndCreasePreserved(t *testing.T) {
	// Large horizontal face (area = 2.0, normal +Z) sharing an edge with:
	// (1) a tiny stretched sliver triangle tilted 30 deg (< 42 deg crease, area ~ 5e-4)
	// (2) a sharp vertical wall (90 deg > 42 deg crease, normal +Y)
	// (3) a degenerate zero-area sliver at (0,0,0)
	mb := &MeshBuffer{
		Positions: []float32{
			// Tri 0: large face in XY plane (0,0,0)-(2,0,0)-(0,2,0), normal (0,0,1), area=2.0
			0, 0, 0, 2, 0, 0, 0, 2, 0,
			// Tri 1: tiny sliver sharing (0,0,0) and (2,0,0), tilted 30 deg toward -Y
			0, 0, 0, 0.001, -0.0005, -0.000288675, 2, 0, 0,
			// Tri 2: 90-deg sharp vertical wall sharing (0,0,0)-(2,0,0), normal (0,-1,0)
			0, 0, 0, 0, 0, -2, 2, 0, 0,
			// Tri 3: degenerate zero-area triangle at (0,0,0)
			0, 0, 0, 0, 0, 0, 0, 0, 0,
		},
		Normals:     make([]float32, 12*3),
		Indices:     []uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11},
		ComponentID: []uint32{1, 1, 1, 1},
		PanelID:     []uint32{1, 2, 3, 4},
	}

	mb.ComputeSmoothNormals(42.0)

	// Corner 0 of Tri 0 (large face) must remain almost purely +Z despite the tilted sliver.
	nLarge := mb.SmoothNormals[0]
	if nLarge[2] < 0.999 {
		t.Fatalf("tiny stretched triangle corrupted adjacent large face normal: got %v, want ~[0,0,1]", nLarge)
	}

	// Corner 0 of Tri 2 (90-deg crease) must stay strictly split along -Y.
	nWall := mb.SmoothNormals[2*3]
	if nWall[1] > -0.999 || math.Abs(float64(nWall[2])) > 0.01 {
		t.Fatalf("90-deg crease normal bled across sharp edge: got %v, want [0,-1,0]", nWall)
	}

	// Degenerate Tri 3 must inherit valid finite neighbor normal rather than zero/NaN.
	nDeg := mb.SmoothNormals[3*3]
	l := math.Sqrt(float64(nDeg[0]*nDeg[0] + nDeg[1]*nDeg[1] + nDeg[2]*nDeg[2]))
	if math.IsNaN(l) || math.Abs(l-1.0) > 1e-4 {
		t.Fatalf("degenerate triangle received invalid normal %v (len=%v)", nDeg, l)
	}
}
