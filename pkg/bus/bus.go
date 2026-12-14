// Package bus implements gongjang-core's local Unix Domain Socket instant
// cross-app IPC broker and client. It enables sub-millisecond pub/sub events,
// direct app-to-app RPC routing, app discovery, and SHA-256 content-addressed
// live artifact sharing (such as .np-board packages) across all apps launched
// by the gongjang core binary.
package bus

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// EnvBusSocket is injected into launched apps by the gongjang launcher.
	EnvBusSocket = "GONGJANG_BUS_SOCK"

	// MaxMessageBytes caps a single NDJSON bus frame (16 MiB).
	MaxMessageBytes = 16 * 1024 * 1024

	// Well-known cross-app pub/sub topics.
	TopicAppOnline      = "app.online"
	TopicAppOffline     = "app.offline"
	TopicArtifactUpdate = "artifact.updated"
	TopicSensorFrame    = "sim.sensor_frame"
	TopicActuatorCmd    = "sim.actuator_cmd"
	TopicThermalAlert   = "sim.thermal_alert"
)

var (
	ErrNotConnected     = errors.New("bus: client not connected")
	ErrTargetNotFound   = errors.New("bus: target app not registered")
	ErrArtifactNotFound = errors.New("bus: artifact not found")
	ErrInvalidAppID     = errors.New("bus: app_id must be non-empty")
)

// AppInfo identifies a connected engineering app on the core bus.
type AppInfo struct {
	AppID        string    `json:"app_id"`
	DisplayName  string    `json:"display_name"`
	Version      string    `json:"version"`
	PID          int       `json:"pid"`
	Capabilities []string  `json:"capabilities,omitempty"`
	ConnectedAt  time.Time `json:"connected_at"`
}

// Artifact holds a shared, SHA-256 content-addressed live artifact exchanged
// between apps (e.g., .np-board PCB packages or .np-assembly rigs).
type Artifact struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"` // e.g. "np-board", "np-assembly", "controller-script"
	OwnerAppID  string          `json:"owner_app_id"`
	Revision    int64           `json:"revision"`
	SHA256      string          `json:"sha256"`
	UpdatedAt   time.Time       `json:"updated_at"`
	PayloadJSON json.RawMessage `json:"payload_json"`
}

// ComputePayloadDigest returns the lowercase hex SHA-256 of raw JSON bytes.
func ComputePayloadDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Envelope is the single NDJSON wire frame exchanged over the Unix bus socket.
type Envelope struct {
	Kind      string          `json:"kind"` // register|list_apps|ping|subscribe|publish|rpc_call|rpc_result|share_artifact|get_artifact|event|ack|error
	ReqID     string          `json:"req_id,omitempty"`
	FromApp   string          `json:"from_app,omitempty"`
	TargetApp string          `json:"target_app,omitempty"`
	Topic     string          `json:"topic,omitempty"`
	Method    string          `json:"method,omitempty"`
	Error     string          `json:"error,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	SentAtNS  int64           `json:"sent_at_ns,omitempty"`
}

// DefaultSocketPath resolves the local user-owned Unix domain socket path for
// the gongjang core bus (honoring GONGJANG_BUS_SOCK and XDG_RUNTIME_DIR).
func DefaultSocketPath() string {
	if env := strings.TrimSpace(os.Getenv(EnvBusSocket)); env != "" {
		return env
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" {
		return filepath.Join(xdg, "gongjang", "bus.sock")
	}
	if uid := os.Getuid(); uid >= 0 {
		return filepath.Join(os.TempDir(), fmt.Sprintf("gongjang-%d", uid), "bus.sock")
	}
	return filepath.Join(os.TempDir(), "gongjang-local", "bus.sock")
}
