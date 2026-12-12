// Package calc provides a pure-Go electrical and PCB engineering calculator
// suite: IPC-2152 trace width and ampacity, Hammerstad-Jensen / Cohn / Waddell
// transmission-line impedance, via electrical/thermal modeling, IPC-2221B
// altitude-derated clearance, E24/E96 resistor divider synthesis, RF Pi/Tee
// attenuators, and heatsink thermal budgets.
package calc

import (
	"errors"
	"fmt"
	"math"
)

const (
	mmPerMil        = 0.0254
	milPerOzCopper  = 1.378
	speedOfLightMMs = 299.792458
	copperRho20     = 1.724e-8
	copperTempCoeff = 0.00393
	copperThermalK  = 385.0
	eta0Ohm         = 376.730313668
)

// ImpedanceResult holds single-ended transmission line characteristics.
type ImpedanceResult struct {
	Z0Ohm        float64 `json:"z0_ohm"`
	EpsEff       float64 `json:"eps_eff"`
	DelayPSPerMM float64 `json:"delay_ps_per_mm"`
}

// DiffImpedanceResult holds coupled differential pair transmission line characteristics.
type DiffImpedanceResult struct {
	ZDiffOhm     float64 `json:"z_diff_ohm"`
	ZOddOhm      float64 `json:"z_odd_ohm"`
	ZEvenOhm     float64 `json:"z_even_ohm"`
	Z0SingleOhm  float64 `json:"z0_single_ohm"`
	EpsEff       float64 `json:"eps_eff"`
	DelayPSPerMM float64 `json:"delay_ps_per_mm"`
}

// ViaElectricalResult holds plated via electrical and thermal parameters.
type ViaElectricalResult struct {
	MaxCurrentA      float64 `json:"max_current_a"`
	DCResistanceMOhm float64 `json:"dc_resistance_mohm"`
	InductanceNH     float64 `json:"inductance_nh"`
	CapacitancePF    float64 `json:"capacitance_pf"`
	ThermalResCW     float64 `json:"thermal_res_c_per_w"`
}

// ClearanceEnv identifies the conductor coating/layer class for IPC-2221B Table 6-1.
type ClearanceEnv string

const (
	EnvInternal          ClearanceEnv = "internal"
	EnvExternalUncoated  ClearanceEnv = "external_uncoated"
	EnvExternalCoated    ClearanceEnv = "external_coated"
	EnvExternalConformal ClearanceEnv = "external_conformal"
)

// ESeries selects a standard IEC 60063 resistor decade series.
type ESeries string

const (
	SeriesE24 ESeries = "E24"
	SeriesE96 ESeries = "E96"
)

// DividerResult holds the optimal standard resistor divider pair for a target Vout.
type DividerResult struct {
	RTopOhm     float64 `json:"r_top_ohm"`
	RBotOhm     float64 `json:"r_bot_ohm"`
	ActualVoutV float64 `json:"actual_vout_v"`
	ErrorPct    float64 `json:"error_pct"`
}

// AttenuatorTopology selects Pi or Tee resistive RF attenuator topology.
type AttenuatorTopology string

const (
	TopologyPi  AttenuatorTopology = "pi"
	TopologyTee AttenuatorTopology = "tee"
)

// AttenuatorResult holds matched RF attenuator resistor values.
type AttenuatorResult struct {
	Topology   AttenuatorTopology `json:"topology"`
	RSeriesOhm float64            `json:"r_series_ohm"`
	RShuntOhm  float64            `json:"r_shunt_ohm"`
}

// HeatsinkResult holds junction-to-ambient heatsink thermal budget results.
type HeatsinkResult struct {
	MaxTotalRThetaJA    float64 `json:"max_total_r_theta_ja_cw"`
	MaxRequiredRThetaSA float64 `json:"max_required_r_theta_sa_cw"`
	JunctionMarginC     float64 `json:"junction_margin_c"`
	Feasible            bool    `json:"feasible"`
}

func checkPos(name string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return fmt.Errorf("calc: %s must be finite and > 0 (got %v)", name, v)
	}
	return nil
}

func checkNonNeg(name string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return fmt.Errorf("calc: %s must be finite and >= 0 (got %v)", name, v)
	}
	return nil
}

// IPC2152TraceWidthMM computes the minimum copper trace width in millimeters
// required to carry currentA at temperature rise tempRiseC on copperOz copper.
func IPC2152TraceWidthMM(currentA, tempRiseC, copperOz float64, internal bool) (float64, error) {
	if err := checkPos("currentA", currentA); err != nil {
		return 0, err
	}
	if err := checkPos("tempRiseC", tempRiseC); err != nil {
		return 0, err
	}
	if err := checkPos("copperOz", copperOz); err != nil {
		return 0, err
	}

	k := 0.048
	if internal {
		k = 0.024
	}
	areaMil2 := math.Pow(currentA/(k*math.Pow(tempRiseC, 0.44)), 1.0/0.725)
	widthMil := areaMil2 / (copperOz * milPerOzCopper)
	return widthMil * mmPerMil, nil
}

// IPC2152CurrentA computes the maximum steady-state current capacity in Amperes
// for a copper trace of widthMM at tempRiseC on copperOz copper.
func IPC2152CurrentA(widthMM, tempRiseC, copperOz float64, internal bool) (float64, error) {
	if err := checkPos("widthMM", widthMM); err != nil {
		return 0, err
	}
	if err := checkPos("tempRiseC", tempRiseC); err != nil {
		return 0, err
	}
	if err := checkPos("copperOz", copperOz); err != nil {
		return 0, err
	}

	k := 0.048
	if internal {
		k = 0.024
	}
	widthMil := widthMM / mmPerMil
	areaMil2 := widthMil * copperOz * milPerOzCopper
	return k * math.Pow(tempRiseC, 0.44) * math.Pow(areaMil2, 0.725), nil
}

// MicrostripZ0 computes single-ended outer-layer microstrip characteristic
// impedance using the Hammerstad-Jensen model with finite copper thickness correction.
func MicrostripZ0(widthMM, heightMM, thicknessMM, er float64) (ImpedanceResult, error) {
	if err := checkPos("widthMM", widthMM); err != nil {
		return ImpedanceResult{}, err
	}
	if err := checkPos("heightMM", heightMM); err != nil {
		return ImpedanceResult{}, err
	}
	if err := checkNonNeg("thicknessMM", thicknessMM); err != nil {
		return ImpedanceResult{}, err
	}
	if math.IsNaN(er) || math.IsInf(er, 0) || er < 1.0 {
		return ImpedanceResult{}, fmt.Errorf("calc: er must be finite and >= 1.0 (got %v)", er)
	}

	u := widthMM / heightMM
	if thicknessMM > 0 {
		tNorm := thicknessMM / heightMM
		deltaU := (tNorm / math.Pi) * math.Log(1.0+(4.0*math.E)/(tNorm*math.Pow(1.0/math.Tanh(math.Sqrt(6.517*u)), 2)))
		u += 0.5 * deltaU * (1.0 + 1.0/math.Cosh(math.Sqrt(er-1.0)))
	}

	a := 1.0 + (1.0/49.0)*math.Log((math.Pow(u, 4)+math.Pow(u/52.0, 2))/(math.Pow(u, 4)+0.432)) +
		(1.0/18.7)*math.Log(1.0+math.Pow(u/18.1, 3))
	b := 0.564 * math.Pow((er-0.9)/(er+3.0), 0.053)
	epsEff := (er+1.0)/2.0 + ((er-1.0)/2.0)*math.Pow(1.0+10.0/u, -a*b)

	f := 6.0 + (2.0*math.Pi-6.0)*math.Exp(-math.Pow(30.666/u, 0.7528))
	z0Air := (eta0Ohm / (2.0 * math.Pi)) * math.Log(f/u+math.Sqrt(1.0+math.Pow(2.0/u, 2)))
	z0 := z0Air / math.Sqrt(epsEff)

	delay := 1000.0 * math.Sqrt(epsEff) / speedOfLightMMs
	return ImpedanceResult{
		Z0Ohm:        z0,
		EpsEff:       epsEff,
		DelayPSPerMM: delay,
	}, nil
}

// StriplineZ0 computes centered inner-layer stripline impedance using Cohn's
// closed-form model. heightMM is the total dielectric height between the two
// reference planes.
func StriplineZ0(widthMM, heightMM, thicknessMM, er float64) (ImpedanceResult, error) {
	if err := checkPos("widthMM", widthMM); err != nil {
		return ImpedanceResult{}, err
	}
	if err := checkPos("heightMM", heightMM); err != nil {
		return ImpedanceResult{}, err
	}
	if err := checkNonNeg("thicknessMM", thicknessMM); err != nil {
		return ImpedanceResult{}, err
	}
	if thicknessMM >= heightMM {
		return ImpedanceResult{}, errors.New("calc: thicknessMM must be less than heightMM")
	}
	if math.IsNaN(er) || math.IsInf(er, 0) || er < 1.0 {
		return ImpedanceResult{}, fmt.Errorf("calc: er must be finite and >= 1.0 (got %v)", er)
	}

	b := heightMM
	t := thicknessMM
	h := b - t
	wEff := widthMM
	if t > 0 {
		m := 6.0 / (3.0 + 2.0*t/h)
		deltaW := (t / math.Pi) * (1.0 - 0.5*math.Log(math.Pow(1.0/(2.0*b/t-1.0), 2)+math.Pow(1.0/(4.0*math.Pi*widthMM/t), m)))
		wEff = widthMM + deltaW
		if wEff <= 0 {
			wEff = widthMM
		}
	}

	ratio := (4.0 * h) / (math.Pi * wEff)
	z0 := (30.0 / math.Sqrt(er)) * math.Log(1.0+ratio*(2.0*ratio+math.Sqrt(4.0*ratio*ratio+6.27)))

	delay := 1000.0 * math.Sqrt(er) / speedOfLightMMs
	return ImpedanceResult{
		Z0Ohm:        z0,
		EpsEff:       er,
		DelayPSPerMM: delay,
	}, nil
}

// CoplanarWaveguideZ0 computes grounded coplanar waveguide (GCPW) characteristic
// impedance using Waddell/Ghione conformal-mapping elliptic integral ratios.
func CoplanarWaveguideZ0(widthMM, gapMM, heightMM, er float64) (ImpedanceResult, error) {
	if err := checkPos("widthMM", widthMM); err != nil {
		return ImpedanceResult{}, err
	}
	if err := checkPos("gapMM", gapMM); err != nil {
		return ImpedanceResult{}, err
	}
	if err := checkPos("heightMM", heightMM); err != nil {
		return ImpedanceResult{}, err
	}
	if math.IsNaN(er) || math.IsInf(er, 0) || er < 1.0 {
		return ImpedanceResult{}, fmt.Errorf("calc: er must be finite and >= 1.0 (got %v)", er)
	}

	a := widthMM / 2.0
	b := widthMM/2.0 + gapMM

	k0 := a / b
	k1 := math.Tanh(math.Pi*a/(2.0*heightMM)) / math.Tanh(math.Pi*b/(2.0*heightMM))

	r0 := ellipticRatio(k0)
	r1 := ellipticRatio(k1)

	epsEff := (1.0 + er*(r1/r0)) / (1.0 + r1/r0)
	z0 := (60.0 * math.Pi / math.Sqrt(epsEff)) / (r0 + r1)
	delay := 1000.0 * math.Sqrt(epsEff) / speedOfLightMMs

	return ImpedanceResult{
		Z0Ohm:        z0,
		EpsEff:       epsEff,
		DelayPSPerMM: delay,
	}, nil
}

func ellipticRatio(k float64) float64 {
	if k <= 1e-12 {
		return 1e-12
	}
	if k >= 1.0-1e-12 {
		return 1e12
	}
	kp := math.Sqrt(1.0 - k*k)
	if k <= math.Sqrt(0.5) {
		return math.Pi / math.Log(2.0*(1.0+math.Sqrt(kp))/(1.0-math.Sqrt(kp)))
	}
	return math.Log(2.0*(1.0+math.Sqrt(k))/(1.0-math.Sqrt(k))) / math.Pi
}

// DiffMicrostripZ0 computes edge-coupled outer-layer differential microstrip
// impedance (Zdiff, Zodd, Zeven) using Hammerstad-Jensen + IPC-2141 coupling.
func DiffMicrostripZ0(widthMM, gapMM, heightMM, thicknessMM, er float64) (DiffImpedanceResult, error) {
	if err := checkPos("gapMM", gapMM); err != nil {
		return DiffImpedanceResult{}, err
	}
	se, err := MicrostripZ0(widthMM, heightMM, thicknessMM, er)
	if err != nil {
		return DiffImpedanceResult{}, err
	}

	coupling := 0.48 * math.Exp(-0.96*gapMM/heightMM)
	zDiff := 2.0 * se.Z0Ohm * (1.0 - coupling)
	zOdd := zDiff / 2.0
	zEven := (se.Z0Ohm * se.Z0Ohm) / zOdd

	return DiffImpedanceResult{
		ZDiffOhm:     zDiff,
		ZOddOhm:      zOdd,
		ZEvenOhm:     zEven,
		Z0SingleOhm:  se.Z0Ohm,
		EpsEff:       se.EpsEff,
		DelayPSPerMM: se.DelayPSPerMM,
	}, nil
}

// DiffStriplineZ0 computes edge-coupled centered differential stripline
// impedance (Zdiff, Zodd, Zeven) using Cohn stripline + IPC-2141 coupling.
func DiffStriplineZ0(widthMM, gapMM, heightMM, thicknessMM, er float64) (DiffImpedanceResult, error) {
	if err := checkPos("gapMM", gapMM); err != nil {
		return DiffImpedanceResult{}, err
	}
	se, err := StriplineZ0(widthMM, heightMM, thicknessMM, er)
	if err != nil {
		return DiffImpedanceResult{}, err
	}

	coupling := 0.347 * math.Exp(-2.9*gapMM/heightMM)
	zDiff := 2.0 * se.Z0Ohm * (1.0 - coupling)
	zOdd := zDiff / 2.0
	zEven := (se.Z0Ohm * se.Z0Ohm) / zOdd

	return DiffImpedanceResult{
		ZDiffOhm:     zDiff,
		ZOddOhm:      zOdd,
		ZEvenOhm:     zEven,
		Z0SingleOhm:  se.Z0Ohm,
		EpsEff:       se.EpsEff,
		DelayPSPerMM: se.DelayPSPerMM,
	}, nil
}

// ViaElectrical computes plated via ampacity (IPC-2152 barrel), DC resistance,
// Goldfarb-Pucel inductance, parasitic capacitance, and thermal resistance.
func ViaElectrical(
	drillMM float64,
	padMM float64,
	antipadMM float64,
	boardThicknessMM float64,
	platingMM float64,
	tempRiseC float64,
	er float64,
) (ViaElectricalResult, error) {
	if err := checkPos("drillMM", drillMM); err != nil {
		return ViaElectricalResult{}, err
	}
	if err := checkPos("padMM", padMM); err != nil {
		return ViaElectricalResult{}, err
	}
	if err := checkPos("antipadMM", antipadMM); err != nil {
		return ViaElectricalResult{}, err
	}
	if antipadMM <= padMM {
		return ViaElectricalResult{}, errors.New("calc: antipadMM must be greater than padMM")
	}
	if err := checkPos("boardThicknessMM", boardThicknessMM); err != nil {
		return ViaElectricalResult{}, err
	}
	if err := checkPos("platingMM", platingMM); err != nil {
		return ViaElectricalResult{}, err
	}
	if err := checkPos("tempRiseC", tempRiseC); err != nil {
		return ViaElectricalResult{}, err
	}
	if math.IsNaN(er) || math.IsInf(er, 0) || er < 1.0 {
		return ViaElectricalResult{}, fmt.Errorf("calc: er must be finite and >= 1.0 (got %v)", er)
	}

	areaMM2 := math.Pi * platingMM * (drillMM + platingMM)
	areaM2 := areaMM2 * 1e-6
	areaMil2 := areaMM2 / (mmPerMil * mmPerMil)

	maxCurrentA := 0.048 * math.Pow(tempRiseC, 0.44) * math.Pow(areaMil2, 0.725)

	rho := copperRho20 * (1.0 + copperTempCoeff*(25.0+tempRiseC-20.0))
	heightM := boardThicknessMM * 1e-3
	dcResMOhm := (rho * heightM / areaM2) * 1000.0

	inductanceNH := 0.2 * boardThicknessMM * (math.Log(4.0*boardThicknessMM/drillMM) + 1.0)
	if inductanceNH < 0 {
		inductanceNH = 0
	}

	capPF := (1.41 / 25.4) * er * boardThicknessMM * padMM / (antipadMM - padMM)
	thermalResCW := heightM / (copperThermalK * areaM2)

	return ViaElectricalResult{
		MaxCurrentA:      maxCurrentA,
		DCResistanceMOhm: dcResMOhm,
		InductanceNH:     inductanceNH,
		CapacitancePF:    capPF,
		ThermalResCW:     thermalResCW,
	}, nil
}

// IPC2221BClearanceMM computes minimum electrical clearance in millimeters per
// IPC-2221B Table 6-1 across internal, uncoated external, coated external, and
// conformal-coated environments with IEC 60664-1 altitude derating.
func IPC2221BClearanceMM(peakVoltageV float64, env ClearanceEnv, altitudeM float64) (float64, error) {
	if err := checkNonNeg("peakVoltageV", peakVoltageV); err != nil {
		return 0, err
	}
	if err := checkNonNeg("altitudeM", altitudeM); err != nil {
		return 0, err
	}
	if altitudeM > 30000 {
		return 0, fmt.Errorf("calc: altitudeM %.1f exceeds 30000 m model range", altitudeM)
	}

	type band struct {
		maxV      float64
		internal  float64
		uncoated  float64
		coated    float64
		conformal float64
	}
	table := []band{
		{15, 0.05, 0.10, 0.05, 0.13},
		{30, 0.05, 0.10, 0.05, 0.13},
		{50, 0.10, 0.60, 0.13, 0.13},
		{100, 0.10, 0.60, 0.13, 0.13},
		{150, 0.20, 0.60, 0.40, 0.40},
		{170, 0.20, 1.25, 0.40, 0.40},
		{250, 0.20, 1.25, 0.40, 0.40},
		{300, 0.20, 1.25, 0.40, 0.40},
		{500, 0.25, 2.50, 0.80, 0.80},
	}

	var base float64
	matched := false
	for _, row := range table {
		if peakVoltageV <= row.maxV {
			switch env {
			case EnvInternal:
				base = row.internal
			case EnvExternalUncoated:
				base = row.uncoated
			case EnvExternalCoated:
				base = row.coated
			case EnvExternalConformal:
				base = row.conformal
			default:
				return 0, fmt.Errorf("calc: unknown clearance environment %q", env)
			}
			matched = true
			break
		}
	}
	if !matched {
		excess := peakVoltageV - 500.0
		switch env {
		case EnvInternal:
			base = 0.25 + excess*0.0025
		case EnvExternalUncoated:
			base = 2.50 + excess*0.0050
		case EnvExternalCoated:
			base = 0.80 + excess*0.00305
		case EnvExternalConformal:
			base = 0.80 + excess*0.00305
		default:
			return 0, fmt.Errorf("calc: unknown clearance environment %q", env)
		}
	}

	factor := 1.0
	if altitudeM > 2000.0 && env != EnvInternal {
		factor = math.Exp((altitudeM - 2000.0) / 8500.0)
	}
	return base * factor, nil
}

var e24Mantissas = []float64{
	1.0, 1.1, 1.2, 1.3, 1.5, 1.6, 1.8, 2.0,
	2.2, 2.4, 2.7, 3.0, 3.3, 3.6, 3.9, 4.3,
	4.7, 5.1, 5.6, 6.2, 6.8, 7.5, 8.2, 9.1,
}

var e96Mantissas = []float64{
	1.00, 1.02, 1.05, 1.07, 1.10, 1.13, 1.15, 1.18, 1.21, 1.24, 1.27, 1.30,
	1.33, 1.37, 1.40, 1.43, 1.47, 1.50, 1.54, 1.58, 1.62, 1.65, 1.69, 1.74,
	1.78, 1.82, 1.87, 1.91, 1.96, 2.00, 2.05, 2.10, 2.15, 2.21, 2.26, 2.32,
	2.37, 2.43, 2.49, 2.55, 2.61, 2.67, 2.74, 2.80, 2.87, 2.94, 3.01, 3.09,
	3.16, 3.24, 3.32, 3.40, 3.48, 3.57, 3.65, 3.74, 3.83, 3.92, 4.02, 4.12,
	4.22, 4.32, 4.42, 4.53, 4.64, 4.75, 4.87, 4.99, 5.11, 5.23, 5.36, 5.49,
	5.62, 5.76, 5.90, 6.04, 6.19, 6.34, 6.49, 6.65, 6.81, 6.98, 7.15, 7.32,
	7.50, 7.68, 7.87, 8.06, 8.25, 8.45, 8.66, 8.87, 9.09, 9.31, 9.53, 9.76,
}

// ESeriesDivider selects the nearest E24 or E96 standard resistor pair (RTop, RBot)
// within [minOhm, maxOhm] that minimizes |Vout_actual - voutV| / voutV.
func ESeriesDivider(vinV, voutV float64, series ESeries, minOhm, maxOhm float64) (DividerResult, error) {
	if err := checkPos("vinV", vinV); err != nil {
		return DividerResult{}, err
	}
	if err := checkPos("voutV", voutV); err != nil {
		return DividerResult{}, err
	}
	if voutV >= vinV {
		return DividerResult{}, errors.New("calc: voutV must be strictly less than vinV")
	}
	if err := checkPos("minOhm", minOhm); err != nil {
		return DividerResult{}, err
	}
	if err := checkPos("maxOhm", maxOhm); err != nil {
		return DividerResult{}, err
	}
	if maxOhm < minOhm {
		return DividerResult{}, errors.New("calc: maxOhm must be >= minOhm")
	}

	var mantissas []float64
	switch series {
	case SeriesE24:
		mantissas = e24Mantissas
	case SeriesE96:
		mantissas = e96Mantissas
	default:
		return DividerResult{}, fmt.Errorf("calc: unsupported E-series %q", series)
	}

	minDecade := int(math.Floor(math.Log10(minOhm)))
	maxDecade := int(math.Ceil(math.Log10(maxOhm)))
	if maxDecade-minDecade > 12 {
		return DividerResult{}, errors.New("calc: resistor decade span exceeds 12 decades")
	}

	candidates := make([]float64, 0, (maxDecade-minDecade+1)*len(mantissas))
	for dec := minDecade; dec <= maxDecade; dec++ {
		mult := math.Pow10(dec)
		for _, m := range mantissas {
			r := math.Round(m*mult*1e6) / 1e6
			if r >= minOhm*(1-1e-9) && r <= maxOhm*(1+1e-9) {
				candidates = append(candidates, r)
			}
		}
	}
	if len(candidates) == 0 {
		return DividerResult{}, errors.New("calc: no standard resistors within [minOhm, maxOhm]")
	}

	targetRatio := voutV / vinV
	bestErr := math.Inf(1)
	var best DividerResult

	for _, rTop := range candidates {
		idealBot := rTop * targetRatio / (1.0 - targetRatio)
		idx := searchNearest(candidates, idealBot)
		for _, j := range []int{idx - 1, idx, idx + 1} {
			if j < 0 || j >= len(candidates) {
				continue
			}
			rBot := candidates[j]
			actualV := vinV * (rBot / (rTop + rBot))
			errPct := math.Abs(actualV-voutV) / voutV * 100.0
			if errPct < bestErr {
				bestErr = errPct
				best = DividerResult{
					RTopOhm:     rTop,
					RBotOhm:     rBot,
					ActualVoutV: actualV,
					ErrorPct:    errPct,
				}
			}
		}
	}
	return best, nil
}

func searchNearest(sorted []float64, target float64) int {
	lo, hi := 0, len(sorted)-1
	for lo < hi {
		mid := lo + (hi-lo)/2
		if sorted[mid] < target {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// RFAttenuator computes exact matched Pi or Tee resistive attenuator leg values
// for a target attenuationDB (> 0) and characteristic impedance z0Ohm.
func RFAttenuator(attenuationDB, z0Ohm float64, topology AttenuatorTopology) (AttenuatorResult, error) {
	if err := checkPos("attenuationDB", attenuationDB); err != nil {
		return AttenuatorResult{}, err
	}
	if attenuationDB > 120 {
		return AttenuatorResult{}, fmt.Errorf("calc: attenuationDB %.2f exceeds 120 dB", attenuationDB)
	}
	if err := checkPos("z0Ohm", z0Ohm); err != nil {
		return AttenuatorResult{}, err
	}

	k := math.Pow(10.0, attenuationDB/20.0)
	switch topology {
	case TopologyPi:
		rShunt := z0Ohm * (k + 1.0) / (k - 1.0)
		rSeries := z0Ohm * (k*k - 1.0) / (2.0 * k)
		return AttenuatorResult{
			Topology:   TopologyPi,
			RSeriesOhm: rSeries,
			RShuntOhm:  rShunt,
		}, nil
	case TopologyTee:
		rSeries := z0Ohm * (k - 1.0) / (k + 1.0)
		rShunt := z0Ohm * (2.0 * k) / (k*k - 1.0)
		return AttenuatorResult{
			Topology:   TopologyTee,
			RSeriesOhm: rSeries,
			RShuntOhm:  rShunt,
		}, nil
	default:
		return AttenuatorResult{}, fmt.Errorf("calc: unknown attenuator topology %q", topology)
	}
}

// HeatsinkThermal computes the maximum allowable sink-to-ambient thermal
// resistance (R_sa in C/W) and junction temperature margin for a dissipating device.
func HeatsinkThermal(powerW, ambientC, maxJunctionC, rThetaJC, rThetaCS float64) (HeatsinkResult, error) {
	if err := checkPos("powerW", powerW); err != nil {
		return HeatsinkResult{}, err
	}
	if math.IsNaN(ambientC) || math.IsInf(ambientC, 0) {
		return HeatsinkResult{}, errors.New("calc: ambientC must be finite")
	}
	if math.IsNaN(maxJunctionC) || math.IsInf(maxJunctionC, 0) {
		return HeatsinkResult{}, errors.New("calc: maxJunctionC must be finite")
	}
	if err := checkNonNeg("rThetaJC", rThetaJC); err != nil {
		return HeatsinkResult{}, err
	}
	if err := checkNonNeg("rThetaCS", rThetaCS); err != nil {
		return HeatsinkResult{}, err
	}

	maxTotal := (maxJunctionC - ambientC) / powerW
	reqSA := maxTotal - rThetaJC - rThetaCS
	minJunction := ambientC + powerW*(rThetaJC+rThetaCS)
	margin := maxJunctionC - minJunction

	return HeatsinkResult{
		MaxTotalRThetaJA:    maxTotal,
		MaxRequiredRThetaSA: reqSA,
		JunctionMarginC:     margin,
		Feasible:            reqSA >= 0,
	}, nil
}
