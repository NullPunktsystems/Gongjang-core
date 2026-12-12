package calc

import (
	"fmt"
	"math"
)

const (
	isaGammaAir       = 1.4
	isaSpecificGasAir = 287.05287 // J/(kg*K), dry air
	mu0HenryPerM      = 4.0 * math.Pi * 1e-7
)

func checkFiniteResult(name string, v float64) (float64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("calc: %s result is not finite (got %v)", name, v)
	}
	return v, nil
}

// ReynoldsNumber returns the dimensionless Reynolds number Re = rho*vel*length/mu
// for density rho (kg/m^3), velocity vel (m/s), characteristic length (m), and
// dynamic viscosity mu (Pa*s).
func ReynoldsNumber(rho, vel, length, mu float64) (float64, error) {
	if err := checkPos("rho", rho); err != nil {
		return 0, err
	}
	if err := checkNonNeg("vel", vel); err != nil {
		return 0, err
	}
	if err := checkPos("length", length); err != nil {
		return 0, err
	}
	if err := checkPos("mu", mu); err != nil {
		return 0, err
	}
	return checkFiniteResult("ReynoldsNumber", (rho*vel*length)/mu)
}

// MachFromTAS returns the Mach number for true airspeed tasMS (m/s) and static
// air temperature tempK (K) using ISA dry-air speed of sound (gamma = 1.4, R = 287.05287).
func MachFromTAS(tasMS, tempK float64) (float64, error) {
	if err := checkNonNeg("tasMS", tasMS); err != nil {
		return 0, err
	}
	if err := checkPos("tempK", tempK); err != nil {
		return 0, err
	}
	speedOfSound := math.Sqrt(isaGammaAir * isaSpecificGasAir * tempK)
	return checkFiniteResult("MachFromTAS", tasMS/speedOfSound)
}

// DynamicPressure returns the incompressible dynamic pressure q = 0.5*rho*vel^2 (Pa)
// for air density rho (kg/m^3) and speed vel (m/s).
func DynamicPressure(rho, vel float64) (float64, error) {
	if err := checkPos("rho", rho); err != nil {
		return 0, err
	}
	if err := checkNonNeg("vel", vel); err != nil {
		return 0, err
	}
	return checkFiniteResult("DynamicPressure", 0.5*rho*vel*vel)
}

// ISAStagnationTemp returns the isentropic total (stagnation) temperature T0 (K)
// for static temperature tempK (K), Mach number mach, and specific heat ratio gamma (> 1).
func ISAStagnationTemp(tempK, mach, gamma float64) (float64, error) {
	if err := checkPos("tempK", tempK); err != nil {
		return 0, err
	}
	if err := checkNonNeg("mach", mach); err != nil {
		return 0, err
	}
	if math.IsNaN(gamma) || math.IsInf(gamma, 0) || gamma <= 1.0 {
		return 0, fmt.Errorf("calc: gamma must be finite and > 1.0 (got %v)", gamma)
	}
	return checkFiniteResult("ISAStagnationTemp", tempK*(1.0+0.5*(gamma-1.0)*mach*mach))
}

// SkinDepthCopperMM returns the electromagnetic skin depth in annealed copper
// (millimeters) at frequency freqHz (Hz) at 20 C (rho = 1.724e-8 Ohm*m).
func SkinDepthCopperMM(freqHz float64) (float64, error) {
	if err := checkPos("freqHz", freqHz); err != nil {
		return 0, err
	}
	depthM := math.Sqrt(copperRho20 / (math.Pi * freqHz * mu0HenryPerM))
	return checkFiniteResult("SkinDepthCopperMM", depthM*1000.0)
}

// MicrostripDiffImpedance returns the edge-coupled differential microstrip
// impedance Zdiff (Ohm) using the IPC-2141 coupling factor from single-ended
// impedance z0Single (Ohm), edge-to-edge spacingMM (mm), and dielectric heightMM (mm).
func MicrostripDiffImpedance(z0Single, spacingMM, heightMM float64) (float64, error) {
	if err := checkPos("z0Single", z0Single); err != nil {
		return 0, err
	}
	if err := checkPos("spacingMM", spacingMM); err != nil {
		return 0, err
	}
	if err := checkPos("heightMM", heightMM); err != nil {
		return 0, err
	}
	coupling := 0.48 * math.Exp(-0.96*spacingMM/heightMM)
	return checkFiniteResult("MicrostripDiffImpedance", 2.0*z0Single*(1.0-coupling))
}

// ViaInductanceNH returns the Goldfarb-Pucel plated via inductance (nH) for
// barrel heightMM (mm) and drill diameter drillDiamMM (mm). Negative values
// for extreme aspect ratios are clamped to 0.
func ViaInductanceNH(heightMM, drillDiamMM float64) (float64, error) {
	if err := checkPos("heightMM", heightMM); err != nil {
		return 0, err
	}
	if err := checkPos("drillDiamMM", drillDiamMM); err != nil {
		return 0, err
	}
	l := 0.2 * heightMM * (math.Log(4.0*heightMM/drillDiamMM) + 1.0)
	if l < 0 {
		l = 0
	}
	return checkFiniteResult("ViaInductanceNH", l)
}

// TraceCurrentCapacityA returns the steady-state copper trace current capacity (A)
// using the analytical IPC-2152 / IPC-2221 curve for cross-sectional areaMM2 (mm^2),
// allowable temperature rise deltaTC (C), and layer placement (external vs internal).
func TraceCurrentCapacityA(areaMM2, deltaTC float64, external bool) (float64, error) {
	if err := checkPos("areaMM2", areaMM2); err != nil {
		return 0, err
	}
	if err := checkPos("deltaTC", deltaTC); err != nil {
		return 0, err
	}
	k := 0.024
	if external {
		k = 0.048
	}
	areaMil2 := areaMM2 / (mmPerMil * mmPerMil)
	return checkFiniteResult("TraceCurrentCapacityA", k*math.Pow(deltaTC, 0.44)*math.Pow(areaMil2, 0.725))
}
