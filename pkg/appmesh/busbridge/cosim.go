package busbridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/appmesh"
)

const (
	// TopicApertureHarnessV1 streams 3D wire harness bundles & board footprints
	// from electronics/harness tools into vehicle CAD apps.
	TopicApertureHarnessV1 = "aperture-harness/v1"
	// TopicAirframeEnvV1 streams live avionics/equipment bay envelopes, operating
	// conditions, and 28V bus load into electronics/thermal tools.
	TopicAirframeEnvV1 = "airframe-env/v1"
	// TopicHILTelemetryV1 carries closed-loop Virtual Firmware HIL packets between
	// virtual benches and 6-DOF vehicle Iron-Birds.
	TopicHILTelemetryV1 = "hil-telemetry/v1"

	// HILDirectionTraceToAperture indicates actuator PWM/CAN commands & fault state from electronics bench.
	HILDirectionTraceToAperture = "trace_to_aperture"
	// HILDirectionApertureToTrace indicates 6-DOF vehicle & bus sensor telemetry from vehicle sim.
	HILDirectionApertureToTrace = "aperture_to_trace"

	maxHarnessBoards    = 256
	maxHarnessBundles   = 1024
	maxBundleWaypoints  = 512
	maxPayloadEntityLen = 128
)

// HarnessVec3MM is a 3D vehicle coordinate in millimeters.
type HarnessVec3MM struct {
	X float64 `json:"x_mm"`
	Y float64 `json:"y_mm"`
	Z float64 `json:"z_mm"`
}

// HarnessEulerDeg is a 3D board mounting orientation in degrees.
type HarnessEulerDeg struct {
	Roll  float64 `json:"roll_deg"`
	Pitch float64 `json:"pitch_deg"`
	Yaw   float64 `json:"yaw_deg"`
}

// AirframeBoardMount describes a board's 3D bay placement for CAD integration.
type AirframeBoardMount struct {
	BoardID        string          `json:"board_id"`
	Name           string          `json:"name"`
	BayID          string          `json:"bay_id"`
	PositionMM     HarnessVec3MM   `json:"position_mm"`
	OrientationDeg HarnessEulerDeg `json:"orientation_deg"`
	MassG          float64         `json:"mass_g"`
	ConnectorCount int             `json:"connector_count"`
}

// AirframeBundle3D describes one routed 3D cable bundle for vehicle packaging.
type AirframeBundle3D struct {
	LinkID          string          `json:"link_id"`
	HarnessID       string          `json:"harness_id"`
	BundleID        string          `json:"bundle_id"`
	FromBoardID     string          `json:"from_board_id"`
	FromConnectorID string          `json:"from_connector_id"`
	ToBoardID       string          `json:"to_board_id"`
	ToConnectorID   string          `json:"to_connector_id"`
	Protocol        string          `json:"protocol"`
	SignalClass     string          `json:"signal_class"`
	AWG             int             `json:"awg"`
	ConductorCount  int             `json:"conductor_count"`
	Shielded        bool            `json:"shielded"`
	LengthMM        float64         `json:"length_mm"`
	OuterDiameterMM float64         `json:"outer_diameter_mm"`
	MinBendRadiusMM float64         `json:"min_bend_radius_mm"`
	MassG           float64         `json:"mass_g"`
	Waypoints3D     []HarnessVec3MM `json:"waypoints_3d"`
}

// AirframeHarnessPayload is the versioned aperture-harness/v1 wire contract.
type AirframeHarnessPayload struct {
	SchemaVersion     string               `json:"schema_version"`
	SystemID          string               `json:"system_id"`
	SystemName        string               `json:"system_name"`
	Vehicle           string               `json:"vehicle"`
	TotalSystemMassG  float64              `json:"total_system_mass_g"`
	TotalHarnessMassG float64              `json:"total_harness_mass_g"`
	Boards            []AirframeBoardMount `json:"boards"`
	Bundles           []AirframeBundle3D   `json:"bundles"`
}

// AirframeEnvPayload is the versioned airframe-env/v1 wire contract driving
// live altitude/airflow thermal PDE and 3D bay roof clash checks.
type AirframeEnvPayload struct {
	SchemaVersion   string  `json:"schema_version"`
	AircraftID      string  `json:"aircraft_id"`
	AircraftName    string  `json:"aircraft_name,omitempty"`
	BayID           string  `json:"bay_id,omitempty"`
	BayLengthMM     float64 `json:"bay_length_mm"`
	BayWidthMM      float64 `json:"bay_width_mm"`
	BayRoofHeightMM float64 `json:"bay_roof_height_mm"`
	AltitudeKM      float64 `json:"altitude_km"`
	Mach            float64 `json:"mach"`
	AmbientTempC    float64 `json:"ambient_temp_c"`
	BayAirflowMPS   float64 `json:"bay_airflow_mps"`
	GLoad           float64 `json:"g_load"`
	BusCurrentA     float64 `json:"bus_current_a"`
	TimestampUnixMS int64   `json:"timestamp_unix_ms,omitempty"`
}

// HILTelemetryPayload is the versioned hil-telemetry/v1 wire contract exchanged
// between virtual firmware benches and 6-DOF vehicle Iron-Birds.
type HILTelemetryPayload struct {
	SchemaVersion string `json:"schema_version"`
	Direction     string `json:"direction"`
	SourceApp     string `json:"source_app"`
	BoardID       string `json:"board_id"`
	Arch          string `json:"arch,omitempty"`
	Seq           uint64 `json:"seq,omitempty"`

	// Electronics bench -> vehicle Iron-Bird actuator commands & fault state.
	Throttle      float64 `json:"throttle"`
	Aileron       float64 `json:"aileron"`
	Elevator      float64 `json:"elevator"`
	Rudder        float64 `json:"rudder"`
	FaultActive   bool    `json:"fault_active"`
	FaultKind     string  `json:"fault_kind,omitempty"`
	PeakJunctionC float64 `json:"peak_junction_c"`
	PeakCurrentA  float64 `json:"peak_current_a,omitempty"`

	// Vehicle Iron-Bird -> electronics bench 6-DOF sensor feedback.
	AltitudeM   float64 `json:"altitude_m"`
	AirspeedMPS float64 `json:"airspeed_mps"`
	PitchDeg    float64 `json:"pitch_deg"`
	RollDeg     float64 `json:"roll_deg"`
	YawRateDPS  float64 `json:"yaw_rate_dps"`
	BusVoltageV float64 `json:"bus_voltage_v"`
	BayTempC    float64 `json:"bay_temp_c"`
}

func isFiniteVal(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// ValidateHarnessPayload checks finite physical bounds on an aperture-harness/v1 payload.
func ValidateHarnessPayload(p *AirframeHarnessPayload) error {
	if p == nil {
		return errors.New("busbridge: nil harness payload")
	}
	if p.SchemaVersion == "" {
		p.SchemaVersion = TopicApertureHarnessV1
	}
	if p.SchemaVersion != TopicApertureHarnessV1 {
		return fmt.Errorf("busbridge: unsupported harness schema %q", p.SchemaVersion)
	}
	if strings.TrimSpace(p.SystemID) == "" {
		return errors.New("busbridge: harness system_id is required")
	}
	if len(p.SystemID) > maxPayloadEntityLen {
		return errors.New("busbridge: harness system_id too long")
	}
	if !isFiniteVal(p.TotalHarnessMassG) || p.TotalHarnessMassG < 0 ||
		!isFiniteVal(p.TotalSystemMassG) || p.TotalSystemMassG < 0 {
		return errors.New("busbridge: non-finite or negative harness mass")
	}
	if len(p.Boards) > maxHarnessBoards {
		return fmt.Errorf("busbridge: harness board count %d exceeds limit %d", len(p.Boards), maxHarnessBoards)
	}
	if len(p.Bundles) > maxHarnessBundles {
		return fmt.Errorf("busbridge: harness bundle count %d exceeds limit %d", len(p.Bundles), maxHarnessBundles)
	}
	for i, b := range p.Boards {
		if !isFiniteVal(b.PositionMM.X) || !isFiniteVal(b.PositionMM.Y) || !isFiniteVal(b.PositionMM.Z) ||
			!isFiniteVal(b.OrientationDeg.Roll) || !isFiniteVal(b.OrientationDeg.Pitch) || !isFiniteVal(b.OrientationDeg.Yaw) ||
			!isFiniteVal(b.MassG) || b.MassG < 0 {
			return fmt.Errorf("busbridge: invalid board[%d] geometry or mass", i)
		}
	}
	for i, bun := range p.Bundles {
		if !isFiniteVal(bun.LengthMM) || bun.LengthMM < 0 ||
			!isFiniteVal(bun.OuterDiameterMM) || bun.OuterDiameterMM < 0 ||
			!isFiniteVal(bun.MinBendRadiusMM) || bun.MinBendRadiusMM < 0 ||
			!isFiniteVal(bun.MassG) || bun.MassG < 0 {
			return fmt.Errorf("busbridge: invalid bundle[%d] scalar bounds", i)
		}
		if len(bun.Waypoints3D) > maxBundleWaypoints {
			return fmt.Errorf("busbridge: bundle[%d] waypoint count %d exceeds limit %d", i, len(bun.Waypoints3D), maxBundleWaypoints)
		}
		for j, pt := range bun.Waypoints3D {
			if !isFiniteVal(pt.X) || !isFiniteVal(pt.Y) || !isFiniteVal(pt.Z) {
				return fmt.Errorf("busbridge: bundle[%d] waypoint[%d] non-finite", i, j)
			}
		}
	}
	return nil
}

// ValidateAirframeEnv checks finite physical bounds on an airframe-env/v1 payload.
func ValidateAirframeEnv(env *AirframeEnvPayload) error {
	if env == nil {
		return errors.New("busbridge: nil airframe env payload")
	}
	if env.SchemaVersion == "" {
		env.SchemaVersion = TopicAirframeEnvV1
	}
	if env.SchemaVersion != TopicAirframeEnvV1 {
		return fmt.Errorf("busbridge: unsupported airframe env schema %q", env.SchemaVersion)
	}
	if !isFiniteVal(env.BayLengthMM) || env.BayLengthMM <= 0 || env.BayLengthMM > 50000 ||
		!isFiniteVal(env.BayWidthMM) || env.BayWidthMM <= 0 || env.BayWidthMM > 50000 ||
		!isFiniteVal(env.BayRoofHeightMM) || env.BayRoofHeightMM <= 0 || env.BayRoofHeightMM > 10000 {
		return errors.New("busbridge: invalid bay envelope dimensions")
	}
	if !isFiniteVal(env.AltitudeKM) || env.AltitudeKM < -1.0 || env.AltitudeKM > 120.0 {
		return errors.New("busbridge: altitude_km out of range")
	}
	if !isFiniteVal(env.Mach) || env.Mach < 0 || env.Mach > 25.0 {
		return errors.New("busbridge: mach out of range")
	}
	if !isFiniteVal(env.AmbientTempC) || env.AmbientTempC < -120.0 || env.AmbientTempC > 250.0 {
		return errors.New("busbridge: ambient_temp_c out of range")
	}
	if !isFiniteVal(env.BayAirflowMPS) || env.BayAirflowMPS < 0 || env.BayAirflowMPS > 200.0 {
		return errors.New("busbridge: bay_airflow_mps out of range")
	}
	if !isFiniteVal(env.GLoad) || env.GLoad < -20.0 || env.GLoad > 40.0 {
		return errors.New("busbridge: g_load out of range")
	}
	if !isFiniteVal(env.BusCurrentA) || env.BusCurrentA < 0 || env.BusCurrentA > 2000.0 {
		return errors.New("busbridge: bus_current_a out of range")
	}
	return nil
}

// ValidateHILTelemetry checks finite physical bounds on a hil-telemetry/v1 packet.
func ValidateHILTelemetry(pkt *HILTelemetryPayload) error {
	if pkt == nil {
		return errors.New("busbridge: nil hil telemetry packet")
	}
	if pkt.SchemaVersion == "" {
		pkt.SchemaVersion = TopicHILTelemetryV1
	}
	if pkt.SchemaVersion != TopicHILTelemetryV1 {
		return fmt.Errorf("busbridge: unsupported hil telemetry schema %q", pkt.SchemaVersion)
	}
	if pkt.Direction != HILDirectionTraceToAperture && pkt.Direction != HILDirectionApertureToTrace {
		return fmt.Errorf("busbridge: invalid hil direction %q", pkt.Direction)
	}
	vals := []float64{
		pkt.Throttle, pkt.Aileron, pkt.Elevator, pkt.Rudder,
		pkt.PeakJunctionC, pkt.PeakCurrentA,
		pkt.AltitudeM, pkt.AirspeedMPS, pkt.PitchDeg, pkt.RollDeg,
		pkt.YawRateDPS, pkt.BusVoltageV, pkt.BayTempC,
	}
	for _, v := range vals {
		if !isFiniteVal(v) {
			return errors.New("busbridge: non-finite value in hil telemetry")
		}
	}
	if pkt.Throttle < -0.1 || pkt.Throttle > 1.5 ||
		pkt.Aileron < -1.5 || pkt.Aileron > 1.5 ||
		pkt.Elevator < -1.5 || pkt.Elevator > 1.5 ||
		pkt.Rudder < -1.5 || pkt.Rudder > 1.5 {
		return errors.New("busbridge: actuator command out of bounds")
	}
	return nil
}

// CloneHarnessPayload returns a deep copy of p.
func CloneHarnessPayload(p AirframeHarnessPayload) AirframeHarnessPayload {
	out := p
	if len(p.Boards) > 0 {
		out.Boards = make([]AirframeBoardMount, len(p.Boards))
		copy(out.Boards, p.Boards)
	}
	if len(p.Bundles) > 0 {
		out.Bundles = make([]AirframeBundle3D, len(p.Bundles))
		for i, b := range p.Bundles {
			bc := b
			if len(b.Waypoints3D) > 0 {
				bc.Waypoints3D = make([]HarnessVec3MM, len(b.Waypoints3D))
				copy(bc.Waypoints3D, b.Waypoints3D)
			}
			out.Bundles[i] = bc
		}
	}
	return out
}

func payloadSHA256(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (lm *LiveMesh) registerCosimHandlers() {
	lm.node.OnStateUpdate(TopicApertureHarnessV1, func(upd appmesh.StateUpdate) {
		var payload AirframeHarnessPayload
		if err := json.Unmarshal(upd.Payload, &payload); err != nil {
			return
		}
		if err := ValidateHarnessPayload(&payload); err != nil {
			return
		}
		hash, err := payloadSHA256(payload)
		if err != nil {
			return
		}
		cloned := CloneHarnessPayload(payload)

		lm.mu.Lock()
		if lm.lastHarnessHash == hash {
			lm.mu.Unlock()
			return
		}
		lm.lastHarnessHash = hash
		lm.latestHarness = cloned
		lm.hasHarness = true
		cb := lm.onHarnessLive
		lm.mu.Unlock()

		if cb != nil {
			cb(CloneHarnessPayload(cloned))
		}
	})

	lm.node.OnStateUpdate(TopicAirframeEnvV1, func(upd appmesh.StateUpdate) {
		var env AirframeEnvPayload
		if err := json.Unmarshal(upd.Payload, &env); err != nil {
			return
		}
		if err := ValidateAirframeEnv(&env); err != nil {
			return
		}
		hash, err := payloadSHA256(env)
		if err != nil {
			return
		}

		lm.mu.Lock()
		if lm.lastEnvHash == hash {
			lm.mu.Unlock()
			return
		}
		lm.lastEnvHash = hash
		lm.latestEnv = env
		lm.hasEnv = true
		cb := lm.onEnvLive
		lm.mu.Unlock()

		if cb != nil {
			cb(env)
		}
	})

	lm.node.OnStateUpdate(TopicHILTelemetryV1, func(upd appmesh.StateUpdate) {
		var pkt HILTelemetryPayload
		if err := json.Unmarshal(upd.Payload, &pkt); err != nil {
			return
		}
		if err := ValidateHILTelemetry(&pkt); err != nil {
			return
		}
		// Echo guard: ignore packets originating from our own app or matching our outbound direction.
		if strings.EqualFold(pkt.SourceApp, lm.appID) {
			return
		}
		if strings.EqualFold(lm.appID, "trace") && pkt.Direction == HILDirectionTraceToAperture {
			return
		}
		if strings.EqualFold(lm.appID, "aperture") && pkt.Direction == HILDirectionApertureToTrace {
			return
		}

		lm.mu.Lock()
		lm.latestHIL = pkt
		lm.hasHIL = true
		cb := lm.onHILLive
		lm.mu.Unlock()

		if cb != nil {
			cb(pkt)
		}
	})
}

// SetHarnessLiveHandler registers a callback triggered when a peer publishes an
// aperture-harness/v1 3D wire bundle payload.
func (lm *LiveMesh) SetHarnessLiveHandler(fn func(AirframeHarnessPayload)) {
	if lm == nil {
		return
	}
	lm.mu.Lock()
	lm.onHarnessLive = fn
	lm.mu.Unlock()
}

// SetAirframeEnvHandler registers a callback triggered when an airframe-env/v1 update arrives.
func (lm *LiveMesh) SetAirframeEnvHandler(fn func(AirframeEnvPayload)) {
	if lm == nil {
		return
	}
	lm.mu.Lock()
	lm.onEnvLive = fn
	lm.mu.Unlock()
}

// SetHILTelemetryHandler registers a callback triggered when a peer streams a
// hil-telemetry/v1 packet.
func (lm *LiveMesh) SetHILTelemetryHandler(fn func(HILTelemetryPayload)) {
	if lm == nil {
		return
	}
	lm.mu.Lock()
	lm.onHILLive = fn
	lm.mu.Unlock()
}

// PublishAirframeHarness broadcasts a validated aperture-harness/v1 payload.
func (lm *LiveMesh) PublishAirframeHarness(ctx context.Context, payload AirframeHarnessPayload) error {
	if lm == nil || lm.node == nil {
		return errors.New("busbridge: live mesh not active")
	}
	if payload.SchemaVersion == "" {
		payload.SchemaVersion = TopicApertureHarnessV1
	}
	if err := ValidateHarnessPayload(&payload); err != nil {
		return err
	}
	lm.mu.Lock()
	lm.latestHarness = CloneHarnessPayload(payload)
	lm.hasHarness = true
	lm.mu.Unlock()
	_, err := lm.node.PublishState(ctx, TopicApertureHarnessV1, payload.SystemID, payload)
	return err
}

// PublishAirframeHarnessJSON validates raw JSON and broadcasts it over aperture-harness/v1.
func (lm *LiveMesh) PublishAirframeHarnessJSON(ctx context.Context, rawJSON []byte) error {
	var payload AirframeHarnessPayload
	if err := json.Unmarshal(rawJSON, &payload); err != nil {
		return fmt.Errorf("busbridge: parse airframe harness json: %w", err)
	}
	return lm.PublishAirframeHarness(ctx, payload)
}

// PublishAirframeEnv broadcasts a validated airframe-env/v1 payload.
func (lm *LiveMesh) PublishAirframeEnv(ctx context.Context, env AirframeEnvPayload) error {
	if lm == nil || lm.node == nil {
		return errors.New("busbridge: live mesh not active")
	}
	if env.SchemaVersion == "" {
		env.SchemaVersion = TopicAirframeEnvV1
	}
	if env.TimestampUnixMS == 0 {
		env.TimestampUnixMS = time.Now().UnixMilli()
	}
	if err := ValidateAirframeEnv(&env); err != nil {
		return err
	}
	entityID := strings.TrimSpace(env.AircraftID)
	if entityID == "" {
		entityID = "aperture-airframe"
	}
	lm.mu.Lock()
	lm.latestEnv = env
	lm.hasEnv = true
	lm.mu.Unlock()
	_, err := lm.node.PublishState(ctx, TopicAirframeEnvV1, entityID, env)
	return err
}

// PublishHILTelemetry broadcasts a validated hil-telemetry/v1 packet.
func (lm *LiveMesh) PublishHILTelemetry(ctx context.Context, pkt HILTelemetryPayload) error {
	if lm == nil || lm.node == nil {
		return errors.New("busbridge: live mesh not active")
	}
	if pkt.SchemaVersion == "" {
		pkt.SchemaVersion = TopicHILTelemetryV1
	}
	if pkt.SourceApp == "" {
		pkt.SourceApp = lm.appID
	}
	if pkt.Direction == "" {
		if strings.EqualFold(lm.appID, "trace") {
			pkt.Direction = HILDirectionTraceToAperture
		} else {
			pkt.Direction = HILDirectionApertureToTrace
		}
	}
	if err := ValidateHILTelemetry(&pkt); err != nil {
		return err
	}
	entityID := strings.TrimSpace(pkt.BoardID)
	if entityID == "" {
		entityID = "fc_primary_01"
	}
	_, err := lm.node.PublishState(ctx, TopicHILTelemetryV1, entityID, pkt)
	return err
}

// LatestHarness returns the most recently published or received aperture-harness/v1 payload.
func (lm *LiveMesh) LatestHarness() (AirframeHarnessPayload, bool) {
	if lm == nil {
		return AirframeHarnessPayload{}, false
	}
	lm.mu.RLock()
	defer lm.mu.RUnlock()
	if !lm.hasHarness {
		return AirframeHarnessPayload{}, false
	}
	return CloneHarnessPayload(lm.latestHarness), true
}

// LatestAirframeEnv returns the most recently published or received airframe-env/v1 payload.
func (lm *LiveMesh) LatestAirframeEnv() (AirframeEnvPayload, bool) {
	if lm == nil {
		return AirframeEnvPayload{}, false
	}
	lm.mu.RLock()
	defer lm.mu.RUnlock()
	return lm.latestEnv, lm.hasEnv
}

// LatestHILTelemetry returns the most recently received hil-telemetry/v1 packet.
func (lm *LiveMesh) LatestHILTelemetry() (HILTelemetryPayload, bool) {
	if lm == nil {
		return HILTelemetryPayload{}, false
	}
	lm.mu.RLock()
	defer lm.mu.RUnlock()
	return lm.latestHIL, lm.hasHIL
}
