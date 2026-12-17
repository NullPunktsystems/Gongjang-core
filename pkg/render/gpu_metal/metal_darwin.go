//go:build darwin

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

// ProbeCapabilities inspects macOS Metal runtime support without requiring
// Xcode, Objective-C Metal headers, MoltenVK, or the Vulkan SDK at compile time.
func ProbeCapabilities() CapabilityReport {
	if runtime.GOOS != "darwin" {
		return probeNonDarwinCapabilities(runtime.GOOS, runtime.GOARCH, getEnvRenderBackend(), getEnvDisableMetal())
	}
	return probeDarwinCapabilities(runtime.GOARCH, getEnvRenderBackend(), getEnvDisableMetal())
}

// Available reports whether a native hardware Metal device context can be
// created directly without software fallback.
func Available() bool {
	return ProbeCapabilities().HardwareAvailable
}
