package calc_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/calc"
)

func TestIPC2152_TraceWidthAndCurrentRoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		currentA  float64
		tempRiseC float64
		copperOz  float64
		internal  bool
	}{
		{name: "external 1oz 1A 10C", currentA: 1.0, tempRiseC: 10, copperOz: 1.0, internal: false},
		{name: "internal 1oz 1A 10C", currentA: 1.0, tempRiseC: 10, copperOz: 1.0, internal: true},
		{name: "heavy copper 2oz 10A 20C", currentA: 10.0, tempRiseC: 20, copperOz: 2.0, internal: false},
		{name: "heavy copper 3oz 35A 30C", currentA: 35.0, tempRiseC: 30, copperOz: 3.0, internal: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wMM, err := calc.IPC2152TraceWidthMM(tc.currentA, tc.tempRiseC, tc.copperOz, tc.internal)
			if err != nil {
				t.Fatalf("IPC2152TraceWidthMM: %v", err)
			}
			if wMM <= 0 {
				t.Fatalf("expected positive width, got %v", wMM)
			}
			gotI, err := calc.IPC2152CurrentA(wMM, tc.tempRiseC, tc.copperOz, tc.internal)
			if err != nil {
				t.Fatalf("IPC2152CurrentA: %v", err)
			}
			if math.Abs(gotI-tc.currentA) > 1e-9 {
				t.Errorf("round-trip current = %.12f A, want %.12f A", gotI, tc.currentA)
			}
		})
	}

	wExt, _ := calc.IPC2152TraceWidthMM(5.0, 20, 1.0, false)
	wInt, _ := calc.IPC2152TraceWidthMM(5.0, 20, 1.0, true)
	if wInt <= wExt {
		t.Errorf("expected internal width (%.3f) > external width (%.3f)", wInt, wExt)
	}
}

func TestTransmissionLines(t *testing.T) {
	t.Parallel()

	t.Run("50 ohm microstrip FR4", func(t *testing.T) {
		t.Parallel()
		res, err := calc.MicrostripZ0(0.35, 0.20, 0.035, 4.2)
		if err != nil {
			t.Fatalf("MicrostripZ0: %v", err)
		}
		if res.Z0Ohm < 46 || res.Z0Ohm > 56 {
			t.Errorf("MicrostripZ0 = %.2f Ohm, expected ~50 Ohm", res.Z0Ohm)
		}
		if res.EpsEff <= 1.0 || res.EpsEff >= 4.2 {
			t.Errorf("EpsEff = %.3f out of physical (1, er) range", res.EpsEff)
		}
		if res.DelayPSPerMM < 5.0 || res.DelayPSPerMM > 8.0 {
			t.Errorf("DelayPSPerMM = %.3f, expected 5..8 ps/mm", res.DelayPSPerMM)
		}
	})

	t.Run("50 ohm centered stripline", func(t *testing.T) {
		t.Parallel()
		res, err := calc.StriplineZ0(0.18, 0.50, 0.035, 4.2)
		if err != nil {
			t.Fatalf("StriplineZ0: %v", err)
		}
		if res.Z0Ohm < 42 || res.Z0Ohm > 60 {
			t.Errorf("StriplineZ0 = %.2f Ohm, expected ~50 Ohm", res.Z0Ohm)
		}
		if res.EpsEff != 4.2 {
			t.Errorf("Stripline EpsEff = %.3f, want 4.2", res.EpsEff)
		}
	})

	t.Run("50 ohm grounded coplanar waveguide", func(t *testing.T) {
		t.Parallel()
		res, err := calc.CoplanarWaveguideZ0(0.35, 0.15, 0.40, 4.2)
		if err != nil {
			t.Fatalf("CoplanarWaveguideZ0: %v", err)
		}
		if res.Z0Ohm < 40 || res.Z0Ohm > 75 {
			t.Errorf("CoplanarWaveguideZ0 = %.2f Ohm, expected 40..75 Ohm", res.Z0Ohm)
		}
	})

	t.Run("differential microstrip 90-100 ohm", func(t *testing.T) {
		t.Parallel()
		res, err := calc.DiffMicrostripZ0(0.28, 0.15, 0.20, 0.035, 4.2)
		if err != nil {
			t.Fatalf("DiffMicrostripZ0: %v", err)
		}
		if res.ZDiffOhm >= 2*res.Z0SingleOhm {
			t.Errorf("coupled Zdiff (%.2f) must be < 2*Z0 (%.2f)", res.ZDiffOhm, 2*res.Z0SingleOhm)
		}
		if res.ZEvenOhm <= res.ZOddOhm {
			t.Errorf("expected Zeven (%.2f) > Zodd (%.2f)", res.ZEvenOhm, res.ZOddOhm)
		}
	})

	t.Run("differential stripline", func(t *testing.T) {
		t.Parallel()
		res, err := calc.DiffStriplineZ0(0.16, 0.16, 0.50, 0.035, 4.2)
		if err != nil {
			t.Fatalf("DiffStriplineZ0: %v", err)
		}
		if res.ZDiffOhm >= 2*res.Z0SingleOhm {
			t.Errorf("coupled Zdiff (%.2f) must be < 2*Z0 (%.2f)", res.ZDiffOhm, 2*res.Z0SingleOhm)
		}
		if res.ZEvenOhm <= res.ZOddOhm {
			t.Errorf("expected Zeven (%.2f) > Zodd (%.2f)", res.ZEvenOhm, res.ZOddOhm)
		}
	})
}

func TestViaElectrical(t *testing.T) {
	t.Parallel()

	res, err := calc.ViaElectrical(0.30, 0.60, 1.00, 1.60, 0.025, 20.0, 4.2)
	if err != nil {
		t.Fatalf("ViaElectrical: %v", err)
	}
	if res.MaxCurrentA < 0.8 || res.MaxCurrentA > 3.5 {
		t.Errorf("MaxCurrentA = %.3f A, expected 0.8..3.5 A", res.MaxCurrentA)
	}
	if res.DCResistanceMOhm < 0.5 || res.DCResistanceMOhm > 3.0 {
		t.Errorf("DCResistanceMOhm = %.3f mOhm, expected 0.5..3.0 mOhm", res.DCResistanceMOhm)
	}
	if res.InductanceNH < 0.8 || res.InductanceNH > 2.0 {
		t.Errorf("InductanceNH = %.3f nH, expected 0.8..2.0 nH", res.InductanceNH)
	}
	if res.CapacitancePF < 0.1 || res.CapacitancePF > 2.0 {
		t.Errorf("CapacitancePF = %.3f pF, expected 0.1..2.0 pF", res.CapacitancePF)
	}
	if res.ThermalResCW <= 0 {
		t.Errorf("ThermalResCW = %.3f, want > 0", res.ThermalResCW)
	}

	if _, err := calc.ViaElectrical(0.30, 0.80, 0.60, 1.60, 0.025, 20.0, 4.2); err == nil {
		t.Errorf("expected error when antipadMM <= padMM")
	}
}

func TestIPC2221BClearanceMM(t *testing.T) {
	t.Parallel()

	seaLevel, err := calc.IPC2221BClearanceMM(28.0, calc.EnvExternalUncoated, 0)
	if err != nil {
		t.Fatalf("IPC2221BClearanceMM(28V, 0m): %v", err)
	}
	highAlt, err := calc.IPC2221BClearanceMM(28.0, calc.EnvExternalUncoated, 12000)
	if err != nil {
		t.Fatalf("IPC2221BClearanceMM(28V, 12000m): %v", err)
	}
	if highAlt <= seaLevel*2.0 {
		t.Errorf("expected significant altitude derating at 12000m: sea=%.4f, high=%.4f", seaLevel, highAlt)
	}

	hv, err := calc.IPC2221BClearanceMM(1000.0, calc.EnvExternalCoated, 0)
	if err != nil {
		t.Fatalf("IPC2221BClearanceMM(1000V): %v", err)
	}
	if hv < 2.0 {
		t.Errorf("1000V coated clearance = %.4f mm, expected > 2.0 mm", hv)
	}
}

func TestESeriesDivider(t *testing.T) {
	t.Parallel()

	res96, err := calc.ESeriesDivider(28.0, 3.3, calc.SeriesE96, 1000, 100000)
	if err != nil {
		t.Fatalf("ESeriesDivider(E96): %v", err)
	}
	if res96.ErrorPct > 0.25 {
		t.Errorf("E96 error = %.4f%%, want <= 0.25%% (RTop=%.1f, RBot=%.1f)", res96.ErrorPct, res96.RTopOhm, res96.RBotOhm)
	}

	res24, err := calc.ESeriesDivider(12.0, 5.0, calc.SeriesE24, 1000, 100000)
	if err != nil {
		t.Fatalf("ESeriesDivider(E24): %v", err)
	}
	if res24.ErrorPct > 1.0 {
		t.Errorf("E24 error = %.4f%%, want <= 1.0%%", res24.ErrorPct)
	}
}

func TestRFAttenuator(t *testing.T) {
	t.Parallel()

	pi, err := calc.RFAttenuator(10.0, 50.0, calc.TopologyPi)
	if err != nil {
		t.Fatalf("RFAttenuator(Pi): %v", err)
	}
	if math.Abs(pi.RShuntOhm-96.248) > 0.1 || math.Abs(pi.RSeriesOhm-71.151) > 0.1 {
		t.Errorf("10dB 50-ohm Pi = %+v, want Rshunt~96.25 Rseries~71.15", pi)
	}

	tee, err := calc.RFAttenuator(10.0, 50.0, calc.TopologyTee)
	if err != nil {
		t.Fatalf("RFAttenuator(Tee): %v", err)
	}
	if math.Abs(tee.RSeriesOhm-25.974) > 0.1 || math.Abs(tee.RShuntOhm-35.136) > 0.1 {
		t.Errorf("10dB 50-ohm Tee = %+v, want Rseries~25.97 Rshunt~35.14", tee)
	}
}

func TestHeatsinkThermal(t *testing.T) {
	t.Parallel()

	res, err := calc.HeatsinkThermal(10.0, 50.0, 150.0, 1.5, 0.5)
	if err != nil {
		t.Fatalf("HeatsinkThermal: %v", err)
	}
	if !res.Feasible {
		t.Errorf("expected Feasible=true, got false")
	}
	if math.Abs(res.MaxRequiredRThetaSA-8.0) > 1e-9 {
		t.Errorf("MaxRequiredRThetaSA = %.4f, want 8.0", res.MaxRequiredRThetaSA)
	}
	if math.Abs(res.JunctionMarginC-80.0) > 1e-9 {
		t.Errorf("JunctionMarginC = %.4f, want 80.0", res.JunctionMarginC)
	}

	infeas, err := calc.HeatsinkThermal(50.0, 50.0, 150.0, 2.5, 0.5)
	if err != nil {
		t.Fatalf("HeatsinkThermal(infeasible): %v", err)
	}
	if infeas.Feasible {
		t.Errorf("expected Feasible=false, got true")
	}
}

func TestValidationErrors(t *testing.T) {
	t.Parallel()

	if _, err := calc.IPC2152TraceWidthMM(-1, 10, 1, false); err == nil {
		t.Errorf("expected error for negative current")
	}
	if _, err := calc.MicrostripZ0(0.3, 0.2, 0.035, 0.5); err == nil {
		t.Errorf("expected error for er < 1")
	}
	if _, err := calc.StriplineZ0(0.2, 0.1, 0.2, 4.2); err == nil {
		t.Errorf("expected error for thickness >= height")
	}
	if _, err := calc.IPC2221BClearanceMM(28, calc.ClearanceEnv("bad"), 0); err == nil {
		t.Errorf("expected error for unknown clearance env")
	}
	if _, err := calc.ESeriesDivider(5, 5, calc.SeriesE96, 1000, 10000); err == nil {
		t.Errorf("expected error for vout >= vin")
	}
	if _, err := calc.RFAttenuator(10, 50, calc.AttenuatorTopology("bad")); err == nil {
		t.Errorf("expected error for unknown topology")
	}
	if _, err := calc.HeatsinkThermal(0, 25, 125, 1, 0.5); err == nil {
		t.Errorf("expected error for zero power")
	}
}
