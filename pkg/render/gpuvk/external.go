package gpuvk

import "image"

// ExportedImage describes the non-owning resolved Vulkan offscreen image owned
// by a Renderer. Callers in pkg/ui/viewport convert this into a zero-copy
// external texture handle for GPU presentation without CPU readback.
//
// This type is intentionally UI-toolkit-agnostic so pkg/render/gpuvk remains
// strictly headless.
type ExportedImage struct {
	VkImage    uint64
	VkView     uint64
	VkFormat   int32
	VkLayout   int32
	Width      int
	Height     int
	Generation uint64
}

// Valid reports whether the exported Vulkan image carries a non-zero VkImage
// handle and positive dimensions.
func (e ExportedImage) Valid() bool {
	return e.VkImage != 0 && e.Width > 0 && e.Height > 0
}

// Size returns the pixel dimensions of the exported resolve image.
func (e ExportedImage) Size() image.Point {
	return image.Pt(e.Width, e.Height)
}

// ExportedDMABUF describes a non-owning Linux DMABUF file descriptor backed by
// the resolved Vulkan offscreen image for zero-copy Vulkan -> OpenGL EGL
// presentation with zero CPU readback.
type ExportedDMABUF struct {
	FD        int
	Width     int
	Height    int
	Stride    int
	Offset    int
	FourCC    uint32
	Modifier  uint64
	ResizeGen uint64
}

// Valid reports whether the exported DMABUF descriptor carries a non-negative
// FD, positive dimensions, and a valid row stride.
func (d ExportedDMABUF) Valid() bool {
	return d.FD >= 0 && d.Width > 0 && d.Height > 0 && d.Stride >= d.Width*4
}

// Size returns the pixel dimensions of the exported DMABUF image.
func (d ExportedDMABUF) Size() image.Point {
	return image.Pt(d.Width, d.Height)
}
