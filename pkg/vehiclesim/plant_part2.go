package vehiclesim

import (
	"fmt"
	"github.com/NullPunktsystems/Gongjang-core/pkg/controls"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fluidnet"
	"github.com/NullPunktsystems/Gongjang-core/pkg/kinematics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/powernet"
	"math"
	"sort"
)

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
	// Deterministic fallback: select lexicographically first energized non-undervoltage bus.
	var bestID string
	var bestV float64
	for id, bus := range powerSnap.Buses {
		if bus.Energized && !bus.UnderVoltage && (bestID == "" || id < bestID) {
			bestID = id
			bestV = bus.VoltageV
		}
	}
	if bestID != "" {
		return true, bestV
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
	var events []string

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

	gauges := make([]controls.GaugeReadout, 10, 13)
	gauges[0] = controls.GaugeReadout{ID: "BUS_VOLT", Label: "Bus Voltage", Unit: "V", Value: busV, Min: 0, Max: 60, WarnLow: 24, WarnHigh: 56, CritHigh: 58.5}
	gauges[1] = controls.GaugeReadout{ID: "BATT_SOC", Label: "Battery SoC", Unit: "%", Value: avgSoC * 100.0, Min: 0, Max: 100, WarnLow: 25, WarnHigh: 100, CritHigh: 100}
	gauges[2] = controls.GaugeReadout{ID: "FUEL_KG", Label: "Fuel Mass", Unit: "kg", Value: fuelMassKg, Min: 0, Max: 10000, WarnLow: 200, WarnHigh: 10000, CritHigh: 10000}
	gauges[3] = controls.GaugeReadout{ID: "HYD_BAR", Label: "Hyd Pressure", Unit: "bar", Value: hydBar, Min: 0, Max: 280, WarnLow: 120, WarnHigh: 245, CritHigh: 265}
	gauges[4] = controls.GaugeReadout{ID: "RPM", Label: "Engine RPM", Unit: "RPM", Value: maxRPM, Min: 0, Max: 15000, WarnLow: 0, WarnHigh: 13500, CritHigh: 14500}
	gauges[5] = controls.GaugeReadout{ID: "EGT_C", Label: "Engine EGT", Unit: "C", Value: maxEGT, Min: 0, Max: 1100, WarnLow: 0, WarnHigh: 880, CritHigh: 980}
	// Synchronize preset deck gauges.
	gauges[6] = controls.GaugeReadout{ID: "bus_v", Label: "Bus Voltage", Unit: "V", Value: busV, Min: 0, Max: 32, WarnLow: 24, WarnHigh: 30, CritHigh: 31.5}
	gauges[7] = controls.GaugeReadout{ID: "bus_48v", Label: "48V Bus", Unit: "V", Value: busV, Min: 0, Max: 60, WarnLow: 42, WarnHigh: 56, CritHigh: 58.5}
	gauges[8] = controls.GaugeReadout{ID: "hyd_bar", Label: "Hyd Pressure", Unit: "bar", Value: hydBar, Min: 0, Max: 280, WarnLow: 140, WarnHigh: 240, CritHigh: 265}
	gauges[9] = controls.GaugeReadout{ID: "eng_rpm", Label: "Engine RPM", Unit: "RPM", Value: maxRPM, Min: 0, Max: 3600, WarnLow: 0, WarnHigh: 3100, CritHigh: 3400}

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
		for _, js := range rigSnap.Joints {
			if js.ID == "rudder_main" {
				gauges = append(gauges, controls.GaugeReadout{
					ID: "rudder_deg", Label: "Rudder", Unit: "deg",
					Value: js.Current, Min: -35, Max: 35, WarnLow: -35, WarnHigh: 35, CritHigh: 35,
				})
				break
			}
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
	if math.IsNaN(v) || v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
