//go:build !windows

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

// ProbeCapabilities reports that Direct3D 11 requires windows and falls back
// deterministically to swrast on non-Windows hosts.
func ProbeCapabilities() CapabilityReport {
	return probeNonWindowsCapabilities(runtime.GOOS, runtime.GOARCH, getEnvRenderBackend(), getEnvDisableD3D11())
}

// Available always returns false on non-windows hosts.
func Available() bool {
	return false
}

func newNativeD3D11Context(int) (nativeD3D11Context, error) {
	return nil, ErrUnavailable
}
