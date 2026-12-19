package studio

import (
	"errors"
	"fmt"
	"image"
	png "github.com/NullPunktsystems/Gongjang-core/pkg/fastpng"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/appbase"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/filedialog"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/viewport"
)

type resPreset struct {
	label string
	w, h  int
}

var (
	resPresets = [3]resPreset{
		{"720p", 1280, 720},
		{"1080p", 1920, 1080},
		{"4K", 3840, 2160},
	}
	samplePresets = [4]int{32, 64, 128, 256}
)

type cacheKey struct {
	sceneVersion uint64
	camera       camera.State
	liveRT       bool
	physW, physH int
	darkTheme    bool
	interactive  bool
}

// Panel is the domain-agnostic Studio PBR / Live GPU Path-Tracing, inline
// Cycles preview, and 360-degree MP4 turntable workspace panel.
type Panel struct {
	host         Host
	SaveFileFunc func(title, defaultName, filterLabel, pattern string) (string, error)

	renderMu   sync.Mutex
	vkPool     *viewport.SharedVulkanPool
	vkLeased   bool
	vkImg      *image.RGBA
	fb         *swrast.Framebuffer
	lastImg    *image.RGBA
	cachedOp   paint.ImageOp
	cacheKey   cacheKey
	cacheValid bool

	liveRT       bool
	cam          camera.State
	camInit      bool
	lastAspect   float64
	resIdx       int
	outWidth     int
	outHeight    int
	sampleIdx    int
	outSamples   int
	cyclesPreset string

	dragTag    int
	dragging   bool
	dragButton pointer.Buttons
	lastPos    f32.Point

	modeClicks         [2]widget.Clickable
	camIso             widget.Clickable
	camFront           widget.Clickable
	camSide            widget.Clickable
	camTop             widget.Clickable
	camFit             widget.Clickable
	resStepBtn         widget.Clickable
	sampleStepBtn      widget.Clickable
	finishPrev         widget.Clickable
	finishNext         widget.Clickable
	cyclesBtn          widget.Clickable
	turntableBtn       widget.Clickable
	savePNGBtn         widget.Clickable
	btnActivateLicense widget.Clickable

	ovPresets   [4]widget.Clickable
	ovCancel    widget.Clickable
	ovRerender  widget.Clickable
	ovClose     widget.Clickable
	ovImgPtr    *image.RGBA
	ovImgOp     paint.ImageOp
	lastSaveMsg string
}

// NewPanel constructs a Studio render viewport panel backed by the shared Vulkan device pool.
func NewPanel(host Host) *Panel {
	presets := DefaultLightingPresets()
	if host != nil {
		if hp := host.LightingPresets(); hp[0].ID != "" {
			presets = hp
		}
	}
	return &Panel{
		host:         host,
		SaveFileFunc: filedialog.PickSaveFile,
		vkPool:       viewport.DefaultSharedVulkanPool(),
		cam:          camera.DefaultIso(),
		lastAspect:   16.0 / 9.0,
		resIdx:       1,
		outWidth:     resPresets[1].w,
		outHeight:    resPresets[1].h,
		sampleIdx:    1,
		outSamples:   samplePresets[1],
		cyclesPreset: presets[0].ID,
	}
}

func (p *Panel) ID() dock.PanelID { return "render_studio" }
func (p *Panel) Title() string    { return "Render Studio" }

// AttachSharedVulkan attaches an externally owned *gpuvk.Renderer so Studio
// shares the same Vulkan device without re-initializing or double-closing.
func (p *Panel) AttachSharedVulkan(vk *gpuvk.Renderer, mu *sync.Mutex) {
	if vk == nil {
		return
	}
	p.AttachSharedDevicePool(viewport.NewExternalSharedVulkanPool(vk, mu))
}

// AttachSharedDevicePool binds this Studio panel to pool, releasing any previous lease.
func (p *Panel) AttachSharedDevicePool(pool *viewport.SharedVulkanPool) {
	p.renderMu.Lock()
	var oldPool *viewport.SharedVulkanPool
	if p.vkLeased && p.vkPool != nil {
		oldPool = p.vkPool
		p.vkLeased = false
	}
	p.vkPool = pool
	p.cacheValid = false
	p.renderMu.Unlock()
	if oldPool != nil {
		_ = oldPool.Release()
	}
}

// Close releases this panel's lease on the shared Vulkan device idempotently.
func (p *Panel) Close() error {
	p.renderMu.Lock()
	var pool *viewport.SharedVulkanPool
	if p.vkLeased && p.vkPool != nil {
		pool = p.vkPool
		p.vkLeased = false
	}
	p.renderMu.Unlock()
	if pool != nil {
		return pool.Release()
	}
	return nil
}

// Resolution returns the configured Studio Cycles/turntable output resolution.
func (p *Panel) Resolution() (int, int) {
	p.renderMu.Lock()
	defer p.renderMu.Unlock()
	return p.outWidth, p.outHeight
}

// SetResolution sets the Studio output resolution after bounds validation.
func (p *Panel) SetResolution(w, h int) bool {
	if w < 320 || w > 3840 || h < 240 || h > 2160 {
		return false
	}
	p.renderMu.Lock()
	p.outWidth = w &^ 1
	p.outHeight = h &^ 1
	for i, pr := range resPresets {
		if pr.w == p.outWidth && pr.h == p.outHeight {
			p.resIdx = i
			break
		}
	}
	p.renderMu.Unlock()
	return true
}

// Samples returns the configured Studio Cycles sample count.
func (p *Panel) Samples() int {
	p.renderMu.Lock()
	defer p.renderMu.Unlock()
	return p.outSamples
}

// SetSamples sets the Studio Cycles sample count after bounds validation.
func (p *Panel) SetSamples(spp int) bool {
	if spp < 4 || spp > 512 {
		return false
	}
	p.renderMu.Lock()
	p.outSamples = spp
	for i, v := range samplePresets {
		if v == spp {
			p.sampleIdx = i
			break
		}
	}
	p.renderMu.Unlock()
	return true
}

// PresetID returns the active Cycles lighting preset ID.
func (p *Panel) PresetID() string {
	p.renderMu.Lock()
	defer p.renderMu.Unlock()
	if p.cyclesPreset == "" {
		return DefaultLightingPresets()[0].ID
	}
	return p.cyclesPreset
}

// SetPresetID updates the active Cycles lighting preset ID.
func (p *Panel) SetPresetID(id string) {
	if strings.TrimSpace(id) == "" {
		return
	}
	p.renderMu.Lock()
	p.cyclesPreset = id
	p.renderMu.Unlock()
}

// Camera returns a copy of the Studio panel's independent camera state.
func (p *Panel) Camera() camera.State {
	p.renderMu.Lock()
	defer p.renderMu.Unlock()
	return p.cam
}

// SetCamera sets the Studio panel's camera after finite-value validation.
func (p *Panel) SetCamera(cam camera.State) bool {
	if !IsFiniteCamera(cam) {
		return false
	}
	p.renderMu.Lock()
	p.cam = cam
	p.camInit = true
	p.cacheValid = false
	p.renderMu.Unlock()
	return true
}

// LiveRT reports whether Live GPU Path Tracing mode is active.
func (p *Panel) LiveRT() bool {
	p.renderMu.Lock()
	defer p.renderMu.Unlock()
	return p.liveRT
}

// SetLiveRT switches between Studio PBR 4x MSAA (false) and Live GPU Path Tracing (true).
func (p *Panel) SetLiveRT(on bool) {
	if on && p.host != nil && !p.host.StudioRenderAllowed() {
		p.renderMu.Lock()
		p.liveRT = false
		p.renderMu.Unlock()
		p.host.NotifyLicenseRequired("STUDIO", "Studio GPU Raytracing & Cycles require an offline .nplic license.")
		return
	}
	p.renderMu.Lock()
	changed := p.liveRT != on
	p.liveRT = on
	if changed {
		p.cacheValid = false
	}
	pool := p.vkPool
	leased := p.vkLeased
	p.renderMu.Unlock()
	if changed && leased && pool != nil {
		_ = pool.WithDevice(func(dev viewport.StudioVulkanDevice) error {
			if dev != nil {
				dev.ResetPathTraceAccum()
			}
			return nil
		})
	}
}

// StartCyclesRender launches an async Cycles render via the host using Studio settings.
func (p *Panel) StartCyclesRender() {
	if p.host == nil {
		return
	}
	p.ensureCameraFitted()
	p.renderMu.Lock()
	cfg := RenderConfig{
		PresetID:  p.cyclesPreset,
		Width:     p.outWidth,
		Height:    p.outHeight,
		Samples:   p.outSamples,
		Camera:    p.cam,
		HasCamera: true,
		Denoise:   true,
	}
	p.renderMu.Unlock()
	p.host.StartCyclesRender(cfg)
}

// CancelCyclesRender cancels any in-flight Cycles Studio render.
func (p *Panel) CancelCyclesRender() {
	if p.host != nil {
		p.host.CancelCyclesRender()
	}
}

// StartTurntableExport launches an async 360-degree MP4 turntable export to outPath.
func (p *Panel) StartTurntableExport(outPath string) {
	if p.host == nil {
		return
	}
	p.ensureCameraFitted()
	p.renderMu.Lock()
	cfg := DefaultTurntableConfig()
	cfg.Width = p.outWidth
	cfg.Height = p.outHeight
	cfg.Samples = min(p.outSamples, 64)
	cfg.PresetID = p.cyclesPreset
	cfg.Camera = p.cam
	cfg.HasCamera = true
	cfg.OutPath = outPath
	p.renderMu.Unlock()
	p.host.StartTurntableExport(cfg)
}

// CancelTurntableExport cancels any in-flight 360-degree MP4 turntable export.
func (p *Panel) CancelTurntableExport() {
	if p.host != nil {
		p.host.CancelTurntableExport()
	}
}

func (p *Panel) ensureVulkanLeaseLocked() *viewport.SharedVulkanPool {
	if p.vkPool == nil {
		return nil
	}
	if !p.vkLeased {
		p.vkLeased = true
		_, _ = p.vkPool.Acquire()
	}
	return p.vkPool
}

func (p *Panel) ensureCameraFitted() {
	p.renderMu.Lock()
	if p.camInit {
		p.renderMu.Unlock()
		return
	}
	p.camInit = true
	p.cam = camera.DefaultIso()
	aspect := p.lastAspect
	p.renderMu.Unlock()
	if p.host != nil {
		if sc := p.host.Scene(); sc != nil && sc.Primary != nil {
			p.renderMu.Lock()
			p.cam.FitBBoxAspect(sc.Primary.BBox, aspect)
			p.renderMu.Unlock()
		}
	}
}

func (p *Panel) handlePointer(gtx layout.Context, canvasSz image.Point) {
	p.ensureCameraFitted()
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &p.dragTag,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Scroll | pointer.Cancel,
			ScrollX: pointer.ScrollRange{Min: -10000, Max: 10000},
			ScrollY: pointer.ScrollRange{Min: -10000, Max: 10000},
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			p.dragging = true
			p.dragButton = pe.Buttons
			p.lastPos = pe.Position
		case pointer.Drag:
			if !p.dragging {
				continue
			}
			dx := float64(pe.Position.X - p.lastPos.X)
			dy := float64(pe.Position.Y - p.lastPos.Y)
			p.lastPos = pe.Position
			p.renderMu.Lock()
			if p.dragButton.Contain(pointer.ButtonSecondary) || p.dragButton.Contain(pointer.ButtonTertiary) {
				p.cam.Pan(dx/float64(max(canvasSz.X, 1)), dy/float64(max(canvasSz.Y, 1)))
			} else {
				p.cam.Orbit(-dx*0.008, dy*0.008)
			}
			p.cacheValid = false
			p.renderMu.Unlock()
		case pointer.Release, pointer.Cancel:
			p.dragging = false
			p.renderMu.Lock()
			p.cacheValid = false
			p.renderMu.Unlock()
		case pointer.Scroll:
			delta := float64(pe.Scroll.Y)
			if delta == 0 {
				delta = float64(pe.Scroll.X)
			}
			if delta != 0 {
				factor := math.Exp(delta * 0.0025)
				p.renderMu.Lock()
				p.cam.Zoom(factor)
				p.cacheValid = false
				p.renderMu.Unlock()
			}
		}
	}
}

// Layout renders the Studio viewport canvas, optional license strip, and bottom control strip.
func (p *Panel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if p.host == nil || th == nil {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	physW := max(1, gtx.Constraints.Max.X)
	physH := max(1, gtx.Constraints.Max.Y)
	stripH := gtx.Dp(unit.Dp(28))

	canvasH := max(1, physH-stripH)
	if canvasH > 0 {
		p.lastAspect = float64(physW) / float64(canvasH)
	}
	p.ensureCameraFitted()

	children := []layout.FlexChild{
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return p.layoutCanvas(gtx, th)
		}),
	}
	if !p.host.StudioRenderAllowed() {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutLicenseStrip(gtx, th)
		}))
	}
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return p.layoutControlStrip(gtx, th, stripH)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (p *Panel) layoutLicenseStrip(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	stripH := gtx.Dp(unit.Dp(28))
	physW := max(1, gtx.Constraints.Max.X)
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(physW, stripH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(physW, 1)}.Op())
	return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, "Free Evaluation: Studio GPU Raytracing, Cycles & Video export require an offline .nplic license.")
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.TextSecondary
				lbl.MaxLines = 1
				return centeredLabel(gtx, th, stripH, layout.W, lbl)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Button(gtx, th, &p.btnActivateLicense, "Activate License", components.ButtonPrimary, components.ButtonCompact, false, func() {
					p.host.RequestLicenseModal()
				})
			}),
		)
	})
}

func (p *Panel) layoutCanvas(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	physW := max(1, gtx.Constraints.Max.X)
	physH := max(1, gtx.Constraints.Max.Y)
	p.lastAspect = float64(physW) / float64(physH)

	cyclesOpen := p.host.IsCyclesOverlayOpen()

	area := clip.Rect{Max: image.Pt(physW, physH)}.Push(gtx.Ops)
	if !cyclesOpen {
		event.Op(gtx.Ops, &p.dragTag)
		p.handlePointer(gtx, image.Pt(physW, physH))
	}

	interactive := p.dragging
	effectiveShading := swrast.ShadingMatte
	if p.LiveRT() && !interactive && !cyclesOpen && p.host.StudioRenderAllowed() {
		effectiveShading = swrast.ShadingPathTrace
	}
	renderScene := p.host.SceneWithFocus(p.host.Scene())
	sceneVer := p.host.SceneVersion()

	p.renderMu.Lock()
	pool := p.ensureVulkanLeaseLocked()
	hasGPU := pool != nil && pool.HasDevice()

	usePathTrace := effectiveShading == swrast.ShadingPathTrace
	ptSamples := 0
	if usePathTrace && hasGPU {
		ptSamples = p.queryPTSamplesLocked(pool)
	}

	key := cacheKey{
		sceneVersion: sceneVer,
		camera:       p.cam,
		liveRT:       usePathTrace,
		physW:        physW,
		physH:        physH,
		darkTheme:    th.Dark,
		interactive:  interactive,
	}

	needPTAccum := usePathTrace && hasGPU && ptSamples < LiveRTMaxSamples
	needRender := !p.cacheValid || p.cacheKey != key || needPTAccum || (!hasGPU && p.fb == nil) || (hasGPU && p.vkImg == nil)

	if needRender {
		opts := swrast.Options{
			Width:       physW,
			Height:      physH,
			Camera:      p.cam,
			Shading:     effectiveShading,
			ShowMarkers: false,
			ShowTriad:   false,
			DarkTheme:   th.Dark,
			SSAA2x:      !hasGPU && !interactive,
			FXAA:        !hasGPU && interactive,
		}
		var outImg *image.RGBA
		if hasGPU {
			outImg, ptSamples = p.renderStudioGPULocked(pool, renderScene, opts, sceneVer, usePathTrace, ptSamples)
		}
		if outImg == nil {
			if p.fb == nil || p.fb.Width != physW || p.fb.Height != physH {
				p.fb = swrast.NewFramebuffer(physW, physH)
			}
			swrast.Render(p.fb, renderScene, opts)
			outImg = p.fb.Image
		}
		p.lastImg = outImg
		p.cachedOp = paint.NewImageOp(outImg)
		p.cacheKey = key
		p.cacheValid = true
	}
	cachedOp := p.cachedOp
	p.renderMu.Unlock()

	if usePathTrace && hasGPU && ptSamples > 0 && ptSamples < LiveRTMaxSamples {
		gtx.Execute(op.InvalidateCmd{})
	}

	cachedOp.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)

	if cyclesOpen && physW >= 300 && physH >= 200 {
		p.layoutInlineCyclesOverlay(gtx, th, physW, physH)
	}
	area.Pop()

	return layout.Dimensions{Size: image.Pt(physW, physH)}
}

func (p *Panel) queryPTSamplesLocked(pool *viewport.SharedVulkanPool) int {
	if pool == nil {
		return 0
	}
	ptSamples := 0
	_ = pool.WithDevice(func(dev viewport.StudioVulkanDevice) error {
		if dev == nil {
			return nil
		}
		if !p.cacheValid || !p.cacheKey.liveRT || p.cacheKey.interactive {
			dev.ResetPathTraceAccum()
		}
		ptSamples = dev.PathTraceSampleCount()
		return nil
	})
	return ptSamples
}

func (p *Panel) renderStudioGPULocked(
	pool *viewport.SharedVulkanPool,
	renderScene *scene.Scene,
	opts swrast.Options,
	sceneVer uint64,
	usePathTrace bool,
	ptSamples int,
) (*image.RGBA, int) {
	if pool == nil {
		return nil, ptSamples
	}
	var outImg *image.RGBA
	_ = pool.WithDevice(func(dev viewport.StudioVulkanDevice) error {
		if dev == nil {
			return nil
		}
		dev.SetViewportShadingMode(gpuvk.ShadingStudioPBR)
		img, err := dev.Render(p.vkImg, renderScene, opts, sceneVer)
		if err != nil {
			ptSamples = 0
			return err
		}
		p.vkImg = img
		outImg = img
		if usePathTrace {
			ptSamples = dev.PathTraceSampleCount()
		}
		return nil
	})
	return outImg, ptSamples
}

func (p *Panel) layoutControlStrip(gtx layout.Context, th *theme.Theme, stripH int) layout.Dimensions {
	physW := max(1, gtx.Constraints.Max.X)
	padX := gtx.Dp(unit.Dp(6))

	p.renderMu.Lock()
	ptSamples := 0
	pool := p.vkPool
	leased := p.vkLeased
	liveRT := p.liveRT
	resLabel := fmt.Sprintf("%dx%d", p.outWidth, p.outHeight)
	for _, pr := range resPresets {
		if pr.w == p.outWidth && pr.h == p.outHeight {
			resLabel = pr.label
			break
		}
	}
	sampleLabel := fmt.Sprintf("%d spp", p.outSamples)
	p.renderMu.Unlock()

	if liveRT && leased && pool != nil {
		_ = pool.WithDevice(func(dev viewport.StudioVulkanDevice) error {
			if dev != nil {
				ptSamples = dev.PathTraceSampleCount()
			}
			return nil
		})
	}

	ttSnap := p.host.TurntableSnapshot()
	finishes := p.host.FinishPresets()
	activeFinID, activeFinLabel := p.host.ActiveFinish()
	if activeFinLabel == "" {
		activeFinLabel = "Default Finish"
	}
	activeFinIdx := -1
	for i, pr := range finishes {
		if pr.ID == activeFinID {
			activeFinIdx = i
			activeFinLabel = pr.Label
			break
		}
	}
	cycleFinish := func(step int) {
		if len(finishes) == 0 {
			return
		}
		next := activeFinIdx + step
		if next < 0 {
			next = len(finishes) - 1
		} else if next >= len(finishes) {
			next = 0
		}
		p.host.ApplyFinishPreset(finishes[next].ID)
		p.renderMu.Lock()
		p.cacheValid = false
		p.renderMu.Unlock()
	}

	snapCamera := func(apply func(*camera.State)) {
		p.renderMu.Lock()
		apply(&p.cam)
		if sc := p.host.Scene(); sc != nil && sc.Primary != nil {
			p.cam.FitBBoxAspect(sc.Primary.BBox, p.lastAspect)
		}
		p.cacheValid = false
		p.renderMu.Unlock()
	}

	leftMacro := op.Record(gtx.Ops)
	lgtx := gtx
	lgtx.Constraints.Min = image.Point{}
	lgtx.Constraints.Max = image.Pt(max(120, physW-12), stripH)
	modeIdx := 0
	if liveRT {
		modeIdx = 1
	}
	leftChildren := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.SegmentedControl(gtx, th,
				[]string{"Studio PBR", "Live RT"},
				modeIdx,
				p.modeClicks[:],
				components.SegmentedOpts{HeightDp: unit.Dp(22)},
				func(idx int) {
					p.SetLiveRT(idx == 1)
				},
			)
		}),
	}
	if liveRT {
		leftChildren = append(leftChildren,
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, fmt.Sprintf("RT %d/%d spp", ptSamples, LiveRTMaxSamples))
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Typeface = font.Typeface("monospace")
				lbl.Color = th.Pal.TextSecondary
				return centeredLabel(gtx, th, stripH, layout.W, lbl)
			}),
		)
	}
	leftChildren = append(leftChildren,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.ToolSep(gtx, th) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.camIso, "Iso", components.ButtonGhost, components.ButtonCompact, false, func() {
				snapCamera(func(c *camera.State) { *c = camera.DefaultIso() })
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.camFront, "Front", components.ButtonGhost, components.ButtonCompact, false, func() {
				snapCamera(func(c *camera.State) { c.Snap(camera.PresetFront) })
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.camSide, "Side", components.ButtonGhost, components.ButtonCompact, false, func() {
				snapCamera(func(c *camera.State) { c.Snap(camera.PresetRight) })
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.camTop, "Top", components.ButtonGhost, components.ButtonCompact, false, func() {
				snapCamera(func(c *camera.State) { c.Snap(camera.PresetTop) })
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.camFit, "Fit", components.ButtonGhost, components.ButtonCompact, false, func() {
				snapCamera(func(*camera.State) {})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.ToolSep(gtx, th) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.resStepBtn, resLabel, components.ButtonGhost, components.ButtonCompact, false, func() {
				p.renderMu.Lock()
				p.resIdx = (p.resIdx + 1) % len(resPresets)
				p.outWidth = resPresets[p.resIdx].w
				p.outHeight = resPresets[p.resIdx].h
				p.renderMu.Unlock()
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.sampleStepBtn, sampleLabel, components.ButtonGhost, components.ButtonCompact, false, func() {
				p.renderMu.Lock()
				p.sampleIdx = (p.sampleIdx + 1) % len(samplePresets)
				p.outSamples = samplePresets[p.sampleIdx]
				p.renderMu.Unlock()
			})
		}),
	)
	leftDims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(lgtx, leftChildren...)
	leftCall := leftMacro.Stop()

	rightMacro := op.Record(gtx.Ops)
	rgtx := gtx
	rgtx.Constraints.Min = image.Point{}
	rgtx.Constraints.Max = image.Pt(max(120, physW-12), stripH)
	ttLabel := "360 MP4"
	if ttSnap.Running {
		ttLabel = fmt.Sprintf("Cancel %d/%d", ttSnap.Frame, ttSnap.TotalFrames)
	}
	rightChildren := make([]layout.FlexChild, 0, 9)
	if len(finishes) > 0 {
		rightChildren = append(rightChildren,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Button(gtx, th, &p.finishPrev, "<", components.ButtonGhost, components.ButtonCompact, false, func() { cycleFinish(-1) })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, activeFinLabel)
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.TextSecondary
				return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, th, stripH, layout.W, lbl)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Button(gtx, th, &p.finishNext, ">", components.ButtonGhost, components.ButtonCompact, false, func() { cycleFinish(1) })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.ToolSep(gtx, th) }),
		)
	}
	rightChildren = append(rightChildren,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.cyclesBtn, "Cycles", components.ButtonSecondary, components.ButtonCompact, p.host.IsCyclesOverlayOpen(), func() {
				p.StartCyclesRender()
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.turntableBtn, ttLabel, components.ButtonSecondary, components.ButtonCompact, ttSnap.Running, func() {
				if ttSnap.Running {
					p.CancelTurntableExport()
				} else {
					p.exportTurntableMP4Dialog()
				}
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Button(gtx, th, &p.savePNGBtn, "Save PNG", components.ButtonPrimary, components.ButtonCompact, false, func() {
				p.saveSnapshotPNG()
			})
		}),
	)
	rightDims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(rgtx, rightChildren...)
	rightCall := rightMacro.Stop()

	singleRow := leftDims.Size.X+rightDims.Size.X+2*padX+gtx.Dp(unit.Dp(8)) <= physW
	if singleRow {
		paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(physW, stripH)}.Op())
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(physW, 1)}.Op())

		lOff := op.Offset(image.Pt(padX, 0)).Push(gtx.Ops)
		leftCall.Add(gtx.Ops)
		lOff.Pop()

		rOff := op.Offset(image.Pt(max(padX, physW-rightDims.Size.X-padX), 0)).Push(gtx.Ops)
		rightCall.Add(gtx.Ops)
		rOff.Pop()

		return layout.Dimensions{Size: image.Pt(physW, stripH)}
	}

	totalH := 2 * stripH
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(physW, totalH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(physW, 1)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, stripH), Max: image.Pt(physW, stripH+1)}.Op())

	r1Off := op.Offset(image.Pt(padX, 0)).Push(gtx.Ops)
	leftCall.Add(gtx.Ops)
	r1Off.Pop()

	r2Off := op.Offset(image.Pt(padX, stripH)).Push(gtx.Ops)
	rightCall.Add(gtx.Ops)
	r2Off.Pop()

	return layout.Dimensions{Size: image.Pt(physW, totalH)}
}

func (p *Panel) filePrefix() string {
	if p.host != nil {
		if pref := strings.TrimSpace(p.host.ExportFilePrefix()); pref != "" {
			return pref
		}
	}
	return "gongjang"
}

func (p *Panel) pickSaveFile(title, defaultName, filterLabel, pattern string) (string, error) {
	if p.SaveFileFunc != nil {
		return p.SaveFileFunc(title, defaultName, filterLabel, pattern)
	}
	return filedialog.PickSaveFile(title, defaultName, filterLabel, pattern)
}

func (p *Panel) exportTurntableMP4Dialog() {
	if !p.host.StudioRenderAllowed() {
		p.host.NotifyLicenseRequired("STUDIO", "Studio 360-deg MP4 turntable export requires an offline .nplic license.")
		return
	}
	defaultName := fmt.Sprintf("%s_turntable_%s.mp4", p.filePrefix(), time.Now().Format("20060102_150405"))
	go func() {
		outPath, err := p.pickSaveFile("Export 360-deg Turntable (MP4)", defaultName, "MP4 Video (*.mp4)", "*.mp4")
		if err != nil {
			if errors.Is(err, filedialog.ErrCanceled) {
				return
			}
			p.host.LogConsole("STUDIO", "Turntable export picker failed: %v", err)
			p.host.PushToast(appbase.ToastError, fmt.Sprintf("Turntable export failed: %v", err), 5*time.Second)
			return
		}
		outPath = strings.TrimSpace(outPath)
		if outPath == "" {
			return
		}
		if !strings.EqualFold(filepath.Ext(outPath), ".mp4") {
			outPath += ".mp4"
		}
		p.StartTurntableExport(outPath)
	}()
}

func (p *Panel) saveSnapshotPNG() {
	p.renderMu.Lock()
	var img *image.RGBA
	if p.lastImg != nil {
		clone := image.NewRGBA(p.lastImg.Rect)
		copy(clone.Pix, p.lastImg.Pix)
		img = clone
	}
	p.renderMu.Unlock()
	if img == nil {
		p.host.LogConsole("STUDIO", "No rendered Studio frame available to save")
		p.host.PushToast(appbase.ToastWarning, "No rendered Studio frame available to save", 3*time.Second)
		return
	}
	defaultName := fmt.Sprintf("%s_studio_%s.png", p.filePrefix(), time.Now().Format("20060102_150405"))
	go func() {
		outPath, err := p.pickSaveFile("Save Studio Render (PNG)", defaultName, "PNG Image (*.png)", "*.png")
		if err != nil {
			if errors.Is(err, filedialog.ErrCanceled) {
				return
			}
			p.host.LogConsole("STUDIO", "Save PNG failed: %v", err)
			p.host.PushToast(appbase.ToastError, fmt.Sprintf("Save PNG failed: %v", err), 5*time.Second)
			return
		}
		outPath = strings.TrimSpace(outPath)
		if outPath == "" {
			return
		}
		f, err := os.Create(outPath)
		if err != nil {
			p.host.LogConsole("STUDIO", "Save PNG failed: %v", err)
			p.host.PushToast(appbase.ToastError, fmt.Sprintf("Save PNG failed: %v", err), 5*time.Second)
			return
		}
		encErr := png.Encode(f, img)
		closeErr := f.Close()
		if encErr != nil {
			p.host.LogConsole("STUDIO", "Encode PNG failed: %v", encErr)
			p.host.PushToast(appbase.ToastError, fmt.Sprintf("Encode PNG failed: %v", encErr), 5*time.Second)
			return
		}
		if closeErr != nil {
			p.host.LogConsole("STUDIO", "Close PNG failed: %v", closeErr)
			p.host.PushToast(appbase.ToastError, fmt.Sprintf("Save PNG failed: %v", closeErr), 5*time.Second)
			return
		}
		p.renderMu.Lock()
		p.lastSaveMsg = outPath
		p.renderMu.Unlock()
		p.host.LogConsole("STUDIO", "Saved Studio render -> %s", outPath)
		p.host.PushToast(appbase.ToastSuccess, fmt.Sprintf("Saved Studio render: %s", filepath.Base(outPath)), 4*time.Second)
		p.host.MarkDirty()
	}()
}
