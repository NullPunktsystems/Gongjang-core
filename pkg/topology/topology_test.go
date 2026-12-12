package topology

import (
	"context"
	"math"
	"testing"
)

func TestSIMPCantileverAndWingRibConvergence(t *testing.T) {
	cases := []struct {
		name     string
		loadCase LoadCase
	}{
		{"CantileverBracket", LoadCaseCantilever},
		{"MBBBeam", LoadCaseMBB},
		{"WingboxRib", LoadCaseWingRib},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := SIMPConfig{
				Nx:            24,
				Ny:            10,
				WidthM:        1.2,
				HeightM:       0.45,
				VolumeFrac:    0.45,
				Penal:         3.0,
				RMin:          1.5,
				MaxIter:       35,
				ConvTol:       0.005,
				LoadCase:      tc.loadCase,
				AppliedForceN: 1000.0,
			}
			res, err := RunSIMP(context.Background(), cfg)
			if err != nil {
				t.Fatalf("RunSIMP(%s) failed: %v", tc.loadCase, err)
			}
			t.Log(res.SummaryString())

			if res.FinalCompliance >= 0.5*res.InitialCompliance {
				t.Fatalf("expected FinalCompliance < 0.5 * InitialCompliance, got final=%.4g initial=%.4g",
					res.FinalCompliance, res.InitialCompliance)
			}
			if math.Abs(res.VolumeFraction-cfg.VolumeFrac) > 0.01 {
				t.Fatalf("expected VolumeFraction within +/-1%% of %.3f, got %.4f", cfg.VolumeFrac, res.VolumeFraction)
			}
			if len(res.CutoutContours) == 0 {
				t.Fatalf("expected extracted 2D CNC lightening-hole cutout contours, got 0")
			}
			for i, loop := range res.CutoutContours {
				if len(loop) < 5 {
					t.Fatalf("cutout loop %d too short: %d points", i, len(loop))
				}
				first, last := loop[0], loop[len(loop)-1]
				if first.Dist(last) > 1e-9 {
					t.Fatalf("cutout loop %d is not closed: %v != %v", i, first, last)
				}
			}
		})
	}
}

func TestSIMPDeterminismAndGyroidInfill(t *testing.T) {
	cfg := SIMPConfig{
		Nx:           18,
		Ny:           8,
		VolumeFrac:   0.50,
		Penal:        3.0,
		RMin:         1.4,
		MaxIter:      20,
		LoadCase:     LoadCaseWingRib,
		GyroidInfill: true,
		GyroidFreq:   3.0,
	}
	r1, err := RunSIMP(context.Background(), cfg)
	if err != nil {
		t.Fatalf("run 1 failed: %v", err)
	}
	r2, err := RunSIMP(context.Background(), cfg)
	if err != nil {
		t.Fatalf("run 2 failed: %v", err)
	}
	if r1.FinalCompliance != r2.FinalCompliance {
		t.Fatalf("non-deterministic SIMP compliance: %.12g vs %.12g", r1.FinalCompliance, r2.FinalCompliance)
	}
	if len(r1.GyroidMask) != cfg.Nx*cfg.Ny {
		t.Fatalf("expected GyroidMask length %d, got %d", cfg.Nx*cfg.Ny, len(r1.GyroidMask))
	}
	for i := range r1.Densities {
		if r1.Densities[i] != r2.Densities[i] {
			t.Fatalf("non-deterministic density at %d: %g vs %g", i, r1.Densities[i], r2.Densities[i])
		}
	}
}
