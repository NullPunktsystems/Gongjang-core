//go:build windows

package viewport

import "os"

func newNativePlatformBackend() ViewportBackendResolution {
	return ResolveViewportBackend("windows", os.Getenv(envViewportRenderBackend), DefaultViewportBackendFactory())
}
