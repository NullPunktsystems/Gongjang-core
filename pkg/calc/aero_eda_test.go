package calc_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/calc"
)

func TestReynoldsNumber(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		rho     float64
		vel     float64
		length  float64
		mu      float64
		want    float64
		tol     float64
		wantErr bool
	}{
		{name: "ISA sea level 100 m/s", rho: 1.225, vel: 100, length: 1.0, mu: 1.7894e-5, want: 6845870.124, tol: 0.1},
		{name: "zero velocity", rho: 1.225, vel: 0, length: 1.0, mu: 1.7894e-5, want: 0, tol: 1e-12},
		{name: "water flow", rho: 998.2, vel: 2.0, length: 0.5, mu: 1.002e-3, want: 996207.585, tol: 0.1},
		{name: "zero rho", rho: 0, vel: 10, length: 1, mu: 1e-5, wantErr: true},
		{name: "negative vel", rho: 1.225, vel: -1, length: 1, mu: 1e-5, wantErr: true},
		{name: "zero length", rho: 1.225, vel: 10, length: 0, mu: 1e-5, wantErr: true},
		{name: "zero mu", rho: 1.225, vel: 10, length: 1, mu: 0, wantErr: true},
		{name: "NaN rho", rho: math.NaN(), vel: 10, length: 1, mu: 1e-5, wantErr: true},
		{name: "Inf vel", rho: 1.225, vel: math.Inf(1), length: 1, mu: 1e-5, wantErr: true},
		{name: "overflow result", rho: 1e200, vel: 1e200, length: 1, mu: 1, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := calc.ReynoldsNumber(tc.rho, tc.vel, tc.length, tc.mu)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if math.Abs(got-tc.want) > tc.tol {
				t.Errorf("ReynoldsNumber = %.6f, want %.6f (tol %.6f)", got, tc.want, tc.tol)
			}
		})
	}
}

func TestMachFromTAS(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		tasMS   float64
		tempK   float64
		want    float64
		tol     float64
		wantErr bool
	}{
		{name: "sea level Mach 1", tasMS: 340.294, tempK: 288.15, want: 1.0, tol: 1e-4},
		{name: "zero TAS", tasMS: 0, tempK: 288.15, want: 0.0, tol: 1e-12},
		{name: "tropopause cruise", tasMS: 250.0, tempK: 216.65, want: 0.847258, tol: 1e-4},
		{name: "negative TAS", tasMS: -5, tempK: 288.15, wantErr: true},
		{name: "zero temp", tasMS: 100, tempK: 0, wantErr: true},
		{name: "negative temp", tasMS: 100, tempK: -10, wantErr: true},
		{name: "NaN temp", tasMS: 100, tempK: math.NaN(), wantErr: true},
		{name: "Inf TAS", tasMS: math.Inf(1), tempK: 288.15, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := calc.MachFromTAS(tc.tasMS, tc.tempK)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if math.Abs(got-tc.want) > tc.tol {
				t.Errorf("MachFromTAS = %.6f, want %.6f (tol %.6f)", got, tc.want, tc.tol)
			}
		})
	}
}

func TestDynamicPressure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		rho     float64
		vel     float64
		want    float64
		tol     float64
		wantErr bool
	}{
		{name: "sea level 100 m/s", rho: 1.225, vel: 100, want: 6125.0, tol: 1e-9},
		{name: "zero velocity", rho: 1.225, vel: 0, want: 0.0, tol: 1e-12},
		{name: "high altitude cruise", rho: 0.36391, vel: 250, want: 11372.1875, tol: 1e-6},
		{name: "zero rho", rho: 0, vel: 10, wantErr: true},
		{name: "negative vel", rho: 1.225, vel: -10, wantErr: true},
		{name: "NaN rho", rho: math.NaN(), vel: 10, wantErr: true},
		{name: "Inf result", rho: 1e200, vel: 1e200, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := calc.DynamicPressure(tc.rho, tc.vel)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if math.Abs(got-tc.want) > tc.tol {
				t.Errorf("DynamicPressure = %.6f, want %.6f (tol %.6f)", got, tc.want, tc.tol)
			}
		})
	}
}

func TestISAStagnationTemp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		tempK   float64
		mach    float64
		gamma   float64
		want    float64
		tol     float64
		wantErr bool
	}{
		{name: "static Mach 0", tempK: 288.15, mach: 0, gamma: 1.4, want: 288.15, tol: 1e-9},
		{name: "Mach 1 sea level", tempK: 288.15, mach: 1.0, gamma: 1.4, want: 345.78, tol: 1e-9},
		{name: "Mach 2 tropopause", tempK: 216.65, mach: 2.0, gamma: 1.4, want: 389.97, tol: 1e-9},
		{name: "zero temp", tempK: 0, mach: 1.0, gamma: 1.4, wantErr: true},
		{name: "negative mach", tempK: 288.15, mach: -0.5, gamma: 1.4, wantErr: true},
		{name: "gamma <= 1", tempK: 288.15, mach: 1.0, gamma: 1.0, wantErr: true},
		{name: "NaN gamma", tempK: 288.15, mach: 1.0, gamma: math.NaN(), wantErr: true},
		{name: "Inf mach", tempK: 288.15, mach: math.Inf(1), gamma: 1.4, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := calc.ISAStagnationTemp(tc.tempK, tc.mach, tc.gamma)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if math.Abs(got-tc.want) > tc.tol {
				t.Errorf("ISAStagnationTemp = %.6f, want %.6f (tol %.6f)", got, tc.want, tc.tol)
			}
		})
	}
}

func TestSkinDepthCopperMM(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		freqHz  float64
		want    float64
		tol     float64
		wantErr bool
	}{
		{name: "1 MHz", freqHz: 1e6, want: 0.066083, tol: 1e-4},
		{name: "100 MHz", freqHz: 1e8, want: 0.006608, tol: 1e-5},
		{name: "1 GHz", freqHz: 1e9, want: 0.002090, tol: 1e-5},
		{name: "zero freq", freqHz: 0, wantErr: true},
		{name: "negative freq", freqHz: -1e6, wantErr: true},
		{name: "NaN freq", freqHz: math.NaN(), wantErr: true},
		{name: "Inf freq", freqHz: math.Inf(1), wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := calc.SkinDepthCopperMM(tc.freqHz)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if math.Abs(got-tc.want) > tc.tol {
				t.Errorf("SkinDepthCopperMM = %.8f, want %.8f (tol %.8f)", got, tc.want, tc.tol)
			}
		})
	}

	d1, _ := calc.SkinDepthCopperMM(1e6)
	d4, _ := calc.SkinDepthCopperMM(4e6)
	if math.Abs(d4-0.5*d1) > 1e-12 {
		t.Errorf("expected 4x frequency to halve skin depth: d1=%.12f d4=%.12f", d1, d4)
	}
}

func TestMicrostripDiffImpedance(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		z0Single  float64
		spacingMM float64
		heightMM  float64
		want      float64
		tol       float64
		wantErr   bool
	}{
		{name: "50 ohm s=h", z0Single: 50, spacingMM: 0.20, heightMM: 0.20, want: 81.62114, tol: 1e-3},
		{name: "50 ohm wide spacing", z0Single: 50, spacingMM: 10.0, heightMM: 0.20, want: 100.0, tol: 1e-6},
		{name: "zero z0", z0Single: 0, spacingMM: 0.2, heightMM: 0.2, wantErr: true},
		{name: "zero spacing", z0Single: 50, spacingMM: 0, heightMM: 0.2, wantErr: true},
		{name: "negative height", z0Single: 50, spacingMM: 0.2, heightMM: -0.2, wantErr: true},
		{name: "NaN z0", z0Single: math.NaN(), spacingMM: 0.2, heightMM: 0.2, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := calc.MicrostripDiffImpedance(tc.z0Single, tc.spacingMM, tc.heightMM)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if math.Abs(got-tc.want) > tc.tol {
				t.Errorf("MicrostripDiffImpedance = %.6f, want %.6f (tol %.6f)", got, tc.want, tc.tol)
			}
		})
	}

	tight, _ := calc.MicrostripDiffImpedance(50, 0.15, 0.20)
	loose, _ := calc.MicrostripDiffImpedance(50, 0.50, 0.20)
	if tight >= loose || loose >= 100.0 {
		t.Errorf("expected tight (%.3f) < loose (%.3f) < 2*Z0 (100)", tight, loose)
	}
}

func TestViaInductanceNH(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		heightMM    float64
		drillDiamMM float64
		want        float64
		tol         float64
		wantErr     bool
	}{
		{name: "1.6mm board 0.3mm drill", heightMM: 1.60, drillDiamMM: 0.30, want: 1.299287, tol: 1e-4},
		{name: "clamped extreme aspect ratio", heightMM: 0.05, drillDiamMM: 1.0, want: 0.0, tol: 1e-12},
		{name: "zero height", heightMM: 0, drillDiamMM: 0.3, wantErr: true},
		{name: "negative drill", heightMM: 1.6, drillDiamMM: -0.3, wantErr: true},
		{name: "NaN height", heightMM: math.NaN(), drillDiamMM: 0.3, wantErr: true},
		{name: "Inf drill", heightMM: 1.6, drillDiamMM: math.Inf(1), wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := calc.ViaInductanceNH(tc.heightMM, tc.drillDiamMM)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if math.Abs(got-tc.want) > tc.tol {
				t.Errorf("ViaInductanceNH = %.6f, want %.6f (tol %.6f)", got, tc.want, tc.tol)
			}
		})
	}

	viaRes, err := calc.ViaElectrical(0.30, 0.60, 1.00, 1.60, 0.025, 20.0, 4.2)
	if err != nil {
		t.Fatalf("ViaElectrical: %v", err)
	}
	ind, err := calc.ViaInductanceNH(1.60, 0.30)
	if err != nil {
		t.Fatalf("ViaInductanceNH: %v", err)
	}
	if math.Abs(ind-viaRes.InductanceNH) > 1e-12 {
		t.Errorf("ViaInductanceNH (%.12f) != ViaElectrical.InductanceNH (%.12f)", ind, viaRes.InductanceNH)
	}
}

func TestTraceCurrentCapacityA(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		areaMM2  float64
		deltaTC  float64
		external bool
		wantErr  bool
	}{
		{name: "external 0.1 mm2 10C", areaMM2: 0.1, deltaTC: 10, external: true},
		{name: "internal 0.1 mm2 10C", areaMM2: 0.1, deltaTC: 10, external: false},
		{name: "zero area", areaMM2: 0, deltaTC: 10, external: true, wantErr: true},
		{name: "negative deltaT", areaMM2: 0.1, deltaTC: -5, external: true, wantErr: true},
		{name: "NaN area", areaMM2: math.NaN(), deltaTC: 10, external: true, wantErr: true},
		{name: "Inf deltaT", areaMM2: 0.1, deltaTC: math.Inf(1), external: false, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := calc.TraceCurrentCapacityA(tc.areaMM2, tc.deltaTC, tc.external)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got <= 0 || math.IsNaN(got) || math.IsInf(got, 0) {
				t.Errorf("expected finite positive current, got %v", got)
			}
		})
	}

	extI, _ := calc.TraceCurrentCapacityA(0.1, 20, true)
	intI, _ := calc.TraceCurrentCapacityA(0.1, 20, false)
	if math.Abs(extI-2.0*intI) > 1e-12 {
		t.Errorf("expected external (%.12f) == 2 * internal (%.12f)", extI, intI)
	}

	// Verify exact agreement with IPC2152CurrentA for 1 oz (1.378 mil) copper, 1 mm wide.
	areaMM2 := 1.0 * 1.378 * 0.0254
	wantI, err := calc.IPC2152CurrentA(1.0, 20.0, 1.0, false)
	if err != nil {
		t.Fatalf("IPC2152CurrentA: %v", err)
	}
	gotI, err := calc.TraceCurrentCapacityA(areaMM2, 20.0, true)
	if err != nil {
		t.Fatalf("TraceCurrentCapacityA: %v", err)
	}
	if math.Abs(gotI-wantI) > 1e-12 {
		t.Errorf("TraceCurrentCapacityA (%.12f) != IPC2152CurrentA (%.12f)", gotI, wantI)
	}
}
