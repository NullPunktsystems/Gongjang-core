//go:build !linux || !cgo

package gpuvk

import (
	"image"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

// Renderer is a stub when built without Linux CGo support (e.g. CGO_ENABLED=0).
type Renderer struct{}

// Available always returns false on non-Linux or CGO_ENABLED=0 builds.
func Available() bool { return false }

// New always returns ErrUnavailable on non-Linux or CGO_ENABLED=0 builds.
func New() (*Renderer, error) {
	return nil, ErrUnavailable
}

// DeviceName returns an empty string on stub builds.
func (r *Renderer) DeviceName() string { return "" }

// DriverInfo returns an empty string on stub builds.
func (r *Renderer) DriverInfo() string { return "" }

// StatusLabel returns an empty string on stub builds.
func (r *Renderer) StatusLabel() string { return "" }

// PathTraceSampleCount returns 0 on stub builds.
func (r *Renderer) PathTraceSampleCount() int { return 0 }

// ResetPathTraceAccum is a no-op on stub builds.
func (r *Renderer) ResetPathTraceAccum() {}

// SetViewportShadingMode is a no-op on stub builds.
func (r *Renderer) SetViewportShadingMode(ViewportShadingMode) {}

// ViewportShadingMode returns ShadingCADWithEdges on stub builds.
func (r *Renderer) ViewportShadingMode() ViewportShadingMode { return ShadingCADWithEdges }

// Render returns ErrUnavailable on stub builds.
func (r *Renderer) Render(dst *image.RGBA, s *scene.Scene, opts swrast.Options, sceneVersion uint64) (*image.RGBA, error) {
	return nil, ErrUnavailable
}

// PickAt returns (0, 0) on stub builds.
func (r *Renderer) PickAt(x, y int) (uint32, uint32) {
	return 0, 0
}

// PickRect returns nil on stub builds.
func (r *Renderer) PickRect(x0, y0, x1, y1 int) ([]uint32, int, int) {
	return nil, 0, 0
}

// MemoryStats returns zero stats on stub builds.
func (r *Renderer) MemoryStats() MemoryStats { return MemoryStats{} }

// ExportResolveImage always returns (zero, false) on stub builds.
func (r *Renderer) ExportResolveImage() (ExportedImage, bool) { return ExportedImage{}, false }

// ExportDMABUF always returns (zero, false) on stub builds.
func (r *Renderer) ExportDMABUF() (ExportedDMABUF, bool) { return ExportedDMABUF{}, false }

// RenderGPU returns ErrUnavailable on stub builds.
func (r *Renderer) RenderGPU(s *scene.Scene, opts swrast.Options, sceneVersion uint64) (ExportedImage, error) {
	return ExportedImage{}, ErrUnavailable
}

// Close is a no-op on stub builds.
func (r *Renderer) Close() error { return nil }
