// Package atmo implements an industrial atmosphere and environment engine:
// US Standard Atmosphere 1976 / ISO 2533 (0 to 86 km), MIL-HDBK-310 non-standard
// profiles, Arden Buck humidity & density altitude, Sutherland dynamic viscosity,
// compressible airspeed conversions (IAS/CAS/EAS/TAS/Mach), steady PBL wind shear,
// Oseguera-Bowles microburst, and seeded zero-allocation MIL-F-8785C Dryden &
// von Karman stochastic turbulence.
package atmo

import "math"

// Exact US Standard Atmosphere 1976 / ISO 2533 physical constants (SI).
const (
	G0             = 9.80665          // Standard gravity [m/s^2]
	REarth         = 6356766.0        // Effective Earth radius for geopotential [m]
	RDry           = 287.05287        // Specific gas constant for dry air [J/(kg*K)]
	Gamma          = 1.4              // Ratio of specific heats cp/cv for dry air
	SutherlandBeta = 1.458e-6         // Sutherland viscosity coefficient [kg/(m*s*K^0.5)]
	SutherlandS    = 110.4            // Sutherland temperature constant [K]
	T0             = 288.15           // Sea-level standard temperature [K]
	P0             = 101325.0         // Sea-level standard pressure [Pa]
	Rho0           = P0 / (RDry * T0) // Exact ISA sea-level density (~1.2249992 kg/m^3)
	A0             = 340.293988       // Sea-level speed of sound [m/s]
	MolRatioWater  = 0.62198          // M_v / M_d molar mass ratio (H2O / dry air)
	MaxGeopotAlt   = 84852.0458       // Geopotential top of 86 km geometric ISA
)

// AtmoState is a zero-allocation value struct returned on the 6-DOF hot path.
type AtmoState struct {
	T            float64 // Static temperature [K]
	P            float64 // Static pressure [Pa]
	Rho          float64 // Air density [kg/m^3]
	SpeedOfSound float64 // Speed of sound a [m/s]
	Mu           float64 // Dynamic viscosity [Pa*s]
	AltGeopot    float64 // Geopotential altitude [m]
	AltDensity   float64 // Density altitude [m]
}

// Atmosphere defines the standard atmospheric query contract for solvers and 6-DOF.
type Atmosphere interface {
	Sample(altGeom float64) AtmoState
	SampleMoist(altGeom, relHumidity float64) AtmoState
}

type isaLayer struct {
	hBase float64
	tBase float64
	lapse float64
	pBase float64
}

var isaLayers = [8]isaLayer{
	{hBase: 0.0, tBase: 288.15, lapse: -0.0065},
	{hBase: 11000.0, tBase: 216.65, lapse: 0.0},
	{hBase: 20000.0, tBase: 216.65, lapse: 0.0010},
	{hBase: 32000.0, tBase: 228.65, lapse: 0.0028},
	{hBase: 47000.0, tBase: 270.65, lapse: 0.0},
	{hBase: 51000.0, tBase: 270.65, lapse: -0.0028},
	{hBase: 71000.0, tBase: 214.65, lapse: -0.0020},
	{hBase: 84852.0, tBase: 186.946, lapse: 0.0},
}

func init() {
	isaLayers[0].pBase = P0
	for i := 0; i < len(isaLayers)-1; i++ {
		dh := isaLayers[i+1].hBase - isaLayers[i].hBase
		isaLayers[i+1].pBase = integrateLayerPressure(isaLayers[i].pBase, isaLayers[i].tBase, isaLayers[i].lapse, dh)
		isaLayers[i+1].tBase = isaLayers[i].tBase + isaLayers[i].lapse*dh
	}
}

func integrateLayerPressure(pBase, tBase, lapse, dh float64) float64 {
	if lapse == 0 {
		return pBase * math.Exp(-G0*dh/(RDry*tBase))
	}
	t := tBase + lapse*dh
	return pBase * math.Pow(tBase/t, G0/(RDry*lapse))
}

// GeomToGeopot converts geometric altitude Z [m] to geopotential altitude h [m].
func GeomToGeopot(altGeom float64) float64 {
	if math.IsNaN(altGeom) || math.IsInf(altGeom, 0) {
		return 0
	}
	if altGeom <= -REarth+1.0 {
		altGeom = -REarth + 1.0
	}
	return (REarth * altGeom) / (REarth + altGeom)
}

// GeopotToGeom converts geopotential altitude h [m] to geometric altitude Z [m].
func GeopotToGeom(altGeopot float64) float64 {
	if math.IsNaN(altGeopot) || math.IsInf(altGeopot, 0) {
		return 0
	}
	if altGeopot >= REarth-1.0 {
		altGeopot = REarth - 1.0
	}
	return (REarth * altGeopot) / (REarth - altGeopot)
}

// SutherlandViscosity returns dynamic viscosity mu [Pa*s] via Sutherland's law.
//syubil:no_nan
//syubil:no_div_zero
func SutherlandViscosity(tempK float64) float64 {
	if math.IsNaN(tempK) || math.IsInf(tempK, 0) || tempK <= 1.0 {
		tempK = 1.0
	}
	return (SutherlandBeta * tempK * math.Sqrt(tempK)) / (tempK + SutherlandS)
}

// SpeedOfSound returns dry-air acoustic speed a [m/s].
//syubil:no_nan
func SpeedOfSound(tempK float64) float64 {
	if math.IsNaN(tempK) || math.IsInf(tempK, 0) || tempK <= 1.0 {
		tempK = 1.0
	}
	rad := Gamma * RDry * tempK
	if rad < 0 {
		return 0
	}
	return math.Sqrt(rad)
}

// ReynoldsNumber returns Re = rho * V * L / mu.
func ReynoldsNumber(rho, vel, length, mu float64) float64 {
	if mu <= 0 {
		return 0
	}
	return rho * vel * length / mu
}

// SaturationVaporPressure returns water vapor saturation pressure [Pa] using
// the Arden Buck equation (accurate to <0.05% from -80 C to +50 C).
func SaturationVaporPressure(tempK float64) float64 {
	tc := tempK - 273.15
	if tc >= 0 {
		return 611.21 * math.Exp((18.678-tc/234.5)*(tc/(257.14+tc)))
	}
	return 611.15 * math.Exp((23.036-tc/333.7)*(tc/(279.82+tc)))
}

// ISA1976 implements US Standard Atmosphere 1976 with optional constant DeltaT [K]
// offset (e.g., ISA+15 hot day). Zero-allocation on Sample/SampleMoist.
type ISA1976 struct {
	DeltaT float64
}

// DefaultISA returns standard sea-level ISA 1976 (DeltaT = 0).
func DefaultISA() ISA1976 { return ISA1976{} }

// Sample evaluates dry-air ISA 1976 at geometric altitude altGeom [m].
func (isa ISA1976) Sample(altGeom float64) AtmoState {
	return isa.SampleMoist(altGeom, 0)
}

// SampleMoist evaluates ISA 1976 with relative humidity relHumidity in [0, 1].
func (isa ISA1976) SampleMoist(altGeom, relHumidity float64) AtmoState {
	h := GeomToGeopot(altGeom)
	hClamped := h
	if hClamped < -2000.0 {
		hClamped = -2000.0
	} else if hClamped > MaxGeopotAlt {
		hClamped = MaxGeopotAlt
	}

	idx := 0
	for i := len(isaLayers) - 1; i >= 0; i-- {
		if hClamped >= isaLayers[i].hBase {
			idx = i
			break
		}
	}
	layer := isaLayers[idx]
	dh := hClamped - layer.hBase
	tISA := layer.tBase + layer.lapse*dh
	p := integrateLayerPressure(layer.pBase, layer.tBase, layer.lapse, dh)

	t := tISA + isa.DeltaT
	if t < 50.0 {
		t = 50.0
	}
	rho := p / (RDry * t)

	if relHumidity > 0 {
		if relHumidity > 1 {
			relHumidity = 1
		}
		e := relHumidity * SaturationVaporPressure(t)
		if e < 0.9*p {
			xv := e / p
			rho *= 1.0 - xv*(1.0-MolRatioWater)
		}
	}

	altD := h
	if isa.DeltaT != 0 || relHumidity > 0 {
		altD = DensityAltitude(rho)
	}

	return AtmoState{
		T:            t,
		P:            p,
		Rho:          rho,
		SpeedOfSound: SpeedOfSound(t),
		Mu:           SutherlandViscosity(t),
		AltGeopot:    h,
		AltDensity:   altD,
	}
}

// DensityAltitude inverts rho_ISA(h_D) = rho via bisection.
func DensityAltitude(rho float64) float64 {
	if rho <= 0 {
		return MaxGeopotAlt
	}
	lo := -2000.0
	hi := MaxGeopotAlt
	isa0 := ISA1976{}
	for i := 0; i < 48; i++ {
		mid := 0.5 * (lo + hi)
		rMid := isa0.sampleDryGeopot(mid)
		if rMid > rho {
			lo = mid
		} else {
			hi = mid
		}
		if hi-lo < 1e-4 {
			break
		}
	}
	return 0.5 * (lo + hi)
}

func (isa ISA1976) sampleDryGeopot(h float64) float64 {
	idx := 0
	for i := len(isaLayers) - 1; i >= 0; i-- {
		if h >= isaLayers[i].hBase {
			idx = i
			break
		}
	}
	layer := isaLayers[idx]
	dh := h - layer.hBase
	t := layer.tBase + layer.lapse*dh
	p := integrateLayerPressure(layer.pBase, layer.tBase, layer.lapse, dh)
	return p / (RDry * t)
}

// MIL310Profile selects a MIL-HDBK-310 non-standard atmospheric envelope.
type MIL310Profile uint8

const (
	MIL310Hot1Pct MIL310Profile = iota
	MIL310Hot10Pct
	MIL310Cold1Pct
	MIL310Cold10Pct
	MIL310Polar
	MIL310Tropical
)

// TabulatedAtmosphere supports MIL-HDBK-310 piecewise-linear temperature profiles
// with exact hydrostatic pressure integration across segments.
type TabulatedAtmosphere struct {
	Name   string
	AltM   []float64
	TempK  []float64
	PressP []float64
}

// NewMIL310 constructs a MIL-HDBK-310 non-standard atmosphere envelope.
func NewMIL310(profile MIL310Profile) *TabulatedAtmosphere {
	var name string
	var alt, temp []float64
	switch profile {
	case MIL310Hot1Pct:
		name = "MIL-HDBK-310 Hot 1%"
		alt = []float64{0, 2000, 5000, 10000, 15000, 20000, 30000}
		temp = []float64{322.15, 309.15, 290.15, 255.15, 223.15, 223.15, 238.15}
	case MIL310Hot10Pct:
		name = "MIL-HDBK-310 Hot 10%"
		alt = []float64{0, 2000, 5000, 10000, 15000, 20000, 30000}
		temp = []float64{312.55, 300.15, 281.65, 248.15, 219.65, 220.65, 234.15}
	case MIL310Cold1Pct:
		name = "MIL-HDBK-310 Cold 1%"
		alt = []float64{0, 2000, 5000, 10000, 15000, 20000, 30000}
		temp = []float64{222.15, 228.15, 221.15, 203.15, 195.15, 193.15, 201.15}
	case MIL310Cold10Pct:
		name = "MIL-HDBK-310 Cold 10%"
		alt = []float64{0, 2000, 5000, 10000, 15000, 20000, 30000}
		temp = []float64{239.15, 241.15, 231.65, 209.65, 201.15, 200.15, 209.15}
	case MIL310Polar:
		name = "MIL-HDBK-310 Polar"
		alt = []float64{0, 3000, 9000, 15000, 20000, 30000}
		temp = []float64{246.65, 242.15, 217.15, 217.15, 214.15, 218.15}
	default:
		name = "MIL-HDBK-310 Tropical"
		alt = []float64{0, 5000, 10000, 16500, 20000, 30000}
		temp = []float64{305.25, 273.15, 237.15, 195.65, 206.65, 232.15}
	}
	press := make([]float64, len(alt))
	press[0] = P0
	for i := 0; i < len(alt)-1; i++ {
		dh := alt[i+1] - alt[i]
		lapse := (temp[i+1] - temp[i]) / dh
		press[i+1] = integrateLayerPressure(press[i], temp[i], lapse, dh)
	}
	return &TabulatedAtmosphere{Name: name, AltM: alt, TempK: temp, PressP: press}
}

func (ta *TabulatedAtmosphere) Sample(altGeom float64) AtmoState {
	return ta.SampleMoist(altGeom, 0)
}

func (ta *TabulatedAtmosphere) SampleMoist(altGeom, relHumidity float64) AtmoState {
	h := GeomToGeopot(altGeom)
	n := len(ta.AltM)
	idx := 0
	if h <= ta.AltM[0] {
		idx = 0
	} else if h >= ta.AltM[n-1] {
		idx = n - 2
	} else {
		for i := 0; i < n-1; i++ {
			if h >= ta.AltM[i] && h <= ta.AltM[i+1] {
				idx = i
				break
			}
		}
	}
	dhSeg := ta.AltM[idx+1] - ta.AltM[idx]
	lapse := (ta.TempK[idx+1] - ta.TempK[idx]) / dhSeg
	dh := h - ta.AltM[idx]
	t := ta.TempK[idx] + lapse*dh
	if t < 50.0 {
		t = 50.0
	}
	p := integrateLayerPressure(ta.PressP[idx], ta.TempK[idx], lapse, dh)
	rho := p / (RDry * t)
	if relHumidity > 0 {
		if relHumidity > 1 {
			relHumidity = 1
		}
		e := relHumidity * SaturationVaporPressure(t)
		if e < 0.9*p {
			rho *= 1.0 - (e/p)*(1.0-MolRatioWater)
		}
	}
	return AtmoState{
		T:            t,
		P:            p,
		Rho:          rho,
		SpeedOfSound: SpeedOfSound(t),
		Mu:           SutherlandViscosity(t),
		AltGeopot:    h,
		AltDensity:   DensityAltitude(rho),
	}
}

// ImpactPressure returns compressible pitot impact pressure qc = pt - p [Pa]
// using isentropic flow for M <= 1 and the Rayleigh-Pitot formula for M > 1.
//syubil:no_nan
func ImpactPressure(mach, pStatic float64) float64 {
	if math.IsNaN(mach) || math.IsInf(mach, 0) || mach <= 0 ||
		math.IsNaN(pStatic) || math.IsInf(pStatic, 0) || pStatic <= 0 {
		return 0
	}
	g := Gamma
	if mach <= 1.0 {
		return pStatic * (math.Pow(1.0+0.5*(g-1.0)*mach*mach, g/(g-1.0)) - 1.0)
	}
	m2 := mach * mach
	term1 := math.Pow(0.5*(g+1.0)*m2, g/(g-1.0))
	denom := 2.0*g*m2 - (g - 1.0)
	if denom <= 0 {
		return 0
	}
	term2 := math.Pow((g+1.0)/denom, 1.0/(g-1.0))
	return pStatic * (term1*term2 - 1.0)
}

// TASFromMach returns true airspeed [m/s] from Mach and AtmoState.
func TASFromMach(mach float64, s AtmoState) float64 { return mach * s.SpeedOfSound }

// EASFromTAS returns equivalent airspeed [m/s].
//syubil:no_nan
func EASFromTAS(tas float64, s AtmoState) float64 {
	if math.IsNaN(tas) || math.IsInf(tas, 0) || math.IsNaN(s.Rho) || math.IsInf(s.Rho, 0) || s.Rho <= 0 {
		return 0
	}
	ratio := s.Rho / Rho0
	if ratio < 0 {
		return 0
	}
	return tas * math.Sqrt(ratio)
}

// TASFromEAS returns true airspeed [m/s] from equivalent airspeed.
//syubil:no_nan
//syubil:no_div_zero
func TASFromEAS(eas float64, s AtmoState) float64 {
	if math.IsNaN(eas) || math.IsInf(eas, 0) || math.IsNaN(s.Rho) || math.IsInf(s.Rho, 0) || s.Rho <= 0 {
		return 0
	}
	ratio := Rho0 / s.Rho
	if ratio < 0 {
		return 0
	}
	return eas * math.Sqrt(ratio)
}

// CASFromTAS returns calibrated airspeed [m/s] from TAS and AtmoState (subsonic & supersonic).
//syubil:no_nan
//syubil:no_div_zero
func CASFromTAS(tas float64, s AtmoState) float64 {
	if math.IsNaN(tas) || math.IsInf(tas, 0) || tas <= 0 ||
		math.IsNaN(s.SpeedOfSound) || math.IsInf(s.SpeedOfSound, 0) || s.SpeedOfSound <= 0 {
		return 0
	}
	mach := tas / s.SpeedOfSound
	qc := ImpactPressure(mach, s.P)
	if math.IsNaN(qc) || math.IsInf(qc, 0) || qc <= 0 {
		return 0
	}
	g := Gamma
	ratio := qc/P0 + 1.0
	if ratio <= 1.892929158737854 {
		rad := (2.0 / (g - 1.0)) * (math.Pow(ratio, (g-1.0)/g) - 1.0)
		if math.IsNaN(rad) || rad <= 0 {
			return 0
		}
		return A0 * math.Sqrt(rad)
	}
	mCAS := math.Max(1.05, mach)
	for i := 0; i < 25; i++ {
		f := ImpactPressure(mCAS, P0) - qc
		eps := 1e-6 * mCAS
		df := (ImpactPressure(mCAS+eps, P0) - ImpactPressure(mCAS-eps, P0)) / (2 * eps)
		if df == 0 {
			break
		}
		step := f / df
		mCAS -= step
		if mCAS < 1.0001 {
			mCAS = 1.0001
		}
		if math.Abs(step) < 1e-10 {
			break
		}
	}
	return mCAS * A0
}
