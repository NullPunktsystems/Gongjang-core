package gpuvk

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func makeTwoTriangleWedge(dihedralDeg float64) *scene.MeshBuffer {
	rad := dihedralDeg * math.Pi / 180.0
	// Shared edge along Y from (0,0,0) to (0,1,0).
	// Triangle 0 lies on Z=0 plane: normal = (0, 0, 1).
	// Triangle 1 is tilted by dihedralDeg around the Y axis so its normal is
	// (-sin(rad), 0, cos(rad)), giving dot(n0, n1) = cos(rad).
	x2 := float32(math.Cos(rad))
	z2 := float32(math.Sin(rad))
	return &scene.MeshBuffer{
		Positions: []float32{
			// Tri 0: (-1,0,0), (0,0,0), (0,1,0) -> normal (0,0,1)
			-1, 0, 0,
			0, 0, 0,
			0, 1, 0,
			// Tri 1: (0,0,0), (x2,0,z2), (0,1,0) -> normal (-sin,0,cos)
			0, 0, 0,
			x2, 0, z2,
			0, 1, 0,
		},
		Indices:     []uint32{0, 1, 2, 3, 4, 5},
		ComponentID: []uint32{1, 1},
		PanelID:     []uint32{1, 2},
	}
}

func dot3f(a, b [3]float32) float64 {
	return float64(a[0])*float64(b[0]) + float64(a[1])*float64(b[1]) + float64(a[2])*float64(b[2])
}

func TestDefaultCreaseAngleMatchesCADEdges42Deg(t *testing.T) {
	t.Parallel()

	if defaultCreaseAngleDeg != 42.0 {
		t.Fatalf("defaultCreaseAngleDeg = %v, want 42.0", defaultCreaseAngleDeg)
	}
	if defaultCreaseAngleDeg != DefaultCADCreaseAngleDeg {
		t.Fatalf("defaultCreaseAngleDeg (%v) != DefaultCADCreaseAngleDeg (%v)", defaultCreaseAngleDeg, DefaultCADCreaseAngleDeg)
	}

	// 35 deg dihedral is below 42 deg (and above old 28 deg): shared edge must be smoothed.
	smoothWedge := makeTwoTriangleWedge(35.0)
	smoothN := computeAutoSplitSmoothNormals(smoothWedge, defaultCreaseAngleDeg)
	if len(smoothN) != 2 {
		t.Fatalf("expected 2 triangle normal sets, got %d", len(smoothN))
	}
	// Shared vertex (0,0,0) is corner 1 of tri 0 and corner 0 of tri 1.
	if d := dot3f(smoothN[0][1], smoothN[1][0]); d < 0.9999 {
		t.Fatalf("35 deg dihedral should weld/smooth under 42 deg threshold, got dot=%.6f (n0=%v, n1=%v)",
			d, smoothN[0][1], smoothN[1][0])
	}

	// 50 deg dihedral exceeds 42 deg: shared edge must split cleanly.
	sharpWedge := makeTwoTriangleWedge(50.0)
	sharpN := computeAutoSplitSmoothNormals(sharpWedge, defaultCreaseAngleDeg)
	if len(sharpN) != 2 {
		t.Fatalf("expected 2 triangle normal sets, got %d", len(sharpN))
	}
	wantDot := math.Cos(50.0 * math.Pi / 180.0)
	if d := dot3f(sharpN[0][1], sharpN[1][0]); math.Abs(d-wantDot) > 1e-3 {
		t.Fatalf("50 deg dihedral should split under 42 deg threshold, got dot=%.6f, want ~%.6f", d, wantDot)
	}
}
