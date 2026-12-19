package aero

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

func TestClampNumericArgNonFinite(t *testing.T) {
	spec := neural.AeroPolicyToolSpec{
		ArgMin: []float64{2.0},
		ArgMax: []float64{10.0},
	}
	if got := clampNumericArg(math.NaN(), spec, 0, nil); got != 6.0 {
		t.Fatalf("clampNumericArg(NaN) = %v, want midpoint 6.0", got)
	}
	if got := clampNumericArg(math.Inf(1), spec, 0, nil); got != 6.0 {
		t.Fatalf("clampNumericArg(+Inf) = %v, want midpoint 6.0", got)
	}
	if got := clampNumericArg(math.NaN(), neural.AeroPolicyToolSpec{}, 0, nil); got != 0 {
		t.Fatalf("clampNumericArg(NaN, unbounded) = %v, want 0", got)
	}
}
