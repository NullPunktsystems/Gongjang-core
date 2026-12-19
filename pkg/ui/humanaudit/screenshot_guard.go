package humanaudit

import "fmt"

const (
	// MinViewportDim is the minimum allowed QA viewport dimension (px).
	MinViewportDim = 64
	// MaxViewportDim is the maximum allowed QA viewport dimension (px).
	MaxViewportDim = 4096
)

// ValidateViewportDims validates QA viewport dimensions against [MinViewportDim, MaxViewportDim].
// Zero values fall back to defaultW / defaultH.
func ValidateViewportDims(w, h, defaultW, defaultH int) (int, int, error) {
	if w == 0 {
		w = defaultW
	}
	if h == 0 {
		h = defaultH
	}
	if w < MinViewportDim || w > MaxViewportDim || h < MinViewportDim || h > MaxViewportDim {
		return 0, 0, fmt.Errorf("humanaudit: viewport dimensions %dx%d out of allowed range [%d..%d]", w, h, MinViewportDim, MaxViewportDim)
	}
	return w, h, nil
}

// SanitizeCameraSnapshot replaces any non-finite camera fields with 0 for safe JSON encoding.
func SanitizeCameraSnapshot(c CameraSnapshot) CameraSnapshot {
	c.Distance = SanitizeFinite(c.Distance)
	c.YawDeg = SanitizeFinite(c.YawDeg)
	c.PitchDeg = SanitizeFinite(c.PitchDeg)
	c.Target.X = SanitizeFinite(c.Target.X)
	c.Target.Y = SanitizeFinite(c.Target.Y)
	c.Target.Z = SanitizeFinite(c.Target.Z)
	return c
}
