package mechatronics

import (
	"math"
	"sort"
	"strings"
)

// OpenPartCategory classifies standardized open-data mechanical, fluid,
// hydraulic, thermal, bearing, connector, and sensor components.
type OpenPartCategory string

const (
	CatPump      OpenPartCategory = "pump"
	CatPipe      OpenPartCategory = "pipe"
	CatValve     OpenPartCategory = "valve"
	CatThermal   OpenPartCategory = "thermal"
	CatBearing   OpenPartCategory = "bearing"
	CatConnector OpenPartCategory = "connector"
	CatSensor    OpenPartCategory = "sensor"
)

// GeometryArchetype selects the procedural 3D CAD solid generator for a part.
type GeometryArchetype string

const (
	ArchCentrifugalPump GeometryArchetype = "centrifugal_pump"
	ArchPistonPump      GeometryArchetype = "axial_piston_pump"
	ArchPipeStraight    GeometryArchetype = "pipe_straight_an"
	ArchPipeElbow90     GeometryArchetype = "pipe_elbow_90"
	ArchPipeBend45      GeometryArchetype = "pipe_bend_45"
	ArchFlexHose        GeometryArchetype = "braided_flex_hose"
	ArchManifoldTee     GeometryArchetype = "manifold_tee"
	ArchManifoldBlock   GeometryArchetype = "manifold_block"
	ArchSolenoidValve   GeometryArchetype = "solenoid_valve"
	ArchCheckValve      GeometryArchetype = "inline_check_valve"
	ArchBallValve       GeometryArchetype = "rotary_ball_valve"
	ArchHeatExchanger   GeometryArchetype = "plate_fin_hx"
	ArchAccumulator     GeometryArchetype = "pressure_accumulator"
	ArchInlineFilter    GeometryArchetype = "spin_on_filter"
	ArchBallBearing     GeometryArchetype = "ball_bearing"
	ArchShaftCoupling   GeometryArchetype = "shaft_coupling"
	ArchMilConnector    GeometryArchetype = "mil38999_connector"
	ArchPowerBusbar     GeometryArchetype = "power_busbar"
	ArchAirDataProbe    GeometryArchetype = "pitot_aoa_probe"
	ArchSensorModule    GeometryArchetype = "sensor_puck_lidar"
)

// OpenPartSpec captures standardized open-data engineering specs for a reusable
// mechanical, fluid, thermal, or electrical component across all Nullpunkt apps.
type OpenPartSpec struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Category     OpenPartCategory  `json:"category"`
	Archetype    GeometryArchetype `json:"archetype"`
	StandardRef  string            `json:"standard_ref"` // e.g. "SAE AS5202", "SAE J514 AN-8", "ISO 15 / DIN 625", "MIL-DTL-38999"
	LengthM      float64           `json:"length_m"`
	WidthM       float64           `json:"width_m"`
	HeightM      float64           `json:"height_m"`
	InnerDiaMM   float64           `json:"inner_dia_mm,omitempty"`
	OuterDiaMM   float64           `json:"outer_dia_mm,omitempty"`
	PortSpec     string            `json:"port_spec,omitempty"` // e.g. "AN-6", "AN-8", "AN-12", "DN25"
	PressureBar  float64           `json:"pressure_bar,omitempty"`
	FlowLPM      float64           `json:"flow_lpm,omitempty"`
	PowerW       float64           `json:"power_w,omitempty"`
	MassKg       float64           `json:"mass_kg"`
	MaterialID   string            `json:"material_id"`
	Notes        string            `json:"notes,omitempty"`
}

var openPartsCatalog = []OpenPartSpec{
	// --- PUMPS (6) ---
	{
		ID: "pump_fuel_centrifugal_28v", Name: "28V DC Centrifugal Jet-Fuel Boost Pump (AN-8)",
		Category: CatPump, Archetype: ArchCentrifugalPump, StandardRef: "SAE AS5202 / MIL-P-5238",
		LengthM: 0.21, WidthM: 0.13, HeightM: 0.14, OuterDiaMM: 112, PortSpec: "AN-8",
		PressureBar: 4.5, FlowLPM: 38.0, PowerW: 420, MassKg: 2.35, MaterialID: "al_7075_t6",
		Notes: "Brushless wet-rotor centrifugal fuel boost pump with volute scroll, AS5202 AN-8 flanged ports, and 4x M5 base mounts.",
	},
	{
		ID: "pump_hyd_axial_piston_5000psi", Name: "5,000 PSI Variable-Displacement Axial-Piston Hydraulic Pump",
		Category: CatPump, Archetype: ArchPistonPump, StandardRef: "SAE AS5202 / MIL-P-19692",
		LengthM: 0.24, WidthM: 0.15, HeightM: 0.15, OuterDiaMM: 138, PortSpec: "AN-10",
		PressureBar: 345.0, FlowLPM: 45.0, PowerW: 26000, MassKg: 7.40, MaterialID: "ti_6al_4v",
		Notes: "Engine-gearbox spline-driven 9-piston swashplate hydraulic pump with Ti housing and AN-10 case drain & pressure ports.",
	},
	{
		ID: "pump_oil_gear_scavenge", Name: "Gerotor Dry-Sump Engine Oil Scavenge & Lube Pump",
		Category: CatPump, Archetype: ArchCentrifugalPump, StandardRef: "SAE J514 / AN-8",
		LengthM: 0.16, WidthM: 0.11, HeightM: 0.11, OuterDiaMM: 94, PortSpec: "AN-8",
		PressureBar: 12.0, FlowLPM: 28.0, PowerW: 650, MassKg: 1.85, MaterialID: "al_7075_t6",
		Notes: "Positive-displacement dual-stage gerotor lubrication & scavenge pump for turbine and piston powerplants.",
	},
	{
		ID: "pump_coolant_pao_micro", Name: "Brushless PAO / Glycol Avionics Liquid Coolant Pump (AN-6)",
		Category: CatPump, Archetype: ArchCentrifugalPump, StandardRef: "SAE AS5202 AN-6",
		LengthM: 0.13, WidthM: 0.085, HeightM: 0.09, OuterDiaMM: 74, PortSpec: "AN-6",
		PressureBar: 3.2, FlowLPM: 14.0, PowerW: 95, MassKg: 0.68, MaterialID: "al_7075_t6",
		Notes: "Hermetically sealed magnetic-drive 28V coolant circulation pump for liquid-cooled avionics, radars, and battery packs.",
	},
	{
		ID: "pump_uav_efi_fuel_highp", Name: "UAV High-Pressure EFI Brushless Fuel Pump (6 bar, AN-4)",
		Category: CatPump, Archetype: ArchPistonPump, StandardRef: "SAE J514 AN-4",
		LengthM: 0.12, WidthM: 0.048, HeightM: 0.048, OuterDiaMM: 44, PortSpec: "AN-4",
		PressureBar: 6.0, FlowLPM: 3.2, PowerW: 48, MassKg: 0.24, MaterialID: "a2_70_ss",
		Notes: "Compact inline roller-cell EFI fuel pump for heavy-fuel and gasoline UAV engines.",
	},
	{
		ID: "pump_cryo_turbopump_compact", Name: "Compact High-Speed Radial Impeller Cryo/Propellant Turbopump",
		Category: CatPump, Archetype: ArchCentrifugalPump, StandardRef: "ISO 2858 / AS5202",
		LengthM: 0.34, WidthM: 0.22, HeightM: 0.23, OuterDiaMM: 210, PortSpec: "AN-16",
		PressureBar: 110.0, FlowLPM: 180.0, PowerW: 42000, MassKg: 9.80, MaterialID: "ti_6al_4v",
		Notes: "Inducer + radial centrifugal impeller propellant feed pump with Inconel/Ti volute casing and AN-16 flanged ports.",
	},

	// --- PIPES, HOSES, ELBOWS & MANIFOLDS (9) ---
	{
		ID: "pipe_ti_straight_an6", Name: "Seamless Ti-6Al-4V Rigid Hydraulic Tube (AN-6, 0.5m)",
		Category: CatPipe, Archetype: ArchPipeStraight, StandardRef: "SAE J514 / AMS 4944 AN-6",
		LengthM: 0.50, WidthM: 0.024, HeightM: 0.024, InnerDiaMM: 7.75, OuterDiaMM: 9.525, PortSpec: "AN-6",
		PressureBar: 345.0, FlowLPM: 22.0, MassKg: 0.14, MaterialID: "ti_6al_4v",
		Notes: "3/8 inch OD 37-degree flared seamless titanium aerospace hydraulic/fuel tube with hex B-nuts.",
	},
	{
		ID: "pipe_ti_straight_an8", Name: "Seamless Ti-6Al-4V Rigid Fuel/Hyd Tube (AN-8, 0.8m)",
		Category: CatPipe, Archetype: ArchPipeStraight, StandardRef: "SAE J514 / AMS 4944 AN-8",
		LengthM: 0.80, WidthM: 0.030, HeightM: 0.030, InnerDiaMM: 10.9, OuterDiaMM: 12.7, PortSpec: "AN-8",
		PressureBar: 345.0, FlowLPM: 42.0, MassKg: 0.29, MaterialID: "ti_6al_4v",
		Notes: "1/2 inch OD high-pressure seamless titanium tube with AN-8 37-degree flare collars.",
	},
	{
		ID: "pipe_al_straight_an12", Name: "6061-T6 Seamless Fuel Transfer Line (AN-12, 1.0m)",
		Category: CatPipe, Archetype: ArchPipeStraight, StandardRef: "SAE J514 AN-12",
		LengthM: 1.00, WidthM: 0.038, HeightM: 0.038, InnerDiaMM: 16.5, OuterDiaMM: 19.05, PortSpec: "AN-12",
		PressureBar: 68.0, FlowLPM: 95.0, MassKg: 0.36, MaterialID: "al_7075_t6",
		Notes: "3/4 inch OD lightweight aluminum main fuel transfer pipe with anodized AN-12 flare fittings.",
	},
	{
		ID: "pipe_elbow_90_an6", Name: "90-Degree Swept Hydraulic Pipe Elbow (AN-6, SAE J514)",
		Category: CatPipe, Archetype: ArchPipeElbow90, StandardRef: "SAE J514 / AS4841 AN-6",
		LengthM: 0.085, WidthM: 0.085, HeightM: 0.026, InnerDiaMM: 7.75, OuterDiaMM: 9.525, PortSpec: "AN-6",
		PressureBar: 345.0, FlowLPM: 20.0, MassKg: 0.065, MaterialID: "ti_6al_4v",
		Notes: "Mandrel-bent 90-degree swept elbow with hex swivel flare nuts at both ends.",
	},
	{
		ID: "pipe_elbow_90_an8", Name: "90-Degree Swept Fuel/Hyd Pipe Elbow (AN-8, SAE J514)",
		Category: CatPipe, Archetype: ArchPipeElbow90, StandardRef: "SAE J514 / AS4841 AN-8",
		LengthM: 0.11, WidthM: 0.11, HeightM: 0.032, InnerDiaMM: 10.9, OuterDiaMM: 12.7, PortSpec: "AN-8",
		PressureBar: 345.0, FlowLPM: 40.0, MassKg: 0.11, MaterialID: "ti_6al_4v",
		Notes: "Low-loss mandrel-bent 90-degree AN-8 elbow for tight bay routing.",
	},
	{
		ID: "pipe_bend_45_an8", Name: "45-Degree Swept Aerospace Tube Bend (AN-8)",
		Category: CatPipe, Archetype: ArchPipeBend45, StandardRef: "SAE J514 AN-8",
		LengthM: 0.12, WidthM: 0.065, HeightM: 0.030, InnerDiaMM: 10.9, OuterDiaMM: 12.7, PortSpec: "AN-8",
		PressureBar: 345.0, FlowLPM: 42.0, MassKg: 0.095, MaterialID: "ti_6al_4v",
		Notes: "45-degree swept transition fitting reducing minor pressure loss at bulkheads.",
	},
	{
		ID: "hose_ptfe_braided_an8", Name: "PTFE Stainless-Braided Flexible Hose Assembly (AN-8, 0.6m)",
		Category: CatPipe, Archetype: ArchFlexHose, StandardRef: "SAE AS1339 / AN-8",
		LengthM: 0.60, WidthM: 0.032, HeightM: 0.032, InnerDiaMM: 10.3, OuterDiaMM: 14.5, PortSpec: "AN-8",
		PressureBar: 207.0, FlowLPM: 38.0, MassKg: 0.34, MaterialID: "a2_70_ss",
		Notes: "Vibration-isolating stainless-steel overbraided PTFE hose with crimped AN-8 swivel ends.",
	},
	{
		ID: "manifold_tee_an8", Name: "Machined 3-Way Hydraulic/Fuel Tee Fitting (AN-8)",
		Category: CatPipe, Archetype: ArchManifoldTee, StandardRef: "SAE AS5202 / AN824-8",
		LengthM: 0.075, WidthM: 0.055, HeightM: 0.032, InnerDiaMM: 10.0, OuterDiaMM: 12.7, PortSpec: "AN-8",
		PressureBar: 345.0, FlowLPM: 45.0, MassKg: 0.09, MaterialID: "ti_6al_4v",
		Notes: "Forged titanium 3-port equal tee union with 37-degree flare cones.",
	},
	{
		ID: "manifold_block_6port_iso4401", Name: "6-Port CNC Hydraulic Distribution Manifold Block (ISO 4401)",
		Category: CatPipe, Archetype: ArchManifoldBlock, StandardRef: "ISO 4401 / SAE AS5202",
		LengthM: 0.16, WidthM: 0.095, HeightM: 0.075, PortSpec: "AN-6 / AN-8",
		PressureBar: 345.0, FlowLPM: 65.0, MassKg: 1.45, MaterialID: "al_7075_t6",
		Notes: "Billet 7075-T6 hydraulic manifold with 1x AN-8 supply, 1x AN-8 return, and 4x AN-6 actuator branch ports.",
	},

	// --- VALVES (5) ---
	{
		ID: "valve_solenoid_shutoff_28v", Name: "28V DC High-Pressure Solenoid Shutoff Valve (AN-8)",
		Category: CatValve, Archetype: ArchSolenoidValve, StandardRef: "SAE AS5202 / MIL-V-8610",
		LengthM: 0.115, WidthM: 0.068, HeightM: 0.115, PortSpec: "AN-8",
		PressureBar: 345.0, FlowLPM: 36.0, PowerW: 18, MassKg: 0.54, MaterialID: "a2_70_ss",
		Notes: "Normally-closed explosion-proof fuel/hydraulic firewall shutoff solenoid with 28V coil.",
	},
	{
		ID: "valve_check_inline_an8", Name: "Inline Spring-Loaded Poppet Check Valve (AN-8)",
		Category: CatValve, Archetype: ArchCheckValve, StandardRef: "SAE AS5202 / MS28890",
		LengthM: 0.078, WidthM: 0.032, HeightM: 0.032, InnerDiaMM: 10.5, OuterDiaMM: 28.0, PortSpec: "AN-8",
		PressureBar: 345.0, FlowLPM: 40.0, MassKg: 0.085, MaterialID: "a2_70_ss",
		Notes: "Zero-backflow 0.35 bar cracking-pressure inline check valve with hexagonal wrench body.",
	},
	{
		ID: "valve_relief_5000psi", Name: "5,000 PSI Adjustable Hydraulic Pressure Relief Valve (AN-6)",
		Category: CatValve, Archetype: ArchSolenoidValve, StandardRef: "SAE AS5202 / MIL-V-8813",
		LengthM: 0.105, WidthM: 0.052, HeightM: 0.095, PortSpec: "AN-6",
		PressureBar: 360.0, FlowLPM: 30.0, MassKg: 0.42, MaterialID: "ti_6al_4v",
		Notes: "Pilot-operated overpressure relief valve protecting hydraulic loops against 9G actuator spikes.",
	},
	{
		ID: "valve_ball_3way_fuel", Name: "Motorized 3-Way Fuel Crossfeed Ball Valve (AN-10)",
		Category: CatValve, Archetype: ArchBallValve, StandardRef: "SAE AS5202 AN-10",
		LengthM: 0.135, WidthM: 0.095, HeightM: 0.125, PortSpec: "AN-10",
		PressureBar: 45.0, FlowLPM: 85.0, PowerW: 24, MassKg: 0.88, MaterialID: "al_7075_t6",
		Notes: "28V rotary servo-actuated 3-way tank-transfer & crossfeed ball valve with position feedback.",
	},
	{
		ID: "valve_butterfly_bleed_dn50", Name: "Pneumatic/Servo High-Temp Bleed-Air Butterfly Valve (DN50)",
		Category: CatValve, Archetype: ArchBallValve, StandardRef: "SAE AS1895 / DN50",
		LengthM: 0.11, WidthM: 0.12, HeightM: 0.16, InnerDiaMM: 50.0, OuterDiaMM: 76.0, PortSpec: "DN50",
		PressureBar: 24.0, FlowLPM: 600.0, PowerW: 35, MassKg: 1.35, MaterialID: "ti_6al_4v",
		Notes: "Inconel/Ti wafer butterfly regulator valve for ECS and wing anti-ice bleed-air modulation.",
	},

	// --- THERMAL, FILTRATION & ACCUMULATORS (5) ---
	{
		ID: "hx_plate_fin_pao_cooler", Name: "Brazed Aluminum Plate-Fin PAO Avionics Heat Exchanger",
		Category: CatThermal, Archetype: ArchHeatExchanger, StandardRef: "SAE AS5202 / ARP147",
		LengthM: 0.34, WidthM: 0.24, HeightM: 0.095, PortSpec: "AN-8",
		PressureBar: 18.0, FlowLPM: 32.0, PowerW: 12000, MassKg: 3.10, MaterialID: "al_7075_t6",
		Notes: "12 kW compact crossflow vacuum-brazed aluminum heat exchanger with AN-8 collector headers.",
	},
	{
		ID: "hx_compact_uav_radiator", Name: "Compact Liquid-Cooling Radiator Core + Shroud (AN-6)",
		Category: CatThermal, Archetype: ArchHeatExchanger, StandardRef: "SAE J514 AN-6",
		LengthM: 0.18, WidthM: 0.14, HeightM: 0.048, PortSpec: "AN-6",
		PressureBar: 8.0, FlowLPM: 12.0, PowerW: 3200, MassKg: 0.72, MaterialID: "al_7075_t6",
		Notes: "3.2 kW louvered-fin radiator for UAV hybrid generator, ESC, or avionics cooling loops.",
	},
	{
		ID: "accumulator_hyd_5000psi_2l", Name: "2.0L Titanium-Lined 5,000 PSI Hydraulic Accumulator",
		Category: CatThermal, Archetype: ArchAccumulator, StandardRef: "MIL-A-8897 / AS5202",
		LengthM: 0.38, WidthM: 0.125, HeightM: 0.125, OuterDiaMM: 122, PortSpec: "AN-8",
		PressureBar: 345.0, MassKg: 2.85, MaterialID: "ti_6al_4v",
		Notes: "Carbon-overwrapped Ti-6Al-4V nitrogen-precharged piston accumulator damping hydraulic pressure transients.",
	},
	{
		ID: "pressure_vessel_n2_obogs", Name: "3.5L Composite 300-Bar High-Pressure Gas Vessel",
		Category: CatThermal, Archetype: ArchAccumulator, StandardRef: "ISO 11119-3 / DOT-CFFC",
		LengthM: 0.44, WidthM: 0.145, HeightM: 0.145, OuterDiaMM: 142, PortSpec: "AN-6",
		PressureBar: 300.0, MassKg: 2.15, MaterialID: "cfrp_im7",
		Notes: "Type-IV composite high-pressure N2/O2/pneumatic storage bottle with dual Ti boss mounts.",
	},
	{
		ID: "filter_inline_3micron_an8", Name: "3-Micron High-Pressure Aerospace Hydraulic/Fuel Filter (AN-8)",
		Category: CatThermal, Archetype: ArchInlineFilter, StandardRef: "SAE AS5202 / ISO 16889",
		LengthM: 0.165, WidthM: 0.072, HeightM: 0.072, OuterDiaMM: 68, PortSpec: "AN-8",
		PressureBar: 345.0, FlowLPM: 45.0, MassKg: 0.64, MaterialID: "al_7075_t6",
		Notes: "Pleated stainless-mesh 3-micron absolute spin-on filter with differential-pressure bypass indicator.",
	},

	// --- BEARINGS & DRIVETRAIN COUPLINGS (5) ---
	{
		ID: "bearing_iso_608_2rs", Name: "ISO 608-2RS Sealed Deep-Groove Ball Bearing (8x22x7 mm)",
		Category: CatBearing, Archetype: ArchBallBearing, StandardRef: "ISO 15 / DIN 625-1 608",
		LengthM: 0.022, WidthM: 0.022, HeightM: 0.007, InnerDiaMM: 8.0, OuterDiaMM: 22.0,
		MassKg: 0.012, MaterialID: "steel_12_9",
		Notes: "Standard miniature 8mm bore sealed bearing for UAV gimbals, pushrod bellcranks, and micro-motors.",
	},
	{
		ID: "bearing_iso_6204_2rs", Name: "ISO 6204-2RS Deep-Groove Shaft Bearing (20x47x14 mm)",
		Category: CatBearing, Archetype: ArchBallBearing, StandardRef: "ISO 15 / DIN 625-1 6204",
		LengthM: 0.047, WidthM: 0.047, HeightM: 0.014, InnerDiaMM: 20.0, OuterDiaMM: 47.0,
		MassKg: 0.106, MaterialID: "steel_12_9",
		Notes: "Medium-duty 20mm bore radial ball bearing for landing gear axles and prop drive shafts.",
	},
	{
		ID: "bearing_iso_7206_angular", Name: "ISO 7206-BECBM 40° Angular-Contact Thrust Bearing (30x62x16 mm)",
		Category: CatBearing, Archetype: ArchBallBearing, StandardRef: "ISO 15 / DIN 628 7206",
		LengthM: 0.062, WidthM: 0.062, HeightM: 0.016, InnerDiaMM: 30.0, OuterDiaMM: 62.0,
		MassKg: 0.20, MaterialID: "steel_12_9",
		Notes: "High axial thrust angular-contact bearing for electric prop shafts, tilt-rotor hubs, and control hinges.",
	},
	{
		ID: "coupling_shaft_bellows_20mm", Name: "Zero-Backlash Stainless Bellows Shaft Coupling (20 mm Bore)",
		Category: CatBearing, Archetype: ArchShaftCoupling, StandardRef: "DIN 740 / ISO 14691",
		LengthM: 0.072, WidthM: 0.048, HeightM: 0.048, InnerDiaMM: 20.0, OuterDiaMM: 48.0,
		MassKg: 0.22, MaterialID: "a2_70_ss",
		Notes: "High-torsional-stiffness clamped bellows coupling accommodating angular/parallel shaft misalignment.",
	},
	{
		ID: "gearbox_planetary_5to1", Name: "Inline 5:1 Aerospace Planetary Reduction Gearbox (60 Nm)",
		Category: CatBearing, Archetype: ArchShaftCoupling, StandardRef: "ISO 9409-1",
		LengthM: 0.105, WidthM: 0.086, HeightM: 0.086, OuterDiaMM: 86.0,
		MassKg: 1.42, MaterialID: "steel_12_9",
		Notes: "Low-backlash (<5 arcmin) helical planetary reducer for heavy control-surface actuators and rotor drives.",
	},

	// --- CONNECTORS & POWER DISTRIBUTION (4) ---
	{
		ID: "conn_mil38999_s3_19pin", Name: "MIL-DTL-38999 Series III Circular Bulkhead Connector (Shell 15, 19-Pin)",
		Category: CatConnector, Archetype: ArchMilConnector, StandardRef: "MIL-DTL-38999 Series III",
		LengthM: 0.052, WidthM: 0.036, HeightM: 0.036, OuterDiaMM: 32.0,
		PowerW: 250, MassKg: 0.068, MaterialID: "al_7075_t6",
		Notes: "IP68 EMI-shielded tri-start threaded circular avionics/DroneCAN bulkhead receptacle with 4-bolt square flange.",
	},
	{
		ID: "conn_mil38999_s3_37pin", Name: "MIL-DTL-38999 Series III High-Density Connector (Shell 21, 37-Pin)",
		Category: CatConnector, Archetype: ArchMilConnector, StandardRef: "MIL-DTL-38999 Series III",
		LengthM: 0.058, WidthM: 0.046, HeightM: 0.046, OuterDiaMM: 41.0,
		PowerW: 600, MassKg: 0.115, MaterialID: "al_7075_t6",
		Notes: "Scoop-proof 37-pin firewall/wing-root disconnect for redundant flight control & telemetry harnesses.",
	},
	{
		ID: "pdu_busbar_270vdc_6ch", Name: "270VDC / 28VDC Smart Solid-State Power Distribution Busbar",
		Category: CatConnector, Archetype: ArchPowerBusbar, StandardRef: "MIL-STD-704F",
		LengthM: 0.18, WidthM: 0.11, HeightM: 0.042,
		PowerW: 15000, MassKg: 0.86, MaterialID: "al_7075_t6",
		Notes: "6-channel solid-state circuit breaker (SSPC) busbar with live CAN-FD current/voltage telemetry.",
	},
	{
		ID: "hub_dronecan_4port_iso", Name: "Isolated 4-Port DroneCAN / CAN-FD Distribution Hub",
		Category: CatConnector, Archetype: ArchPowerBusbar, StandardRef: "DroneCAN / ISO 11898-2",
		LengthM: 0.068, WidthM: 0.048, HeightM: 0.018,
		PowerW: 5, MassKg: 0.045, MaterialID: "al_7075_t6",
		Notes: "CNC shielded 4-port CAN-FD splitter with switchable 120-ohm termination and M3 mounting ears.",
	},

	// --- SENSORS & AIR-DATA PROBES (4) ---
	{
		ID: "sensor_pitot_aoa_heated", Name: "Heated L-Shaped Pitot-Static & Dual-Vane AoA Air-Data Probe",
		Category: CatSensor, Archetype: ArchAirDataProbe, StandardRef: "AS8006 / DroneCAN AirData",
		LengthM: 0.28, WidthM: 0.045, HeightM: 0.095, OuterDiaMM: 16.0,
		PowerW: 45, MassKg: 0.26, MaterialID: "a2_70_ss",
		Notes: "De-iced stainless pitot-static tube with differential pressure transducer and fuselage flange.",
	},
	{
		ID: "sensor_gnss_rtk_dualband", Name: "Dual-Band L1/L2 RTK GNSS + Magnetometer Puck (DroneCAN)",
		Category: CatSensor, Archetype: ArchSensorModule, StandardRef: "Pixhawk / DroneCAN GNSS",
		LengthM: 0.068, WidthM: 0.068, HeightM: 0.024, OuterDiaMM: 68.0,
		PowerW: 2.5, MassKg: 0.062, MaterialID: "cfrp_im7",
		Notes: "Centimeter-accurate multi-constellation RTK GNSS receiver with ceramic patch antenna and EMI ground plane.",
	},
	{
		ID: "sensor_imu_tactical_6dof", Name: "Tactical-Grade Vibration-Isolated 6-DOF MEMS IMU Module",
		Category: CatSensor, Archetype: ArchSensorModule, StandardRef: "MIL-STD-810H / SPI+CAN",
		LengthM: 0.056, WidthM: 0.048, HeightM: 0.028,
		PowerW: 3.0, MassKg: 0.085, MaterialID: "al_7075_t6",
		Notes: "Temperature-compensated triple-redundant gyro/accelerometer block with 4x M3 elastomeric isolators.",
	},
	{
		ID: "sensor_lidar_3d_solidstate", Name: "Compact Solid-State 3D Obstacle-Avoidance LiDAR (120m)",
		Category: CatSensor, Archetype: ArchSensorModule, StandardRef: "IEC 60825 Class 1 / Ethernet",
		LengthM: 0.092, WidthM: 0.078, HeightM: 0.064,
		PowerW: 11.0, MassKg: 0.38, MaterialID: "al_7075_t6",
		Notes: "Wide-FOV solid-state 3D LiDAR module for autonomous UAV landing and terrain-following navigation.",
	},
}

var openPartsIndex map[string]OpenPartSpec

func init() {
	openPartsIndex = make(map[string]OpenPartSpec, len(openPartsCatalog))
	for _, p := range openPartsCatalog {
		openPartsIndex[strings.ToLower(p.ID)] = p
	}
}

// ListOpenParts returns all standardized open-data parts sorted by ID.
func ListOpenParts() []OpenPartSpec {
	out := make([]OpenPartSpec, len(openPartsCatalog))
	copy(out, openPartsCatalog)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// LookupOpenPart fetches an OpenPartSpec by canonical ID (case-insensitive).
func LookupOpenPart(id string) (OpenPartSpec, bool) {
	p, ok := openPartsIndex[strings.ToLower(strings.TrimSpace(id))]
	return p, ok
}

// OpenPartsByCategory returns all open-data parts matching category.
func OpenPartsByCategory(cat OpenPartCategory) []OpenPartSpec {
	out := []OpenPartSpec{}
	for _, p := range openPartsCatalog {
		if p.Category == cat {
			out = append(out, p)
		}
	}
	return out
}

// PipeFlowResult reports Reynolds number, flow velocity, and Darcy-Weisbach
// pressure drop for a pipe or fitting at a given volumetric flow rate.
type PipeFlowResult struct {
	VelocityMS   float64 `json:"velocity_m_s"`
	Reynolds     float64 `json:"reynolds"`
	FrictionF    float64 `json:"friction_factor"`
	DeltaPBar    float64 `json:"delta_p_bar"`
	Turbulent    bool    `json:"turbulent"`
}

// EvaluatePipePressureDrop computes Darcy-Weisbach pressure drop through a rigid
// tube, hose, or elbow (using Jet-A default density 804 kg/m^3 and visc 1.5e-3 Pa*s
// if zero values are supplied).
func EvaluatePipePressureDrop(spec OpenPartSpec, flowLPM, densityKgM3, viscosityPaS float64) PipeFlowResult {
	if densityKgM3 <= 0 {
		densityKgM3 = 804.0
	}
	if viscosityPaS <= 0 {
		viscosityPaS = 1.5e-3
	}
	diaM := math.Max(spec.InnerDiaMM, 4.0) * 1e-3
	lengthM := math.Max(spec.LengthM, 0.05)
	qM3S := math.Max(flowLPM, 0) / 60000.0
	area := 0.25 * math.Pi * diaM * diaM
	vel := qM3S / math.Max(area, 1e-9)
	re := densityKgM3 * vel * diaM / viscosityPaS

	f := 0.02
	turb := re > 2300.0
	if re > 1.0 && !turb {
		f = 64.0 / re
	} else if turb {
		// Blasius smooth-pipe turbulent correlation
		f = 0.3164 / math.Pow(re, 0.25)
	}
	// Minor loss coefficient K for elbows/tees/bends
	kMinor := 0.0
	switch spec.Archetype {
	case ArchPipeElbow90:
		kMinor = 0.65
	case ArchPipeBend45:
		kMinor = 0.32
	case ArchManifoldTee, ArchManifoldBlock:
		kMinor = 1.10
	}

	dynP := 0.5 * densityKgM3 * vel * vel
	dpPa := (f*(lengthM/diaM) + kMinor) * dynP
	return PipeFlowResult{
		VelocityMS: vel,
		Reynolds:   re,
		FrictionF:  f,
		DeltaPBar:  dpPa * 1e-5,
		Turbulent:  turb,
	}
}

// EvaluatePumpShaftPowerW returns shaft/electrical input power (Watts) required
// for flowLPM against deltaPBar at overall efficiency eff in (0, 1].
//syubil:requires finite(flowLPM) && flowLPM >= 0 && flowLPM <= 1e6 && finite(deltaPBar) && deltaPBar >= 0 && deltaPBar <= 1e4 && finite(eff)
//syubil:ensures finite(result) && result >= 0
//syubil:no_nan
//syubil:no_div_zero
func EvaluatePumpShaftPowerW(flowLPM, deltaPBar, eff float64) float64 {
	if math.IsNaN(flowLPM) || math.IsNaN(deltaPBar) || flowLPM <= 0 || deltaPBar <= 0 {
		return 0
	}
	if math.IsNaN(eff) || eff <= 0.05 || eff > 1.0 {
		eff = 0.72
	}
	qM3S := flowLPM / 60000.0
	dpPa := deltaPBar * 1e5
	return (qM3S * dpPa) / eff
}
