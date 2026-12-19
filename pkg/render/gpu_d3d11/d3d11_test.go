package gpu_d3d11

import (
	"bytes"
	"errors"
	"image"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpu_metal"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

// gpuvkParityBackend verifies at compile time that *gpuvk.Renderer,
// *gpu_metal.Renderer, and *gpu_d3d11.Renderer satisfy an identical viewport
// render backend contract across Linux, macOS, and Windows.
type gpuvkParityBackend interface {
	DeviceName() string
	DriverInfo() string
	StatusLabel() string
	PathTraceSampleCount() int
	ResetPathTraceAccum()
	SetViewportShadingMode(gpuvk.ViewportShadingMode)
	ViewportShadingMode() gpuvk.ViewportShadingMode
	Render(dst *image.RGBA, s *scene.Scene, opts swrast.Options, sceneVersion uint64) (*image.RGBA, error)
	PickAt(x, y int) (uint32, uint32)
	PickRect(x0, y0, x1, y1 int) ([]uint32, int, int)
	Close() error
}

type crossOSFallbackBackend interface {
	gpuvkParityBackend
	IsFallback() bool
}

var (
	_ gpuvkParityBackend     = (*gpuvk.Renderer)(nil)
	_ gpuvkParityBackend     = (*Renderer)(nil)
	_ gpuvkParityBackend     = (*gpu_metal.Renderer)(nil)
	_ crossOSFallbackBackend = (*Renderer)(nil)
	_ crossOSFallbackBackend = (*gpu_metal.Renderer)(nil)
)

func buildTestScene() *scene.Scene {
	mb := &scene.MeshBuffer{
		Positions: []float32{
			-3, -3, 0,
			3, -3, 0,
			3, 3, 0,
			-3, 3, 0,
		},
		Indices:     []uint32{0, 1, 2, 0, 2, 3},
		ComponentID: []uint32{9, 9},
		PanelID:     []uint32{11, 12},
	}
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(42.0)
	return &scene.Scene{
		Primary:   mb,
		CompNames: map[uint32]string{9: "fuselage"},
	}
}

func TestD3D11ProbeCapabilitiesAndEnvOverrides(t *testing.T) {
	t.Setenv(envDisableD3D11, "")
	t.Setenv(envRenderBackend, "")

	rep1 := ProbeCapabilities()
	rep2 := ProbeCapabilities()
	if rep1 != rep2 {
		t.Fatalf("ProbeCapabilities not deterministic: %+v vs %+v", rep1, rep2)
	}
	if rep1.Backend != BackendID || rep1.FallbackBackend != FallbackBackendID || !rep1.FallbackAvailable {
		t.Fatalf("unexpected base CapabilityReport: %+v", rep1)
	}
	if runtime.GOOS != "windows" {
		if rep1.HardwareAvailable || Available() {
			t.Fatalf("expected D3D11 unavailable on %s", runtime.GOOS)
		}
		if rep1.Reason != "d3d11 requires windows" {
			t.Fatalf("Reason = %q, want %q", rep1.Reason, "d3d11 requires windows")
		}
	}

	// Windows capability helper checks (amd64 + arm64 + env overrides).
	amdRep := probeWindowsCapabilities("amd64", "", "")
	if amdRep.GOOS != "windows" || amdRep.GOARCH != "amd64" || amdRep.FallbackBackend != "swrast" || amdRep.HardwareAvailable {
		t.Fatalf("unexpected windows/amd64 report: %+v", amdRep)
	}
	armRep := probeWindowsCapabilities("arm64", "auto", "0")
	if armRep.GOOS != "windows" || armRep.GOARCH != "arm64" || armRep.FallbackBackend != "swrast" {
		t.Fatalf("unexpected windows/arm64 report: %+v", armRep)
	}

	t.Setenv(envDisableD3D11, "1")
	disRep := ProbeCapabilities()
	if disRep.HardwareAvailable || !strings.Contains(disRep.Reason, envDisableD3D11) {
		t.Fatalf("expected disable flag reason, got %+v", disRep)
	}

	t.Setenv(envDisableD3D11, "")
	t.Setenv(envRenderBackend, "swrast")
	swRep := ProbeCapabilities()
	if swRep.HardwareAvailable || !strings.Contains(swRep.Reason, "NULLPUNKT_RENDER_BACKEND=swrast") {
		t.Fatalf("expected swrast env override reason, got %+v", swRep)
	}

	t.Setenv(envRenderBackend, "metal")
	mtRep := ProbeCapabilities()
	if mtRep.HardwareAvailable || !strings.Contains(mtRep.Reason, "NULLPUNKT_RENDER_BACKEND=metal") {
		t.Fatalf("expected metal override reason, got %+v", mtRep)
	}
}

func TestD3D11StrictNewVsFallbackRenderAndPicking(t *testing.T) {
	t.Setenv(envDisableD3D11, "")
	t.Setenv(envRenderBackend, "")

	if !Available() {
		rStrict, err := New()
		if !errors.Is(err, ErrUnavailable) || rStrict != nil {
			t.Fatalf("strict New() = (%v, %v), want (nil, ErrUnavailable)", rStrict, err)
		}
	}

	simHW, err := NewWithOptions(BackendOptions{
		PreferredMSAA:            4,
		SimulatedHardwareForTest: true,
	})
	if err != nil {
		t.Fatalf("SimulatedHardwareForTest NewWithOptions failed: %v", err)
	}
	if simHW.IsFallback() {
		t.Fatalf("expected simulated hardware renderer IsFallback() == false")
	}
	if got := simHW.StatusLabel(); got != "D3D11 4x MSAA" {
		t.Fatalf("StatusLabel() = %q, want %q", got, "D3D11 4x MSAA")
	}
	_ = simHW.Close()

	// Env disable flag overrides even SimulatedHardwareForTest.
	t.Setenv(envDisableD3D11, "yes")
	if _, err := NewWithOptions(BackendOptions{SimulatedHardwareForTest: true}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable when NULLPUNKT_DISABLE_D3D11=yes, got %v", err)
	}
	t.Setenv(envDisableD3D11, "")

	r, err := NewWithFallback()
	if err != nil {
		t.Fatalf("NewWithFallback() failed: %v", err)
	}
	defer func() { _ = r.Close() }()

	if !r.IsFallback() {
		t.Fatalf("expected fallback mode on pure-Go build")
	}
	if got := r.StatusLabel(); got != "D3D11 -> swrast fallback" {
		t.Fatalf("StatusLabel() = %q, want %q", got, "D3D11 -> swrast fallback")
	}
	if r.DeviceName() == "" || r.DriverInfo() == "" {
		t.Fatalf("expected non-empty DeviceName/DriverInfo, got %q / %q", r.DeviceName(), r.DriverInfo())
	}

	sc := buildTestScene()
	opts := swrast.Options{
		Width:     96,
		Height:    72,
		Camera:    camera.DefaultIso(),
		Shading:   swrast.ShadingMatte,
		DarkTheme: false,
	}

	img1, err := r.Render(nil, sc, opts, 1)
	if err != nil || img1 == nil {
		t.Fatalf("Render failed: img=%v err=%v", img1, err)
	}
	if img1.Bounds().Dx() != 96 || img1.Bounds().Dy() != 72 {
		t.Fatalf("unexpected image bounds: %v", img1.Bounds())
	}

	dst := image.NewRGBA(image.Rect(0, 0, 96, 72))
	img2, err := r.Render(dst, sc, opts, 1)
	if err != nil || img2 != dst {
		t.Fatalf("expected dst reuse, got img=%p dst=%p err=%v", img2, dst, err)
	}
	if !bytes.Equal(img1.Pix, img2.Pix) {
		t.Fatalf("fallback swrast render is not bit-exact deterministic")
	}

	compID, panelID := r.PickAt(48, 36)
	if compID != 9 || (panelID != 11 && panelID != 12) {
		t.Fatalf("PickAt(48,36) = (comp=%d, panel=%d), want (9, 11|12)", compID, panelID)
	}
	if c, p := r.PickAt(-1, -1); c != 0 || p != 0 {
		t.Fatalf("out-of-bounds PickAt(-1,-1) = (%d,%d), want (0,0)", c, p)
	}
	if c, p := r.PickAt(96, 72); c != 0 || p != 0 {
		t.Fatalf("out-of-bounds PickAt(96,72) = (%d,%d), want (0,0)", c, p)
	}

	ids, rw, rh := r.PickRect(52, 40, 44, 32)
	if rw != 9 || rh != 9 || len(ids) != 81 {
		t.Fatalf("PickRect = (len=%d, %dx%d), want (81, 9x9)", len(ids), rw, rh)
	}
	var sawFuselage bool
	for _, raw := range ids {
		if c, _ := pick.DecodePickID(raw); c == 9 {
			sawFuselage = true
			break
		}
	}
	if !sawFuselage {
		t.Fatalf("PickRect around viewport center missed component 9")
	}

	if off, ow, oh := r.PickRect(-30, -20, -1, -1); off != nil || ow != 0 || oh != 0 {
		t.Fatalf("off-screen negative PickRect = (%v, %d, %d), want (nil, 0, 0)", off, ow, oh)
	}
	if off, ow, oh := r.PickRect(100, 100, 120, 120); off != nil || ow != 0 || oh != 0 {
		t.Fatalf("off-screen positive PickRect = (%v, %d, %d), want (nil, 0, 0)", off, ow, oh)
	}

	halfOpts := opts
	halfOpts.HalfRes = true
	if _, err := r.Render(nil, sc, halfOpts, 2); err != nil {
		t.Fatalf("HalfRes Render failed: %v", err)
	}
	if c, _ := r.PickAt(48, 36); c != 9 {
		t.Fatalf("HalfRes PickAt(48,36) comp=%d, want 9", c)
	}
	if hIDs, hw, hh := r.PickRect(46, 34, 50, 38); hw != 5 || hh != 5 || len(hIDs) != 25 {
		t.Fatalf("HalfRes PickRect = (%d, %dx%d), want (25, 5x5)", len(hIDs), hw, hh)
	}

	r.SetViewportShadingMode(ShadingPathTraced)
	if r.ViewportShadingMode() != ShadingPathTraced {
		t.Fatalf("ViewportShadingMode() = %v, want ShadingPathTraced", r.ViewportShadingMode())
	}
	_, _ = r.Render(nil, sc, opts, 3)
	_, _ = r.Render(nil, sc, opts, 3)
	if r.PathTraceSampleCount() != 2 {
		t.Fatalf("PathTraceSampleCount() = %d, want 2", r.PathTraceSampleCount())
	}
	r.ResetPathTraceAccum()
	if r.PathTraceSampleCount() != 0 {
		t.Fatalf("PathTraceSampleCount() after reset = %d, want 0", r.PathTraceSampleCount())
	}

	var nilR *Renderer
	if _, err := nilR.Render(nil, sc, opts, 1); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil Render err = %v, want ErrUnavailable", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close() err = %v", err)
	}
	if _, err := r.Render(nil, sc, opts, 1); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("closed Render err = %v, want ErrUnavailable", err)
	}
	if c, p := r.PickAt(48, 36); c != 0 || p != 0 {
		t.Fatalf("closed PickAt = (%d,%d), want (0,0)", c, p)
	}
}

func TestD3D11ConcurrentRenderAndShadingRace(t *testing.T) {
	t.Setenv(envDisableD3D11, "")
	t.Setenv(envRenderBackend, "")

	r, err := NewWithFallback()
	if err != nil {
		t.Fatalf("NewWithFallback: %v", err)
	}
	defer func() { _ = r.Close() }()

	sc := buildTestScene()
	modes := []ViewportShadingMode{
		ShadingCADWithEdges,
		ShadingCAD,
		ShadingWireframe,
		ShadingStudioPBR,
		ShadingPathTraced,
	}

	const workers = 12
	const iters = 6
	var wg sync.WaitGroup
	wg.Add(workers)
	for wi := 0; wi < workers; wi++ {
		go func(id int) {
			defer wg.Done()
			cam := camera.DefaultIso()
			for i := 0; i < iters; i++ {
				mode := modes[(id+i)%len(modes)]
				r.SetViewportShadingMode(mode)
				_ = r.ViewportShadingMode()
				_ = r.StatusLabel()
				_ = r.DeviceName()
				_ = r.DriverInfo()
				_ = r.IsFallback()
				img, err := r.Render(nil, sc, swrast.Options{
					Width:     64,
					Height:    48,
					Camera:    cam,
					DarkTheme: (i % 2) == 0,
				}, uint64(i+1))
				if err != nil || img == nil {
					t.Errorf("worker %d iter %d Render failed: %v", id, i, err)
					return
				}
				_ = img.RGBAAt(32, 24)
				_, _ = r.PickAt(32, 24)
				_, _, _ = r.PickRect(-4, -4, 40, 30)
				if i%3 == 0 {
					r.ResetPathTraceAccum()
				}
				_ = r.PathTraceSampleCount()
			}
		}(wi)
	}
	wg.Wait()
}

func TestD3D11ProbeWindowsWithNativeInfoAndConcurrentClose(t *testing.T) {
	hw := d3d11HardwareInfo{
		available:  true,
		deviceName: "AMD Radeon RX 9060 XT",
		driverInfo: "Direct3D 11.1 (4x MSAA)",
		maxMSAA:    8,
	}
	rep := probeWindowsCapabilitiesWithNative("amd64", "", "", hw)
	if !rep.HardwareAvailable || rep.ActiveBackend != BackendID || rep.DeviceName != "AMD Radeon RX 9060 XT" || rep.PreferredMSAA != 4 {
		t.Fatalf("unexpected native hardware report: %+v", rep)
	}

	lowMSAA := d3d11HardwareInfo{available: true, deviceName: "Basic Adapter", maxMSAA: 2}
	repLow := probeWindowsCapabilitiesWithNative("arm64", "auto", "", lowMSAA)
	if !repLow.HardwareAvailable || repLow.PreferredMSAA != 2 {
		t.Fatalf("expected MSAA capped at 2, got %+v", repLow)
	}

	// Env override must still disable hardware D3D11 even when native probe succeeds.
	repDis := probeWindowsCapabilitiesWithNative("amd64", "", "true", hw)
	if repDis.HardwareAvailable || repDis.ActiveBackend != FallbackBackendID {
		t.Fatalf("expected env disable to override native hardware, got %+v", repDis)
	}

	// Headless / missing GPU must fall back cleanly with reason preserved.
	repHeadless := probeWindowsCapabilitiesWithNative("amd64", "", "", d3d11HardwareInfo{
		available: false,
		reason:    "D3D11CreateDevice failed (HRESULT 0x887a0004)",
	})
	if repHeadless.HardwareAvailable || repHeadless.ActiveBackend != FallbackBackendID || !strings.Contains(repHeadless.Reason, "D3D11CreateDevice") {
		t.Fatalf("unexpected headless fallback report: %+v", repHeadless)
	}

	// Concurrent Render + Close must remain race-free and idempotent.
	r, err := NewWithFallback()
	if err != nil {
		t.Fatalf("NewWithFallback: %v", err)
	}
	sc := buildTestScene()
	var wg sync.WaitGroup
	wg.Add(4)
	for i := 0; i < 3; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				_, _ = r.Render(nil, sc, swrast.Options{Width: 32, Height: 24, Camera: camera.DefaultIso()}, uint64(j+1))
				_, _ = r.PickAt(16, 12)
			}
		}()
	}
	go func() {
		defer wg.Done()
		_ = r.Close()
		_ = r.Close()
	}()
	wg.Wait()
}
