package charts

import (
	"fmt"
	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/Gongjang-core/pkg/plot"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"image"
	"image/color"
	"math"
	"time"
)

// processChartPointerEvents registers the plotBox pointer hit area, drains pointer
// events for state, and returns the resolved hover & pin snaps for this frame.
func processChartPointerEvents(
	gtx layout.Context,
	state *State,
	spec plot.PlotSpec,
	lay plot.ComputedLayout,
	headerH int,
	plotBox image.Rectangle,
	palette []color.NRGBA,
) (hoverSnap, pinSnap SnapResult, hovering, pinned bool) {
	if state == nil {
		return SnapResult{}, SnapResult{}, false, false
	}

	// Hit area strictly inside plotBox so headers/toolbars remain unaffected.
	off := op.Offset(plotBox.Min).Push(gtx.Ops)
	area := clip.Rect{Max: plotBox.Size()}.Push(gtx.Ops)
	event.Op(gtx.Ops, state)
	pointer.CursorCrosshair.Add(gtx.Ops)

	// Drain pending pointer events before acquiring state.mu.
	var events []pointer.Event
	for {
		ev, ok := gtx.Event(chartPointerFilter(state))
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok {
			events = append(events, pe)
		}
	}
	area.Pop()
	off.Pop()

	state.mu.Lock()
	defer state.mu.Unlock()

	mapX, mapY := screenMappers(spec, lay, headerH)
	view := state.view
	if !state.viewActive {
		view = ViewRange{XMin: lay.XMin, XMax: lay.XMax, YMin: lay.YMin, YMax: lay.YMax}
	}
	xAxis := pixelAxis{px0: float64(mapX(lay.XMin)), px1: float64(mapX(lay.XMax))}
	yAxis := pixelAxis{px0: float64(mapY(lay.YMin)), px1: float64(mapY(lay.YMax))}
	viewChanged := false

	for _, pe := range events {
		chartPos := f32.Pt(pe.Position.X+float32(plotBox.Min.X), pe.Position.Y+float32(plotBox.Min.Y))
		switch pe.Kind {
		case pointer.Enter, pointer.Move:
			state.hovering = true
			state.hoverPos = chartPos
		case pointer.Drag:
			state.hovering = true
			state.hoverPos = chartPos
			if state.panning {
				dpx := float64(chartPos.X - state.panLast.X)
				dpy := float64(chartPos.Y - state.panLast.Y)
				state.panLast = chartPos
				if !spec.XAxis.LogScale {
					xAxis.lo, xAxis.hi = view.XMin, view.XMax
					d := -dpx * xAxis.dataPerPixel()
					view.XMin += d
					view.XMax += d
				}
				if !spec.YAxis.LogScale {
					yAxis.lo, yAxis.hi = view.YMin, view.YMax
					d := -dpy * yAxis.dataPerPixel()
					view.YMin += d
					view.YMax += d
				}
				viewChanged = true
			}
		case pointer.Leave, pointer.Cancel:
			state.hovering = false
			state.hoverSnap = SnapResult{}
			state.zoomFocused = false
			state.hasLastPrimaryClick = false
			if pe.Kind == pointer.Cancel {
				state.panning = false
			}
		case pointer.Scroll:
			ctrlHeld := pe.Modifiers.Contain(key.ModCtrl) || pe.Modifiers.Contain(key.ModCommand)
			if !ctrlHeld && !state.zoomFocused {
				continue
			}
			factor := scrollZoomFactor(pe.Scroll.Y)
			if factor == 1.0 {
				continue
			}
			if !spec.XAxis.LogScale {
				xAxis.lo, xAxis.hi = view.XMin, view.XMax
				view.XMin, view.XMax = zoomRange(view.XMin, view.XMax, xAxis.toData(float64(chartPos.X)), factor)
			}
			if !spec.YAxis.LogScale {
				yAxis.lo, yAxis.hi = view.YMin, view.YMax
				view.YMin, view.YMax = zoomRange(view.YMin, view.YMax, yAxis.toData(float64(chartPos.Y)), factor)
			}
			viewChanged = true
		case pointer.Release:
			state.panning = false
		case pointer.Press:
			if pe.Buttons.Contain(pointer.ButtonTertiary) {
				state.panning = true
				state.panLast = chartPos
				state.hasLastPrimaryClick = false
				continue
			}
			if pe.Buttons.Contain(pointer.ButtonSecondary) {
				state.pinned = false
				state.pinSnap = SnapResult{}
				state.hasLastPrimaryClick = false
				continue
			}
			if pe.Buttons.Contain(pointer.ButtonPrimary) {
				state.zoomFocused = true
				if state.isDoubleClick(pe.Time, gtx.Now, chartPos) {
					state.hasLastPrimaryClick = false
					if state.viewActive {
						state.viewActive = false
						state.view = ViewRange{}
						state.panning = false
						viewChanged = false
						gtx.Execute(op.InvalidateCmd{})
						continue
					}
				}
				state.hasLastPrimaryClick = true
				state.lastClickTime = pe.Time
				state.lastClickWall = gtx.Now
				state.lastClickPos = chartPos
				state.handlePrimaryPress(chartPos, spec, lay, headerH, palette)
			}
		}
	}

	if viewChanged && view.valid() {
		state.view = view
		state.viewActive = true
		gtx.Execute(op.InvalidateCmd{})
	}

	if state.pinned {
		state.pinSnap = resolvePinnedSnap(
			state.pinX, state.pinY, state.pinSeriesIdx, state.pinMonotonic,
			spec, lay, headerH, palette,
		)
	} else {
		state.pinSnap = SnapResult{}
	}

	if state.hovering {
		state.hoverSnap = snapToData(spec, lay, headerH, palette, state.hoverPos)
	} else {
		state.hoverSnap = SnapResult{}
	}

	return cloneSnap(state.hoverSnap), cloneSnap(state.pinSnap), state.hovering && state.hoverSnap.Valid, state.pinned && state.pinSnap.Valid
}

// handlePrimaryPress pins the snapped sample under the cursor, or unpins when the
// click lands on the current pin. Caller holds s.mu.
func (s *State) handlePrimaryPress(chartPos f32.Point, spec plot.PlotSpec, lay plot.ComputedLayout, headerH int, palette []color.NRGBA) {
	clickSnap := snapToData(spec, lay, headerH, palette, chartPos)
	if !clickSnap.Valid {
		return
	}
	if s.pinned {
		curPin := resolvePinnedSnap(s.pinX, s.pinY, s.pinSeriesIdx, s.pinMonotonic, spec, lay, headerH, palette)
		if curPin.Valid {
			dist := math.Hypot(float64(chartPos.X-curPin.ScreenX), float64(chartPos.Y-curPin.ScreenY))
			sameMonotonic := clickSnap.Monotonic && curPin.Monotonic && math.Abs(clickSnap.AnchorX-curPin.AnchorX) <= 1e-9
			if dist <= pinUnpinRadiusPx || (sameMonotonic && dist <= pinUnpinRadiusPx*1.5) {
				s.pinned = false
				s.pinSnap = SnapResult{}
				return
			}
		}
	}
	primaryIdx := 0
	if len(clickSnap.Points) > 0 {
		primaryIdx = clickSnap.Points[0].SeriesIdx
		for _, pt := range clickSnap.Points {
			if pt.ScreenX == clickSnap.ScreenX && pt.ScreenY == clickSnap.ScreenY {
				primaryIdx = pt.SeriesIdx
				break
			}
		}
	}
	s.pinned = true
	s.pinX = clickSnap.AnchorX
	s.pinY = clickSnap.AnchorY
	s.pinSeriesIdx = primaryIdx
	s.pinMonotonic = clickSnap.Monotonic
	s.pinSnap = clickSnap
}

// drawInteractiveOverlay paints crosshairs, snapped markers, pin reticle,
// delta connector, and edge-clamped tooltip card.
func drawInteractiveOverlay(
	gtx layout.Context,
	th *theme.Theme,
	spec plot.PlotSpec,
	plotBox image.Rectangle,
	hoverSnap, pinSnap SnapResult,
	hovering, pinned bool,
) {
	if !hovering && !pinned {
		return
	}

	pinAccent := th.Pal.SelectionCAD
	crosshairCol := th.Pal.TextMuted
	crosshairCol.A = 0x99
	pinLineCol := pinAccent
	pinLineCol.A = 0xAA

	plotClip := clip.Rect(plotBox).Push(gtx.Ops)

	if pinned && pinSnap.Valid {
		drawCrosshair(gtx.Ops, pinLineCol, plotBox, pinSnap.ScreenX, pinSnap.ScreenY)
	}
	if hovering && hoverSnap.Valid {
		drawCrosshair(gtx.Ops, crosshairCol, plotBox, hoverSnap.ScreenX, hoverSnap.ScreenY)
	}

	// Connecting vector from pin to hover while measuring a delta.
	if pinned && hovering && pinSnap.Valid && hoverSnap.Valid {
		connCol := pinAccent
		connCol.A = 0x88
		var cp clip.Path
		cp.Begin(gtx.Ops)
		cp.MoveTo(f32.Pt(pinSnap.ScreenX, pinSnap.ScreenY))
		cp.LineTo(f32.Pt(hoverSnap.ScreenX, hoverSnap.ScreenY))
		paint.FillShape(gtx.Ops, connCol, clip.Stroke{Path: cp.End(), Width: 1.2}.Op())
	}

	if hovering && hoverSnap.Valid {
		for _, pt := range hoverSnap.Points {
			drawSnappedRing(gtx.Ops, pt.ScreenX, pt.ScreenY, pt.Color, th.Pal.BgCanvas)
		}
	}
	if pinned && pinSnap.Valid {
		drawPinReticle(gtx.Ops, pinSnap.ScreenX, pinSnap.ScreenY, pinAccent, th.Pal.BgCanvas)
	}

	plotClip.Pop()

	if hovering && hoverSnap.Valid {
		var delta DeltaMeasurement
		if pinned && pinSnap.Valid {
			delta = ComputeDelta(pinSnap, hoverSnap)
		}
		drawTooltipCard(gtx, th, spec, plotBox, hoverSnap, false, delta)
	} else if pinned && pinSnap.Valid {
		drawTooltipCard(gtx, th, spec, plotBox, pinSnap, true, DeltaMeasurement{})
	}
}

func drawCrosshair(ops *op.Ops, col color.NRGBA, plotBox image.Rectangle, sx, sy float32) {
	x := int(math.Round(float64(sx)))
	y := int(math.Round(float64(sy)))
	if x >= plotBox.Min.X && x <= plotBox.Max.X {
		fillRect(ops, col, image.Rect(x, plotBox.Min.Y, x+1, plotBox.Max.Y))
	}
	if y >= plotBox.Min.Y && y <= plotBox.Max.Y {
		fillRect(ops, col, image.Rect(plotBox.Min.X, y, plotBox.Max.X, y+1))
	}
}

func drawSnappedRing(ops *op.Ops, cx, cy float32, ringCol, fillCol color.NRGBA) {
	ix, iy := int(math.Round(float64(cx))), int(math.Round(float64(cy)))
	const rOuter = 5
	const rInner = 3
	paint.FillShape(ops, ringCol, clip.Ellipse{
		Min: image.Pt(ix-rOuter, iy-rOuter),
		Max: image.Pt(ix+rOuter, iy+rOuter),
	}.Op(ops))
	paint.FillShape(ops, fillCol, clip.Ellipse{
		Min: image.Pt(ix-rInner, iy-rInner),
		Max: image.Pt(ix+rInner, iy+rInner),
	}.Op(ops))
}

func drawPinReticle(ops *op.Ops, cx, cy float32, accent, bg color.NRGBA) {
	fillDiamond(ops, cx, cy, 6.0, accent)
	fillDiamond(ops, cx, cy, 2.4, bg)
}

func fillDiamond(ops *op.Ops, cx, cy, r float32, col color.NRGBA) {
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(f32.Pt(cx, cy-r))
	p.LineTo(f32.Pt(cx+r, cy))
	p.LineTo(f32.Pt(cx, cy+r))
	p.LineTo(f32.Pt(cx-r, cy))
	p.Close()
	paint.FillShape(ops, col, clip.Outline{Path: p.End()}.Op())
}

func drawTooltipCard(
	gtx layout.Context,
	th *theme.Theme,
	spec plot.PlotSpec,
	plotBox image.Rectangle,
	snap SnapResult,
	isPinOnly bool,
	delta DeltaMeasurement,
) {
	if !snap.Valid || len(snap.Points) == 0 {
		return
	}

	xLabel := spec.XAxis.Label
	if xLabel == "" {
		xLabel = "X"
	}
	headerTxt := fmt.Sprintf("%s: %s", xLabel, formatAxisValue(snap.AnchorX, spec.XAxis))
	if isPinOnly {
		headerTxt = "PIN · " + headerTxt
	}

	type rowItem struct {
		col   color.NRGBA
		label string
		val   string
	}
	visibleCount := min(len(snap.Points), maxTooltipSeries)
	rows := make([]rowItem, 0, visibleCount)
	for _, pt := range snap.Points[:visibleCount] {
		rows = append(rows, rowItem{
			col:   pt.Color,
			label: truncateRunes(pt.SeriesName, 20),
			val:   formatSeriesY(pt.Y, pt.SeriesName, spec.YAxis),
		})
	}
	overflowTxt := ""
	if len(snap.Points) > maxTooltipSeries {
		overflowTxt = fmt.Sprintf("+%d more", len(snap.Points)-maxTooltipSeries)
	}

	deltaLine1, deltaLine2 := "", ""
	if delta.Valid {
		dxUnit, dyUnit := "", ""
		if spec.XAxis.Unit != "" {
			dxUnit = " " + spec.XAxis.Unit
		}
		if spec.YAxis.Unit != "" {
			dyUnit = " " + spec.YAxis.Unit
		}
		deltaLine1 = fmt.Sprintf("ΔX %s%s  ΔY %s%s", formatDelta(delta.DX), dxUnit, formatDelta(delta.DY), dyUnit)
		if delta.HasSlope {
			deltaLine2 = fmt.Sprintf("Slope ΔY/ΔX: %s", formatDelta(delta.Slope))
		}
	}

	padX := gtx.Dp(unit.Dp(8))
	padY := gtx.Dp(unit.Dp(6))
	rowH := gtx.Dp(unit.Dp(17))
	headerH := gtx.Dp(unit.Dp(18))
	swatchW := gtx.Dp(unit.Dp(10))
	colGap := gtx.Dp(unit.Dp(10))

	contentW := measureTextWidth(gtx, th, headerTxt, unit.Sp(12.5))
	for _, r := range rows {
		w := swatchW + measureTextWidth(gtx, th, r.label, unit.Sp(12)) + colGap + measureTextWidth(gtx, th, r.val, unit.Sp(12))
		contentW = max(contentW, w)
	}
	for _, extra := range []string{overflowTxt, deltaLine1, deltaLine2} {
		if extra != "" {
			contentW = max(contentW, measureTextWidth(gtx, th, extra, unit.Sp(12)))
		}
	}

	availW := plotBox.Dx() - 8
	availH := plotBox.Dy() - 8
	if availW < 40 || availH < 24 {
		return
	}
	tipW := min(contentW+padX*2, availW)
	tipH := padY*2 + headerH + len(rows)*rowH
	if overflowTxt != "" {
		tipH += rowH
	}
	if deltaLine1 != "" {
		tipH += gtx.Dp(unit.Dp(6)) + rowH
		if deltaLine2 != "" {
			tipH += rowH
		}
	}
	tipH = min(tipH, availH)

	anchorPt := image.Pt(int(math.Round(float64(snap.ScreenX))), int(math.Round(float64(snap.ScreenY))))
	rect := clampTooltipRect(anchorPt, image.Pt(tipW, tipH), plotBox)
	if rect.Empty() {
		return
	}

	// Tooltip surface: floating iOS-26 Liquid Glass card (th.RadiusCard / 14dp).
	off := op.Offset(rect.Min).Push(gtx.Ops)
	tgtx := gtx
	tgtx.Constraints = layout.Exact(rect.Size())
	components.GlassSurface(tgtx, th, components.GlassOpts{
		Radius:   th.RadiusCard,
		Elevated: true,
	}, func(gtx layout.Context) layout.Dimensions {
		localRect := image.Rectangle{Max: rect.Size()}
		if isPinOnly || delta.Valid {
			barCol := th.Pal.SelectionCAD
			barCol.A = 160
			r := min(gtx.Dp(th.RadiusCard), min(localRect.Dx(), localRect.Dy())/2)
			if r <= 0 {
				r = min(gtx.Dp(unit.Dp(14)), min(localRect.Dx(), localRect.Dy())/2)
			}
			rr := clip.UniformRRect(localRect, r)
			paint.FillShape(gtx.Ops, barCol, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1.2}.Op())
		}

		curY := padY
		xLeft := padX
		xRight := localRect.Max.X - padX

		headerCol := th.Pal.TextPrimary
		if isPinOnly {
			headerCol = th.Pal.SelectionCAD
		}
		drawTextAt(gtx, th, headerTxt, xLeft, curY, unit.Sp(12.5), headerCol)
		curY += headerH

		swSize := gtx.Dp(unit.Dp(6))
		for _, r := range rows {
			swY := curY + max(1, (rowH-swSize)/2-1)
			fillRect(gtx.Ops, r.col, image.Rect(xLeft, swY, xLeft+swSize, swY+swSize))
			vw := measureTextWidth(gtx, th, r.val, unit.Sp(12))
			valX := max(xLeft+swatchW+4, xRight-vw)
			if labelMaxX := max(xLeft+swatchW, valX-4); labelMaxX > xLeft+swatchW {
				lblClip := clip.Rect{
					Min: image.Pt(xLeft+swatchW, curY),
					Max: image.Pt(labelMaxX, curY+rowH),
				}.Push(gtx.Ops)
				drawTextAt(gtx, th, r.label, xLeft+swatchW, curY, unit.Sp(12), th.Pal.TextSecondary)
				lblClip.Pop()
			}
			drawTextAt(gtx, th, r.val, valX, curY, unit.Sp(12), th.Pal.TextPrimary)
			curY += rowH
		}
		if overflowTxt != "" {
			drawTextAt(gtx, th, overflowTxt, xLeft, curY, unit.Sp(12), th.Pal.TextMuted)
			curY += rowH
		}

		if deltaLine1 != "" {
			divY := curY + gtx.Dp(unit.Dp(2))
			fillRect(gtx.Ops, th.Pal.BorderSubtle, image.Rect(xLeft, divY, xRight, divY+1))
			curY += gtx.Dp(unit.Dp(6))
			drawTextAt(gtx, th, deltaLine1, xLeft, curY, unit.Sp(12), th.Pal.TextPrimary)
			curY += rowH
			if deltaLine2 != "" {
				drawTextAt(gtx, th, deltaLine2, xLeft, curY, unit.Sp(12), th.Pal.TextSecondary)
			}
		}
		return layout.Dimensions{Size: rect.Size()}
	})
	off.Pop()
}

// isDoubleClick reports whether a primary press at (evTime, now, pos) completes
// a double-click relative to the previous primary press. Caller holds s.mu.
func (s *State) isDoubleClick(evTime time.Duration, now time.Time, pos f32.Point) bool {
	if !s.hasLastPrimaryClick {
		return false
	}
	dist := math.Hypot(float64(pos.X-s.lastClickPos.X), float64(pos.Y-s.lastClickPos.Y))
	if dist > doubleClickMaxDistPx {
		return false
	}
	if evTime > 0 && s.lastClickTime > 0 {
		dt := evTime - s.lastClickTime
		return dt >= 0 && dt <= doubleClickMaxInterval
	}
	if !now.IsZero() && !s.lastClickWall.IsZero() {
		dt := now.Sub(s.lastClickWall)
		return dt >= 0 && dt <= doubleClickMaxInterval
	}
	return false
}

// drawResetZoomPill renders a compact interactive "Reset Zoom" pill in the
// top-right corner of plotBox whenever a pan/zoom view is active.
func drawResetZoomPill(gtx layout.Context, th *theme.Theme, state *State, plotBox image.Rectangle) {
	if state == nil || th == nil || plotBox.Dx() < 110 || plotBox.Dy() < 36 {
		return
	}
	if _, active := state.View(); !active {
		return
	}

	const pillLabel = "Reset Zoom"
	padX := gtx.Dp(unit.Dp(8))
	pillH := gtx.Dp(unit.Dp(22))
	textW := measureTextWidth(gtx, th, pillLabel, unit.Sp(12))
	pillW := min(textW+padX*2, plotBox.Dx()-12)
	if pillW <= 0 || pillH <= 0 {
		return
	}

	margin := gtx.Dp(unit.Dp(6))
	pos := image.Pt(plotBox.Max.X-pillW-margin, plotBox.Min.Y+margin)
	if pos.X < plotBox.Min.X+2 {
		pos.X = plotBox.Min.X + 2
	}

	off := op.Offset(pos).Push(gtx.Ops)
	pgtx := gtx
	pgtx.Constraints = layout.Exact(image.Pt(pillW, pillH))

	clicked := false
	for state.resetZoomClk.Clicked(pgtx) {
		clicked = true
	}

	state.resetZoomClk.Layout(pgtx, func(gtx layout.Context) layout.Dimensions {
		state.resetZoomClk.Update(gtx)
		hovered := state.resetZoomClk.Hovered()
		if hovered != state.resetZoomHovered {
			state.resetZoomHovered = hovered
			gtx.Execute(op.InvalidateCmd{})
		}
		rect := image.Rect(0, 0, pillW, pillH)
		return components.GlassSurface(gtx, th, components.GlassOpts{
			Radius:   th.RadiusPill,
			Elevated: true,
			Hovered:  hovered,
		}, func(gtx layout.Context) layout.Dimensions {
			st := clip.Rect(rect).Push(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			st.Pop()

			txtX := max(padX/2, (pillW-textW)/2)
			txtY := max(1, (pillH-gtx.Dp(unit.Dp(14)))/2)
			drawTextAt(gtx, th, pillLabel, txtX, txtY, unit.Sp(12), th.Pal.TextPrimary)
			return layout.Dimensions{Size: image.Pt(pillW, pillH)}
		})
	})
	off.Pop()

	if clicked {
		state.ResetView()
		gtx.Execute(op.InvalidateCmd{})
	}
}
