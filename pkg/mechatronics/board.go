package mechatronics

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// BoardMountingHole specifies a PCB drill coordinate in board-local millimeters
// so CAD apps (like Aperture) can automatically snap M2.5/M3 standoffs and screws.
type BoardMountingHole struct {
	ID         string  `json:"id"`
	LocalXMM   float64 `json:"local_x_mm"`
	LocalYMM   float64 `json:"local_y_mm"`
	DrillDiaMM float64 `json:"drill_dia_mm"`
	StandardID string  `json:"standard_id"` // e.g. "STANDOFF-M3"
}

// PowerRailSpec models an electrical power rail on a .np-board PCB.
type PowerRailSpec struct {
	Name            string  `json:"name"`              // e.g. "VBAT_6S", "5V_BEC", "28V_BUS"
	NominalVoltV    float64 `json:"nominal_volt_v"`
	MaxCurrentA     float64 `json:"max_current_a"`
	SeriesOhm       float64 `json:"series_ohm"`        // Trace + FET + connector resistance
	BrownoutVoltV   float64 `json:"brownout_volt_v"`
}

// BoardConnector declares a logical electrical harness endpoint on the board.
type BoardConnector struct {
	ID       string   `json:"id"`       // e.g. "J1_ACTUATORS", "J2_POWER"
	Protocol string   `json:"protocol"` // "PWM", "CAN_FD", "SPI", "UART", "POWER"
	Channels []string `json:"channels"` // e.g. ["PWM_1", "PWM_2", ...]
}

// BoardThermalNode models a heat-dissipating IC, MOSFET bank, or regulator on the PCB.
type BoardThermalNode struct {
	ID            string  `json:"id"`
	RailName      string  `json:"rail_name"`
	QuiescentW    float64 `json:"quiescent_w"`
	RdsOnOhm      float64 `json:"rds_on_ohm"`       // I^2 * R copper/FET heating
	ThermalRJaCW  float64 `json:"thermal_rja_cw"`   // Junction-to-ambient thermal resistance (degC/W)
	MaxJunctionC  float64 `json:"max_junction_c"`
	CurrentTempC  float64 `json:"current_temp_c"`
}

// BoardPackage is the canonical cross-app .np-board contract exchanged between
// a dedicated PCB app (e.g. Nullpunkt Trace) and mechanical/aerospace CAD apps
// (e.g. Aperture) over gongjang-core's instant Unix IPC bus.
type BoardPackage struct {
	Schema               string              `json:"schema"` // "gongjang.np-board.v1"
	ID                   string              `json:"id"`
	Name                 string              `json:"name"`
	Revision             string              `json:"revision"`
	LengthMM             float64             `json:"length_mm"`
	WidthMM              float64             `json:"width_mm"`
	ThicknessMM          float64             `json:"thickness_mm"`
	ComponentMaxHeightMM float64             `json:"component_max_height_mm"`
	MassG                float64             `json:"mass_g"`
	MountingHoles        []BoardMountingHole `json:"mounting_holes"`
	PowerRails           []PowerRailSpec     `json:"power_rails"`
	Connectors           []BoardConnector    `json:"connectors"`
	ThermalNodes         []BoardThermalNode  `json:"thermal_nodes"`
}

// MountedBoard places a .np-board inside a host CAD assembly (such as an avionics bay).
type MountedBoard struct {
	InstanceID  string       `json:"instance_id"`
	ParentID    string       `json:"parent_id"` // e.g. "avionics_tray_fwd"
	PositionCAD math3d.Vec3  `json:"position_cad"`
	StandoffMM  float64      `json:"standoff_mm"`
	Board       BoardPackage `json:"board"`
}

// BoardElectricalStepResult reports live voltage sag, brownout, and IC thermal
// state for one co-simulation tick.
type BoardElectricalStepResult struct {
	BoardID        string             `json:"board_id"`
	RailVoltagesV  map[string]float64 `json:"rail_voltages_v"`
	NodeTempsC     map[string]float64 `json:"node_temps_c"`
	TotalPowerW    float64            `json:"total_power_w"`
	Brownout       bool               `json:"brownout"`
	ThermalFault   bool               `json:"thermal_fault"`
	Alerts         []string           `json:"alerts"`
}

// GenerateStandoffFasteners converts a mounted board's MountingHoles into exact
// 3D CAD standoff & screw FastenerInstances snapped to the parent structural tray.
func (mb MountedBoard) GenerateStandoffFasteners() []FastenerInstance {
	out := make([]FastenerInstance, 0, len(mb.Board.MountingHoles))
	stLen := mb.StandoffMM
	if stLen <= 0 {
		stLen = 8.0
	}
	for i, h := range mb.Board.MountingHoles {
		std := h.StandardID
		if std == "" {
			std = "STANDOFF-M3"
		}
		out = append(out, FastenerInstance{
			ID:         fmt.Sprintf("%s_mount_%02d", mb.InstanceID, i+1),
			StandardID: std,
			LengthMM:   stLen,
			PositionCAD: math3d.Vec3{
				X: mb.PositionCAD.X + h.LocalXMM*1e-3,
				Y: mb.PositionCAD.Y + h.LocalYMM*1e-3,
				Z: mb.PositionCAD.Z - stLen*1e-3,
			},
			AxisCAD:  math3d.Vec3{X: 0, Y: 0, Z: 1},
			ParentID: mb.ParentID,
		})
	}
	return out
}

// EvaluateElectricalStep computes real-time voltage drop, overcurrent brownout,
// and first-order IC/MOSFET thermal rise under live actuator rail loads.
func (b *BoardPackage) EvaluateElectricalStep(ambientC, dt float64, railLoadsA map[string]float64) BoardElectricalStepResult {
	res := BoardElectricalStepResult{
		BoardID:       b.ID,
		RailVoltagesV: make(map[string]float64, len(b.PowerRails)),
		NodeTempsC:    make(map[string]float64, len(b.ThermalNodes)),
		Alerts:        []string{},
	}
	if dt <= 0 {
		dt = 0.01
	}

	for _, rail := range b.PowerRails {
		iLoad := math.Max(railLoadsA[rail.Name], 0)
		vOut := rail.NominalVoltV - iLoad*rail.SeriesOhm
		if vOut < 0 {
			vOut = 0
		}
		res.RailVoltagesV[rail.Name] = vOut
		res.TotalPowerW += vOut * iLoad
		if iLoad > rail.MaxCurrentA {
			res.Brownout = true
			res.Alerts = append(res.Alerts, fmt.Sprintf("OVERCURRENT %s: %.1fA > %.1fA max", rail.Name, iLoad, rail.MaxCurrentA))
		}
		if vOut < rail.BrownoutVoltV {
			res.Brownout = true
			res.Alerts = append(res.Alerts, fmt.Sprintf("BROWNOUT %s: %.2fV < %.2fV cutoff", rail.Name, vOut, rail.BrownoutVoltV))
		}
	}

	const thermalTauS = 6.0 // Representative PCB copper-plane thermal time constant
	alpha := clampFloat(dt/thermalTauS, 0.0, 1.0)
	for i := range b.ThermalNodes {
		n := &b.ThermalNodes[i]
		if n.CurrentTempC == 0 {
			n.CurrentTempC = ambientC
		}
		iLoad := math.Max(railLoadsA[n.RailName], 0)
		dissW := n.QuiescentW + iLoad*iLoad*n.RdsOnOhm
		res.TotalPowerW += dissW
		steadyC := ambientC + dissW*n.ThermalRJaCW
		n.CurrentTempC += alpha * (steadyC - n.CurrentTempC)
		res.NodeTempsC[n.ID] = n.CurrentTempC
		if n.CurrentTempC > n.MaxJunctionC {
			res.ThermalFault = true
			res.Alerts = append(res.Alerts, fmt.Sprintf("THERMAL FAULT %s: %.1fC > %.1fC max", n.ID, n.CurrentTempC, n.MaxJunctionC))
		}
	}
	return res
}

// DefaultFlightControllerBoard returns a realistic dual-IMU STM32H7 aerospace
// flight controller .np-board package ready for immediate CAD mounting and co-sim.
func DefaultFlightControllerBoard() BoardPackage {
	return BoardPackage{
		Schema:               "gongjang.np-board.v1",
		ID:                   "np_fc_h7_v1",
		Name:                 "Nullpunkt FC-H7 Triple-Redundant Flight Computer",
		Revision:             "REV-A",
		LengthMM:             110.0,
		WidthMM:              72.0,
		ThicknessMM:          2.0,
		ComponentMaxHeightMM: 14.0,
		MassG:                68.0,
		MountingHoles: []BoardMountingHole{
			{ID: "H1", LocalXMM: -48, LocalYMM: -30, DrillDiaMM: 3.2, StandardID: "STANDOFF-M3"},
			{ID: "H2", LocalXMM: 48, LocalYMM: -30, DrillDiaMM: 3.2, StandardID: "STANDOFF-M3"},
			{ID: "H3", LocalXMM: 48, LocalYMM: 30, DrillDiaMM: 3.2, StandardID: "STANDOFF-M3"},
			{ID: "H4", LocalXMM: -48, LocalYMM: 30, DrillDiaMM: 3.2, StandardID: "STANDOFF-M3"},
		},
		PowerRails: []PowerRailSpec{
			{Name: "28V_MAIN", NominalVoltV: 28.0, MaxCurrentA: 60.0, SeriesOhm: 0.018, BrownoutVoltV: 22.0},
			{Name: "5V_SERVO_BEC", NominalVoltV: 5.0, MaxCurrentA: 15.0, SeriesOhm: 0.025, BrownoutVoltV: 4.55},
			{Name: "3V3_MCU", NominalVoltV: 3.3, MaxCurrentA: 2.0, SeriesOhm: 0.040, BrownoutVoltV: 3.05},
		},
		Connectors: []BoardConnector{
			{ID: "J1_EHA_CAN", Protocol: "CAN_FD", Channels: []string{"CAN_FLAP", "CAN_AILERON", "CAN_ELEVATOR", "CAN_RUDDER"}},
			{ID: "J2_PWM_AUX", Protocol: "PWM", Channels: []string{"PWM_1", "PWM_2", "PWM_3", "PWM_4", "PWM_5", "PWM_6"}},
			{ID: "J3_SENSORS", Protocol: "SPI", Channels: []string{"SPI_IMU_1", "SPI_IMU_2", "SPI_AIRDATA"}},
		},
		ThermalNodes: []BoardThermalNode{
			{ID: "U1_STM32H7", RailName: "3V3_MCU", QuiescentW: 1.4, RdsOnOhm: 0.05, ThermalRJaCW: 24.0, MaxJunctionC: 105.0},
			{ID: "U2_BEC_REG", RailName: "5V_SERVO_BEC", QuiescentW: 0.8, RdsOnOhm: 0.032, ThermalRJaCW: 18.0, MaxJunctionC: 125.0},
			{ID: "Q1_BUS_FET", RailName: "28V_MAIN", QuiescentW: 0.2, RdsOnOhm: 0.004, ThermalRJaCW: 14.0, MaxJunctionC: 150.0},
		},
	}
}
