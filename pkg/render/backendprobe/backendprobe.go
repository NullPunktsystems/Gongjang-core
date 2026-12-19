package backendprobe

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpu_d3d11"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpu_metal"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
)

// Canonical cross-platform GPU and CPU viewport render backend identifiers.
const (
	RenderBackendVulkan = "vulkan"
	RenderBackendMetal  = "metal"
	RenderBackendD3D11  = "d3d11"
	RenderBackendSWRast = "swrast"

	EnvRenderBackendOverride = "NULLPUNKT_RENDER_BACKEND"
	EnvDisableVulkan         = "NULLPUNKT_DISABLE_VULKAN"
)

// BackendCapabilityReport describes hardware render capabilities for a backend
// across Vulkan (Linux), Metal (macOS), Direct3D 11 (Windows), and swrast.
type BackendCapabilityReport struct {
	BackendID         string `json:"backend_id"`
	OS                string `json:"os"`
	Arch              string `json:"arch"`
	HardwareAvailable bool   `json:"hardware_available"`
	DeviceName        string `json:"device_name,omitempty"`
	DriverInfo        string `json:"driver_info,omitempty"`
	MSAA              int    `json:"msaa,omitempty"`
	FallbackBackend   string `json:"fallback_backend,omitempty"`
	Reason            string `json:"reason,omitempty"`
}

// BackendProbe queries hardware render capabilities for a candidate backend ID
// ("vulkan", "metal", or "d3d11").
type BackendProbe interface {
	ProbeCapabilities(backendID string) BackendCapabilityReport
}

// BackendProbeFunc adapts a plain function to BackendProbe.
type BackendProbeFunc func(backendID string) BackendCapabilityReport

// ProbeCapabilities implements BackendProbe.
func (f BackendProbeFunc) ProbeCapabilities(backendID string) BackendCapabilityReport {
	if f == nil {
		return BackendCapabilityReport{
			BackendID:         backendID,
			HardwareAvailable: false,
			FallbackBackend:   RenderBackendSWRast,
			Reason:            "no capability probe registered",
		}
	}
	return f(backendID)
}

// MultiBackendProbe dispatches capability probes to per-backend callbacks.
type MultiBackendProbe struct {
	Vulkan func() BackendCapabilityReport
	Metal  func() BackendCapabilityReport
	D3D11  func() BackendCapabilityReport
}

// ProbeCapabilities implements BackendProbe for all three hardware backends.
func (m MultiBackendProbe) ProbeCapabilities(backendID string) BackendCapabilityReport {
	switch NormalizeBackendToken(backendID) {
	case RenderBackendVulkan:
		if m.Vulkan != nil {
			return m.Vulkan()
		}
	case RenderBackendMetal:
		if m.Metal != nil {
			return m.Metal()
		}
	case RenderBackendD3D11:
		if m.D3D11 != nil {
			return m.D3D11()
		}
	}
	return BackendCapabilityReport{
		BackendID:         NormalizeBackendToken(backendID),
		HardwareAvailable: false,
		FallbackBackend:   RenderBackendSWRast,
		Reason:            fmt.Sprintf("backend %q probe not linked", backendID),
	}
}

// RenderBackendSelection captures the resolved runtime viewport backend and status label.
type RenderBackendSelection struct {
	OS                  string                  `json:"os"`
	Arch                string                  `json:"arch"`
	RequestedBackend    string                  `json:"requested_backend"`
	SelectedBackend     string                  `json:"selected_backend"`
	HardwareAccelerated bool                    `json:"hardware_accelerated"`
	IsFallback          bool                    `json:"is_fallback"`
	DeviceName          string                  `json:"device_name,omitempty"`
	DriverInfo          string                  `json:"driver_info,omitempty"`
	MSAA                int                     `json:"msaa,omitempty"`
	StatusLabel         string                  `json:"status_label"`
	Reason              string                  `json:"reason,omitempty"`
	Report              BackendCapabilityReport `json:"report"`
}

// DefaultPlatformBackendProbe binds cross-OS hardware capability probes
// (gpuvk on Linux, gpu_metal on macOS, gpu_d3d11 on Windows) into a MultiBackendProbe.
func DefaultPlatformBackendProbe() MultiBackendProbe {
	return MultiBackendProbe{
		Vulkan: func() BackendCapabilityReport {
			disabled := strings.TrimSpace(os.Getenv(EnvDisableVulkan))
			if disabled == "1" || strings.EqualFold(disabled, "true") {
				return BackendCapabilityReport{
					BackendID:         RenderBackendVulkan,
					OS:                runtime.GOOS,
					Arch:              runtime.GOARCH,
					HardwareAvailable: false,
					FallbackBackend:   RenderBackendSWRast,
					Reason:            "disabled via NULLPUNKT_DISABLE_VULKAN",
				}
			}
			avail := gpuvk.Available()
			reason := ""
			if !avail {
				reason = "hardware Vulkan ICD unavailable"
			}
			return BackendCapabilityReport{
				BackendID:         RenderBackendVulkan,
				OS:                runtime.GOOS,
				Arch:              runtime.GOARCH,
				HardwareAvailable: avail,
				MSAA:              4,
				FallbackBackend:   RenderBackendSWRast,
				Reason:            reason,
			}
		},
		Metal: func() BackendCapabilityReport {
			rep := gpu_metal.ProbeCapabilities()
			return BackendCapabilityReport{
				BackendID:         rep.Backend,
				OS:                rep.GOOS,
				Arch:              rep.GOARCH,
				HardwareAvailable: rep.HardwareAvailable,
				DeviceName:        rep.DeviceName,
				DriverInfo:        rep.DriverInfo,
				MSAA:              rep.PreferredMSAA,
				FallbackBackend:   rep.FallbackBackend,
				Reason:            rep.Reason,
			}
		},
		D3D11: func() BackendCapabilityReport {
			rep := gpu_d3d11.ProbeCapabilities()
			return BackendCapabilityReport{
				BackendID:         rep.Backend,
				OS:                rep.GOOS,
				Arch:              rep.GOARCH,
				HardwareAvailable: rep.HardwareAvailable,
				DeviceName:        rep.DeviceName,
				DriverInfo:        rep.DriverInfo,
				MSAA:              rep.PreferredMSAA,
				FallbackBackend:   rep.FallbackBackend,
				Reason:            rep.Reason,
			}
		},
	}
}

// SelectDefaultRenderBackend resolves the host render backend using hardware
// capability probes with deterministic swrast fallback.
func SelectDefaultRenderBackend() RenderBackendSelection {
	return SelectHostRenderBackend(DefaultPlatformBackendProbe())
}

// SelectHostRenderBackend resolves the active host OS/Arch render backend using
// runtime.GOOS, runtime.GOARCH, and NULLPUNKT_RENDER_BACKEND.
func SelectHostRenderBackend(probe BackendProbe) RenderBackendSelection {
	var fn BackendProbeFunc
	if probe != nil {
		fn = probe.ProbeCapabilities
	}
	return SelectRenderBackend(runtime.GOOS, runtime.GOARCH, os.Getenv(EnvRenderBackendOverride), fn)
}

// SelectRenderBackend deterministically selects the primary GPU backend for the target
// platform (vulkan on linux, metal on darwin, d3d11 on windows) and falls back to swrast
// when hardware acceleration is unavailable or NULLPUNKT_RENDER_BACKEND=swrast is set.
func SelectRenderBackend(goos, goarch, envOverride string, probe BackendProbeFunc) RenderBackendSelection {
	normOS := strings.ToLower(strings.TrimSpace(goos))
	normArch := strings.ToLower(strings.TrimSpace(goarch))
	override := NormalizeBackendToken(envOverride)

	native := NativeHardwareBackendForOS(normOS)
	requested := native
	if override != "" {
		requested = override
	}

	if override == RenderBackendSWRast {
		rep := BackendCapabilityReport{
			BackendID:         RenderBackendSWRast,
			OS:                normOS,
			Arch:              normArch,
			HardwareAvailable: false,
			Reason:            "forced software rasterizer via NULLPUNKT_RENDER_BACKEND=swrast",
		}
		return RenderBackendSelection{
			OS:                  normOS,
			Arch:                normArch,
			RequestedBackend:    RenderBackendSWRast,
			SelectedBackend:     RenderBackendSWRast,
			HardwareAccelerated: false,
			IsFallback:          false,
			StatusLabel:         "CPU: swrast",
			Reason:              rep.Reason,
			Report:              rep,
		}
	}

	if requested != RenderBackendVulkan && requested != RenderBackendMetal && requested != RenderBackendD3D11 {
		reason := fmt.Sprintf("no hardware backend defined for os=%q", normOS)
		isFallback := false
		if override != "" && override != RenderBackendSWRast {
			reason = fmt.Sprintf("unrecognized NULLPUNKT_RENDER_BACKEND=%q; falling back to swrast", strings.TrimSpace(envOverride))
			isFallback = true
		}
		rep := BackendCapabilityReport{
			BackendID:         requested,
			OS:                normOS,
			Arch:              normArch,
			HardwareAvailable: false,
			FallbackBackend:   RenderBackendSWRast,
			Reason:            reason,
		}
		label := "CPU: swrast"
		if isFallback {
			label = "CPU: swrast (fallback)"
		}
		return RenderBackendSelection{
			OS:                  normOS,
			Arch:                normArch,
			RequestedBackend:    requested,
			SelectedBackend:     RenderBackendSWRast,
			HardwareAccelerated: false,
			IsFallback:          isFallback,
			StatusLabel:         label,
			Reason:              reason,
			Report:              rep,
		}
	}

	if !BackendCompatibleWithOS(requested, normOS) {
		reason := fmt.Sprintf("%s backend is unavailable on %s", requested, normOS)
		rep := BackendCapabilityReport{
			BackendID:         requested,
			OS:                normOS,
			Arch:              normArch,
			HardwareAvailable: false,
			FallbackBackend:   RenderBackendSWRast,
			Reason:            reason,
		}
		return RenderBackendSelection{
			OS:                  normOS,
			Arch:                normArch,
			RequestedBackend:    requested,
			SelectedBackend:     RenderBackendSWRast,
			HardwareAccelerated: false,
			IsFallback:          true,
			StatusLabel:         fmt.Sprintf("%s -> swrast fallback", BackendDisplayName(requested)),
			Reason:              reason,
			Report:              rep,
		}
	}

	var rep BackendCapabilityReport
	if probe != nil {
		rep = probe(requested)
	} else {
		rep = BackendCapabilityReport{
			BackendID:         requested,
			OS:                normOS,
			Arch:              normArch,
			HardwareAvailable: false,
			FallbackBackend:   RenderBackendSWRast,
			Reason:            "hardware capability probe unavailable",
		}
	}
	if rep.BackendID == "" {
		rep.BackendID = requested
	}
	if rep.OS == "" {
		rep.OS = normOS
	}
	if rep.Arch == "" {
		rep.Arch = normArch
	}

	if rep.HardwareAvailable {
		msaa := rep.MSAA
		if msaa <= 0 {
			msaa = 4
		}
		dev := strings.TrimSpace(rep.DeviceName)
		disp := BackendDisplayName(requested)
		status := fmt.Sprintf("%s (%dx MSAA)", disp, msaa)
		if dev != "" {
			status = fmt.Sprintf("%s: %s (%dx MSAA)", disp, dev, msaa)
		}
		return RenderBackendSelection{
			OS:                  normOS,
			Arch:                normArch,
			RequestedBackend:    requested,
			SelectedBackend:     requested,
			HardwareAccelerated: true,
			IsFallback:          false,
			DeviceName:          dev,
			DriverInfo:          strings.TrimSpace(rep.DriverInfo),
			MSAA:                msaa,
			StatusLabel:         status,
			Reason:              strings.TrimSpace(rep.Reason),
			Report:              rep,
		}
	}

	reason := strings.TrimSpace(rep.Reason)
	if reason == "" {
		reason = fmt.Sprintf("%s hardware context unavailable", requested)
	}
	if rep.FallbackBackend == "" {
		rep.FallbackBackend = RenderBackendSWRast
	}
	rep.Reason = reason
	return RenderBackendSelection{
		OS:                  normOS,
		Arch:                normArch,
		RequestedBackend:    requested,
		SelectedBackend:     RenderBackendSWRast,
		HardwareAccelerated: false,
		IsFallback:          true,
		StatusLabel:         fmt.Sprintf("%s -> swrast fallback", BackendDisplayName(requested)),
		Reason:              reason,
		Report:              rep,
	}
}

// NormalizeBackendToken normalizes user/env backend aliases to canonical backend IDs.
func NormalizeBackendToken(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto", "default":
		return ""
	case "vulkan", "vk", "gpuvk":
		return RenderBackendVulkan
	case "metal", "mtl", "gpu_metal":
		return RenderBackendMetal
	case "d3d11", "dx11", "direct3d11", "gpu_d3d11":
		return RenderBackendD3D11
	case "swrast", "cpu", "software", "soft":
		return RenderBackendSWRast
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// NativeHardwareBackendForOS returns the primary hardware backend ID for a GOOS.
func NativeHardwareBackendForOS(goos string) string {
	switch strings.ToLower(strings.TrimSpace(goos)) {
	case "linux":
		return RenderBackendVulkan
	case "darwin":
		return RenderBackendMetal
	case "windows":
		return RenderBackendD3D11
	default:
		return RenderBackendSWRast
	}
}

// BackendCompatibleWithOS reports whether backendID is supported on goos.
func BackendCompatibleWithOS(backendID, goos string) bool {
	switch backendID {
	case RenderBackendVulkan:
		return goos == "linux"
	case RenderBackendMetal:
		return goos == "darwin"
	case RenderBackendD3D11:
		return goos == "windows"
	case RenderBackendSWRast:
		return true
	default:
		return false
	}
}

// BackendDisplayName returns the human-readable display label for a backend ID.
func BackendDisplayName(backendID string) string {
	switch backendID {
	case RenderBackendVulkan:
		return "Vulkan"
	case RenderBackendMetal:
		return "Metal"
	case RenderBackendD3D11:
		return "D3D11"
	default:
		return "CPU: swrast"
	}
}
