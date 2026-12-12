package harness_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/harness"
	"github.com/NullPunktsystems/Gongjang-core/pkg/hwproto"
)

func TestAWGResistanceOhmPerM(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		awg       int
		wantOhmM  float64
		wantError bool
	}{
		{name: "AWG 8", awg: 8, wantOhmM: 0.002061},
		{name: "AWG 12", awg: 12, wantOhmM: 0.005211},
		{name: "AWG 16", awg: 16, wantOhmM: 0.01317},
		{name: "AWG 22", awg: 22, wantOhmM: 0.05296},
		{name: "AWG 24", awg: 24, wantOhmM: 0.08422},
		{name: "AWG 28", awg: 28, wantOhmM: 0.2129},
		{name: "below range AWG 7", awg: 7, wantError: true},
		{name: "above range AWG 29", awg: 29, wantError: true},
		{name: "negative AWG", awg: -4, wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := harness.AWGResistanceOhmPerM(tt.awg)
			if tt.wantError {
				if err == nil {
					t.Fatalf("AWGResistanceOhmPerM(%d) = %.6f, nil; want error", tt.awg, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("AWGResistanceOhmPerM(%d) unexpected error: %v", tt.awg, err)
			}
			relErr := math.Abs(got-tt.wantOhmM) / tt.wantOhmM
			if relErr > 0.01 {
				t.Errorf("AWGResistanceOhmPerM(%d) = %.6f, want %.6f (relErr=%.4f > 1%%)", tt.awg, got, tt.wantOhmM, relErr)
			}
		})
	}
}

func TestAWGAmpacityA(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		awg       int
		bundled   bool
		wantMinA  float64
		wantMaxA  float64
		wantError bool
	}{
		{name: "AWG 8 single", awg: 8, bundled: false, wantMinA: 65, wantMaxA: 85},
		{name: "AWG 8 bundled", awg: 8, bundled: true, wantMinA: 40, wantMaxA: 55},
		{name: "AWG 12 single", awg: 12, bundled: false, wantMinA: 35, wantMaxA: 48},
		{name: "AWG 12 bundled", awg: 12, bundled: true, wantMinA: 20, wantMaxA: 28},
		{name: "AWG 22 single", awg: 22, bundled: false, wantMinA: 6, wantMaxA: 10},
		{name: "AWG 22 bundled", awg: 22, bundled: true, wantMinA: 4, wantMaxA: 6.5},
		{name: "AWG 28 bundled", awg: 28, bundled: true, wantMinA: 1.0, wantMaxA: 2.0},
		{name: "out of range low", awg: 6, bundled: false, wantError: true},
		{name: "out of range high", awg: 30, bundled: true, wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := harness.AWGAmpacityA(tt.awg, tt.bundled)
			if tt.wantError {
				if err == nil {
					t.Fatalf("AWGAmpacityA(%d, %v) = %.2f, nil; want error", tt.awg, tt.bundled, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("AWGAmpacityA(%d, %v) unexpected error: %v", tt.awg, tt.bundled, err)
			}
			if got < tt.wantMinA || got > tt.wantMaxA {
				t.Errorf("AWGAmpacityA(%d, %v) = %.2f, want in [%.2f, %.2f]", tt.awg, tt.bundled, got, tt.wantMinA, tt.wantMaxA)
			}
		})
	}

	t.Run("bundled is strictly derated below single", func(t *testing.T) {
		t.Parallel()
		for awg := 8; awg <= 28; awg++ {
			single, err := harness.AWGAmpacityA(awg, false)
			if err != nil {
				t.Fatalf("single awg %d: %v", awg, err)
			}
			bundled, err := harness.AWGAmpacityA(awg, true)
			if err != nil {
				t.Fatalf("bundled awg %d: %v", awg, err)
			}
			if bundled >= single {
				t.Errorf("AWG %d: bundled ampacity %.2f >= single %.2f", awg, bundled, single)
			}
		}
	})
}

func TestEvaluateHarness_VoltageDropThresholds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		lengthM      float64
		wantPassed   bool
		wantErrors   int
		wantWarnings int
		wantStatus   string
	}{
		{name: "nominal drop under 3 percent", lengthM: 2.0, wantPassed: true, wantErrors: 0, wantWarnings: 0, wantStatus: "ok"},
		{name: "warning drop between 3 and 5 percent", lengthM: 4.0, wantPassed: true, wantErrors: 0, wantWarnings: 1, wantStatus: "warning"},
		{name: "critical drop above 5 percent", lengthM: 6.0, wantPassed: false, wantErrors: 1, wantWarnings: 0, wantStatus: "error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := &harness.HarnessAssembly{
				BoardID: "test_vdrop",
				Name:    "VDrop Test",
				Wires: []harness.WireSpec{
					{
						ID:           "W_PWR",
						Name:         "28V Feeder",
						BundleID:     "B_PWR",
						SignalClass:  harness.ClassPower28V,
						Protocol:     hwproto.ProtocolDiscrete28V,
						AWG:          16,
						LengthM:      tt.lengthM,
						CurrentA:     10.0,
						NominalVoltV: 28.0,
						Bundled:      true,
						SeparationMM: 30.0,
					},
				},
			}

			rep := harness.EvaluateHarness(h, 20.0)
			if rep.Passed != tt.wantPassed || rep.ErrorCount != tt.wantErrors || rep.WarningCount != tt.wantWarnings {
				t.Errorf("got Passed=%v Err=%d Warn=%d, want %v/%d/%d", rep.Passed, rep.ErrorCount, rep.WarningCount, tt.wantPassed, tt.wantErrors, tt.wantWarnings)
			}
			if len(rep.WireEvals) != 1 || rep.WireEvals[0].Status != tt.wantStatus {
				t.Fatalf("unexpected WireEvals: %+v", rep.WireEvals)
			}
			r20, _ := harness.AWGResistanceOhmPerM(16)
			wantVDrop := 2.0 * 10.0 * r20 * tt.lengthM
			if math.Abs(rep.WireEvals[0].VoltageDropV-wantVDrop) > 1e-6 {
				t.Errorf("VoltageDropV = %.6f, want %.6f", rep.WireEvals[0].VoltageDropV, wantVDrop)
			}
		})
	}
}

func TestEvaluateHarness_WaypointsBOMAndTemperature(t *testing.T) {
	t.Parallel()

	wps := []harness.RouteWaypoint{
		{XMM: 0, YMM: 0, ZMM: 0, Label: "J1"},
		{XMM: 1000, YMM: 0, ZMM: 0, Label: "BULKHEAD"},
		{XMM: 1000, YMM: 500, ZMM: 0, Label: "ACTUATOR"},
	}
	if got := harness.RouteLengthM(wps); math.Abs(got-1.5) > 1e-9 {
		t.Fatalf("RouteLengthM = %.6f, want 1.5", got)
	}

	h := &harness.HarnessAssembly{
		BoardID: "wp_bom",
		Wires: []harness.WireSpec{
			{
				ID:           "W_WP",
				BundleID:     "B_PWR",
				SignalClass:  harness.ClassPower28V,
				Protocol:     hwproto.ProtocolDiscrete28V,
				AWG:          14,
				CurrentA:     10.0,
				NominalVoltV: 28.0,
				Bundled:      true,
				SeparationMM: 30.0,
				Waypoints:    wps,
			},
		},
	}

	rep20 := harness.EvaluateHarness(h, 20.0)
	rep70 := harness.EvaluateHarness(h, 70.0)
	if !rep20.Passed || !rep70.Passed {
		t.Fatalf("expected clean pass, got %+v / %+v", rep20.Findings, rep70.Findings)
	}
	expectedRatio := 1.0 + 0.00393*(70.0-20.0)
	gotRatio := rep70.WireEvals[0].ResistanceOhm / rep20.WireEvals[0].ResistanceOhm
	if math.Abs(gotRatio-expectedRatio) > 1e-6 {
		t.Errorf("resistance temp ratio = %.6f, want %.6f", gotRatio, expectedRatio)
	}

	bom := harness.BuildHarnessBOM(h)
	if len(bom) != 1 || bom[0].AWG != 14 || math.Abs(bom[0].TotalLengthM-1.5) > 1e-9 {
		t.Fatalf("unexpected BOM: %+v", bom)
	}
}

func TestEvaluateHarness_EWISAndHostileInputs(t *testing.T) {
	t.Parallel()

	// Unshielded ARINC 429 fails EWIS.
	rep := harness.EvaluateHarness(&harness.HarnessAssembly{
		BoardID: "ewis_arinc",
		Wires: []harness.WireSpec{{
			ID: "W_ARINC", BundleID: "B_SIG", SignalClass: harness.ClassSignalBus,
			Protocol: hwproto.ProtocolARINC429, AWG: 22, LengthM: 1.0, CurrentA: 0.05, NominalVoltV: 10.0,
			Shielded: false, TwistedPair: true, Bundled: true,
		}},
	}, 25.0)
	if rep.Passed || rep.ErrorCount == 0 {
		t.Fatalf("expected EWIS error for unshielded ARINC 429")
	}

	// Co-bundled 28V + signal with < 25mm separation fails EWIS.
	repSep := harness.EvaluateHarness(&harness.HarnessAssembly{
		BoardID: "ewis_sep",
		Wires: []harness.WireSpec{
			{ID: "W_P", BundleID: "B1", SignalClass: harness.ClassPower28V, Protocol: hwproto.ProtocolDiscrete28V, AWG: 14, LengthM: 0.8, CurrentA: 10, NominalVoltV: 28, Bundled: true, SeparationMM: 10},
			{ID: "W_S", BundleID: "B1", SignalClass: harness.ClassSignalBus, Protocol: hwproto.ProtocolDroneCAN, AWG: 22, LengthM: 1.0, CurrentA: 0.1, NominalVoltV: 5, Shielded: true, TwistedPair: true, Bundled: true, SeparationMM: 10},
		},
	}, 25.0)
	if repSep.Passed || repSep.ErrorCount == 0 {
		t.Fatalf("expected EWIS separation error")
	}

	// Hostile inputs.
	if r := harness.EvaluateHarness(nil, 25.0); r.Passed {
		t.Error("nil harness should fail")
	}
	if r := harness.EvaluateHarness(harness.BuildDefaultHarness(nil), math.NaN()); r.Passed {
		t.Error("NaN ambientC should fail")
	}
}

func TestBuildDefaultHarness_Presets(t *testing.T) {
	t.Parallel()

	specs := []*harness.BoardSpec{
		harness.DefaultFlightControllerSpec(),
		harness.DefaultPowerDistSpec(),
		harness.DefaultESCSpec(),
		nil,
	}
	for _, sp := range specs {
		h := harness.BuildDefaultHarness(sp)
		if h == nil || len(h.Wires) == 0 {
			t.Fatalf("BuildDefaultHarness(%+v) returned empty harness", sp)
		}
		rep := harness.EvaluateHarness(h, 25.0)
		if !rep.Passed || rep.ErrorCount != 0 {
			t.Fatalf("preset %q failed evaluation: %+v", h.BoardID, rep.Findings)
		}
		if rep.TotalMassG <= 10.0 {
			t.Errorf("preset %q mass %.2f g too low", h.BoardID, rep.TotalMassG)
		}
		if bom := harness.BuildHarnessBOM(h); len(bom) == 0 {
			t.Errorf("preset %q produced empty BOM", h.BoardID)
		}
	}
}
