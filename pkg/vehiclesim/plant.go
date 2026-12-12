// Package vehiclesim provides a deterministic, vehicle-agnostic closed-loop
// mechatronics and systems plant unifying controls, electrical power grids,
// fluid piping networks, propulsion units, and articulated 3D kinematics.
package vehiclesim

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/controls"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fluidnet"
	"github.com/NullPunktsystems/Gongjang-core/pkg/kinematics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/powernet"
)

// Sentinel errors returned by VehiclePlant operations.
var (
	ErrInvalidTimeStep = errors.New("vehiclesim: invalid time step")
	ErrIncompletePlant = errors.New("vehiclesim: plant missing required subsystem")
)

// EngineKind classifies a generic vehicle propulsion unit.
type EngineKind string

const (
	EngineTurbofan         EngineKind = "Turbofan"
	EngineTurboprop        EngineKind = "Turboprop"
	EngineMarineDiesel     EngineKind = "MarineDiesel"
	EngineElectricThruster EngineKind = "ElectricThruster"
)

// EngineUnit models a generic propulsion unit (turbofan, turboprop, marine
// diesel, or electric thruster) coupled to electrical, fluid, and kinematic
// subsystems.
type EngineUnit struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Kind              EngineKind `json:"kind"`
	FuelConsumerID    string     `json:"fuel_consumer_id,omitempty"`
	CoolantConsumerID string     `json:"coolant_consumer_id,omitempty"`
	GeneratorID       string     `json:"generator_id,omitempty"`
	ShaftJointID      string     `json:"shaft_joint_id,omitempty"`
	StartBreakerID    string     `json:"start_breaker_id,omitempty"`
	StarterLoadID     string     `json:"starter_load_id,omitempty"`
	ElectricLoadID    string     `json:"electric_load_id,omitempty"`
	StartWidgetID     string     `json:"start_widget_id,omitempty"`
	ThrottleWidgetID  string     `json:"throttle_widget_id,omitempty"`
	Bidirectional     bool       `json:"bidirectional,omitempty"`
	MaxThrustN        float64    `json:"max_thrust_n"`
	MaxPowerKW        float64    `json:"max_power_kw"`
	MaxRPM            float64    `json:"max_rpm"`
	IdleRPM           float64    `json:"idle_rpm"`
	LightOffRPM       float64    `json:"light_off_rpm,omitempty"`
	MaxFuelFlowLPM    float64    `json:"max_fuel_flow_lpm"`
	SpoolRatePerSec   float64    `json:"spool_rate_per_sec"` // Normalized fraction of MaxRPM per second

	// Live solved telemetry.
	CurrentRPM float64 `json:"current_rpm"`
	EGT_C      float64 `json:"egt_c"`
	ThrustN    float64 `json:"thrust_n"`
	Running    bool    `json:"running"`
	Starting   bool    `json:"starting"`
	Flameout   bool    `json:"flameout"`
}

// AmbientEnv provides environmental boundary conditions for propulsion and
// thermal calculations.
type AmbientEnv struct {
	TempC            float64 `json:"temp_c"`
	PressureBar      float64 `json:"pressure_bar"`
	AirDensityKgM3   float64 `json:"air_density_kg_m3"`
	WaterDensityKgM3 float64 `json:"water_density_kg_m3"`
	AltitudeM        float64 `json:"altitude_m"`
	TrueSpeedMS      float64 `json:"true_speed_ms"`
}

// StandardAmbientEnv returns ISA sea-level atmospheric and seawater conditions.
func StandardAmbientEnv() AmbientEnv {
	return AmbientEnv{
		TempC:            15.0,
		PressureBar:      1.01325,
		AirDensityKgM3:   1.225,
		WaterDensityKgM3: 1025.0,
	}
}

// ExternalHILOverride holds optional live overrides injected by an external
// board/firmware computer (such as Nullpunkt Trace vsim over appmesh).
type ExternalHILOverride struct {
	Active              bool    `json:"active"`
	Source              string  `json:"source"`
	ThrottleOverride    float64 `json:"throttle_override"`
	PitchOverride       float64 `json:"pitch_override"`
	RollOverride        float64 `json:"roll_override"`
	YawOverride         float64 `json:"yaw_override"`
	FlapOverride        float64 `json:"flap_override"`
	BusVoltageOverrideV float64 `json:"bus_voltage_override_v"`
	FaultActive         bool    `json:"fault_active"`
	FaultReason         string  `json:"fault_reason"`
}

// ContactorBinding maps a control deck switch to a PowerNetwork contactor.
type ContactorBinding struct {
	WidgetID    string `json:"widget_id"`
	ContactorID string `json:"contactor_id"`
	BreakerID   string `json:"breaker_id,omitempty"`
	Invert      bool   `json:"invert,omitempty"`
}

// PumpBinding couples a control deck input, an electrical load, and a fluid pump.
type PumpBinding struct {
	WidgetID        string  `json:"widget_id,omitempty"`
	LoadID          string  `json:"load_id,omitempty"`
	PumpID          string  `json:"pump_id"`
	AlwaysOn        bool    `json:"always_on,omitempty"`
	AnalogMinActive float64 `json:"analog_min_active,omitempty"` // If non-zero, enabled when widget.Value >= threshold
	AnalogMaxActive float64 `json:"analog_max_active,omitempty"` // If non-zero, enabled when widget.Value <= threshold
}

// ValveBinding maps a control deck widget to a FluidNetwork valve.
type ValveBinding struct {
	WidgetID string `json:"widget_id"`
	ValveID  string `json:"valve_id"`
	Invert   bool   `json:"invert,omitempty"`
}

// ActuatorBinding maps a control deck widget or HIL axis to a KinematicRig joint.
type ActuatorBinding struct {
	JointID      string    `json:"joint_id"`
	WidgetID     string    `json:"widget_id,omitempty"`
	UseAxisY     bool      `json:"use_axis_y,omitempty"`
	Scale        float64   `json:"scale"`
	Offset       float64   `json:"offset,omitempty"`
	DetentValues []float64 `json:"detent_values,omitempty"`
	HILAxis      string    `json:"hil_axis,omitempty"` // "pitch", "roll", "yaw", "flap", "throttle"
	RequireComp  bool      `json:"require_comp,omitempty"`
	LoadID       string    `json:"load_id,omitempty"`
}

// VehicleSnapshot captures the deterministic closed-loop state of all vehicle
// subsystems after a single simulation step.
type VehicleSnapshot struct {
	TimeSec         float64                       `json:"time_sec"`
	Power           *powernet.PowerSnapshot       `json:"power"`
	Fluid           *fluidnet.FluidSnapshot       `json:"fluid"`
	Kinematics      *kinematics.KinematicSnapshot `json:"kinematics"`
	TotalThrustN    float64                       `json:"total_thrust_n"`
	FluidMassKg     float64                       `json:"fluid_mass_kg"`
	FluidCG_M       [3]float64                    `json:"fluid_cg_m"`
	ComputerOnline  bool                          `json:"computer_online"`
	ControlSurfaces map[string]float64            `json:"control_surfaces"`
	Annunciators    []controls.Annunciator        `json:"annunciators"`
	Gauges          []controls.GaugeReadout       `json:"gauges"`
	Events          []string                      `json:"events"`
}

// VehiclePlant owns and coordinates all closed-loop vehicle systems: interactive
// control deck, electrical power grid, fluid piping network, propulsion units,
// and articulated 3D kinematics.
type VehiclePlant struct {
	mu sync.Mutex

	Name             string                   `json:"name"`
	Deck             *controls.ControlDeck    `json:"-"`
	Power            *powernet.PowerNetwork   `json:"-"`
	Fluid            *fluidnet.FluidNetwork   `json:"-"`
	Rig              *kinematics.KinematicRig `json:"-"`
	Engines          []*EngineUnit            `json:"engines"`
	ComputerLoadID   string                   `json:"computer_load_id"`
	MainBusID        string                   `json:"main_bus_id"`
	HydPumpID        string                   `json:"hyd_pump_id"`
	HydManifoldNode  string                   `json:"hyd_manifold_node,omitempty"`
	HydConsumerID    string                   `json:"hyd_consumer_id,omitempty"`
	FuelPumpIDs      []string                 `json:"fuel_pump_ids"`
	FuelTankIDs      []string                 `json:"fuel_tank_ids,omitempty"`
	ElectricActBusID string                   `json:"electric_act_bus_id,omitempty"`
	ElectricLoadIDs  []string                 `json:"electric_load_ids,omitempty"`

	// Declarative cross-subsystem bindings (zero domain-specific branching in Step).
	ContactorBindings []ContactorBinding `json:"contactor_bindings,omitempty"`
	PumpBindings      []PumpBinding      `json:"pump_bindings,omitempty"`
	ValveBindings     []ValveBinding     `json:"valve_bindings,omitempty"`
	ActuatorBindings  []ActuatorBinding  `json:"actuator_bindings,omitempty"`
	// SourceCables maps a ContactorID to a feeder CableID; severing the cable opens the source path.
	SourceCables map[string]string `json:"source_cables,omitempty"`

	State VehicleSnapshot `json:"state"`

	simTimeSec float64
}

// Step advances the entire closed-loop vehicle systems plant by dtSec seconds.
func (p *VehiclePlant) Step(
	dtSec float64,
	env AmbientEnv,
	hil *ExternalHILOverride,
) (*VehicleSnapshot, error) {
	if math.IsNaN(dtSec) || math.IsInf(dtSec, 0) || dtSec <= 0 {
		return nil, fmt.Errorf("%w: dtSec=%v", ErrInvalidTimeStep, dtSec)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.Deck == nil || p.Power == nil || p.Fluid == nil || p.Rig == nil {
		return nil, fmt.Errorf("%w: deck, power, fluid, and rig are required", ErrIncompletePlant)
	}

	events := []string{}

	// 1. Read Deck switches/knobs/levers -> set Power contactors, load enables, and Fluid valves.
	p.applyDeckToPowerAndValves()

	// 2. Step PowerNetwork -> determine energized buses, computer, pumps, and electric servos.
	powerSnap, err := p.Power.Step(dtSec)
	if err != nil {
		return nil, fmt.Errorf("powernet step: %w", err)
	}

	computerOnline := p.isLoadPowered(p.ComputerLoadID)
	p.Deck.SetBusPower(computerOnline)

	hilActive := hil != nil && hil.Active && computerOnline
	if hilActive && hil.FaultActive {
		reason := hil.FaultReason
		if reason == "" {
			reason = "external HIL fault"
		}
		events = append(events, fmt.Sprintf("HIL_FAULT (%s): %s", hil.Source, reason))
	}

	// 3. Update Fluid pump Powered/Enabled states from Power loads and engine fuel demands -> step FluidNetwork.
	p.updateFluidInputs(hil, hilActive)
	fluidSnap, err := p.Fluid.Step(dtSec)
	if err != nil {
		return nil, fmt.Errorf("fluidnet step: %w", err)
	}

	hydBar := p.resolveHydPressureBar(fluidSnap)

	// 4. Step Engines: starter power + fuel availability -> RPM, thrust, EGT, generators, flameout.
	totalThrustN, shaftRPM, engineEvents := p.stepEngines(dtSec, env, fluidSnap, hil, hilActive)
	events = append(events, engineEvents...)

	// 5. Compute actuator commands from Deck or ExternalHILOverride -> step KinematicRig.
	electricReady, busVoltageV := p.resolveElectricDriveSupply(powerSnap)
	p.applyActuatorCommands(computerOnline, hil, hilActive)

	rigSnap, err := p.Rig.Step(dtSec, kinematics.DriveSupply{
		ElectricReady:  electricReady,
		BusVoltageV:    busVoltageV,
		HydPressureBar: hydBar,
		ShaftRPM:       shaftRPM,
	})
	if err != nil {
		return nil, fmt.Errorf("kinematics step: %w", err)
	}

	// Feed hydraulic actuator flow demand back into the hydraulic manifold consumer for the next step.
	if p.HydConsumerID != "" {
		if cons, ok := p.Fluid.Consumers[p.HydConsumerID]; ok {
			baseBleed := 0.5
			if hydBar < 1.0 {
				baseBleed = 0
			}
			cons.DemandFlowLPM = baseBleed + rigSnap.TotalHydFlowLPM
		}
	}

	p.simTimeSec += dtSec

	// 6. Refresh Deck annunciators and gauges with live telemetry.
	controlSurfaces := make(map[string]float64, len(rigSnap.Joints))
	for _, js := range rigSnap.Joints {
		controlSurfaces[js.ID] = js.Current
	}

	annunciators, gauges, warnEvents := p.buildFeedback(
		powerSnap,
		fluidSnap,
		rigSnap,
		hydBar,
		computerOnline,
		hil,
		hilActive,
	)
	events = append(events, warnEvents...)
	p.Deck.UpdateFeedback(annunciators, gauges)

	// 7. Assemble and store VehicleSnapshot.
	snap := VehicleSnapshot{
		TimeSec:         p.simTimeSec,
		Power:           powerSnap,
		Fluid:           fluidSnap,
		Kinematics:      rigSnap,
		TotalThrustN:    totalThrustN,
		FluidMassKg:     fluidSnap.TotalFluidMassKg,
		FluidCG_M:       fluidSnap.FluidCGM,
		ComputerOnline:  computerOnline,
		ControlSurfaces: controlSurfaces,
		Annunciators:    annunciators,
		Gauges:          gauges,
		Events:          events,
	}
	p.State = snap

	return &snap, nil
}

// QuickStartReadyForTakeoff configures switches for live operation and steps
// the real physics plant until electrical buses, hydraulic pressure, engines,
// and generators are all online and stabilized.
func (p *VehiclePlant) QuickStartReadyForTakeoff() (*VehicleSnapshot, error) {
	if p.Deck == nil || p.Power == nil || p.Fluid == nil || p.Rig == nil {
		return nil, fmt.Errorf("%w: deck, power, fluid, and rig are required", ErrIncompletePlant)
	}

	// Enable all primary contactors.
	for _, cb := range p.ContactorBindings {
		if cb.WidgetID == "" {
			continue
		}
		w, ok := p.Deck.Widget(cb.WidgetID)
		if !ok {
			continue
		}
		if w.Kind == controls.ToggleSwitch || w.Kind == controls.GuardedSwitch {
			if w.Guarded {
				_ = p.Deck.LiftGuard(cb.WidgetID, true)
			}
			_ = p.Deck.SetToggle(cb.WidgetID, !cb.Invert)
		}
	}

	// Enable primary fuel and hydraulic pumps (skip analog trim/ballast pumps and bilge).
	for _, pb := range p.PumpBindings {
		if pb.WidgetID == "" || pb.AnalogMinActive != 0 || pb.AnalogMaxActive != 0 {
			continue
		}
		if pb.WidgetID == "bilge_pump" {
			continue
		}
		w, ok := p.Deck.Widget(pb.WidgetID)
		if !ok {
			continue
		}
		if w.Kind == controls.ToggleSwitch || w.Kind == controls.GuardedSwitch {
			if w.Guarded {
				_ = p.Deck.LiftGuard(pb.WidgetID, true)
			}
			_ = p.Deck.SetToggle(pb.WidgetID, true)
		}
	}

	// Lift guards and engage engine start switches.
	for _, eng := range p.Engines {
		if eng.StartWidgetID == "" {
			continue
		}
		w, ok := p.Deck.Widget(eng.StartWidgetID)
		if !ok {
			continue
		}
		if w.Guarded || w.Kind == controls.GuardedSwitch {
			_ = p.Deck.LiftGuard(eng.StartWidgetID, true)
		}
		if w.Kind == controls.ToggleSwitch || w.Kind == controls.GuardedSwitch {
			_ = p.Deck.SetToggle(eng.StartWidgetID, true)
		}
	}

	env := StandardAmbientEnv()
	var snap *VehicleSnapshot
	var err error
	for i := 0; i < 60; i++ {
		snap, err = p.Step(0.2, env, nil)
		if err != nil {
			return nil, err
		}
	}
	return snap, nil
}

func (p *VehiclePlant) applyDeckToPowerAndValves() {
	// Update contactors from control switches, respecting breaker trips and feeder cable severs.
	for _, cb := range p.ContactorBindings {
		con, ok := p.Power.Contactors[cb.ContactorID]
		if !ok {
			continue
		}
		closed := true
		if cb.WidgetID != "" {
			if w, found := p.Deck.Widget(cb.WidgetID); found {
				closed = w.BoolState
				if cb.Invert {
					closed = !closed
				}
			}
		}
		if cb.BreakerID != "" {
			if brk, exists := p.Power.Breakers[cb.BreakerID]; exists && brk.Tripped {
				closed = false
			}
		}
		if p.SourceCables != nil {
			if cabID, exists := p.SourceCables[cb.ContactorID]; exists {
				if cab, ok := p.Power.Cables[cabID]; ok && cab.Severed {
					closed = false
				}
			}
		}
		con.CommandedClosed = closed
	}

	// Also apply any standalone SourceCables entries not listed in ContactorBindings.
	for conID, cabID := range p.SourceCables {
		con, ok := p.Power.Contactors[conID]
		if !ok {
			continue
		}
		if cab, exists := p.Power.Cables[cabID]; exists && cab.Severed {
			con.CommandedClosed = false
		}
	}

	// Enable/disable pump electrical loads according to pump switches/knobs.
	for _, pb := range p.PumpBindings {
		if pb.LoadID == "" {
			continue
		}
		ld, ok := p.Power.Loads[pb.LoadID]
		if !ok {
			continue
		}
		ld.Disabled = !p.isPumpCommanded(pb)
	}

	// Enable/disable starter electrical loads when engine is cranking (not yet running).
	for _, eng := range p.Engines {
		if eng.StarterLoadID == "" {
			continue
		}
		ld, ok := p.Power.Loads[eng.StarterLoadID]
		if !ok {
			continue
		}
		startCmd := p.isEngineStartCommanded(eng)
		ld.Disabled = !(startCmd && !eng.Running && !eng.Flameout)
	}

	// Update controllable fluid valves from deck widgets.
	for _, vb := range p.ValveBindings {
		v, ok := p.Fluid.Valves[vb.ValveID]
		if !ok {
			continue
		}
		w, found := p.Deck.Widget(vb.WidgetID)
		if !found {
			continue
		}
		var frac float64
		switch w.Kind {
		case controls.ToggleSwitch, controls.GuardedSwitch, controls.PushButton:
			if w.BoolState {
				frac = 1.0
			}
		default:
			frac = clamp(w.Value, 0, 1)
		}
		if vb.Invert {
			frac = 1.0 - frac
		}
		v.OpenFraction = clamp(frac, 0, 1)
	}
}

func (p *VehiclePlant) isPumpCommanded(pb PumpBinding) bool {
	if pb.AlwaysOn {
		return true
	}
	if pb.WidgetID == "" {
		return false
	}
	w, ok := p.Deck.Widget(pb.WidgetID)
	if !ok {
		return false
	}
	if pb.AnalogMinActive != 0 {
		return w.Value >= pb.AnalogMinActive
	}
	if pb.AnalogMaxActive != 0 {
		return w.Value <= pb.AnalogMaxActive
	}
	return w.BoolState
}

func (p *VehiclePlant) isEngineStartCommanded(eng *EngineUnit) bool {
	if eng.StartWidgetID == "" {
		return true
	}
	w, ok := p.Deck.Widget(eng.StartWidgetID)
	if !ok {
		return false
	}
	return w.BoolState
}

func (p *VehiclePlant) updateFluidInputs(hil *ExternalHILOverride, hilActive bool) {
	for _, pb := range p.PumpBindings {
		pump, ok := p.Fluid.Pumps[pb.PumpID]
		if !ok {
			continue
		}
		cmd := p.isPumpCommanded(pb)
		pump.Enabled = cmd
		if pb.LoadID != "" {
			pump.Powered = p.isLoadPowered(pb.LoadID)
		} else {
			pump.Powered = p.isMainBusEnergized()
		}
	}

	// Set engine fuel and coolant consumer flow demands.
	for _, eng := range p.Engines {
		throttle := p.readEngineThrottle(eng, hil, hilActive)
		absThrottle := math.Abs(throttle)

		if eng.FuelConsumerID != "" {
			if cons, ok := p.Fluid.Consumers[eng.FuelConsumerID]; ok {
				switch {
				case eng.Running:
					idleFlow := 0.15 * eng.MaxFuelFlowLPM
					cons.DemandFlowLPM = idleFlow + (eng.MaxFuelFlowLPM-idleFlow)*absThrottle
				case p.isEngineStartCommanded(eng) && !eng.Flameout && p.isStarterPowered(eng):
					cons.DemandFlowLPM = 0.10 * eng.MaxFuelFlowLPM
				default:
					cons.DemandFlowLPM = 0
				}
			}
		}

		if eng.CoolantConsumerID != "" {
			if cons, ok := p.Fluid.Consumers[eng.CoolantConsumerID]; ok {
				if eng.Running {
					cons.DemandFlowLPM = 15.0 + 35.0*absThrottle
				} else {
					cons.DemandFlowLPM = 0
				}
			}
		}
	}
}

func (p *VehiclePlant) stepEngines(
	dtSec float64,
	env AmbientEnv,
	fluidSnap *fluidnet.FluidSnapshot,
	hil *ExternalHILOverride,
	hilActive bool,
) (totalThrustN float64, shaftRPM map[string]float64, events []string) {
	shaftRPM = make(map[string]float64, len(p.Engines))
	events = []string{}

	airDensityRatio := 1.0
	if env.AirDensityKgM3 > 0 {
		airDensityRatio = clamp(env.AirDensityKgM3/1.225, 0.05, 1.5)
	}

	for _, eng := range p.Engines {
		startCmd := p.isEngineStartCommanded(eng)
		starterPowered := p.isStarterPowered(eng)
		throttle := p.readEngineThrottle(eng, hil, hilActive)
		absThrottle := math.Abs(throttle)

		spoolFrac := eng.SpoolRatePerSec
		if spoolFrac <= 0 {
			spoolFrac = 0.35
		}
		spoolRateRPM := spoolFrac * eng.MaxRPM
		lightOffRPM := eng.LightOffRPM
		if lightOffRPM <= 0 {
			lightOffRPM = 0.40 * eng.IdleRPM
		}

		fuelOK := p.isEngineSupplyAvailable(eng, fluidSnap)
		coolantStarved := false
		if eng.CoolantConsumerID != "" && fluidSnap != nil {
			if cons, ok := fluidSnap.Consumers[eng.CoolantConsumerID]; ok && cons.Starved {
				coolantStarved = true
			}
		}

		if eng.Running {
			switch {
			case !fuelOK:
				// Immediate flameout when fuel supply is starved/interrupted.
				eng.Running = false
				eng.Starting = false
				eng.Flameout = true
				eng.ThrustN = 0
				events = append(events, fmt.Sprintf("FLAMEOUT: %s fuel starved", eng.ID))
			case !startCmd:
				// Normal commanded shutdown.
				eng.Running = false
				eng.Starting = false
				eng.Flameout = false
				eng.ThrustN = 0
				events = append(events, fmt.Sprintf("ENGINE_SHUTDOWN: %s commanded off", eng.ID))
			default:
				eng.Flameout = false
				eng.Starting = false
				targetRPM := eng.IdleRPM + absThrottle*(eng.MaxRPM-eng.IdleRPM)
				eng.CurrentRPM = moveToward(eng.CurrentRPM, targetRPM, spoolRateRPM*dtSec)

				n := 0.0
				if eng.MaxRPM > eng.IdleRPM {
					n = clamp((eng.CurrentRPM-eng.IdleRPM)/(eng.MaxRPM-eng.IdleRPM), 0, 1)
				}
				densityScale := 1.0
				if eng.Kind == EngineTurbofan || eng.Kind == EngineTurboprop {
					densityScale = airDensityRatio
				}
				thrustMag := eng.MaxThrustN * (0.05 + 0.95*n*n) * densityScale
				if eng.Bidirectional && throttle < 0 {
					eng.ThrustN = -thrustMag
				} else {
					eng.ThrustN = thrustMag
				}

				targetEGT := 420.0 + 480.0*n
				if eng.Kind == EngineMarineDiesel {
					targetEGT = 240.0 + 280.0*n
				} else if eng.Kind == EngineElectricThruster {
					targetEGT = env.TempC + 15.0 + 45.0*n
				}
				if coolantStarved {
					targetEGT += 260.0
					events = append(events, fmt.Sprintf("OVERHEAT: %s coolant starved", eng.ID))
				}
				eng.EGT_C += (targetEGT - eng.EGT_C) * clamp(dtSec/2.0, 0, 1)
			}
		} else {
			if !startCmd {
				// Cycling the start/run switch OFF resets a latched flameout for relight.
				eng.Flameout = false
			}
			if startCmd && !eng.Flameout && starterPowered {
				eng.Starting = true
				crankTarget := lightOffRPM * 1.25
				eng.CurrentRPM = moveToward(eng.CurrentRPM, crankTarget, 0.75*spoolRateRPM*dtSec)
				if eng.CurrentRPM >= lightOffRPM && fuelOK {
					eng.Running = true
					eng.Starting = false
					eng.Flameout = false
					events = append(events, fmt.Sprintf("ENGINE_START: %s light-off at %.0f RPM", eng.ID, eng.CurrentRPM))
				}
			} else {
				eng.Starting = false
				eng.CurrentRPM = moveToward(eng.CurrentRPM, 0, 0.5*spoolRateRPM*dtSec)
			}
			eng.ThrustN = 0
			eng.EGT_C += (env.TempC - eng.EGT_C) * clamp(dtSec/5.0, 0, 1)
		}

		// Drive coupled electrical generator from engine shaft RPM.
		if eng.GeneratorID != "" {
			if gen, ok := p.Power.Generators[eng.GeneratorID]; ok {
				gen.CurrentRPM = eng.CurrentRPM
				gen.Online = eng.Running
			}
		}

		// Drive coupled kinematic spinning shaft joint (fan rotor or propeller).
		if eng.ShaftJointID != "" {
			rpm := eng.CurrentRPM
			if eng.Bidirectional && throttle < 0 {
				rpm = -rpm
			}
			shaftRPM[eng.ShaftJointID] = rpm
		}

		totalThrustN += eng.ThrustN
	}

	return totalThrustN, shaftRPM, events
}

func (p *VehiclePlant) isEngineSupplyAvailable(eng *EngineUnit, fluidSnap *fluidnet.FluidSnapshot) bool {
	if eng.Kind == EngineElectricThruster && eng.FuelConsumerID == "" {
		if eng.ElectricLoadID != "" {
			return p.isLoadPowered(eng.ElectricLoadID)
		}
		return p.isMainBusEnergized()
	}
	if eng.FuelConsumerID == "" {
		return true
	}
	if fluidSnap == nil {
		return false
	}
	cons, ok := fluidSnap.Consumers[eng.FuelConsumerID]
	if !ok {
		return false
	}
	return !cons.Starved && cons.ActualFlowLPM > 0 && cons.InletPressureBar >= cons.MinPressureBar
}

func (p *VehiclePlant) isStarterPowered(eng *EngineUnit) bool {
	if eng.StartBreakerID != "" {
		if brk, ok := p.Power.Breakers[eng.StartBreakerID]; ok && brk.Tripped {
			return false
		}
	}
	if eng.StarterLoadID != "" {
		return p.isLoadPowered(eng.StarterLoadID)
	}
	return p.isMainBusEnergized()
}

func (p *VehiclePlant) readEngineThrottle(eng *EngineUnit, hil *ExternalHILOverride, hilActive bool) float64 {
	if hilActive {
		if eng.Bidirectional {
			return clamp(hil.ThrottleOverride, -1, 1)
		}
		return clamp(hil.ThrottleOverride, 0, 1)
	}
	if eng.ThrottleWidgetID == "" {
		return 0
	}
	w, ok := p.Deck.Widget(eng.ThrottleWidgetID)
	if !ok {
		return 0
	}
	if eng.Bidirectional {
		return clamp(w.Value, -1, 1)
	}
	return clamp(w.Value, 0, 1)
}

func (p *VehiclePlant) applyActuatorCommands(
	computerOnline bool,
	hil *ExternalHILOverride,
	hilActive bool,
) {
	for _, ab := range p.ActuatorBindings {
		j, exists := p.Rig.Joint(ab.JointID)
		if !exists {
			continue
		}

		// If the actuator requires the flight/helm computer and it is offline,
		// freeze the surface at its current position (fail-passive FBW lock).
		if ab.RequireComp && !computerOnline {
			_ = p.Rig.SetCommand(ab.JointID, j.Current)
			continue
		}

		// If the electric servo has a dedicated load/breaker that is unpowered, hold position.
		if ab.LoadID != "" && !p.isLoadPowered(ab.LoadID) {
			_ = p.Rig.SetCommand(ab.JointID, j.Current)
			continue
		}

		var cmd float64
		if hilActive && ab.HILAxis != "" {
			cmd = p.resolveHILAxisCommand(ab, hil)
		} else {
			cmd = p.resolveDeckActuatorCommand(ab)
		}
		_ = p.Rig.SetCommand(ab.JointID, cmd)
	}
}

func (p *VehiclePlant) resolveHILAxisCommand(ab ActuatorBinding, hil *ExternalHILOverride) float64 {
	switch ab.HILAxis {
	case "pitch":
		return hil.PitchOverride*ab.Scale + ab.Offset
	case "roll":
		return hil.RollOverride*ab.Scale + ab.Offset
	case "yaw":
		return hil.YawOverride*ab.Scale + ab.Offset
	case "flap":
		// Accept either normalized [0..1] or direct degrees (> 1.0).
		if hil.FlapOverride > 1.0 {
			return hil.FlapOverride
		}
		return clamp(hil.FlapOverride, 0, 1)*30.0 + ab.Offset
	case "throttle":
		return hil.ThrottleOverride*ab.Scale + ab.Offset
	default:
		return p.resolveDeckActuatorCommand(ab)
	}
}

func (p *VehiclePlant) resolveDeckActuatorCommand(ab ActuatorBinding) float64 {
	if ab.WidgetID == "" {
		return ab.Offset
	}
	w, ok := p.Deck.Widget(ab.WidgetID)
	if !ok {
		return ab.Offset
	}

	if len(ab.DetentValues) > 0 && w.Kind == controls.RotaryKnob {
		idx := int(math.Round(w.Value))
		if idx < 0 {
			idx = 0
		}
		if idx >= len(ab.DetentValues) {
			idx = len(ab.DetentValues) - 1
		}
		return ab.DetentValues[idx] + ab.Offset
	}

	val := w.Value
	if ab.UseAxisY {
		val = w.ValueY
	}
	if w.Kind == controls.ToggleSwitch || w.Kind == controls.GuardedSwitch || w.Kind == controls.PushButton {
		if w.BoolState {
			val = 1.0
		} else {
			val = 0.0
		}
	}
	return val*ab.Scale + ab.Offset
}

func (p *VehiclePlant) resolveHydPressureBar(fluidSnap *fluidnet.FluidSnapshot) float64 {
	if fluidSnap == nil {
		return 0
	}
	if p.HydManifoldNode != "" {
		if bar, ok := fluidSnap.NodePressuresBar[p.HydManifoldNode]; ok {
			return bar
		}
	}
	if p.HydConsumerID != "" {
		if cons, ok := fluidSnap.Consumers[p.HydConsumerID]; ok {
			return cons.InletPressureBar
		}
	}
	if p.HydPumpID != "" {
		if pump, ok := fluidSnap.Pumps[p.HydPumpID]; ok {
			return pump.OutletBar
		}
	}
	return 0
}

func (p *VehiclePlant) resolveElectricDriveSupply(powerSnap *powernet.PowerSnapshot) (ready bool, busV float64) {
	if powerSnap == nil {
		return false, 0
	}
	busID := p.ElectricActBusID
	if busID == "" {
		busID = p.MainBusID
	}
	if busID != "" {
		if bus, ok := powerSnap.Buses[busID]; ok {
			return bus.Energized && !bus.UnderVoltage, bus.VoltageV
		}
	}
	// Fallback: check any energized bus.
	for _, bus := range powerSnap.Buses {
		if bus.Energized && !bus.UnderVoltage {
			return true, bus.VoltageV
		}
	}
	return false, 0
}

func (p *VehiclePlant) isLoadPowered(loadID string) bool {
	if loadID == "" {
		return p.isMainBusEnergized()
	}
	ld, ok := p.Power.Loads[loadID]
	if !ok {
		return false
	}
	return ld.Powered
}

func (p *VehiclePlant) isMainBusEnergized() bool {
	if p.MainBusID != "" {
		if bus, ok := p.Power.Buses[p.MainBusID]; ok {
			return bus.Energized && !bus.UnderVoltage
		}
	}
	for _, bus := range p.Power.Buses {
		if bus.Energized && !bus.UnderVoltage {
			return true
		}
	}
	return false
}

func (p *VehiclePlant) buildFeedback(
	powerSnap *powernet.PowerSnapshot,
	fluidSnap *fluidnet.FluidSnapshot,
	rigSnap *kinematics.KinematicSnapshot,
	hydBar float64,
	computerOnline bool,
	hil *ExternalHILOverride,
	hilActive bool,
) ([]controls.Annunciator, []controls.GaugeReadout, []string) {
	events := []string{}

	busV := 0.0
	if p.MainBusID != "" {
		if bus, ok := powerSnap.Buses[p.MainBusID]; ok {
			busV = bus.VoltageV
		}
	}
	if hilActive && hil.BusVoltageOverrideV > 0 {
		busV = hil.BusVoltageOverrideV
	}

	// Aggregate battery SoC.
	avgSoC := 0.0
	if len(powerSnap.Batteries) > 0 {
		for _, bat := range powerSnap.Batteries {
			avgSoC += bat.SoC
		}
		avgSoC /= float64(len(powerSnap.Batteries))
	}

	// Check generators online.
	anyGenOnline := false
	for _, gen := range powerSnap.Generators {
		if gen.Active {
			anyGenOnline = true
			break
		}
	}

	// Aggregate fuel mass and fill fraction.
	fuelMassKg := 0.0
	fuelCapL := 0.0
	fuelLevelL := 0.0
	if len(p.FuelTankIDs) > 0 {
		for _, tid := range p.FuelTankIDs {
			if t, ok := fluidSnap.Tanks[tid]; ok {
				fuelMassKg += t.MassKg()
				fuelCapL += t.CapacityLiters
				fuelLevelL += t.LevelLiters
			}
		}
	} else {
		fuelMassKg = fluidSnap.TotalFluidMassKg
	}
	lowFuel := fuelCapL > 0 && (fuelLevelL/fuelCapL) < 0.15

	// Aggregate engine RPM, EGT, and flameout status.
	maxRPM := 0.0
	maxEGT := 0.0
	anyFlameout := false
	for _, eng := range p.Engines {
		if eng.CurrentRPM > maxRPM {
			maxRPM = eng.CurrentRPM
		}
		if eng.EGT_C > maxEGT {
			maxEGT = eng.EGT_C
		}
		if eng.Flameout {
			anyFlameout = true
		}
	}

	lowBatt := avgSoC < 0.25 || powerSnap.AnyUnderVoltage
	genOff := !anyGenOnline
	hydLow := p.HydPumpID != "" && hydBar < 100.0
	hilFault := hilActive && hil.FaultActive
	masterWarn := anyFlameout || hydLow || powerSnap.AnyBreakerTripped || hilFault || !computerOnline

	annunciators := []controls.Annunciator{
		{
			ID:       "MASTER_WARN",
			Label:    "MASTER WARN",
			Severity: severityIf(masterWarn, controls.SeverityWarning, controls.SeverityOff),
			Lit:      masterWarn,
			Text:     textIf(masterWarn, "WARN", "OK"),
		},
		{
			ID:       "LOW_BATT",
			Label:    "LOW BATT",
			Severity: severityIf(lowBatt, controls.SeverityCaution, controls.SeverityOff),
			Lit:      lowBatt,
			Text:     textIf(lowBatt, "LOW", "OK"),
		},
		{
			ID:       "GEN_OFF",
			Label:    "GEN OFF",
			Severity: severityIf(genOff, controls.SeverityCaution, controls.SeverityOff),
			Lit:      genOff,
			Text:     textIf(genOff, "OFF", "ONLINE"),
		},
		{
			ID:       "LOW_FUEL",
			Label:    "LOW FUEL",
			Severity: severityIf(lowFuel, controls.SeverityCaution, controls.SeverityOff),
			Lit:      lowFuel,
			Text:     textIf(lowFuel, "LOW", "OK"),
		},
		{
			ID:       "HYD_LOW",
			Label:    "HYD LOW",
			Severity: severityIf(hydLow, controls.SeverityWarning, controls.SeverityOff),
			Lit:      hydLow,
			Text:     textIf(hydLow, "LOW", "NORM"),
		},
		{
			ID:       "ENG_FLAMEOUT",
			Label:    "ENG FIRE/FLAMEOUT",
			Severity: severityIf(anyFlameout, controls.SeverityWarning, controls.SeverityOff),
			Lit:      anyFlameout,
			Text:     textIf(anyFlameout, "FLAMEOUT", "OK"),
		},
		// Keep legacy lowercase deck annunciators synchronized.
		{
			ID:       "master_warn",
			Label:    "MASTER WARN",
			Severity: severityIf(masterWarn, controls.SeverityWarning, controls.SeverityOff),
			Lit:      masterWarn,
			Text:     textIf(masterWarn, "WARN", "OK"),
		},
		{
			ID:       "hyd_low",
			Label:    "HYD PRESS",
			Severity: severityIf(hydLow, controls.SeverityWarning, controls.SeverityNominal),
			Lit:      hydLow,
			Text:     textIf(hydLow, "LOW", "NORM"),
		},
	}

	gauges := []controls.GaugeReadout{
		{ID: "BUS_VOLT", Label: "Bus Voltage", Unit: "V", Value: busV, Min: 0, Max: 60, WarnLow: 24, WarnHigh: 56, CritHigh: 58.5},
		{ID: "BATT_SOC", Label: "Battery SoC", Unit: "%", Value: avgSoC * 100.0, Min: 0, Max: 100, WarnLow: 25, WarnHigh: 100, CritHigh: 100},
		{ID: "FUEL_KG", Label: "Fuel Mass", Unit: "kg", Value: fuelMassKg, Min: 0, Max: 10000, WarnLow: 200, WarnHigh: 10000, CritHigh: 10000},
		{ID: "HYD_BAR", Label: "Hyd Pressure", Unit: "bar", Value: hydBar, Min: 0, Max: 280, WarnLow: 120, WarnHigh: 245, CritHigh: 265},
		{ID: "RPM", Label: "Engine RPM", Unit: "RPM", Value: maxRPM, Min: 0, Max: 15000, WarnLow: 0, WarnHigh: 13500, CritHigh: 14500},
		{ID: "EGT_C", Label: "Engine EGT", Unit: "C", Value: maxEGT, Min: 0, Max: 1100, WarnLow: 0, WarnHigh: 880, CritHigh: 980},
		// Synchronize preset deck gauges.
		{ID: "bus_v", Label: "Bus Voltage", Unit: "V", Value: busV, Min: 0, Max: 32, WarnLow: 24, WarnHigh: 30, CritHigh: 31.5},
		{ID: "bus_48v", Label: "48V Bus", Unit: "V", Value: busV, Min: 0, Max: 60, WarnLow: 42, WarnHigh: 56, CritHigh: 58.5},
		{ID: "hyd_bar", Label: "Hyd Pressure", Unit: "bar", Value: hydBar, Min: 0, Max: 280, WarnLow: 140, WarnHigh: 240, CritHigh: 265},
		{ID: "eng_rpm", Label: "Engine RPM", Unit: "RPM", Value: maxRPM, Min: 0, Max: 3600, WarnLow: 0, WarnHigh: 3100, CritHigh: 3400},
	}

	if len(p.Engines) >= 1 && p.Engines[0].MaxRPM > 0 {
		gauges = append(gauges, controls.GaugeReadout{
			ID: "rpm_l", Label: "Eng L N1", Unit: "%",
			Value: 100.0 * p.Engines[0].CurrentRPM / p.Engines[0].MaxRPM,
			Min:   0, Max: 110, WarnLow: 0, WarnHigh: 100, CritHigh: 105,
		})
	}
	if len(p.Engines) >= 2 && p.Engines[1].MaxRPM > 0 {
		gauges = append(gauges, controls.GaugeReadout{
			ID: "rpm_r", Label: "Eng R N1", Unit: "%",
			Value: 100.0 * p.Engines[1].CurrentRPM / p.Engines[1].MaxRPM,
			Min:   0, Max: 110, WarnLow: 0, WarnHigh: 100, CritHigh: 105,
		})
	}
	if rigSnap != nil {
		if j, ok := p.Rig.Joint("rudder_main"); ok {
			gauges = append(gauges, controls.GaugeReadout{
				ID: "rudder_deg", Label: "Rudder", Unit: "deg",
				Value: j.AngleDeg, Min: -35, Max: 35, WarnLow: -35, WarnHigh: 35, CritHigh: 35,
			})
		}
	}

	// Deterministic breaker trip notifications.
	if powerSnap.AnyBreakerTripped {
		ids := make([]string, 0, len(powerSnap.Breakers))
		for id, brk := range powerSnap.Breakers {
			if brk.Tripped {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		for _, id := range ids {
			events = append(events, fmt.Sprintf("BREAKER_TRIPPED: %s", id))
		}
	}

	return annunciators, gauges, events
}

func severityIf(cond bool, yes, no controls.AnnunciatorSeverity) controls.AnnunciatorSeverity {
	if cond {
		return yes
	}
	return no
}

func textIf(cond bool, yes, no string) string {
	if cond {
		return yes
	}
	return no
}

func moveToward(current, target, maxDelta float64) float64 {
	if maxDelta <= 0 {
		return current
	}
	diff := target - current
	if math.Abs(diff) <= maxDelta {
		return target
	}
	if diff > 0 {
		return current + maxDelta
	}
	return current - maxDelta
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
