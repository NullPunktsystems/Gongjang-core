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
