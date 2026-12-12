// Package harness models aerospace, marine, automotive, and industrial wire
// harnesses bound to hwproto wire protocols, computing ASTM B258 copper voltage
// drop, AS50881 ampacity margins, copper+ETFE harness mass, 3D bundle routing
// lengths, harness BOM rollups, and EWIS AMC 20-21 compliance.
package harness

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/hwproto"
)

// SignalClass categorizes a wire run for EWIS separation and routing rules.
type SignalClass string

const (
	ClassPower28V  SignalClass = "power_28v"
	ClassSignalBus SignalClass = "signal_bus"
	ClassRFCoax    SignalClass = "rf_coax"
	ClassDiscrete  SignalClass = "discrete"
)

const (
	minAWG = 8
	maxAWG = 28

	// ASTM B258 annealed copper resistivity at 20 C (Ohm*m) and temperature coefficient (1/C).
	copperResistivity20C = 1.7241e-8
	copperTempCoeffPerC  = 0.00393

	// Material densities (g/cm^3) for M22759/16 ETFE-insulated copper wire.
	copperDensityGPerCM3 = 8.96
	etfeDensityGPerCM3   = 1.70
	shieldMassMultiplier = 1.35

	vdropWarningPct   = 3.0
	vdropErrorPct     = 5.0
	ewisMinSepMM      = 25.0
	minAmbientTempC   = -65.0
	maxAmbientTempC   = 150.0
	maxHarnessWires   = 4096
	maxWireLengthM    = 1000.0
	maxWireCurrentA   = 10000.0
	maxWireVoltV      = 10000.0
	maxWireSepMM      = 10000.0
	severityError     = "error"
	severityWarning   = "warning"
	wireStatusOK      = "ok"
	wireStatusWarning = "warning"
	wireStatusError   = "error"
)

// AS50881 / MIL-W-5088L ampacity table (A) for 150 C ETFE copper wire, indexed by awg - minAWG.
var as50881SingleA = [...]float64{
	73.0, // 8
	62.0, // 9
	55.0, // 10
	47.0, // 11
	41.0, // 12
	36.0, // 13
	32.0, // 14
	27.0, // 15
	22.0, // 16
	19.0, // 17
	16.0, // 18
	13.5, // 19
	11.0, // 20
	9.5,  // 21
	7.5,  // 22
	6.2,  // 23
	5.0,  // 24
	4.0,  // 25
	3.0,  // 26
	2.4,  // 27
	1.8,  // 28
}

var as50881BundledA = [...]float64{
	46.0, // 8
	39.0, // 9
	33.0, // 10
	28.0, // 11
	23.0, // 12
	20.5, // 13
	17.0, // 14
	15.0, // 15
	13.0, // 16
	11.5, // 17
	10.0, // 18
	8.5,  // 19
	7.5,  // 20
	6.2,  // 21
	5.0,  // 22
	4.1,  // 23
	3.3,  // 24
	2.7,  // 25
	2.2,  // 26
	1.8,  // 27
	1.4,  // 28
}

// RouteWaypoint defines a 3D routing control point in vehicle/enclosure millimeters.
type RouteWaypoint struct {
	XMM   float64 `json:"x_mm"`
	YMM   float64 `json:"y_mm"`
	ZMM   float64 `json:"z_mm"`
	Label string  `json:"label,omitempty"`
}

// PinNet binds a physical connector pin to a logical net, signal class, and protocol.
type PinNet struct {
	Pin         string           `json:"pin"`
	Net         string           `json:"net"`
	SignalClass SignalClass      `json:"signal_class,omitempty"`
	Protocol    hwproto.Protocol `json:"protocol,omitempty"`
}

// ConnectorSpec describes a domain-agnostic physical connector and its pinout.
type ConnectorSpec struct {
	ID         string     `json:"id"`
	Protocol   string     `json:"protocol"`
	Pins       []string   `json:"pins"`
	PinNets    []PinNet   `json:"pin_nets,omitempty"`
	PositionMM [3]float64 `json:"position_mm,omitempty"`
}

// BoardSpec is a minimal, domain-agnostic board/controller descriptor used to
// synthesize default wire harnesses without coupling to any PCB app package.
type BoardSpec struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Connectors []ConnectorSpec `json:"connectors"`
}

// WireSpec defines a single physical wire or twisted-pair run in a harness assembly.
type WireSpec struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	BundleID     string           `json:"bundle_id"`
	FromConn     string           `json:"from_conn"`
	FromPin      string           `json:"from_pin"`
	ToSubsys     string           `json:"to_subsys"`
	ToPin        string           `json:"to_pin"`
	SignalClass  SignalClass      `json:"signal_class"`
	Protocol     hwproto.Protocol `json:"protocol"`
	AWG          int              `json:"awg"`
	LengthM      float64          `json:"length_m"`
	CurrentA     float64          `json:"current_a"`
	NominalVoltV float64          `json:"nominal_volt_v"`
	Shielded     bool             `json:"shielded"`
	TwistedPair  bool             `json:"twisted_pair"`
	Bundled      bool             `json:"bundled"`
	SeparationMM float64          `json:"separation_mm"`
	Waypoints    []RouteWaypoint  `json:"waypoints,omitempty"`
}

// ConnectorPinout describes a board-side connector and its logical pin assignments.
type ConnectorPinout struct {
	ConnectorID string   `json:"connector_id"`
	Protocol    string   `json:"protocol"`
	Pins        []string `json:"pins"`
	PinNets     []PinNet `json:"pin_nets,omitempty"`
}

// HarnessAssembly is the complete wire-harness definition attached to a board or subsystem.
type HarnessAssembly struct {
	BoardID    string            `json:"board_id"`
	Name       string            `json:"name"`
	Connectors []ConnectorPinout `json:"connectors"`
	Wires      []WireSpec        `json:"wires"`
}

// WireEval holds the computed electrical, ampacity, and mass metrics for one wire run.
type WireEval struct {
	WireID            string  `json:"wire_id"`
	ResistanceOhm     float64 `json:"resistance_ohm"`
	VoltageDropV      float64 `json:"voltage_drop_v"`
	DropPct           float64 `json:"drop_pct"`
	AmpacityA         float64 `json:"ampacity_a"`
	AmpacityMarginPct float64 `json:"ampacity_margin_pct"`
	MassG             float64 `json:"mass_g"`
	Status            string  `json:"status"`
}

// EWISFinding records a single electrical or EWIS AMC 20-21 audit violation or warning.
type EWISFinding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	WireID   string `json:"wire_id"`
	Message  string `json:"message"`
}

// HarnessReport summarizes electrical evaluation, mass rollup, and EWIS audit findings.
type HarnessReport struct {
	BoardID      string        `json:"board_id"`
	Passed       bool          `json:"passed"`
	ErrorCount   int           `json:"error_count"`
	WarningCount int           `json:"warning_count"`
	TotalMassG   float64       `json:"total_mass_g"`
	WireEvals    []WireEval    `json:"wire_evals"`
	Findings     []EWISFinding `json:"findings"`
}

// HarnessBOMEntry summarizes material quantity for one cable construction in a harness BOM.
type HarnessBOMEntry struct {
	PartKey       string  `json:"part_key"`
	AWG           int     `json:"awg"`
	Shielded      bool    `json:"shielded"`
	TwistedPair   bool    `json:"twisted_pair"`
	RunCount      int     `json:"run_count"`
	TotalLengthM  float64 `json:"total_length_m"`
	TotalMassG    float64 `json:"total_mass_g"`
	WireIDs       []string `json:"wire_ids"`
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// RouteLengthM returns the 3D polyline length in meters for a sequence of RouteWaypoints.
func RouteLengthM(wps []RouteWaypoint) float64 {
	if len(wps) < 2 {
		return 0
	}
	var sumMM float64
	for i := 1; i < len(wps); i++ {
		a, b := wps[i-1], wps[i]
		dx := b.XMM - a.XMM
		dy := b.YMM - a.YMM
		dz := b.ZMM - a.ZMM
		if !isFinite(dx) || !isFinite(dy) || !isFinite(dz) {
			return math.NaN()
		}
		sumMM += math.Sqrt(dx*dx + dy*dy + dz*dz)
	}
	return sumMM / 1000.0
}

// awgDiameterMM returns the ASTM B258 conductor diameter in millimeters.
func awgDiameterMM(awg int) float64 {
	return 0.127 * math.Pow(92.0, float64(36-awg)/39.0)
}

// AWGResistanceOhmPerM returns ASTM B258 annealed copper DC resistance per meter
// at 20 C for gauges in the range AWG 8..28 inclusive.
func AWGResistanceOhmPerM(awg int) (float64, error) {
	if awg < minAWG || awg > maxAWG {
		return 0, fmt.Errorf("harness: unsupported awg %d (supported range %d..%d)", awg, minAWG, maxAWG)
	}
	diaM := awgDiameterMM(awg) * 1e-3
	areaM2 := (math.Pi / 4.0) * diaM * diaM
	return copperResistivity20C / areaM2, nil
}

// AWGAmpacityA returns AS50881 wire ampacity in amperes for single-in-air or
// bundled ETFE copper wire for AWG 8..28 inclusive.
func AWGAmpacityA(awg int, bundled bool) (float64, error) {
	if awg < minAWG || awg > maxAWG {
		return 0, fmt.Errorf("harness: unsupported awg %d (supported range %d..%d)", awg, minAWG, maxAWG)
	}
	idx := awg - minAWG
	if bundled {
		return as50881BundledA[idx], nil
	}
	return as50881SingleA[idx], nil
}

// wireMassG computes copper + ETFE insulation mass in grams for a 2-conductor
// round-trip/pair run, including braided shield and jacket overhead when shielded.
func wireMassG(awg int, lengthM float64, shielded bool) float64 {
	diaMM := awgDiameterMM(awg)
	cuAreaMM2 := (math.Pi / 4.0) * diaMM * diaMM
	wallMM := 0.20 + 0.10*diaMM
	outerDiaMM := diaMM + 2.0*wallMM
	etfeAreaMM2 := (math.Pi / 4.0) * (outerDiaMM*outerDiaMM - diaMM*diaMM)

	// 1 mm^2 * 1 m = 1 cm^3, so density (g/cm^3) * area (mm^2) = g/m.
	singleConductorGPerM := copperDensityGPerCM3*cuAreaMM2 + etfeDensityGPerCM3*etfeAreaMM2
	massG := 2.0 * singleConductorGPerM * lengthM
	if shielded {
		massG *= shieldMassMultiplier
	}
	return massG
}

// DefaultFlightControllerSpec returns a generic flight-controller BoardSpec preset.
func DefaultFlightControllerSpec() *BoardSpec {
	return &BoardSpec{
		ID:   "np_fc_h7_v1",
		Name: "Nullpunkt FC-H7 Flight Computer",
		Connectors: []ConnectorSpec{
			{ID: "J1_EHA_CAN", Protocol: "CAN_FD", Pins: []string{"28V_MAIN", "CAN_FD_H/L", "1553_HI/LO", "J1939_H/L"}},
			{ID: "J2_PWM_AUX", Protocol: "DSHOT600", Pins: []string{"DSHOT_1", "DSHOT_2", "PWM_3", "PWM_4"}},
			{ID: "J3_SENSORS", Protocol: "ARINC429", Pins: []string{"A429_A/B", "AI_4_20_P/N", "SPI_IMU"}},
		},
	}
}

// DefaultPowerDistSpec returns a generic 28V power distribution BoardSpec preset.
func DefaultPowerDistSpec() *BoardSpec {
	return &BoardSpec{
		ID:   "np_pdb_28v_v1",
		Name: "Nullpunkt PDB-28V Power Distribution",
		Connectors: []ConnectorSpec{
			{ID: "J1_BAT_IN", Protocol: "POWER", Pins: []string{"28V_IN_POS", "28V_IN_RTN"}},
			{ID: "J2_ESC_OUT", Protocol: "POWER", Pins: []string{"ESC_1_28V", "12V_PAYLOAD"}},
			{ID: "J3_TELEM_CAN", Protocol: "CAN_FD", Pins: []string{"CAN_PWR_H/L", "SHUNT_LOOP"}},
		},
	}
}

// DefaultESCSpec returns a generic FOC ESC BoardSpec preset.
func DefaultESCSpec() *BoardSpec {
	return &BoardSpec{
		ID:   "np_esc_foc_v1",
		Name: "Nullpunkt ESC-60A FOC Drive",
		Connectors: []ConnectorSpec{
			{ID: "J1_DSHOT_CAN", Protocol: "DSHOT600", Pins: []string{"DSHOT_SIG", "CAN_H/L", "ARM_28V"}},
			{ID: "J2_PHASE_ABC", Protocol: "POWER", Pins: []string{"28V_BUS", "PHASE_A", "PHASE_B", "PHASE_C"}},
		},
	}
}

// BuildDefaultHarness constructs a protocol-accurate, EWIS-compliant default wire
// harness matched to the given BoardSpec preset (or FC-H7 when nil).
func BuildDefaultHarness(spec *BoardSpec) *HarnessAssembly {
	if spec == nil {
		spec = DefaultFlightControllerSpec()
	}

	connectors := make([]ConnectorPinout, 0, len(spec.Connectors))
	for _, c := range spec.Connectors {
		pins := make([]string, len(c.Pins))
		copy(pins, c.Pins)
		pinNets := make([]PinNet, len(c.PinNets))
		copy(pinNets, c.PinNets)
		connectors = append(connectors, ConnectorPinout{
			ConnectorID: c.ID,
			Protocol:    c.Protocol,
			Pins:        pins,
			PinNets:     pinNets,
		})
	}

	switch strings.ToLower(strings.TrimSpace(spec.ID)) {
	case "np_pdb_28v_v1":
		return buildPDBHarness(spec, connectors)
	case "np_esc_foc_v1":
		return buildESCHarness(spec, connectors)
	default:
		return buildFlightControllerHarness(spec, connectors)
	}
}

func buildFlightControllerHarness(spec *BoardSpec, connectors []ConnectorPinout) *HarnessAssembly {
	return &HarnessAssembly{
		BoardID:    spec.ID,
		Name:       spec.Name + " Avionics Harness",
		Connectors: connectors,
		Wires: []WireSpec{
			{
				ID:           "W_PWR_28V",
				Name:         "28V Main Avionics Feeder",
				BundleID:     "B_PWR_28V",
				FromConn:     "J1_EHA_CAN",
				FromPin:      "28V_MAIN",
				ToSubsys:     "PDB-28V",
				ToPin:        "OUT_AVIONICS",
				SignalClass:  ClassPower28V,
				Protocol:     hwproto.ProtocolDiscrete28V,
				AWG:          14,
				LengthM:      0.8,
				CurrentA:     12.0,
				NominalVoltV: 28.0,
				Shielded:     false,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 40.0,
			},
			{
				ID:           "W_DRONECAN",
				Name:         "DroneCAN Actuator & ESC Bus",
				BundleID:     "B_AVIONICS_BUS",
				FromConn:     "J1_EHA_CAN",
				FromPin:      "CAN_FD_H/L",
				ToSubsys:     "EHA_ACTUATORS",
				ToPin:        "CAN1_H/L",
				SignalClass:  ClassSignalBus,
				Protocol:     hwproto.ProtocolDroneCAN,
				AWG:          22,
				LengthM:      1.5,
				CurrentA:     0.25,
				NominalVoltV: 5.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 40.0,
			},
			{
				ID:           "W_ARINC429",
				Name:         "ARINC 429 AHRS/Air-Data Bus",
				BundleID:     "B_AVIONICS_BUS",
				FromConn:     "J3_SENSORS",
				FromPin:      "A429_A/B",
				ToSubsys:     "AHRS_ADC",
				ToPin:        "RX1_A/B",
				SignalClass:  ClassSignalBus,
				Protocol:     hwproto.ProtocolARINC429,
				AWG:          22,
				LengthM:      1.8,
				CurrentA:     0.08,
				NominalVoltV: 10.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 40.0,
			},
			{
				ID:           "W_MIL1553B",
				Name:         "MIL-STD-1553B Mission Bus A",
				BundleID:     "B_AVIONICS_BUS",
				FromConn:     "J1_EHA_CAN",
				FromPin:      "1553_HI/LO",
				ToSubsys:     "MISSION_COMP",
				ToPin:        "RT1_A",
				SignalClass:  ClassSignalBus,
				Protocol:     hwproto.ProtocolMIL1553B,
				AWG:          22,
				LengthM:      2.0,
				CurrentA:     0.12,
				NominalVoltV: 18.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 40.0,
			},
			{
				ID:           "W_DSHOT600",
				Name:         "DShot600 Propulsion ESC Link",
				BundleID:     "B_ACTUATOR_SIG",
				FromConn:     "J2_PWM_AUX",
				FromPin:      "DSHOT_1",
				ToSubsys:     "ESC-60A",
				ToPin:        "DSHOT_SIG",
				SignalClass:  ClassSignalBus,
				Protocol:     hwproto.ProtocolDShot600,
				AWG:          22,
				LengthM:      0.9,
				CurrentA:     0.05,
				NominalVoltV: 5.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 35.0,
			},
			{
				ID:           "W_J1939",
				Name:         "SAE J1939 Propulsion ECU Bus",
				BundleID:     "B_AVIONICS_BUS",
				FromConn:     "J1_EHA_CAN",
				FromPin:      "J1939_H/L",
				ToSubsys:     "PROPULSION_ECU",
				ToPin:        "CAN_H/L",
				SignalClass:  ClassSignalBus,
				Protocol:     hwproto.ProtocolJ1939,
				AWG:          22,
				LengthM:      1.6,
				CurrentA:     0.15,
				NominalVoltV: 12.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 40.0,
			},
			{
				ID:           "W_LOOP_4_20MA",
				Name:         "4-20 mA Fuel Pressure Transducer",
				BundleID:     "B_SENSOR_SIG",
				FromConn:     "J3_SENSORS",
				FromPin:      "AI_4_20_P/N",
				ToSubsys:     "FUEL_PRESS_XDCR",
				ToPin:        "LOOP_P/N",
				SignalClass:  ClassDiscrete,
				Protocol:     hwproto.ProtocolCurrentLoop420,
				AWG:          22,
				LengthM:      2.2,
				CurrentA:     0.02,
				NominalVoltV: 24.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 30.0,
			},
		},
	}
}

func buildPDBHarness(spec *BoardSpec, connectors []ConnectorPinout) *HarnessAssembly {
	return &HarnessAssembly{
		BoardID:    spec.ID,
		Name:       spec.Name + " Power Harness",
		Connectors: connectors,
		Wires: []WireSpec{
			{
				ID:           "W_BAT_28V",
				Name:         "28V Main Battery Feeder",
				BundleID:     "B_PDB_PWR",
				FromConn:     "J1_BAT_IN",
				FromPin:      "28V_IN_POS",
				ToSubsys:     "MAIN_BAT_28V",
				ToPin:        "POS/RTN",
				SignalClass:  ClassPower28V,
				Protocol:     hwproto.ProtocolDiscrete28V,
				AWG:          8,
				LengthM:      0.6,
				CurrentA:     35.0,
				NominalVoltV: 28.0,
				Shielded:     false,
				TwistedPair:  false,
				Bundled:      false,
				SeparationMM: 50.0,
			},
			{
				ID:           "W_ESC_BUS_28V",
				Name:         "28V ESC Distribution Feeder",
				BundleID:     "B_PDB_PWR",
				FromConn:     "J2_ESC_OUT",
				FromPin:      "ESC_1_28V",
				ToSubsys:     "ESC-60A",
				ToPin:        "28V_IN",
				SignalClass:  ClassPower28V,
				Protocol:     hwproto.ProtocolDiscrete28V,
				AWG:          10,
				LengthM:      0.8,
				CurrentA:     24.0,
				NominalVoltV: 28.0,
				Shielded:     false,
				TwistedPair:  false,
				Bundled:      true,
				SeparationMM: 50.0,
			},
			{
				ID:           "W_PAYLOAD_12V",
				Name:         "12V Payload Power Bus",
				BundleID:     "B_PDB_PWR",
				FromConn:     "J2_ESC_OUT",
				FromPin:      "12V_PAYLOAD",
				ToSubsys:     "EO_IR_GIMBAL",
				ToPin:        "12V_IN",
				SignalClass:  ClassPower28V,
				Protocol:     hwproto.ProtocolDiscrete28V,
				AWG:          16,
				LengthM:      0.8,
				CurrentA:     8.0,
				NominalVoltV: 12.0,
				Shielded:     false,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 40.0,
			},
			{
				ID:           "W_PDB_CAN",
				Name:         "DroneCAN Power Telemetry Bus",
				BundleID:     "B_PDB_TELEM",
				FromConn:     "J3_TELEM_CAN",
				FromPin:      "CAN_PWR_H/L",
				ToSubsys:     "FC-H7",
				ToPin:        "CAN_FD_H/L",
				SignalClass:  ClassSignalBus,
				Protocol:     hwproto.ProtocolDroneCAN,
				AWG:          22,
				LengthM:      1.2,
				CurrentA:     0.15,
				NominalVoltV: 5.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 40.0,
			},
			{
				ID:           "W_SHUNT_4_20MA",
				Name:         "4-20 mA Bus Current Monitor",
				BundleID:     "B_PDB_TELEM",
				FromConn:     "J3_TELEM_CAN",
				FromPin:      "SHUNT_LOOP",
				ToSubsys:     "FC-H7",
				ToPin:        "AI_SHUNT",
				SignalClass:  ClassDiscrete,
				Protocol:     hwproto.ProtocolCurrentLoop420,
				AWG:          22,
				LengthM:      1.4,
				CurrentA:     0.02,
				NominalVoltV: 24.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 40.0,
			},
		},
	}
}

func buildESCHarness(spec *BoardSpec, connectors []ConnectorPinout) *HarnessAssembly {
	return &HarnessAssembly{
		BoardID:    spec.ID,
		Name:       spec.Name + " Drive Harness",
		Connectors: connectors,
		Wires: []WireSpec{
			{
				ID:           "W_ESC_28V",
				Name:         "28V Phase Bus Feeder",
				BundleID:     "B_ESC_PWR",
				FromConn:     "J2_PHASE_ABC",
				FromPin:      "28V_BUS",
				ToSubsys:     "PDB-28V",
				ToPin:        "ESC_1_28V",
				SignalClass:  ClassPower28V,
				Protocol:     hwproto.ProtocolDiscrete28V,
				AWG:          10,
				LengthM:      0.6,
				CurrentA:     24.0,
				NominalVoltV: 28.0,
				Shielded:     false,
				TwistedPair:  false,
				Bundled:      false,
				SeparationMM: 40.0,
			},
			{
				ID:           "W_ESC_DSHOT",
				Name:         "DShot600 Throttle & Telemetry",
				BundleID:     "B_ESC_SIG",
				FromConn:     "J1_DSHOT_CAN",
				FromPin:      "DSHOT_SIG",
				ToSubsys:     "FC-H7",
				ToPin:        "DSHOT_1",
				SignalClass:  ClassSignalBus,
				Protocol:     hwproto.ProtocolDShot600,
				AWG:          22,
				LengthM:      0.9,
				CurrentA:     0.04,
				NominalVoltV: 5.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 35.0,
			},
			{
				ID:           "W_ESC_CAN",
				Name:         "DroneCAN ESC Telemetry Bus",
				BundleID:     "B_ESC_SIG",
				FromConn:     "J1_DSHOT_CAN",
				FromPin:      "CAN_H/L",
				ToSubsys:     "FC-H7",
				ToPin:        "CAN_FD_H/L",
				SignalClass:  ClassSignalBus,
				Protocol:     hwproto.ProtocolDroneCAN,
				AWG:          22,
				LengthM:      1.0,
				CurrentA:     0.10,
				NominalVoltV: 5.0,
				Shielded:     true,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 35.0,
			},
			{
				ID:           "W_ESC_ARM",
				Name:         "28V Discrete Arm Interlock",
				BundleID:     "B_ESC_SIG",
				FromConn:     "J1_DSHOT_CAN",
				FromPin:      "ARM_28V",
				ToSubsys:     "SAFETY_RELAY",
				ToPin:        "INTERLOCK",
				SignalClass:  ClassDiscrete,
				Protocol:     hwproto.ProtocolDiscrete28V,
				AWG:          22,
				LengthM:      0.9,
				CurrentA:     0.05,
				NominalVoltV: 28.0,
				Shielded:     false,
				TwistedPair:  true,
				Bundled:      true,
				SeparationMM: 35.0,
			},
		},
	}
}

// BuildHarnessBOM aggregates wire lengths, masses, and run counts by cable
// construction (AWG, shielding, twisted-pair) in deterministic sorted order.
func BuildHarnessBOM(h *HarnessAssembly) []HarnessBOMEntry {
	if h == nil || len(h.Wires) == 0 {
		return nil
	}
	byKey := make(map[string]*HarnessBOMEntry)
	for _, w := range h.Wires {
		lengthM := w.LengthM
		if lengthM == 0 && len(w.Waypoints) >= 2 {
			lengthM = RouteLengthM(w.Waypoints)
		}
		if w.AWG < minAWG || w.AWG > maxAWG || !isFinite(lengthM) || lengthM < 0 {
			continue
		}
		key := fmt.Sprintf("AWG%02d_S%t_TP%t", w.AWG, w.Shielded, w.TwistedPair)
		entry, ok := byKey[key]
		if !ok {
			entry = &HarnessBOMEntry{
				PartKey:     key,
				AWG:         w.AWG,
				Shielded:    w.Shielded,
				TwistedPair: w.TwistedPair,
			}
			byKey[key] = entry
		}
		entry.RunCount++
		entry.TotalLengthM += lengthM
		entry.TotalMassG += wireMassG(w.AWG, lengthM, w.Shielded)
		entry.WireIDs = append(entry.WireIDs, w.ID)
	}

	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]HarnessBOMEntry, 0, len(keys))
	for _, k := range keys {
		out = append(out, *byKey[k])
	}
	return out
}

// EvaluateHarness evaluates round-trip resistance, voltage drop, AS50881 ampacity
// margin, copper+ETFE harness mass, and EWIS AMC 20-21 shielding/separation compliance.
func EvaluateHarness(h *HarnessAssembly, ambientC float64) HarnessReport {
	rep := HarnessReport{
		WireEvals: []WireEval{},
		Findings:  []EWISFinding{},
	}

	addFinding := func(f EWISFinding) {
		rep.Findings = append(rep.Findings, f)
		if f.Severity == severityError {
			rep.ErrorCount++
		} else {
			rep.WarningCount++
		}
	}

	if h == nil {
		addFinding(EWISFinding{
			Code:     "INVALID_HARNESS",
			Severity: severityError,
			Message:  "nil harness assembly",
		})
		return rep
	}
	rep.BoardID = h.BoardID

	if !isFinite(ambientC) || ambientC < minAmbientTempC || ambientC > maxAmbientTempC {
		addFinding(EWISFinding{
			Code:     "INVALID_AMBIENT",
			Severity: severityError,
			Message:  fmt.Sprintf("invalid ambient temperature %.2f C (expected %.0f..%.0f C)", ambientC, minAmbientTempC, maxAmbientTempC),
		})
		return rep
	}

	if len(h.Wires) > maxHarnessWires {
		addFinding(EWISFinding{
			Code:     "INVALID_HARNESS",
			Severity: severityError,
			Message:  fmt.Sprintf("wire count %d exceeds limit %d", len(h.Wires), maxHarnessWires),
		})
		return rep
	}

	tempFactor := 1.0 + copperTempCoeffPerC*(ambientC-20.0)
	rep.WireEvals = make([]WireEval, 0, len(h.Wires))

	type bundleEntry struct {
		wire    WireSpec
		evalIdx int
	}
	type bundleGroup struct {
		powerWires  []bundleEntry
		signalWires []bundleEntry
	}
	bundles := make(map[string]*bundleGroup)
	bundleOrder := []string{}

	for _, w := range h.Wires {
		if w.LengthM == 0 && len(w.Waypoints) >= 2 {
			w.LengthM = RouteLengthM(w.Waypoints)
		}

		eval := WireEval{
			WireID: w.ID,
			Status: wireStatusOK,
		}

		if err := validateWireSpec(w); err != nil {
			eval.Status = wireStatusError
			addFinding(EWISFinding{
				Code:     "INVALID_WIRE",
				Severity: severityError,
				WireID:   w.ID,
				Message:  err.Error(),
			})
			rep.WireEvals = append(rep.WireEvals, eval)
			continue
		}

		r20, err := AWGResistanceOhmPerM(w.AWG)
		if err != nil {
			eval.Status = wireStatusError
			addFinding(EWISFinding{
				Code:     "INVALID_AWG",
				Severity: severityError,
				WireID:   w.ID,
				Message:  err.Error(),
			})
			rep.WireEvals = append(rep.WireEvals, eval)
			continue
		}

		ampacity, err := AWGAmpacityA(w.AWG, w.Bundled)
		if err != nil {
			eval.Status = wireStatusError
			addFinding(EWISFinding{
				Code:     "INVALID_AWG",
				Severity: severityError,
				WireID:   w.ID,
				Message:  err.Error(),
			})
			rep.WireEvals = append(rep.WireEvals, eval)
			continue
		}

		rPerM := r20 * tempFactor
		roundTripR := 2.0 * rPerM * w.LengthM
		vDrop := 2.0 * w.CurrentA * rPerM * w.LengthM
		dropPct := (vDrop / w.NominalVoltV) * 100.0
		ampMarginPct := ((ampacity - w.CurrentA) / ampacity) * 100.0
		massG := wireMassG(w.AWG, w.LengthM, w.Shielded)

		eval.ResistanceOhm = roundTripR
		eval.VoltageDropV = vDrop
		eval.DropPct = dropPct
		eval.AmpacityA = ampacity
		eval.AmpacityMarginPct = ampMarginPct
		eval.MassG = massG
		rep.TotalMassG += massG

		if dropPct > vdropErrorPct {
			eval.Status = wireStatusError
			addFinding(EWISFinding{
				Code:     "VDROP_CRITICAL",
				Severity: severityError,
				WireID:   w.ID,
				Message:  fmt.Sprintf("wire %q voltage drop %.2f%% exceeds %.1f%% limit", w.ID, dropPct, vdropErrorPct),
			})
		} else if dropPct > vdropWarningPct {
			eval.Status = wireStatusWarning
			addFinding(EWISFinding{
				Code:     "VDROP_WARNING",
				Severity: severityWarning,
				WireID:   w.ID,
				Message:  fmt.Sprintf("wire %q voltage drop %.2f%% exceeds %.1f%% warning threshold", w.ID, dropPct, vdropWarningPct),
			})
		}

		if w.CurrentA > ampacity {
			eval.Status = wireStatusError
			addFinding(EWISFinding{
				Code:     "OVERCURRENT",
				Severity: severityError,
				WireID:   w.ID,
				Message:  fmt.Sprintf("wire %q load %.2f A exceeds AS50881 ampacity %.2f A (AWG %d)", w.ID, w.CurrentA, ampacity, w.AWG),
			})
		}

		requiresShield := w.Protocol == hwproto.ProtocolARINC429 || w.Protocol == hwproto.ProtocolMIL1553B
		if requiresShield && !w.Shielded {
			eval.Status = wireStatusError
			addFinding(EWISFinding{
				Code:     "EWIS_UNSHIELDED_BUS",
				Severity: severityError,
				WireID:   w.ID,
				Message:  fmt.Sprintf("EWIS AMC 20-21: protocol %s on wire %q requires shielded twisted pair", w.Protocol, w.ID),
			})
		}

		evalIdx := len(rep.WireEvals)
		rep.WireEvals = append(rep.WireEvals, eval)

		if bundleID := strings.TrimSpace(w.BundleID); bundleID != "" {
			bg, ok := bundles[bundleID]
			if !ok {
				bg = &bundleGroup{
					powerWires:  []bundleEntry{},
					signalWires: []bundleEntry{},
				}
				bundles[bundleID] = bg
				bundleOrder = append(bundleOrder, bundleID)
			}
			entry := bundleEntry{wire: w, evalIdx: evalIdx}
			switch w.SignalClass {
			case ClassPower28V:
				bg.powerWires = append(bg.powerWires, entry)
			case ClassSignalBus:
				bg.signalWires = append(bg.signalWires, entry)
			}
		}
	}

	// EWIS AMC 20-21 bundle separation audit: co-bundled 28V power and signal bus
	// wires require >= 25.0 mm physical separation.
	for _, bundleID := range bundleOrder {
		bg := bundles[bundleID]
		if len(bg.powerWires) == 0 || len(bg.signalWires) == 0 {
			continue
		}
		minPowerSep := math.Inf(1)
		for _, pw := range bg.powerWires {
			if pw.wire.SeparationMM < minPowerSep {
				minPowerSep = pw.wire.SeparationMM
			}
		}
		for _, sw := range bg.signalWires {
			effSep := math.Min(minPowerSep, sw.wire.SeparationMM)
			if effSep < ewisMinSepMM {
				rep.WireEvals[sw.evalIdx].Status = wireStatusError
				addFinding(EWISFinding{
					Code:     "EWIS_BUNDLE_SEPARATION",
					Severity: severityError,
					WireID:   sw.wire.ID,
					Message: fmt.Sprintf(
						"EWIS AMC 20-21: bundle %q co-routes 28V power with signal bus %q at %.1f mm separation (min %.1f mm)",
						bundleID,
						sw.wire.ID,
						effSep,
						ewisMinSepMM,
					),
				})
			}
		}
	}

	rep.Passed = rep.ErrorCount == 0
	return rep
}

func validateWireSpec(w WireSpec) error {
	if !isFinite(w.LengthM) || w.LengthM < 0 || w.LengthM > maxWireLengthM {
		return fmt.Errorf("wire %q has invalid length_m %.4f", w.ID, w.LengthM)
	}
	if !isFinite(w.CurrentA) || w.CurrentA < 0 || w.CurrentA > maxWireCurrentA {
		return fmt.Errorf("wire %q has invalid current_a %.4f", w.ID, w.CurrentA)
	}
	if !isFinite(w.NominalVoltV) || w.NominalVoltV <= 0 || w.NominalVoltV > maxWireVoltV {
		return fmt.Errorf("wire %q has invalid nominal_volt_v %.4f", w.ID, w.NominalVoltV)
	}
	if !isFinite(w.SeparationMM) || w.SeparationMM < 0 || w.SeparationMM > maxWireSepMM {
		return fmt.Errorf("wire %q has invalid separation_mm %.4f", w.ID, w.SeparationMM)
	}
	return nil
}
