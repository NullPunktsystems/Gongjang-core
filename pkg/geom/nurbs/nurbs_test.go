package nurbs

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestRationalQuarterCircleExactness(t *testing.T) {
	c := ExactUnitQuarterCircle()
	for i := 0; i <= 20; i++ {
		u := float64(i) / 20.0
		p, d1 := c.EvalDeriv(u)
		if math.Abs(p.Norm()-1.0) > 1e-14 {
			t.Fatalf("u=%g: radius=%g, want 1.0", u, p.Norm())
		}
		// Tangent must be orthogonal to radius vector
		if math.Abs(p.Dot(d1)) > 1e-13 {
			t.Fatalf("u=%g: p.Dot(d1)=%g, want 0", u, p.Dot(d1))
		}
	}
}

func TestLoftedPlanarSurfaceAreaAndNormal(t *testing.T) {
	// 2m x 3m flat rectangle in XY plane -> exact area = 6.0 m^2, normal = +Z
	sec0 := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0}}
	sec1 := []math3d.Vec3{{X: 0, Y: 3, Z: 0}, {X: 2, Y: 3, Z: 0}}
	surf, err := LoftSections([][]math3d.Vec3{sec0, sec1}, 1, 1)
	if err != nil {
		t.Fatalf("LoftSections failed: %v", err)
	}
	area := surf.ApproxArea(8, 8)
	if math.Abs(area-6.0) > 1e-12 {
		t.Fatalf("ApproxArea=%g, want 6.0", area)
	}
	_, _, _, n := surf.EvalDeriv(0.5, 0.5)
	if math.Abs(math.Abs(n.Z)-1.0) > 1e-14 {
		t.Fatalf("unexpected normal: %+v", n)
	}
}
