package nurbs

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestDersBasisFunsAndBasisFunsBoundsGuards(t *testing.T) {
	knots := ClampedUniformKnots(6, 3)
	badCases := []struct {
		span, p, nDers int
		u              float64
		knots          []float64
	}{
		{3, -1, 1, 0.5, knots},
		{3, 3, -1, 0.5, knots},
		{1, 3, 1, 0.5, knots},         // span < p
		{len(knots), 3, 1, 0.5, knots}, // span+p >= len(knots)
		{3, 3, 1, math.NaN(), knots},
		{3, 3, 1, 0.5, nil},
	}
	for _, tc := range badCases {
		if got := DersBasisFuns(tc.span, tc.u, tc.p, tc.nDers, tc.knots); got != nil {
			t.Fatalf("DersBasisFuns(%+v) = %v, want nil", tc, got)
		}
		if tc.nDers >= 0 {
			if got := BasisFuns(tc.span, tc.u, tc.p, tc.knots); got != nil {
				t.Fatalf("BasisFuns(%+v) = %v, want nil", tc, got)
			}
		}
	}
}

func BenchmarkDersBasisFuns(b *testing.B) {
	knots := ClampedUniformKnots(16, 3)
	span := FindSpan(15, 3, 0.42, knots)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = DersBasisFuns(span, 0.42, 3, 2, knots)
	}
}

func BenchmarkEvalSurface(b *testing.B) {
	nu, nv := 12, 12
	ctrl := make([]math3d.Vec3, nu*nv)
	w := make([]float64, nu*nv)
	for i := 0; i < nu; i++ {
		for j := 0; j < nv; j++ {
			ctrl[i*nv+j] = math3d.Vec3{X: float64(i), Y: float64(j), Z: math.Sin(float64(i+j) * 0.3)}
			w[i*nv+j] = 1.0
		}
	}
	surf := &NURBSSurface{
		DegreeU: 3,
		DegreeV: 3,
		NumU:    nu,
		NumV:    nv,
		KnotsU:  ClampedUniformKnots(nu, 3),
		KnotsV:  ClampedUniformKnots(nv, 3),
		CtrlPts: ctrl,
		Weights: w,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, _ = surf.EvalDeriv(0.37, 0.63)
	}
}
