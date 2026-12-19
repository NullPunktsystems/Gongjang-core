//go:build darwin && !cgo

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

func probeNativeMetal() metalHardwareInfo {
	return metalHardwareInfo{
		available: false,
		reason:    "metal native driver bridge requires cgo; using swrast fallback",
	}
}

// ProbeCapabilities reports deterministic swrast fallback when built for darwin
// without cgo (e.g. CGO_ENABLED=0 cross-compiles).
func ProbeCapabilities() CapabilityReport {
	if runtime.GOOS != "darwin" {
		return probeNonDarwinCapabilities(runtime.GOOS, runtime.GOARCH, getEnvRenderBackend(), getEnvDisableMetal())
	}
	return probeDarwinCapabilitiesWithNative(runtime.GOARCH, getEnvRenderBackend(), getEnvDisableMetal(), probeNativeMetal())
}

// Available always returns false when cgo is disabled on darwin.
func Available() bool {
	return false
}

func newNativeMetalContext(int) (nativeMetalContext, error) {
	return nil, ErrUnavailable
}
