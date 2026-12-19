package viewport

import (
	"container/list"
	"image"
	"math"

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

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// RenderFunc rasterizes the preview subject for cam into a w x h image.
// It is called only on cache misses.
type RenderFunc func(cam camera.State, w, h int, dark bool) image.Image

const (
	defaultPreviewCacheFrames = 32
	previewMinPx              = 32
	previewOrbitYawPerPx      = 0.012
	previewOrbitPitchPerPx    = 0.010
	previewMaxPitch           = 1.35
	previewFramingZoom        = 0.88
)

type previewFrameKey struct {
	subject string
	yawQ    int // half-degree steps
	pitchQ  int
	w, h    int
	dark    bool
}

// frameLRU is a fixed-capacity least-recently-used cache of rendered frames.
type frameLRU struct {
	cap   int
	order *list.List // front = most recent; values are *frameEntry
	items map[previewFrameKey]*list.Element
}

type frameEntry struct {
	key previewFrameKey
	op  paint.ImageOp
}

func newFrameLRU(capacity int) *frameLRU {
	return &frameLRU{cap: max(1, capacity), order: list.New(), items: make(map[previewFrameKey]*list.Element)}
}

func (c *frameLRU) get(k previewFrameKey) (paint.ImageOp, bool) {
	el, ok := c.items[k]
	if !ok {
		return paint.ImageOp{}, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*frameEntry).op, true
}

func (c *frameLRU) put(k previewFrameKey, imgOp paint.ImageOp) {
	if el, ok := c.items[k]; ok {
		el.Value.(*frameEntry).op = imgOp
		c.order.MoveToFront(el)
		return
	}
	c.items[k] = c.order.PushFront(&frameEntry{key: k, op: imgOp})
	for c.order.Len() > c.cap {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(*frameEntry).key)
	}
}

func (c *frameLRU) len() int { return c.order.Len() }

// Preview3D is an offscreen 3D thumbnail widget with drag-to-orbit and an LRU
// frame cache keyed by subject, quantized orbit angles, size, and theme. The
// subject is supplied as a bounding box plus a RenderFunc, so the widget works
// for any mesh source (hardware parts, PCB components, valves, pumps).
// Its zero value is usable once SetSubject has been called.
type Preview3D struct {
	// Hint is the caption drawn bottom-right; empty disables it.
	Hint string
	// CacheFrames bounds the LRU cache (default 32). Read on first render.
	CacheFrames int

	subject string
	bbox    math3d.BBox3
	render  RenderFunc

	yawRad, pitchRad float64
	dragging         bool
	lastPos          f32.Point

	cache    *frameLRU
	specList widget.List
}

// NewPreview3D returns a preview with the default orbit hint caption.
func NewPreview3D() *Preview3D {
	return &Preview3D{Hint: "Drag to orbit"}
}

// SetSubject selects what to render. Changing key resets the orbit to the
// default isometric view; cached frames of other subjects stay valid.
func (p *Preview3D) SetSubject(key string, bbox math3d.BBox3, render RenderFunc) {
	if key != p.subject || p.render == nil {
		iso := camera.DefaultIso()
		p.yawRad, p.pitchRad = iso.YawRad, iso.PitchRad
		p.dragging = false
	}
	p.subject, p.bbox, p.render = key, bbox, render
}

// Orbit rotates the preview by a pixel drag delta.
func (p *Preview3D) Orbit(dxPx, dyPx float64) {
	if math.IsNaN(dxPx) || math.IsNaN(dyPx) || math.IsInf(dxPx, 0) || math.IsInf(dyPx, 0) {
		return
	}
	p.yawRad -= dxPx * previewOrbitYawPerPx
	p.pitchRad = clampF64(p.pitchRad+dyPx*previewOrbitPitchPerPx, -previewMaxPitch, previewMaxPitch)
}

// Angles returns the current orbit yaw and pitch in radians.
func (p *Preview3D) Angles() (yaw, pitch float64) {
	return p.yawRad, p.pitchRad
}

// Dragging reports whether an orbit drag is in progress.
func (p *Preview3D) Dragging() bool { return p.dragging }

// Camera returns the camera that frames the subject at the current orbit.
func (p *Preview3D) Camera(w, h int) camera.State {
	cam := camera.DefaultIso()
	cam.FitBBoxAspect(p.bbox, float64(max(1, w))/float64(max(1, h)))
	cam.YawRad, cam.PitchRad = p.yawRad, p.pitchRad
	cam.Distance *= previewFramingZoom
	return cam
}

func (p *Preview3D) frameKey(w, h int, dark bool) previewFrameKey {
	const halfDegPerRad = 180.0 / math.Pi * 2.0
	return previewFrameKey{
		subject: p.subject,
		yawQ:    int(math.Round(p.yawRad * halfDegPerRad)),
		pitchQ:  int(math.Round(p.pitchRad * halfDegPerRad)),
		w:       w,
		h:       h,
		dark:    dark,
	}
}

// Frame returns the rendered frame for the current state, rendering only on a
// cache miss. ok is false when no subject has been set or rendering failed.
func (p *Preview3D) Frame(w, h int, dark bool) (paint.ImageOp, bool) {
	if p.render == nil {
		return paint.ImageOp{}, false
	}
	w, h = max(w, previewMinPx), max(h, previewMinPx)
	if p.cache == nil {
		capacity := p.CacheFrames
		if capacity <= 0 {
			capacity = defaultPreviewCacheFrames
		}
		p.cache = newFrameLRU(capacity)
	}
	key := p.frameKey(w, h, dark)
	if imgOp, ok := p.cache.get(key); ok {
		return imgOp, true
	}
	img := p.render(p.Camera(w, h), w, h, dark)
	if img == nil {
		return paint.ImageOp{}, false
	}
	imgOp := paint.NewImageOp(img)
	p.cache.put(key, imgOp)
	return imgOp, true
}

func (p *Preview3D) handlePointer(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: p,
			Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
		})
		if !ok {
			return
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			if pe.Buttons.Contain(pointer.ButtonPrimary) {
				p.dragging = true
				p.lastPos = pe.Position
			}
		case pointer.Drag:
			if p.dragging {
				p.Orbit(float64(pe.Position.X-p.lastPos.X), float64(pe.Position.Y-p.lastPos.Y))
				p.lastPos = pe.Position
			}
		case pointer.Release, pointer.Cancel:
			p.dragging = false
		}
	}
}

// Layout renders the preview well filling gtx.Constraints.Max with a 1px border
// (Signal Orange while dragging) and the orbit hint caption.
func (p *Preview3D) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	size := gtx.Constraints.Max
	if size.X < previewMinPx || size.Y < previewMinPx {
		return layout.Dimensions{Size: size}
	}
	bounds := image.Rectangle{Max: size}
	area := clip.Rect(bounds).Push(gtx.Ops)
	event.Op(gtx.Ops, p)
	p.handlePointer(gtx)
	if p.dragging {
		pointer.CursorGrabbing.Add(gtx.Ops)
	} else {
		pointer.CursorGrab.Add(gtx.Ops)
	}

	paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect(bounds).Op())
	if imgOp, ok := p.Frame(size.X, size.Y, th.Dark); ok {
		imgOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	}

	borderCol := th.Pal.BorderSubtle
	if p.dragging {
		borderCol = th.Pal.AccentPrimary
	}
	paint.FillShape(gtx.Ops, borderCol, clip.Stroke{Path: clip.Rect(bounds).Path(), Width: 1}.Op())

	if p.Hint != "" {
		call, dims := recordLabel(gtx, th, p.Hint, unit.Sp(12), font.Normal, th.Pal.TextMuted, image.Pt(max(1, size.X-8), size.Y))
		off := op.Offset(image.Pt(max(4, size.X-dims.Size.X-6), max(4, size.Y-dims.Size.Y-4))).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
	}

	area.Pop()
	return layout.Dimensions{Size: size}
}

// SpecRow is one label/value row rendered beneath a 3D catalog preview.
type SpecRow struct {
	Label string
	Value string
}

// LayoutSpecCard renders a complete industrial catalog preview card: title,
// interactive orbitable 3D preview well, tabular specification rows, and a
// single primary Signal Orange CTA button (Law 1).
func (p *Preview3D) LayoutSpecCard(
	gtx layout.Context,
	th *theme.Theme,
	title string,
	rows []SpecRow,
	ctaLabel string,
	ctaClick *widget.Clickable,
	onCTA func(),
) layout.Dimensions {
	paneW := gtx.Constraints.Max.X
	paneH := gtx.Constraints.Max.Y
	if paneW < 120 || paneH < 120 {
		return layout.Dimensions{Size: image.Pt(paneW, paneH)}
	}
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(paneW, paneH)}.Op())

	pgtx := gtx
	pgtx.Constraints = layout.Exact(image.Pt(paneW, paneH))

	return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(pgtx, func(gtx layout.Context) layout.Dimensions {
		innerW := gtx.Constraints.Max.X
		prevH := clampInt(gtx.Dp(unit.Dp(182)), gtx.Dp(unit.Dp(110)), max(gtx.Dp(unit.Dp(110)), gtx.Constraints.Max.Y-gtx.Dp(unit.Dp(180))))

		children := make([]layout.FlexChild, 0, len(rows)+4)
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, title)
				lbl.TextSize = unit.Sp(13)
				lbl.Font.Weight = font.SemiBold
				lbl.Color = th.Pal.TextPrimary
				lbl.MaxLines = 1
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return lbl.Layout(gtx, th)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				vgtx := gtx
				vgtx.Constraints = layout.Exact(image.Pt(innerW, prevH))
				return p.Layout(vgtx, th)
			}),
		)
		if len(rows) > 0 {
			specRows := rows
			p.specList.Axis = layout.Vertical
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.specList.Layout(gtx, len(specRows), func(gtx layout.Context, i int) layout.Dimensions {
						return layoutSpecRow(gtx, th, specRows[i].Label, specRows[i].Value)
					})
				})
			}))
		}
		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(innerW, gtx.Constraints.Max.Y)}
		}))
		if ctaLabel != "" && ctaClick != nil {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				bgtx := gtx
				bgtx.Constraints.Min.X = innerW
				bgtx.Constraints.Max.X = innerW
				return components.Button(bgtx, th, ctaClick, ctaLabel, components.ButtonPrimary, components.ButtonStandard, false, onCTA)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func layoutSpecRow(gtx layout.Context, th *theme.Theme, label, value string) layout.Dimensions {
	rowH := gtx.Dp(unit.Dp(20))
	rgtx := gtx
	rgtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rowH))
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(rgtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := components.Label(th, label)
			lbl.Color = th.Pal.TextMuted
			lbl.MaxLines = 1
			return components.CenteredText(gtx, th, rowH, layout.W, lbl)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			val := components.Label(th, value)
			val.Color = th.Pal.TextPrimary
			val.Font.Weight = font.Medium
			val.MaxLines = 1
			return components.CenteredText(gtx, th, rowH, layout.E, val)
		}),
	)
}
