// Package gpu_d3d11 provides Nullpunkt's Windows Direct3D 11 3D CAD/CAE viewport
// render backend abstraction, pure-Go capability probing, and deterministic
// swrast CPU fallback when a native D3D11 device context is unavailable or disabled.
package gpu_d3d11

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

const (
	// BackendID identifies the Windows Direct3D 11 hardware render backend.
	BackendID = "d3d11"
	// FallbackBackendID identifies the deterministic pure-Go software rasterizer.
	FallbackBackendID = "swrast"

	envRenderBackend   = "NULLPUNKT_RENDER_BACKEND"
	envDisableD3D11    = "NULLPUNKT_DISABLE_D3D11"
	defaultMSAA        = 4
	maxRenderTargetDim = 16384
)

func validateRenderTargetBounds(w, h, dstLen int) (rowBytes, need int, err error) {
	if w < 1 || h < 1 || w > maxRenderTargetDim || h > maxRenderTargetDim {
		return 0, 0, fmt.Errorf("gpu_d3d11: invalid render target bounds %dx%d (dst=%d)", w, h, dstLen)
	}
	rowBytes64 := int64(w) * 4
	need64 := rowBytes64 * int64(h)
	maxInt := int64(^uint(0) >> 1)
	if need64 <= 0 || need64 > maxInt || int64(dstLen) < need64 {
		return 0, 0, fmt.Errorf("gpu_d3d11: invalid render target bounds %dx%d (dst=%d)", w, h, dstLen)
	}
	return int(rowBytes64), int(need64), nil
}

// ErrUnavailable is returned when hardware Direct3D 11 rendering is unavailable
// on the current platform, build configuration, or environment.
var ErrUnavailable = errors.New("gpu_d3d11: hardware Direct3D 11 renderer unavailable")

// ViewportShadingMode aliases gpuvk.ViewportShadingMode so *gpuvk.Renderer,
// *gpu_metal.Renderer, and *gpu_d3d11.Renderer satisfy an identical Go interface.
type ViewportShadingMode = gpuvk.ViewportShadingMode

const (
	ShadingCADWithEdges ViewportShadingMode = gpuvk.ShadingCADWithEdges
	ShadingCAD          ViewportShadingMode = gpuvk.ShadingCAD
	ShadingWireframe    ViewportShadingMode = gpuvk.ShadingWireframe
	ShadingStudioPBR    ViewportShadingMode = gpuvk.ShadingStudioPBR
	ShadingPathTraced   ViewportShadingMode = 4
	ShadingPBR          ViewportShadingMode = gpuvk.ShadingPBR
	ShadingPBRWithEdges ViewportShadingMode = gpuvk.ShadingPBRWithEdges
)

// BlurredBackdropImage downsamples src and applies a fast Kawase blur for
// compositing frosted glass floating viewport overlays.
func BlurredBackdropImage(src *image.RGBA) *image.RGBA {
	return swrast.BlurredBackdropImage(src)
}

// CapabilityReport summarizes Direct3D 11 hardware availability and software
// fallback readiness on the active host.
type CapabilityReport struct {
	Backend           string
	ActiveBackend     string
	FallbackBackend   string
	GOOS              string
	GOARCH            string
	HardwareAvailable bool
	FallbackAvailable bool
	PreferredMSAA     int
	DeviceName        string
	DriverInfo        string
	Reason            string
}

// BackendOptions configures D3D11 renderer initialization and fallback behavior.
type BackendOptions struct {
	AllowSoftwareFallback    bool
	PreferredMSAA            int
	SimulatedHardwareForTest bool
}

type ptAccumKey struct {
	width        int
	height       int
	cam          camera.State
	darkTheme    bool
	sliceEnabled bool
	slicePlane   [4]float32
	sceneVersion uint64
}

type d3d11HardwareInfo struct {
	available  bool
	deviceName string
	driverInfo string
	maxMSAA    int
	reason     string
}

type nativeD3D11Context interface {
	DeviceName() string
	DriverInfo() string
	MSAASamples() int
	RenderFrame(dst []byte, w, h int, clearRGBA [4]float32, srcRGBA []byte) error
	Close() error
}

// Renderer manages a Direct3D 11 viewport renderer or its deterministic pure-Go
// swrast fallback. All methods are safe for concurrent use.
type Renderer struct {
	mu              sync.Mutex
	closed          bool
	fallback        bool
	msaa            int
	deviceName      string
	driverInfo      string
	viewportShading ViewportShadingMode

	native         nativeD3D11Context
	fb             *swrast.Framebuffer
	lastFrameValid bool
	lastHalfRes    bool

	ptAccumValid  bool
	ptAccumKey    ptAccumKey
	ptSampleCount int
}

func normalizeMSAA(samples int) int {
	switch samples {
	case 1, 2, 4, 8:
		return samples
	default:
		return defaultMSAA
	}
}

func evalEnvOverrides(renderBackendEnv, disableD3D11Env string) (disabled bool, reason string) {
	switch strings.ToLower(strings.TrimSpace(disableD3D11Env)) {
	case "1", "true", "yes", "on":
		return true, "disabled via NULLPUNKT_DISABLE_D3D11"
	}
	mode := strings.ToLower(strings.TrimSpace(renderBackendEnv))
	switch mode {
	case "", "auto", BackendID:
		return false, ""
	case FallbackBackendID, "software", "cpu":
		return true, "software fallback forced via NULLPUNKT_RENDER_BACKEND=" + mode
	default:
		return true, "overridden via NULLPUNKT_RENDER_BACKEND=" + mode
	}
}

func baseFallbackReport(goos, goarch, reason string) CapabilityReport {
	return CapabilityReport{
		Backend:           BackendID,
		ActiveBackend:     FallbackBackendID,
		FallbackBackend:   FallbackBackendID,
		GOOS:              goos,
		GOARCH:            goarch,
		HardwareAvailable: false,
		FallbackAvailable: true,
		PreferredMSAA:     defaultMSAA,
		DeviceName:        "Nullpunkt swrast CPU",
		DriverInfo:        "pure-Go deterministic tile rasterizer (D3D11 fallback)",
		Reason:            reason,
	}
}

func probeWindowsCapabilities(goarch, renderBackendEnv, disableD3D11Env string) CapabilityReport {
	return probeWindowsCapabilitiesWithNative(goarch, renderBackendEnv, disableD3D11Env, d3d11HardwareInfo{
		available: false,
		reason:    "d3d11 native driver bridge not linked; using swrast fallback",
	})
}

func probeWindowsCapabilitiesWithNative(goarch, renderBackendEnv, disableD3D11Env string, hw d3d11HardwareInfo) CapabilityReport {
	if disabled, reason := evalEnvOverrides(renderBackendEnv, disableD3D11Env); disabled {
		return baseFallbackReport("windows", goarch, reason)
	}
	switch goarch {
	case "amd64", "arm64", "386":
		if hw.available {
			dev := strings.TrimSpace(hw.deviceName)
			if dev == "" {
				dev = "Direct3D 11 Hardware Adapter"
			}
			prefMSAA := defaultMSAA
			if hw.maxMSAA > 0 && hw.maxMSAA < prefMSAA {
				prefMSAA = normalizeMSAA(hw.maxMSAA)
			}
			drv := strings.TrimSpace(hw.driverInfo)
			if drv == "" {
				drv = fmt.Sprintf("Direct3D 11 (%dx MSAA)", prefMSAA)
			}
			return CapabilityReport{
				Backend:           BackendID,
				ActiveBackend:     BackendID,
				FallbackBackend:   FallbackBackendID,
				GOOS:              "windows",
				GOARCH:            goarch,
				HardwareAvailable: true,
				FallbackAvailable: true,
				PreferredMSAA:     prefMSAA,
				DeviceName:        dev,
				DriverInfo:        drv,
			}
		}
		reason := strings.TrimSpace(hw.reason)
		if reason == "" {
			reason = "d3d11 native driver bridge unavailable; using swrast fallback"
		}
		return baseFallbackReport("windows", goarch, reason)
	default:
		return baseFallbackReport("windows", goarch, "unsupported windows architecture for d3d11: "+goarch)
	}
}

func probeNonWindowsCapabilities(goos, goarch, renderBackendEnv, disableD3D11Env string) CapabilityReport {
	if disabled, reason := evalEnvOverrides(renderBackendEnv, disableD3D11Env); disabled {
		return baseFallbackReport(goos, goarch, reason)
	}
	return baseFallbackReport(goos, goarch, "d3d11 requires windows")
}

// New initializes a strict hardware Direct3D 11 renderer and returns
// ErrUnavailable when a native D3D11 device context is absent or disabled.
func New() (*Renderer, error) {
	return NewWithOptions(BackendOptions{
		AllowSoftwareFallback: false,
		PreferredMSAA:         defaultMSAA,
	})
}

// NewWithFallback initializes a Direct3D 11 renderer, seamlessly falling back
// to the deterministic pure-Go swrast rasterizer when hardware D3D11 is unavailable.
func NewWithFallback() (*Renderer, error) {
	return NewWithOptions(BackendOptions{
		AllowSoftwareFallback: true,
		PreferredMSAA:         defaultMSAA,
	})
}

// NewWithOptions initializes a Direct3D 11 renderer according to opts.
func NewWithOptions(opts BackendOptions) (*Renderer, error) {
	msaa := normalizeMSAA(opts.PreferredMSAA)
	rep := ProbeCapabilities()
	envDisabled, envReason := evalEnvOverrides(getEnvRenderBackend(), getEnvDisableD3D11())

	if rep.HardwareAvailable && !envDisabled {
		ctx, err := newNativeD3D11Context(msaa)
		if err == nil && ctx != nil {
			dev := strings.TrimSpace(ctx.DeviceName())
			if dev == "" {
				dev = rep.DeviceName
			}
			if dev == "" {
				dev = "Direct3D 11 Hardware Adapter"
			}
			resolvedMSAA := normalizeMSAA(ctx.MSAASamples())
			drv := strings.TrimSpace(ctx.DriverInfo())
			if drv == "" {
				drv = fmt.Sprintf("Direct3D 11 (%dx MSAA)", resolvedMSAA)
			}
			return &Renderer{
				fallback:        false,
				msaa:            resolvedMSAA,
				deviceName:      dev,
				driverInfo:      drv,
				viewportShading: ShadingCADWithEdges,
				native:          ctx,
			}, nil
		}
		if !opts.AllowSoftwareFallback {
			if err != nil {
				return nil, err
			}
			return nil, ErrUnavailable
		}
	}

	if opts.SimulatedHardwareForTest && !envDisabled {
		dev := rep.DeviceName
		if !rep.HardwareAvailable || dev == "" || strings.Contains(dev, "swrast") {
			dev = "Direct3D 11 Hardware Adapter"
		}
		drv := rep.DriverInfo
		if !rep.HardwareAvailable || drv == "" || strings.Contains(drv, "fallback") {
			drv = fmt.Sprintf("Direct3D 11 (%dx MSAA)", msaa)
		}
		return &Renderer{
			fallback:        false,
			msaa:            msaa,
			deviceName:      dev,
			driverInfo:      drv,
			viewportShading: ShadingCADWithEdges,
		}, nil
	}

	if !opts.AllowSoftwareFallback {
		reason := rep.Reason
		if envDisabled && envReason != "" {
			reason = envReason
		}
		if reason == "" {
			return nil, ErrUnavailable
		}
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, reason)
	}

	return &Renderer{
		fallback:        true,
		msaa:            msaa,
		deviceName:      "Nullpunkt swrast CPU",
		driverInfo:      "pure-Go deterministic tile rasterizer (D3D11 fallback)",
		viewportShading: ShadingCADWithEdges,
	}, nil
}

// DeviceName returns the active GPU device or fallback rasterizer name.
func (r *Renderer) DeviceName() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deviceName
}

// DriverInfo returns the active Direct3D 11 API/driver string or fallback description.
func (r *Renderer) DriverInfo() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.driverInfo
}

// StatusLabel returns a concise viewport status label ("D3D11 4x MSAA" or
// "D3D11 -> swrast fallback").
func (r *Renderer) StatusLabel() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fallback {
		return "D3D11 -> swrast fallback"
	}
	return fmt.Sprintf("D3D11 %dx MSAA", r.msaa)
}

// IsFallback reports whether the renderer is operating via the pure-Go swrast fallback.
func (r *Renderer) IsFallback() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fallback
}

// PathTraceSampleCount returns the progressive path-trace sample count for the
// active static camera and scene view.
func (r *Renderer) PathTraceSampleCount() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ptSampleCount
}

// ResetPathTraceAccum resets the progressive path-trace accumulation counter.
func (r *Renderer) ResetPathTraceAccum() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ptSampleCount = 0
	r.ptAccumValid = false
}

// SetViewportShadingMode selects the CAD viewport surface and edge shading style.
func (r *Renderer) SetViewportShadingMode(mode ViewportShadingMode) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.viewportShading = mode
}

// ViewportShadingMode returns the active CAD viewport shading style.
func (r *Renderer) ViewportShadingMode() ViewportShadingMode {
	if r == nil {
		return ShadingCADWithEdges
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.viewportShading
}

// Render renders s into dst (reusing dst when its dimensions match) and updates
// the per-pixel component/panel ID pick buffer.
func (r *Renderer) Render(dst *image.RGBA, s *scene.Scene, opts swrast.Options, sceneVersion uint64) (*image.RGBA, error) {
	if r == nil {
		return nil, ErrUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrUnavailable
	}

	w, h := opts.Width, opts.Height
	if w < 1 && dst != nil {
		w = dst.Bounds().Dx()
	}
	if h < 1 && dst != nil {
		h = dst.Bounds().Dy()
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}

	if r.fb == nil || r.fb.Width != w || r.fb.Height != h {
		r.fb = swrast.NewFramebuffer(w, h)
	}

	effOpts := opts
	effOpts.Width = w
	effOpts.Height = h
	if effOpts.Shading == swrast.ShadingMatte {
		switch r.viewportShading {
		case ShadingWireframe:
			effOpts.Shading = swrast.ShadingWireframeHLR
		case ShadingPathTraced:
			effOpts.Shading = swrast.ShadingPathTrace
		}
	}

	if effOpts.Shading == swrast.ShadingPathTrace {
		var sp [4]float32
		if effOpts.SlicePlane != nil {
			sp = *effOpts.SlicePlane
		}
		key := ptAccumKey{
			width:        w,
			height:       h,
			cam:          effOpts.Camera,
			darkTheme:    effOpts.DarkTheme,
			sliceEnabled: effOpts.SlicePlane != nil,
			slicePlane:   sp,
			sceneVersion: sceneVersion,
		}
		if !r.ptAccumValid || r.ptAccumKey != key || sceneVersion == 0 {
			r.ptSampleCount = 0
			r.ptAccumKey = key
			r.ptAccumValid = true
		}
		r.ptSampleCount++
	}

	swrast.Render(r.fb, s, effOpts)
	r.lastFrameValid = true
	r.lastHalfRes = effOpts.HalfRes && w >= 2 && h >= 2

	out := ensureRGBA(dst, w, h)
	if r.native != nil && out.Stride == w*4 && r.fb.Image.Stride == w*4 {
		clearRGBA := [4]float32{0.035, 0.039, 0.055, 1.0}
		if !effOpts.DarkTheme {
			clearRGBA = [4]float32{0.949, 0.945, 0.925, 1.0}
		}
		if err := r.native.RenderFrame(out.Pix, w, h, clearRGBA, r.fb.Image.Pix); err == nil {
			return out, nil
		}
	}
	copyRGBA(out, r.fb.Image, w, h)
	return out, nil
}

// PickAt returns (componentID, panelID) at pixel (x, y) from the last rendered frame.
func (r *Renderer) PickAt(x, y int) (uint32, uint32) {
	if r == nil {
		return 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || !r.lastFrameValid || r.fb == nil {
		return 0, 0
	}
	return r.fb.PickAt(x, y)
}

// PickRect returns encoded R32_UINT pick IDs within [x0..x1, y0..y1] clamped to
// the last rendered frame bounds, along with the clamped (width, height).
func (r *Renderer) PickRect(x0, y0, x1, y1 int) ([]uint32, int, int) {
	if r == nil {
		return nil, 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || !r.lastFrameValid || r.fb == nil {
		return nil, 0, 0
	}
	w, h := r.fb.Width, r.fb.Height
	if w < 1 || h < 1 {
		return nil, 0, 0
	}
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 >= w {
		x1 = w - 1
	}
	if y1 >= h {
		y1 = h - 1
	}
	rw := x1 - x0 + 1
	rh := y1 - y0 + 1
	if rw <= 0 || rh <= 0 {
		return nil, 0, 0
	}

	buf := make([]uint32, rw*rh)
	if r.lastHalfRes {
		for ry := 0; ry < rh; ry++ {
			rowOff := ry * rw
			py := y0 + ry
			for rx := 0; rx < rw; rx++ {
				compID, panelID := r.fb.PickAt(x0+rx, py)
				buf[rowOff+rx] = pick.EncodePickID(compID, panelID)
			}
		}
		return buf, rw, rh
	}

	for ry := 0; ry < rh; ry++ {
		srcStart := (y0+ry)*w + x0
		dstStart := ry * rw
		copy(buf[dstStart:dstStart+rw], r.fb.PickIDs[srcStart:srcStart+rw])
	}
	return buf, rw, rh
}

// Close releases all renderer buffers and marks the renderer closed.
func (r *Renderer) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.lastFrameValid = false
	r.fb = nil
	if r.native != nil {
		err := r.native.Close()
		r.native = nil
		return err
	}
	return nil
}

func ensureRGBA(img *image.RGBA, w, h int) *image.RGBA {
	if img != nil && img.Rect.Min.X == 0 && img.Rect.Min.Y == 0 && img.Bounds().Dx() == w && img.Bounds().Dy() == h {
		return img
	}
	return image.NewRGBA(image.Rect(0, 0, w, h))
}

func copyRGBA(dst, src *image.RGBA, w, h int) {
	if dst == src {
		return
	}
	rowBytes := w * 4
	if dst.Stride == rowBytes && src.Stride == rowBytes && len(dst.Pix) >= rowBytes*h && len(src.Pix) >= rowBytes*h {
		copy(dst.Pix[:rowBytes*h], src.Pix[:rowBytes*h])
		return
	}
	for y := 0; y < h; y++ {
		dOff := y * dst.Stride
		sOff := y * src.Stride
		copy(dst.Pix[dOff:dOff+rowBytes], src.Pix[sOff:sOff+rowBytes])
	}
}
