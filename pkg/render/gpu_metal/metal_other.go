//go:build !darwin

package gpu_metal

import (
	"os"
	"runtime"
)

func getEnvRenderBackend() string {
	return os.Getenv(envRenderBackend)
}

func getEnvDisableMetal() string {
	return os.Getenv(envDisableMetal)
}

// ProbeCapabilities reports that Apple Metal requires darwin and falls back
// deterministically to swrast on non-macOS hosts.
func ProbeCapabilities() CapabilityReport {
	return probeNonDarwinCapabilities(runtime.GOOS, runtime.GOARCH, getEnvRenderBackend(), getEnvDisableMetal())
}

// Available always returns false on non-darwin hosts.
func Available() bool {
	return false
}

func newNativeMetalContext(int) (nativeMetalContext, error) {
	return nil, ErrUnavailable
}
