package hardware

import (
	"fmt"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/controller"
	"github.com/NullPunktsystems/Gongjang-core/pkg/hwproto"
)

// ControlAPIForCatalogID returns the authentic real-world hardware control API
// (bus protocol, addresses, rates, ranges, failsafe mode, and OEM controller ref)
// for any catalog part.
func ControlAPIForCatalogID(catalogID string) (hwproto.HardwareControlAPI, bool) {
	entry, ok := Lookup(catalogID)
	if !ok {
		return hwproto.HardwareControlAPI{}, false
	}
	return ControlAPIForEntry(entry), true
}

// ControlAPIsForLayout resolves the real-world hardware control APIs for every
// installed item on a concrete hardware layout (preserving InstanceIDs).
func ControlAPIsForLayout(layout *HardwareLayout) []hwproto.HardwareControlAPI {
	if layout == nil {
		return nil
	}
	out := make([]hwproto.HardwareControlAPI, 0, len(layout.Items))
	for _, it := range layout.Items {
		entry, ok := Lookup(it.CatalogID)
		if !ok {
			entry = CatalogEntry{
				ID:       it.CatalogID,
				Name:     it.Name,
				Category: it.Category,
			}
		}
		api := ControlAPIForEntry(entry)
		api.InstanceID = it.ID
		if strings.TrimSpace(it.Name) != "" {
			api.DisplayName = it.Name
		}
		out = append(out, api)
	}
	return out
}

// ExportLayoutFirmwareC99 compiles prog (or DefaultControlScript if nil) and
// wraps it with real-life C99 wire-protocol drivers (`np_hw_hal.h` + vehicle
// dispatch source) bound to every active engine, pump, valve, actuator, servo,
// ESC, sensor, and subsystem installed in layout.
func ExportLayoutFirmwareC99(vehicleName string, layout *HardwareLayout, prog *controller.Program, rateHz int) (hwproto.FirmwareBundle, error) {
	if prog == nil {
		var err error
		prog, err = controller.Compile(controller.DefaultControlScript())
		if err != nil {
			return hwproto.FirmwareBundle{}, fmt.Errorf("compile default controller: %w", err)
		}
	}
	ctrlC, err := controller.ExportC99(prog, "np_ctrl")
	if err != nil {
		return hwproto.FirmwareBundle{}, fmt.Errorf("export controller c99: %w", err)
	}
	devs := ControlAPIsForLayout(layout)
	return hwproto.GenerateHardwareFirmwareC99(vehicleName, ctrlC, devs, rateHz), nil
}

// ControlAPIForEntry maps every catalog part to its authentic real-world
// aerospace/robotics/vehicle electrical & digital control specification.
func ControlAPIForEntry(e CatalogEntry) hwproto.HardwareControlAPI {
	id := strings.ToLower(strings.TrimSpace(e.ID))
	st := strings.ToLower(strings.TrimSpace(e.StoreType))

	base := hwproto.HardwareControlAPI{
		PartID:      e.ID,
		DisplayName: e.Name,
		Category:    string(e.Category),
		StandardRef: e.ATAChapter,
	}

	switch e.Category {
	case CategoryEngine:
		return engineControlAPI(base, e, id)
	case CategoryFuel:
		return fuelControlAPI(base, e, id, st)
	case CategoryGear:
		return gearControlAPI(base, e, id, st)
	case CategoryAvionics:
		return avionicsControlAPI(base, e, id, st)
	case CategoryCockpit:
		return cockpitControlAPI(base, id)
	case CategoryInletNozzle:
		return inletNozzleControlAPI(base, id)
	case CategoryWeapons:
		return weaponsControlAPI(base, id)
	default:
		base.PrimaryProtocol = hwproto.ProtocolPassive
		base.FailSafeMode = "passive_structural"
		base.ControllerRef = "Passive Structural / Mechanical Component"
		return base
	}
}

func engineControlAPI(base hwproto.HardwareControlAPI, e CatalogEntry, id string) hwproto.HardwareControlAPI {
	switch {
	case strings.Contains(id, "rotax"):
		base.PrimaryProtocol = hwproto.ProtocolJ1939
		base.BackupProtocol = hwproto.ProtocolPWMServo
		base.BusRateKbps = 500
		base.VoltageNominalV = 14.0
		base.FailSafeMode = "dual_lane_ecu_idle"
		base.ControllerRef = "Rotax 915 iS Dual-Lane ECU (Lane A/B CANaerospace / SAE J1939)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "throttle_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolPWMServo, Address: "THROTTLE_SERVO_PWM", Units: "%", MinValue: 0, MaxValue: 100, RateHz: 100, FailSafeVal: 0, Resolution: "1000-2000 us"},
			{Name: "lane_ab_enable", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDiscrete28V, Address: "ECU_LANE_A_B", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 20, FailSafeVal: 1},
			{Name: "engine_rpm_torque", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolJ1939, Address: "PGN 61444 (0xF004 EEC1)", Units: "rpm", MinValue: 0, MaxValue: 5800, RateHz: 100, Resolution: "0.125 rpm/bit"},
			{Name: "coolant_oil_temp", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolJ1939, Address: "PGN 65262 (0xFEEE ET1)", Units: "C", MinValue: -40, MaxValue: 210, RateHz: 10},
			{Name: "fuel_oil_pressure", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolJ1939, Address: "PGN 65263 (0xFEEF EFL/P1)", Units: "bar", MinValue: 0, MaxValue: 10, RateHz: 20},
		}
		return base

	case strings.Contains(id, "emrax"):
		base.PrimaryProtocol = hwproto.ProtocolCANopen402
		base.BackupProtocol = hwproto.ProtocolDroneCAN
		base.BusRateKbps = 1000
		base.VoltageNominalV = 650.0
		base.FailSafeMode = "freewheel_torque_zero"
		base.ControllerRef = "HV 3-Phase FOC Traction Inverter (CANopen CiA-402 / DroneCAN)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "controlword", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolCANopen402, Address: "0x6040 (RPDO1)", Units: "bitmask", MinValue: 0, MaxValue: 65535, RateHz: 400, FailSafeVal: 2},
			{Name: "target_torque_nm", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolCANopen402, Address: "0x6071 (RPDO1)", Units: "Nm", MinValue: 0, MaxValue: 1000, RateHz: 400, FailSafeVal: 0},
			{Name: "actual_rpm", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolCANopen402, Address: "0x606C (TPDO1)", Units: "rpm", MinValue: 0, MaxValue: 4500, RateHz: 400},
			{Name: "dc_bus_voltage", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1034 (esc.Status)", Units: "V", MinValue: 0, MaxValue: 850, RateHz: 50},
		}
		return base

	case strings.Contains(id, "np_motor") || string(e.NozzleStyle) == "electric_prop":
		base.PrimaryProtocol = hwproto.ProtocolDroneCAN
		base.BackupProtocol = hwproto.ProtocolDShot600
		base.BusRateKbps = 1000
		base.VoltageNominalV = 48.0
		base.FailSafeMode = "disarm_zero"
		base.ControllerRef = "Brushless FOC ESC (DroneCAN DTID 1030 + DShot600 Backup)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "esc_raw_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1030 (esc.RawCommand)", Units: "norm", MinValue: 0, MaxValue: 1, RateHz: 400, FailSafeVal: 0, Resolution: "int14 [0..8191]"},
			{Name: "dshot_throttle", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDShot600, Address: "DSHOT600_CH1", Units: "norm", MinValue: 0, MaxValue: 1, RateHz: 1000, FailSafeVal: 0, Resolution: "11-bit + 4-bit CRC"},
			{Name: "esc_status", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1034 (esc.Status)", Units: "rpm/A/V/K", MinValue: 0, MaxValue: 60000, RateHz: 100},
		}
		return base

	case e.NozzleStyle == NozzleTurboprop || strings.Contains(id, "pt6") || strings.Contains(id, "tpe331"):
		base.PrimaryProtocol = hwproto.ProtocolARINC429
		base.BusRateKbps = 100
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "autofeather_flight_idle"
		base.ControllerRef = "Dual-Channel Turboprop FADEC + Electronic Prop Governor (ARINC 429)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "power_lever_tra", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolARINC429, Address: "Label 133 (octal)", Units: "deg", MinValue: 0, MaxValue: 100, RateHz: 50, FailSafeVal: 15, Resolution: "BNR 18-bit"},
			{Name: "prop_beta_feather", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolARINC429, Address: "Label 134 (octal)", Units: "deg", MinValue: -15, MaxValue: 85, RateHz: 50, FailSafeVal: 85},
			{Name: "ng_gas_gen_pct", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 346 (octal)", Units: "%", MinValue: 0, MaxValue: 105, RateHz: 50},
			{Name: "itt_temp_k", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 345 (octal)", Units: "K", MinValue: 250, MaxValue: 1200, RateHz: 25},
			{Name: "fuel_flow_kgh", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 347 (octal)", Units: "kg/h", MinValue: 0, MaxValue: 1200, RateHz: 25},
		}
		return base

	case e.NozzleStyle == NozzleHighBPRCowl:
		base.PrimaryProtocol = hwproto.ProtocolARINC429
		base.BusRateKbps = 100
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "fail_fixed_idle_n1"
		base.ControllerRef = "Civil Dual-Channel EEC/FADEC (ARINC 429 HS 100 kbps)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "throttle_resolver_tra", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolARINC429, Address: "Label 133 (octal)", Units: "deg", MinValue: 0, MaxValue: 100, RateHz: 50, FailSafeVal: 20, Resolution: "BNR 18-bit"},
			{Name: "thrust_reverser_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDiscrete28V, Address: "TR_DEPLOY_LOCK", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 20, FailSafeVal: 0},
			{Name: "n1_fan_pct", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 346 (octal)", Units: "%", MinValue: 0, MaxValue: 110, RateHz: 50},
			{Name: "n2_core_pct", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 344 (octal)", Units: "%", MinValue: 0, MaxValue: 110, RateHz: 50},
			{Name: "egt_temp_k", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 345 (octal)", Units: "K", MinValue: 250, MaxValue: 1350, RateHz: 25},
			{Name: "fuel_flow_kgh", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 347 (octal)", Units: "kg/h", MinValue: 0, MaxValue: 18000, RateHz: 25},
		}
		return base

	default:
		base.PrimaryProtocol = hwproto.ProtocolMIL1553B
		base.BackupProtocol = hwproto.ProtocolARINC429
		base.BusRateKbps = 1000
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "mil_idle_nozzle_open"
		base.ControllerRef = "Tactical Dual-Channel Digital FADEC (MIL-STD-1553B 1 Mbps + ARINC 429 Backup)"
		chs := []hwproto.ControlChannel{
			{Name: "pla_throttle_deg", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1553B, Address: "RT1/SA02/W01", Units: "deg", MinValue: 0, MaxValue: 130, RateHz: 100, FailSafeVal: 20, Description: "0-90 deg MIL dry power, 90-130 deg afterburner augmentation"},
			{Name: "nozzle_area_pct", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1553B, Address: "RT1/SA02/W02", Units: "%", MinValue: 0, MaxValue: 100, RateHz: 100, FailSafeVal: 100},
			{Name: "n1_fan_pct", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 346 (octal)", Units: "%", MinValue: 0, MaxValue: 108, RateHz: 50},
			{Name: "n2_core_pct", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 344 (octal)", Units: "%", MinValue: 0, MaxValue: 108, RateHz: 50},
			{Name: "egt_temp_k", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 345 (octal)", Units: "K", MinValue: 250, MaxValue: 2150, RateHz: 50},
			{Name: "fuel_flow_kgh", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 347 (octal)", Units: "kg/h", MinValue: 0, MaxValue: 26000, RateHz: 50},
		}
		if e.NozzleStyle == NozzleStealth2D || e.NozzleStyle == NozzleTVC3D || e.NozzleStyle == NozzleVTOL4Nozzle {
			maxVec := 20.0
			if e.NozzleStyle == NozzleVTOL4Nozzle {
				maxVec = 98.5
			}
			chs = append(chs,
				hwproto.ControlChannel{Name: "tvc_pitch_deg", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1553B, Address: "RT1/SA02/W03", Units: "deg", MinValue: -maxVec, MaxValue: maxVec, RateHz: 200, FailSafeVal: 0},
				hwproto.ControlChannel{Name: "tvc_yaw_deg", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1553B, Address: "RT1/SA02/W04", Units: "deg", MinValue: -20, MaxValue: 20, RateHz: 200, FailSafeVal: 0},
			)
		}
		base.Channels = chs
		return base
	}
}

func fuelControlAPI(base hwproto.HardwareControlAPI, e CatalogEntry, id, st string) hwproto.HardwareControlAPI {
	switch {
	case strings.HasPrefix(id, "pump_"):
		base.PrimaryProtocol = hwproto.ProtocolPWMPower
		base.BackupProtocol = hwproto.ProtocolDroneCAN
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "shutoff_zero_rpm"
		base.ControllerRef = "28V Brushless Wet-Rotor Pump Speed Controller (1-20 kHz PWM + 4-20 mA Pressure)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "pump_speed_duty", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolPWMPower, Address: "PWM_PUMP_20KHZ", Units: "norm", MinValue: 0, MaxValue: 1, RateHz: 100, FailSafeVal: 0},
			{Name: "outlet_press_bar", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolCurrentLoop420, Address: "AI_4_20MA_PUMP", Units: "bar", MinValue: 0, MaxValue: 120, RateHz: 50},
			{Name: "pump_tach_rpm", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1034 (esc.Status)", Units: "rpm", MinValue: 0, MaxValue: 25000, RateHz: 50},
		}
		return base

	case id == "valve_solenoid_shutoff_28v":
		base.PrimaryProtocol = hwproto.ProtocolPWMPower
		base.BackupProtocol = hwproto.ProtocolDiscrete28V
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "spring_return_fail_closed"
		base.ControllerRef = "28V High-Side MOSFET Peak-and-Hold Solenoid Driver (100% 50ms -> 35% hold)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "solenoid_open_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolPWMPower, Address: "SOL_PEAK_HOLD_CH", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 100, FailSafeVal: 0},
			{Name: "valve_limit_open", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDiscrete28V, Address: "HALL_VALVE_POS", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 50},
		}
		return base

	case id == "valve_ball_3way_fuel":
		base.PrimaryProtocol = hwproto.ProtocolDroneCAN
		base.BackupProtocol = hwproto.ProtocolCurrentLoop420
		base.BusRateKbps = 1000
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "hold_main_feed"
		base.ControllerRef = "28V Rotary Servo 3-Way Crossfeed Valve Actuator (DroneCAN DTID 1010)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "valve_angle_deg", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1010 (actuator.Command)", Units: "deg", MinValue: 0, MaxValue: 90, RateHz: 50, FailSafeVal: 0},
			{Name: "valve_pos_fb_deg", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1011 (actuator.Status)", Units: "deg", MinValue: 0, MaxValue: 90, RateHz: 50},
		}
		return base

	case strings.Contains(id, "battery"):
		base.PrimaryProtocol = hwproto.ProtocolDroneCAN
		base.BusRateKbps = 1000
		base.VoltageNominalV = 400.0
		base.FailSafeMode = "open_hv_contactor"
		base.ControllerRef = "Smart Aerospace BMS (DroneCAN DTID 1092 BatteryInfo + HV Contactor)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "contactor_enable", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDiscrete28V, Address: "HV_CONTACTOR_CMD", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 20, FailSafeVal: 0},
			{Name: "battery_info", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1092 (power.BatteryInfo)", Units: "V/A/SoC/K", MinValue: 0, MaxValue: 800, RateHz: 20},
		}
		return base

	case strings.Contains(id, "tank") || e.FuelCapacityKg > 0:
		base.PrimaryProtocol = hwproto.ProtocolARINC429
		base.BusRateKbps = 100
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "passive_gravity_feed"
		base.ControllerRef = "Capacitive Fuel Quantity Indicating System (ARINC 429 FQIS Label 247)"
		chs := []hwproto.ControlChannel{
			{Name: "fuel_qty_kg", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 247 (octal)", Units: "kg", MinValue: 0, MaxValue: e.FuelCapacityKg, RateHz: 10},
			{Name: "low_fuel_discrete", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDiscrete28V, Address: "FQIS_LOW_WARN", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 10},
		}
		if st == "drop_tank" || strings.Contains(id, "drop_tank") {
			chs = append(chs, hwproto.ControlChannel{Name: "tank_jettison_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDiscrete28V, Address: "SMS_JETTISON_PYRO", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 10, FailSafeVal: 0})
		}
		base.Channels = chs
		return base

	case strings.Contains(id, "probe") || strings.Contains(id, "receptacle") || strings.Contains(id, "obiggs"):
		base.PrimaryProtocol = hwproto.ProtocolDiscrete28V
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "retract_and_seal"
		base.ControllerRef = "28V Refueling / OBIGGS Inerting Discrete Controller"
		base.Channels = []hwproto.ControlChannel{
			{Name: "system_enable_extend", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDiscrete28V, Address: "FUEL_AUX_28V_CMD", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 20, FailSafeVal: 0},
			{Name: "ready_contact_status", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDiscrete28V, Address: "FUEL_AUX_STATUS", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 20},
		}
		return base

	default:
		base.PrimaryProtocol = hwproto.ProtocolPassive
		base.FailSafeMode = "passive_pressure_rated"
		base.ControllerRef = "Passive Fluid Conduit / Mechanical Fitting (SAE J514 / AS5202)"
		return base
	}
}

func gearControlAPI(base hwproto.HardwareControlAPI, e CatalogEntry, id, st string) hwproto.HardwareControlAPI {
	switch {
	case id == "pump_hyd_axial_piston_5000psi":
		base.PrimaryProtocol = hwproto.ProtocolCurrentLoop420
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "min_displacement_standby"
		base.ControllerRef = "Electro-Proportional Swashplate Solenoid (4-20 mA / 200 Hz Dithered PWM)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "swashplate_press_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolCurrentLoop420, Address: "DAC_4_20MA_HYD", Units: "bar", MinValue: 0, MaxValue: 345, RateHz: 200, FailSafeVal: 35},
			{Name: "system_press_bar", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolCurrentLoop420, Address: "AI_4_20MA_HYD_P", Units: "bar", MinValue: 0, MaxValue: 400, RateHz: 100},
		}
		return base

	case id == "valve_relief_5000psi":
		base.PrimaryProtocol = hwproto.ProtocolCurrentLoop420
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "spring_relief_345bar"
		base.ControllerRef = "Pilot-Operated Proportional Hydraulic Relief Valve (4-20 mA)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "relief_setpoint_bar", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolCurrentLoop420, Address: "DAC_4_20MA_RELIEF", Units: "bar", MinValue: 50, MaxValue: 360, RateHz: 50, FailSafeVal: 345},
		}
		return base

	case id == "np_linear_actuator_200n" || id == "dorsal_speedbrake" || id == "wing_fold_actuator":
		base.PrimaryProtocol = hwproto.ProtocolDroneCAN
		base.BackupProtocol = hwproto.ProtocolCANopen402
		base.BusRateKbps = 1000
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "brake_hold_position"
		base.ControllerRef = "Closed-Loop Linear / Rotary Electromechanical Actuator (DroneCAN DTID 1010 / CiA-402)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "stroke_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1010 (actuator.Command)", Units: "norm", MinValue: 0, MaxValue: 1, RateHz: 200, FailSafeVal: 0},
			{Name: "stroke_pos_fb", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1011 (actuator.Status)", Units: "norm", MinValue: 0, MaxValue: 1, RateHz: 200},
		}
		return base

	case strings.Contains(id, "gear") || id == "arresting_tailhook" || id == "drag_chute_pod":
		base.PrimaryProtocol = hwproto.ProtocolDiscrete28V
		base.BackupProtocol = hwproto.ProtocolARINC429
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "gravity_freefall_downlock"
		base.ControllerRef = "Landing Gear Control & Interface Unit (LGCIU 28V Discrete + ARINC 429)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "deploy_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDiscrete28V, Address: "LGCIU_DEPLOY_28V", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 20, FailSafeVal: 1},
			{Name: "downlock_wow", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDiscrete28V, Address: "LGCIU_WOW_LOCK", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 50},
		}
		return base

	case strings.Contains(id, "accumulator") || strings.Contains(id, "pressure_vessel") || strings.Contains(id, "reservoir") || strings.Contains(id, "filter"):
		base.PrimaryProtocol = hwproto.ProtocolCurrentLoop420
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "passive_monitored"
		base.ControllerRef = "4-20 mA Pressure / Differential-Pressure Bypass Transducer"
		base.Channels = []hwproto.ControlChannel{
			{Name: "vessel_press_bar", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolCurrentLoop420, Address: "AI_4_20MA_PRESS", Units: "bar", MinValue: 0, MaxValue: 350, RateHz: 20},
		}
		return base

	default:
		base.PrimaryProtocol = hwproto.ProtocolPassive
		base.FailSafeMode = "passive_mechanical"
		base.ControllerRef = "Passive Precision Drivetrain / Bearing Element (ISO 15 / DIN 740)"
		return base
	}
}

func avionicsControlAPI(base hwproto.HardwareControlAPI, e CatalogEntry, id, st string) hwproto.HardwareControlAPI {
	switch {
	case id == "np_esc_4in1_80a_can":
		base.PrimaryProtocol = hwproto.ProtocolDShot600
		base.BackupProtocol = hwproto.ProtocolDroneCAN
		base.BusRateKbps = 600
		base.VoltageNominalV = 44.4
		base.FailSafeMode = "disarm_zero"
		base.ControllerRef = "4-in-1 80A FOC ESC (DShot600 + DroneCAN DTID 1030/1034)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "dshot_throttle", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDShot600, Address: "DSHOT600_CH1..4", Units: "norm", MinValue: 0, MaxValue: 1, RateHz: 1000, FailSafeVal: 0},
			{Name: "esc_telem", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1034 (esc.Status)", Units: "rpm/A/V/K", MinValue: 0, MaxValue: 100000, RateHz: 100},
		}
		return base

	case id == "np_servo_hv_ti_45kg" || id == "actuator_volz_da30":
		base.PrimaryProtocol = hwproto.ProtocolPWMServo
		base.BackupProtocol = hwproto.ProtocolDroneCAN
		base.BusRateKbps = 1000
		base.VoltageNominalV = 8.4
		base.FailSafeMode = "neutral_1500us"
		base.ControllerRef = "HV Brushless Digital Control Servo (400 Hz PWM 1000-2000 us + DroneCAN DTID 1010)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "servo_pos_norm", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolPWMServo, Address: "PWM_SERVO_400HZ", Units: "norm", MinValue: -1, MaxValue: 1, RateHz: 400, FailSafeVal: 0, Resolution: "1000-2000 us"},
			{Name: "servo_pos_fb", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1011 (actuator.Status)", Units: "deg", MinValue: -60, MaxValue: 60, RateHz: 200},
		}
		return base

	case st == "flight_control_actuator" || strings.HasPrefix(id, "actuator_"):
		base.PrimaryProtocol = hwproto.ProtocolCANopen402
		base.BackupProtocol = hwproto.ProtocolCurrentLoop420
		base.BusRateKbps = 1000
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "bypass_damped_neutral"
		base.ControllerRef = "Redundant EHA/EMA Primary Flight Control Servo-Actuator (CiA-402 / +-10 mA LVDT)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "ram_position_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolCANopen402, Address: "0x607A (RPDO1)", Units: "norm", MinValue: -1, MaxValue: 1, RateHz: 400, FailSafeVal: 0},
			{Name: "lvdt_position_fb", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolCANopen402, Address: "0x6064 (TPDO1)", Units: "norm", MinValue: -1, MaxValue: 1, RateHz: 400},
		}
		return base

	case st == "aesa_radar" || strings.Contains(id, "apg") || strings.Contains(id, "captor") || strings.Contains(id, "rbe2"):
		base.PrimaryProtocol = hwproto.ProtocolMIL1553B
		base.BackupProtocol = hwproto.ProtocolEthernetUDP
		base.BusRateKbps = 1000
		base.VoltageNominalV = 270.0
		base.FailSafeMode = "rf_emit_inhibit_standby"
		base.ControllerRef = "AESA Radar Data Processor (MIL-STD-1553B Mode Control + 10GbE Track Bus)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "radar_mode_beam", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1553B, Address: "RT04/SA01", Units: "enum/deg", MinValue: -60, MaxValue: 60, RateHz: 50, FailSafeVal: 0},
			{Name: "track_file_udp", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolEthernetUDP, Address: "UDP:5004/AESA", Units: "tracks", MinValue: 0, MaxValue: 128, RateHz: 50},
		}
		return base

	case st == "targeting_pod" || st == "eots_turret" || st == "irst_pod" || strings.Contains(id, "gimbal") || strings.Contains(id, "eots"):
		base.PrimaryProtocol = hwproto.ProtocolMAVLink
		base.BackupProtocol = hwproto.ProtocolMIL1553B
		base.BusRateKbps = 1000
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "cage_forward_laser_safe"
		base.ControllerRef = "Stabilized EO/IR Gimbal Controller (MAVLink #284 GIMBAL_DEVICE_SET_ATTITUDE / 1553B)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "gimbal_pitch_yaw", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMAVLink, Address: "MAVLink MSG #284", Units: "deg", MinValue: -180, MaxValue: 180, RateHz: 100, FailSafeVal: 0},
			{Name: "gimbal_attitude_fb", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolMAVLink, Address: "MAVLink MSG #285", Units: "deg", MinValue: -180, MaxValue: 180, RateHz: 100},
		}
		return base

	case strings.Contains(id, "pitot") || st == "air_data_probe" || st == "pitot_boom":
		base.PrimaryProtocol = hwproto.ProtocolDroneCAN
		base.BackupProtocol = hwproto.ProtocolARINC429
		base.BusRateKbps = 1000
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "heater_on_anti_ice"
		base.ControllerRef = "Smart Heated Air-Data Pitot/AoA Probe (DroneCAN 1027/1028 + ARINC 429 Labels 206/203/241)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "probe_heater_duty", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolPWMPower, Address: "PITOT_HEATER_28V", Units: "norm", MinValue: 0, MaxValue: 1, RateHz: 10, FailSafeVal: 1},
			{Name: "raw_air_data", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1027 (RawAirData)", Units: "Pa/K", MinValue: 0, MaxValue: 120000, RateHz: 100},
			{Name: "cas_alt_aoa_429", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Labels 206/203/241", Units: "kt/ft/deg", MinValue: -45, MaxValue: 1000, RateHz: 50},
		}
		return base

	case id == "sensor_gnss_rtk_dualband":
		base.PrimaryProtocol = hwproto.ProtocolDroneCAN
		base.BackupProtocol = hwproto.ProtocolUART
		base.BusRateKbps = 1000
		base.VoltageNominalV = 5.0
		base.FailSafeMode = "dead_reckoning_ins"
		base.ControllerRef = "Dual-Band RTK GNSS Receiver (DroneCAN DTID 1063 Fix2 + UART UBX/NMEA)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "gnss_fix2", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1063 (gnss.Fix2)", Units: "deg/m/m_s", MinValue: -180, MaxValue: 180, RateHz: 20},
		}
		return base

	case id == "sensor_imu_civil_6dof" || id == "sensor_imu_tactical_6dof":
		base.PrimaryProtocol = hwproto.ProtocolSPI
		base.BackupProtocol = hwproto.ProtocolDroneCAN
		base.BusRateKbps = 20000
		base.VoltageNominalV = 3.3
		base.FailSafeMode = "vote_redundant_imu"
		base.ControllerRef = "Industrial 6-DOF MEMS IMU (20 MHz SPI Burst Reg 0x1F + DroneCAN DTID 1100)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "accel_gyro_burst", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolSPI, Address: "SPI0_CS0 REG 0x1F (12B)", Units: "rad/s,m/s2", MinValue: -2000, MaxValue: 2000, RateHz: 1000},
		}
		return base

	case id == "sensor_lidar_3d_solidstate":
		base.PrimaryProtocol = hwproto.ProtocolEthernetUDP
		base.BackupProtocol = hwproto.ProtocolMAVLink
		base.BusRateKbps = 100000
		base.VoltageNominalV = 24.0
		base.FailSafeMode = "laser_eye_safe_standby"
		base.ControllerRef = "Solid-State 3D LiDAR (100BASE-TX UDP Point Cloud + MAVLink #330 OBSTACLE_DISTANCE)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "pointcloud_udp", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolEthernetUDP, Address: "UDP:2368/LIDAR", Units: "m", MinValue: 0.2, MaxValue: 120, RateHz: 20},
		}
		return base

	case id == "pump_coolant_pao_micro":
		base.PrimaryProtocol = hwproto.ProtocolPWMPower
		base.BackupProtocol = hwproto.ProtocolDroneCAN
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "full_cooling_100pct"
		base.ControllerRef = "28V Magnetic-Drive Coolant Pump (PWM Speed Control + RTD Loop)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "coolant_pump_duty", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolPWMPower, Address: "PWM_PAO_PUMP", Units: "norm", MinValue: 0, MaxValue: 1, RateHz: 50, FailSafeVal: 1},
		}
		return base

	case id == "valve_butterfly_bleed_dn50":
		base.PrimaryProtocol = hwproto.ProtocolCurrentLoop420
		base.BackupProtocol = hwproto.ProtocolARINC429
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "fail_closed_overtemp"
		base.ControllerRef = "High-Temp Bleed Air Butterfly Valve Controller (4-20 mA Proportional)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "bleed_angle_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolCurrentLoop420, Address: "DAC_4_20MA_BLEED", Units: "deg", MinValue: 0, MaxValue: 90, RateHz: 50, FailSafeVal: 0},
		}
		return base

	case id == "pdu_busbar_270vdc_6ch" || id == "hub_dronecan_4port_iso":
		base.PrimaryProtocol = hwproto.ProtocolDroneCAN
		base.BusRateKbps = 1000
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "shed_nonessential_loads"
		base.ControllerRef = "Smart Solid-State Power Controller / DroneCAN Hub (DTID 1091 CircuitStatus)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "sspc_channel_mask", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDiscrete28V, Address: "SSPC_CH1..6_EN", Units: "bitmask", MinValue: 0, MaxValue: 63, RateHz: 50, FailSafeVal: 7},
			{Name: "circuit_status", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDroneCAN, Address: "DTID 1091 (CircuitStatus)", Units: "V/A", MinValue: 0, MaxValue: 300, RateHz: 50},
		}
		return base

	case strings.Contains(id, "hx_") || strings.Contains(id, "conn_mil38999"):
		base.PrimaryProtocol = hwproto.ProtocolPassive
		base.FailSafeMode = "passive_rated"
		base.ControllerRef = "Passive Thermal Heat Exchanger / MIL-DTL-38999 Interconnect"
		return base

	default:
		base.PrimaryProtocol = hwproto.ProtocolARINC429
		base.BackupProtocol = hwproto.ProtocolDroneCAN
		base.BusRateKbps = 100
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "redundant_channel_failover"
		base.ControllerRef = "Avionics / Utilities Controller (ARINC 429 HS + 28V Discrete Health)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "mode_enable_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDiscrete28V, Address: "AVIONICS_EN_28V", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 50, FailSafeVal: 1},
			{Name: "health_telem_429", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 270 (octal)", Units: "bitmask", MinValue: 0, MaxValue: 262143, RateHz: 50},
		}
		return base
	}
}

func cockpitControlAPI(base hwproto.HardwareControlAPI, id string) hwproto.HardwareControlAPI {
	if strings.Contains(id, "obogs") {
		base.PrimaryProtocol = hwproto.ProtocolARINC429
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "backup_o2_bottle_open"
		base.ControllerRef = "OBOGS Life-Support Controller (ARINC 429 + 28V Backup Valve)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "o2_conc_pct", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolARINC429, Address: "Label 272 (octal)", Units: "%", MinValue: 21, MaxValue: 99, RateHz: 10},
		}
		return base
	}
	base.PrimaryProtocol = hwproto.ProtocolDiscrete28V
	base.VoltageNominalV = 28.0
	base.FailSafeMode = "safe_pinned_interlock"
	base.ControllerRef = "Ejection Seat Sequencer & Canopy Interlock (28V Discrete Telemetry)"
	base.Channels = []hwproto.ControlChannel{
		{Name: "seat_armed_status", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolDiscrete28V, Address: "SEAT_SAFE_ARM", Units: "bool", MinValue: 0, MaxValue: 1, RateHz: 20},
	}
	return base
}

func inletNozzleControlAPI(base hwproto.HardwareControlAPI, id string) hwproto.HardwareControlAPI {
	if strings.Contains(id, "nozzle") {
		base.PrimaryProtocol = hwproto.ProtocolMIL1553B
		base.BackupProtocol = hwproto.ProtocolCurrentLoop420
		base.BusRateKbps = 1000
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "nozzle_neutral_open"
		base.ControllerRef = "FADEC Variable Nozzle & TVC Actuator Controller (MIL-STD-1553B)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "throat_area_pct", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1553B, Address: "RT1/SA03/W01", Units: "%", MinValue: 0, MaxValue: 100, RateHz: 200, FailSafeVal: 100},
			{Name: "tvc_pitch_deg", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1553B, Address: "RT1/SA03/W02", Units: "deg", MinValue: -20, MaxValue: 20, RateHz: 200, FailSafeVal: 0},
		}
		return base
	}
	if strings.Contains(id, "caret") {
		base.PrimaryProtocol = hwproto.ProtocolARINC429
		base.BusRateKbps = 100
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "ramp_subsonic_retract"
		base.ControllerRef = "Supersonic Variable Inlet Ramp Controller (ARINC 429 Mach Schedule)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "ramp_angle_deg", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolARINC429, Address: "Label 135 (octal)", Units: "deg", MinValue: 0, MaxValue: 18, RateHz: 50, FailSafeVal: 0},
		}
		return base
	}
	base.PrimaryProtocol = hwproto.ProtocolPassive
	base.FailSafeMode = "passive_fixed_geometry"
	base.ControllerRef = "Passive Fixed-Geometry Aerodynamic Duct / Shroud"
	return base
}

func weaponsControlAPI(base hwproto.HardwareControlAPI, id string) hwproto.HardwareControlAPI {
	if strings.Contains(id, "ale47") || strings.Contains(id, "chaff") {
		base.PrimaryProtocol = hwproto.ProtocolMIL1553B
		base.BusRateKbps = 1000
		base.VoltageNominalV = 28.0
		base.FailSafeMode = "safe_inhibit"
		base.ControllerRef = "AN/ALE-47 Countermeasure Dispenser Programmer (MIL-STD-1553B)"
		base.Channels = []hwproto.ControlChannel{
			{Name: "dispense_program", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1553B, Address: "RT18/SA01", Units: "enum", MinValue: 0, MaxValue: 8, RateHz: 50, FailSafeVal: 0},
		}
		return base
	}
	base.PrimaryProtocol = hwproto.ProtocolMIL1760E
	base.BackupProtocol = hwproto.ProtocolMIL1553B
	base.BusRateKbps = 1000
	base.VoltageNominalV = 28.0
	base.FailSafeMode = "master_arm_safe"
	base.ControllerRef = "Stores Management System (MIL-STD-1760E over MIL-STD-1553B + 28VDC Umbilical)"
	base.Channels = []hwproto.ControlChannel{
		{Name: "sms_store_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1760E, Address: "RT12/SA04 (MIL-STD-1760E)", Units: "word", MinValue: 0, MaxValue: 65535, RateHz: 50, FailSafeVal: 0},
		{Name: "store_presence_status", Direction: hwproto.DirTelemetry, Protocol: hwproto.ProtocolMIL1760E, Address: "RT12/SA05 (Status)", Units: "bitmask", MinValue: 0, MaxValue: 65535, RateHz: 50},
	}
	return base
}
