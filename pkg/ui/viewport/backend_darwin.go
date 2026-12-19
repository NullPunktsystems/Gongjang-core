//go:build darwin

package viewport

import "os"

func newNativePlatformBackend() ViewportBackendResolution {
	return ResolveViewportBackend("darwin", os.Getenv(envViewportRenderBackend), DefaultViewportBackendFactory())
}
