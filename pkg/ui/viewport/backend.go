package viewport

import (
	"errors"
	"fmt"
	"image"
	"os"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpu_d3d11"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpu_metal"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

// Canonical viewport renderer backend identifiers (#149).
const (
	ViewportBackendVulkan = "vulkan"
	ViewportBackendMetal  = "metal"
	ViewportBackendD3D11  = "d3d11"
	ViewportBackendSWRast = "swrast"

	envViewportRenderBackend = "NULLPUNKT_RENDER_BACKEND"
	envDisableVulkan         = "NULLPUNKT_DISABLE_VULKAN"
	defaultSWRastLabel       = "CPU: swrast (SSAA)"
)

// ViewportBackend is the unified 3D CAD/CAE viewport renderer contract satisfied
// by Gongjang-core's Hardware Vulkan (Linux), Apple Metal (macOS), and
// Direct3D 11 (Windows) backends.
type ViewportBackend interface {
	DeviceName() string
	DriverInfo() string
	StatusLabel() string
	PathTraceSampleCount() int
	ResetPathTraceAccum()
	SetViewportShadingMode(mode gpuvk.ViewportShadingMode)
	ViewportShadingMode() gpuvk.ViewportShadingMode
	Render(dst *image.RGBA, s *scene.Scene, opts swrast.Options, sceneVersion uint64) (*image.RGBA, error)
	PickAt(x, y int) (uint32, uint32)
	PickRect(x0, y0, x1, y1 int) ([]uint32, int, int)
	Close() error
}

// Compile-time interface parity assertions across all three Gongjang-core GPU backends.
var (
	_ ViewportBackend = (*gpuvk.Renderer)(nil)
	_ ViewportBackend = (*gpu_metal.Renderer)(nil)
	_ ViewportBackend = (*gpu_d3d11.Renderer)(nil)
)

// ViewportBackendFactory creates per-platform ViewportBackend instances.
// Tests may inject custom constructors to exercise Linux, macOS, and Windows
// selection and fallback paths deterministically on any host OS.
type ViewportBackendFactory struct {
	NewVulkan func() (ViewportBackend, error)
	NewMetal  func() (ViewportBackend, error)
	NewD3D11  func() (ViewportBackend, error)
}

// ViewportBackendResolution captures the instantiated renderer and resolved metadata.
type ViewportBackendResolution struct {
	BackendID           string
	Renderer            ViewportBackend
	Vulkan              *gpuvk.Renderer
	HardwareAccelerated bool
	IsFallback          bool
	StatusLabel         string
	Reason              string
}

type fallbackReporter interface {
	IsFallback() bool
}

func isBackendFallback(b ViewportBackend) bool {
	if b == nil {
		return true
	}
	if fr, ok := b.(fallbackReporter); ok {
		return fr.IsFallback()
	}
	return false
}

// DefaultViewportBackendFactory binds Gongjang-core's gpuvk, gpu_metal, and
// gpu_d3d11 constructors (using NewWithFallback for Metal and D3D11 so macOS
// and Windows deterministically degrade to swrast when hardware init is absent).
func DefaultViewportBackendFactory() ViewportBackendFactory {
	return ViewportBackendFactory{
		NewVulkan: func() (ViewportBackend, error) {
			if envFlagEnabled(os.Getenv(envDisableVulkan)) {
				return nil, errors.New("vulkan disabled via NULLPUNKT_DISABLE_VULKAN")
			}
			return gpuvk.New()
		},
		NewMetal: func() (ViewportBackend, error) {
			return gpu_metal.NewWithFallback()
		},
		NewD3D11: func() (ViewportBackend, error) {
			return gpu_d3d11.NewWithFallback()
		},
	}
}

// ResolveViewportBackend instantiates the appropriate ViewportBackend for goos
// and envOverride (NULLPUNKT_RENDER_BACKEND), falling back deterministically to
// pure-Go swrast when hardware init fails or software mode is requested.
func ResolveViewportBackend(goos, envOverride string, factory ViewportBackendFactory) ViewportBackendResolution {
	normOS := strings.ToLower(strings.TrimSpace(goos))
	override := normalizeViewportBackendToken(envOverride)

	if override == ViewportBackendSWRast {
		return ViewportBackendResolution{
			BackendID:           ViewportBackendSWRast,
			HardwareAccelerated: false,
			IsFallback:          false,
			StatusLabel:         defaultSWRastLabel,
			Reason:              "forced software rasterizer via NULLPUNKT_RENDER_BACKEND=swrast",
		}
	}

	requested := nativeViewportBackendForOS(normOS)
	if override != "" {
		requested = override
	}

	if !viewportBackendCompatibleWithOS(requested, normOS) {
		return ViewportBackendResolution{
			BackendID:           ViewportBackendSWRast,
			HardwareAccelerated: false,
			IsFallback:          true,
			StatusLabel:         defaultSWRastLabel,
			Reason:              fmt.Sprintf("%s backend is unavailable on %s", requested, normOS),
		}
	}

	var (
		r   ViewportBackend
		err error
	)
	switch requested {
	case ViewportBackendVulkan:
		if factory.NewVulkan != nil {
			r, err = factory.NewVulkan()
		} else {
			err = gpuvk.ErrUnavailable
		}
	case ViewportBackendMetal:
		if factory.NewMetal != nil {
			r, err = factory.NewMetal()
		} else {
			err = gpu_metal.ErrUnavailable
		}
	case ViewportBackendD3D11:
		if factory.NewD3D11 != nil {
			r, err = factory.NewD3D11()
		} else {
			err = gpu_d3d11.ErrUnavailable
		}
	default:
		return ViewportBackendResolution{
			BackendID:           ViewportBackendSWRast,
			HardwareAccelerated: false,
			IsFallback:          override != "",
			StatusLabel:         defaultSWRastLabel,
			Reason:              fmt.Sprintf("no hardware backend defined for os=%q", normOS),
		}
	}

	if err != nil || r == nil {
		reason := "hardware backend unavailable"
		if err != nil {
			reason = err.Error()
		}
		return ViewportBackendResolution{
			BackendID:           ViewportBackendSWRast,
			HardwareAccelerated: false,
			IsFallback:          true,
			StatusLabel:         defaultSWRastLabel,
			Reason:              reason,
		}
	}

	fb := isBackendFallback(r)
	lbl := strings.TrimSpace(r.StatusLabel())
	if lbl == "" {
		lbl = defaultSWRastLabel
	}
	res := ViewportBackendResolution{
		BackendID:           requested,
		Renderer:            r,
		HardwareAccelerated: !fb,
		IsFallback:          fb,
		StatusLabel:         lbl,
	}
	if vk, ok := r.(*gpuvk.Renderer); ok {
		res.Vulkan = vk
	}
	return res
}

func normalizeViewportBackendToken(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto", "default":
		return ""
	case "vulkan", "vk", "gpuvk":
		return ViewportBackendVulkan
	case "metal", "mtl", "gpu_metal":
		return ViewportBackendMetal
	case "d3d11", "dx11", "direct3d11", "gpu_d3d11":
		return ViewportBackendD3D11
	case "swrast", "cpu", "software", "soft":
		return ViewportBackendSWRast
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func nativeViewportBackendForOS(goos string) string {
	switch goos {
	case "linux":
		return ViewportBackendVulkan
	case "darwin":
		return ViewportBackendMetal
	case "windows":
		return ViewportBackendD3D11
	default:
		return ViewportBackendSWRast
	}
}

func viewportBackendCompatibleWithOS(backendID, goos string) bool {
	switch backendID {
	case ViewportBackendVulkan:
		return goos == "linux"
	case ViewportBackendMetal:
		return goos == "darwin"
	case ViewportBackendD3D11:
		return goos == "windows"
	case ViewportBackendSWRast:
		return true
	default:
		return false
	}
}

func envFlagEnabled(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
