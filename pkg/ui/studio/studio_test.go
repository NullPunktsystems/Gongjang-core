package studio

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/appbase"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/viewport"
)

type mockStudioDevice struct {
	mu      sync.Mutex
	samples int
	renders int
}

func (m *mockStudioDevice) Render(dst *image.RGBA, _ *scene.Scene, opts swrast.Options, _ uint64) (*image.RGBA, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.renders++
	if opts.Shading == swrast.ShadingPathTrace {
		m.samples++
	}
	if dst == nil || dst.Bounds().Dx() != opts.Width || dst.Bounds().Dy() != opts.Height {
		dst = image.NewRGBA(image.Rect(0, 0, max(1, opts.Width), max(1, opts.Height)))
	}
	return dst, nil
}

func (m *mockStudioDevice) SetViewportShadingMode(gpuvk.ViewportShadingMode) {}
func (m *mockStudioDevice) PathTraceSampleCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.samples
}
func (m *mockStudioDevice) ResetPathTraceAccum() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.samples = 0
}
func (m *mockStudioDevice) Close() error { return nil }

type mockHost struct {
	mu           sync.Mutex
	allowed      bool
	cyclesOpen   bool
	cyclesSnap   CyclesSnapshot
	ttSnap       TurntableSnapshot
	lastCycles   RenderConfig
	lastTT       TurntableConfig
	licenseNotes int
	activeFinish string
}

func (h *mockHost) Scene() *scene.Scene                       { return &scene.Scene{} }
func (h *mockHost) SceneWithFocus(sc *scene.Scene) *scene.Scene { return sc }
func (h *mockHost) SceneVersion() uint64                      { return 1 }
func (h *mockHost) StudioRenderAllowed() bool                 { return h.allowed }
func (h *mockHost) NotifyLicenseRequired(_, _ string) {
	h.mu.Lock()
	h.licenseNotes++
	h.mu.Unlock()
}
func (h *mockHost) RequestLicenseModal()           {}
func (h *mockHost) IsCyclesOverlayOpen() bool      { return h.cyclesOpen }
func (h *mockHost) CloseCyclesOverlay()            { h.cyclesOpen = false }
func (h *mockHost) CyclesSnapshot() CyclesSnapshot { return h.cyclesSnap }
func (h *mockHost) StartCyclesRender(cfg RenderConfig) {
	h.mu.Lock()
	h.lastCycles = cfg
	h.cyclesOpen = true
	h.mu.Unlock()
}
func (h *mockHost) CancelCyclesRender()                  {}
func (h *mockHost) TurntableSnapshot() TurntableSnapshot { return h.ttSnap }
func (h *mockHost) StartTurntableExport(cfg TurntableConfig) {
	h.mu.Lock()
	h.lastTT = cfg
	h.mu.Unlock()
}
func (h *mockHost) CancelTurntableExport() {}
func (h *mockHost) FinishPresets() []FinishPreset {
	return []FinishPreset{{ID: "matte", Label: "Matte"}, {ID: "gloss", Label: "Gloss"}}
}
func (h *mockHost) ActiveFinish() (string, string) { return h.activeFinish, h.activeFinish }
func (h *mockHost) ApplyFinishPreset(id string)    { h.activeFinish = id }
func (h *mockHost) LightingPresets() [4]LightingPreset {
	return DefaultLightingPresets()
}
func (h *mockHost) ExportFilePrefix() string { return "testapp" }
func (h *mockHost) LogConsole(_, _ string, _ ...any) {
}
func (h *mockHost) PushToast(appbase.ToastSeverity, string, time.Duration) {}
func (h *mockHost) MarkDirty()                                          {}

func TestStudioPanelControlsAndHeadlessLayout(t *testing.T) {
	h := &mockHost{allowed: true, activeFinish: "matte"}
	p := NewPanel(h)
	dev := &mockStudioDevice{}
	p.AttachSharedDevicePool(viewport.NewExternalSharedVulkanPool(dev, nil))
	defer func() { _ = p.Close() }()

	if p.ID() != "render_studio" || p.Title() != "Render Studio" {
		t.Fatalf("unexpected panel identity: %q / %q", p.ID(), p.Title())
	}
	if p.SetResolution(100, 100) || !p.SetResolution(1280, 720) {
		t.Fatal("SetResolution bounds validation failed")
	}
	if w, ht := p.Resolution(); w != 1280 || ht != 720 {
		t.Fatalf("Resolution() = %dx%d, want 1280x720", w, ht)
	}
	if p.SetSamples(1) || p.SetSamples(999) || !p.SetSamples(128) {
		t.Fatal("SetSamples bounds validation failed")
	}
	badCam := camera.DefaultIso()
	badCam.Distance = math.NaN()
	if p.SetCamera(badCam) {
		t.Fatal("SetCamera accepted NaN distance")
	}
	if !p.SetCamera(camera.DefaultIso()) {
		t.Fatal("SetCamera rejected valid camera")
	}

	p.SetPresetID("daylight")
	p.StartCyclesRender()
	if h.lastCycles.PresetID != "daylight" || h.lastCycles.Width != 1280 || h.lastCycles.Samples != 128 {
		t.Fatalf("unexpected StartCyclesRender config: %+v", h.lastCycles)
	}

	th := theme.New()
	var ops op.Ops
	var router input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(960, 540)),
	}
	dims := p.Layout(gtx, th)
	if dims.Size != image.Pt(960, 540) {
		t.Fatalf("Layout size = %v, want 960x540", dims.Size)
	}

	// License gate check.
	h.allowed = false
	p.SetLiveRT(true)
	if p.LiveRT() || h.licenseNotes == 0 {
		t.Fatal("SetLiveRT should be blocked when StudioRenderAllowed() is false")
	}
}

func TestStudioPanelSaveSnapshotPNGConcurrentNoRace(t *testing.T) {
	h := &mockHost{allowed: true, activeFinish: "matte"}
	p := NewPanel(h)
	dev := &mockStudioDevice{}
	p.AttachSharedDevicePool(viewport.NewExternalSharedVulkanPool(dev, nil))
	defer func() { _ = p.Close() }()

	dir := t.TempDir()
	outFile := filepath.Join(dir, "snapshot.png")
	p.SaveFileFunc = func(_, _, _, _ string) (string, error) {
		return outFile, nil
	}
	p.renderMu.Lock()
	p.lastImg = image.NewRGBA(image.Rect(0, 0, 64, 64))
	p.renderMu.Unlock()

	p.saveSnapshotPNG()
	// Concurrently overwrite lastImg.Pix while the background PNG encoder runs;
	// without deep-copying under renderMu, -race catches this immediately.
	for i := range 20 {
		p.renderMu.Lock()
		for j := range p.lastImg.Pix {
			p.lastImg.Pix[j] = byte((i + j) & 0xff)
		}
		p.renderMu.Unlock()
		time.Sleep(time.Millisecond)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.renderMu.Lock()
		done := p.lastSaveMsg == outFile
		p.renderMu.Unlock()
		if done {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if fi, err := os.Stat(outFile); err != nil || fi.Size() == 0 {
		t.Fatalf("expected non-empty snapshot PNG at %q, err=%v", outFile, err)
	}
}

func BenchmarkStudioPanelLayout(b *testing.B) {
	h := &mockHost{allowed: true, activeFinish: "matte"}
	p := NewPanel(h)
	dev := &mockStudioDevice{}
	p.AttachSharedDevicePool(viewport.NewExternalSharedVulkanPool(dev, nil))
	defer func() { _ = p.Close() }()

	th := theme.New()
	var ops op.Ops
	var router input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(960, 540)),
	}
	p.Layout(gtx, th) // warm cache

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ops.Reset()
		p.Layout(gtx, th)
	}
}
