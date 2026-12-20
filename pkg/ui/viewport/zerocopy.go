package viewport

import (
	"errors"
	"image"
	"sync"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/gpu"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/paint"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
)

// ErrBridgeClosed is returned when mutating a ZeroCopyBridge after Close.
var ErrBridgeClosed = errors.New("viewport: zero-copy bridge closed")

// ExternalImageExporter is an optional interface implemented by GPU viewport
// backends (Vulkan, OpenGL, Metal, D3D11) that can export a non-owning GPU
// texture handle for zero-copy composition via santokki's ExternalImageOp.
type ExternalImageExporter interface {
	ExportExternalHandle() (paint.ExternalImageHandle, bool)
}

// VulkanImageExporter is satisfied by *gpuvk.Renderer without importing UI
// packages into pkg/render/gpuvk (preserving headless isolation).
type VulkanImageExporter interface {
	ExportResolveImage() (gpuvk.ExportedImage, bool)
}

// DMABUFExporter is satisfied by *gpuvk.Renderer on Linux when
// VK_KHR_external_memory_fd + VK_EXT_external_memory_dma_buf are available.
type DMABUFExporter interface {
	ExportDMABUF() (gpuvk.ExportedDMABUF, bool)
}

var (
	_ VulkanImageExporter = (*gpuvk.Renderer)(nil)
	_ DMABUFExporter      = (*gpuvk.Renderer)(nil)
)

// ExternalHandleFromDMABUF converts a headless gpuvk.ExportedDMABUF into a
// santokki paint.ExternalImageHandle for zero-copy Vulkan -> OpenGL EGL presentation.
func ExternalHandleFromDMABUF(exp gpuvk.ExportedDMABUF) paint.ExternalImageHandle {
	if !exp.Valid() {
		return paint.ExternalImageHandle{}
	}
	return paint.ExternalImageHandle{
		Backend:        paint.ExternalBackendDMABUF,
		DMABUFFD:       exp.FD,
		DMABUFOffset:   uint32(exp.Offset),
		DMABUFFourCC:   exp.FourCC,
		DMABUFModifier: exp.Modifier,
		Size:           exp.Size(),
		Stride:         exp.Stride,
		Format:         paint.ExternalFormatSRGBA,
		Generation:     exp.ResizeGen,
	}
}

// ExternalHandleFromVulkan converts a headless gpuvk.ExportedImage into a
// santokki paint.ExternalImageHandle for zero-copy Vulkan presentation.
func ExternalHandleFromVulkan(exp gpuvk.ExportedImage) paint.ExternalImageHandle {
	if !exp.Valid() {
		return paint.ExternalImageHandle{}
	}
	return paint.ExternalImageHandle{
		Backend:    paint.ExternalBackendVulkan,
		VkImage:    exp.VkImage,
		VkView:     exp.VkView,
		VkFormat:   exp.VkFormat,
		VkLayout:   exp.VkLayout,
		Size:       exp.Size(),
		Format:     paint.ExternalFormatRGBA8,
		Generation: exp.Generation,
	}
}

// ExternalHandleFromGL wraps a non-owning OpenGL / OpenGL ES texture name
// (GLuint) as a santokki ExternalImageHandle.
func ExternalHandleFromGL(glTex uint32, size image.Point, generation uint64) paint.ExternalImageHandle {
	if glTex == 0 || size.X <= 0 || size.Y <= 0 {
		return paint.ExternalImageHandle{}
	}
	return paint.ExternalImageHandle{
		Backend:    paint.ExternalBackendOpenGL,
		GLTexture:  glTex,
		Size:       size,
		Format:     paint.ExternalFormatRGBA8,
		Generation: generation,
	}
}

// ExternalHandleFromMetal wraps a non-owning macOS/iOS id<MTLTexture> handle
// as a santokki ExternalImageHandle.
func ExternalHandleFromMetal(mtlTex uintptr, size image.Point, generation uint64) paint.ExternalImageHandle {
	if mtlTex == 0 || size.X <= 0 || size.Y <= 0 {
		return paint.ExternalImageHandle{}
	}
	return paint.ExternalImageHandle{
		Backend:    paint.ExternalBackendMetal,
		MTLTexture: mtlTex,
		Size:       size,
		Format:     paint.ExternalFormatBGRA8,
		Generation: generation,
	}
}

// ExternalHandleFromD3D11 wraps a non-owning Windows ID3D11Texture2D* pointer
// as a santokki ExternalImageHandle.
func ExternalHandleFromD3D11(d3d11Tex uintptr, size image.Point, generation uint64) paint.ExternalImageHandle {
	if d3d11Tex == 0 || size.X <= 0 || size.Y <= 0 {
		return paint.ExternalImageHandle{}
	}
	return paint.ExternalImageHandle{
		Backend:      paint.ExternalBackendD3D11,
		D3D11Texture: d3d11Tex,
		Size:         size,
		Format:       paint.ExternalFormatRGBA8,
		Generation:   generation,
	}
}

// ZeroCopyBridge connects a 3D viewport renderer to santokki's
// gpu.ExternalTextureRegistry and paint.ExternalImageOp so frames with an
// exported GPU handle (VkImage, GLuint, MTLTexture, ID3D11Texture2D) present
// with zero CPU readback and zero heap allocations per frame, cleanly falling
// back to paint.ImageOp when no valid GPU handle is available.
//
// All methods are safe for concurrent use between render and UI goroutines.
type ZeroCopyBridge struct {
	mu           sync.RWMutex
	registry     *gpu.ExternalTextureRegistry
	ownsRegistry bool
	texID        gpu.ExternalTextureID

	registered     bool
	hasExternal    bool
	externalSize   image.Point
	activeHandle   paint.ExternalImageHandle
	lastDMABUFFD   int
	lastDMABUFGen  uint64
	lastRegistered uint64

	hasFallback  bool
	fallbackOp   paint.ImageOp
	fallbackSize image.Point

	closed bool
}

// NewZeroCopyBridge constructs a ZeroCopyBridge bound to registry and texID.
// When registry is nil, a dedicated gpu.ExternalTextureRegistry is created and
// owned by the bridge (released on Close). When texID is 0, ID 1 is used.
func NewZeroCopyBridge(
	registry *gpu.ExternalTextureRegistry,
	texID gpu.ExternalTextureID,
	onRelease func(id gpu.ExternalTextureID, handle paint.ExternalImageHandle),
) *ZeroCopyBridge {
	owns := false
	if registry == nil {
		registry = gpu.NewExternalTextureRegistry(onRelease)
		owns = true
	}
	if texID == 0 {
		texID = 1
	}
	return &ZeroCopyBridge{
		registry:     registry,
		ownsRegistry: owns,
		texID:        texID,
		lastDMABUFFD: -1,
	}
}

// Registry returns the underlying santokki ExternalTextureRegistry.
func (b *ZeroCopyBridge) Registry() *gpu.ExternalTextureRegistry {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.registry
}

// TextureID returns the ExternalTextureID assigned to this viewport bridge.
func (b *ZeroCopyBridge) TextureID() gpu.ExternalTextureID {
	if b == nil {
		return 0
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.texID
}

// BeginFrame notifies the underlying registry of the current monotonic frame
// fence so retired GPU handles are only reclaimed after the GPU finishes them.
func (b *ZeroCopyBridge) BeginFrame(frameFence uint64) {
	if b == nil {
		return
	}
	b.mu.RLock()
	reg := b.registry
	closed := b.closed
	b.mu.RUnlock()
	if !closed && reg != nil {
		reg.BeginFrame(frameFence)
	}
}

// SignalFence notifies the registry that all GPU work up to completedFence has
// finished and returns the number of deferred handles reclaimed.
func (b *ZeroCopyBridge) SignalFence(completedFence uint64) int {
	if b == nil {
		return 0
	}
	b.mu.RLock()
	reg := b.registry
	closed := b.closed
	b.mu.RUnlock()
	if closed || reg == nil {
		return 0
	}
	return reg.SignalFence(completedFence)
}

// UpdateExternal registers or updates the viewport's exported GPU texture
// handle in the ExternalTextureRegistry. If handle is invalid, any active
// external texture is retired and the optional software fallback is installed
// so Present cleanly falls back to paint.ImageOp.
func (b *ZeroCopyBridge) UpdateExternal(handle paint.ExternalImageHandle, fallback *image.RGBA) (uint64, error) {
	if b == nil {
		return 0, ErrBridgeClosed
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.registry == nil {
		return 0, ErrBridgeClosed
	}

	if fallback != nil {
		b.fallbackOp = paint.NewImageOp(fallback)
		b.fallbackSize = fallback.Bounds().Size()
		b.hasFallback = true
	}

	if !handle.Valid() {
		if b.registered {
			b.registry.Retire(b.texID)
			b.registered = false
		}
		b.hasExternal = false
		b.externalSize = image.Point{}
		b.activeHandle = paint.ExternalImageHandle{}
		return 0, nil
	}

	var (
		gen uint64
		err error
	)
	if !b.registered {
		gen, err = b.registry.Register(b.texID, handle, fallback)
		if err == nil {
			b.registered = true
		}
	} else {
		gen, err = b.registry.Update(b.texID, handle, fallback)
	}
	if err != nil {
		return 0, err
	}
	b.hasExternal = true
	b.externalSize = handle.Size
	b.activeHandle = handle
	b.lastDMABUFFD = -1
	b.lastDMABUFGen = 0
	return gen, nil
}

// UpdateFromVulkan converts exp to a Vulkan ExternalImageHandle and updates
// the bridge.
func (b *ZeroCopyBridge) UpdateFromVulkan(exp gpuvk.ExportedImage, fallback *image.RGBA) (uint64, error) {
	return b.UpdateExternal(ExternalHandleFromVulkan(exp), fallback)
}

// UpdateFromDMABUF converts exp to a Linux DMABUF ExternalImageHandle and
// registers it via ExternalTextureRegistry.RegisterDMABUF. When the DMABUF FD
// and ResizeGen are unchanged from the previous frame, it is a 0-alloc no-op
// so OpenGL reuses the live EGLImage texture binding in VRAM with 0 re-imports.
func (b *ZeroCopyBridge) UpdateFromDMABUF(exp gpuvk.ExportedDMABUF, fallback *image.RGBA) (uint64, error) {
	if b == nil {
		return 0, ErrBridgeClosed
	}
	if !exp.Valid() {
		return b.UpdateExternal(paint.ExternalImageHandle{}, fallback)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.registry == nil {
		return 0, ErrBridgeClosed
	}
	if b.registered && b.hasExternal && b.lastDMABUFFD == exp.FD && b.lastDMABUFGen == exp.ResizeGen && b.externalSize == exp.Size() {
		return b.lastRegistered, nil
	}
	if fallback != nil {
		b.fallbackOp = paint.NewImageOp(fallback)
		b.fallbackSize = fallback.Bounds().Size()
		b.hasFallback = true
	}
	desc := gpu.ExternalDMABUF{
		FD:       exp.FD,
		Width:    exp.Width,
		Height:   exp.Height,
		Stride:   exp.Stride,
		Offset:   exp.Offset,
		FourCC:   exp.FourCC,
		Modifier: exp.Modifier,
		SRGB:     true,
	}
	handle, err := desc.Handle()
	if err != nil {
		return 0, err
	}
	handle.Generation = exp.ResizeGen
	var gen uint64
	if !b.registered {
		gen, err = b.registry.Register(b.texID, handle, fallback)
		if err == nil {
			b.registered = true
		}
	} else {
		gen, err = b.registry.Update(b.texID, handle, fallback)
	}
	if err != nil {
		return 0, err
	}
	b.hasExternal = true
	b.externalSize = exp.Size()
	b.activeHandle = handle
	b.lastDMABUFFD = exp.FD
	b.lastDMABUFGen = exp.ResizeGen
	b.lastRegistered = gen
	return gen, nil
}

// UpdateFromBackend queries backend for an exported GPU handle (via
// DMABUFExporter, ExternalImageExporter, or VulkanImageExporter). When a valid
// handle is available it is registered for zero-copy presentation; otherwise
// the bridge cleanly falls back to paint.ImageOp using fallback.
func (b *ZeroCopyBridge) UpdateFromBackend(backend ViewportBackend, fallback *image.RGBA) (usedZeroCopy bool, gen uint64, err error) {
	if b == nil {
		return false, 0, ErrBridgeClosed
	}
	if backend != nil {
		if dmabufExp, ok := backend.(DMABUFExporter); ok {
			if dm, valid := dmabufExp.ExportDMABUF(); valid && dm.Valid() {
				g, uerr := b.UpdateFromDMABUF(dm, fallback)
				return uerr == nil, g, uerr
			}
		}
		if exp, ok := backend.(ExternalImageExporter); ok {
			if h, valid := exp.ExportExternalHandle(); valid && h.Valid() {
				g, uerr := b.UpdateExternal(h, fallback)
				return uerr == nil, g, uerr
			}
		}
		if vkExp, ok := backend.(VulkanImageExporter); ok {
			if img, valid := vkExp.ExportResolveImage(); valid && img.Valid() {
				g, uerr := b.UpdateFromVulkan(img, fallback)
				return uerr == nil, g, uerr
			}
		}
	}
	if uerr := b.UpdateFallback(fallback); uerr != nil {
		return false, 0, uerr
	}
	return false, 0, nil
}

// UpdateFallback switches the bridge to software paint.ImageOp presentation
// using img (retiring any previously active external GPU handle).
func (b *ZeroCopyBridge) UpdateFallback(img *image.RGBA) error {
	if b == nil {
		return ErrBridgeClosed
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrBridgeClosed
	}
	if b.registered && b.registry != nil {
		b.registry.Retire(b.texID)
		b.registered = false
	}
	b.hasExternal = false
	b.externalSize = image.Point{}
	b.activeHandle = paint.ExternalImageHandle{}
	b.lastDMABUFFD = -1
	b.lastDMABUFGen = 0
	if img != nil {
		b.fallbackOp = paint.NewImageOp(img)
		b.fallbackSize = img.Bounds().Size()
		b.hasFallback = true
	} else {
		b.fallbackOp = paint.ImageOp{}
		b.fallbackSize = image.Point{}
		b.hasFallback = false
	}
	return nil
}

// HasExternal reports whether an active zero-copy external GPU handle is
// currently bound.
func (b *ZeroCopyBridge) HasExternal() bool {
	if b == nil {
		return false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return !b.closed && b.hasExternal
}

// ExternalHandle returns a snapshot pointer to the active zero-copy GPU texture
// handle (e.g. DMABUF) when one is bound, or nil otherwise. Safe for concurrent
// use between render and UI goroutines.
func (b *ZeroCopyBridge) ExternalHandle() *paint.ExternalImageHandle {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed || !b.hasExternal || !b.activeHandle.Valid() {
		return nil
	}
	h := b.activeHandle
	return &h
}

// Present records the current viewport frame into ops. When a valid external
// GPU handle is registered, it submits paint.ExternalImageOp via
// ExternalTextureRegistry with zero CPU readback and zero heap allocations per
// frame. Otherwise it cleanly falls back to paint.ImageOp.
func (b *ZeroCopyBridge) Present(ops *op.Ops) (usedExternal bool, ok bool) {
	if b == nil || ops == nil {
		return false, false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return false, false
	}
	if b.hasExternal && b.registry != nil && b.registry.Record(b.texID, ops) {
		paint.PaintOp{}.Add(ops)
		return true, true
	}
	if b.hasFallback {
		b.fallbackOp.Add(ops)
		paint.PaintOp{}.Add(ops)
		return false, true
	}
	return false, false
}

// PresentScaled records the current viewport frame scaled to fill dstSize
// without heap allocations. When dstSize matches the source dimensions (or is
// empty), no affine transform is pushed.
func (b *ZeroCopyBridge) PresentScaled(ops *op.Ops, dstSize image.Point) (usedExternal bool, ok bool) {
	if b == nil || ops == nil {
		return false, false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return false, false
	}
	if b.hasExternal && b.registry != nil {
		var tf op.TransformStack
		scaled := false
		if dstSize.X > 0 && dstSize.Y > 0 && b.externalSize.X > 0 && b.externalSize.Y > 0 && dstSize != b.externalSize {
			sx := float32(dstSize.X) / float32(b.externalSize.X)
			sy := float32(dstSize.Y) / float32(b.externalSize.Y)
			tf = op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(sx, sy))).Push(ops)
			scaled = true
		}
		if b.registry.Record(b.texID, ops) {
			paint.PaintOp{}.Add(ops)
			if scaled {
				tf.Pop()
			}
			return true, true
		}
		if scaled {
			tf.Pop()
		}
	}
	if b.hasFallback {
		var tf op.TransformStack
		scaled := false
		if dstSize.X > 0 && dstSize.Y > 0 && b.fallbackSize.X > 0 && b.fallbackSize.Y > 0 && dstSize != b.fallbackSize {
			sx := float32(dstSize.X) / float32(b.fallbackSize.X)
			sy := float32(dstSize.Y) / float32(b.fallbackSize.Y)
			tf = op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(sx, sy))).Push(ops)
			scaled = true
		}
		b.fallbackOp.Add(ops)
		paint.PaintOp{}.Add(ops)
		if scaled {
			tf.Pop()
		}
		return false, true
	}
	return false, false
}

// Close retires the bridge's external handle and releases owned registry state.
func (b *ZeroCopyBridge) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	if b.registry != nil {
		if b.registered {
			b.registry.Retire(b.texID)
			b.registered = false
		}
		if b.ownsRegistry {
			b.registry.ReleaseAll()
		}
	}
	b.hasExternal = false
	b.externalSize = image.Point{}
	b.activeHandle = paint.ExternalImageHandle{}
	b.lastDMABUFFD = -1
	b.lastDMABUFGen = 0
	b.hasFallback = false
	b.fallbackOp = paint.ImageOp{}
	b.fallbackSize = image.Point{}
}
