package reliability

import (
	"math"
	"testing"
)

func makeTestSystemSpec() *SystemSpec {
	return &SystemSpec{
		ID:         "CTRL-SYS-01",
		Name:       "Avionics Flight Controller",
		AmbientC:   25.0,
		LayerCount: 4,
		PowerRails: []PowerRailSpec{
			{Name: "28V_MAIN", NominalVoltV: 28.0, BrownoutVoltV: 22.0, MaxCurrentA: 12.0, SeriesOhm: 0.03, NominalLoadA: 3.0},
			{Name: "5V_BEC", NominalVoltV: 5.0, BrownoutVoltV: 4.6, MaxCurrentA: 5.0, SeriesOhm: 0.04, NominalLoadA: 1.5},
			{Name: "3V3_MCU", NominalVoltV: 3.3, BrownoutVoltV: 3.0, MaxCurrentA: 2.0, SeriesOhm: 0.05, NominalLoadA: 0.6},
		},
		Parts: []PartRecord{
			{ID: "U1", PartNumber: "STM32H743VIT6", Value: "MCU", Footprint: "LQFP-100", Side: "F.Cu", RailName: "3V3_MCU", XMM: 0, YMM: 0, WidthMM: 14, HeightMM: 14, HeightZMM: 1.6, PowerW: 1.8, ThermalRjbCW: 14, MaxJunctionC: 125},
			{ID: "U2", PartNumber: "LM5164DDAR", Value: "BUCK_5V", Footprint: "SOIC-8", Side: "F.Cu", RailName: "28V_MAIN", XMM: -25, YMM: -10, WidthMM: 6, HeightMM: 6, HeightZMM: 1.7, PowerW: 2.8, ThermalRjbCW: 12, MaxJunctionC: 125},
			{ID: "U3", PartNumber: "ICM-42688-P", Value: "IMU", Footprint: "LGA-14", Side: "F.Cu", RailName: "3V3_MCU", XMM: 15, YMM: 10, WidthMM: 3, HeightMM: 3, HeightZMM: 0.9, PowerW: 0.1, ThermalRjbCW: 25, MaxJunctionC: 105},
			{ID: "C1", PartNumber: "EEH-ZA1H470P", Value: "47uF_POLY_ELEC", Footprint: "CAP_6.3x7.7", Side: "F.Cu", RailName: "28V_MAIN", XMM: -18, YMM: -12, WidthMM: 6.3, HeightMM: 6.3, HeightZMM: 7.7, PowerW: 0.2, ThermalRjbCW: 15, MaxJunctionC: 105},
			{ID: "R1", PartNumber: "RC0603FR-0710KL", Value: "10k", Footprint: "0603", Side: "B.Cu", RailName: "3V3_MCU", XMM: 8, YMM: -5, WidthMM: 1.6, HeightMM: 0.8, HeightZMM: 0.5, PowerW: 0.01},
			{ID: "J1", PartNumber: "D38999/20WB35PN", Value: "MAIN_CONN", Footprint: "D38999_THT", Side: "F.Cu", RailName: "28V_MAIN", XMM: -38, YMM: 0, WidthMM: 16, HeightMM: 16, HeightZMM: 18, IsThroughHole: true, PinCount: 13},
		},
	}
}

func TestAnalyzeMTBF_MonotonicAmbientAndEnvironment(t *testing.T) {
	t.Parallel()

	sys := makeTestSystemSpec()

	repGB, err := AnalyzeMTBF(sys, nil, MTBFOptions{Environment: EnvGroundBenign, AmbientC: 25})
	if err != nil {
		t.Fatalf("AnalyzeMTBF GB: %v", err)
	}
	repAIC, err := AnalyzeMTBF(sys, nil, MTBFOptions{Environment: EnvAirborneInhabited, AmbientC: 25})
	if err != nil {
		t.Fatalf("AnalyzeMTBF AIC: %v", err)
	}
	repAIF, err := AnalyzeMTBF(sys, nil, MTBFOptions{Environment: EnvAirborneUninhabited, AmbientC: 25})
	if err != nil {
		t.Fatalf("AnalyzeMTBF AIF: %v", err)
	}

	if !(repGB.MTBFHours > repAIC.MTBFHours && repAIC.MTBFHours > repAIF.MTBFHours) {
		t.Fatalf("expected MTBF(GB) > MTBF(AIC) > MTBF(AIF), got GB=%.1fh AIC=%.1fh AIF=%.1fh",
			repGB.MTBFHours, repAIC.MTBFHours, repAIF.MTBFHours)
	}
	if len(repGB.TopRiskComponents) == 0 {
		t.Fatal("expected non-empty TopRiskComponents")
	}

	rep55, err := AnalyzeMTBF(sys, nil, MTBFOptions{Environment: EnvGroundBenign, AmbientC: 55})
	if err != nil {
		t.Fatalf("AnalyzeMTBF 55C: %v", err)
	}
	rep85, err := AnalyzeMTBF(sys, nil, MTBFOptions{Environment: EnvGroundBenign, AmbientC: 85})
	if err != nil {
		t.Fatalf("AnalyzeMTBF 85C: %v", err)
	}

	if !(repGB.MTBFHours > rep55.MTBFHours && rep55.MTBFHours > rep85.MTBFHours) {
		t.Fatalf("expected MTBF(25C) > MTBF(55C) > MTBF(85C), got 25C=%.1fh 55C=%.1fh 85C=%.1fh",
			repGB.MTBFHours, rep55.MTBFHours, rep85.MTBFHours)
	}
	if len(rep85.DeratingViolations) == 0 {
		t.Fatalf("expected derating violations at 85C ambient")
	}
	if len(repGB.CapacitorLifetimes) == 0 || len(rep85.CapacitorLifetimes) == 0 {
		t.Fatalf("expected bulk capacitor Arrhenius lifetime entries")
	}
	if !(repGB.CapacitorLifetimes[0].EstimatedHours > rep85.CapacitorLifetimes[0].EstimatedHours) {
		t.Fatalf("expected capacitor Arrhenius lifetime to drop with hotter ambient")
	}
}

func TestWeibullSurvivalAndMeanLife(t *testing.T) {
	t.Parallel()

	// Exponential special case: beta = 1 => R(eta) = 1/e, MTTF = eta.
	r := WeibullSurvival(10000, 1.0, 10000)
	if math.Abs(r-math.Exp(-1)) > 1e-9 {
		t.Errorf("WeibullSurvival(eta, 1, eta) = %.9f, want %.9f", r, math.Exp(-1))
	}
	mean := WeibullMeanLife(1.0, 10000)
	if math.Abs(mean-10000) > 1e-6 {
		t.Errorf("WeibullMeanLife(1, 10000) = %.4f, want 10000", mean)
	}
	// Wear-out beta = 2 => R(0) = 1 and strictly decreasing.
	if WeibullSurvival(0, 2.0, 5000) != 1.0 {
		t.Error("expected R(0) == 1.0")
	}
	if !(WeibullSurvival(1000, 2.0, 5000) > WeibullSurvival(5000, 2.0, 5000)) {
		t.Error("expected WeibullSurvival to decrease with time")
	}
}

func TestInjectFaultAndSystemFMEA(t *testing.T) {
	t.Parallel()

	sys := makeTestSystemSpec()

	res, err := InjectFault(sys, FaultSpec{
		Type:      FaultShortToGND,
		TargetNet: "28V_MAIN",
	})
	if err != nil {
		t.Fatalf("InjectFault ShortToGND: %v", err)
	}
	if !res.OvercurrentAlert || !res.VoltageCollapse || !res.ProtectionTripped || res.FuseTripTimeMS <= 0 {
		t.Fatalf("unexpected short-to-GND fault result: %+v", res)
	}
	if !res.ThermalAlert || res.TempRiseC <= 0 {
		t.Fatalf("expected ThermalAlert and positive TempRiseC, got %+v", res)
	}
	if res.RPN != res.Severity*res.Occurrence*res.Detectability {
		t.Fatalf("RPN mismatch: %d != %d*%d*%d", res.RPN, res.Severity, res.Occurrence, res.Detectability)
	}

	openRes, err := InjectFault(sys, FaultSpec{
		Type:     FaultOpenCircuit,
		TargetID: "J1",
	})
	if err != nil {
		t.Fatalf("InjectFault OpenCircuit: %v", err)
	}
	if openRes.PeakFaultCurrentA != 0 || !openRes.VoltageCollapse {
		t.Fatalf("unexpected open-circuit result: %+v", openRes)
	}

	report, err := RunSystemFMEA(sys)
	if err != nil {
		t.Fatalf("RunSystemFMEA: %v", err)
	}
	if report.TotalCases == 0 || len(report.Entries) != report.TotalCases {
		t.Fatalf("unexpected system FMEA table size: %+v", report)
	}
	for i := 1; i < len(report.Entries); i++ {
		if report.Entries[i].RPN > report.Entries[i-1].RPN {
			t.Fatalf("system FMEA entries not sorted by descending RPN at %d", i)
		}
	}
}

func TestEstimateManufacturingCost_LayerAndVolumeMonotonicity(t *testing.T) {
	t.Parallel()

	sys := makeTestSystemSpec()
	baseCost := CostSpec{
		ID:                sys.ID,
		LengthMM:          90,
		WidthMM:           65,
		Layers:            4,
		OuterCopperOz:     1.0,
		InnerCopperOz:     0.5,
		SubstrateMaterial: "FR4",
		Parts:             sys.Parts,
	}
	opts := DefaultFabOptions()

	prevPCBUnit := 0.0
	for _, layers := range []int{2, 4, 6, 8} {
		spec := baseCost
		spec.Layers = layers
		est, err := EstimateManufacturingCost(&spec, 25, opts)
		if err != nil {
			t.Fatalf("EstimateManufacturingCost %dL: %v", layers, err)
		}
		if est.BarePCBUnitUSD <= prevPCBUnit {
			t.Fatalf("expected BarePCBUnitUSD to increase with layers: %dL=%.4f <= prev=%.4f",
				layers, est.BarePCBUnitUSD, prevPCBUnit)
		}
		prevPCBUnit = est.BarePCBUnitUSD
	}

	prevTotalUnit := 1e12
	for _, qty := range []int{1, 10, 100, 1000} {
		est, err := EstimateManufacturingCost(&baseCost, qty, opts)
		if err != nil {
			t.Fatalf("EstimateManufacturingCost qty=%d: %v", qty, err)
		}
		if est.TotalUnitUSD >= prevTotalUnit {
			t.Fatalf("expected TotalUnitUSD to decrease with volume: qty=%d %.4f >= prev=%.4f",
				qty, est.TotalUnitUSD, prevTotalUnit)
		}
		prevTotalUnit = est.TotalUnitUSD
	}

	haslEst, err := EstimateManufacturingCost(&baseCost, 50, FabOptions{SurfaceFinish: FinishHASL})
	if err != nil {
		t.Fatalf("HASL estimate: %v", err)
	}
	hdiEst, err := EstimateManufacturingCost(&baseCost, 50, FabOptions{
		SurfaceFinish:    FinishENIG,
		ImpedanceControl: true,
		HDIMicrovias:     true,
	})
	if err != nil {
		t.Fatalf("HDI estimate: %v", err)
	}
	if hdiEst.BarePCBUnitUSD <= haslEst.BarePCBUnitUSD {
		t.Fatalf("expected HDI+ENIG+Impedance (%.4f) > HASL (%.4f)",
			hdiEst.BarePCBUnitUSD, haslEst.BarePCBUnitUSD)
	}
	if hdiEst.SupplyChain.SingleSourceCount == 0 || hdiEst.SupplyChain.OverallRiskScore <= 0 {
		t.Fatalf("expected non-zero supply-chain risk, got %+v", hdiEst.SupplyChain)
	}
}
