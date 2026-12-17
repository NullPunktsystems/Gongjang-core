//go:build windows

package gpu_d3d11

import (
	"os"
	"runtime"
)

func getEnvRenderBackend() string {
	return os.Getenv(envRenderBackend)
}

func getEnvDisableD3D11() string {
	return os.Getenv(envDisableD3D11)
}

// ProbeCapabilities inspects Windows Direct3D 11 runtime support without
// requiring the Windows SDK, DXGI C headers, CGO, or the Vulkan SDK at compile time.
func ProbeCapabilities() CapabilityReport {
	if runtime.GOOS != "windows" {
		return probeNonWindowsCapabilities(runtime.GOOS, runtime.GOARCH, getEnvRenderBackend(), getEnvDisableD3D11())
	}
	return probeWindowsCapabilities(runtime.GOARCH, getEnvRenderBackend(), getEnvDisableD3D11())
}

// Available reports whether a native hardware Direct3D 11 device context can be
// created directly without software fallback.
func Available() bool {
	return ProbeCapabilities().HardwareAvailable
}
