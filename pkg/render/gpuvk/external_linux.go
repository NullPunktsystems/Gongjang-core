//go:build linux && cgo

package gpuvk

/*
#include "vk_engine.h"
*/
import "C"

import (
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

// ExportResolveImage returns the current resolved offscreen Vulkan image handle
// and monotonic generation for zero-copy presentation. Returns (zero, false) if
// the renderer is closed or has not yet allocated render targets.
func (r *Renderer) ExportResolveImage() (ExportedImage, bool) {
	if r == nil {
		return ExportedImage{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng == nil || !r.lastFrameValid {
		return ExportedImage{}, false
	}
	var raw C.VkExportedImage
	if C.vk_engine_export_resolve_image(r.eng, &raw) != 0 {
		return ExportedImage{}, false
	}
	return ExportedImage{
		VkImage:    uint64(raw.vkImage),
		VkView:     uint64(raw.vkView),
		VkFormat:   int32(raw.vkFormat),
		VkLayout:   int32(raw.vkLayout),
		Width:      int(raw.width),
		Height:     int(raw.height),
		Generation: r.resolveGen,
	}, true
}

// ExportDMABUF returns the non-owning Linux DMABUF file descriptor for the
// current resolved offscreen Vulkan image (created once per viewport resize).
// Returns (zero, false) if DMABUF export is unsupported or no frame has rendered.
func (r *Renderer) ExportDMABUF() (ExportedDMABUF, bool) {
	if r == nil {
		return ExportedDMABUF{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng == nil || !r.lastFrameValid {
		return ExportedDMABUF{}, false
	}
	var raw C.VkExportedDMABUF
	if C.vk_engine_export_dmabuf(r.eng, &raw) != 0 {
		return ExportedDMABUF{}, false
	}
	return ExportedDMABUF{
		FD:        int(raw.fd),
		Width:     int(raw.width),
		Height:    int(raw.height),
		Stride:    int(raw.stride),
		Offset:    int(raw.offset),
		FourCC:    uint32(raw.fourcc),
		Modifier:  uint64(raw.modifier),
		ResizeGen: uint64(raw.resizeGen),
	}, true
}

// RenderGPU renders s into the offscreen 4x MSAA Vulkan resolve target with
// zero CPU readback (no staging buffer copy) and returns the exported non-owning
// VkImage/VkImageView handle for zero-copy GPU presentation.
//
// Path-tracing mode is not supported on the zero-copy raster path and returns
// ErrUnavailable so callers can fall back to Render.
func (r *Renderer) RenderGPU(s *scene.Scene, opts swrast.Options, sceneVersion uint64) (ExportedImage, error) {
	if r == nil {
		return ExportedImage{}, ErrUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng == nil {
		return ExportedImage{}, ErrUnavailable
	}
	if opts.Shading == swrast.ShadingPathTrace {
		return ExportedImage{}, ErrUnavailable
	}

	w, h := opts.Width, opts.Height
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}

	params, err := r.prepareFrameLocked(s, opts, sceneVersion, w, h)
	if err != nil {
		return ExportedImage{}, err
	}

	var raw C.VkExportedImage
	if rc := C.vk_engine_render_gpu(r.eng, params, &raw); rc != 0 {
		return ExportedImage{}, fmt.Errorf("gpuvk: vk_engine_render_gpu failed (%d)", int(rc))
	}

	r.lastFrameValid = true
	r.resolveGen++
	return ExportedImage{
		VkImage:    uint64(raw.vkImage),
		VkView:     uint64(raw.vkView),
		VkFormat:   int32(raw.vkFormat),
		VkLayout:   int32(raw.vkLayout),
		Width:      int(raw.width),
		Height:     int(raw.height),
		Generation: r.resolveGen,
	}, nil
}
