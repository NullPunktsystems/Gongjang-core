package atmo

import (
	"math"
	"testing"
)

func TestISA1976Checkpoints(t *testing.T) {
	t.Parallel()

	// Canonical US Standard Atmosphere 1976 / ISO 2533 reference checkpoints.
	checkpoints := []struct {
		name      string
		geopotAlt float64
		tempK     float64
		pressPa   float64
		rhoKgM3   float64
	}{
		{"sea_level", 0, 288.15, 101325.0, 1.22500},
		{"tropopause", 11000, 216.65, 22632.06, 0.363918},
		{"lower_stratosphere", 20000, 216.65, 5474.889, 0.0880349},
		{"mid_stratosphere", 32000, 228.65, 868.0187, 0.0132250},
		{"stratopause", 47000, 270.65, 110.9063, 0.00142753},
	}

	isa := DefaultISA()
	for _, cp := range checkpoints {
		geomAlt := GeopotToGeom(cp.geopotAlt)
		st := isa.Sample(geomAlt)
		checkRel := func(field string, got, want, tol float64) {
			rel := math.Abs(got-want) / math.Abs(want)
			if rel > tol {
				t.Errorf("%s @ %.1fm %s: got %.8g, want %.8g (rel=%.2e > %.2e)",
					cp.name, geomAlt, field, got, want, rel, tol)
			}
		}
		checkRel("T", st.T, cp.tempK, 1e-5)
		checkRel("P", st.P, cp.pressPa, 1e-4)
		checkRel("Rho", st.Rho, cp.rhoKgM3, 1e-4)
	}
}

func TestMIL310AndHumidityAndDensityAlt(t *testing.T) {
	t.Parallel()

	hot := NewMIL310(MIL310Hot1Pct)
	cold := NewMIL310(MIL310Cold1Pct)
	sHot := hot.Sample(0)
	sCold := cold.Sample(0)
	if sHot.T <= T0+20 || sCold.T >= T0-20 {
		t.Fatalf("unexpected MIL-310 sea-level temps: hot=%.2f cold=%.2f", sHot.T, sCold.T)
	}
	if sHot.AltDensity <= 500.0 {
		t.Fatalf("expected high density altitude on hot day, got %.1f m", sHot.AltDensity)
	}

	isa := DefaultISA()
	dry := isa.SampleMoist(0, 0)
	wet := isa.SampleMoist(0, 1.0)
	if !(wet.Rho < dry.Rho && wet.AltDensity > dry.AltDensity) {
		t.Fatalf("moist air must be less dense than dry air: dry=%.5f wet=%.5f", dry.Rho, wet.Rho)
	}
	s5km := isa.Sample(5000.0)
	hD := DensityAltitude(s5km.Rho)
	if math.Abs(hD-s5km.AltGeopot) > 0.05 {
		t.Fatalf("DensityAltitude mismatch: got %.3f want %.3f", hD, s5km.AltGeopot)
	}
}

func TestAirspeedConversions(t *testing.T) {
	t.Parallel()

	isa := DefaultISA()
	s0 := isa.Sample(0)
	tas := 200.0
	if math.Abs(EASFromTAS(tas, s0)-tas) > 1e-6 {
		t.Fatalf("SL EAS mismatch")
	}
	if math.Abs(CASFromTAS(tas, s0)-tas) > 1e-4 {
		t.Fatalf("SL subsonic CAS mismatch: got %.4f want %.4f", CASFromTAS(tas, s0), tas)
	}
	tasSup := 1.5 * s0.SpeedOfSound
	casSup := CASFromTAS(tasSup, s0)
	if math.Abs(casSup-tasSup) > 1e-2 {
		t.Fatalf("SL supersonic CAS mismatch: got %.4f want %.4f", casSup, tasSup)
	}
}

func TestMicroburstContinuity(t *testing.T) {
	t.Parallel()

	mb := Microburst{CenterN: 0, CenterE: 0, RadiusM: 800, ZStar: 200, Epsilon: 30, Lambda: 0.12}
	n, e, z := 350.0, 200.0, 120.0
	h := 1e-3
	vNp := mb.Sample(n+h, e, z)
	vNm := mb.Sample(n-h, e, z)
	vEp := mb.Sample(n, e+h, z)
	vEm := mb.Sample(n, e-h, z)
	vZp := mb.Sample(n, e, z+h)
	vZm := mb.Sample(n, e, z-h)
	div := (vNp[0]-vNm[0])/(2*h) + (vEp[1]-vEm[1])/(2*h) - (vZp[2]-vZm[2])/(2*h)
	if math.Abs(div) > 1e-4 {
		t.Fatalf("microburst divergence non-zero: %.3e", div)
	}
}

func TestTurbulenceDeterminismAndVariance(t *testing.T) {
	t.Parallel()

	for _, model := range []TurbulenceModel{TurbDryden, TurbVonKarman} {
		cfg := TurbulenceConfig{Model: model, Severity: 1, Seed: 42}
		t1 := NewTurbulence(cfg)
		t2 := NewTurbulence(cfg)

		var sumU2, sumV2, sumW2 float64
		const steps = 40000
		const dt = 0.02
		const tas = 100.0
		const alt = 1000.0
		const span = 12.0

		for i := 0; i < steps; i++ {
			s1 := t1.Step(dt, tas, alt, span)
			s2 := t2.Step(dt, tas, alt, span)
			if s1 != s2 {
				t.Fatalf("model %d non-deterministic at step %d: %+v vs %+v", model, i, s1, s2)
			}
			sumU2 += s1.WindNED[0] * s1.WindNED[0]
			sumV2 += s1.WindNED[1] * s1.WindNED[1]
			sumW2 += s1.WindNED[2] * s1.WindNED[2]
		}
		_, _, _, sigU, sigV, sigW := t1.ScaleParams(alt)
		rmsU := math.Sqrt(sumU2 / steps)
		rmsV := math.Sqrt(sumV2 / steps)
		rmsW := math.Sqrt(sumW2 / steps)
		if math.Abs(rmsU-sigU)/sigU > 0.25 || math.Abs(rmsV-sigV)/sigV > 0.25 || math.Abs(rmsW-sigW)/sigW > 0.25 {
			t.Errorf("model %d RMS out of band: got (%.2f, %.2f, %.2f) want ~(%.2f, %.2f, %.2f)",
				model, rmsU, rmsV, rmsW, sigU, sigV, sigW)
		}
	}
}

func TestZeroAllocHotPath(t *testing.T) {
	isa := DefaultISA()
	allocsISA := testing.AllocsPerRun(1000, func() {
		_ = isa.Sample(5000.0)
	})
	if allocsISA != 0 {
		t.Fatalf("ISA.Sample allocated %.1f times/op, want 0", allocsISA)
	}
	turb := NewTurbulence(TurbulenceConfig{Model: TurbDryden, Severity: 1, Seed: 7})
	allocsTurb := testing.AllocsPerRun(1000, func() {
		_ = turb.Step(0.01, 120.0, 500.0, 11.0)
	})
	if allocsTurb != 0 {
		t.Fatalf("Turbulence.Step allocated %.1f times/op, want 0", allocsTurb)
	}
}
