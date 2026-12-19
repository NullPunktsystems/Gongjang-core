package viewport

import (
	"image"
	"math"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// DragKind identifies the active pointer interaction mode on a 3D canvas.
type DragKind uint8

const (
	DragNone DragKind = iota
	DragOrbit
	DragPan
	DragMarquee
	DragCustom
)

// MarqueeState tracks an active Shift+LMB (or box-select) marquee rectangle.
type MarqueeState struct {
	Active   bool
	Additive bool
	Start    f32.Point
	Current  f32.Point
}

// Rect returns the normalized pixel rectangle of the marquee.
func (m MarqueeState) Rect() image.Rectangle {
	x0 := int(math.Round(float64(min(m.Start.X, m.Current.X))))
	y0 := int(math.Round(float64(min(m.Start.Y, m.Current.Y))))
	x1 := int(math.Round(float64(max(m.Start.X, m.Current.X))))
	y1 := int(math.Round(float64(max(m.Start.Y, m.Current.Y))))
	return image.Rect(x0, y0, x1, y1)
}

// CanvasCallbacks receives normalized pointer interactions from CanvasController.
// Any nil callback is safely ignored.
type CanvasCallbacks struct {
	// OnPress is invoked on primary press before starting orbit/marquee.
	// Returning handled=true switches the interaction into DragCustom so
	// gizmo or direct-manipulation drags take ownership until Release/Cancel.
	OnPress func(pos f32.Point, mods key.Modifiers, buttons pointer.Buttons, now time.Time) (handled bool)
	// OnCustomDrag is invoked while DragCustom is active.
	OnCustomDrag func(prev, cur f32.Point, mods key.Modifiers)
	// OnCustomEnd is invoked when DragCustom ends (commit=false on pointer.Cancel).
	OnCustomEnd func(commit bool)
	// OnClick is invoked when a primary press+release moves less than ClickThresholdPx.
	OnClick func(pos f32.Point, mods key.Modifiers, now time.Time)
	// OnSecondaryClick is invoked when a secondary (right-button) press+release
	// moves less than ClickThresholdPx (e.g. to open a context menu).
	OnSecondaryClick func(pos f32.Point, mods key.Modifiers, now time.Time)
	// OnOrbit is invoked on orbit drag deltas in pixels.
	OnOrbit func(dx, dy float64)
	// OnPan is invoked on pan drag deltas in pixels.
	OnPan func(dx, dy float64)
	// OnScroll is invoked on wheel/trackpad scroll with the computed zoom factor.
	OnScroll func(scrollY float32, zoomFactor float64)
	// OnScrollAt is invoked on wheel/trackpad scroll with cursor position and zoom factor.
	OnScrollAt func(pos f32.Point, scrollY float32, zoomFactor float64)
	// OnHover is invoked on pointer move when no drag is active.
	OnHover func(pos f32.Point, now time.Time)
	// OnLeave is invoked when the pointer leaves the canvas.
	OnLeave func()
	// OnMarqueeCommit is invoked when a marquee drag finishes with non-trivial size.
	OnMarqueeCommit func(start, end f32.Point, additive bool)
}

// CanvasController handles reusable 3D viewport pointer routing: orbit, pan,
// wheel zoom (with ScrollRange), hover pick, Shift+drag marquee selection,
// custom gizmo/node drag handoff, and pointer.Cancel cleanup.
type CanvasController struct {
	// ClickThresholdPx is the max pointer travel treated as a click (default 5).
	ClickThresholdPx float64
	// MarqueeOnShift enables Shift+Primary drag marquee selection when true.
	MarqueeOnShift bool

	drag        DragKind
	pressButton pointer.Buttons
	pressPos    f32.Point
	lastPos     f32.Point
	moved       bool
	marquee     MarqueeState
	tag         int
}

// Drag returns the currently active drag mode.
func (c *CanvasController) Drag() DragKind {
	if c == nil {
		return DragNone
	}
	return c.drag
}

// Marquee returns the current marquee selection state.
func (c *CanvasController) Marquee() MarqueeState {
	if c == nil {
		return MarqueeState{}
	}
	return c.marquee
}

// Cancel resets any in-progress drag or marquee state cleanly.
func (c *CanvasController) Cancel() {
	if c == nil {
		return
	}
	c.drag = DragNone
	c.pressButton = 0
	c.moved = false
	c.marquee = MarqueeState{}
}

// HandleEvents registers the pointer surface on gtx.Ops (covering bounds) and
// processes all queued pointer events through cb.
func (c *CanvasController) HandleEvents(gtx layout.Context, bounds image.Rectangle, cb CanvasCallbacks) {
	if c == nil || bounds.Empty() {
		return
	}
	thresh := c.ClickThresholdPx
	if thresh <= 0 {
		thresh = 5.0
	}
	area := clip.Rect(bounds).Push(gtx.Ops)
	event.Op(gtx.Ops, &c.tag)

	for {
		ev, ok := gtx.Event(PointerFilter(&c.tag))
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			c.pressPos = pe.Position
			c.lastPos = pe.Position
			c.pressButton = pe.Buttons
			c.moved = false
			if pe.Buttons.Contain(pointer.ButtonPrimary) {
				if cb.OnPress != nil && cb.OnPress(pe.Position, pe.Modifiers, pe.Buttons, gtx.Now) {
					c.drag = DragCustom
					continue
				}
				if c.MarqueeOnShift && pe.Modifiers.Contain(key.ModShift) {
					c.drag = DragMarquee
					c.marquee = MarqueeState{
						Active:   true,
						Additive: pe.Modifiers.Contain(key.ModCtrl),
						Start:    pe.Position,
						Current:  pe.Position,
					}
				} else {
					c.drag = DragOrbit
				}
			} else if pe.Buttons.Contain(pointer.ButtonSecondary) || pe.Buttons.Contain(pointer.ButtonTertiary) {
				c.drag = DragPan
			}

		case pointer.Drag:
			dx := float64(pe.Position.X - c.lastPos.X)
			dy := float64(pe.Position.Y - c.lastPos.Y)
			if math.Hypot(float64(pe.Position.X-c.pressPos.X), float64(pe.Position.Y-c.pressPos.Y)) >= thresh {
				c.moved = true
			}
			prev := c.lastPos
			c.lastPos = pe.Position
			switch c.drag {
			case DragCustom:
				if cb.OnCustomDrag != nil {
					cb.OnCustomDrag(prev, pe.Position, pe.Modifiers)
				}
			case DragMarquee:
				c.marquee.Current = pe.Position
			case DragOrbit:
				if cb.OnOrbit != nil {
					cb.OnOrbit(dx, dy)
				}
			case DragPan:
				if cb.OnPan != nil {
					cb.OnPan(dx, dy)
				}
			}

		case pointer.Release:
			prevDrag := c.drag
			prevButtons := c.pressButton
			wasMoved := c.moved
			mq := c.marquee
			c.Cancel()
			switch prevDrag {
			case DragCustom:
				if cb.OnCustomEnd != nil {
					cb.OnCustomEnd(true)
				}
			case DragMarquee:
				if wasMoved && cb.OnMarqueeCommit != nil {
					cb.OnMarqueeCommit(mq.Start, pe.Position, mq.Additive)
				} else if !wasMoved && cb.OnClick != nil {
					cb.OnClick(pe.Position, pe.Modifiers, gtx.Now)
				}
			case DragOrbit:
				if !wasMoved && cb.OnClick != nil {
					cb.OnClick(pe.Position, pe.Modifiers, gtx.Now)
				}
			case DragPan:
				if !wasMoved && prevButtons.Contain(pointer.ButtonSecondary) && cb.OnSecondaryClick != nil {
					cb.OnSecondaryClick(pe.Position, pe.Modifiers, gtx.Now)
				}
			}

		case pointer.Cancel:
			prevDrag := c.drag
			c.Cancel()
			if prevDrag == DragCustom && cb.OnCustomEnd != nil {
				cb.OnCustomEnd(false)
			}

		case pointer.Scroll:
			if pe.Scroll.Y != 0 {
				factor := ViewportScrollZoomFactor(pe.Scroll.Y)
				if cb.OnScrollAt != nil {
					cb.OnScrollAt(pe.Position, pe.Scroll.Y, factor)
				}
				if cb.OnScroll != nil {
					cb.OnScroll(pe.Scroll.Y, factor)
				}
			}

		case pointer.Move:
			if c.drag == DragNone && cb.OnHover != nil {
				cb.OnHover(pe.Position, gtx.Now)
			}

		case pointer.Leave:
			if c.drag == DragNone && cb.OnLeave != nil {
				cb.OnLeave()
			}
		}
	}

	area.Pop()
}

// DrawMarqueeOverlay renders the active marquee selection rectangle with a
// translucent Signal Orange fill and 1px Signal Orange border (0dp sharp corners).
func DrawMarqueeOverlay(gtx layout.Context, th *theme.Theme, m MarqueeState) {
	if !m.Active || th == nil {
		return
	}
	r := m.Rect()
	if r.Dx() < 2 || r.Dy() < 2 {
		return
	}
	fill := th.Pal.AccentPrimary
	fill.A = 0x28
	paint.FillShape(gtx.Ops, fill, clip.Rect(r).Op())
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: clip.Rect(r).Path(), Width: 1.5}.Op())
}

// ClampSplitWorkspaceWidths computes clamped left/right pane widths and ratio
// for a draggable vertical split workspace so neither pane collapses.
func ClampSplitWorkspaceWidths(bodyW, splitW int, ratio float64, pxPerDp float32) (leftW, rightW int, clampedRatio float64) {
	if pxPerDp <= 0 {
		pxPerDp = 1
	}
	if ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		ratio = 0.50
	}
	availW := max(2, bodyW-splitW)
	minPanePx := int(math.Round(220.0 * float64(pxPerDp)))
	lo := 0.25
	hi := 0.75
	if availW > 2*minPanePx {
		minR := float64(minPanePx) / float64(availW)
		if minR > lo {
			lo = minR
		}
		if 1.0-minR < hi {
			hi = 1.0 - minR
		}
	}
	if lo > hi {
		clampedRatio = 0.50
	} else {
		clampedRatio = clampF64(ratio, lo, hi)
	}
	leftW = clampInt(int(math.Round(float64(availW)*clampedRatio)), 1, max(1, availW-1))
	rightW = max(1, availW-leftW)
	return leftW, rightW, clampedRatio
}

// LayoutSplitWorkspace renders a 2-pane horizontal split workspace separated by
// a 6dp industrial components.DragSplitter. Falls back to left-only when narrow.
func LayoutSplitWorkspace(
	gtx layout.Context,
	th *theme.Theme,
	ratio *float64,
	splitter *components.DragSplitter,
	leftFn func(gtx layout.Context, w, h int),
	rightFn func(gtx layout.Context, w, h int),
) layout.Dimensions {
	bodyW, bodyH := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
	if bodyW < 420 || bodyH < 180 || rightFn == nil {
		if leftFn != nil {
			leftFn(gtx, bodyW, bodyH)
		}
		return layout.Dimensions{Size: image.Pt(bodyW, bodyH)}
	}
	rVal := 0.50
	if ratio != nil {
		rVal = *ratio
	}
	splitW := max(6, gtx.Dp(unit.Dp(6)))
	leftW, rightW, clamped := ClampSplitWorkspaceWidths(bodyW, splitW, rVal, max(gtx.Metric.PxPerDp, 1))
	if ratio != nil {
		*ratio = clamped
	}
	availW := max(2, bodyW-splitW)

	if leftFn != nil {
		lClip := clip.Rect{Max: image.Pt(leftW, bodyH)}.Push(gtx.Ops)
		lGtx := gtx
		lGtx.Constraints = layout.Exact(image.Pt(leftW, bodyH))
		leftFn(lGtx, leftW, bodyH)
		lClip.Pop()
	}

	if splitter != nil {
		spOff := op.Offset(image.Pt(leftW, 0)).Push(gtx.Ops)
		spGtx := gtx
		spGtx.Constraints = layout.Exact(image.Pt(splitW, bodyH))
		var delta int
		splitter.LayoutVertical(spGtx, th, &delta)
		if delta != 0 && ratio != nil {
			*ratio = clamped + float64(delta)/float64(availW)
		}
		spOff.Pop()
	} else {
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(leftW, 0), Max: image.Pt(leftW+1, bodyH)}.Op())
	}

	rOff := op.Offset(image.Pt(leftW+splitW, 0)).Push(gtx.Ops)
	rClip := clip.Rect{Max: image.Pt(rightW, bodyH)}.Push(gtx.Ops)
	rGtx := gtx
	rGtx.Constraints = layout.Exact(image.Pt(rightW, bodyH))
	rightFn(rGtx, rightW, bodyH)
	rClip.Pop()
	rOff.Pop()

	return layout.Dimensions{Size: image.Pt(bodyW, bodyH)}
}

// LayoutQuadGrid lays out 4 equal-sized CAD viewport panes in a 2x2 grid
// separated by 1px BorderSubtle hairlines.
func LayoutQuadGrid(
	gtx layout.Context,
	th *theme.Theme,
	paneFn func(gtx layout.Context, idx int, w, h int),
) layout.Dimensions {
	bodyW, bodyH := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
	if bodyW < 4 || bodyH < 4 {
		return layout.Dimensions{Size: image.Pt(bodyW, bodyH)}
	}
	div := 1
	w0 := (bodyW - div) / 2
	h0 := (bodyH - div) / 2

	rects := [4]image.Rectangle{
		image.Rect(0, 0, w0, h0),
		image.Rect(w0+div, 0, bodyW, h0),
		image.Rect(0, h0+div, w0, bodyH),
		image.Rect(w0+div, h0+div, bodyW, bodyH),
	}
	if paneFn != nil {
		for idx, r := range rects {
			off := op.Offset(r.Min).Push(gtx.Ops)
			cl := clip.Rect{Max: r.Size()}.Push(gtx.Ops)
			pgtx := gtx
			pgtx.Constraints = layout.Exact(r.Size())
			paneFn(pgtx, idx, r.Dx(), r.Dy())
			cl.Pop()
			off.Pop()
		}
	}
	if th != nil {
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(w0, 0), Max: image.Pt(w0+div, bodyH)}.Op())
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h0), Max: image.Pt(bodyW, h0+div)}.Op())
	}
	return layout.Dimensions{Size: image.Pt(bodyW, bodyH)}
}
