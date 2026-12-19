package app

import (
	"fmt"
	"image"
	"image/color"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	gioapp "github.com/NullPunktsystems/santokki/app"
	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ext"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vault"
)

// Host manages the native Gio window, Hardware Vulkan 4x MSAA renderer,
// 4-zone industrial docking shell, orbit/pan/zoom/pick viewport controller,
// Blueprint viewer, and status strip for any IndustryPlugin.
type Host struct {
	Plugin PluginRef
	Ext    *ext.Registry
	Theme  *theme.Theme
	VK     *gpuvk.Renderer

	ActiveTabIdx   int
	ActiveSheetIdx int
	ShowLeftDock   bool
	ShowRightDock  bool
	ShowBottomDock bool

	frameBuf    *image.RGBA
	lastFrameMS float64
	gpuLabel    string
	exportNote  string

	winMu     sync.Mutex
	win       *gioapp.Window
	liveHUDHz float64

	// Declarative GongjangPanel widget state owned by Core (plugins never import Gio)
	panelSliders map[string]*widget.Float
	panelToggles map[string]*widget.Clickable
	panelActions map[string]*widget.Clickable

	// Interactive widgets owned by Core chrome
	tabClicks     []widget.Clickable
	shadingClicks []widget.Clickable
	sheetClicks   []widget.Clickable
	btnLeftDock   widget.Clickable
	btnRightDock  widget.Clickable
	btnBottomDock widget.Clickable
	btnTheme      widget.Clickable
	btnFit        widget.Clickable
	btnExportSVG  widget.Clickable

	// Orbit / pan / zoom pointer state
	vpTag       int
	dragging    bool
	dragButtons pointer.Buttons
	lastPos     f32.Point
}

// PluginRef aliases IndustryPlugin on Host.
type PluginRef = IndustryPlugin

// NewHost initializes a Gongjang Core Host around plugin, enforcing ext.APIVersion
// compatibility and registering all plugin extension points.
func NewHost(plugin IndustryPlugin, opts LaunchOptions) (*Host, error) {
	if plugin == nil {
		return nil, fmt.Errorf("gongjang-core/app: nil IndustryPlugin")
	}
	m := plugin.Manifest()
	if m.CoreAPIVersion != 0 {
		if err := ext.ValidateAPIVersion(m.Name, m.CoreAPIVersion); err != nil {
			return nil, err
		}
	}
	reg := ext.NewRegistry()
	if err := plugin.RegisterExtensions(reg); err != nil {
		return nil, fmt.Errorf("gongjang-core/app: register extensions for %q: %w", m.Name, err)
	}
	th := theme.New()
	if opts.DarkTheme != nil && !*opts.DarkTheme {
		th.ToggleTheme()
	}

	h := &Host{
		Plugin:         plugin,
		Ext:            reg,
		Theme:          th,
		ShowLeftDock:   m.ShowLeftDock,
		ShowRightDock:  m.ShowRightDock,
		ShowBottomDock: m.ShowBottomDock,
		shadingClicks:  make([]widget.Clickable, 3),
		panelSliders:   make(map[string]*widget.Float),
		panelToggles:   make(map[string]*widget.Clickable),
		panelActions:   make(map[string]*widget.Clickable),
		gpuLabel:       "CPU swrast",
	}

	tabs := plugin.Tabs()
	h.tabClicks = make([]widget.Clickable, len(tabs))
	if opts.InitialTab != "" {
		want := strings.ToLower(strings.TrimSpace(opts.InitialTab))
		for i, tb := range tabs {
			if strings.ToLower(tb.ID) == want || strings.ToLower(tb.Label) == want {
				h.ActiveTabIdx = i
				break
			}
		}
	}

	vk, err := gpuvk.New()
	if err == nil {
		h.VK = vk
		h.VK.SetViewportShadingMode(plugin.ViewportShading())
		h.gpuLabel = "Vulkan 4x MSAA"
	} else {
		log.Printf("gongjang-core: Vulkan unavailable (%v), using pure-Go swrast fallback", err)
	}
	return h, nil
}

// Close releases GPU resources held by Host.
func (h *Host) Close() {
	if h != nil && h.VK != nil {
		h.VK.Close()
		h.VK = nil
	}
}

// Run hardens process memory, boots the native Gio window, and runs the unified
// Gongjang Core 4-zone industrial CAD shell for plugin.
func Run(plugin IndustryPlugin, opts LaunchOptions) error {
	if plugin == nil {
		return fmt.Errorf("gongjang-core/app: nil IndustryPlugin")
	}
	if st := vault.HardenProcessMemory(); st.Err != nil {
		log.Printf("gongjang-core: process memory hardening partial: %v", st.Err)
	}
	m := plugin.Manifest()
	wPx, hPx := m.DefaultWidth, m.DefaultHeight
	if wPx <= 0 {
		wPx = 1440
	}
	if hPx <= 0 {
		hPx = 900
	}
	title := m.DisplayTitle
	if title == "" {
		title = m.Name
	}
	if title == "" {
		title = "Gongjang Core — Industrial Engineering IDE"
	}

	errCh := make(chan error, 1)
	go func() {
		win := new(gioapp.Window)
		win.Option(
			gioapp.Title(title),
			gioapp.Size(unit.Dp(wPx), unit.Dp(hPx)),
		)
		host, err := NewHost(plugin, opts)
		if err != nil {
			errCh <- err
			os.Exit(1)
		}
		defer host.Close()
		errCh <- host.runWindow(win)
		os.Exit(0)
	}()
	gioapp.Main()
	return <-errCh
}

// RenderHeadlessFrame renders one frame of plugin.Scene() off-screen at (w, h)
// using Hardware Vulkan 4x MSAA (or swrast fallback) for automated QA and MCP captures.
func RenderHeadlessFrame(plugin IndustryPlugin, w, h int, dark bool) (*image.RGBA, error) {
	if plugin == nil {
		return nil, fmt.Errorf("gongjang-core/app: nil IndustryPlugin")
	}
	if w < 16 {
		w = 1280
	}
	if h < 16 {
		h = 720
	}
	sc := plugin.Scene()
	cam := plugin.Camera()
	camState := camera.DefaultIso()
	if cam != nil {
		camState = *cam
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	opts := swrast.Options{Width: w, Height: h, Camera: camState, DarkTheme: dark}

	vk, err := gpuvk.New()
	if err == nil {
		defer vk.Close()
		vk.SetViewportShadingMode(plugin.ViewportShading())
		rendered, rerr := vk.Render(dst, sc, opts, 1)
		if rerr != nil {
			return nil, rerr
		}
		return rendered, nil
	}
	fb := swrast.NewFramebuffer(w, h)
	swrast.Render(fb, sc, opts)
	copy(dst.Pix, fb.Image.Pix)
	return dst, nil
}

// SetLiveHUDRate configures Santokki's coalesced window-level live HUD
// invalidation rate in Hz (<= 0 stops periodic ticks for zero idle CPU).
func (h *Host) SetLiveHUDRate(hz float64) {
	if h == nil {
		return
	}
	if math.IsNaN(hz) || math.IsInf(hz, 0) || hz < 0 {
		hz = 0
	}
	h.winMu.Lock()
	h.liveHUDHz = hz
	w := h.win
	h.winMu.Unlock()
	if w != nil {
		w.SetLiveHUDRate(hz)
	}
}

func (h *Host) runWindow(win *gioapp.Window) error {
	h.winMu.Lock()
	h.win = win
	hz := h.liveHUDHz
	h.winMu.Unlock()
	if win != nil && hz > 0 {
		win.SetLiveHUDRate(hz)
	}
	defer func() {
		if win != nil {
			win.SetLiveHUDRate(0)
		}
		h.winMu.Lock()
		if h.win == win {
			h.win = nil
		}
		h.winMu.Unlock()
	}()

	var ops op.Ops
	lastTick := time.Now()

	for {
		switch e := win.Event().(type) {
		case gioapp.DestroyEvent:
			return e.Err
		case gioapp.FrameEvent:
			now := time.Now()
			dt := now.Sub(lastTick).Seconds()
			if dt > 0.1 {
				dt = 0.1
			}
			lastTick = now
			h.Plugin.OnTick(dt)

			gtx := gioapp.NewContext(&ops, e)
			h.LayoutFrame(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

// LayoutFrame renders one complete frame of the unified 4-zone industrial shell.
func (h *Host) LayoutFrame(gtx layout.Context) layout.Dimensions {
	if h == nil || h.Plugin == nil || h.Theme == nil {
		return layout.Dimensions{}
	}
	th := h.Theme

	// Global keyboard shortcuts forwarded to plugin.
	for {
		ev, ok := gtx.Event(key.Filter{})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			h.Plugin.OnKey(ke.Name, ke.Modifiers)
		}
	}

	// Optional full-window overlay (e.g., Start Screen / Vault Unlock modal).
	if handled, dims := h.Plugin.RenderOverlay(gtx, th); handled {
		return dims
	}

	tabs := h.Plugin.Tabs()
	if len(h.tabClicks) < len(tabs) {
		h.tabClicks = make([]widget.Clickable, len(tabs))
	}
	if h.ActiveTabIdx < 0 || h.ActiveTabIdx >= len(tabs) {
		h.ActiveTabIdx = 0
	}

	paint.Fill(gtx.Ops, th.Pal.BgCanvas)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// 1. Top 34dp Unified Industrial Header & Document Tab Strip
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return h.layoutTopBar(gtx, tabs)
		}),
		// 2. Main 4-Zone Docking Workspace (Left Explorer | Center Workspace | Right Inspector)
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !h.ShowLeftDock {
						return layout.Dimensions{}
					}
					w := gtx.Dp(unit.Dp(260))
					gtx.Constraints.Min.X = w
					gtx.Constraints.Max.X = w
					sz := image.Pt(w, gtx.Constraints.Max.Y)
					paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: sz}.Op())
					dims := h.Plugin.RenderExplorer(gtx, th)
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(w-1, 0), Max: sz}.Op())
					return layout.Dimensions{Size: image.Pt(w, max(dims.Size.Y, sz.Y))}
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if len(tabs) == 0 || tabs[h.ActiveTabIdx].Kind == TabViewport3D {
								return h.layoutViewport3D(gtx)
							}
							if tabs[h.ActiveTabIdx].Kind == TabBlueprint {
								return h.layoutBlueprintTab(gtx)
							}
							if tabs[h.ActiveTabIdx].Render != nil {
								return tabs[h.ActiveTabIdx].Render(gtx, th)
							}
							return layout.Dimensions{Size: gtx.Constraints.Max}
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !h.ShowBottomDock {
								return layout.Dimensions{}
							}
							bh := gtx.Dp(unit.Dp(170))
							gtx.Constraints.Min.Y = bh
							gtx.Constraints.Max.Y = bh
							sz := image.Pt(gtx.Constraints.Max.X, bh)
							paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: sz}.Op())
							paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(sz.X, 1)}.Op())
							_ = h.Plugin.RenderBottomDock(gtx, th)
							return layout.Dimensions{Size: sz}
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !h.ShowRightDock {
						return layout.Dimensions{}
					}
					w := gtx.Dp(unit.Dp(300))
					gtx.Constraints.Min.X = w
					gtx.Constraints.Max.X = w
					sz := image.Pt(w, gtx.Constraints.Max.Y)
					paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: sz}.Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(1, sz.Y)}.Op())
					if h.Ext != nil {
						if panels := h.Ext.PanelsForZone(ext.ZoneInspector); len(panels) > 0 {
							pb := newGioPanelBuilder(th, h.panelSliders, h.panelToggles, h.panelActions)
							for _, p := range panels {
								p.Build(pb)
							}
							_ = pb.layout(gtx)
						} else {
							_ = h.Plugin.RenderInspector(gtx, th)
						}
					} else {
						_ = h.Plugin.RenderInspector(gtx, th)
					}
					return layout.Dimensions{Size: sz}
				}),
			)
		}),
		// 3. Bottom 24dp Machined Status Strip
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return h.layoutStatusBar(gtx)
		}),
	)
}

func (h *Host) layoutTopBar(gtx layout.Context, tabs []TabSpec) layout.Dimensions {
	th := h.Theme
	barH := gtx.Dp(unit.Dp(34))
	sz := image.Pt(gtx.Constraints.Max.X, barH)
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: sz}.Op())
	gtx.Constraints.Min.Y = barH
	gtx.Constraints.Max.Y = barH

	m := h.Plugin.Manifest()
	brand := strings.ToUpper(m.Name)
	if brand == "" {
		brand = "GONGJANG"
	}

	children := make([]layout.FlexChild, 0, len(tabs)+12)
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, brand)
			lbl.Color = th.Pal.TextPrimary
			lbl.TextSize = unit.Sp(12)
			return lbl.Layout(gtx)
		})
	}))

	tabLabels := make([]string, len(tabs))
	for i := range tabs {
		tabLabels[i] = tabs[i].Label
	}
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return components.SegmentedControl(gtx, th, tabLabels, h.ActiveTabIdx, h.tabClicks, components.SegmentedOpts{HeightDp: unit.Dp(22)}, func(idx int) {
			h.ActiveTabIdx = idx
		})
	}))

	children = append(children,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.ActionButton(gtx, th, &h.btnLeftDock, "Explorer", h.ShowLeftDock, color.NRGBA{}, func() {
				h.ShowLeftDock = !h.ShowLeftDock
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.ActionButton(gtx, th, &h.btnBottomDock, "Console", h.ShowBottomDock, color.NRGBA{}, func() {
				h.ShowBottomDock = !h.ShowBottomDock
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.ActionButton(gtx, th, &h.btnRightDock, "Inspector", h.ShowRightDock, color.NRGBA{}, func() {
				h.ShowRightDock = !h.ShowRightDock
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := "Light"
			if !th.Dark {
				lbl = "Dark"
			}
			return components.ActionButton(gtx, th, &h.btnTheme, lbl, false, color.NRGBA{}, func() {
				th.ToggleTheme()
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
	)

	layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}

func (h *Host) layoutViewport3D(gtx layout.Context) layout.Dimensions {
	th := h.Theme
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			vw, vh := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
			if vw < 16 || vh < 16 {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}
			h.handleViewportPointer(gtx, vw, vh)

			if h.frameBuf == nil || h.frameBuf.Bounds().Dx() != vw || h.frameBuf.Bounds().Dy() != vh {
				h.frameBuf = image.NewRGBA(image.Rect(0, 0, vw, vh))
			}
			sc := h.Plugin.Scene()
			cam := h.Plugin.Camera()
			camState := camera.DefaultIso()
			if cam != nil {
				camState = *cam
			}
			opts := swrast.Options{Width: vw, Height: vh, Camera: camState, DarkTheme: th.Dark}

			t0 := time.Now()
			renderedOK := false
			if h.VK != nil {
				h.VK.SetViewportShadingMode(h.Plugin.ViewportShading())
				if img, rerr := h.VK.Render(h.frameBuf, sc, opts, 1); rerr == nil && img != nil {
					h.frameBuf = img
					renderedOK = true
				}
			}
			if !renderedOK {
				fb := swrast.NewFramebuffer(vw, vh)
				swrast.Render(fb, sc, opts)
				copy(h.frameBuf.Pix, fb.Image.Pix)
			}
			h.lastFrameMS = float64(time.Since(t0).Microseconds()) / 1000.0

			paint.NewImageOp(h.frameBuf).Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			return layout.Dimensions{Size: image.Pt(vw, vh)}
		}),
		// Docked bottom viewport tool strip (0dp corners, 1px hairline top)
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			barH := gtx.Dp(unit.Dp(30))
			sz := image.Pt(gtx.Constraints.Max.X, barH)
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: sz}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(sz.X, 1)}.Op())
			gtx.Constraints.Min.Y = barH
			gtx.Constraints.Max.Y = barH
			layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return h.Plugin.RenderViewportBarExtra(gtx, th)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.SegmentedControl(gtx, th, []string{"EDGES", "SHADED", "WIRE"}, int(h.Plugin.ViewportShading()), h.shadingClicks, components.SegmentedOpts{HeightDp: unit.Dp(22)}, func(idx int) {
							m := gpuvk.ViewportShadingMode(idx)
							h.Plugin.SetViewportShading(m)
							if h.VK != nil {
								h.VK.SetViewportShadingMode(m)
							}
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ActionButton(gtx, th, &h.btnFit, "Fit", false, color.NRGBA{}, func() {
							sc := h.Plugin.Scene()
							cam := h.Plugin.Camera()
							if sc != nil && sc.Primary != nil && cam != nil {
								sc.Primary.ComputeBBox()
								bb := sc.Primary.BBox
								cam.Target = bb.Min.Add(bb.Max).Scale(0.5)
								diag := bb.Max.Sub(bb.Min)
								cam.Distance = math.Max(0.5, math.Sqrt(diag.X*diag.X+diag.Y*diag.Y+diag.Z*diag.Z)*1.55)
							}
						})
					}),
				)
			})
			return layout.Dimensions{Size: sz}
		}),
	)
}

func (h *Host) handleViewportPointer(gtx layout.Context, vw, vh int) {
	area := clip.Rect{Max: image.Pt(vw, vh)}.Push(gtx.Ops)
	event.Op(gtx.Ops, &h.vpTag)
	area.Pop()

	cam := h.Plugin.Camera()
	if cam == nil {
		return
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &h.vpTag,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -1200, Max: 1200},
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
			h.dragging = true
			h.dragButtons = pe.Buttons
			h.lastPos = pe.Position
		case pointer.Release:
			h.dragging = false
		case pointer.Drag:
			if h.dragging {
				dx := float64(pe.Position.X - h.lastPos.X)
				dy := float64(pe.Position.Y - h.lastPos.Y)
				h.lastPos = pe.Position
				if pe.Buttons.Contain(pointer.ButtonSecondary) || pe.Buttons.Contain(pointer.ButtonTertiary) || pe.Modifiers.Contain(key.ModShift) {
					cam.Pan(dx/float64(max(vw, 1)), dy/float64(max(vh, 1)))
				} else {
					cam.Orbit(-dx*0.008, dy*0.008)
				}
			}
		case pointer.Scroll:
			cam.Zoom(math.Exp(float64(pe.Scroll.Y) * 0.002))
		}
	}
}

func (h *Host) layoutBlueprintTab(gtx layout.Context) layout.Dimensions {
	th := h.Theme
	sheets := h.Plugin.BlueprintSheets()
	if len(h.sheetClicks) < len(sheets) {
		h.sheetClicks = make([]widget.Clickable, len(sheets))
	}
	if h.ActiveSheetIdx < 0 || h.ActiveSheetIdx >= len(sheets) {
		h.ActiveSheetIdx = 0
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			barH := gtx.Dp(unit.Dp(34))
			sz := image.Pt(gtx.Constraints.Max.X, barH)
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: sz}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: sz}.Op())
			return components.HRow(gtx, barH, unit.Dp(10),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					title := fmt.Sprintf("ASME Y14.5 / ISO 128 BLUEPRINT STUDIO  (%d SHEETS)", len(sheets))
					lbl := material.Body2(th.Mat, title)
					lbl.Color = th.Pal.TextPrimary
					lbl.TextSize = unit.Sp(12)
					return components.CenteredLabel(gtx, barH, layout.W, lbl)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ActionButton(gtx, th, &h.btnExportSVG, "Export Active SVG", true, color.NRGBA{}, func() {
						if h.ActiveSheetIdx >= 0 && h.ActiveSheetIdx < len(sheets) && sheets[h.ActiveSheetIdx] != nil {
							doc := sheets[h.ActiveSheetIdx]
							if b, err := vector.ExportSVG(doc); err == nil {
								base := filepath.Base(strings.TrimSpace(strings.ToLower(doc.SheetID)))
								if base == "" || base == "." || base == "/" || base == string(filepath.Separator) {
									base = "sheet"
								}
								fn := base + ".svg"
								if werr := os.WriteFile(fn, b, 0o644); werr == nil {
									h.exportNote = fmt.Sprintf("Exported %s (%d KB)", fn, len(b)/1024)
								} else {
									h.exportNote = fmt.Sprintf("Export failed: %v", werr)
								}
							}
						}
					})
				}),
			)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(sheets) == 0 || sheets[h.ActiveSheetIdx] == nil {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, "No blueprint sheets provided by plugin.")
					lbl.Color = th.Pal.TextSecondary
					return lbl.Layout(gtx)
				})
			}
			doc := sheets[h.ActiveSheetIdx]
			summary := fmt.Sprintf("Sheet %d/%d: %s  |  DWG %s  |  Scale %s  |  Lines=%d Polylines=%d Texts=%d  %s",
				doc.TitleBlock.SheetNumber, doc.TitleBlock.TotalSheets,
				doc.TitleBlock.DrawingTitle, doc.TitleBlock.DrawingNumber, doc.TitleBlock.ScaleLabel,
				len(doc.Lines), len(doc.Polylines), len(doc.Texts), h.exportNote)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, summary)
				lbl.Color = th.Pal.TextPrimary
				return lbl.Layout(gtx)
			})
		}),
	)
}

func (h *Host) layoutStatusBar(gtx layout.Context) layout.Dimensions {
	th := h.Theme
	barH := gtx.Dp(unit.Dp(24))
	sz := image.Pt(gtx.Constraints.Max.X, barH)
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: sz}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(sz.X, 1)}.Op())

	st := h.Plugin.StatusBar()
	badgeCol := th.Pal.StatusNominal
	if !st.StatusOK && st.StatusBadge != "" {
		badgeCol = th.Pal.StatusCaution
	}
	left := strings.TrimSpace(fmt.Sprintf("%s  |  %s", st.ProjectLabel, st.StatusBadge))
	right := strings.TrimSpace(fmt.Sprintf("%s (%.1f ms)  |  %s  |  %s", h.gpuLabel, h.lastFrameMS, st.UnitsLabel, st.SyncLabel))

	return components.HRow(gtx, barH, unit.Dp(10),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Caption(th.Mat, left)
			lbl.Color = badgeCol
			lbl.TextSize = unit.Sp(12)
			return components.CenteredLabel(gtx, barH, layout.W, lbl)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Caption(th.Mat, right)
			lbl.Color = th.Pal.TextSecondary
			lbl.TextSize = unit.Sp(12)
			return components.CenteredLabel(gtx, barH, layout.E, lbl)
		}),
	)
}
