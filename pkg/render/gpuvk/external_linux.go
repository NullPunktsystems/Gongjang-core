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
