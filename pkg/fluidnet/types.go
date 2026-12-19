// Package fluidnet provides a deterministic, vehicle-agnostic fluid piping
// network solver for fuel, hydraulic, coolant, and marine ballast systems.
package fluidnet

import (
	"errors"
	"fmt"
	"math"
)

// Sentinel errors returned by FluidNetwork validation and stepping.
var (
	ErrInvalidTimeStep = errors.New("fluidnet: invalid time step")
	ErrInvalidParam    = errors.New("fluidnet: invalid non-finite or out-of-range parameter")
	ErrDuplicateID     = errors.New("fluidnet: duplicate component id")
	ErrUnknownFluid    = errors.New("fluidnet: unknown fluid kind")
	ErrUnknownRef      = errors.New("fluidnet: unknown component reference")
)

// FluidKind identifies a physical working fluid.
type FluidKind string

const (
	JetA1             FluidKind = "JetA1"
	AvGas             FluidKind = "AvGas"
	Diesel            FluidKind = "Diesel"
	HydraulicMIL5606  FluidKind = "HydraulicMIL5606"
	HydraulicSkydrol  FluidKind = "HydraulicSkydrol"
	CoolantGlycol     FluidKind = "CoolantGlycol"
	Seawater          FluidKind = "Seawater"
	FreshwaterBallast FluidKind = "FreshwaterBallast"
)

// FluidProperties holds standard thermophysical properties at ~20 C.
type FluidProperties struct {
	Kind                FluidKind `json:"kind"`
	DensityKgM3         float64   `json:"density_kg_m3"`
	ViscosityPaS        float64   `json:"viscosity_pa_s"`
	VaporPressurePa     float64   `json:"vapor_pressure_pa"`
	SpecificHeatJPerKgK float64   `json:"specific_heat_j_per_kg_k"`
}

var fluidCatalog = map[FluidKind]FluidProperties{
	JetA1: {
		Kind:                JetA1,
		DensityKgM3:         804.0,
		ViscosityPaS:        1.50e-3,
		VaporPressurePa:     1500.0,
		SpecificHeatJPerKgK: 2010.0,
	},
	AvGas: {
		Kind:                AvGas,
		DensityKgM3:         720.0,
		ViscosityPaS:        0.45e-3,
		VaporPressurePa:     40000.0,
		SpecificHeatJPerKgK: 2220.0,
	},
	Diesel: {
		Kind:                Diesel,
		DensityKgM3:         832.0,
		ViscosityPaS:        3.00e-3,
		VaporPressurePa:     400.0,
		SpecificHeatJPerKgK: 2050.0,
	},
	HydraulicMIL5606: {
		Kind:                HydraulicMIL5606,
		DensityKgM3:         865.0,
		ViscosityPaS:        1.30e-2,
		VaporPressurePa:     100.0,
		SpecificHeatJPerKgK: 2100.0,
	},
	HydraulicSkydrol: {
		Kind:                HydraulicSkydrol,
		DensityKgM3:         1005.0,
		ViscosityPaS:        1.10e-2,
		VaporPressurePa:     50.0,
		SpecificHeatJPerKgK: 1850.0,
	},
	CoolantGlycol: {
		Kind:                CoolantGlycol,
		DensityKgM3:         1070.0,
		ViscosityPaS:        3.50e-3,
		VaporPressurePa:     1800.0,
		SpecificHeatJPerKgK: 3350.0,
	},
	Seawater: {
		Kind:                Seawater,
		DensityKgM3:         1025.0,
		ViscosityPaS:        1.08e-3,
		VaporPressurePa:     2300.0,
		SpecificHeatJPerKgK: 3993.0,
	},
	FreshwaterBallast: {
		Kind:                FreshwaterBallast,
		DensityKgM3:         1000.0,
		ViscosityPaS:        1.002e-3,
		VaporPressurePa:     2339.0,
		SpecificHeatJPerKgK: 4184.0,
	},
}

// Properties returns the physical properties for a FluidKind.
func Properties(kind FluidKind) (FluidProperties, error) {
	props, ok := fluidCatalog[kind]
	if !ok {
		return FluidProperties{}, fmt.Errorf("%w: %q", ErrUnknownFluid, kind)
	}
	return props, nil
}

// ValveKind classifies a fluid valve's flow-control behavior.
type ValveKind string

const (
	ValveShutoff      ValveKind = "Shutoff"
	ValveCrossfeed    ValveKind = "Crossfeed"
	ValveCheck        ValveKind = "Check"
	ValveProportional ValveKind = "Proportional"
	ValveRelief       ValveKind = "Relief"
)

// Tank models a fluid storage vessel with live 3D CG contribution, ullage
// pressurization or atmospheric venting, and optional leak rate.
type Tank struct {
	ID             string     `json:"id"`
	NodeID         string     `json:"node_id,omitempty"` // Defaults to ID when empty
	Fluid          FluidKind  `json:"fluid"`
	CapacityLiters float64    `json:"capacity_liters"`
	LevelLiters    float64    `json:"level_liters"`
	PositionM      [3]float64 `json:"position_m"`
	PressurizedBar float64    `json:"pressurized_bar"`
	Vented         bool       `json:"vented"`
	LeakRateLPM    float64    `json:"leak_rate_lpm"`

	// Live solved telemetry.
	NetFlowLPM  float64 `json:"net_flow_lpm"` // Positive = filling, negative = draining
	PressureBar float64 `json:"pressure_bar"`
}

// EffectiveNodeID returns NodeID if set, otherwise ID.
func (t *Tank) EffectiveNodeID() string {
	if t.NodeID != "" {
		return t.NodeID
	}
	return t.ID
}

// FillFraction returns LevelLiters / CapacityLiters clamped to [0, 1].
func (t *Tank) FillFraction() float64 {
	if t.CapacityLiters <= 0 {
		return 0
	}
	return clamp(t.LevelLiters/t.CapacityLiters, 0, 1)
}

// MassKg returns the current fluid mass in kilograms.
func (t *Tank) MassKg() float64 {
	props, err := Properties(t.Fluid)
	if err != nil || t.LevelLiters <= 0 {
		return 0
	}
	return t.LevelLiters * 1e-3 * props.DensityKgM3
}

// HydrostaticHeadBar returns the gravity head in bar at the tank outlet.
func (t *Tank) HydrostaticHeadBar() float64 {
	props, err := Properties(t.Fluid)
	if err != nil || t.LevelLiters <= 0 || t.CapacityLiters <= 0 {
		return 0
	}
	// Characteristic tank height from cubic volume equivalent.
	heightM := math.Cbrt(t.CapacityLiters*1e-3) * t.FillFraction()
	const g = 9.80665
	return props.DensityKgM3 * g * heightM * 1e-5
}

// Pump models a centrifugal or positive-displacement fluid pump driven by
// electrical power (from powernet) or an engine shaft.
type Pump struct {
	ID              string  `json:"id"`
	SourceTankID    string  `json:"source_tank_id,omitempty"`
	InletNode       string  `json:"inlet_node,omitempty"`
	OutletNode      string  `json:"outlet_node"`
	MaxHeadBar      float64 `json:"max_head_bar"`
	MaxFlowLPM      float64 `json:"max_flow_lpm"`
	NominalPowerW   float64 `json:"nominal_power_w"`
	NominalVoltageV float64 `json:"nominal_voltage_v"`
	Powered         bool    `json:"powered"`
	Enabled         bool    `json:"enabled"`

	// Live solved telemetry.
	CurrentFlowLPM float64 `json:"current_flow_lpm"`
	OutletBar      float64 `json:"outlet_bar"`
	Cavitating     bool    `json:"cavitating"`
	DrawAmps       float64 `json:"draw_amps"`
	PowerW         float64 `json:"power_w"`
}

// EffectiveInletNode returns InletNode if set, otherwise SourceTankID.
func (p *Pump) EffectiveInletNode() string {
	if p.InletNode != "" {
		return p.InletNode
	}
	return p.SourceTankID
}

// Valve models a controllable or automatic piping valve.
type Valve struct {
	ID               string    `json:"id"`
	Kind             ValveKind `json:"kind"`
	FromNode         string    `json:"from_node"`
	ToNode           string    `json:"to_node"`
	OpenFraction     float64   `json:"open_fraction"` // 0..1
	Cv               float64   `json:"cv"`
	CrackPressureBar float64   `json:"crack_pressure_bar"`

	// Live solved telemetry.
	FlowLPM         float64 `json:"flow_lpm"`
	PressureDropBar float64 `json:"pressure_drop_bar"`
	Open            bool    `json:"open"`
}

// Pipe models a routed fluid conduit with Darcy-Weisbach pressure drop,
// Reynolds/friction-factor telemetry, burst warning, and rupture fault.
type Pipe struct {
	ID             string       `json:"id"`
	FromNode       string       `json:"from_node"`
	ToNode         string       `json:"to_node"`
	InnerDiamMM    float64      `json:"inner_diam_mm"`
	LengthM        float64      `json:"length_m"`
	RoughnessMM    float64      `json:"roughness_mm"`
	WallMaterial   string       `json:"wall_material"`
	MaxPressureBar float64      `json:"max_pressure_bar"`
	Waypoints      [][3]float64 `json:"waypoints,omitempty"`
	Ruptured       bool         `json:"ruptured"`

	// Live solved telemetry.
	FlowLPM            float64 `json:"flow_lpm"`
	VelocityMS         float64 `json:"velocity_ms"`
	Reynolds           float64 `json:"reynolds"`
	FrictionFactor     float64 `json:"friction_factor"`
	PressureDropBar    float64 `json:"pressure_drop_bar"`
	MaxNodePressureBar float64 `json:"max_node_pressure_bar"`
	BurstWarning       bool    `json:"burst_warning"`
}

// EffectiveLengthM returns LengthM, or the 3D polyline length of Waypoints if LengthM == 0.
func (p *Pipe) EffectiveLengthM() float64 {
	if p.LengthM > 0 {
		return p.LengthM
	}
	if len(p.Waypoints) < 2 {
		return 0
	}
	var total float64
	for i := 1; i < len(p.Waypoints); i++ {
		dx := p.Waypoints[i][0] - p.Waypoints[i-1][0]
		dy := p.Waypoints[i][1] - p.Waypoints[i-1][1]
		dz := p.Waypoints[i][2] - p.Waypoints[i-1][2]
		total += math.Sqrt(dx*dx + dy*dy + dz*dz)
	}
	return total
}

// DarcyWeisbachDropBar computes pressure drop (bar), mean velocity (m/s),
// Reynolds number, and Darcy friction factor f for laminar, transitional,
// and turbulent pipe flow (Haaland explicit approximation to Colebrook-White).
func DarcyWeisbachDropBar(
	props FluidProperties,
	innerDiamMM float64,
	lengthM float64,
	roughnessMM float64,
	flowLPM float64,
) (dropBar, velocityMS, reynolds, frictionFactor float64, err error) {
	if !isFinitePositive(innerDiamMM) || !isFiniteNonNeg(lengthM) ||
		!isFiniteNonNeg(roughnessMM) || !isFinite(flowLPM) ||
		!isFinitePositive(props.DensityKgM3) || !isFinitePositive(props.ViscosityPaS) {
		return 0, 0, 0, 0, fmt.Errorf("%w: darcy-weisbach parameters", ErrInvalidParam)
	}
	qAbs := math.Abs(flowLPM)
	if qAbs == 0 || lengthM == 0 {
		return 0, 0, 0, 0, nil
	}

	d := innerDiamMM * 1e-3
	area := 0.25 * math.Pi * d * d
	qM3S := qAbs / 60000.0
	v := qM3S / area
	re := props.DensityKgM3 * v * d / props.ViscosityPaS

	relRough := (roughnessMM * 1e-3) / d
	f := darcyFrictionFactor(re, relRough)
	dpPa := f * (lengthM / d) * 0.5 * props.DensityKgM3 * v * v
	return dpPa * 1e-5, v, re, f, nil
}

func darcyFrictionFactor(re, relRough float64) float64 {
	if re <= 0 {
		return 0
	}
	if re < 2300.0 {
		return 64.0 / re
	}
	turb := func(r float64) float64 {
		term := math.Pow(relRough/3.7, 1.11) + 6.9/r
		invSqrtF := -1.8 * math.Log10(term)
		return 1.0 / (invSqrtF * invSqrtF)
	}
	if re >= 4000.0 {
		return turb(re)
	}
	// Smooth linear blend across transitional regime [2300, 4000].
	fLam := 64.0 / 2300.0
	fTurb := turb(4000.0)
	t := (re - 2300.0) / (4000.0 - 2300.0)
	return fLam + t*(fTurb-fLam)
}

// Consumer models an engine fuel injector, hydraulic actuator manifold, or
// heat exchanger requiring a flow rate at or above MinPressureBar.
type Consumer struct {
	ID             string  `json:"id"`
	InletNode      string  `json:"inlet_node"`
	DemandFlowLPM  float64 `json:"demand_flow_lpm"`
	MinPressureBar float64 `json:"min_pressure_bar"`

	// Live solved telemetry.
	InletPressureBar float64 `json:"inlet_pressure_bar"`
	ActualFlowLPM    float64 `json:"actual_flow_lpm"`
	Starved          bool    `json:"starved"`
}

// FluidSnapshot captures the deterministic solved state after a network step.
type FluidSnapshot struct {
	SimTimeSec        float64             `json:"sim_time_sec"`
	NodePressuresBar  map[string]float64  `json:"node_pressures_bar"`
	Tanks             map[string]Tank     `json:"tanks"`
	Pumps             map[string]Pump     `json:"pumps"`
	Valves            map[string]Valve    `json:"valves"`
	Pipes             map[string]Pipe     `json:"pipes"`
	Consumers         map[string]Consumer `json:"consumers"`
	TotalFluidMassKg  float64             `json:"total_fluid_mass_kg"`
	FluidCGM          [3]float64          `json:"fluid_cg_m"`
	TotalPumpPowerW   float64             `json:"total_pump_power_w"`
	TotalPumpDrawAmps float64             `json:"total_pump_draw_amps"`
	AnyStarved        bool                `json:"any_starved"`
	AnyBurstWarning   bool                `json:"any_burst_warning"`
	AnyCavitating     bool                `json:"any_cavitating"`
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
