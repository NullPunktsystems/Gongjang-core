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

func TestNURBSDegenerateKnotsAndEmptyCurveNoPanicOrNaN(t *testing.T) {
	t.Parallel()

	var emptyCurve NURBSCurve
	if got := emptyCurve.Eval(0.5); got != (math3d.Vec3{}) {
		t.Fatalf("empty curve Eval = %+v, want zero", got)
	}
	if pt, d1 := emptyCurve.EvalDeriv(0.5); pt != (math3d.Vec3{}) || d1 != (math3d.Vec3{}) {
		t.Fatalf("empty curve EvalDeriv = (%+v, %+v), want zero", pt, d1)
	}

	var emptySurf NURBSSurface
	if got := emptySurf.Eval(0.5, 0.5); got != (math3d.Vec3{}) {
		t.Fatalf("empty surface Eval = %+v, want zero", got)
	}
	if pt, su, sv, n := emptySurf.EvalDeriv(0.5, 0.5); pt != (math3d.Vec3{}) || su != (math3d.Vec3{}) || sv != (math3d.Vec3{}) || n != (math3d.Vec3{}) {
		t.Fatalf("empty surface EvalDeriv = (%+v, %+v, %+v, %+v), want zero", pt, su, sv, n)
	}

	// Degenerate zero-span knot vector must not produce NaN/Inf in DersBasisFuns or EvalDeriv.
	degCurve := &NURBSCurve{
		Degree:  2,
		Knots:   []float64{0, 0, 0, 0, 0, 0},
		CtrlPts: []math3d.Vec3{{X: 1, Y: 2, Z: 3}, {X: 4, Y: 5, Z: 6}, {X: 7, Y: 8, Z: 9}},
	}
	pt, d1 := degCurve.EvalDeriv(0.0)
	if !pt.IsFinite() || !d1.IsFinite() {
		t.Fatalf("degenerate knot EvalDeriv returned non-finite (%+v, %+v)", pt, d1)
	}
	ders := DersBasisFuns(2, 0.0, 2, 2, degCurve.Knots)
	for k := range ders {
		for j, v := range ders[k] {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("DersBasisFuns[%d][%d] = %v, want finite", k, j, v)
			}
		}
	}
}
