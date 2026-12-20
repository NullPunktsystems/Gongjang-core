package workbench

import (
	"image"
	"image/color"
	"math"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

type dockState struct {
	spec          DockSpec
	sizeDp        int
	open          bool
	splitter      components.DragSplitter
	lastAppliedPx int
}

func newDockState(spec DockSpec, fallbackDefault, fallbackMin, fallbackMax int) dockState {
	minDp := spec.MinDp
	if minDp <= 0 {
		minDp = fallbackMin
	}
	maxDp := spec.MaxDp
	if maxDp <= 0 {
		maxDp = fallbackMax
	}
	if maxDp < minDp {
		maxDp = minDp
	}
	defDp := spec.DefaultDp
	if defDp <= 0 {
		defDp = fallbackDefault
	}
	defDp = clampInt(defDp, minDp, maxDp)
	norm := DockSpec{
		DefaultDp: defDp,
		MinDp:     minDp,
		MaxDp:     maxDp,
		Open:      spec.Open,
	}
	return dockState{
		spec:   norm,
		sizeDp: defDp,
		open:   spec.Open,
	}
}

func (d *dockState) setSizeDp(dp int) {
	d.sizeDp = clampInt(dp, d.spec.MinDp, d.spec.MaxDp)
}

// LeftOpen reports whether the left dock is expanded.
func (s *Shell) LeftOpen() bool { return s.left.open }

// SetLeftOpen expands or collapses the left dock while remembering its last expanded width.
func (s *Shell) SetLeftOpen(open bool) { s.left.open = open }

// ToggleLeft flips the left dock open/closed state and returns the new state.
func (s *Shell) ToggleLeft() bool {
	s.left.open = !s.left.open
	return s.left.open
}

// LeftWidthDp returns the remembered expanded width of the left dock in dp.
func (s *Shell) LeftWidthDp() int { return s.left.sizeDp }

// SetLeftWidthDp sets the left dock width in dp, clamped to [MinDp, MaxDp].
func (s *Shell) SetLeftWidthDp(dp int) { s.left.setSizeDp(dp) }

// RightOpen reports whether the right dock is expanded.
func (s *Shell) RightOpen() bool { return s.right.open }

// SetRightOpen expands or collapses the right dock while remembering its last expanded width.
func (s *Shell) SetRightOpen(open bool) { s.right.open = open }

// ToggleRight flips the right dock open/closed state and returns the new state.
func (s *Shell) ToggleRight() bool {
	s.right.open = !s.right.open
	return s.right.open
}

// RightWidthDp returns the remembered expanded width of the right dock in dp.
func (s *Shell) RightWidthDp() int { return s.right.sizeDp }

// SetRightWidthDp sets the right dock width in dp, clamped to [MinDp, MaxDp].
func (s *Shell) SetRightWidthDp(dp int) { s.right.setSizeDp(dp) }

// BottomOpen reports whether the bottom dock is expanded.
func (s *Shell) BottomOpen() bool { return s.bottom.open }

// SetBottomOpen expands or collapses the bottom dock while remembering its last expanded height.
func (s *Shell) SetBottomOpen(open bool) { s.bottom.open = open }

// ToggleBottom flips the bottom dock open/closed state and returns the new state.
func (s *Shell) ToggleBottom() bool {
	s.bottom.open = !s.bottom.open
	return s.bottom.open
}

// BottomHeightDp returns the remembered expanded height of the bottom dock in dp.
func (s *Shell) BottomHeightDp() int { return s.bottom.sizeDp }

// SetBottomHeightDp sets the bottom dock height in dp, clamped to [MinDp, MaxDp].
func (s *Shell) SetBottomHeightDp(dp int) { s.bottom.setSizeDp(dp) }

func (s *Shell) layoutDockWorkspace(
	gtx layout.Context,
	th *theme.Theme,
	frame Frame,
	originY int,
	metrics *LayoutMetrics,
) layout.Dimensions {
	totalW := gtx.Constraints.Max.X
	totalH := gtx.Constraints.Max.Y
	if totalW <= 0 || totalH <= 0 {
		return layout.Dimensions{Size: image.Pt(max(0, totalW), max(0, totalH))}
	}

	splitPx := max(6, gtx.Dp(unit.Dp(6)))
	showLeft := s.left.open && frame.Left != nil
	showRight := s.right.open && frame.Right != nil
	showBottom := s.bottom.open && frame.Bottom != nil

	leftPx, rightPx, centerW := s.computeHorizontalSplit(gtx, totalW, splitPx, showLeft, showRight)
	bottomPx, centerH := s.computeVerticalSplit(gtx, totalH, splitPx, showBottom)

	s.left.lastAppliedPx = leftPx
	s.right.lastAppliedPx = rightPx
	s.bottom.lastAppliedPx = bottomPx

	curX := 0
	if showLeft {
		if leftPx > 0 {
			metrics.LeftDock = image.Rect(curX, originY, curX+leftPx, originY+totalH)
			layoutFloatingDockPane(gtx, th, image.Pt(curX, 0), image.Pt(leftPx, totalH), layout.Inset{
				Top: unit.Dp(12), Bottom: unit.Dp(12), Left: unit.Dp(12), Right: unit.Dp(0),
			}, frame.Left)
			curX += leftPx
		}
		off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
		sgtx := gtx
		sgtx.Constraints = layout.Exact(image.Pt(splitPx, totalH))
		var delta int
		s.left.splitter.LayoutVertical(sgtx, th, &delta)
		off.Pop()
		if s.left.splitter.ResetRequested() {
			s.left.setSizeDp(s.left.spec.DefaultDp)
			gtx.Execute(op.InvalidateCmd{})
		} else if delta != 0 {
			s.applyLeftDrag(gtx, delta, totalW, splitPx, showRight)
		}
		curX += splitPx
	}

	// Center column: Center Canvas above optional Bottom Dock.
	centerX := curX
	if centerW > 0 {
		if centerH > 0 {
			metrics.Center = image.Rect(centerX, originY, centerX+centerW, originY+centerH)
			layoutDockPane(gtx, th, image.Pt(centerX, 0), image.Pt(centerW, centerH), th.Pal.BgCanvas, frame.Center)
		}
		if showBottom {
			splitY := centerH
			off := op.Offset(image.Pt(centerX, splitY)).Push(gtx.Ops)
			sgtx := gtx
			sgtx.Constraints = layout.Exact(image.Pt(centerW, splitPx))
			var delta int
			s.bottom.splitter.LayoutHorizontal(sgtx, th, &delta)
			off.Pop()
			if s.bottom.splitter.ResetRequested() {
				s.bottom.setSizeDp(s.bottom.spec.DefaultDp)
				gtx.Execute(op.InvalidateCmd{})
			} else if delta != 0 {
				s.applyBottomDrag(gtx, delta, totalH, splitPx)
			}
			botY := splitY + splitPx
			if bottomPx > 0 {
				metrics.BottomDock = image.Rect(centerX, originY+botY, centerX+centerW, originY+botY+bottomPx)
				layoutFloatingDockPane(gtx, th, image.Pt(centerX, botY), image.Pt(centerW, bottomPx), layout.Inset{
					Top: unit.Dp(0), Bottom: unit.Dp(12), Left: unit.Dp(4), Right: unit.Dp(4),
				}, frame.Bottom)
			}
		}
		curX += centerW
	}

	if showRight {
		off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
		sgtx := gtx
		sgtx.Constraints = layout.Exact(image.Pt(splitPx, totalH))
		var delta int
		s.right.splitter.LayoutVertical(sgtx, th, &delta)
		off.Pop()
		if s.right.splitter.ResetRequested() {
			s.right.setSizeDp(s.right.spec.DefaultDp)
			gtx.Execute(op.InvalidateCmd{})
		} else if delta != 0 {
			s.applyRightDrag(gtx, delta, totalW, splitPx, showLeft)
		}
		curX += splitPx
		if rightPx > 0 {
			metrics.RightDock = image.Rect(curX, originY, curX+rightPx, originY+totalH)
			layoutFloatingDockPane(gtx, th, image.Pt(curX, 0), image.Pt(rightPx, totalH), layout.Inset{
				Top: unit.Dp(12), Bottom: unit.Dp(12), Left: unit.Dp(0), Right: unit.Dp(12),
			}, frame.Right)
		}
	}

	return layout.Dimensions{Size: image.Pt(totalW, totalH)}
}

func (s *Shell) computeHorizontalSplit(gtx layout.Context, totalW, splitPx int, showLeft, showRight bool) (leftPx, rightPx, centerW int) {
	splitTotal := 0
	if showLeft {
		splitTotal += splitPx
	}
	if showRight {
		splitTotal += splitPx
	}
	minCenterPx := min(totalW, gtx.Dp(unit.Dp(s.minCenterWidthDp)))
	maxDocksPx := max(0, totalW-splitTotal-minCenterPx)

	if showLeft {
		leftPx = clampInt(
			gtx.Dp(unit.Dp(s.left.sizeDp)),
			gtx.Dp(unit.Dp(s.left.spec.MinDp)),
			gtx.Dp(unit.Dp(s.left.spec.MaxDp)),
		)
	}
	if showRight {
		rightPx = clampInt(
			gtx.Dp(unit.Dp(s.right.sizeDp)),
			gtx.Dp(unit.Dp(s.right.spec.MinDp)),
			gtx.Dp(unit.Dp(s.right.spec.MaxDp)),
		)
	}

	if leftPx+rightPx > maxDocksPx {
		switch {
		case showLeft && showRight:
			totalDesired := leftPx + rightPx
			if totalDesired > 0 {
				leftPx = (leftPx * maxDocksPx) / totalDesired
				rightPx = maxDocksPx - leftPx
			} else {
				leftPx, rightPx = 0, 0
			}
		case showLeft:
			leftPx = maxDocksPx
		case showRight:
			rightPx = maxDocksPx
		}
	}

	centerW = max(0, totalW-leftPx-rightPx-splitTotal)
	return leftPx, rightPx, centerW
}

func (s *Shell) computeVerticalSplit(gtx layout.Context, totalH, splitPx int, showBottom bool) (bottomPx, centerH int) {
	if !showBottom {
		return 0, totalH
	}
	minCenterPx := min(totalH, gtx.Dp(unit.Dp(s.minCenterHeightDp)))
	maxBottomPx := max(0, totalH-splitPx-minCenterPx)
	desired := clampInt(
		gtx.Dp(unit.Dp(s.bottom.sizeDp)),
		gtx.Dp(unit.Dp(s.bottom.spec.MinDp)),
		gtx.Dp(unit.Dp(s.bottom.spec.MaxDp)),
	)
	bottomPx = min(desired, maxBottomPx)
	centerH = max(0, totalH-splitPx-bottomPx)
	return bottomPx, centerH
}

func (s *Shell) applyLeftDrag(gtx layout.Context, deltaPx, totalW, splitPx int, showRight bool) {
	splitTotal := splitPx
	if showRight {
		splitTotal += splitPx
	}
	maxAvailPx := max(0, totalW-splitTotal-gtx.Dp(unit.Dp(s.minCenterWidthDp)))
	if showRight {
		maxAvailPx = max(0, maxAvailPx-s.right.lastAppliedPx)
	}
	nextPx := s.left.lastAppliedPx + deltaPx
	minPx := min(gtx.Dp(unit.Dp(s.left.spec.MinDp)), maxAvailPx)
	maxPx := min(gtx.Dp(unit.Dp(s.left.spec.MaxDp)), maxAvailPx)
	clampedPx := clampInt(nextPx, minPx, maxPx)
	s.left.setSizeDp(pxToDpRound(gtx, clampedPx))
}

func (s *Shell) applyRightDrag(gtx layout.Context, deltaPx, totalW, splitPx int, showLeft bool) {
	splitTotal := splitPx
	if showLeft {
		splitTotal += splitPx
	}
	maxAvailPx := max(0, totalW-splitTotal-gtx.Dp(unit.Dp(s.minCenterWidthDp)))
	if showLeft {
		maxAvailPx = max(0, maxAvailPx-s.left.lastAppliedPx)
	}
	// Dragging the right splitter left (negative deltaPx) grows the right dock.
	nextPx := s.right.lastAppliedPx - deltaPx
	minPx := min(gtx.Dp(unit.Dp(s.right.spec.MinDp)), maxAvailPx)
	maxPx := min(gtx.Dp(unit.Dp(s.right.spec.MaxDp)), maxAvailPx)
	clampedPx := clampInt(nextPx, minPx, maxPx)
	s.right.setSizeDp(pxToDpRound(gtx, clampedPx))
}

func (s *Shell) applyBottomDrag(gtx layout.Context, deltaPx, totalH, splitPx int) {
	maxAvailPx := max(0, totalH-splitPx-gtx.Dp(unit.Dp(s.minCenterHeightDp)))
	// Dragging the bottom splitter up (negative deltaPx) grows the bottom dock.
	nextPx := s.bottom.lastAppliedPx - deltaPx
	minPx := min(gtx.Dp(unit.Dp(s.bottom.spec.MinDp)), maxAvailPx)
	maxPx := min(gtx.Dp(unit.Dp(s.bottom.spec.MaxDp)), maxAvailPx)
	clampedPx := clampInt(nextPx, minPx, maxPx)
	s.bottom.setSizeDp(pxToDpRound(gtx, clampedPx))
}

func layoutFloatingDockPane(gtx layout.Context, th *theme.Theme, pos, size image.Point, margin layout.Inset, slot SlotFunc) {
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	off := op.Offset(pos).Push(gtx.Ops)
	cl := clip.Rect{Max: size}.Push(gtx.Ops)
	paint.FillShape(gtx.Ops, th.Pal.BgWindow, clip.Rect{Max: size}.Op())
	padL := gtx.Dp(margin.Left)
	padR := gtx.Dp(margin.Right)
	padT := gtx.Dp(margin.Top)
	padB := gtx.Dp(margin.Bottom)
	if padL+padR >= size.X {
		padL, padR = 0, 0
	}
	if padT+padB >= size.Y {
		padT, padB = 0, 0
	}
	innerSize := image.Pt(max(1, size.X-padL-padR), max(1, size.Y-padT-padB))
	innerOff := op.Offset(image.Pt(padL, padT)).Push(gtx.Ops)
	pgtx := gtx
	pgtx.Constraints = layout.Exact(innerSize)
	components.GlassSurface(pgtx, th, components.GlassOpts{
		Radius:         th.RadiusCADPanel,
		UseStyle:       true,
		Style:          components.GlassStyleFrosted,
		NoBorder:       true,
		BackdropOffset: image.Pt(pos.X+padL, pos.Y+padT),
	}, func(gtx layout.Context) layout.Dimensions {
		if slot != nil {
			sgtx := gtx
			sgtx.Constraints = layout.Exact(innerSize)
			slot(sgtx, th)
		}
		return layout.Dimensions{Size: innerSize}
	})
	innerOff.Pop()
	cl.Pop()
	off.Pop()
}

func layoutDockPane(gtx layout.Context, th *theme.Theme, pos, size image.Point, bg color.NRGBA, slot SlotFunc) {
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	off := op.Offset(pos).Push(gtx.Ops)
	cl := clip.Rect{Max: size}.Push(gtx.Ops)
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
	if slot != nil {
		pgtx := gtx
		pgtx.Constraints = layout.Exact(size)
		slot(pgtx, th)
	}
	cl.Pop()
	off.Pop()
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func pxToDpRound(gtx layout.Context, px int) int {
	scale := gtx.Metric.PxPerDp
	if scale <= 0 {
		return px
	}
	return int(math.Round(float64(px) / float64(scale)))
}
