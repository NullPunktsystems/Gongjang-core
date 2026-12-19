//go:build darwin && cgo

package gpu_metal

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Metal -framework Foundation -framework CoreGraphics
#include "metal_bridge_darwin.h"
*/
import "C"

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"
)

func getEnvRenderBackend() string {
	return os.Getenv(envRenderBackend)
}

func getEnvDisableMetal() string {
	return os.Getenv(envDisableMetal)
}

func probeNativeMetal() metalHardwareInfo {
	var res C.NPMetalProbeResult
	C.np_metal_probe(&res)
	if res.available == 0 {
		reason := strings.TrimSpace(C.GoString(&res.reason[0]))
		if reason == "" {
			reason = "no Metal GPU device available; using swrast fallback"
		}
		return metalHardwareInfo{
			available: false,
			reason:    reason,
		}
	}
	dev := strings.TrimSpace(C.GoString(&res.device_name[0]))
	if dev == "" {
		dev = "Apple Metal GPU"
	}
	drv := strings.TrimSpace(C.GoString(&res.driver_info[0]))
	if drv == "" {
		drv = "Apple Metal"
	}
	return metalHardwareInfo{
		available:  true,
		deviceName: dev,
		driverInfo: drv,
		maxMSAA:    int(res.max_msaa),
	}
}

// ProbeCapabilities inspects macOS Metal runtime support via the native Metal
// Objective-C bridge and reports hardware or fallback readiness.
func ProbeCapabilities() CapabilityReport {
	if runtime.GOOS != "darwin" {
		return probeNonDarwinCapabilities(runtime.GOOS, runtime.GOARCH, getEnvRenderBackend(), getEnvDisableMetal())
	}
	return probeDarwinCapabilitiesWithNative(runtime.GOARCH, getEnvRenderBackend(), getEnvDisableMetal(), probeNativeMetal())
}

// Available reports whether a native hardware Metal device context can be
// created directly without software fallback.
func Available() bool {
	return ProbeCapabilities().HardwareAvailable
}

type darwinMetalContext struct {
	mu         sync.Mutex
	ctx        *C.NPMetalContext
	closed     bool
	deviceName string
	driverInfo string
	msaa       int
}

func newNativeMetalContext(preferredMSAA int) (nativeMetalContext, error) {
	var errBuf [256]C.char
	ctx := C.np_metal_create(C.int(preferredMSAA), &errBuf[0], C.size_t(len(errBuf)))
	if ctx == nil {
		msg := strings.TrimSpace(C.GoString(&errBuf[0]))
		if msg == "" {
			return nil, ErrUnavailable
		}
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, msg)
	}

	var devBuf [256]C.char
	var drvBuf [256]C.char
	var resolvedMSAA C.int
	C.np_metal_info(ctx, &devBuf[0], C.size_t(len(devBuf)), &drvBuf[0], C.size_t(len(drvBuf)), &resolvedMSAA)

	dev := strings.TrimSpace(C.GoString(&devBuf[0]))
	if dev == "" {
		dev = "Apple Metal GPU"
	}
	drv := strings.TrimSpace(C.GoString(&drvBuf[0]))
	if drv == "" {
		drv = fmt.Sprintf("Apple Metal (%dx MSAA)", int(resolvedMSAA))
	}
	return &darwinMetalContext{
		ctx:        ctx,
		deviceName: dev,
		driverInfo: drv,
		msaa:       int(resolvedMSAA),
	}, nil
}

func (m *darwinMetalContext) DeviceName() string {
	return m.deviceName
}

func (m *darwinMetalContext) DriverInfo() string {
	return m.driverInfo
}

func (m *darwinMetalContext) MSAASamples() int {
	return m.msaa
}

func (m *darwinMetalContext) RenderFrame(dst []byte, w, h int, clearRGBA [4]float32, srcRGBA []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx == nil {
		return ErrUnavailable
	}
	need := w * h * 4
	if w < 1 || h < 1 || len(dst) < need {
		return fmt.Errorf("gpu_metal: invalid render target bounds %dx%d (dst=%d)", w, h, len(dst))
	}
	var srcPtr *C.uint8_t
	if len(srcRGBA) >= need {
		srcPtr = (*C.uint8_t)(unsafe.Pointer(&srcRGBA[0]))
	}
	dstPtr := (*C.uint8_t)(unsafe.Pointer(&dst[0]))
	clearPtr := (*C.float)(unsafe.Pointer(&clearRGBA[0]))
	var errBuf [256]C.char

	rc := C.np_metal_render_frame(
		m.ctx,
		C.int(w),
		C.int(h),
		clearPtr,
		srcPtr,
		dstPtr,
		&errBuf[0],
		C.size_t(len(errBuf)),
	)
	if rc != 0 {
		msg := strings.TrimSpace(C.GoString(&errBuf[0]))
		if msg == "" {
			msg = "Metal render pass failed"
		}
		return fmt.Errorf("gpu_metal: %s", msg)
	}
	return nil
}

func (m *darwinMetalContext) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	if m.ctx != nil {
		C.np_metal_destroy(m.ctx)
		m.ctx = nil
	}
	return nil
}
