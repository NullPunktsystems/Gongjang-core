package components

import (
	"image"
	"math"
	"time"

	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const (
	splitterDoubleClickInterval = 400 * time.Millisecond
	splitterDoubleClickMaxDist  = 8.0
)

// DragSplitter renders a 6dp industrial pane-resize hit strip with a crisp
// centered 1px hairline at rest that highlights to a 2px AccentPrimary bar on
// hover or active drag. Double-clicking resets the associated pane via OnReset
// or ResetRequested(). It is stateful and should be stored on the owning view
// struct rather than allocated inside Layout.
type DragSplitter struct {
	// OnReset is an optional callback invoked when the splitter is double-clicked.
	OnReset func()
	// InvisibleIdle hides the resting 1px hairline when idle (floating overlay
	// mode) and renders a subtle rounded 4x36dp translucent grab pill only on
	// hover or active drag.
	InvisibleIdle bool

	dragging       bool
	hovered        bool
	lastPos        float32
	prevDelta      int
	pid            pointer.ID
	hasPID         bool
	hasLastClick   bool
	lastClickTime  time.Duration
	lastClickWall  time.Time
	lastClickPos   float32
	resetRequested bool
}

// ResetRequested reports whether the splitter was double-clicked since the
// previous call, consuming the one-shot flag.
func (s *DragSplitter) ResetRequested() bool {
	if !s.resetRequested {
		return false
	}
	s.resetRequested = false
	return true
}

// Dragging reports whether the splitter is currently being dragged.
func (s *DragSplitter) Dragging() bool {
	return s.dragging
}

// Hovered reports whether the pointer is currently over the splitter hit strip.
func (s *DragSplitter) Hovered() bool {
	return s.hovered
}

// LayoutVertical renders a 6dp wide vertical splitter between horizontally
// adjacent panes (e.g., Left Explorer | Viewport | Right Inspector). Dragging
// adds the horizontal pixel delta to *deltaPx without feedback oscillation.
func (s *DragSplitter) LayoutVertical(gtx layout.Context, th *theme.Theme, deltaPx *int) layout.Dimensions {
	w := max(6, gtx.Dp(unit.Dp(6)))
	h := max(0, gtx.Constraints.Max.Y)
	sz := image.Pt(w, h)
	if h == 0 {
		return layout.Dimensions{Size: sz}
	}

	s.handleEvents(gtx, true, deltaPx)

	if s.InvisibleIdle {
		if s.dragging || s.hovered {
			pillW := max(4, gtx.Dp(unit.Dp(4)))
			pillH := min(h, max(12, gtx.Dp(unit.Dp(36))))
			px := (w - pillW) / 2
			py := (h - pillH) / 2
			col := th.Pal.BgActive
			if col.A == 0 {
				col = th.Pal.BorderStrong
			}
			if s.dragging {
				col = th.Pal.AccentPrimary
			}
			r := pillW / 2
			paint.FillShape(gtx.Ops, col, clip.UniformRRect(image.Rect(px, py, px+pillW, py+pillH), r).Op(gtx.Ops))
		}
	} else {
		// Draw centered hairline (1px BorderSubtle at rest, 2px AccentPrimary when hovered/dragging).
		col := th.Pal.BorderSubtle
		barW := 1
		if s.dragging || s.hovered {
			col = th.Pal.AccentPrimary
			barW = 2
		}
		barX := (w - barW) / 2
		paint.FillShape(gtx.Ops, col, clip.Rect{
			Min: image.Pt(barX, 0),
			Max: image.Pt(barX+barW, h),
		}.Op())
	}

	stack := clip.Rect{Max: sz}.Push(gtx.Ops)
	event.Op(gtx.Ops, s)
	pointer.CursorColResize.Add(gtx.Ops)
	stack.Pop()

	return layout.Dimensions{Size: sz}
}

// LayoutHorizontal renders a 6dp tall horizontal splitter between vertically
// stacked panes (e.g., Viewport / Bottom Drawer). Dragging adds the vertical
// pixel delta to *deltaPx without feedback oscillation.
func (s *DragSplitter) LayoutHorizontal(gtx layout.Context, th *theme.Theme, deltaPx *int) layout.Dimensions {
	w := max(0, gtx.Constraints.Max.X)
	h := max(6, gtx.Dp(unit.Dp(6)))
	sz := image.Pt(w, h)
	if w == 0 {
		return layout.Dimensions{Size: sz}
	}

	s.handleEvents(gtx, false, deltaPx)

	if s.InvisibleIdle {
		if s.dragging || s.hovered {
			pillW := min(w, max(12, gtx.Dp(unit.Dp(36))))
			pillH := max(4, gtx.Dp(unit.Dp(4)))
			px := (w - pillW) / 2
			py := (h - pillH) / 2
			col := th.Pal.BgActive
			if col.A == 0 {
				col = th.Pal.BorderStrong
			}
			if s.dragging {
				col = th.Pal.AccentPrimary
			}
			r := pillH / 2
			paint.FillShape(gtx.Ops, col, clip.UniformRRect(image.Rect(px, py, px+pillW, py+pillH), r).Op(gtx.Ops))
		}
	} else {
		col := th.Pal.BorderSubtle
		barH := 1
		if s.dragging || s.hovered {
			col = th.Pal.AccentPrimary
			barH = 2
		}
		barY := (h - barH) / 2
		paint.FillShape(gtx.Ops, col, clip.Rect{
			Min: image.Pt(0, barY),
			Max: image.Pt(w, barY+barH),
		}.Op())
	}

	stack := clip.Rect{Max: sz}.Push(gtx.Ops)
	event.Op(gtx.Ops, s)
	pointer.CursorRowResize.Add(gtx.Ops)
	stack.Pop()

	return layout.Dimensions{Size: sz}
}

func (s *DragSplitter) handleEvents(gtx layout.Context, vertical bool, deltaPx *int) {
	var (
		hasDrag     bool
		dragDelta   int
		prevHovered = s.hovered
	)
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: s,
			Kinds:  pointer.Enter | pointer.Leave | pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		pos := pe.Position.Y
		if vertical {
			pos = pe.Position.X
		}
		switch pe.Kind {
		case pointer.Enter:
			s.hovered = true
		case pointer.Leave:
			s.hovered = false
		case pointer.Press:
			if !pe.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			if s.isDoubleClick(pe.Time, gtx.Now, pos) {
				s.hasLastClick = false
				s.dragging = false
				s.hasPID = false
				s.prevDelta = 0
				s.resetRequested = true
				if s.OnReset != nil {
					s.OnReset()
				}
				gtx.Execute(op.InvalidateCmd{})
				continue
			}
			s.hasLastClick = true
			s.lastClickTime = pe.Time
			s.lastClickWall = gtx.Now
			s.lastClickPos = pos
			s.dragging = true
			s.pid = pe.PointerID
			s.hasPID = true
			s.lastPos = pos
			s.prevDelta = 0
		case pointer.Drag:
			if !s.dragging || (s.hasPID && pe.PointerID != s.pid) {
				continue
			}
			if math.Abs(float64(pos-s.lastPos)) > 4 {
				s.hasLastClick = false
			}
			// Measure relative to the press-local coordinate minus the delta
			// already emitted on the previous frame (whose op.Offset shift
			// only takes effect on the router after this frame's layout).
			// Taking the latest drag event in a frame avoids double-counting
			// multiple coalesced events before re-layout.
			dragDelta = int(math.Round(float64(pos-s.lastPos))) - s.prevDelta
			hasDrag = true
		case pointer.Release, pointer.Cancel:
			if !s.hasPID || pe.PointerID == s.pid {
				s.dragging = false
				s.hasPID = false
				s.prevDelta = 0
			}
			if pe.Kind == pointer.Cancel {
				s.hovered = false
			}
		}
	}
	if s.hovered != prevHovered {
		gtx.Execute(op.InvalidateCmd{})
	}
	if hasDrag {
		s.prevDelta = dragDelta
		if dragDelta != 0 {
			if deltaPx != nil {
				*deltaPx += dragDelta
			}
			gtx.Execute(op.InvalidateCmd{})
		}
	} else {
		s.prevDelta = 0
	}
}

func (s *DragSplitter) isDoubleClick(evTime time.Duration, now time.Time, pos float32) bool {
	if !s.hasLastClick {
		return false
	}
	if math.Abs(float64(pos-s.lastClickPos)) > splitterDoubleClickMaxDist {
		return false
	}
	if evTime > 0 && s.lastClickTime > 0 {
		dt := evTime - s.lastClickTime
		return dt >= 0 && dt <= splitterDoubleClickInterval
	}
	if !now.IsZero() && !s.lastClickWall.IsZero() {
		dt := now.Sub(s.lastClickWall)
		return dt >= 0 && dt <= splitterDoubleClickInterval
	}
	return false
}
