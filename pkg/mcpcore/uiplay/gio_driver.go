package uiplay

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastpng"
	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
)

// HeadlessGioDriver drives a Gio layout function directly in-process using a real
// Gio input.Router and op.Ops, injecting authentic pointer and key events without
// requiring a display server or GPU.
type HeadlessGioDriver struct {
	mu           sync.Mutex
	width        int
	height       int
	renderFn     func(gtx layout.Context) layout.Dimensions
	widgetsFn    func() []WidgetInfo
	frameFn      func(w, h int) *image.RGBA
	activeViewFn func() string

	router    input.Router
	ops       op.Ops
	startTime time.Time
	now       time.Time
	lastFrame *image.RGBA
}

// GioDriverOption customizes a HeadlessGioDriver.
type GioDriverOption func(*HeadlessGioDriver)

// WithWidgetsProvider attaches a live widget-bounds provider for widget lookup and audits.
func WithWidgetsProvider(fn func() []WidgetInfo) GioDriverOption {
	return func(d *HeadlessGioDriver) { d.widgetsFn = fn }
}

// WithFramebufferProvider attaches a custom RGBA framebuffer capture function.
func WithFramebufferProvider(fn func(w, h int) *image.RGBA) GioDriverOption {
	return func(d *HeadlessGioDriver) { d.frameFn = fn }
}

// WithActiveViewProvider attaches a callback returning the active view/tab identifier.
func WithActiveViewProvider(fn func() string) GioDriverOption {
	return func(d *HeadlessGioDriver) { d.activeViewFn = fn }
}

// NewHeadlessGioDriver creates a live headless Gio PlayDriver for renderFn at width x height.
func NewHeadlessGioDriver(
	width, height int,
	renderFn func(gtx layout.Context) layout.Dimensions,
	opts ...GioDriverOption,
) *HeadlessGioDriver {
	if width < 64 {
		width = 1280
	}
	if height < 64 {
		height = 720
	}
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	d := &HeadlessGioDriver{
		width:     width,
		height:    height,
		renderFn:  renderFn,
		startTime: t0,
		now:       t0,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(d)
		}
	}
	d.pumpFrameLocked()
	return d
}

func (d *HeadlessGioDriver) pumpFrameLocked() {
	d.now = d.now.Add(16 * time.Millisecond)
	d.ops.Reset()
	gtx := layout.Context{
		Ops:         &d.ops,
		Now:         d.now,
		Source:      d.router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(d.width, d.height)),
	}
	if d.renderFn != nil {
		d.renderFn(gtx)
	}
	d.router.Frame(&d.ops)
	d.lastFrame = d.captureFrameLocked()
}

func (d *HeadlessGioDriver) elapsedLocked() time.Duration {
	return d.now.Sub(d.startTime)
}

func (d *HeadlessGioDriver) queueAndPumpLocked(events ...event.Event) {
	if len(events) > 0 {
		d.router.Queue(events...)
	}
	d.pumpFrameLocked()
}

func (d *HeadlessGioDriver) rawWidgetsLocked() []WidgetInfo {
	if d.widgetsFn != nil {
		return d.widgetsFn()
	}
	return nil
}

func (d *HeadlessGioDriver) captureFrameLocked() *image.RGBA {
	if d.frameFn != nil {
		if img := d.frameFn(d.width, d.height); img != nil {
			cp := image.NewRGBA(img.Bounds())
			copy(cp.Pix, img.Pix)
			return cp
		}
	}
	return synthesizeWidgetFrame(d.width, d.height, d.rawWidgetsLocked())
}

// synthesizeWidgetFrame renders a deterministic software visualization of current
// widget states so headless pixel-diff and blank-viewport checks work without a GPU.
func synthesizeWidgetFrame(w, h int, widgets []WidgetInfo) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 19, G: 20, B: 21, A: 255}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = bg.R, bg.G, bg.B, bg.A
	}
	for _, wd := range widgets {
		if !wd.Visible {
			continue
		}
		col := color.RGBA{R: 42, G: 46, B: 51, A: 255}
		if wd.Active {
			col = color.RGBA{R: 232, G: 111, B: 58, A: 255}
		} else if !wd.Enabled {
			col = color.RGBA{R: 30, G: 32, B: 35, A: 255}
		} else if strings.EqualFold(wd.Role, "canvas") {
			col = color.RGBA{R: 26, G: 30, B: 36, A: 255}
		}
		x0 := max(0, wd.Rect[0])
		y0 := max(0, wd.Rect[1])
		x1 := min(w, wd.Rect[0]+wd.Rect[2])
		y1 := min(h, wd.Rect[1]+wd.Rect[3])
		for y := y0; y < y1; y++ {
			row := y * img.Stride
			for x := x0; x < x1; x++ {
				off := row + x*4
				img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3] = col.R, col.G, col.B, col.A
			}
		}
	}
	return img
}

func parsePointerButton(name string) pointer.Buttons {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "right", "secondary":
		return pointer.ButtonSecondary
	case "middle", "tertiary":
		return pointer.ButtonTertiary
	default:
		return pointer.ButtonPrimary
	}
}

func parseModifiers(mods []string) key.Modifiers {
	var m key.Modifiers
	for _, s := range mods {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "ctrl", "control":
			m |= key.ModCtrl
		case "shift":
			m |= key.ModShift
		case "alt", "option":
			m |= key.ModAlt
		case "super", "cmd", "command", "meta":
			m |= key.ModSuper
		}
	}
	return m
}

func parseKeyName(k string) (key.Name, key.Modifiers) {
	parts := strings.Split(k, "+")
	var mods []string
	if len(parts) > 1 {
		mods = parts[:len(parts)-1]
	}
	raw := strings.TrimSpace(parts[len(parts)-1])
	switch strings.ToLower(raw) {
	case "enter", "return":
		return key.NameReturn, parseModifiers(mods)
	case "esc", "escape":
		return key.NameEscape, parseModifiers(mods)
	case "tab":
		return key.NameTab, parseModifiers(mods)
	case "backspace":
		return key.NameDeleteBackward, parseModifiers(mods)
	case "delete", "del":
		return key.NameDeleteForward, parseModifiers(mods)
	case "up", "arrowup":
		return key.NameUpArrow, parseModifiers(mods)
	case "down", "arrowdown":
		return key.NameDownArrow, parseModifiers(mods)
	case "left", "arrowleft":
		return key.NameLeftArrow, parseModifiers(mods)
	case "right", "arrowright":
		return key.NameRightArrow, parseModifiers(mods)
	case "space":
		return key.NameSpace, parseModifiers(mods)
	default:
		return key.Name(strings.ToUpper(raw)), parseModifiers(mods)
	}
}

// Resize updates the headless viewport dimensions and pumps a fresh frame.
func (d *HeadlessGioDriver) Resize(width, height int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if width >= 64 {
		d.width = width
	}
	if height >= 64 {
		d.height = height
	}
	d.pumpFrameLocked()
}

// ListWidgets returns audited visible widgets and viewport dimensions.
func (d *HeadlessGioDriver) ListWidgets(_ context.Context) ([]WidgetInfo, [2]int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pumpFrameLocked()
	audited, _ := AuditWidgets(d.rawWidgetsLocked(), d.width, d.height)
	return audited, [2]int{d.width, d.height}, nil
}

// Click injects pointer move/press/release at (req.X, req.Y) or the center of req.Widget.
func (d *HeadlessGioDriver) Click(_ context.Context, req ClickRequest) (*ActionResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.pumpFrameLocked()
	before := d.lastFrame
	widgets := d.rawWidgetsLocked()
	x, y := req.X, req.Y
	var hit *WidgetInfo
	if req.Widget != "" {
		hit = FindWidget(widgets, req.Widget)
		if hit == nil {
			return nil, fmt.Errorf("uiplay: widget %q not found", req.Widget)
		}
		x, y = widgetCenter(*hit)
	} else {
		for i := range widgets {
			w := widgets[i]
			if w.Visible && x >= w.Rect[0] && x < w.Rect[0]+w.Rect[2] && y >= w.Rect[1] && y < w.Rect[1]+w.Rect[3] {
				cp := w
				hit = &cp
				break
			}
		}
	}

	btn := parsePointerButton(req.Button)
	mods := parseModifiers(req.Modifiers)
	pt := f32.Pt(float32(x), float32(y))
	clicks := 1
	if req.Double {
		clicks = 2
	}
	for range clicks {
		d.queueAndPumpLocked(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Time: d.elapsedLocked(), Position: pt, Modifiers: mods})
		d.queueAndPumpLocked(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Time: d.elapsedLocked(), Buttons: btn, Position: pt, Modifiers: mods})
		d.queueAndPumpLocked(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Time: d.elapsedLocked(), Position: pt, Modifiers: mods})
	}
	return d.finishActionLocked(before, hit, hit != nil && hit.Enabled, req.ScreenshotPath)
}

// Swipe injects press, multi-step interpolated drag moves, and release.
func (d *HeadlessGioDriver) Swipe(_ context.Context, req SwipeRequest) (*ActionResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.pumpFrameLocked()
	before := d.lastFrame
	widgets := d.rawWidgetsLocked()
	x1, y1, x2, y2 := req.X1, req.Y1, req.X2, req.Y2
	var hit *WidgetInfo
	if req.FromWidget != "" {
		hit = FindWidget(widgets, req.FromWidget)
		if hit == nil {
			return nil, fmt.Errorf("uiplay: from_widget %q not found", req.FromWidget)
		}
		x1, y1 = widgetCenter(*hit)
	}
	if req.ToWidget != "" {
		to := FindWidget(widgets, req.ToWidget)
		if to == nil {
			return nil, fmt.Errorf("uiplay: to_widget %q not found", req.ToWidget)
		}
		x2, y2 = widgetCenter(*to)
	} else if req.OffsetX != 0 || req.OffsetY != 0 {
		x2, y2 = x1+req.OffsetX, y1+req.OffsetY
	}
	steps := req.Steps
	if steps < 2 {
		steps = 10
	}
	if steps > 120 {
		steps = 120
	}

	btn := parsePointerButton(req.Button)
	mods := parseModifiers(req.Modifiers)
	startPt := f32.Pt(float32(x1), float32(y1))
	d.queueAndPumpLocked(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Time: d.elapsedLocked(), Position: startPt, Modifiers: mods})
	d.queueAndPumpLocked(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Time: d.elapsedLocked(), Buttons: btn, Position: startPt, Modifiers: mods})
	for s := 1; s <= steps; s++ {
		t := float32(s) / float32(steps)
		pt := f32.Pt(float32(x1)+t*float32(x2-x1), float32(y1)+t*float32(y2-y1))
		d.queueAndPumpLocked(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Time: d.elapsedLocked(), Buttons: btn, Position: pt, Modifiers: mods})
	}
	endPt := f32.Pt(float32(x2), float32(y2))
	d.queueAndPumpLocked(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Time: d.elapsedLocked(), Position: endPt, Modifiers: mods})
	return d.finishActionLocked(before, hit, true, req.ScreenshotPath)
}

// Scroll injects a mouse scroll event at (req.X, req.Y) or the center of req.Widget.
func (d *HeadlessGioDriver) Scroll(_ context.Context, req ScrollRequest) (*ActionResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.pumpFrameLocked()
	before := d.lastFrame
	x, y := req.X, req.Y
	var hit *WidgetInfo
	if req.Widget != "" {
		hit = FindWidget(d.rawWidgetsLocked(), req.Widget)
		if hit == nil {
			return nil, fmt.Errorf("uiplay: widget %q not found", req.Widget)
		}
		x, y = widgetCenter(*hit)
	}
	mods := parseModifiers(req.Modifiers)
	pt := f32.Pt(float32(x), float32(y))
	d.queueAndPumpLocked(pointer.Event{
		Kind:      pointer.Scroll,
		Source:    pointer.Mouse,
		PointerID: 1,
		Time:      d.elapsedLocked(),
		Position:  pt,
		Scroll:    f32.Pt(req.DX, req.DY),
		Modifiers: mods,
	})
	return d.finishActionLocked(before, hit, false, req.ScreenshotPath)
}

// Type optionally clicks req.Widget to focus it, then injects key.EditEvent text.
func (d *HeadlessGioDriver) Type(_ context.Context, req TypeRequest) (*ActionResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.pumpFrameLocked()
	before := d.lastFrame
	var hit *WidgetInfo
	if req.Widget != "" {
		hit = FindWidget(d.rawWidgetsLocked(), req.Widget)
		if hit == nil {
			return nil, fmt.Errorf("uiplay: widget %q not found", req.Widget)
		}
		x, y := widgetCenter(*hit)
		pt := f32.Pt(float32(x), float32(y))
		d.queueAndPumpLocked(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Time: d.elapsedLocked(), Buttons: pointer.ButtonPrimary, Position: pt})
		d.queueAndPumpLocked(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Time: d.elapsedLocked(), Position: pt})
	}
	if req.Text != "" {
		d.queueAndPumpLocked(key.EditEvent{Text: req.Text})
	}
	if req.Submit {
		d.queueAndPumpLocked(
			key.Event{Name: key.NameReturn, State: key.Press},
			key.Event{Name: key.NameReturn, State: key.Release},
		)
	}
	return d.finishActionLocked(before, hit, false, req.ScreenshotPath)
}

// Key injects a key press + release event with optional modifiers.
func (d *HeadlessGioDriver) Key(_ context.Context, req KeyRequest) (*ActionResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if strings.TrimSpace(req.Key) == "" {
		return nil, fmt.Errorf("uiplay: key is required")
	}
	d.pumpFrameLocked()
	before := d.lastFrame
	name, inlineMods := parseKeyName(req.Key)
	mods := inlineMods | parseModifiers(req.Modifiers)
	d.queueAndPumpLocked(
		key.Event{Name: name, Modifiers: mods, State: key.Press},
		key.Event{Name: name, Modifiers: mods, State: key.Release},
	)
	return d.finishActionLocked(before, nil, false, req.ScreenshotPath)
}

// Screenshot captures the current framebuffer, writes PNG if OutPath is set, and runs all audits.
func (d *HeadlessGioDriver) Screenshot(_ context.Context, req ScreenshotRequest) (*ScreenshotResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.pumpFrameLocked()
	img := d.lastFrame
	widgets, widgetIssues := AuditWidgets(d.rawWidgetsLocked(), d.width, d.height)
	issues := append(widgetIssues, AuditFrame(img)...)

	var pngBytes int
	if req.OutPath != "" {
		n, err := WriteSafePNG(req.OutPath, img)
		if err != nil {
			return nil, err
		}
		pngBytes = n
	} else {
		var buf bytes.Buffer
		if err := fastpng.EncodeFast(&buf, img); err == nil {
			pngBytes = buf.Len()
		}
	}

	return &ScreenshotResult{
		Width:         d.width,
		Height:        d.height,
		FrameHash:     FrameHash(img),
		OutPath:       req.OutPath,
		WidgetCount:   len(widgets),
		Issues:        issues,
		PNGBytesCount: pngBytes,
	}, nil
}

// PlaytestJourney executes an ordered sequence of GUI steps and aggregates all findings.
func (d *HeadlessGioDriver) PlaytestJourney(ctx context.Context, steps []JourneyStep) (*JourneyReport, error) {
	return runJourney(ctx, d, steps)
}

func (d *HeadlessGioDriver) finishActionLocked(before *image.RGBA, hit *WidgetInfo, expectChange bool, shotPath string) (*ActionResult, error) {
	after := d.lastFrame
	changed, ratio, bHash, aHash := DiffFrames(before, after)
	_, issues := AuditWidgets(d.rawWidgetsLocked(), d.width, d.height)
	issues = append(issues, AuditFrame(after)...)

	var warnings []string
	if expectChange && changed == 0 && bHash == aHash {
		msg := "NO_OP_INTERACTION: interaction produced 0 changed pixels"
		warnings = append(warnings, msg)
		wid := ""
		if hit != nil {
			wid = hit.ID
		}
		issues = append(issues, VisualIssue{
			Severity: "warning",
			Kind:     "NO_OP_INTERACTION",
			WidgetID: wid,
			Detail:   msg,
		})
	}

	if shotPath != "" {
		if _, err := WriteSafePNG(shotPath, after); err != nil {
			return nil, err
		}
	}

	activeView := ""
	if d.activeViewFn != nil {
		activeView = d.activeViewFn()
	}

	return &ActionResult{
		OK:             true,
		ChangedPixels:  changed,
		DiffRatio:      ratio,
		BeforeHash:     bHash,
		AfterHash:      aHash,
		ActiveView:     activeView,
		Warnings:       warnings,
		Issues:         issues,
		WidgetHit:      hit,
		ScreenshotPath: shotPath,
	}, nil
}
