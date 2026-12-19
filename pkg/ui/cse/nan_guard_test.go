package cse

import (
	"math"
	"testing"
)

func TestClampF64AndSplineNaNGuards(t *testing.T) {
	if got := clampF64(math.NaN(), -5, 5); got != -5 {
		t.Fatalf("clampF64(NaN, -5, 5) = %v, want -5", got)
	}

	p0 := [2]float64{1.2, -0.4}
	c1 := [2]float64{1.5, 0.2}
	c2 := [2]float64{0.8, 0.9}
	p1 := [2]float64{0.2, 1.1}
	gotPt := EvalCubicBezier(p0, c1, c2, p1, math.NaN())
	if gotPt != p0 {
		t.Fatalf("EvalCubicBezier(..., NaN) = %v, want p0=%v", gotPt, p0)
	}

	sec := Section{
		ContourYZ: [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}},
		VertexMeta: []ContourVertexMeta{
			{HasInTangent: true, TangentIn: [2]float64{0.2, 0.3}, HasOutTangent: true, TangentOut: [2]float64{-0.2, -0.3}},
		},
	}
	scaleVertexMetaTangents(&sec, math.NaN(), math.Inf(1))
	for i, m := range sec.VertexMeta {
		if math.IsNaN(m.TangentIn[0]) || math.IsInf(m.TangentIn[0], 0) ||
			math.IsNaN(m.TangentIn[1]) || math.IsInf(m.TangentIn[1], 0) ||
			math.IsNaN(m.TangentOut[0]) || math.IsInf(m.TangentOut[0], 0) ||
			math.IsNaN(m.TangentOut[1]) || math.IsInf(m.TangentOut[1], 0) {
			t.Fatalf("vertex %d tangents corrupted to non-finite: %+v", i, m)
		}
	}
}
