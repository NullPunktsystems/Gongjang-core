package atmo

import (
	"math"
	"testing"
)

func TestAtmoGuardsNonFiniteAndSingularities(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -REarth} {
		g := GeomToGeopot(v)
		if math.IsNaN(g) || math.IsInf(g, 0) {
			t.Fatalf("GeomToGeopot(%v) = %v", v, g)
		}
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), REarth} {
		g := GeopotToGeom(v)
		if math.IsNaN(g) || math.IsInf(g, 0) {
			t.Fatalf("GeopotToGeom(%v) = %v", v, g)
		}
	}
	if mu := SutherlandViscosity(math.NaN()); math.IsNaN(mu) || mu <= 0 {
		t.Fatalf("SutherlandViscosity(NaN) = %v", mu)
	}
	if a := SpeedOfSound(math.NaN()); math.IsNaN(a) || a <= 0 {
		t.Fatalf("SpeedOfSound(NaN) = %v", a)
	}
}

func BenchmarkISASample(b *testing.B) {
	isa := DefaultISA()
	b.ReportAllocs()
	for b.Loop() {
		st := isa.Sample(10000.0)
		if st.Rho <= 0 {
			b.Fatal("invalid rho")
		}
	}
}
