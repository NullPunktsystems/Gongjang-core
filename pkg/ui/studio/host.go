// Package studio provides a domain-agnostic photorealistic PBR / Live GPU
// Path-Tracing, inline Cycles preview, and 360-degree MP4 turntable UI panel.
package studio

import (
	"image"
	"math"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/appbase"
)

// LiveRTMaxSamples caps progressive GPU path-tracing accumulation per idle camera pose.
const LiveRTMaxSamples = 64

// LightingPreset describes a named Cycles / Studio lighting rig preset.
type LightingPreset struct {
	ID    string
	Label string
}

// DefaultLightingPresets returns the 4 standard domain-agnostic Studio lighting presets.
func DefaultLightingPresets() [4]LightingPreset {
	return [4]LightingPreset{
		{ID: "studio_dark", Label: "Studio Dark"},
		{ID: "daylight", Label: "Daylight"},
		{ID: "sunset", Label: "Sunset"},
		{ID: "xray_cutaway", Label: "X-Ray"},
	}
}

// FinishPreset describes an optional surface finish or livery preset exposed in the control strip.
type FinishPreset struct {
	ID    string
	Label string
}

// RenderConfig configures an offline Cycles studio render dispatched to the host.
type RenderConfig struct {
	PresetID  string
	Width     int
	Height    int
	Samples   int
	Camera    camera.State
	HasCamera bool
	Denoise   bool
}

// TurntableConfig configures a 360-degree MP4 turntable export dispatched to the host.
type TurntableConfig struct {
	PresetID  string
	Width     int
	Height    int
	Samples   int
	FPS       int
	DurationS float64
	Camera    camera.State
	HasCamera bool
	OutPath   string
}

// DefaultTurntableConfig returns standard 1080p 30fps 8s turntable settings.
func DefaultTurntableConfig() TurntableConfig {
	return TurntableConfig{
		PresetID:  "studio_dark",
		Width:     1920,
		Height:    1080,
		Samples:   64,
		FPS:       30,
		DurationS: 8.0,
	}
}

// TurntableSnapshot reports in-flight turntable export progress.
type TurntableSnapshot struct {
	Running     bool
	Frame       int
	TotalFrames int
}

// CyclesSnapshot reports in-flight or completed offline Cycles render state.
type CyclesSnapshot struct {
	Running  bool
	PresetID string
	Preview  *image.RGBA
	Status   string
	Err      string
}

// Host abstracts the host application controller so pkg/ui/studio remains
// 100% domain-agnostic across CAD applications.
type Host interface {
	Scene() *scene.Scene
	SceneWithFocus(sc *scene.Scene) *scene.Scene
	SceneVersion() uint64

	StudioRenderAllowed() bool
	NotifyLicenseRequired(scope, message string)
	RequestLicenseModal()

	IsCyclesOverlayOpen() bool
	CloseCyclesOverlay()
	CyclesSnapshot() CyclesSnapshot
	StartCyclesRender(cfg RenderConfig)
	CancelCyclesRender()

	TurntableSnapshot() TurntableSnapshot
	StartTurntableExport(cfg TurntableConfig)
	CancelTurntableExport()

	FinishPresets() []FinishPreset
	ActiveFinish() (id, label string)
	ApplyFinishPreset(id string)

	LightingPresets() [4]LightingPreset
	ExportFilePrefix() string

	LogConsole(tag, format string, args ...any)
	PushToast(level appbase.ToastSeverity, message string, ttl time.Duration)
	MarkDirty()
}

// IsFiniteCamera reports whether all camera pose fields are finite and valid.
func IsFiniteCamera(cam camera.State) bool {
	vals := [7]float64{
		cam.Target.X, cam.Target.Y, cam.Target.Z,
		cam.YawRad, cam.PitchRad, cam.Distance, cam.FOVDeg,
	}
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return cam.Distance > 0 && cam.FOVDeg > 0 && cam.FOVDeg < 180
}
