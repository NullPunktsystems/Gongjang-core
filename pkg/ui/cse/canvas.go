package cse

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func (e *Editor) layoutInteractiveCanvas(gtx layout.Context, th *theme.Theme, sIdx int, sec Section) layout.Dimensions {
	sz := gtx.Constraints.Max
	if sz.X < 60 || sz.Y < 60 {
		return layout.Dimensions{Size: sz}
	}

	cx := float32(sz.X) * 0.5
	cy := float32(sz.Y) * 0.48
	maxHalf := math.Max(math.Max(sec.Width, sec.Height)*0.5, 0.08)
	for _, pt := range sec.ContourYZ {
		maxHalf = math.Max(maxHalf, math.Max(math.Abs(pt[0]), math.Abs(pt[1])))
	}
	maxHalf *= 1.46
	pxPerM := float64(min(sz.X, sz.Y)) * 0.38 / maxHalf
	if e.dragVert >= 0 && e.dragPxPerM > 0 {
		pxPerM = e.dragPxPerM
	}

	toScreen := func(yM, zM float64) f32.Point {
		return f32.Pt(cx+float32(yM*pxPerM), cy-float32(zM*pxPerM))
	}
	toModel := func(pt f32.Point) (float64, float64) {
		return float64(pt.X-cx) / pxPerM, float64(cy-pt.Y) / pxPerM
	}

	open, startDeg, endDeg := sec.EffectiveOpenArc()
	contourPts := ContourPoints(sec, e.vertexCount())
	verts := make([]f32.Point, len(contourPts))
	for i, pt := range contourPts {
		verts[i] = toScreen(pt[0], pt[1])
	}

	area := clip.Rect{Max: sz}.Push(gtx.Ops)
	event.Op(gtx.Ops, &e.canvasTag)
	for {
		ev, ok := gtx.Event(key.FocusFilter{Target: &e.canvasTag})
		if !ok {
			break
		}
		if fe, ok := ev.(key.FocusEvent); ok && e.focused != fe.Focus {
			e.focused = fe.Focus
			if e.cb.OnFocusChange != nil {
				e.cb.OnFocusChange(fe.Focus)
			}
		}
	}
	if e.focused {
		for {
			ev, ok := gtx.Event(
				key.Filter{Focus: &e.canvasTag, Name: key.NameDeleteForward},
				key.Filter{Focus: &e.canvasTag, Name: key.NameDeleteBackward},
			)
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press && ke.Modifiers == 0 {
				if e.DeleteSelectedVertices() {
					sec = e.currentSection(sIdx)
				}
			}
		}
	}
	dragMoved := false
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &e.canvasTag,
			Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Move,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		yM, zM := toModel(pe.Position)
		e.cursorYM, e.cursorZM, e.cursorValid = yM, zM, true

		switch pe.Kind {
		case pointer.Move:
			hv := nearestVertex(verts, pe.Position, 16)
			if e.hoverVert != hv {
				e.hoverVert = hv
				if e.cb.OnVertexFocus != nil {
					e.cb.OnVertexFocus(e.activeVert, e.hoverVert)
				}
			}
		case pointer.Press:
			gtx.Execute(key.FocusCmd{Tag: &e.canvasTag})
			hit := nearestVertex(verts, pe.Position, 18)
			e.dragVert = hit
			e.hoverVert = hit
			e.activeVert = hit
			if e.cb.OnVertexFocus != nil {
				e.cb.OnVertexFocus(e.activeVert, e.hoverVert)
			}
			if e.selectedVerts == nil {
				e.selectedVerts = make(map[int]bool)
			}
			if hit >= 0 {
				deselected := false
				if pe.Modifiers.Contain(key.ModShift) {
					if e.selectedVerts[hit] {
						delete(e.selectedVerts, hit)
						deselected = true
					} else {
						e.selectedVerts[hit] = true
					}
				} else if !e.selectedVerts[hit] {
					clear(e.selectedVerts)
					e.selectedVerts[hit] = true
				}
				e.marqueeActive = false
				if deselected {
					e.resetDragState()
				} else {
					e.dragPartners = captureMirrorPartners(contourPts, hit, sec.OffsetY)
					e.dragStartPts = make([][2]float64, len(contourPts))
					copy(e.dragStartPts, contourPts)
					e.dragMultiPartners = make(map[int]MirrorPartners, len(e.selectedVerts))
					for idx := range e.selectedVerts {
						if idx >= 0 && idx < len(contourPts) {
							e.dragMultiPartners[idx] = captureMirrorPartners(contourPts, idx, sec.OffsetY)
						}
					}
					e.dragPxPerM = pxPerM
					e.dragStaIdx = sIdx
					e.dragOrigSec = sec.Clone()
					e.dragCurSec = sec.Clone()
					e.dragDirty = false
					if e.pendingSec != nil {
						cp := e.pendingSec.Clone()
						e.dragOrigPending = &cp
					} else {
						e.dragOrigPending = nil
					}
				}
			} else {
				e.dragPartners = MirrorPartners{XIdx: -1, YIdx: -1, XYIdx: -1}
				e.dragStartPts = nil
				e.dragMultiPartners = nil
				if !pe.Modifiers.Contain(key.ModShift) {
					clear(e.selectedVerts)
				}
				e.marqueeActive = true
				e.marqueeStart = pe.Position
				e.marqueeCurrent = pe.Position
			}
		case pointer.Drag:
			if e.dragVert >= 0 {
				altHeld := pe.Modifiers.Contain(key.ModAlt)
				var updated Section
				if len(e.selectedVerts) > 1 && e.selectedVerts[e.dragVert] {
					selectedSlice := e.sortedSelectedVerts(len(e.dragStartPts))
					updated = ApplyMultiVertexDrag(
						e.dragOrigSec,
						e.dragVert,
						selectedSlice,
						e.dragStartPts,
						yM,
						zM,
						e.xMirror && !altHeld,
						e.yMirror && !altHeld,
						e.dragMultiPartners,
					)
				} else {
					vertCount := len(e.dragStartPts)
					if vertCount < 3 {
						vertCount = e.vertexCount()
					}
					updated = applyVertexDragWithCount(
						e.dragOrigSec,
						e.dragVert,
						yM,
						zM,
						e.xMirror && !altHeld,
						e.yMirror && !altHeld,
						&e.dragPartners,
						vertCount,
					)
				}
				sec = updated
				e.dragCurSec = updated.Clone()
				e.dragDirty = true
				dragMoved = true
			} else if e.marqueeActive {
				e.marqueeCurrent = pe.Position
			}
		case pointer.Release:
			if e.marqueeActive {
				minX := min(e.marqueeStart.X, e.marqueeCurrent.X)
				maxX := max(e.marqueeStart.X, e.marqueeCurrent.X)
				minY := min(e.marqueeStart.Y, e.marqueeCurrent.Y)
				maxY := max(e.marqueeStart.Y, e.marqueeCurrent.Y)
				if maxX-minX > 4 || maxY-minY > 4 {
					if e.selectedVerts == nil {
						e.selectedVerts = make(map[int]bool)
					}
					for i, pt := range verts {
						if pt.X >= minX && pt.X <= maxX && pt.Y >= minY && pt.Y <= maxY {
							e.selectedVerts[i] = true
						}
					}
				}
				e.marqueeActive = false
			}
			if e.dragVert >= 0 {
				dragMoved = false
				if e.autoApply {
					if e.dragDirty {
						e.commitStation(e.dragStaIdx, e.dragCurSec, "Sculpt Cross-Section")
					}
				} else if e.dragDirty {
					cp := e.dragCurSec.Clone()
					e.pendingSec = &cp
				}
			}
			e.resetDragState()
		case pointer.Cancel:
			e.marqueeActive = false
			if e.dragVert >= 0 {
				dragMoved = false
				if !e.autoApply {
					e.pendingSec = e.dragOrigPending
				} else {
					if e.dragStaIdx >= 0 && e.dragStaIdx < len(e.sections) {
						e.sections[e.dragStaIdx] = e.dragOrigSec.Clone()
					}
					if e.cb.OnCancelPreview != nil {
						e.cb.OnCancelPreview()
					} else if e.cb.OnPreview != nil {
						e.cb.OnPreview(e.dragStaIdx, e.dragOrigSec.Clone())
					}
				}
				sec = e.dragOrigSec.Clone()
			}
			e.resetDragState()
		}
	}

	if dragMoved && e.dragVert >= 0 {
		if e.autoApply {
			e.previewStation(e.dragStaIdx, e.dragCurSec)
		} else {
			cp := e.dragCurSec.Clone()
			e.pendingSec = &cp
		}
	}

	// Background & neutral CAD drafting gridlines.
	bgCol := th.Pal.BgCanvas
	gridCol := th.Pal.BorderSubtle
	contourCol := th.Pal.TextPrimary
	vAxisCol := th.Pal.AxisZ
	hAxisCol := th.Pal.AxisX

	rect := image.Rect(0, 0, sz.X, sz.Y)
	paint.FillShape(gtx.Ops, bgCol, clip.Rect(rect).Op())

	gridStepPx := float32(math.Max(18, pxPerM*0.25))
	var grid clip.Path
	grid.Begin(gtx.Ops)
	for x := cx; x < float32(sz.X); x += gridStepPx {
		grid.MoveTo(f32.Pt(x, 0))
		grid.LineTo(f32.Pt(x, float32(sz.Y)))
	}
	for x := cx - gridStepPx; x > 0; x -= gridStepPx {
		grid.MoveTo(f32.Pt(x, 0))
		grid.LineTo(f32.Pt(x, float32(sz.Y)))
	}
	for y := cy; y < float32(sz.Y); y += gridStepPx {
		grid.MoveTo(f32.Pt(0, y))
		grid.LineTo(f32.Pt(float32(sz.X), y))
	}
	for y := cy - gridStepPx; y > 0; y -= gridStepPx {
		grid.MoveTo(f32.Pt(0, y))
		grid.LineTo(f32.Pt(float32(sz.X), y))
	}
	paint.FillShape(gtx.Ops, gridCol, clip.Stroke{Path: grid.End(), Width: 1}.Op())

	// Vertical (Y=0) & horizontal (Z=0) symmetry centerlines.
	var vAxis clip.Path
	vAxis.Begin(gtx.Ops)
	vAxis.MoveTo(f32.Pt(cx, 0))
	vAxis.LineTo(f32.Pt(cx, float32(sz.Y)))
	paint.FillShape(gtx.Ops, vAxisCol, clip.Stroke{Path: vAxis.End(), Width: 1.25}.Op())

	var hAxis clip.Path
	hAxis.Begin(gtx.Ops)
	hAxis.MoveTo(f32.Pt(0, cy))
	hAxis.LineTo(f32.Pt(float32(sz.X), cy))
	paint.FillShape(gtx.Ops, hAxisCol, clip.Stroke{Path: hAxis.End(), Width: 1.25}.Op())

	// Orientation axis tags: TOP (+Z), BTM (-Z), L (-Y), R (+Y).
	drawAxisTag := func(txt string, px, py int) {
		m := op.Record(gtx.Ops)
		agtx := gtx
		agtx.Constraints.Min = image.Point{}
		agtx.Constraints.Max = image.Pt(sz.X-8, gtx.Dp(unit.Dp(18)))
		d := layout.Inset{Left: unit.Dp(3), Right: unit.Dp(3)}.Layout(agtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, txt)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.Color = th.Pal.TextMuted
			lbl.MaxLines = 1
			return lbl.Layout(gtx)
		})
		c := m.Stop()
		lx := clampInt(px, 4, max(4, sz.X-d.Size.X-4))
		ly := clampInt(py, 4, max(4, sz.Y-d.Size.Y-4))
		st := op.Offset(image.Pt(lx, ly)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, bgCol, clip.UniformRRect(image.Rect(0, 0, d.Size.X, d.Size.Y), gtx.Dp(unit.Dp(1))).Op(gtx.Ops))
		c.Add(gtx.Ops)
		st.Pop()
	}
	drawAxisTag("TOP (+Z)", int(cx)+6, 4)
	drawAxisTag("BTM (-Z)", int(cx)+6, sz.Y-gtx.Dp(unit.Dp(22)))
	drawAxisTag("L (-Y)", 6, int(cy)-gtx.Dp(unit.Dp(18)))
	drawAxisTag("R (+Y)", sz.X-gtx.Dp(unit.Dp(54)), int(cy)-gtx.Dp(unit.Dp(18)))

	// Square precision origin reticle (industrial CAD crosshair).
	for _, rad := range []int{5, 10} {
		rBox := image.Rect(int(cx)-rad, int(cy)-rad, int(cx)+rad, int(cy)+rad)
		paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rBox).Path(), Width: 1}.Op())
	}

	// Recompute contour points if drag mutated sec.
	open, startDeg, endDeg = sec.EffectiveOpenArc()
	contourPts = ContourPoints(sec, e.vertexCount())
	verts = make([]f32.Point, len(contourPts))
	for i, pt := range contourPts {
		verts[i] = toScreen(pt[0], pt[1])
	}

	// Cross-section contour polyline.
	var ring clip.Path
	ring.Begin(gtx.Ops)
	if len(sec.ContourYZ) >= 3 {
		for i, pt := range verts {
			if i == 0 {
				ring.MoveTo(pt)
			} else {
				ring.LineTo(pt)
			}
		}
		if !open {
			ring.Close()
		}
	} else {
		const smoothN = 64
		startRad := startDeg * math.Pi / 180.0
		endRad := endDeg * math.Pi / 180.0
		for i := 0; i <= smoothN; i++ {
			var thAng float64
			if open {
				thAng = startRad + (endRad-startRad)*float64(i)/smoothN
			} else {
				thAng = 2.0 * math.Pi * float64(i) / smoothN
			}
			y, z := EvaluatePoint(sec, thAng)
			pt := toScreen(y, z)
			if i == 0 {
				ring.MoveTo(pt)
			} else {
				ring.LineTo(pt)
			}
		}
		if !open {
			ring.Close()
		}
	}
	paint.FillShape(gtx.Ops, contourCol, clip.Stroke{Path: ring.End(), Width: 1.8}.Op())

	// Draw numbered square CAD control-point handles.
	highlightCol := th.Pal.AccentPrimary
	endCapCol := th.Pal.StatusCaution
	labelStride := 1
	if len(verts) > 20 {
		labelStride = 2
	}
	for i, pt := range verts {
		r := 3
		handleCol := contourCol
		if open && (i == 0 || i == len(verts)-1) {
			r = 4
			handleCol = endCapCol
		}
		if i == e.dragVert || e.selectedVerts[i] || e.activeVert == i {
			r = 5
			handleCol = highlightCol
		} else if i == e.hoverVert {
			r = 4
			handleCol = highlightCol
		}
		handleBox := image.Rect(int(pt.X)-r, int(pt.Y)-r, int(pt.X)+r, int(pt.Y)+r)
		paint.FillShape(gtx.Ops, handleCol, clip.Rect(handleBox).Op())

		if i%labelStride != 0 && i != e.dragVert && i != e.hoverVert && !(open && i == len(verts)-1) {
			continue
		}

		dx := pt.X - cx
		dy := pt.Y - cy
		dist := float32(math.Hypot(float64(dx), float64(dy)))
		if dist < 1 {
			dist = 1
		}
		radOff := float32(gtx.Dp(unit.Dp(18)))
		numMacro := op.Record(gtx.Ops)
		lgtx := gtx
		lgtx.Constraints.Min = image.Point{}
		lgtx.Constraints.Max = image.Pt(gtx.Dp(unit.Dp(26)), gtx.Dp(unit.Dp(18)))
		numDims := layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(lgtx, func(gtx layout.Context) layout.Dimensions {
			numLbl := material.Body2(th.Mat, fmt.Sprintf("%d", i))
			numLbl.TextSize = unit.Sp(12)
			numLbl.Color = th.Pal.TextSecondary
			if i == e.dragVert || i == e.hoverVert {
				numLbl.Color = highlightCol
				numLbl.Font.Weight = font.Bold
			}
			return numLbl.Layout(gtx)
		})
		numCall := numMacro.Stop()
		lx := int(pt.X+dx/dist*radOff) - numDims.Size.X/2
		ly := int(pt.Y+dy/dist*radOff) - numDims.Size.Y/2
		lx = clampInt(lx, 4, max(4, sz.X-numDims.Size.X-4))
		ly = clampInt(ly, 4, max(4, sz.Y-numDims.Size.Y-gtx.Dp(unit.Dp(26))))
		off := op.Offset(image.Pt(lx, ly)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, bgCol, clip.UniformRRect(image.Rect(0, 0, numDims.Size.X, numDims.Size.Y), gtx.Dp(unit.Dp(1))).Op(gtx.Ops))
		numCall.Add(gtx.Ops)
		off.Pop()
	}

	// Bottom-left coordinate readout with crisp 1dp backing box.
	coordTxt := fmt.Sprintf("W: %.2fm  H: %.2fm  X: %.2fm", sec.Width, sec.Height, sec.StationX)
	if e.cursorValid {
		coordTxt = fmt.Sprintf("Y: %+.2f  Z: %+.2f", e.cursorYM, e.cursorZM)
	}
	cMacro := op.Record(gtx.Ops)
	cgtx := gtx
	cgtx.Constraints.Min = image.Point{}
	cgtx.Constraints.Max = image.Pt(sz.X-16, gtx.Dp(unit.Dp(22)))
	cDims := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
		cLbl := material.Body2(th.Mat, coordTxt)
		cLbl.TextSize = unit.Sp(12)
		cLbl.Color = th.Pal.TextSecondary
		return cLbl.Layout(gtx)
	})
	cCall := cMacro.Stop()
	off := op.Offset(image.Pt(6, sz.Y-cDims.Size.Y-4)).Push(gtx.Ops)
	cRect := image.Rect(0, 0, cDims.Size.X, cDims.Size.Y)
	paint.FillShape(gtx.Ops, bgCol, clip.UniformRRect(cRect, gtx.Dp(unit.Dp(1))).Op(gtx.Ops))
	cCall.Add(gtx.Ops)
	off.Pop()

	// Marquee selection box if active.
	if e.marqueeActive {
		x0 := int(min(e.marqueeStart.X, e.marqueeCurrent.X))
		y0 := int(min(e.marqueeStart.Y, e.marqueeCurrent.Y))
		x1 := int(max(e.marqueeStart.X, e.marqueeCurrent.X))
		y1 := int(max(e.marqueeStart.Y, e.marqueeCurrent.Y))
		if x1 > x0+2 && y1 > y0+2 {
			mRect := image.Rect(x0, y0, x1, y1)
			fill := th.Pal.AccentPrimary
			fill.A = 0x28
			paint.FillShape(gtx.Ops, fill, clip.Rect(mRect).Op())
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: clip.Rect(mRect).Path(), Width: 1.2}.Op())
		}
	}

	// Outer 1px hairline border.
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
	area.Pop()

	return layout.Dimensions{Size: sz}
}

func (e *Editor) resetDragState() {
	e.dragVert = -1
	e.dragPartners = MirrorPartners{XIdx: -1, YIdx: -1, XYIdx: -1}
	e.dragStartPts = nil
	e.dragMultiPartners = nil
	e.dragDirty = false
	e.dragPxPerM = 0
	e.dragOrigPending = nil
}

func nearestVertex(verts []f32.Point, pos f32.Point, maxDistPx float64) int {
	best := -1
	bestD := maxDistPx
	for i, pt := range verts {
		d := math.Hypot(float64(pt.X-pos.X), float64(pt.Y-pos.Y))
		if d <= bestD {
			bestD = d
			best = i
		}
	}
	return best
}

func compactCheckbox(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, checked bool, onToggle func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onToggle != nil {
				onToggle()
			}
		}
	}
	boxSz := gtx.Dp(unit.Dp(15))
	h := gtx.Dp(unit.Dp(26))
	draw := func(gtx layout.Context) layout.Dimensions {
		cgtx := gtx
		cgtx.Constraints.Min.Y = h
		return layout.W.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					rect := image.Rect(0, 0, boxSz, boxSz)
					if checked {
						paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect(rect).Op())
						paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
						var ck clip.Path
						ck.Begin(gtx.Ops)
						s := float32(boxSz)
						ck.MoveTo(f32.Pt(s*0.18, s*0.52))
						ck.LineTo(f32.Pt(s*0.42, s*0.76))
						ck.LineTo(f32.Pt(s*0.84, s*0.26))
						paint.FillShape(gtx.Ops, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, clip.Stroke{Path: ck.End(), Width: 1.8}.Op())
					} else {
						paint.FillShape(gtx.Ops, th.Pal.BgElevated, clip.Rect(rect).Op())
						paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
					}
					return layout.Dimensions{Size: rect.Max}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, label)
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextSecondary
						if checked {
							lbl.Color = th.Pal.TextPrimary
						}
						return lbl.Layout(gtx)
					})
				}),
			)
		})
	}
	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}
