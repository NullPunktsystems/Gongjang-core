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

func TestComputeSmoothNormals_HollowShellSeamAndRimSplit(t *testing.T) {
	// Build an open hollow cylinder along X in [0, 2] with outer radius 1.0,
	// inner radius 0.9, N=32 radial segments, flat 90-deg annular rims at X=0 and X=2.
	const n = 32
	const rOut, rIn = 1.0, 0.9
	const x0, x1 = 0.0, 2.0

	mb := &MeshBuffer{}
	addTri := func(a, b, c [3]float64, tag uint32) {
		base := uint32(len(mb.Positions) / 3)
		mb.Positions = append(mb.Positions,
			float32(a[0]), float32(a[1]), float32(a[2]),
			float32(b[0]), float32(b[1]), float32(b[2]),
			float32(c[0]), float32(c[1]), float32(c[2]),
		)
		mb.Normals = append(mb.Normals, 0, 0, 1, 0, 0, 1, 0, 0, 1)
		mb.Indices = append(mb.Indices, base, base+1, base+2)
		mb.ComponentID = append(mb.ComponentID, 1)
		mb.PanelID = append(mb.PanelID, tag)
	}

	// tag: 1 = outer wall, 2 = inner wall, 3 = front rim (-X), 4 = aft rim (+X)
	for i := 0; i < n; i++ {
		iNext := (i + 1) % n
		a0 := 2.0 * math.Pi * float64(i) / float64(n)
		a1 := 2.0 * math.Pi * float64(iNext) / float64(n)
		c0, s0 := math.Cos(a0), math.Sin(a0)
		c1, s1 := math.Cos(a1), math.Sin(a1)

		o00 := [3]float64{x0, rOut * c0, rOut * s0}
		o01 := [3]float64{x0, rOut * c1, rOut * s1}
		o10 := [3]float64{x1, rOut * c0, rOut * s0}
		o11 := [3]float64{x1, rOut * c1, rOut * s1}

		in00 := [3]float64{x0, rIn * c0, rIn * s0}
		in01 := [3]float64{x0, rIn * c1, rIn * s1}
		in10 := [3]float64{x1, rIn * c0, rIn * s0}
		in11 := [3]float64{x1, rIn * c1, rIn * s1}

		// Outer wall (outward CCW): (o00, o01, o11) & (o00, o11, o10) -> normal +(0, cos, sin)
		addTri(o00, o01, o11, 1)
		addTri(o00, o11, o10, 1)

		// Inner wall (inward CCW): reversed winding -> normal -(0, cos, sin)
		addTri(in00, in11, in01, 2)
		addTri(in00, in10, in11, 2)

		// Front annular rim at x0 (normal -X)
		addTri(o00, in00, in01, 3)
		addTri(o00, in01, o01, 3)

		// Aft annular rim at x1 (normal +X)
		addTri(o10, o11, in11, 4)
		addTri(o10, in11, in10, 4)
	}

	RecalcSmoothNormals(mb, 0)

	// Verify every outer, inner, and rim triangle normal polarity and strict separation.
	var outerSeamStart, outerSeamEnd [3]float32
	var innerSeamStart, innerSeamEnd [3]float32
	for tri := 0; tri < mb.TriangleCount(); tri++ {
		tag := mb.PanelID[tri]
		for k := 0; k < 3; k++ {
			cIdx := tri*3 + k
			nrm := mb.SmoothNormals[cIdx]
			vIdx := int(mb.Indices[cIdx]) * 3
			py, pz := float64(mb.Positions[vIdx+1]), float64(mb.Positions[vIdx+2])
			rLen := math.Hypot(py, pz)
			ry, rz := py/rLen, pz/rLen

			switch tag {
			case 1: // outer wall: strictly radial outward, zero axial bleed from rim
				dot := float64(nrm[1])*ry + float64(nrm[2])*rz
				if dot < 0.99 || math.Abs(float64(nrm[0])) > 1e-3 {
					t.Fatalf("outer wall normal corrupted (tri=%d k=%d): got %v (radial dot=%.4f)", tri, k, nrm, dot)
				}
			case 2: // inner wall: strictly radial inward, zero outer-wall or rim bleed
				dot := -(float64(nrm[1])*ry + float64(nrm[2])*rz)
				if dot < 0.99 || math.Abs(float64(nrm[0])) > 1e-3 {
					t.Fatalf("inner wall normal corrupted (tri=%d k=%d): got %v (inward dot=%.4f)", tri, k, nrm, dot)
				}
			case 3: // front rim: strictly -X
				if nrm[0] > -0.999 {
					t.Fatalf("front rim normal bled across 90-deg edge (tri=%d k=%d): got %v", tri, k, nrm)
				}
			case 4: // aft rim: strictly +X
				if nrm[0] < 0.999 {
					t.Fatalf("aft rim normal bled across 90-deg edge (tri=%d k=%d): got %v", tri, k, nrm)
				}
			}
		}
		// Record seam normals at i=0 (tri 0 corner 0) and i=n-1 (tri (n-1)*8 corner 1) for outer/inner walls.
		if tri == 0 {
			outerSeamStart = mb.SmoothNormals[0]
		}
		if tri == (n-1)*8 {
			outerSeamEnd = mb.SmoothNormals[tri*3+1]
		}
		if tri == 2 {
			innerSeamStart = mb.SmoothNormals[tri*3]
		}
		if tri == (n-1)*8+2 {
			innerSeamEnd = mb.SmoothNormals[tri*3+2]
		}
	}

	outerSeamDot := outerSeamStart[0]*outerSeamEnd[0] + outerSeamStart[1]*outerSeamEnd[1] + outerSeamStart[2]*outerSeamEnd[2]
	if outerSeamDot < 0.9999 {
		t.Fatalf("outer closed-loop seam discontinuity: start=%v end=%v dot=%.6f", outerSeamStart, outerSeamEnd, outerSeamDot)
	}
	innerSeamDot := innerSeamStart[0]*innerSeamEnd[0] + innerSeamStart[1]*innerSeamEnd[1] + innerSeamStart[2]*innerSeamEnd[2]
	if innerSeamDot < 0.9999 {
		t.Fatalf("inner closed-loop seam discontinuity: start=%v end=%v dot=%.6f", innerSeamStart, innerSeamEnd, innerSeamDot)
	}
}
