package topology

import (
	"math"
	"testing"
)

func TestSanitizeSIMPConfigAndFiniteOutputs(t *testing.T) {
	bad := SIMPConfig{
		Nx:            -5,
		Ny:            999,
		WidthM:        math.NaN(),
		HeightM:       math.Inf(-1),
		VolumeFrac:    math.Inf(1),
		Penal:         -2,
		RMin:          0.1,
		MaxIter:       2000,
		ConvTol:       math.NaN(),
		AppliedForceN: -10,
		GyroidFreq:    math.NaN(),
	}
	got := SanitizeSIMPConfig(bad)
	if got.Nx != 24 || got.Ny != 120 || got.MaxIter != 500 {
		t.Fatalf("unexpected grid/iter sanitization: %+v", got)
	}
	if got.WidthM <= 0 || got.HeightM <= 0 || got.VolumeFrac != 0.45 || got.Penal != 3.0 || got.RMin != 1.05 {
		t.Fatalf("unexpected float sanitization: %+v", got)
	}

	res, err := RunSIMP(nil, SIMPConfig{Nx: 8, Ny: 4, MaxIter: 5, VolumeFrac: math.NaN()})
	if err != nil {
		t.Fatalf("RunSIMP with nil ctx and NaN VolumeFrac failed: %v", err)
	}
	if math.IsNaN(res.FinalCompliance) || math.IsInf(res.FinalCompliance, 0) {
		t.Fatalf("non-finite FinalCompliance: %g", res.FinalCompliance)
	}
	for i, d := range res.Densities {
		if math.IsNaN(d) || math.IsInf(d, 0) || d < 0 || d > 1 {
			t.Fatalf("invalid density[%d] = %g", i, d)
		}
	}

	// Extreme RMin values must be capped (CVE-003)
	for _, rmin := range []float64{170.0, 1e20} {
		clamped := SanitizeSIMPConfig(SIMPConfig{Nx: 8, Ny: 4, RMin: rmin, MaxIter: 3})
		if clamped.RMin > 12.0 || clamped.RMin < 1.05 {
			t.Fatalf("RMin=%g was not safely capped: got %g", rmin, clamped.RMin)
		}
		r, err := RunSIMP(nil, clamped)
		if err != nil {
			t.Fatalf("RunSIMP with capped RMin=%g failed: %v", rmin, err)
		}
		if math.IsNaN(r.FinalCompliance) || math.IsInf(r.FinalCompliance, 0) {
			t.Fatalf("non-finite compliance for RMin=%g: %g", rmin, r.FinalCompliance)
		}
	}
}
