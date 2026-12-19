// Package powernet provides a deterministic, vehicle-agnostic electrical power
// grid solver for batteries, generators, buses, contactors, thermal-magnetic
// circuit breakers, temperature-compensated cables, and electrical loads.
package powernet

import (
	"errors"
	"fmt"
	"math"
)

// Sentinel errors returned by PowerNetwork validation and stepping.
var (
	ErrInvalidTimeStep = errors.New("powernet: invalid time step")
	ErrInvalidParam    = errors.New("powernet: invalid non-finite or out-of-range parameter")
	ErrDuplicateID     = errors.New("powernet: duplicate component id")
	ErrUnknownRef      = errors.New("powernet: unknown component reference")
)

// BatteryChemistry identifies the electrochemical cell family.
type BatteryChemistry string

const (
	ChemLiPo     BatteryChemistry = "LiPo"
	ChemLiFePO4  BatteryChemistry = "LiFePO4"
	ChemLiIon    BatteryChemistry = "LiIon"
	ChemNiCd     BatteryChemistry = "NiCd"
	ChemLeadAcid BatteryChemistry = "LeadAcid"
	ChemLTO      BatteryChemistry = "LTO"
)

// BatteryFault represents an electrical or thermal fault on a battery pack.
type BatteryFault string

const (
	FaultNone           BatteryFault = "None"
	FaultCellShort      BatteryFault = "CellShort"
	FaultDisconnected   BatteryFault = "Disconnected"
	FaultThermalRunaway BatteryFault = "ThermalRunaway"
)

// GeneratorKind classifies an electrical generation source.
type GeneratorKind string

const (
	GenIDG        GeneratorKind = "IDG"
	GenAlternator GeneratorKind = "Alternator"
	GenShorePower GeneratorKind = "ShorePower"
	GenSolar      GeneratorKind = "Solar"
)

// BusKind identifies a standard vehicle electrical bus class.
type BusKind string

const (
	Main28V         BusKind = "Main28V"
	Essential28V    BusKind = "Essential28V"
	Avionics5V      BusKind = "Avionics5V"
	HighVoltageProp BusKind = "HighVoltageProp"
	Marine48V       BusKind = "Marine48V"
	Shore230V       BusKind = "Shore230V"
)

// ConductorMaterial identifies cable conductor metal.
type ConductorMaterial string

const (
	Copper   ConductorMaterial = "Copper"
	Aluminum ConductorMaterial = "Aluminum"
)

// InsulationKind identifies cable insulation thermal rating.
type InsulationKind string

const (
	ETFE InsulationKind = "ETFE"
	XLPE InsulationKind = "XLPE"
)

// LoadPriority determines load shedding criticality.
type LoadPriority string

const (
	PriorityEssential LoadPriority = "Essential"
	PrioritySheddable LoadPriority = "Sheddable"
)

// Battery models a rechargeable electrochemical storage pack with temperature-
// and SoC-dependent internal resistance, Peukert discharge, and thermal mass.
type Battery struct {
	ID                  string           `json:"id"`
	BusID               string           `json:"bus_id"`
	ContactorID         string           `json:"contactor_id,omitempty"`
	Chemistry           BatteryChemistry `json:"chemistry"`
	NominalV            float64          `json:"nominal_v"`
	CapacityAh          float64          `json:"capacity_ah"`
	SoC                 float64          `json:"soc"`
	RintOhm             float64          `json:"rint_ohm"`
	PeukertExponent     float64          `json:"peukert_exponent"`
	MaxContinuousC      float64          `json:"max_continuous_c"`
	MaxBurstC           float64          `json:"max_burst_c"`
	ThermalMassJPerK    float64          `json:"thermal_mass_j_per_k"`
	TempC               float64          `json:"temp_c"`
	AmbientTempC        float64          `json:"ambient_temp_c"`
	ThermalCoolingWPerK float64          `json:"thermal_cooling_w_per_k"`
	Health              BatteryFault     `json:"health"`

	// Live solved telemetry.
	OpenCircuitV     float64 `json:"open_circuit_v"`
	EffectiveRintOhm float64 `json:"effective_rint_ohm"`
	TerminalV        float64 `json:"terminal_v"`
	CurrentA         float64 `json:"current_a"` // Positive = discharging, negative = charging
	PowerW           float64 `json:"power_w"`
}

// EffectivePeukert returns the Peukert exponent, falling back to chemistry defaults.
func (b *Battery) EffectivePeukert() float64 {
	if b.PeukertExponent > 0 {
		return b.PeukertExponent
	}
	switch b.Chemistry {
	case ChemLeadAcid:
		return 1.20
	case ChemNiCd:
		return 1.12
	case ChemLTO:
		return 1.02
	case ChemLiFePO4:
		return 1.03
	case ChemLiPo, ChemLiIon:
		return 1.05
	default:
		return 1.05
	}
}

// ComputeOpenCircuitV returns the chemistry-dependent open-circuit voltage at current SoC.
func (b *Battery) ComputeOpenCircuitV() float64 {
	if b.Health == FaultDisconnected {
		return 0
	}
	soc := clamp(b.SoC, 0, 1)
	var minFrac, maxFrac float64
	switch b.Chemistry {
	case ChemLiPo, ChemLiIon:
		minFrac, maxFrac = 0.86, 1.135 // ~3.2V to 4.2V per 3.7V cell
	case ChemLiFePO4:
		minFrac, maxFrac = 0.92, 1.09 // flat discharge plateau
	case ChemNiCd:
		minFrac, maxFrac = 0.88, 1.12
	case ChemLeadAcid:
		minFrac, maxFrac = 0.92, 1.07
	case ChemLTO:
		minFrac, maxFrac = 0.85, 1.14
	default:
		minFrac, maxFrac = 0.90, 1.10
	}

	// Smooth S-curve: steep drop below 15% SoC, gentle slope across plateau, rise near 100%.
	var frac float64
	switch {
	case soc <= 0.15:
		t := soc / 0.15
		frac = minFrac + (0.97-minFrac)*math.Pow(t, 0.7)
	case soc >= 0.90:
		t := (soc - 0.90) / 0.10
		frac = 1.02 + (maxFrac-1.02)*t
	default:
		t := (soc - 0.15) / 0.75
		frac = 0.97 + (1.02-0.97)*t
	}

	ocv := b.NominalV * frac
	if b.Health == FaultCellShort {
		ocv *= 0.82
	}
	return ocv
}

// ComputeEffectiveRint returns internal resistance adjusted for temperature,
// low SoC polarization, and cell faults.
func (b *Battery) ComputeEffectiveRint() float64 {
	base := b.RintOhm
	if base <= 0 {
		base = 0.02
	}
	tempC := b.TempC
	if tempC == 0 && b.AmbientTempC != 0 {
		tempC = b.AmbientTempC
	}
	// Arrhenius-like cold resistance rise below 25 C, slight reduction above 25 C.
	tempFactor := 1.0
	if tempC < 25.0 {
		tempFactor = 1.0 + 0.025*(25.0-tempC)
	} else {
		tempFactor = math.Max(0.75, 1.0-0.005*(tempC-25.0))
	}

	// Low-SoC polarization rise below 20% SoC.
	soc := clamp(b.SoC, 0, 1)
	socFactor := 1.0
	if soc < 0.20 {
		d := (0.20 - soc) * 5.0
		socFactor = 1.0 + 2.5*d*d
	}

	rEff := base * tempFactor * socFactor
	if b.Health == FaultCellShort {
		rEff *= 1.8
	}
	return math.Max(rEff, 1e-5)
}

// Generator models an IDG, alternator, shore-power supply, or solar source
// with RPM cut-in threshold and voltage regulation droop.
type Generator struct {
	ID          string        `json:"id"`
	BusID       string        `json:"bus_id"`
	ContactorID string        `json:"contactor_id,omitempty"`
	Kind        GeneratorKind `json:"kind"`
	RatedV      float64       `json:"rated_v"`
	MaxCurrentA float64       `json:"max_current_a"`
	MinRPM      float64       `json:"min_rpm"`
	CurrentRPM  float64       `json:"current_rpm"`
	Online      bool          `json:"online"`
	DroopOhm    float64       `json:"droop_ohm"`

	// Live solved telemetry.
	Active   bool    `json:"active"`
	OutputV  float64 `json:"output_v"`
	CurrentA float64 `json:"current_a"`
	PowerW   float64 `json:"power_w"`
}

// Bus models an electrical distribution bus bar.
type Bus struct {
	ID            string  `json:"id"`
	Kind          BusKind `json:"kind"`
	NominalV      float64 `json:"nominal_v"`
	UnderVoltageV float64 `json:"under_voltage_v"`

	// Live solved telemetry.
	VoltageV     float64 `json:"voltage_v"`
	CurrentA     float64 `json:"current_a"`
	PowerW       float64 `json:"power_w"`
	Energized    bool    `json:"energized"`
	UnderVoltage bool    `json:"under_voltage"`
}

// DefaultNominalV returns the standard nominal voltage for a BusKind.
func (k BusKind) DefaultNominalV() float64 {
	switch k {
	case Main28V, Essential28V:
		return 28.0
	case Avionics5V:
		return 5.0
	case HighVoltageProp:
		return 400.0
	case Marine48V:
		return 48.0
	case Shore230V:
		return 230.0
	default:
		return 28.0
	}
}

// Contactor models a controllable relay/contactor used either between a source
// and a bus (referenced via ContactorID) or as a bus-tie between FromBusID and ToBusID.
type Contactor struct {
	ID              string  `json:"id"`
	FromBusID       string  `json:"from_bus_id,omitempty"`
	ToBusID         string  `json:"to_bus_id,omitempty"`
	CommandedClosed bool    `json:"commanded_closed"`
	ResistanceOhm   float64 `json:"resistance_ohm"`

	// Live solved telemetry.
	Closed     bool    `json:"closed"`
	CurrentA   float64 `json:"current_a"`
	PowerLossW float64 `json:"power_loss_w"`
}

// Breaker models a thermal-magnetic circuit breaker with I^2*t thermal trip
// accumulation, instantaneous magnetic trip, manual Pop(), and Reset().
type Breaker struct {
	ID               string  `json:"id"`
	RatedAmps        float64 `json:"rated_amps"`
	Tripped          bool    `json:"tripped"`
	TripHeat         float64 `json:"trip_heat"`          // Accumulated I^2*t thermal energy (A^2*s)
	TripThresholdA2s float64 `json:"trip_threshold_a2s"` // Optional override; default 2.0 * RatedAmps^2
	InstantTripMult  float64 `json:"instant_trip_mult"`  // Optional override; default 10x RatedAmps

	// Live solved telemetry.
	CurrentA float64 `json:"current_a"`
}

// Reset clears a tripped breaker and resets its thermal accumulator.
func (b *Breaker) Reset() {
	b.Tripped = false
	b.TripHeat = 0
}

// Pop manually trips (pulls) the circuit breaker open.
func (b *Breaker) Pop() {
	b.Tripped = true
}

func (b *Breaker) effectiveThreshold() float64 {
	if b.TripThresholdA2s > 0 {
		return b.TripThresholdA2s
	}
	return 2.0 * b.RatedAmps * b.RatedAmps
}

func (b *Breaker) effectiveInstantMult() float64 {
	if b.InstantTripMult > 0 {
		return b.InstantTripMult
	}
	return 10.0
}

// Cable models a routed electrical conductor with AWG or cross-section sizing,
// 3D waypoints, temperature-compensated resistance, ampacity ratio, and sever fault.
type Cable struct {
	ID              string            `json:"id"`
	AWG             string            `json:"awg,omitempty"`
	CrossSectionMM2 float64           `json:"cross_section_mm2"`
	LengthM         float64           `json:"length_m"`
	Waypoints       [][3]float64      `json:"waypoints,omitempty"`
	Conductor       ConductorMaterial `json:"conductor"`
	Insulation      InsulationKind    `json:"insulation"`
	TempC           float64           `json:"temp_c"`
	AmbientTempC    float64           `json:"ambient_temp_c"`
	Severed         bool              `json:"severed"`

	// Live solved telemetry.
	ResistanceOhm float64 `json:"resistance_ohm"`
	CurrentA      float64 `json:"current_a"`
	VoltageDropV  float64 `json:"voltage_drop_v"`
	PowerLossW    float64 `json:"power_loss_w"`
	CableTempC    float64 `json:"cable_temp_c"`
	AmpacityA     float64 `json:"ampacity_a"`
	AmpacityRatio float64 `json:"ampacity_ratio"`
}

// awgAreaMM2 maps standard AWG designations ("0000".."28" and "4/0".."1/0")
// to nominal conductor cross-sectional area in mm^2.
var awgAreaMM2 = map[string]float64{
	"0000": 107.22, "4/0": 107.22,
	"000": 85.01, "3/0": 85.01,
	"00": 67.43, "2/0": 67.43,
	"0": 53.49, "1/0": 53.49,
	"1": 42.41, "2": 33.62, "3": 26.67, "4": 21.15,
	"5": 16.77, "6": 13.30, "7": 10.55, "8": 8.367,
	"9": 6.632, "10": 5.261, "11": 4.172, "12": 3.309,
	"13": 2.624, "14": 2.081, "15": 1.650, "16": 1.309,
	"17": 1.038, "18": 0.823, "19": 0.653, "20": 0.518,
	"21": 0.410, "22": 0.326, "23": 0.258, "24": 0.205,
	"25": 0.162, "26": 0.129, "27": 0.102, "28": 0.081,
}

// AWGToMM2 converts an AWG designation string to cross-sectional area in mm^2.
func AWGToMM2(awg string) (float64, error) {
	area, ok := awgAreaMM2[awg]
	if !ok {
		return 0, fmt.Errorf("%w: unsupported AWG %q", ErrInvalidParam, awg)
	}
	return area, nil
}

// EffectiveCrossSectionMM2 resolves CrossSectionMM2 directly or from AWG.
func (c *Cable) EffectiveCrossSectionMM2() (float64, error) {
	if c.CrossSectionMM2 > 0 {
		if !isFinitePositive(c.CrossSectionMM2) {
			return 0, fmt.Errorf("%w: cable %q cross section", ErrInvalidParam, c.ID)
		}
		return c.CrossSectionMM2, nil
	}
	if c.AWG != "" {
		return AWGToMM2(c.AWG)
	}
	return 0, fmt.Errorf("%w: cable %q must specify AWG or CrossSectionMM2", ErrInvalidParam, c.ID)
}

// EffectiveLengthM returns LengthM, or the 3D polyline length of Waypoints if LengthM == 0.
func (c *Cable) EffectiveLengthM() float64 {
	if c.LengthM > 0 {
		return c.LengthM
	}
	if len(c.Waypoints) < 2 {
		return 0
	}
	var total float64
	for i := 1; i < len(c.Waypoints); i++ {
		dx := c.Waypoints[i][0] - c.Waypoints[i-1][0]
		dy := c.Waypoints[i][1] - c.Waypoints[i-1][1]
		dz := c.Waypoints[i][2] - c.Waypoints[i-1][2]
		total += math.Sqrt(dx*dx + dy*dy + dz*dz)
	}
	return total
}

// ComputeResistanceOhm returns the temperature-corrected DC resistance R(T) in Ohms.
func (c *Cable) ComputeResistanceOhm(tempC float64) (float64, error) {
	areaMM2, err := c.EffectiveCrossSectionMM2()
	if err != nil {
		return 0, err
	}
	lengthM := c.EffectiveLengthM()
	if lengthM <= 0 {
		return 0, nil
	}
	// Resistivity at 20 C (Ohm*m) and linear temperature coefficient (1/K).
	rho20 := 1.68e-8
	alpha := 0.00393
	if c.Conductor == Aluminum {
		rho20 = 2.82e-8
		alpha = 0.00403
	}
	areaM2 := areaMM2 * 1e-6
	r20 := rho20 * lengthM / areaM2
	factor := math.Max(0.1, 1.0+alpha*(tempC-20.0))
	return r20 * factor, nil
}

// ComputeAmpacityA estimates continuous free-air ampacity based on cross section,
// conductor material, and insulation thermal rating.
func (c *Cable) ComputeAmpacityA() (float64, error) {
	areaMM2, err := c.EffectiveCrossSectionMM2()
	if err != nil {
		return 0, err
	}
	// Empirical free-air ampacity curve: I_max ~ k * A^0.625.
	coeff := 17.5 // Copper XLPE (90 C)
	if c.Insulation == ETFE {
		coeff = 21.5 // Copper ETFE (150 C aerospace/marine wire)
	}
	if c.Conductor == Aluminum {
		coeff *= 0.78
	}
	return coeff * math.Pow(areaMM2, 0.625), nil
}

// Load models an electrical consumer connected to a bus via optional cable and breaker.
type Load struct {
	ID            string       `json:"id"`
	BusID         string       `json:"bus_id"`
	CableID       string       `json:"cable_id,omitempty"`
	BreakerID     string       `json:"breaker_id,omitempty"`
	NominalWatts  float64      `json:"nominal_watts"`
	DemandAmps    float64      `json:"demand_amps"`
	MinOperatingV float64      `json:"min_operating_v"`
	Priority      LoadPriority `json:"priority"`
	Disabled      bool         `json:"disabled"`

	// Live solved telemetry.
	Powered      bool    `json:"powered"`
	VoltageV     float64 `json:"voltage_v"`
	CurrentA     float64 `json:"current_a"`
	PowerW       float64 `json:"power_w"`
	VoltageDropV float64 `json:"voltage_drop_v"`
}

// PowerSnapshot captures the deterministic solved state after a network step.
type PowerSnapshot struct {
	SimTimeSec           float64              `json:"sim_time_sec"`
	Buses                map[string]Bus       `json:"buses"`
	Batteries            map[string]Battery   `json:"batteries"`
	Generators           map[string]Generator `json:"generators"`
	Contactors           map[string]Contactor `json:"contactors"`
	Breakers             map[string]Breaker   `json:"breakers"`
	Cables               map[string]Cable     `json:"cables"`
	Loads                map[string]Load      `json:"loads"`
	TotalGenerationW     float64              `json:"total_generation_w"`
	TotalLoadW           float64              `json:"total_load_w"`
	TotalCableLossW      float64              `json:"total_cable_loss_w"`
	AnyUnderVoltage      bool                 `json:"any_under_voltage"`
	AnyBreakerTripped    bool                 `json:"any_breaker_tripped"`
	AnyCableOverAmpacity bool                 `json:"any_cable_over_ampacity"`
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFiniteNonNeg(v float64) bool {
	return isFinite(v) && v >= 0
}

func isFinitePositive(v float64) bool {
	return isFinite(v) && v > 0
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) || v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
