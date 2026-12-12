package spice

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"
)

func TestVoltageDividerDCExactness(t *testing.T) {
	t.Parallel()
	c := NewCircuit("28V Voltage Divider")
	c.AddVSource("V1", "in", "0", 28.0, 0)
	c.AddResistor("R1", "in", "out", 10_000.0)
	c.AddResistor("R2", "out", "0", 5_000.0)

	dc, err := c.SolveDC()
	if err != nil {
		t.Fatalf("SolveDC: %v", err)
	}
	wantV := 28.0 * (5_000.0 / 15_000.0)
	gotV := dc.NodeVoltages["out"]
	if math.Abs(gotV-wantV) > 1e-7 {
		t.Errorf("V(out) = %.9f V, want %.9f V (err=%.3e)", gotV, wantV, math.Abs(gotV-wantV))
	}
	wantI := -28.0 / 15_000.0
	gotI := dc.BranchCurrents["V1"]
	if math.Abs(gotI-wantI) > 1e-9 {
		t.Errorf("I(V1) = %.9f A, want %.9f A", gotI, wantI)
	}
}

func TestDiodeForwardDropShockley(t *testing.T) {
	t.Parallel()
	c := NewCircuit("Diode Forward Drop")
	c.AddModel(DefaultDiodeModel("D1N4148"))
	c.AddVSource("V1", "in", "0", 5.0, 0)
	c.AddResistor("R1", "in", "anode", 1000.0)
	c.AddDiode("D1", "anode", "0", "D1N4148")

	dc, err := c.SolveDC()
	if err != nil {
		t.Fatalf("SolveDC: %v", err)
	}
	vd := dc.NodeVoltages["anode"]
	if vd < 0.65 || vd > 0.75 {
		t.Fatalf("expected silicon diode forward drop ~0.70V, got %.6f V", vd)
	}
	iRes := (5.0 - vd) / 1000.0
	iShockley := 1e-14 * (math.Exp(vd/ThermalVoltageV) - 1.0)
	relErr := math.Abs(iRes-iShockley) / iRes
	if relErr > 1e-5 {
		t.Errorf("Shockley KCL relative error = %.3e (Vd=%.6f V)", relErr, vd)
	}
}

func TestBJTCommonEmitterDC(t *testing.T) {
	t.Parallel()
	c := NewCircuit("NPN Common Emitter")
	c.AddModel(DefaultBJTModel("Q2N2222", false))
	c.AddVSource("VCC", "vcc", "0", 12.0, 0)
	c.AddVSource("VBB", "vbb", "0", 2.0, 0)
	c.AddResistor("RB", "vbb", "base", 100_000.0)
	c.AddResistor("RC", "vcc", "coll", 2_000.0)
	c.AddBJT("Q1", "coll", "base", "0", "Q2N2222")

	dc, err := c.SolveDC()
	if err != nil {
		t.Fatalf("SolveDC: %v", err)
	}
	vbe := dc.NodeVoltages["base"]
	vce := dc.NodeVoltages["coll"]
	ib := (2.0 - vbe) / 100_000.0
	ic := (12.0 - vce) / 2_000.0
	betaEff := ic / ib
	if vbe < 0.60 || vbe > 0.78 {
		t.Errorf("unexpected Vbe = %.4f V", vbe)
	}
	if betaEff < 80 || betaEff > 130 {
		t.Errorf("unexpected active BJT current gain Ic/Ib = %.2f (want ~100)", betaEff)
	}
}

func TestRCLowPassAC_CutoffWithin01Percent(t *testing.T) {
	t.Parallel()
	const (
		rOhm = 1000.0
		fc   = 1000.0
	)
	cFarad := 1.0 / (2.0 * math.Pi * rOhm * fc)

	c := NewCircuit("RC Low-Pass Filter")
	c.AddVSource("V1", "in", "0", 0, 1.0)
	c.AddResistor("R1", "in", "out", rOhm)
	c.AddCapacitor("C1", "out", "0", cFarad)

	exactAC, err := c.SweepAC(ACSweepConfig{StartHz: fc, StopHz: fc, LogScale: false, LinearPoints: 1})
	if err != nil {
		t.Fatalf("SweepAC at fc: %v", err)
	}
	wantDB := 20.0 * math.Log10(1.0/math.Sqrt2)
	gotDB := exactAC.MagDB["out"][0]
	gotPhase := exactAC.PhaseDeg["out"][0]
	if math.Abs(gotDB-wantDB) > 1e-4 {
		t.Errorf("MagDB(fc) = %.6f dB, want %.6f dB", gotDB, wantDB)
	}
	if math.Abs(gotPhase-(-45.0)) > 1e-4 {
		t.Errorf("Phase(fc) = %.6f deg, want -45.0 deg", gotPhase)
	}

	ac, err := c.SweepAC(ACSweepConfig{StartHz: 100, StopHz: 10_000, PointsPerDec: 200, LogScale: true})
	if err != nil {
		t.Fatalf("SweepAC sweep: %v", err)
	}
	mags := ac.MagDB["out"]
	measuredFC := 0.0
	for i := 1; i < len(ac.FreqsHz); i++ {
		if mags[i-1] >= wantDB && mags[i] <= wantDB {
			frac := (wantDB - mags[i-1]) / (mags[i] - mags[i-1])
			measuredFC = ac.FreqsHz[i-1] + frac*(ac.FreqsHz[i]-ac.FreqsHz[i-1])
			break
		}
	}
	relErrPct := math.Abs(measuredFC-fc) / fc * 100.0
	if relErrPct > 0.1 {
		t.Errorf("RC -3dB cutoff = %.4f Hz, want %.4f Hz (err=%.4f%% > 0.1%%)", measuredFC, fc, relErrPct)
	}
}

func TestRLCResonanceAndTransientRinging(t *testing.T) {
	t.Parallel()
	const (
		rOhm   = 10.0
		lHenry = 1e-3
		cFarad = 1e-6
	)
	f0 := 1.0 / (2.0 * math.Pi * math.Sqrt(lHenry*cFarad))

	cAC := NewCircuit("Series RLC Resonance")
	cAC.AddVSource("V1", "in", "0", 0, 1.0)
	cAC.AddInductor("L1", "in", "n1", lHenry)
	cAC.AddCapacitor("C1", "n1", "vr", cFarad)
	cAC.AddResistor("R1", "vr", "0", rOhm)

	ac, err := cAC.SweepAC(ACSweepConfig{StartHz: 4000, StopHz: 6000, LinearPoints: 2001, LogScale: false})
	if err != nil {
		t.Fatalf("SweepAC RLC: %v", err)
	}
	peakIdx := 0
	peakDB := -1e9
	for i, db := range ac.MagDB["vr"] {
		if db > peakDB {
			peakDB = db
			peakIdx = i
		}
	}
	measuredF0 := ac.FreqsHz[peakIdx]
	relErrPct := math.Abs(measuredF0-f0) / f0 * 100.0
	if relErrPct > 0.1 {
		t.Errorf("RLC resonant peak = %.3f Hz, want %.3f Hz (err=%.4f%% > 0.1%%)", measuredF0, f0, relErrPct)
	}

	cTr := NewCircuit("Series RLC Step Ringing")
	cTr.AddVSource("V1", "in", "0", 5.0, 0)
	cTr.AddResistor("R1", "in", "n1", rOhm)
	cTr.AddInductor("L1", "n1", "vc", lHenry)
	cTr.AddCapacitor("C1", "vc", "0", cFarad)

	tr, err := cTr.SimulateTransient(TransientConfig{
		StepS:                1e-6,
		MaxStepS:             1e-6,
		StopS:                500e-6,
		Method:               MethodTrapezoidal,
		UseInitialConditions: true,
	})
	if err != nil {
		t.Fatalf("SimulateTransient RLC: %v", err)
	}
	vMax := 0.0
	for _, v := range tr.NodeVoltages["vc"] {
		if v > vMax {
			vMax = v
		}
	}
	zeta := rOhm / (2.0 * math.Sqrt(lHenry/cFarad))
	wantPeak := 5.0 * (1.0 + math.Exp(-math.Pi*zeta/math.Sqrt(1.0-zeta*zeta)))
	peakErrPct := math.Abs(vMax-wantPeak) / wantPeak * 100.0
	if peakErrPct > 0.5 {
		t.Errorf("RLC transient overshoot peak = %.4f V, want %.4f V (err=%.3f%%)", vMax, wantPeak, peakErrPct)
	}
}

func TestMOSFETCommonSourceSwitchAndBuckStage(t *testing.T) {
	t.Parallel()

	makeSwitch := func(vGate float64) float64 {
		c := NewCircuit("NMOS Switch")
		c.AddModel(DeviceModel{Name: "NMOS_SW", Type: "NMOS", Vto: 2.0, Kp: 5.0, Lambda: 0.01, W: 1, L: 1})
		c.AddVSource("VDD", "vdd", "0", 12.0, 0)
		c.AddVSource("VG", "gate", "0", vGate, 0)
		c.AddResistor("RL", "vdd", "drain", 100.0)
		c.AddMOSFET("M1", "drain", "gate", "0", "NMOS_SW")
		dc, err := c.SolveDC()
		if err != nil {
			t.Fatalf("SolveDC(Vgs=%.1f): %v", vGate, err)
		}
		return dc.NodeVoltages["drain"]
	}

	vOff := makeSwitch(0.0)
	vOn := makeSwitch(10.0)
	if math.Abs(vOff-12.0) > 1e-4 {
		t.Errorf("NMOS OFF Vds = %.4f V, want ~12.0 V", vOff)
	}
	if vOn > 0.1 {
		t.Errorf("NMOS ON Vds = %.4f V, want < 0.1 V (deep triode)", vOn)
	}

	buck := NewCircuit("28V Buck Output Stage")
	buck.Elements = append(buck.Elements, Element{
		Name: "VPWM", Kind: ElemVSource, Nodes: []string{"sw", "0"},
		Wave: Waveform{
			Kind: WavePulse, V1: 0, V2: 28.0,
			DelayS: 0, RiseS: 50e-9, FallS: 50e-9, WidthS: 5e-6, PeriodS: 10e-6,
		},
	})
	buck.AddInductor("L1", "sw", "vout", 22e-6)
	buck.AddCapacitor("C1", "vout", "0", 10e-6)
	buck.AddResistor("RLOAD", "vout", "0", 5.0)

	tr, err := buck.SimulateTransient(TransientConfig{
		StepS:                0.25e-6,
		MaxStepS:             0.25e-6,
		StopS:                400e-6,
		Method:               MethodTrapezoidal,
		UseInitialConditions: true,
	})
	if err != nil {
		t.Fatalf("SimulateTransient Buck: %v", err)
	}
	sum := 0.0
	cnt := 0
	for i, ts := range tr.Times {
		if ts >= 360e-6 {
			sum += tr.NodeVoltages["vout"][i]
			cnt++
		}
	}
	vAvg := sum / float64(cnt)
	if math.Abs(vAvg-14.0) > 0.6 {
		t.Errorf("Buck 50%% duty average Vout = %.3f V, want ~14.0 V", vAvg)
	}
}

func TestNoiseSensitivityAndMonteCarlo(t *testing.T) {
	t.Parallel()

	cNoise := NewCircuit("Resistor Thermal Noise")
	cNoise.AddResistor("R1", "out", "0", 10_000.0)
	nr, err := cNoise.AnalyzeNoise(NoiseConfig{
		OutputNode: "out", StartHz: 100, StopHz: 10_000, PointsPerDec: 10, TempK: DefaultTempK,
	})
	if err != nil {
		t.Fatalf("AnalyzeNoise: %v", err)
	}
	wantPSD := math.Sqrt(4.0 * BoltzmannK * DefaultTempK * 10_000.0)
	relErr := math.Abs(nr.OutputPSD[0]-wantPSD) / wantPSD
	if relErr > 1e-3 {
		t.Errorf("Thermal noise PSD = %.4e V/sqrt(Hz), want %.4e (relErr=%.4f)", nr.OutputPSD[0], wantPSD, relErr)
	}

	cDiv := NewCircuit("Divider Tolerance")
	cDiv.AddVSource("V1", "in", "0", 10.0, 0)
	cDiv.Elements = append(cDiv.Elements,
		Element{Name: "R1", Kind: ElemResistor, Nodes: []string{"in", "out"}, Value: 10_000, Tolerance: 0.01},
		Element{Name: "R2", Kind: ElemResistor, Nodes: []string{"out", "0"}, Value: 10_000, Tolerance: 0.01},
	)

	sens, err := cDiv.AnalyzeSensitivity("out", 1e-4)
	if err != nil {
		t.Fatalf("AnalyzeSensitivity: %v", err)
	}
	for _, e := range sens.Entries {
		switch e.ElementName {
		case "R1":
			if math.Abs(e.Normalized-(-0.5)) > 1e-3 {
				t.Errorf("S_R1 = %.5f, want -0.5", e.Normalized)
			}
		case "R2":
			if math.Abs(e.Normalized-0.5) > 1e-3 {
				t.Errorf("S_R2 = %.5f, want +0.5", e.Normalized)
			}
		case "V1":
			if math.Abs(e.Normalized-1.0) > 1e-3 {
				t.Errorf("S_V1 = %.5f, want +1.0", e.Normalized)
			}
		}
	}

	mc, err := cDiv.RunMonteCarlo(MonteCarloConfig{
		TargetNode: "out", Trials: 200, Seed: 42, Gaussian: true,
		CheckSpec: true, SpecMinV: 4.90, SpecMaxV: 5.10, Workers: 4,
	})
	if err != nil {
		t.Fatalf("RunMonteCarlo: %v", err)
	}
	if math.Abs(mc.MeanV-5.0) > 0.02 || mc.StdDevV <= 0 || mc.Yield < 0.95 {
		t.Errorf("unexpected Monte Carlo result: mean=%.4f std=%.5f yield=%.3f", mc.MeanV, mc.StdDevV, mc.Yield)
	}
}

func TestNGSpiceBridgeFallbackAndSafety(t *testing.T) {
	t.Parallel()
	b := &NGSpiceBridge{BinaryPath: ""}
	if b.IsAvailable() {
		t.Fatal("empty BinaryPath must not report available")
	}
	_, err := b.RunBatch(context.Background(), "* test\n.end\n", time.Second)
	if !errors.Is(err, ErrNGSpiceNotInstalled) {
		t.Errorf("expected ErrNGSpiceNotInstalled, got %v", err)
	}
	if err := validateNetlistSafety("* bad\n.shell rm -rf /\n.end\n"); err == nil {
		t.Error("expected validateNetlistSafety to reject .shell directive")
	}
}
