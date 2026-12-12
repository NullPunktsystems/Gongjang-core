package cycles

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
)

const (
	defaultWidth   = 1280
	defaultHeight  = 720
	minDim         = 320
	maxDim         = 3840
	defaultSamples = 64
	minSamples     = 16
	maxSamples     = 512

	// DefaultPreset is used when Options.Preset is empty.
	DefaultPreset = "studio_dark"
)

// ErrInvalidOptions wraps every option validation failure.
var ErrInvalidOptions = errors.New("cycles: invalid render options")

// Options configures a headless Cycles render.
type Options struct {
	Width   int
	Height  int
	Samples int
	Camera  camera.State
	Preset  string // studio preset ID; see Presets
	Device  string // see Backends
	OutPath string // destination PNG; a temp file is used when empty
	Denoise bool
}

// DefaultOptions returns 1280x720 studio_dark options with denoising.
func DefaultOptions() Options {
	return Options{
		Width:   defaultWidth,
		Height:  defaultHeight,
		Samples: defaultSamples,
		Camera:  camera.DefaultIso(),
		Preset:  DefaultPreset,
		Device:  "auto",
		Denoise: true,
	}
}

// ValidateOptions normalizes defaults and clamps ranges, rejecting negative or
// oversized dimensions, unknown presets/devices, and unsafe output paths.
func ValidateOptions(opts Options) (Options, error) {
	out := opts
	if out.Width < 0 || out.Height < 0 {
		return Options{}, fmt.Errorf("%w: negative dimensions %dx%d", ErrInvalidOptions, out.Width, out.Height)
	}
	if out.Width > maxDim || out.Height > maxDim {
		return Options{}, fmt.Errorf("%w: dimensions %dx%d exceed maximum %d", ErrInvalidOptions, out.Width, out.Height, maxDim)
	}
	out.Width = clampDim(out.Width, defaultWidth)
	out.Height = clampDim(out.Height, defaultHeight)

	switch {
	case out.Samples < 0:
		return Options{}, fmt.Errorf("%w: negative samples %d", ErrInvalidOptions, out.Samples)
	case out.Samples == 0:
		out.Samples = defaultSamples
	default:
		out.Samples = min(max(out.Samples, minSamples), maxSamples)
	}

	if out.Preset == "" {
		out.Preset = DefaultPreset
	}
	if _, err := LookupPreset(out.Preset); err != nil {
		return Options{}, err
	}

	out.Device = strings.ToLower(strings.TrimSpace(out.Device))
	if out.Device == "" {
		out.Device = "auto"
	}
	if _, err := Backends(out.Device); err != nil {
		return Options{}, err
	}

	if out.OutPath != "" {
		p, err := validateOutPath(out.OutPath)
		if err != nil {
			return Options{}, err
		}
		out.OutPath = p
	}
	return out, nil
}

func clampDim(v, def int) int {
	if v == 0 {
		return def
	}
	return max(v, minDim)
}

func validateOutPath(p string) (string, error) {
	if strings.ContainsAny(p, "\x00\r\n") {
		return "", fmt.Errorf("%w: output path contains control characters", ErrInvalidOptions)
	}
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: output path traversal rejected: %q", ErrInvalidOptions, p)
		}
	}
	cleaned := filepath.Clean(p)
	if cleaned == "." || cleaned == string(filepath.Separator) {
		return "", fmt.Errorf("%w: output path must name a file: %q", ErrInvalidOptions, p)
	}
	if strings.ToLower(filepath.Ext(cleaned)) != ".png" {
		return "", fmt.Errorf("%w: output path must end in .png: %q", ErrInvalidOptions, p)
	}
	return cleaned, nil
}

// CameraParams is the exact world-space camera transferred to Blender.
type CameraParams struct {
	Eye        math3d.Vec3 `json:"eye"`
	Target     math3d.Vec3 `json:"target"`
	Right      math3d.Vec3 `json:"right"`
	Up         math3d.Vec3 `json:"up"`
	Forward    math3d.Vec3 `json:"forward"`
	FOVDeg     float64     `json:"fov_deg"`
	OrthoHalfH float64     `json:"ortho_half_h"`
	Near       float64     `json:"near"`
	Far        float64     `json:"far"`
	IsOrtho    bool        `json:"is_ortho"`
}

// ResolveCamera computes camera parameters from cam, auto-fitting to bbox when
// the camera has no distance set.
func ResolveCamera(cam camera.State, bbox math3d.BBox3, width, height int) CameraParams {
	if cam.Distance <= 0 && cam.OrthoHalfH <= 0 {
		cam = camera.DefaultIso()
		if !bbox.IsEmpty() {
			cam.FitBBoxAspect(bbox, float64(width)/float64(max(height, 1)))
		}
	}
	if cam.FOVDeg <= 1.0 {
		cam.FOVDeg = 38.0
	}
	if cam.OrthoHalfH <= 0 {
		cam.OrthoHalfH = 8.0
	}
	near := cam.Near
	if near <= 0 {
		near = 0.05
	}
	far := cam.Far
	if far <= near+1.0 {
		far = 5000.0
	}
	right, up, fwd := cam.Basis()
	return CameraParams{
		Eye: cam.Eye(), Target: cam.Target, Right: right, Up: up, Forward: fwd,
		FOVDeg: cam.FOVDeg, OrthoHalfH: cam.OrthoHalfH, Near: near, Far: far,
		IsOrtho: cam.Proj == camera.Orthographic,
	}
}
