package mass

import (
	"math"
	"testing"
)

func TestSolveClassIGuardsNonFinite(t *testing.T) {
	for _, tc := range []ClassISizingInput{
		{Class: ClassGA, CrewKg: 100, PayloadKg: 200, FuelFraction: math.NaN()},
		{Class: ClassGA, CrewKg: math.NaN(), PayloadKg: 200, FuelFraction: 0.25},
		{Class: ClassGA, CrewKg: -50, PayloadKg: 200, FuelFraction: 0.25},
		{Class: ClassGA, CrewKg: 0, PayloadKg: 0, FuelFraction: 0.25},
	} {
		if _, err := SolveClassI(tc); err == nil {
			t.Fatalf("expected error for invalid input %+v", tc)
		}
	}
}

func BenchmarkSolveClassI(b *testing.B) {
	in := ClassISizingInput{
		Class:        ClassTransport,
		CrewKg:       180,
		PayloadKg:    1200,
		FuelFraction: 0.28,
	}
	b.ReportAllocs()
	for b.Loop() {
		res, err := SolveClassI(in)
		if err != nil || !res.Converged {
			b.Fatalf("SolveClassI failed: %+v err=%v", res, err)
		}
	}
}
