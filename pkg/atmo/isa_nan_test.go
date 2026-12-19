package atmo

import (
	"math"
	"testing"
)

func TestISANaNInfAndNonPositiveDensitySafety(t *testing.T) {
	badStates := []AtmoState{
		{Rho: 0},
		{Rho: -1.225},
		{Rho: math.NaN()},
		{Rho: math.Inf(1)},
	}
	for _, st := range badStates {
		if v := EASFromTAS(100, st); math.IsNaN(v) || math.IsInf(v, 0) || v != 0 {
			t.Fatalf("EASFromTAS(100, %+v) = %v, want 0", st, v)
		}
		if v := TASFromEAS(100, st); math.IsNaN(v) || math.IsInf(v, 0) || v != 0 {
			t.Fatalf("TASFromEAS(100, %+v) = %v, want 0", st, v)
		}
	}
	for _, m := range []float64{math.NaN(), math.Inf(1), -1.0, 0} {
		if v := ImpactPressure(m, 101325); math.IsNaN(v) || math.IsInf(v, 0) || v != 0 {
			t.Fatalf("ImpactPressure(%v, 101325) = %v, want 0", m, v)
		}
	}
	if v := ImpactPressure(0.8, math.NaN()); v != 0 {
		t.Fatalf("ImpactPressure(0.8, NaN) = %v, want 0", v)
	}
}
