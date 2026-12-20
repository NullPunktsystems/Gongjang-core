package cse

import (
	"fmt"
	"image"
	"math"
	"sync"
	"time"
	"weak"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const (
	minCanvasPxPerM = 0.25
	maxCanvasPxPerM = 50000.0
	doubleClickGap  = 400 * time.Millisecond
)

func autoFitPxPerM(sz image.Point, sec Section) float64 {
	maxHalf := math.Max(math.Max(sec.Width, sec.Height)*0.5, 0.08)
	for _, pt := range sec.ContourYZ {
		maxHalf = math.Max(maxHalf, math.Max(math.Abs(pt[0]), math.Abs(pt[1])))
	}
	maxHalf *= 1.54
	return clampF64(float64(min(sz.X, sz.Y))*0.38/maxHalf, minCanvasPxPerM, maxCanvasPxPerM)
}

func (e *Editor) layoutInteractiveCanvas(gtx layout.Context, th *theme.Theme, sIdx int, sec Section) layout.Dimensions {
	sz := gtx.Constraints.Max
	if sz.X < 60 || sz.Y < 60 {
		return layout.Dimensions{Size: sz}
	}

	cx := float32(sz.X) * 0.5
	cy := float32(sz.Y) * 0.48
	if !e.viewInitialized || e.viewStationIdx != sIdx {
		e.viewPxPerM = autoFitPxPerM(sz, sec)
		e.viewPanY = 0
		e.viewPanZ = 0
		e.viewInitialized = true
		e.viewStationIdx = sIdx
	}
	pxPerM := e.viewPxPerM
	if (e.dragVert >= 0 || e.dragTanVert >= 0) && e.dragPxPerM > 0 {
		pxPerM = e.dragPxPerM
	}

	toScreen := func(yM, zM float64) f32.Point {
		return f32.Pt(
			cx+float32((yM-e.viewPanY)*pxPerM),
			cy-float32((zM-e.viewPanZ)*pxPerM),
		)
	}
	toModel := func(pt f32.Point) (float64, float64) {
		return e.viewPanY + float64(pt.X-cx)/pxPerM, e.viewPanZ + float64(cy-pt.Y)/pxPerM
	}

	open, startDeg, endDeg := sec.EffectiveOpenArc()
	contourPts := ContourPoints(sec, e.vertexCount())
	verts := make([]f32.Point, len(contourPts))
	for i, pt := range contourPts {
		verts[i] = toScreen(pt[0], pt[1])
	}
	tanHandles := collectVisibleTangentHandles(sec, e.selectedVerts, e.activeVert, e.dragTanVert, toScreen)

	area := clip.Rect{Max: sz}.Push(gtx.Ops)
	event.Op(gtx.Ops, &e.canvasTag)
	if e.panning {
		pointer.CursorGrabbing.Add(gtx.Ops)
	} else if e.hoverVert >= 0 || e.hoverEdge >= 0 || e.hoverTanVert >= 0 {
		pointer.CursorPointer.Add(gtx.Ops)
	}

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

	// Escape cancels an active vertex drag or marquee and restores exact pre-drag coords (#20).
	if e.focused || e.dragVert >= 0 || e.dragTanVert >= 0 || e.marqueeActive {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &e.canvasTag, Name: key.NameEscape})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				if e.CancelDrag() {
					sec = e.currentSection(sIdx)
					gtx.Execute(op.InvalidateCmd{})
				}
			}
		}
	}

	if e.focused {
		for {
			ev, ok := gtx.Event(
				key.Filter{Focus: &e.canvasTag, Name: key.NameDeleteForward},
				key.Filter{Focus: &e.canvasTag, Name: key.NameDeleteBackward},
				key.Filter{Focus: &e.canvasTag, Name: "I"},
				key.Filter{Focus: &e.canvasTag, Name: "C"},
			)
			if !ok {
				break
			}
			ke, ok := ev.(key.Event)
			if !ok || ke.State != key.Press || ke.Modifiers != 0 {
				continue
			}
			switch ke.Name {
			case key.NameDeleteForward, key.NameDeleteBackward:
				if e.DeleteSelectedVertices() {
					sec = e.currentSection(sIdx)
					gtx.Execute(op.InvalidateCmd{})
				}
			case "I":
				if e.InsertVertex() {
					sec = e.currentSection(sIdx)
					gtx.Execute(op.InvalidateCmd{})
				}
			case "C":
				if e.ToggleSelectedHardCorner() {
					sec = e.currentSection(sIdx)
					gtx.Execute(op.InvalidateCmd{})
				}
			}
		}

		// Arrow-key vertex nudging (10 mm default, 1 mm with Shift) captured ONLY
		// when vertices are selected so station stepping is never hijacked (#62).
		if len(e.selectedVerts) > 0 {
			for {
				ev, ok := gtx.Event(
					key.Filter{Focus: &e.canvasTag, Name: key.NameLeftArrow, Optional: key.ModShift},
					key.Filter{Focus: &e.canvasTag, Name: key.NameRightArrow, Optional: key.ModShift},
					key.Filter{Focus: &e.canvasTag, Name: key.NameUpArrow, Optional: key.ModShift},
					key.Filter{Focus: &e.canvasTag, Name: key.NameDownArrow, Optional: key.ModShift},
				)
				if !ok {
					break
				}
				ke, ok := ev.(key.Event)
				if !ok || ke.State != key.Press {
					continue
				}
				step := 0.010 // 10 mm
				if ke.Modifiers.Contain(key.ModShift) {
					step = 0.001 // 1 mm
				}
				var dy, dz float64
				switch ke.Name {
				case key.NameLeftArrow:
					dy = -step
				case key.NameRightArrow:
					dy = step
				case key.NameUpArrow:
					dz = step
				case key.NameDownArrow:
					dz = -step
				}
				if e.NudgeSelected(dy, dz) {
					sec = e.currentSection(sIdx)
					gtx.Execute(op.InvalidateCmd{})
				}
			}
		}
	}

	dragMoved := false
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &e.canvasTag,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Move | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -1000, Max: 1000},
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
		case pointer.Scroll:
			if pe.Scroll.Y != 0 {
				factor := clampF64(math.Pow(1.0018, -float64(pe.Scroll.Y)), 0.5, 2.0)
				newPxPerM := clampF64(pxPerM*factor, minCanvasPxPerM, maxCanvasPxPerM)
				e.viewPanY = yM - float64(pe.Position.X-cx)/newPxPerM
				e.viewPanZ = zM - float64(cy-pe.Position.Y)/newPxPerM
				e.viewPxPerM = newPxPerM
				pxPerM = newPxPerM
				if e.dragVert >= 0 || e.dragTanVert >= 0 {
					e.dragPxPerM = newPxPerM
				}
				gtx.Execute(op.InvalidateCmd{})
			}
		case pointer.Move:
			htv, hto, hitTan := nearestTangentHandle(tanHandles, pe.Position, 10)
			if !hitTan {
				htv = -1
			}
			hv := -1
			he := -1
			if !hitTan {
				hv = nearestVertex(verts, pe.Position, 11)
				if hv < 0 {
					he, _, _ = nearestEdge(verts, open, pe.Position, 10)
				}
			}
			if e.hoverVert != hv || e.hoverEdge != he || e.hoverTanVert != htv || e.hoverTanOut != hto {
				e.hoverVert = hv
				e.hoverEdge = he
				e.hoverTanVert = htv
				e.hoverTanOut = hto
				if e.cb.OnVertexFocus != nil {
					e.cb.OnVertexFocus(e.activeVert, e.hoverVert)
				}
				gtx.Execute(op.InvalidateCmd{})
			}
		case pointer.Press:
			e.dragCanceled = false
			gtx.Execute(key.FocusCmd{Tag: &e.canvasTag})

			// RMB or MMB starts canvas panning (#60).
			if pe.Buttons.Contain(pointer.ButtonSecondary) || pe.Buttons.Contain(pointer.ButtonTertiary) {
				e.panning = true
				e.panStartScreen = pe.Position
				e.panStartY = e.viewPanY
				e.panStartZ = e.viewPanZ
				e.marqueeActive = false
				continue
			}

			// Check visible Bezier tangent handles first when in smooth mode.
			if tv, tout, ok := nearestTangentHandle(tanHandles, pe.Position, 10); ok {
				e.lastClickEdge = -1
				e.dragVert = -1
				e.dragTanVert = tv
				e.dragTanOut = tout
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
				e.marqueeActive = false
				continue
			}

			hit := nearestVertex(verts, pe.Position, 10)
			if hit < 0 {
				edgeIdx, edgeT, _ := nearestEdge(verts, open, pe.Position, 12)
				if edgeIdx >= 0 {
					isDbl := edgeIdx == e.lastClickEdge &&
						!e.lastClickTime.IsZero() &&
						gtx.Now.Sub(e.lastClickTime) <= doubleClickGap &&
						math.Hypot(float64(pe.Position.X-e.lastClickPos.X), float64(pe.Position.Y-e.lastClickPos.Y)) <= 12
					if isDbl {
						e.lastClickEdge = -1
						e.lastClickTime = time.Time{}
						updated, inserted := insertVertexOnEdgeWithCount(sec, edgeIdx, edgeT, e.xMirror, e.yMirror, len(contourPts))
						if len(inserted) > 0 {
							e.selectInsertedVertex(inserted[0])
							e.mutateStation(sIdx, "Insert Vertex", func(s *Section) {
								*s = updated.Clone()
							})
							sec = e.currentSection(sIdx)
							e.marqueeActive = false
							e.resetDragState()
							gtx.Execute(op.InvalidateCmd{})
							continue
						}
					} else {
						e.lastClickEdge = edgeIdx
						e.lastClickTime = gtx.Now
						e.lastClickPos = pe.Position
					}
				} else {
					e.lastClickEdge = -1
				}
			} else {
				e.lastClickEdge = -1
			}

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
			if e.panning {
				e.viewPanY = e.panStartY - float64(pe.Position.X-e.panStartScreen.X)/pxPerM
				e.viewPanZ = e.panStartZ + float64(pe.Position.Y-e.panStartScreen.Y)/pxPerM
				gtx.Execute(op.InvalidateCmd{})
				continue
			}
			if e.dragCanceled {
				continue
			}
			if e.dragTanVert >= 0 {
				breakC1 := pe.Modifiers.Contain(key.ModAlt)
				origPts := ContourPoints(e.dragOrigSec, e.vertexCount())
				if e.dragTanVert < len(origPts) {
					anchor := origPts[e.dragTanVert]
					updated := setVertexTangentWithCount(
						e.dragOrigSec,
						e.dragTanVert,
						e.dragTanOut,
						yM-anchor[0],
						zM-anchor[1],
						breakC1,
						e.xMirror,
						e.yMirror,
						len(origPts),
					)
					sec = updated
					e.dragCurSec = updated.Clone()
					e.dragDirty = true
					dragMoved = true
				}
			} else if e.dragVert >= 0 {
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
			if e.panning {
				e.panning = false
				continue
			}
			if e.dragCanceled {
				e.dragCanceled = false
				e.marqueeActive = false
				continue
			}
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
			if e.dragVert >= 0 || e.dragTanVert >= 0 {
				desc := "Sculpt Cross-Section"
				if e.dragTanVert >= 0 {
					desc = "Edit Curve Tangent"
				}
				dragMoved = false
				if e.autoApply {
					if e.dragDirty {
						e.commitStation(e.dragStaIdx, e.dragCurSec, desc)
					}
				} else if e.dragDirty {
					cp := e.dragCurSec.Clone()
					e.pendingSec = &cp
				}
			}
			e.resetDragState()
		case pointer.Cancel:
			e.panning = false
			e.dragCanceled = false
			e.marqueeActive = false
			if e.CancelDrag() {
				dragMoved = false
				sec = e.currentSection(sIdx)
			}
		}
	}

	if dragMoved && (e.dragVert >= 0 || e.dragTanVert >= 0) {
		if e.autoApply {
			e.previewStation(e.dragStaIdx, e.dragCurSec)
		} else {
			cp := e.dragCurSec.Clone()
			e.pendingSec = &cp
		}
	}

	// Background & neutral CAD drafting gridlines anchored to model origin.
	bgCol := th.Pal.BgCanvas
	gridCol := th.Pal.BorderSubtle
	contourCol := th.Pal.TextPrimary
	vAxisCol := th.Pal.AxisZ
	hAxisCol := th.Pal.AxisX

	rect := image.Rect(0, 0, sz.X, sz.Y)
	canvasRR := clip.UniformRRect(rect, gtx.Dp(th.RadiusCard))
	canvasClip := canvasRR.Push(gtx.Ops)
	paint.FillShape(gtx.Ops, bgCol, canvasRR.Op(gtx.Ops))
	e.underlay.drawOnCanvas(gtx.Ops, sz, toScreen)

	originPt := toScreen(0, 0)
	gridStepPx := float32(math.Max(18, pxPerM*0.25))
	var grid clip.Path
	grid.Begin(gtx.Ops)
	startX := float32(math.Mod(float64(originPt.X), float64(gridStepPx)))
	if startX < 0 {
		startX += gridStepPx
	}
	for x := startX; x < float32(sz.X); x += gridStepPx {
		grid.MoveTo(f32.Pt(x, 0))
		grid.LineTo(f32.Pt(x, float32(sz.Y)))
	}
	startY := float32(math.Mod(float64(originPt.Y), float64(gridStepPx)))
	if startY < 0 {
		startY += gridStepPx
	}
	for y := startY; y < float32(sz.Y); y += gridStepPx {
		grid.MoveTo(f32.Pt(0, y))
		grid.LineTo(f32.Pt(float32(sz.X), y))
	}
	paint.FillShape(gtx.Ops, gridCol, clip.Stroke{Path: grid.End(), Width: 1}.Op())

	// Vertical (Y=0) & horizontal (Z=0) symmetry centerlines.
	if originPt.X >= 0 && originPt.X <= float32(sz.X) {
		var vAxis clip.Path
		vAxis.Begin(gtx.Ops)
		vAxis.MoveTo(f32.Pt(originPt.X, 0))
		vAxis.LineTo(f32.Pt(originPt.X, float32(sz.Y)))
		paint.FillShape(gtx.Ops, vAxisCol, clip.Stroke{Path: vAxis.End(), Width: 1.25}.Op())
	}
	if originPt.Y >= 0 && originPt.Y <= float32(sz.Y) {
		var hAxis clip.Path
		hAxis.Begin(gtx.Ops)
		hAxis.MoveTo(f32.Pt(0, originPt.Y))
		hAxis.LineTo(f32.Pt(float32(sz.X), originPt.Y))
		paint.FillShape(gtx.Ops, hAxisCol, clip.Stroke{Path: hAxis.End(), Width: 1.25}.Op())
	}

	// Orientation axis tags: TOP (+Z), BTM (-Z), L (-Y), R (+Y).
	// Record placed tag rectangles so vertex index labels never overlap them.
	reservedRects := make([]image.Rectangle, 0, 6)
	reservedRects = append(reservedRects,
		// Top-right "Fit" button safe zone.
		image.Rect(max(4, sz.X-gtx.Dp(unit.Dp(56))), 4, max(4, sz.X-4), gtx.Dp(unit.Dp(32))),
		// Bottom-left coordinate readout safe zone.
		image.Rect(4, max(4, sz.Y-gtx.Dp(unit.Dp(28))), min(sz.X-4, gtx.Dp(unit.Dp(156))), sz.Y-4),
	)
	drawAxisTag := func(txt string, px, py int, rightAlign bool) {
		m := op.Record(gtx.Ops)
		agtx := gtx
		agtx.Constraints.Min = image.Point{}
		agtx.Constraints.Max = image.Pt(sz.X-8, gtx.Dp(unit.Dp(18)))
		d := layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(agtx, func(gtx layout.Context) layout.Dimensions {
			lbl := components.Label(th, txt)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.Color = th.Pal.TextMuted
			lbl.MaxLines = 1
			return lbl.Layout(gtx, th)
		})
		c := m.Stop()
		if rightAlign {
			px = sz.X - d.Size.X - 4
		}
		lx := clampInt(px, 4, max(4, sz.X-d.Size.X-4))
		ly := clampInt(py, 4, max(4, sz.Y-d.Size.Y-4))
		reservedRects = append(reservedRects, image.Rect(lx, ly, lx+d.Size.X, ly+d.Size.Y))
		st := op.Offset(image.Pt(lx, ly)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, th.Pal.GlassFill, clip.UniformRRect(image.Rect(0, 0, d.Size.X, d.Size.Y), gtx.Dp(unit.Dp(3))).Op(gtx.Ops))
		c.Add(gtx.Ops)
		st.Pop()
	}
	tagH := gtx.Dp(unit.Dp(18))
	drawAxisTag("TOP (+Z)", clampInt(int(originPt.X)+6, 6, sz.X-80), 4, false)
	drawAxisTag("BTM (-Z)", clampInt(int(originPt.X)+6, 6, sz.X-80), sz.Y-tagH-4, false)
	drawAxisTag("L (-Y)", 4, clampInt(int(originPt.Y)-tagH-6, 22, max(22, sz.Y-tagH-28)), false)
	drawAxisTag("R (+Y)", 0, clampInt(int(originPt.Y)-tagH-6, 30, max(30, sz.Y-tagH-28)), true)

	// Square precision origin reticle (industrial CAD crosshair).
	for _, rad := range []int{5, 10} {
		rBox := image.Rect(int(originPt.X)-rad, int(originPt.Y)-rad, int(originPt.X)+rad, int(originPt.Y)+rad)
		paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rBox).Path(), Width: 1}.Op())
	}

	// Recompute contour points if drag/zoom/pan mutated state.
	open, startDeg, endDeg = sec.EffectiveOpenArc()
	contourPts = ContourPoints(sec, e.vertexCount())
	verts = make([]f32.Point, len(contourPts))
	for i, pt := range contourPts {
		verts[i] = toScreen(pt[0], pt[1])
	}

	// Cross-section contour curve (smooth cubic Bezier / polyline / parametric).
	drawContourCurve(gtx.Ops, sec, verts, open, startDeg, endDeg, toScreen, contourCol)
	tanHandles = collectVisibleTangentHandles(sec, e.selectedVerts, e.activeVert, e.dragTanVert, toScreen)
	if len(tanHandles) > 0 {
		drawTangentHandles(gtx.Ops, th, tanHandles, verts, e.dragTanVert, e.dragTanOut, e.hoverTanVert, e.hoverTanOut)
	}

	// Highlight hovered edge when ready for double-click vertex insertion (#59).
	if e.hoverVert < 0 && e.hoverEdge >= 0 && len(verts) >= 2 {
		nV := len(verts)
		maxEdge := nV - 1
		if open {
			maxEdge = nV - 2
		}
		if e.hoverEdge <= maxEdge {
			var edgePath clip.Path
			edgePath.Begin(gtx.Ops)
			edgePath.MoveTo(verts[e.hoverEdge])
			edgePath.LineTo(verts[(e.hoverEdge+1)%nV])
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: edgePath.End(), Width: 2.2}.Op())
		}
	}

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
		isHard := vertexMetaAt(sec, i).HardCorner
		if isHard {
			if i != e.dragVert && !e.selectedVerts[i] && e.activeVert != i && i != e.hoverVert {
				handleCol = endCapCol
			}
			drawHardCornerDiamond(gtx.Ops, pt, float32(r+2), handleCol)
		} else {
			handleBox := image.Rect(int(pt.X)-r, int(pt.Y)-r, int(pt.X)+r, int(pt.Y)+r)
			paint.FillShape(gtx.Ops, handleCol, clip.Rect(handleBox).Op())
		}

		if i%labelStride != 0 && i != e.dragVert && i != e.hoverVert && !(open && i == len(verts)-1) {
			continue
		}

		radOff := float32(gtx.Dp(unit.Dp(18)))
		numMacro := op.Record(gtx.Ops)
		lgtx := gtx
		lgtx.Constraints.Min = image.Point{}
		lgtx.Constraints.Max = image.Pt(gtx.Dp(unit.Dp(26)), gtx.Dp(unit.Dp(18)))
		numDims := layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(lgtx, func(gtx layout.Context) layout.Dimensions {
			numLbl := components.Label(th, fmt.Sprintf("%d", i))
			numLbl.TextSize = unit.Sp(12)
			numLbl.Color = th.Pal.TextSecondary
			if i == e.dragVert || i == e.hoverVert {
				numLbl.Color = highlightCol
				numLbl.Font.Weight = font.Bold
			}
			return numLbl.Layout(gtx, th)
		})
		numCall := numMacro.Stop()
		lblRect := placeVertexLabelRect(pt, originPt, numDims.Size, sz, radOff, gtx.Dp(unit.Dp(26)), reservedRects)
		off := op.Offset(lblRect.Min).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, th.Pal.GlassFill, clip.UniformRRect(image.Rect(0, 0, numDims.Size.X, numDims.Size.Y), gtx.Dp(unit.Dp(3))).Op(gtx.Ops))
		numCall.Add(gtx.Ops)
		off.Pop()
	}

	// Bottom-left coordinate readout with crisp machined CAD backing box.
	coordTxt := fmt.Sprintf("W: %.2fm  H: %.2fm  X: %.2fm", sec.Width, sec.Height, sec.StationX)
	if e.cursorValid {
		coordTxt = fmt.Sprintf("Y: %+.2f  Z: %+.2f", e.cursorYM, e.cursorZM)
	}
	cMacro := op.Record(gtx.Ops)
	cgtx := gtx
	cgtx.Constraints.Min = image.Point{}
	cgtx.Constraints.Max = image.Pt(sz.X-16, gtx.Dp(unit.Dp(22)))
	cDims := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
		cLbl := components.Label(th, coordTxt)
		cLbl.TextSize = unit.Sp(12)
		cLbl.Color = th.Pal.TextSecondary
		return cLbl.Layout(gtx, th)
	})
	cCall := cMacro.Stop()
	off := op.Offset(image.Pt(8, sz.Y-cDims.Size.Y-6)).Push(gtx.Ops)
	cRect := image.Rect(0, 0, cDims.Size.X, cDims.Size.Y)
	cRR := clip.UniformRRect(cRect, gtx.Dp(unit.Dp(4)))
	paint.FillShape(gtx.Ops, th.Pal.GlassFill, cRR.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: cRR.Path(gtx.Ops), Width: 1}.Op())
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

	// Outer rounded hairline border.
	canvasClip.Pop()
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: canvasRR.Path(gtx.Ops), Width: 1}.Op())
	area.Pop()

	// Top-right "Fit" reset button laid out above the canvas pointer area (#60).
	fitMacro := op.Record(gtx.Ops)
	fgtx := gtx
	fgtx.Constraints.Min = image.Point{}
	fgtx.Constraints.Max = image.Pt(gtx.Dp(unit.Dp(64)), gtx.Dp(unit.Dp(26)))
	fitDims := components.Button(fgtx, th, &e.btnFit, "Fit", components.ButtonSecondary, components.ButtonCompact, false, func() {
		e.FitView()
	}, components.ButtonOpts{Machined: true})
	fitCall := fitMacro.Stop()
	fitOff := op.Offset(image.Pt(max(4, sz.X-fitDims.Size.X-6), 6)).Push(gtx.Ops)
	fitCall.Add(gtx.Ops)
	fitOff.Pop()

	return layout.Dimensions{Size: sz}
}

// placeVertexLabelRect computes a non-overlapping screen rectangle for a 2D
// contour vertex label, keeping it clear of the vertical Z axis line (e.g.
// vertices 0 and 16), the horizontal Y axis line (e.g. vertices 8 and 24),
// and reserved canvas chrome rectangles (axis tags, Fit button, coord pill).
func placeVertexLabelRect(
	pt, originPt f32.Point,
	labelSz, canvasSz image.Point,
	radOff float32,
	bottomMargin int,
	reserved []image.Rectangle,
) image.Rectangle {
	dx := pt.X - originPt.X
	dy := pt.Y - originPt.Y
	dist := float32(math.Hypot(float64(dx), float64(dy)))
	var ux, uy float32
	if dist >= 1 {
		ux, uy = dx/dist, dy/dist
	}

	clampRect := func(lx, ly int) image.Rectangle {
		lx = clampInt(lx, 4, max(4, canvasSz.X-labelSz.X-4))
		ly = clampInt(ly, 4, max(4, canvasSz.Y-labelSz.Y-bottomMargin))
		return image.Rect(lx, ly, lx+labelSz.X, ly+labelSz.Y)
	}
	overlapsAny := func(r image.Rectangle) bool {
		padded := r.Inset(-2)
		for _, res := range reserved {
			if padded.Overlaps(res) {
				return true
			}
		}
		return false
	}

	lx := int(pt.X+ux*radOff) - labelSz.X/2
	ly := int(pt.Y+uy*radOff) - labelSz.Y/2

	// Keep labels near the vertical Z axis (e.g. vertex 0 / 16) clear of the blue axis line.
	if math.Abs(float64(dx)) < float64(labelSz.X)*0.65+4 {
		leftX := int(originPt.X) - labelSz.X - 6
		if leftX >= 4 {
			lx = leftX
		} else {
			lx = int(originPt.X) + 6
		}
	}

	// Keep labels near the horizontal Y axis (e.g. vertex 8 / 24) strictly below the red axis,
	// clear of L (-Y) and R (+Y) which sit above the horizontal axis.
	if math.Abs(float64(dy)) < float64(labelSz.Y)*0.65+3 {
		ly = int(originPt.Y) + 5
	}

	primary := clampRect(lx, ly)
	if !overlapsAny(primary) {
		return primary
	}

	// Fallback candidates: inward radial, below vertex, above vertex.
	candidates := []image.Rectangle{
		clampRect(int(pt.X-ux*radOff)-labelSz.X/2, int(pt.Y-uy*radOff)-labelSz.Y/2),
		clampRect(lx, int(pt.Y)+8),
		clampRect(lx, int(pt.Y)-labelSz.Y-8),
	}
	for _, cand := range candidates {
		if !overlapsAny(cand) {
			return cand
		}
	}
	return primary
}

func (e *Editor) resetDragState() {
	e.dragVert = -1
	e.dragTanVert = -1
	e.dragTanOut = false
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

func nearestEdge(verts []f32.Point, open bool, pos f32.Point, maxDistPx float64) (edgeIdx int, t float64, dist float64) {
	n := len(verts)
	if n < 2 {
		return -1, 0, maxDistPx
	}
	nEdges := n
	if open {
		nEdges = n - 1
	}
	edgeIdx = -1
	dist = maxDistPx
	for i := 0; i < nEdges; i++ {
		a := verts[i]
		b := verts[(i+1)%n]
		abx := float64(b.X - a.X)
		aby := float64(b.Y - a.Y)
		lenSq := abx*abx + aby*aby
		if lenSq < 1e-6 {
			continue
		}
		apx := float64(pos.X - a.X)
		apy := float64(pos.Y - a.Y)
		proj := clampF64((apx*abx+apy*aby)/lenSq, 0.05, 0.95)
		px := float64(a.X) + proj*abx
		py := float64(a.Y) + proj*aby
		d := math.Hypot(float64(pos.X)-px, float64(pos.Y)-py)
		if d <= dist {
			dist = d
			edgeIdx = i
			t = proj
		}
	}
	return edgeIdx, t, dist
}

var (
	chkHoverMu     sync.Mutex
	chkHoverActive = map[weak.Pointer[widget.Clickable]]struct{}{}
)

func trackCheckboxHover(gtx layout.Context, clk *widget.Clickable) (hovered, pressed bool) {
	if clk == nil {
		return false, false
	}
	clk.Update(gtx)
	hovered = clk.Hovered()
	pressed = clk.Pressed()
	wp := weak.Make(clk)
	changed := false
	chkHoverMu.Lock()
	if hovered {
		if _, ok := chkHoverActive[wp]; !ok {
			chkHoverActive[wp] = struct{}{}
			changed = true
			if len(chkHoverActive) > 64 {
				for k := range chkHoverActive {
					if k.Value() == nil {
						delete(chkHoverActive, k)
					}
				}
			}
		}
	} else if _, ok := chkHoverActive[wp]; ok {
		delete(chkHoverActive, wp)
		changed = true
	}
	chkHoverMu.Unlock()
	if changed {
		gtx.Execute(op.InvalidateCmd{})
	}
	return hovered, pressed
}

func compactCheckbox(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, checked bool, onToggle func()) layout.Dimensions {
	hovered, _ := trackCheckboxHover(gtx, clk)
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
		dims := layout.W.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					rect := image.Rect(0, 0, boxSz, boxSz)
					bgCol := th.Pal.BgControl
					if hovered {
						bgCol = th.Pal.BgHover
					}
					if checked {
						bgCol = th.Pal.AccentPrimary
					}
					chkRR := clip.UniformRRect(rect, gtx.Dp(unit.Dp(4)))
					paint.FillShape(gtx.Ops, bgCol, chkRR.Op(gtx.Ops))
					if checked {
						checkCol := th.Pal.TextPrimary
						if !th.Dark {
							checkCol = th.Pal.BgPanel
						}
						var ck clip.Path
						ck.Begin(gtx.Ops)
						s := float32(boxSz)
						ck.MoveTo(f32.Pt(s*0.20, s*0.52))
						ck.LineTo(f32.Pt(s*0.43, s*0.75))
						ck.LineTo(f32.Pt(s*0.82, s*0.28))
						paint.FillShape(gtx.Ops, checkCol, clip.Stroke{Path: ck.End(), Width: 1.5}.Op())
					}
					return layout.Dimensions{Size: rect.Max}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := components.Label(th, label)
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextSecondary
						if checked || hovered {
							lbl.Color = th.Pal.TextPrimary
						}
						return lbl.Layout(gtx, th)
					})
				}),
			)
		})
		if clk != nil {
			st := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			st.Pop()
		}
		return dims
	}
	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}
