package vehiclesim

import (
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/controls"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fluidnet"
	"github.com/NullPunktsystems/Gongjang-core/pkg/kinematics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/powernet"
)

// DefaultJetSystemsPlant constructs a complete cold-and-dark twin-engine
// supersonic jet demonstrator (Nara-X1 class) with 28V dual-battery/dual-IDG
// electrical buses, 10 I^2*t circuit breakers, AWG cables with 3D waypoints,
// 3-tank Jet-A1 fuel system with crossfeed, 3000 psi hydraulic system, twin
// turbofans, and a full articulated jet kinematic rig.
func DefaultJetSystemsPlant() *VehiclePlant {
	deck := controls.DefaultJetCockpitDeck()
	deck.SetBusPower(false)

	pwr := powernet.NewPowerNetwork()
	mustAdd(pwr.AddBus(&powernet.Bus{ID: "bus_main", Kind: powernet.Main28V, NominalV: 28.0, UnderVoltageV: 22.0}))
	mustAdd(pwr.AddBus(&powernet.Bus{ID: "bus_essential", Kind: powernet.Essential28V, NominalV: 28.0, UnderVoltageV: 22.0}))
	mustAdd(pwr.AddBus(&powernet.Bus{ID: "bus_avionics", Kind: powernet.Essential28V, NominalV: 28.0, UnderVoltageV: 22.0}))

	mustAdd(pwr.AddContactor(&powernet.Contactor{ID: "con_master_batt", CommandedClosed: false, ResistanceOhm: 0.002}))
	mustAdd(pwr.AddContactor(&powernet.Contactor{ID: "con_backup_batt", CommandedClosed: false, ResistanceOhm: 0.003}))
	mustAdd(pwr.AddContactor(&powernet.Contactor{ID: "con_tie_essential", FromBusID: "bus_main", ToBusID: "bus_essential", CommandedClosed: true, ResistanceOhm: 0.002}))
	mustAdd(pwr.AddContactor(&powernet.Contactor{ID: "con_avionics", FromBusID: "bus_essential", ToBusID: "bus_avionics", CommandedClosed: false, ResistanceOhm: 0.002}))

	mustAdd(pwr.AddBattery(&powernet.Battery{
		ID: "batt_main", BusID: "bus_main", ContactorID: "con_master_batt",
		Chemistry: powernet.ChemLiFePO4, NominalV: 28.0, CapacityAh: 60.0, SoC: 0.85,
		RintOhm: 0.012, MaxContinuousC: 4.0, MaxBurstC: 8.0, AmbientTempC: 20.0,
	}))
	mustAdd(pwr.AddBattery(&powernet.Battery{
		ID: "batt_backup", BusID: "bus_essential", ContactorID: "con_backup_batt",
		Chemistry: powernet.ChemLiFePO4, NominalV: 28.0, CapacityAh: 24.0, SoC: 0.90,
		RintOhm: 0.020, MaxContinuousC: 3.0, MaxBurstC: 6.0, AmbientTempC: 20.0,
	}))

	mustAdd(pwr.AddGenerator(&powernet.Generator{
		ID: "gen_l", BusID: "bus_main", Kind: powernet.GenIDG,
		RatedV: 29.0, MaxCurrentA: 250.0, MinRPM: 2800.0, DroopOhm: 0.004, Online: false,
	}))
	mustAdd(pwr.AddGenerator(&powernet.Generator{
		ID: "gen_r", BusID: "bus_main", Kind: powernet.GenIDG,
		RatedV: 29.0, MaxCurrentA: 250.0, MinRPM: 2800.0, DroopOhm: 0.004, Online: false,
	}))

	// 10 I^2*t thermal-magnetic circuit breakers.
	breakers := []struct {
		id   string
		amps float64
	}{
		{"MASTER_BATT", 220},
		{"AVIONICS_FC", 25},
		{"FUEL_PUMP_L", 20},
		{"FUEL_PUMP_R", 20},
		{"HYD_PUMP", 60},
		{"STARTER_L", 160},
		{"STARTER_R", 160},
		{"FLAP_ACT", 30},
		{"GEAR_ACT", 30},
		{"CANOPY", 25},
	}
	for _, b := range breakers {
		mustAdd(pwr.AddBreaker(&powernet.Breaker{ID: b.id, RatedAmps: b.amps}))
	}

	// AWG cables with 3D fuselage routing waypoints.
	cables := []*powernet.Cable{
		{ID: "cable_batt_main", AWG: "2", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{3.2, 0.0, -0.3}, {4.8, 0.0, -0.2}, {6.0, 0.0, 0.0}}},
		{ID: "cable_avionics", AWG: "14", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{6.0, 0.0, 0.0}, {4.2, 0.0, 0.2}, {2.8, 0.0, 0.25}}},
		{ID: "cable_fuel_l", AWG: "14", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{6.0, 0.0, 0.0}, {7.0, -0.9, 0.0}, {7.5, -1.6, 0.0}}},
		{ID: "cable_fuel_r", AWG: "14", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{6.0, 0.0, 0.0}, {7.0, 0.9, 0.0}, {7.5, 1.6, 0.0}}},
		{ID: "cable_hyd", AWG: "8", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{6.0, 0.0, 0.0}, {7.2, 0.0, -0.15}, {8.2, 0.0, -0.2}}},
		{ID: "cable_starter_l", AWG: "4", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{6.0, 0.0, 0.0}, {8.0, -0.4, 0.0}, {9.4, -0.55, 0.0}}},
		{ID: "cable_starter_r", AWG: "4", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{6.0, 0.0, 0.0}, {8.0, 0.4, 0.0}, {9.4, 0.55, 0.0}}},
		{ID: "cable_flap_act", AWG: "12", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{6.0, 0.0, 0.0}, {7.8, 0.0, -0.05}}},
		{ID: "cable_gear_act", AWG: "12", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{6.0, 0.0, 0.0}, {7.9, 0.0, -0.5}}},
		{ID: "cable_canopy", AWG: "12", Conductor: powernet.Copper, Insulation: powernet.ETFE, Waypoints: [][3]float64{{6.0, 0.0, 0.0}, {5.2, 0.0, 0.78}}},
	}
	for _, c := range cables {
		mustAdd(pwr.AddCable(c))
	}

	// Electrical loads.
	loads := []*powernet.Load{
		{ID: "load_avionics_fc", BusID: "bus_avionics", CableID: "cable_avionics", BreakerID: "AVIONICS_FC", NominalWatts: 280, MinOperatingV: 18.0, Priority: powernet.PriorityEssential},
		{ID: "load_fuel_pump_l", BusID: "bus_main", CableID: "cable_fuel_l", BreakerID: "FUEL_PUMP_L", NominalWatts: 180, MinOperatingV: 18.0, Priority: powernet.PriorityEssential, Disabled: true},
		{ID: "load_fuel_pump_r", BusID: "bus_main", CableID: "cable_fuel_r", BreakerID: "FUEL_PUMP_R", NominalWatts: 180, MinOperatingV: 18.0, Priority: powernet.PriorityEssential, Disabled: true},
		{ID: "load_hyd_pump", BusID: "bus_main", CableID: "cable_hyd", BreakerID: "HYD_PUMP", NominalWatts: 950, MinOperatingV: 18.0, Priority: powernet.PriorityEssential, Disabled: true},
		{ID: "load_starter_l", BusID: "bus_main", CableID: "cable_starter_l", BreakerID: "STARTER_L", NominalWatts: 1400, MinOperatingV: 16.0, Priority: powernet.PrioritySheddable, Disabled: true},
		{ID: "load_starter_r", BusID: "bus_main", CableID: "cable_starter_r", BreakerID: "STARTER_R", NominalWatts: 1400, MinOperatingV: 16.0, Priority: powernet.PrioritySheddable, Disabled: true},
		{ID: "load_flap_act", BusID: "bus_essential", CableID: "cable_flap_act", BreakerID: "FLAP_ACT", NominalWatts: 85, MinOperatingV: 18.0, Priority: powernet.PriorityEssential},
		{ID: "load_gear_act", BusID: "bus_essential", CableID: "cable_gear_act", BreakerID: "GEAR_ACT", NominalWatts: 95, MinOperatingV: 18.0, Priority: powernet.PriorityEssential},
		{ID: "load_canopy", BusID: "bus_essential", CableID: "cable_canopy", BreakerID: "CANOPY", NominalWatts: 120, MinOperatingV: 18.0, Priority: powernet.PrioritySheddable},
	}
	for _, l := range loads {
		mustAdd(pwr.AddLoad(l))
	}

	// Fluid network: 3-tank Jet-A1 fuel system + crossfeed + 3000 psi hydraulic loop.
	fld := fluidnet.NewFluidNetwork(fluidnet.JetA1)
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_fuel_l", Fluid: fluidnet.JetA1, CapacityLiters: 1800, LevelLiters: 1400, PositionM: [3]float64{7.5, -1.6, 0.0}, Vented: true}))
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_fuel_r", Fluid: fluidnet.JetA1, CapacityLiters: 1800, LevelLiters: 1400, PositionM: [3]float64{7.5, 1.6, 0.0}, Vented: true}))
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_fuel_c", Fluid: fluidnet.JetA1, CapacityLiters: 2200, LevelLiters: 1800, PositionM: [3]float64{6.8, 0.0, -0.1}, Vented: true}))
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_hyd", Fluid: fluidnet.HydraulicMIL5606, CapacityLiters: 40, LevelLiters: 36, PositionM: [3]float64{8.2, 0.0, -0.2}, Vented: true}))

	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_fuel_l", SourceTankID: "tank_fuel_l", OutletNode: "fuel_pump_l_out", MaxHeadBar: 3.6, MaxFlowLPM: 120, NominalPowerW: 180, NominalVoltageV: 28}))
	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_fuel_r", SourceTankID: "tank_fuel_r", OutletNode: "fuel_pump_r_out", MaxHeadBar: 3.6, MaxFlowLPM: 120, NominalPowerW: 180, NominalVoltageV: 28}))
	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_hyd", SourceTankID: "tank_hyd", OutletNode: "hyd_pump_out", MaxHeadBar: 210.0, MaxFlowLPM: 65, NominalPowerW: 950, NominalVoltageV: 28}))

	mustAdd(fld.AddValve(&fluidnet.Valve{ID: "valve_fuel_shutoff_l", Kind: fluidnet.ValveShutoff, FromNode: "fuel_pump_l_out", ToNode: "fuel_valve_l_out", OpenFraction: 1.0, Cv: 28.0}))
	mustAdd(fld.AddValve(&fluidnet.Valve{ID: "valve_fuel_shutoff_r", Kind: fluidnet.ValveShutoff, FromNode: "fuel_pump_r_out", ToNode: "fuel_valve_r_out", OpenFraction: 1.0, Cv: 28.0}))
	mustAdd(fld.AddValve(&fluidnet.Valve{ID: "valve_crossfeed", Kind: fluidnet.ValveCrossfeed, FromNode: "fuel_eng_l", ToNode: "fuel_eng_r", OpenFraction: 0.0, Cv: 20.0}))

	mustAdd(fld.AddPipe(&fluidnet.Pipe{
		ID: "pipe_fuel_l", FromNode: "fuel_valve_l_out", ToNode: "fuel_eng_l",
		InnerDiamMM: 22.0, RoughnessMM: 0.015, WallMaterial: "Ti-6Al-4V", MaxPressureBar: 15.0,
		Waypoints: [][3]float64{{7.5, -1.6, 0.0}, {8.4, -0.9, 0.0}, {9.4, -0.55, 0.0}},
	}))
	mustAdd(fld.AddPipe(&fluidnet.Pipe{
		ID: "pipe_fuel_r", FromNode: "fuel_valve_r_out", ToNode: "fuel_eng_r",
		InnerDiamMM: 22.0, RoughnessMM: 0.015, WallMaterial: "Ti-6Al-4V", MaxPressureBar: 15.0,
		Waypoints: [][3]float64{{7.5, 1.6, 0.0}, {8.4, 0.9, 0.0}, {9.4, 0.55, 0.0}},
	}))
	mustAdd(fld.AddPipe(&fluidnet.Pipe{
		ID: "pipe_hyd_main", FromNode: "hyd_pump_out", ToNode: "hyd_manifold",
		InnerDiamMM: 16.0, RoughnessMM: 0.010, WallMaterial: "Ti-3Al-2.5V", MaxPressureBar: 260.0,
		Waypoints: [][3]float64{{8.2, 0.0, -0.2}, {8.0, 0.0, 0.0}, {7.8, 0.0, -0.05}},
	}))

	mustAdd(fld.AddConsumer(&fluidnet.Consumer{ID: "cons_eng_l", InletNode: "fuel_eng_l", MinPressureBar: 1.2}))
	mustAdd(fld.AddConsumer(&fluidnet.Consumer{ID: "cons_eng_r", InletNode: "fuel_eng_r", MinPressureBar: 1.2}))
	mustAdd(fld.AddConsumer(&fluidnet.Consumer{ID: "cons_hyd_actuators", InletNode: "hyd_manifold", MinPressureBar: 120.0}))

	engines := []*EngineUnit{
		{
			ID: "eng_l", Name: "Left Turbofan", Kind: EngineTurbofan,
			FuelConsumerID: "cons_eng_l", GeneratorID: "gen_l", ShaftJointID: "fan_rotor_l",
			StartBreakerID: "STARTER_L", StarterLoadID: "load_starter_l",
			StartWidgetID: "eng_start_l", ThrottleWidgetID: "throttle_l",
			MaxThrustN: 78000, MaxPowerKW: 0, MaxRPM: 14000, IdleRPM: 4200, LightOffRPM: 2000,
			MaxFuelFlowLPM: 48.0, SpoolRatePerSec: 0.45, EGT_C: 15.0,
		},
		{
			ID: "eng_r", Name: "Right Turbofan", Kind: EngineTurbofan,
			FuelConsumerID: "cons_eng_r", GeneratorID: "gen_r", ShaftJointID: "fan_rotor_r",
			StartBreakerID: "STARTER_R", StarterLoadID: "load_starter_r",
			StartWidgetID: "eng_start_r", ThrottleWidgetID: "throttle_r",
			MaxThrustN: 78000, MaxPowerKW: 0, MaxRPM: 14000, IdleRPM: 4200, LightOffRPM: 2000,
			MaxFuelFlowLPM: 48.0, SpoolRatePerSec: 0.45, EGT_C: 15.0,
		},
	}

	return &VehiclePlant{
		Name:             "Nara-X1 Twin-Engine Jet",
		Deck:             deck,
		Power:            pwr,
		Fluid:            fld,
		Rig:              kinematics.DefaultJetKinematicRig(),
		Engines:          engines,
		ComputerLoadID:   "load_avionics_fc",
		MainBusID:        "bus_main",
		HydPumpID:        "pump_hyd",
		HydManifoldNode:  "hyd_manifold",
		HydConsumerID:    "cons_hyd_actuators",
		FuelPumpIDs:      []string{"pump_fuel_l", "pump_fuel_r"},
		FuelTankIDs:      []string{"tank_fuel_l", "tank_fuel_r", "tank_fuel_c"},
		ElectricActBusID: "bus_essential",
		SourceCables: map[string]string{
			"con_master_batt": "cable_batt_main",
		},
		ContactorBindings: []ContactorBinding{
			{WidgetID: "master_batt", ContactorID: "con_master_batt", BreakerID: "MASTER_BATT"},
			{WidgetID: "avionics", ContactorID: "con_avionics"},
		},
		PumpBindings: []PumpBinding{
			{WidgetID: "fuel_pump_l", LoadID: "load_fuel_pump_l", PumpID: "pump_fuel_l"},
			{WidgetID: "fuel_pump_r", LoadID: "load_fuel_pump_r", PumpID: "pump_fuel_r"},
			{WidgetID: "hyd_pump", LoadID: "load_hyd_pump", PumpID: "pump_hyd"},
		},
		ActuatorBindings: []ActuatorBinding{
			{JointID: "aileron_l", WidgetID: "stick", Scale: 25.0, HILAxis: "roll", RequireComp: true},
			{JointID: "aileron_r", WidgetID: "stick", Scale: -25.0, HILAxis: "roll", RequireComp: true},
			{JointID: "canard_l", WidgetID: "stick", UseAxisY: true, Scale: 25.0, HILAxis: "pitch", RequireComp: true},
			{JointID: "canard_r", WidgetID: "stick", UseAxisY: true, Scale: 25.0, HILAxis: "pitch", RequireComp: true},
			{JointID: "rudder_l", WidgetID: "rudder", Scale: 30.0, HILAxis: "yaw", RequireComp: true},
			{JointID: "rudder_r", WidgetID: "rudder", Scale: 30.0, HILAxis: "yaw", RequireComp: true},
			{JointID: "flap_l", WidgetID: "flaps", DetentValues: []float64{0, 15, 30}, HILAxis: "flap", RequireComp: true, LoadID: "load_flap_act"},
			{JointID: "flap_r", WidgetID: "flaps", DetentValues: []float64{0, 15, 30}, HILAxis: "flap", RequireComp: true, LoadID: "load_flap_act"},
			{JointID: "tvc_nozzle_l", WidgetID: "stick", UseAxisY: true, Scale: 15.0, HILAxis: "pitch", RequireComp: true},
			{JointID: "tvc_nozzle_r", WidgetID: "stick", UseAxisY: true, Scale: 15.0, HILAxis: "pitch", RequireComp: true},
			{JointID: "canopy", WidgetID: "canopy", Scale: 42.0, RequireComp: false, LoadID: "load_canopy"},
			{JointID: "gear_nose_retract", WidgetID: "gear", Scale: -90.0, Offset: 90.0, RequireComp: false, LoadID: "load_gear_act"},
			{JointID: "gear_main_l", WidgetID: "gear", Scale: -90.0, Offset: 90.0, RequireComp: false, LoadID: "load_gear_act"},
			{JointID: "gear_main_r", WidgetID: "gear", Scale: -90.0, Offset: 90.0, RequireComp: false, LoadID: "load_gear_act"},
		},
	}
}

// DefaultMarineVesselPlant constructs a complete 24 m twin-screw/azimuth coastal
// patrol vessel with 48V LiFePO4 battery bank, dual alternators, shore power,
// diesel fuel, seawater cooling, port/starboard ballast transfer tanks, bilge
// pump, hydraulic steering, twin marine diesels, and a marine kinematic rig.
func DefaultMarineVesselPlant() *VehiclePlant {
	deck := controls.DefaultMarineHelmDeck()
	deck.SetBusPower(false)

	pwr := powernet.NewPowerNetwork()
	mustAdd(pwr.AddBus(&powernet.Bus{ID: "bus_48v_main", Kind: powernet.Marine48V, NominalV: 48.0, UnderVoltageV: 40.0}))
	mustAdd(pwr.AddBus(&powernet.Bus{ID: "bus_nav", Kind: powernet.Marine48V, NominalV: 48.0, UnderVoltageV: 40.0}))

	mustAdd(pwr.AddContactor(&powernet.Contactor{ID: "con_master_48v", CommandedClosed: false, ResistanceOhm: 0.002}))
	mustAdd(pwr.AddContactor(&powernet.Contactor{ID: "con_nav_bus", FromBusID: "bus_48v_main", ToBusID: "bus_nav", CommandedClosed: false, ResistanceOhm: 0.002}))

	mustAdd(pwr.AddBattery(&powernet.Battery{
		ID: "batt_house_48v", BusID: "bus_48v_main", ContactorID: "con_master_48v",
		Chemistry: powernet.ChemLiFePO4, NominalV: 48.0, CapacityAh: 400.0, SoC: 0.85,
		RintOhm: 0.008, MaxContinuousC: 2.0, MaxBurstC: 4.0, AmbientTempC: 18.0,
	}))

	mustAdd(pwr.AddGenerator(&powernet.Generator{
		ID: "alt_port", BusID: "bus_48v_main", Kind: powernet.GenAlternator,
		RatedV: 51.2, MaxCurrentA: 160.0, MinRPM: 500.0, DroopOhm: 0.006, Online: false,
	}))
	mustAdd(pwr.AddGenerator(&powernet.Generator{
		ID: "alt_stbd", BusID: "bus_48v_main", Kind: powernet.GenAlternator,
		RatedV: 51.2, MaxCurrentA: 160.0, MinRPM: 500.0, DroopOhm: 0.006, Online: false,
	}))
	mustAdd(pwr.AddGenerator(&powernet.Generator{
		ID: "shore_power", BusID: "bus_48v_main", Kind: powernet.GenShorePower,
		RatedV: 51.0, MaxCurrentA: 100.0, MinRPM: 0.0, DroopOhm: 0.01, Online: false,
	}))

	breakers := []struct {
		id   string
		amps float64
	}{
		{"MASTER_48V", 300},
		{"NAV_COMP", 30},
		{"FUEL_PUMP", 25},
		{"SEAWATER_PUMP", 40},
		{"HYD_STEERING", 60},
		{"BALLAST_PUMP", 50},
		{"BILGE_PUMP", 30},
		{"STARTER_PORT", 180},
		{"STARTER_STBD", 180},
		{"AZIMUTH_SERVO", 80},
	}
	for _, b := range breakers {
		mustAdd(pwr.AddBreaker(&powernet.Breaker{ID: b.id, RatedAmps: b.amps}))
	}

	cables := []*powernet.Cable{
		{ID: "cable_batt_48v", AWG: "00", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{11.0, 0.0, -1.6}, {12.5, 0.0, -1.2}}},
		{ID: "cable_nav", AWG: "12", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{12.5, 0.0, -1.2}, {8.0, 0.0, 1.8}}},
		{ID: "cable_fuel_marine", AWG: "12", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{12.5, 0.0, -1.2}, {13.0, 0.0, -1.4}}},
		{ID: "cable_seawater", AWG: "10", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{12.5, 0.0, -1.2}, {13.5, 0.0, -2.0}}},
		{ID: "cable_hyd_helm", AWG: "8", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{12.5, 0.0, -1.2}, {17.0, 0.0, -1.4}}},
		{ID: "cable_ballast", AWG: "8", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{12.5, 0.0, -1.2}, {10.0, 0.0, -1.5}}},
		{ID: "cable_bilge", AWG: "12", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{12.5, 0.0, -1.2}, {14.0, 0.0, -2.2}}},
		{ID: "cable_starter_port", AWG: "2", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{12.5, 0.0, -1.2}, {15.0, -1.5, -1.6}}},
		{ID: "cable_starter_stbd", AWG: "2", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{12.5, 0.0, -1.2}, {15.0, 1.5, -1.6}}},
		{ID: "cable_azimuth", AWG: "6", Conductor: powernet.Copper, Insulation: powernet.XLPE, Waypoints: [][3]float64{{12.5, 0.0, -1.2}, {16.0, 0.0, -2.4}}},
	}
	for _, c := range cables {
		mustAdd(pwr.AddCable(c))
	}

	loads := []*powernet.Load{
		{ID: "load_nav_comp", BusID: "bus_nav", CableID: "cable_nav", BreakerID: "NAV_COMP", NominalWatts: 320, MinOperatingV: 36.0, Priority: powernet.PriorityEssential},
		{ID: "load_fuel_pump", BusID: "bus_48v_main", CableID: "cable_fuel_marine", BreakerID: "FUEL_PUMP", NominalWatts: 240, MinOperatingV: 36.0, Priority: powernet.PriorityEssential, Disabled: true},
		{ID: "load_seawater_pump", BusID: "bus_48v_main", CableID: "cable_seawater", BreakerID: "SEAWATER_PUMP", NominalWatts: 480, MinOperatingV: 36.0, Priority: powernet.PriorityEssential, Disabled: true},
		{ID: "load_hyd_helm", BusID: "bus_48v_main", CableID: "cable_hyd_helm", BreakerID: "HYD_STEERING", NominalWatts: 750, MinOperatingV: 36.0, Priority: powernet.PriorityEssential, Disabled: true},
		{ID: "load_ballast_p2s", BusID: "bus_48v_main", CableID: "cable_ballast", BreakerID: "BALLAST_PUMP", NominalWatts: 650, MinOperatingV: 36.0, Priority: powernet.PrioritySheddable, Disabled: true},
		{ID: "load_ballast_s2p", BusID: "bus_48v_main", CableID: "cable_ballast", BreakerID: "BALLAST_PUMP", NominalWatts: 650, MinOperatingV: 36.0, Priority: powernet.PrioritySheddable, Disabled: true},
		{ID: "load_bilge_pump", BusID: "bus_48v_main", CableID: "cable_bilge", BreakerID: "BILGE_PUMP", NominalWatts: 280, MinOperatingV: 36.0, Priority: powernet.PriorityEssential, Disabled: true},
		{ID: "load_starter_port", BusID: "bus_48v_main", CableID: "cable_starter_port", BreakerID: "STARTER_PORT", NominalWatts: 2200, MinOperatingV: 32.0, Priority: powernet.PrioritySheddable, Disabled: true},
		{ID: "load_starter_stbd", BusID: "bus_48v_main", CableID: "cable_starter_stbd", BreakerID: "STARTER_STBD", NominalWatts: 2200, MinOperatingV: 32.0, Priority: powernet.PrioritySheddable, Disabled: true},
		{ID: "load_azimuth_servo", BusID: "bus_48v_main", CableID: "cable_azimuth", BreakerID: "AZIMUTH_SERVO", NominalWatts: 420, MinOperatingV: 36.0, Priority: powernet.PriorityEssential},
	}
	for _, l := range loads {
		mustAdd(pwr.AddLoad(l))
	}

	// Fluid network: Diesel fuel, Seawater cooling, Port/Stbd Ballast, Bilge, Hydraulic steering.
	fld := fluidnet.NewFluidNetwork(fluidnet.Diesel)
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_diesel_port", Fluid: fluidnet.Diesel, CapacityLiters: 3500, LevelLiters: 2800, PositionM: [3]float64{12.0, -1.8, -1.2}, Vented: true}))
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_diesel_stbd", Fluid: fluidnet.Diesel, CapacityLiters: 3500, LevelLiters: 2800, PositionM: [3]float64{12.0, 1.8, -1.2}, Vented: true}))
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_seawater_chest", Fluid: fluidnet.Seawater, CapacityLiters: 5000, LevelLiters: 4500, PositionM: [3]float64{13.5, 0.0, -2.0}, Vented: true}))
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_ballast_port", Fluid: fluidnet.FreshwaterBallast, CapacityLiters: 4000, LevelLiters: 2000, PositionM: [3]float64{10.0, -2.4, -1.5}, Vented: true}))
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_ballast_stbd", Fluid: fluidnet.FreshwaterBallast, CapacityLiters: 4000, LevelLiters: 2000, PositionM: [3]float64{10.0, 2.4, -1.5}, Vented: true}))
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_hyd_helm", Fluid: fluidnet.HydraulicMIL5606, CapacityLiters: 60, LevelLiters: 55, PositionM: [3]float64{17.0, 0.0, -1.4}, Vented: true}))
	mustAdd(fld.AddTank(&fluidnet.Tank{ID: "tank_bilge", Fluid: fluidnet.Seawater, CapacityLiters: 500, LevelLiters: 120, PositionM: [3]float64{14.0, 0.0, -2.2}, Vented: true}))

	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_diesel_port", SourceTankID: "tank_diesel_port", OutletNode: "diesel_pump_port_out", MaxHeadBar: 4.0, MaxFlowLPM: 45, NominalPowerW: 120, NominalVoltageV: 48}))
	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_diesel_stbd", SourceTankID: "tank_diesel_stbd", OutletNode: "diesel_pump_stbd_out", MaxHeadBar: 4.0, MaxFlowLPM: 45, NominalPowerW: 120, NominalVoltageV: 48}))
	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_seawater", SourceTankID: "tank_seawater_chest", OutletNode: "seawater_manifold", MaxHeadBar: 3.2, MaxFlowLPM: 180, NominalPowerW: 480, NominalVoltageV: 48}))
	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_hyd_helm", SourceTankID: "tank_hyd_helm", OutletNode: "hyd_helm_out", MaxHeadBar: 160.0, MaxFlowLPM: 45, NominalPowerW: 750, NominalVoltageV: 48}))
	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_ballast_p2s", SourceTankID: "tank_ballast_port", OutletNode: "tank_ballast_stbd", MaxHeadBar: 3.5, MaxFlowLPM: 600, NominalPowerW: 650, NominalVoltageV: 48}))
	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_ballast_s2p", SourceTankID: "tank_ballast_stbd", OutletNode: "tank_ballast_port", MaxHeadBar: 3.5, MaxFlowLPM: 600, NominalPowerW: 650, NominalVoltageV: 48}))
	mustAdd(fld.AddPump(&fluidnet.Pump{ID: "pump_bilge", SourceTankID: "tank_bilge", OutletNode: "bilge_overboard", MaxHeadBar: 2.0, MaxFlowLPM: 90, NominalPowerW: 280, NominalVoltageV: 48}))

	mustAdd(fld.AddPipe(&fluidnet.Pipe{ID: "pipe_diesel_port", FromNode: "diesel_pump_port_out", ToNode: "diesel_eng_port", InnerDiamMM: 20.0, LengthM: 3.5, RoughnessMM: 0.02, WallMaterial: "316L-SS", MaxPressureBar: 12.0}))
	mustAdd(fld.AddPipe(&fluidnet.Pipe{ID: "pipe_diesel_stbd", FromNode: "diesel_pump_stbd_out", ToNode: "diesel_eng_stbd", InnerDiamMM: 20.0, LengthM: 3.5, RoughnessMM: 0.02, WallMaterial: "316L-SS", MaxPressureBar: 12.0}))
	mustAdd(fld.AddPipe(&fluidnet.Pipe{ID: "pipe_seawater_port", FromNode: "seawater_manifold", ToNode: "cool_eng_port", InnerDiamMM: 38.0, LengthM: 2.8, RoughnessMM: 0.04, WallMaterial: "CuNi-90/10", MaxPressureBar: 10.0}))
	mustAdd(fld.AddPipe(&fluidnet.Pipe{ID: "pipe_seawater_stbd", FromNode: "seawater_manifold", ToNode: "cool_eng_stbd", InnerDiamMM: 38.0, LengthM: 2.8, RoughnessMM: 0.04, WallMaterial: "CuNi-90/10", MaxPressureBar: 10.0}))
	mustAdd(fld.AddPipe(&fluidnet.Pipe{ID: "pipe_hyd_helm", FromNode: "hyd_helm_out", ToNode: "hyd_helm_manifold", InnerDiamMM: 18.0, LengthM: 3.0, RoughnessMM: 0.015, WallMaterial: "316L-SS", MaxPressureBar: 220.0}))

	mustAdd(fld.AddConsumer(&fluidnet.Consumer{ID: "cons_diesel_port", InletNode: "diesel_eng_port", MinPressureBar: 1.0}))
	mustAdd(fld.AddConsumer(&fluidnet.Consumer{ID: "cons_diesel_stbd", InletNode: "diesel_eng_stbd", MinPressureBar: 1.0}))
	mustAdd(fld.AddConsumer(&fluidnet.Consumer{ID: "cons_seawater_port", InletNode: "cool_eng_port", MinPressureBar: 0.8}))
	mustAdd(fld.AddConsumer(&fluidnet.Consumer{ID: "cons_seawater_stbd", InletNode: "cool_eng_stbd", MinPressureBar: 0.8}))
	mustAdd(fld.AddConsumer(&fluidnet.Consumer{ID: "cons_hyd_helm", InletNode: "hyd_helm_manifold", MinPressureBar: 100.0}))

	engines := []*EngineUnit{
		{
			ID: "diesel_port", Name: "Port Marine Diesel", Kind: EngineMarineDiesel,
			FuelConsumerID: "cons_diesel_port", CoolantConsumerID: "cons_seawater_port",
			GeneratorID: "alt_port", ShaftJointID: "propeller_port",
			StartBreakerID: "STARTER_PORT", StarterLoadID: "load_starter_port",
			StartWidgetID: "eng_start", ThrottleWidgetID: "throttle", Bidirectional: true,
			MaxThrustN: 45000, MaxPowerKW: 650, MaxRPM: 1800, IdleRPM: 600, LightOffRPM: 240,
			MaxFuelFlowLPM: 12.0, SpoolRatePerSec: 0.50, EGT_C: 18.0,
		},
		{
			ID: "diesel_stbd", Name: "Starboard Marine Diesel", Kind: EngineMarineDiesel,
			FuelConsumerID: "cons_diesel_stbd", CoolantConsumerID: "cons_seawater_stbd",
			GeneratorID: "alt_stbd", ShaftJointID: "propeller_stbd",
			StartBreakerID: "STARTER_STBD", StarterLoadID: "load_starter_stbd",
			StartWidgetID: "eng_start", ThrottleWidgetID: "throttle", Bidirectional: true,
			MaxThrustN: 45000, MaxPowerKW: 650, MaxRPM: 1800, IdleRPM: 600, LightOffRPM: 240,
			MaxFuelFlowLPM: 12.0, SpoolRatePerSec: 0.50, EGT_C: 18.0,
		},
	}

	return &VehiclePlant{
		Name:             "24m Twin-Screw Coastal Patrol Vessel",
		Deck:             deck,
		Power:            pwr,
		Fluid:            fld,
		Rig:              kinematics.DefaultMarineKinematicRig(),
		Engines:          engines,
		ComputerLoadID:   "load_nav_comp",
		MainBusID:        "bus_48v_main",
		HydPumpID:        "pump_hyd_helm",
		HydManifoldNode:  "hyd_helm_manifold",
		HydConsumerID:    "cons_hyd_helm",
		FuelPumpIDs:      []string{"pump_diesel_port", "pump_diesel_stbd"},
		FuelTankIDs:      []string{"tank_diesel_port", "tank_diesel_stbd"},
		ElectricActBusID: "bus_48v_main",
		SourceCables: map[string]string{
			"con_master_48v": "cable_batt_48v",
		},
		ContactorBindings: []ContactorBinding{
			{WidgetID: "master_48v", ContactorID: "con_master_48v", BreakerID: "MASTER_48V"},
			{WidgetID: "nav_bus", ContactorID: "con_nav_bus"},
		},
		PumpBindings: []PumpBinding{
			{WidgetID: "fuel_pump", LoadID: "load_fuel_pump", PumpID: "pump_diesel_port"},
			{WidgetID: "fuel_pump", LoadID: "load_fuel_pump", PumpID: "pump_diesel_stbd"},
			{WidgetID: "master_48v", LoadID: "load_seawater_pump", PumpID: "pump_seawater"},
			{WidgetID: "master_48v", LoadID: "load_hyd_helm", PumpID: "pump_hyd_helm"},
			{WidgetID: "bilge_pump", LoadID: "load_bilge_pump", PumpID: "pump_bilge"},
			{WidgetID: "ballast_trim", LoadID: "load_ballast_p2s", PumpID: "pump_ballast_p2s", AnalogMinActive: 0.05},
			{WidgetID: "ballast_trim", LoadID: "load_ballast_s2p", PumpID: "pump_ballast_s2p", AnalogMaxActive: -0.05},
		},
		ActuatorBindings: []ActuatorBinding{
			{JointID: "rudder_main", WidgetID: "helm_wheel", Scale: 35.0, HILAxis: "yaw", RequireComp: true},
			{JointID: "azimuth_pod_yaw", WidgetID: "helm_wheel", Scale: 90.0, HILAxis: "yaw", RequireComp: true, LoadID: "load_azimuth_servo"},
			{JointID: "azimuth_prop_spin", WidgetID: "bow_thruster", Scale: 1800.0, RequireComp: true, LoadID: "load_azimuth_servo"},
			{JointID: "stabilizer_fin_port", WidgetID: "rudder_trim_tabs", UseAxisY: true, Scale: 20.0, HILAxis: "pitch", RequireComp: true},
			{JointID: "stabilizer_fin_stbd", WidgetID: "rudder_trim_tabs", UseAxisY: true, Scale: 20.0, HILAxis: "pitch", RequireComp: true},
		},
	}
}

func mustAdd(err error) {
	if err != nil {
		panic(fmt.Sprintf("vehiclesim: invalid preset configuration: %v", err))
	}
}
