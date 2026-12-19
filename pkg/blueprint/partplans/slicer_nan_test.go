package partplans

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestSliceFoilRibsRejectsNonFiniteOffsetAndSparWidth(t *testing.T) {
	prof := []math3d.Vec2{
		{X: 1, Y: 0}, {X: 0.5, Y: 0.06}, {X: 0, Y: 0}, {X: 0.5, Y: -0.06},
	}
	// Non-finite OffsetXMM must skip the rib rather than emitting NaN contours.
	out := SliceFoilRibs([]FoilRibSpec{
		{Label: "BAD_OFF", ChordMM: 200, ProfilePts: prof, OffsetXMM: math.NaN(), OffsetYMM: 0},
		{Label: "BAD_SPAR", ChordMM: 200, ProfilePts: prof, FrontSparFrac: 0.25, RearSparFrac: math.NaN(), SparWidthMM: math.NaN()},
	})
	if len(out) == 0 {
		t.Fatalf("expected valid rib BAD_SPAR to emit OML + front spar cutout")
	}
	for _, c := range out {
		if c.Label == "BAD_OFF" {
			t.Fatalf("rib with NaN OffsetXMM should have been skipped")
		}
		for _, pt := range c.Points {
			if math.IsNaN(pt.X) || math.IsInf(pt.X, 0) || math.IsNaN(pt.Y) || math.IsInf(pt.Y, 0) {
				t.Fatalf("contour %q emitted non-finite point %+v", c.Label, pt)
			}
		}
	}
}
