//go:build windows

package gpu_d3d11

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	d3dDriverTypeHardware   = 1
	d3d11SDKVersion         = 7
	d3dFeatureLevel11_1     = 0xb100
	d3dFeatureLevel11_0     = 0xb000
	d3dFeatureLevel10_1     = 0xa100
	dxgiFormatR8G8B8A8Unorm = 28
	d3d11UsageDefault       = 0
	d3d11UsageStaging       = 3
	d3d11BindRenderTarget   = 0x20
	d3d11CPUAccessRead      = 0x20000
	d3d11MapRead            = 1
)

var (
	modD3D11              = syscall.NewLazyDLL("d3d11.dll")
	procD3D11CreateDevice = modD3D11.NewProc("D3D11CreateDevice")
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var iidIDXGIDevice = comGUID{
	Data1: 0x54ec77fa,
	Data2: 0x1377,
	Data3: 0x44e6,
	Data4: [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c},
}

type comObject struct {
	vtbl *[128]uintptr
}

func comRelease(ptr **comObject) {
	if ptr == nil || *ptr == nil {
		return
	}
	obj := *ptr
	*ptr = nil
	_, _, _ = syscall.SyscallN(obj.vtbl[2], uintptr(unsafe.Pointer(obj)))
}

type dxgiSampleDesc struct {
	Count   uint32
	Quality uint32
}

type d3d11Texture2DDesc struct {
	Width          uint32
	Height         uint32
	MipLevels      uint32
	ArraySize      uint32
	Format         uint32
	SampleDesc     dxgiSampleDesc
	Usage          uint32
	BindFlags      uint32
	CPUAccessFlags uint32
	MiscFlags      uint32
}

type d3d11MappedSubresource struct {
	pData      *byte
	rowPitch   uint32
	depthPitch uint32
}

type dxgiAdapterDesc struct {
	Description           [128]uint16
	VendorId              uint32
	DeviceId              uint32
	SubSysId              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	AdapterLuid           [2]uint32
}

func getEnvRenderBackend() string {
	return os.Getenv(envRenderBackend)
}

func getEnvDisableD3D11() string {
	return os.Getenv(envDisableD3D11)
}

func createD3D11Device() (dev *comObject, ctx *comObject, featureLevel uint32, err error) {
	if findErr := procD3D11CreateDevice.Find(); findErr != nil {
		return nil, nil, 0, fmt.Errorf("%w: d3d11.dll unavailable (%v)", ErrUnavailable, findErr)
	}
	levels := [3]uint32{d3dFeatureLevel11_1, d3dFeatureLevel11_0, d3dFeatureLevel10_1}
	hr, _, _ := procD3D11CreateDevice.Call(
		0, // default IDXGIAdapter
		d3dDriverTypeHardware,
		0, // software module
		0, // flags
		uintptr(unsafe.Pointer(&levels[0])),
		uintptr(len(levels)),
		d3d11SDKVersion,
		uintptr(unsafe.Pointer(&dev)),
		uintptr(unsafe.Pointer(&featureLevel)),
		uintptr(unsafe.Pointer(&ctx)),
	)
	runtime.KeepAlive(&levels)
	if int32(hr) < 0 || dev == nil || ctx == nil {
		comRelease(&ctx)
		comRelease(&dev)
		return nil, nil, 0, fmt.Errorf("%w: D3D11CreateDevice failed (HRESULT 0x%08x)", ErrUnavailable, uint32(hr))
	}
	return dev, ctx, featureLevel, nil
}

func queryAdapterName(dev *comObject) string {
	if dev == nil {
		return "Direct3D 11 Hardware Adapter"
	}
	var dxgiDev *comObject
	hr, _, _ := syscall.SyscallN(
		dev.vtbl[0], // IUnknown::QueryInterface
		uintptr(unsafe.Pointer(dev)),
		uintptr(unsafe.Pointer(&iidIDXGIDevice)),
		uintptr(unsafe.Pointer(&dxgiDev)),
	)
	if int32(hr) < 0 || dxgiDev == nil {
		return "Direct3D 11 Hardware Adapter"
	}
	defer comRelease(&dxgiDev)

	var adapter *comObject
	hr, _, _ = syscall.SyscallN(
		dxgiDev.vtbl[7], // IDXGIDevice::GetAdapter
		uintptr(unsafe.Pointer(dxgiDev)),
		uintptr(unsafe.Pointer(&adapter)),
	)
	if int32(hr) < 0 || adapter == nil {
		return "Direct3D 11 Hardware Adapter"
	}
	defer comRelease(&adapter)

	var desc dxgiAdapterDesc
	hr, _, _ = syscall.SyscallN(
		adapter.vtbl[8], // IDXGIAdapter::GetDesc
		uintptr(unsafe.Pointer(adapter)),
		uintptr(unsafe.Pointer(&desc)),
	)
	if int32(hr) < 0 {
		return "Direct3D 11 Hardware Adapter"
	}
	name := strings.TrimSpace(syscall.UTF16ToString(desc.Description[:]))
	if name == "" {
		return "Direct3D 11 Hardware Adapter"
	}
	return name
}

func resolveD3D11MSAA(dev *comObject, preferred int) int {
	if dev == nil {
		return 1
	}
	candidates := [4]int{preferred, 4, 2, 1}
	for _, s := range candidates {
		if s != 1 && s != 2 && s != 4 && s != 8 {
			continue
		}
		var qualityLevels uint32
		hr, _, _ := syscall.SyscallN(
			dev.vtbl[29], // ID3D11Device::CheckMultisampleQualityLevels
			uintptr(unsafe.Pointer(dev)),
			dxgiFormatR8G8B8A8Unorm,
			uintptr(uint32(s)),
			uintptr(unsafe.Pointer(&qualityLevels)),
		)
		if int32(hr) >= 0 && qualityLevels > 0 {
			return s
		}
	}
	return 1
}

func formatFeatureLevel(fl uint32) string {
	switch fl {
	case d3dFeatureLevel11_1:
		return "11.1"
	case d3dFeatureLevel11_0:
		return "11.0"
	case d3dFeatureLevel10_1:
		return "10.1"
	default:
		return fmt.Sprintf("0x%x", fl)
	}
}

func probeNativeD3D11() d3d11HardwareInfo {
	dev, ctx, fl, err := createD3D11Device()
	if err != nil {
		return d3d11HardwareInfo{
			available: false,
			reason:    err.Error(),
		}
	}
	defer comRelease(&dev)
	defer comRelease(&ctx)

	devName := queryAdapterName(dev)
	maxMSAA := resolveD3D11MSAA(dev, 8)
	prefMSAA := resolveD3D11MSAA(dev, defaultMSAA)
	drv := fmt.Sprintf("Direct3D %s (%dx MSAA)", formatFeatureLevel(fl), prefMSAA)
	return d3d11HardwareInfo{
		available:  true,
		deviceName: devName,
		driverInfo: drv,
		maxMSAA:    maxMSAA,
	}
}

// ProbeCapabilities inspects Windows Direct3D 11 runtime support via pure-Go
// d3d11.dll COM vtable probing without requiring CGO or the Windows SDK.
func ProbeCapabilities() CapabilityReport {
	if runtime.GOOS != "windows" {
		return probeNonWindowsCapabilities(runtime.GOOS, runtime.GOARCH, getEnvRenderBackend(), getEnvDisableD3D11())
	}
	return probeWindowsCapabilitiesWithNative(runtime.GOARCH, getEnvRenderBackend(), getEnvDisableD3D11(), probeNativeD3D11())
}

// Available reports whether a native hardware Direct3D 11 device context can be
// created directly without software fallback.
func Available() bool {
	return ProbeCapabilities().HardwareAvailable
}

type windowsD3D11Context struct {
	mu         sync.Mutex
	closed     bool
	device     *comObject
	ctx        *comObject
	msaaTex    *comObject
	rtv        *comObject
	resolveTex *comObject
	stagingTex *comObject
	width      int
	height     int
	msaa       int
	deviceName string
	driverInfo string
}

func newNativeD3D11Context(preferredMSAA int) (nativeD3D11Context, error) {
	dev, ctx, fl, err := createD3D11Device()
	if err != nil {
		return nil, err
	}
	msaa := resolveD3D11MSAA(dev, preferredMSAA)
	devName := queryAdapterName(dev)
	drv := fmt.Sprintf("Direct3D %s (%dx MSAA)", formatFeatureLevel(fl), msaa)
	return &windowsD3D11Context{
		device:     dev,
		ctx:        ctx,
		msaa:       msaa,
		deviceName: devName,
		driverInfo: drv,
	}, nil
}

func (d *windowsD3D11Context) DeviceName() string {
	return d.deviceName
}

func (d *windowsD3D11Context) DriverInfo() string {
	return d.driverInfo
}

func (d *windowsD3D11Context) MSAASamples() int {
	return d.msaa
}

func (d *windowsD3D11Context) releaseTargetsLocked() {
	comRelease(&d.stagingTex)
	comRelease(&d.resolveTex)
	comRelease(&d.rtv)
	comRelease(&d.msaaTex)
	d.width = 0
	d.height = 0
}

func (d *windowsD3D11Context) createTexture2DLocked(desc *d3d11Texture2DDesc) (*comObject, error) {
	var tex *comObject
	hr, _, _ := syscall.SyscallN(
		d.device.vtbl[5], // ID3D11Device::CreateTexture2D
		uintptr(unsafe.Pointer(d.device)),
		uintptr(unsafe.Pointer(desc)),
		0,
		uintptr(unsafe.Pointer(&tex)),
	)
	if int32(hr) < 0 || tex == nil {
		return nil, fmt.Errorf("gpu_d3d11: CreateTexture2D failed (HRESULT 0x%08x)", uint32(hr))
	}
	return tex, nil
}

func (d *windowsD3D11Context) ensureTargetsLocked(w, h int) error {
	if d.width == w && d.height == h && d.msaaTex != nil && d.rtv != nil && d.resolveTex != nil && d.stagingTex != nil {
		return nil
	}
	d.releaseTargetsLocked()

	msaaDesc := d3d11Texture2DDesc{
		Width:      uint32(w),
		Height:     uint32(h),
		MipLevels:  1,
		ArraySize:  1,
		Format:     dxgiFormatR8G8B8A8Unorm,
		SampleDesc: dxgiSampleDesc{Count: uint32(d.msaa), Quality: 0},
		Usage:      d3d11UsageDefault,
		BindFlags:  d3d11BindRenderTarget,
	}
	msaaTex, err := d.createTexture2DLocked(&msaaDesc)
	if err != nil {
		return err
	}

	var rtv *comObject
	hr, _, _ := syscall.SyscallN(
		d.device.vtbl[9], // ID3D11Device::CreateRenderTargetView
		uintptr(unsafe.Pointer(d.device)),
		uintptr(unsafe.Pointer(msaaTex)),
		0,
		uintptr(unsafe.Pointer(&rtv)),
	)
	if int32(hr) < 0 || rtv == nil {
		comRelease(&msaaTex)
		return fmt.Errorf("gpu_d3d11: CreateRenderTargetView failed (HRESULT 0x%08x)", uint32(hr))
	}

	resolveDesc := d3d11Texture2DDesc{
		Width:      uint32(w),
		Height:     uint32(h),
		MipLevels:  1,
		ArraySize:  1,
		Format:     dxgiFormatR8G8B8A8Unorm,
		SampleDesc: dxgiSampleDesc{Count: 1, Quality: 0},
		Usage:      d3d11UsageDefault,
	}
	resolveTex, err := d.createTexture2DLocked(&resolveDesc)
	if err != nil {
		comRelease(&rtv)
		comRelease(&msaaTex)
		return err
	}

	stagingDesc := d3d11Texture2DDesc{
		Width:          uint32(w),
		Height:         uint32(h),
		MipLevels:      1,
		ArraySize:      1,
		Format:         dxgiFormatR8G8B8A8Unorm,
		SampleDesc:     dxgiSampleDesc{Count: 1, Quality: 0},
		Usage:          d3d11UsageStaging,
		CPUAccessFlags: d3d11CPUAccessRead,
	}
	stagingTex, err := d.createTexture2DLocked(&stagingDesc)
	if err != nil {
		comRelease(&resolveTex)
		comRelease(&rtv)
		comRelease(&msaaTex)
		return err
	}

	d.msaaTex = msaaTex
	d.rtv = rtv
	d.resolveTex = resolveTex
	d.stagingTex = stagingTex
	d.width = w
	d.height = h
	return nil
}

func (d *windowsD3D11Context) RenderFrame(dst []byte, w, h int, clearRGBA [4]float32, srcRGBA []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.device == nil || d.ctx == nil {
		return ErrUnavailable
	}
	rowBytes := w * 4
	need := rowBytes * h
	if w < 1 || h < 1 || len(dst) < need {
		return fmt.Errorf("gpu_d3d11: invalid render target bounds %dx%d (dst=%d)", w, h, len(dst))
	}
	if err := d.ensureTargetsLocked(w, h); err != nil {
		return err
	}

	// Bind and clear the 4x MSAA offscreen render target view.
	rtvPtr := d.rtv
	_, _, _ = syscall.SyscallN(
		d.ctx.vtbl[33], // ID3D11DeviceContext::OMSetRenderTargets
		uintptr(unsafe.Pointer(d.ctx)),
		1,
		uintptr(unsafe.Pointer(&rtvPtr)),
		0,
	)
	_, _, _ = syscall.SyscallN(
		d.ctx.vtbl[50], // ID3D11DeviceContext::ClearRenderTargetView
		uintptr(unsafe.Pointer(d.ctx)),
		uintptr(unsafe.Pointer(d.rtv)),
		uintptr(unsafe.Pointer(&clearRGBA[0])),
	)

	// Resolve MSAA color target to single-sample texture.
	if d.msaa > 1 {
		_, _, _ = syscall.SyscallN(
			d.ctx.vtbl[57], // ID3D11DeviceContext::ResolveSubresource
			uintptr(unsafe.Pointer(d.ctx)),
			uintptr(unsafe.Pointer(d.resolveTex)),
			0,
			uintptr(unsafe.Pointer(d.msaaTex)),
			0,
			dxgiFormatR8G8B8A8Unorm,
		)
	} else {
		_, _, _ = syscall.SyscallN(
			d.ctx.vtbl[47], // ID3D11DeviceContext::CopyResource
			uintptr(unsafe.Pointer(d.ctx)),
			uintptr(unsafe.Pointer(d.resolveTex)),
			uintptr(unsafe.Pointer(d.msaaTex)),
		)
	}

	// Upload rasterized scene RGBA into the resolve target when supplied.
	if len(srcRGBA) >= need {
		_, _, _ = syscall.SyscallN(
			d.ctx.vtbl[48], // ID3D11DeviceContext::UpdateSubresource
			uintptr(unsafe.Pointer(d.ctx)),
			uintptr(unsafe.Pointer(d.resolveTex)),
			0,
			0,
			uintptr(unsafe.Pointer(&srcRGBA[0])),
			uintptr(uint32(rowBytes)),
			0,
		)
	}

	// Copy to CPU-readable staging texture and map for linear RGBA readback.
	_, _, _ = syscall.SyscallN(
		d.ctx.vtbl[47], // ID3D11DeviceContext::CopyResource
		uintptr(unsafe.Pointer(d.ctx)),
		uintptr(unsafe.Pointer(d.stagingTex)),
		uintptr(unsafe.Pointer(d.resolveTex)),
	)

	var mapped d3d11MappedSubresource
	hr, _, _ := syscall.SyscallN(
		d.ctx.vtbl[14], // ID3D11DeviceContext::Map
		uintptr(unsafe.Pointer(d.ctx)),
		uintptr(unsafe.Pointer(d.stagingTex)),
		0,
		d3d11MapRead,
		0,
		uintptr(unsafe.Pointer(&mapped)),
	)
	if int32(hr) < 0 || mapped.pData == nil {
		return fmt.Errorf("gpu_d3d11: Map staging texture failed (HRESULT 0x%08x)", uint32(hr))
	}
	defer func() {
		_, _, _ = syscall.SyscallN(
			d.ctx.vtbl[15], // ID3D11DeviceContext::Unmap
			uintptr(unsafe.Pointer(d.ctx)),
			uintptr(unsafe.Pointer(d.stagingTex)),
			0,
		)
	}()

	pitch := int(mapped.rowPitch)
	if pitch < rowBytes {
		return fmt.Errorf("gpu_d3d11: mapped rowPitch %d < rowBytes %d", pitch, rowBytes)
	}
	srcView := unsafe.Slice(mapped.pData, pitch*h)
	for y := 0; y < h; y++ {
		copy(dst[y*rowBytes:(y+1)*rowBytes], srcView[y*pitch:y*pitch+rowBytes])
	}
	runtime.KeepAlive(srcRGBA)
	runtime.KeepAlive(&clearRGBA)
	return nil
}

func (d *windowsD3D11Context) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	d.releaseTargetsLocked()
	comRelease(&d.ctx)
	comRelease(&d.device)
	return nil
}
