package viewport

import (
	"image"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

// StudioVulkanDevice is the minimal GPU renderer interface shared by Studio and CAD viewports.
// *gpuvk.Renderer implements this interface natively.
type StudioVulkanDevice interface {
	Render(dst *image.RGBA, sc *scene.Scene, opts swrast.Options, sceneVersion uint64) (*image.RGBA, error)
	SetViewportShadingMode(mode gpuvk.ViewportShadingMode)
	PathTraceSampleCount() int
	ResetPathTraceAccum()
	Close() error
}

// SharedVulkanPool manages a single reference-counted Vulkan device shared across
// Studio panels (or attached externally from ViewportPanel) without re-init leaks or double-close.
type SharedVulkanPool struct {
	mu       sync.Mutex
	extMu    *sync.Mutex
	dev      StudioVulkanDevice
	refs     int
	tried    bool
	external bool
	factory  func() (StudioVulkanDevice, error)
}

// NewSharedVulkanPool constructs a ref-counted shared device pool using factory.
func NewSharedVulkanPool(factory func() (StudioVulkanDevice, error)) *SharedVulkanPool {
	return &SharedVulkanPool{factory: factory}
}

// NewExternalSharedVulkanPool wraps an externally owned Vulkan device (e.g. ViewportPanel.vk)
// so Studio shares it safely without re-initializing or closing the foreign device.
func NewExternalSharedVulkanPool(dev StudioVulkanDevice, mu *sync.Mutex) *SharedVulkanPool {
	return &SharedVulkanPool{
		extMu:    mu,
		dev:      dev,
		tried:    true,
		external: true,
	}
}

var defaultStudioVulkanPool = NewSharedVulkanPool(func() (StudioVulkanDevice, error) {
	r, err := gpuvk.New()
	if err != nil {
		return nil, err
	}
	return r, nil
})

// DefaultSharedVulkanPool returns the process-wide shared Vulkan device pool.
func DefaultSharedVulkanPool() *SharedVulkanPool {
	return defaultStudioVulkanPool
}

// Acquire increments the pool reference count and lazily initializes the shared device once.
func (p *SharedVulkanPool) Acquire() (StudioVulkanDevice, error) {
	if p == nil {
		return nil, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refs++
	if p.dev != nil || p.external || p.tried {
		return p.dev, nil
	}
	p.tried = true
	if p.factory == nil {
		return nil, nil
	}
	dev, err := p.factory()
	if err != nil {
		return nil, err
	}
	p.dev = dev
	return p.dev, nil
}

// Release decrements the pool reference count and closes the owned device when refs reaches 0.
func (p *SharedVulkanPool) Release() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if p.refs > 0 {
		p.refs--
	}
	var toClose StudioVulkanDevice
	if p.refs == 0 && !p.external && p.dev != nil {
		toClose = p.dev
		p.dev = nil
		p.tried = false
	}
	p.mu.Unlock()
	if toClose != nil {
		return toClose.Close()
	}
	return nil
}

// WithDevice executes fn under the pool's device lock so concurrent panels serialize GPU access.
func (p *SharedVulkanPool) WithDevice(fn func(dev StudioVulkanDevice) error) error {
	if p == nil || fn == nil {
		return nil
	}
	if p.extMu != nil {
		p.extMu.Lock()
		defer p.extMu.Unlock()
		return fn(p.dev)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return fn(p.dev)
}

// RefCount returns the number of active leases on this pool.
func (p *SharedVulkanPool) RefCount() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refs
}

// HasDevice reports whether the pool currently holds an initialized GPU device.
func (p *SharedVulkanPool) HasDevice() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dev != nil
}
