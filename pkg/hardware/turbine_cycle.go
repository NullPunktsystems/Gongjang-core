package hardware

import "math"

// TurbineCycleParams holds interactive gas-turbine sizing parameters for
// parametric engine scaling (e.g., UI sliders).
type TurbineCycleParams struct {
	DiameterM      float64 // Fan/intake diameter [m]
	BPR            float64 // Bypass ratio (>= 0)
	LPCStages      int     // Low-pressure compressor/fan stages
	HPCStages      int     // High-pressure compressor stages
	CombustorTempK float64 // Turbine inlet temperature T4 [K]
	Afterburner    bool    // True when an afterburner/augmentor is fitted
	ABTempK        float64 // Afterburner peak temperature T7 [K]
}

// TurbineCycleEstimate holds sea-level static performance and physical sizing
// outputs derived from TurbineCycleParams.
type TurbineCycleEstimate struct {
	DryThrustKN    float64
	ABThrustKN     float64
	DryMassKg      float64
	LengthM        float64
	OPR            float64
	FPR            float64
	MassFlowKgS    float64
	TSFCDry        float64 // g/(kN*s)
	TSFCAB         float64 // g/(kN*s)
	SpecificThrust float64 // N/(kg/s)
}

func clampFinite(val, lo, hi, fallback float64) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return fallback
	}
	if val < lo {
		return lo
	}
	if val > hi {
		return hi
	}
	return val
}

func clampPositiveOrDefault(val, lo, hi, def float64) float64 {
	if val == 0 || math.IsNaN(val) || math.IsInf(val, 0) {
		return def
	}
	if val < lo {
		return lo
	}
	if val > hi {
		return hi
	}
	return val
}

func clampIntOrDefault(val, lo, hi, def int) int {
	if val == 0 {
		return def
	}
	if val < lo {
		return lo
	}
	if val > hi {
		return hi
	}
	return val
}

// EstimateCycleFromTurbineParams computes physically coupled sea-level static
// thrust, dry mass, length, pressure ratios, mass flow, and TSFC from
// gas-turbine design parameters.
func EstimateCycleFromTurbineParams(p TurbineCycleParams) TurbineCycleEstimate {
	diam := clampPositiveOrDefault(p.DiameterM, 0.25, 4.0, 1.0)
	bpr := clampFinite(p.BPR, 0.0, 14.0, 0.6)
	lpc := clampIntOrDefault(p.LPCStages, 1, 6, 3)
	hpc := clampIntOrDefault(p.HPCStages, 1, 14, 6)
	t4 := clampPositiveOrDefault(p.CombustorTempK, 1050.0, 2250.0, 1750.0)
	t7 := clampPositiveOrDefault(p.ABTempK, 1550.0, 2400.0, 2050.0)

	prLPCStage := clampFinite(1.38-0.025*math.Min(bpr, 8.0), 1.14, 1.42, 1.30)
	fanStages := math.Min(float64(lpc), 3.0)
	fpr := clampFinite(math.Pow(prLPCStage, fanStages), 1.35, 4.8, 2.2)

	oprRaw := fpr * math.Pow(1.32, float64(hpc))
	opr := clampFinite(oprRaw, 4.0, 65.0, 25.0)

	const (
		hubTipFactor = 0.8976 // 1 - 0.32^2
		specificFlow = 185.0  // kg/(s*m^2) corrected SLS flow
		tAmbientK    = 288.15
		aAmbientMS   = 340.3
		gammaExp     = 0.2857142857 // (gamma - 1) / gamma for gamma = 1.4
	)
	annulusArea := 0.25 * math.Pi * diam * diam * hubTipFactor
	massFlow := annulusArea * specificFlow

	tauLambda := t4 / tAmbientK
	tauC := math.Pow(opr, gammaExp)
	cycleTerm := math.Max(0.35, 1.80*(tauLambda-tauC)*(1.0-1.0/tauC))
	coreJetVel := aAmbientMS * math.Sqrt(cycleTerm)
	effJetVel := coreJetVel / math.Sqrt(1.0+0.85*bpr)

	dryThrustKN := (massFlow * effJetVel) / 1000.0
	specificThrust := effJetVel

	tsfcDry := 23.5 * math.Pow(25.0/opr, 0.12) / (1.0 + 0.14*bpr)
	tsfcDry = clampFinite(tsfcDry, 9.0, 38.0, 21.0)

	abThrustKN := dryThrustKN
	tsfcAB := 0.0
	if p.Afterburner {
		abRatio := math.Max(1.0, t7/math.Max(t4*0.48, 800.0))
		abBoost := 1.0 + (math.Sqrt(abRatio)-1.0)*0.95/(1.0+0.12*bpr)
		abThrustKN = dryThrustKN * math.Max(1.05, abBoost)
		tsfcAB = tsfcDry * (2.15 + 0.35*math.Max(0.0, (t7-1600.0)/600.0))
		tsfcAB = clampFinite(tsfcAB, 40.0, 75.0, 54.0)
	}

	stageLen := 1.55 + 0.11*float64(lpc) + 0.08*float64(hpc)
	lengthM := diam * stageLen / math.Pow(1.0+0.35*bpr, 0.35)
	if p.Afterburner {
		lengthM += diam * 1.55
	}

	abMassFactor := 1.0
	if p.Afterburner {
		abMassFactor = 1.18
	}
	stageMassFactor := 1.0 + 0.015*float64(lpc+hpc-9)
	if stageMassFactor < 0.85 {
		stageMassFactor = 0.85
	}
	dryMassKg := 15.5 * math.Pow(math.Max(dryThrustKN, 1.0), 0.88) *
		(1.0 + 0.045*bpr) * abMassFactor * stageMassFactor

	return TurbineCycleEstimate{
		DryThrustKN:    dryThrustKN,
		ABThrustKN:     abThrustKN,
		DryMassKg:      dryMassKg,
		LengthM:        lengthM,
		OPR:            opr,
		FPR:            fpr,
		MassFlowKgS:    massFlow,
		TSFCDry:        tsfcDry,
		TSFCAB:         tsfcAB,
		SpecificThrust: specificThrust,
	}
}
