package loft

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestRevolutionLawsAndStations(t *testing.T) {
	t.Parallel()

	const (
		lengthM = 0.60
		baseDia = 0.16
		rBase   = 0.08
	)
	laws := []string{LawVonKarman, LawTangentOgive, LawSecantOgive, LawConical}
	for _, law := range laws {
		secs := BuildRevolutionStations(law, lengthM, baseDia, 19)
		if len(secs) != 19 {
			t.Fatalf("law %q: len(secs) = %d, want 19", law, len(secs))
		}
		if secs[0].StationX != 0 || secs[0].Diameter != 0 {
			t.Errorf("law %q: nose tip = %+v, want (0, 0)", law, secs[0])
		}
		last := secs[len(secs)-1]
		if math.Abs(last.StationX-lengthM) > 1e-9 || math.Abs(last.Diameter-baseDia) > 1e-6 {
			t.Errorf("law %q: base = %+v, want (%.3f, %.3f)", law, last, lengthM, baseDia)
		}
		for i := 1; i < len(secs); i++ {
			if secs[i].StationX <= secs[i-1].StationX {
				t.Errorf("law %q: non-monotonic station X at %d", law, i)
			}
			if secs[i].Diameter < secs[i-1].Diameter-1e-9 {
				t.Errorf("law %q: diameter decreased at %d: %.6f < %.6f", law, i, secs[i].Diameter, secs[i-1].Diameter)
			}
		}
		mid := RevolutionRadiusAt(law, 0.5*lengthM, lengthM, rBase)
		if mid <= 0 || mid >= rBase {
			t.Errorf("law %q: midpoint radius = %.6f out of (0, %.4f)", law, mid, rBase)
		}
	}

	// Verify exact conical midpoint radius = 0.5 * rBase.
	if got := RevolutionRadiusAt(LawConical, 0.5*lengthM, lengthM, rBase); math.Abs(got-0.5*rBase) > 1e-9 {
		t.Errorf("conical midpoint = %.9f, want %.9f", got, 0.5*rBase)
	}
	// Verify non-finite inputs return 0 cleanly.
	if got := RevolutionRadiusAt(LawVonKarman, math.NaN(), lengthM, rBase); got != 0 {
		t.Errorf("NaN x returned %v, want 0", got)
	}
}

func TestRadialRollAnglesAndXAxisRotation(t *testing.T) {
	t.Parallel()

	if got := RadialRollAnglesDeg(1); len(got) != 1 || got[0] != 0 {
		t.Fatalf("RadialRollAnglesDeg(1) = %v, want [0]", got)
	}
	got3 := RadialRollAnglesDeg(3)
	if len(got3) != 3 || math.Abs(got3[1]-120) > 1e-9 || math.Abs(got3[2]-240) > 1e-9 {
		t.Fatalf("RadialRollAnglesDeg(3) = %v, want [0 120 240]", got3)
	}
	got4 := RadialRollAnglesDeg(4)
	if len(got4) != 4 || math.Abs(got4[1]-90) > 1e-9 || math.Abs(got4[2]-180) > 1e-9 || math.Abs(got4[3]-270) > 1e-9 {
		t.Fatalf("RadialRollAnglesDeg(4) = %v, want [0 90 180 270]", got4)
	}

	p := math3d.Vec3{X: 2.5, Y: 1.0, Z: 0.0}
	rot90 := RotatePointAroundXAxisDeg(p, 2.5, 90.0)
	if math.Abs(rot90.X-2.5) > 1e-9 || math.Abs(rot90.Y) > 1e-9 || math.Abs(rot90.Z-1.0) > 1e-9 {
		t.Errorf("RotatePointAroundXAxisDeg(90) = %+v, want (2.5, 0, 1)", rot90)
	}
}

func TestEulerRotationAndMirrorY(t *testing.T) {
	t.Parallel()

	pivot := math3d.Vec3{X: 1, Y: 0, Z: 0}
	p := math3d.Vec3{X: 2, Y: 0, Z: 0}
	// +90 deg Yaw about Z maps (+1, 0, 0) -> (0, +1, 0) around pivot (1, 0, 0) => (1, 1, 0).
	yaw90 := RotatePointAboutEulerDeg(p, pivot, math3d.Vec3{Z: 90})
	if math.Abs(yaw90.X-1) > 1e-9 || math.Abs(yaw90.Y-1) > 1e-9 || math.Abs(yaw90.Z) > 1e-9 {
		t.Errorf("Yaw +90 deg = %+v, want (1, 1, 0)", yaw90)
	}

	mp := MirrorPointY(math3d.Vec3{X: 1, Y: 2.5, Z: -0.5})
	if mp != (math3d.Vec3{X: 1, Y: -2.5, Z: -0.5}) {
		t.Errorf("MirrorPointY = %+v", mp)
	}

	ring := []math3d.Vec3{
		{X: 0, Y: 0, Z: 1},
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: 0, Z: -1},
		{X: 0, Y: -1, Z: 0},
	}
	mir := MirrorRingY(ring)
	if len(mir) != 4 || mir[0] != (math3d.Vec3{X: 0, Y: 0, Z: 1}) || mir[1] != (math3d.Vec3{X: 0, Y: 1, Z: 0}) {
		t.Errorf("MirrorRingY unexpected winding: %+v", mir)
	}
}
