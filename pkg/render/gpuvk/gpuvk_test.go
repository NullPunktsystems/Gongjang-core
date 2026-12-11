package gpuvk

import (
	"math"
	"testing"
)

func TestDefaultEmptyStudioGrid80mMajorMinor(t *testing.T) {
	t.Parallel()

	bb := defaultEmptyGridBBox()
	if bb.Min.X != -40 || bb.Max.X != 40 || bb.Min.Y != -40 || bb.Max.Y != 40 || bb.Min.Z != 0 || bb.Max.Z != 0 {
		t.Fatalf("defaultEmptyGridBBox() = %+v, want [-40..40, -40..40, 0]", bb)
	}

	lines, center := buildGroundGridLines(bb, true)
	if len(lines) < 320 {
		t.Fatalf("expected >= 320 vertices for 80m x 80m 1m/5m grid, got %d", len(lines))
	}
	if center[0] != 0 || center[1] != 0 {
		t.Fatalf("grid center = %v, want [0, 0, z]", center)
	}

	var sawMinor, sawMajor, sawAxis bool
	for i := 0; i < len(lines); i += 2 {
		v := lines[i]
		if math.Abs(float64(v.fadeRadius)-45.0*1.05) > 0.05 && math.Abs(float64(v.fadeRadius)-40.0*1.05) > 0.05 {
			t.Fatalf("unexpected fadeRadius=%v (expected halfExt*1.05)", v.fadeRadius)
		}
		switch {
		case v.a > 0.55:
			sawAxis = true
		case v.a > 0.25:
			sawMajor = true
		case v.a > 0.10:
			sawMinor = true
		}
	}
	if !sawMinor || !sawMajor || !sawAxis {
		t.Fatalf("grid missing contrast tiers: minor=%v major=%v axis=%v", sawMinor, sawMajor, sawAxis)
	}
}
