package cse

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func (e *Editor) sortedSelectedVerts(n int) []int {
	if len(e.selectedVerts) == 0 {
		return nil
	}
	out := make([]int, 0, len(e.selectedVerts))
	for idx := range e.selectedVerts {
		if idx >= 0 && idx < n {
			out = append(out, idx)
		}
	}
	sort.Ints(out)
	return out
}

func (e *Editor) layoutVertexAndMaterialTools(gtx layout.Context, th *theme.Theme, sIdx int, sec Section) layout.Dimensions {
	pts := ContourPoints(sec, e.vertexCount())
	sel := e.sortedSelectedVerts(len(pts))

	if e.focused && len(sel) >= 2 {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &e.canvasTag, Name: "M"})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press && ke.Modifiers == 0 {
				vertCount := len(pts)
				e.mutateStation(sIdx, "Merge Vertices", func(s *Section) {
					*s = mergeVerticesMirrored(*s, sel, e.xMirror, e.yMirror, vertCount)
				})
			}
		}
	}

	minVerts := 4
	if sec.OpenLoop {
		minVerts = 3
	}
	delSel := expandSelectionWithMirrors(pts, sel, sec.OffsetY, e.xMirror, e.yMirror)
	canDelete := len(delSel) >= 1 && len(pts)-len(delSel) >= minVerts

	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CategoryHeader(gtx, th, &e.secVertexClick, "Vertex Tools", e.secVertexOpen, func() {
				e.secVertexOpen = !e.secVertexOpen
			})
		}),
	}
	if e.secVertexOpen {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = gtx.Constraints.Max.X
											return components.Button(gtx, th, &e.btnStraighten, "Straighten", components.ButtonSecondary, components.ButtonCompact, false, func() {
												if len(sel) < 3 {
													return
												}
												vertCount := len(pts)
												e.mutateStation(sIdx, "Straighten Vertices", func(s *Section) {
													*s = straightenVerticesMirrored(*s, sel, e.xMirror, e.yMirror, vertCount)
												})
											}, components.ButtonOpts{Disabled: len(sel) < 3, Machined: true})
										})
									}),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Left: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = gtx.Constraints.Max.X
											return components.Button(gtx, th, &e.btnMergeVerts, "Merge (M)", components.ButtonSecondary, components.ButtonCompact, false, func() {
												if len(sel) < 2 {
													return
												}
												vertCount := len(pts)
												e.mutateStation(sIdx, "Merge Vertices", func(s *Section) {
													*s = mergeVerticesMirrored(*s, sel, e.xMirror, e.yMirror, vertCount)
												})
											}, components.ButtonOpts{Disabled: len(sel) < 2, Machined: true})
										})
									}),
								)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Constraints.Max.X
										return components.Button(gtx, th, &e.btnInsertVert, "+ Insert (I)", components.ButtonSecondary, components.ButtonCompact, false, func() {
											e.InsertVertex()
										}, components.ButtonOpts{Machined: true})
									})
								}),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Constraints.Max.X
										delVariant := components.ButtonSecondary
										if canDelete {
											delVariant = components.ButtonDanger
										}
										return components.Button(gtx, th, &e.btnDelVerts, "Del Verts", delVariant, components.ButtonCompact, false, func() {
											e.DeleteSelectedVertices()
										}, components.ButtonOpts{Disabled: !canDelete, Machined: true})
									})
								}),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Constraints.Max.X
										return components.Button(gtx, th, &e.btnClearSel, "Clear", components.ButtonSecondary, components.ButtonCompact, false, func() {
											e.ClearSelection()
										}, components.ButtonOpts{Disabled: len(sel) == 0, Machined: true})
									})
								}),
							)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return e.layoutCurveModeControls(gtx, th, sIdx, sec, sel)
			}),
		)

		if len(sel) >= 1 {
			vIdx := sel[0]
			if e.activeVert >= 0 && e.activeVert < len(pts) && e.selectedVerts[e.activeVert] {
				vIdx = e.activeVert
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return e.layoutActiveVertexCoordInputs(gtx, th, sIdx, sec, pts, vIdx, len(sel))
			}))
		}
	}

	// Panel Material segmented control & Blend Between Neighbor Stations (#63).
	if len(e.cfg.MaterialTags) > 0 {
		if len(e.matTagClicks) != len(e.cfg.MaterialTags) {
			e.matTagClicks = make([]widget.Clickable, len(e.cfg.MaterialTags))
		}
		tagLabels := make([]string, len(e.cfg.MaterialTags))
		activeTag := 0
		curMat := strings.TrimSpace(sec.PanelMaterial)
		for i, tag := range e.cfg.MaterialTags {
			tagLabels[i] = tag.Label
			if curMat != "" && strings.EqualFold(curMat, tag.ID) {
				activeTag = i
			}
		}
		canBlend := sIdx > 0 && sIdx < len(e.sections)-1
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CategoryHeader(gtx, th, &e.secMaterialClick, "Panel Material & Station Blend", e.secMaterialOpen, func() {
					e.secMaterialOpen = !e.secMaterialOpen
				})
			}),
		)
		if e.secMaterialOpen {
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return components.SegmentedControl(gtx, th, tagLabels, activeTag, e.matTagClicks, components.SegmentedOpts{FullWidth: true, HeightDp: unit.Dp(24)}, func(idx int) {
										if idx < 0 || idx >= len(e.cfg.MaterialTags) {
											return
										}
										chosenID := e.cfg.MaterialTags[idx].ID
										e.mutateStation(sIdx, "Panel Material", func(s *Section) {
											s.PanelMaterial = chosenID
										})
									})
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								return components.Button(gtx, th, &e.btnBlendNeighbors, "Blend Between Neighbor Stations", components.ButtonSecondary, components.ButtonCompact, false, func() {
									e.BlendActiveWithNeighbors()
								}, components.ButtonOpts{Disabled: !canBlend, Machined: true})
							}),
						)
					})
				}),
			)
		}
	}

	if e.underlay.src != nil {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return e.layoutUnderlayControls(gtx, th)
		}))
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (e *Editor) layoutActiveVertexCoordInputs(
	gtx layout.Context,
	th *theme.Theme,
	sIdx int,
	sec Section,
	pts [][2]float64,
	vIdx int,
	selCount int,
) layout.Dimensions {
	pt := pts[vIdx]
	yFocused := components.TrackEditorFocus(gtx, &e.edVertY)
	zFocused := components.TrackEditorFocus(gtx, &e.edVertZ)

	needSync := e.edVertSyncSta != sIdx || e.edVertSyncIdx != vIdx ||
		math.Abs(e.edVertSyncY-pt[0]) > 1e-6 || math.Abs(e.edVertSyncZ-pt[1]) > 1e-6
	if needSync {
		if !yFocused {
			e.edVertY.SetText(fmt.Sprintf("%.4f", pt[0]))
		}
		if !zFocused {
			e.edVertZ.SetText(fmt.Sprintf("%.4f", pt[1]))
		}
		e.edVertSyncSta = sIdx
		e.edVertSyncIdx = vIdx
		e.edVertSyncY = pt[0]
		e.edVertSyncZ = pt[1]
	}

	// Escape reverts active numeric input without committing.
	if yFocused {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &e.edVertY, Name: key.NameEscape})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				e.edVertY.SetText(fmt.Sprintf("%.4f", pt[0]))
				gtx.Execute(key.FocusCmd{Tag: &e.canvasTag})
			}
		}
	}
	if zFocused {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &e.edVertZ, Name: key.NameEscape})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				e.edVertZ.SetText(fmt.Sprintf("%.4f", pt[1]))
				gtx.Execute(key.FocusCmd{Tag: &e.canvasTag})
			}
		}
	}

	yCommit := false
	for {
		ev, ok := e.edVertY.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			yCommit = true
		}
	}
	zCommit := false
	for {
		ev, ok := e.edVertZ.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			zCommit = true
		}
	}

	if e.edVertYFocused && !yFocused {
		yCommit = true
	}
	if e.edVertZFocused && !zFocused {
		zCommit = true
	}
	e.edVertYFocused = yFocused
	e.edVertZFocused = zFocused

	if yCommit || zCommit {
		newY, newZ := pt[0], pt[1]
		changed := false
		if yCommit {
			if parsed, ok := parseCoordMeters(e.edVertY.Text()); ok {
				if math.Abs(parsed-pt[0]) > 1e-6 {
					newY = parsed
					changed = true
				}
			} else {
				e.edVertY.SetText(fmt.Sprintf("%.4f", pt[0]))
			}
		}
		if zCommit {
			if parsed, ok := parseCoordMeters(e.edVertZ.Text()); ok {
				if math.Abs(parsed-pt[1]) > 1e-6 {
					newZ = parsed
					changed = true
				}
			} else {
				e.edVertZ.SetText(fmt.Sprintf("%.4f", pt[1]))
			}
		}
		if changed {
			vertCount := len(pts)
			mp := captureMirrorPartners(pts, vIdx, sec.OffsetY)
			e.mutateStation(sIdx, "Edit Vertex Coords", func(s *Section) {
				*s = applyVertexDragWithCount(*s, vIdx, newY, newZ, e.xMirror, e.yMirror, &mp, vertCount)
			})
			e.edVertSyncY = newY
			e.edVertSyncZ = newZ
			e.edVertY.SetText(fmt.Sprintf("%.4f", newY))
			e.edVertZ.SetText(fmt.Sprintf("%.4f", newZ))
			gtx.Execute(op.InvalidateCmd{})
		}
	}

	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, fmt.Sprintf("V%d (%d)", vIdx, selCount))
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Typeface = font.Typeface("monospace")
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextSecondary
					lbl.MaxLines = 1
					return lbl.Layout(gtx, th)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, "Y")
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextMuted
					return lbl.Layout(gtx, th)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.TextInput(gtx, th, &e.edVertY, "Y (m)", components.TextInputOpts{
						Monospace: true,
						HeightDp:  unit.Dp(24),
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, "Z")
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextMuted
					return lbl.Layout(gtx, th)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return components.TextInput(gtx, th, &e.edVertZ, "Z (m)", components.TextInputOpts{
					Monospace: true,
					HeightDp:  unit.Dp(24),
				})
			}),
		)
	})
}

func (e *Editor) layoutShapeSelector(gtx layout.Context, th *theme.Theme, sIdx int, sec Section) layout.Dimensions {
	activeShape := 0
	switch sec.Shape {
	case "chine":
		activeShape = 1
	case "superellipse":
		activeShape = 2
	case "square":
		activeShape = 3
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CategoryHeader(gtx, th, &e.secShapeClick, "Cross-Section Shape & Transform", e.secShapeOpen, func() {
				e.secShapeOpen = !e.secShapeOpen
			})
		}),
	}
	if !e.secShapeOpen {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.SegmentedControl(gtx, th, []string{"Ellipse", "Chine", "Super", "Square"}, activeShape, e.shapeClicks[:], components.SegmentedOpts{FullWidth: true, HeightDp: unit.Dp(24)}, func(idx int) {
					shapes := []string{"ellipse", "chine", "superellipse", "square"}
					chosen := shapes[idx]
					e.mutateStation(sIdx, "Station Shape", func(s *Section) {
						prevN := len(s.ContourYZ)
						s.Shape = chosen
						switch chosen {
						case "ellipse":
							s.ExpTop = 2.0
							s.ExpBot = 2.0
						case "chine":
							if s.ExpTop < 1.2 {
								s.ExpTop = 2.2
								s.ExpBot = 1.6
							}
						case "superellipse":
							s.ExpTop = 3.0
							s.ExpBot = 2.6
						case "square":
							s.ExpTop = 4.5
							s.ExpBot = 4.5
						}
						resampleContourPreservingCount(s, prevN, e.vertexCount())
					})
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(2), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return compactCheckbox(gtx, th, &e.btnOpenLoop, "Open Half-Shell (Cutaway / Hull)", sec.OpenLoop, func() {
					e.mutateStation(sIdx, "Open Half-Shell", func(s *Section) {
						prevN := len(s.ContourYZ)
						s.OpenLoop = !s.OpenLoop
						if s.OpenLoop && s.OpenArcStartDeg == 0 && s.OpenArcEndDeg == 0 {
							s.OpenArcStartDeg = 180.0
							s.OpenArcEndDeg = 360.0
						}
						resampleContourPreservingCount(s, prevN, e.vertexCount())
					})
				})
			})
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (e *Editor) layoutStationSliders(gtx layout.Context, th *theme.Theme, sIdx int, sec Section) layout.Dimensions {
	if !e.secShapeOpen {
		return layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{}
		})
	}
	expTop := sec.ExpTop
	if expTop <= 0 {
		expTop = 2.0
	}
	expBot := sec.ExpBot
	if expBot <= 0 {
		expBot = 2.0
	}
	_, arcStart, arcEnd := sec.EffectiveOpenArc()

	widthHi := math.Max(16.0, sec.Width*1.5)
	heightHi := math.Max(12.0, sec.Height*1.5)
	staLo := math.Min(-20.0, sec.StationX-5.0)
	staHi := math.Max(80.0, sec.StationX+10.0)
	offYHi := math.Max(15.0, math.Abs(sec.OffsetY)*1.5)
	offZHi := math.Max(10.0, math.Abs(sec.CenterZ)*1.5)

	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Scale Y (Width)", th.FormatLength(sec.Width), &e.slWidth, sec.Width, 0.05, widthHi)
			if ev.Changed || ev.DragEnd {
				v := ev.Value
				e.handleSliderChange(&e.slWidth, sIdx, sec, "Station Width", func(s *Section) {
					if len(s.ContourYZ) >= 3 && s.Width > 1e-4 {
						scaleY := v / s.Width
						for i := range s.ContourYZ {
							s.ContourYZ[i][0] *= scaleY
						}
						scaleVertexMetaTangents(s, scaleY, 1.0)
					}
					s.Width = v
				})
			}
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Scale Z (Height)", th.FormatLength(sec.Height), &e.slHeight, sec.Height, 0.05, heightHi)
			if ev.Changed || ev.DragEnd {
				v := ev.Value
				e.handleSliderChange(&e.slHeight, sIdx, sec, "Station Height", func(s *Section) {
					if len(s.ContourYZ) >= 3 && s.Height > 1e-4 {
						scaleZ := v / s.Height
						for i := range s.ContourYZ {
							s.ContourYZ[i][1] *= scaleZ
						}
						scaleVertexMetaTangents(s, 1.0, scaleZ)
					}
					s.Height = v
				})
			}
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Station X", th.FormatLength(sec.StationX), &e.slStationX, sec.StationX, staLo, staHi)
			if ev.Changed || ev.DragEnd {
				v := ev.Value
				e.handleSliderChange(&e.slStationX, sIdx, sec, "Station X", func(s *Section) { s.StationX = v })
			}
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Offset Y (Lateral)", th.FormatLength(sec.OffsetY), &e.slOffsetY, sec.OffsetY, -offYHi, offYHi)
			if ev.Changed || ev.DragEnd {
				v := ev.Value
				e.handleSliderChange(&e.slOffsetY, sIdx, sec, "Offset Y", func(s *Section) { s.OffsetY = v })
			}
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Offset Z (Vertical)", th.FormatLength(sec.CenterZ), &e.slCenterZ, sec.CenterZ, -offZHi, offZHi)
			if ev.Changed || ev.DragEnd {
				v := ev.Value
				e.handleSliderChange(&e.slCenterZ, sIdx, sec, "Station Z", func(s *Section) { s.CenterZ = v })
			}
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Rotate (deg)", fmt.Sprintf("%.0f deg", sec.RotateDeg), &e.slRotateDeg, sec.RotateDeg, -180.0, 180.0)
			if ev.Changed || ev.DragEnd {
				v := ev.Value
				e.handleSliderChange(&e.slRotateDeg, sIdx, sec, "Rotate", func(s *Section) { s.RotateDeg = v })
			}
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			mn := clampF64(0.5*(expTop+expBot), 0.4, 8.0)
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Super-Ellipse M/N", fmt.Sprintf("%.2f", mn), &e.slSuperMN, mn, 0.4, 8.0)
			if ev.Changed || ev.DragEnd {
				v := ev.Value
				e.handleSliderChange(&e.slSuperMN, sIdx, sec, "Super-Ellipse M/N", func(s *Section) {
					prevN := len(s.ContourYZ)
					s.Shape = "superellipse"
					s.ExpTop = v
					s.ExpBot = v
					resampleContourPreservingCount(s, prevN, e.vertexCount())
				})
			}
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Upper Chine / Exp", fmt.Sprintf("%.2f", expTop), &e.slExpTop, expTop, 0.4, 8.0)
			if ev.Changed || ev.DragEnd {
				v := ev.Value
				e.handleSliderChange(&e.slExpTop, sIdx, sec, "Upper Exponent", func(s *Section) {
					prevN := len(s.ContourYZ)
					if s.Shape == "" || s.Shape == "ellipse" {
						s.Shape = "superellipse"
					}
					s.ExpTop = v
					resampleContourPreservingCount(s, prevN, e.vertexCount())
				})
			}
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Lower Chine / Exp", fmt.Sprintf("%.2f", expBot), &e.slExpBot, expBot, 0.4, 8.0)
			if ev.Changed || ev.DragEnd {
				v := ev.Value
				e.handleSliderChange(&e.slExpBot, sIdx, sec, "Lower Exponent", func(s *Section) {
					prevN := len(s.ContourYZ)
					if s.Shape == "" || s.Shape == "ellipse" {
						s.Shape = "superellipse"
					}
					s.ExpBot = v
					resampleContourPreservingCount(s, prevN, e.vertexCount())
				})
			}
			return d
		}),
	}

	if sec.OpenLoop {
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Arc Start (deg)", fmt.Sprintf("%.0f deg", arcStart), &e.slArcStart, arcStart, 0.0, 360.0)
				if ev.Changed || ev.DragEnd {
					v := ev.Value
					e.handleSliderChange(&e.slArcStart, sIdx, sec, "Open Arc Start", func(s *Section) {
						prevN := len(s.ContourYZ)
						s.OpenArcStartDeg = v
						if s.OpenArcEndDeg <= v+15.0 {
							s.OpenArcEndDeg = math.Min(540.0, v+15.0)
						}
						resampleContourPreservingCount(s, prevN, e.vertexCount())
					})
				}
				return d
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Arc End (deg)", fmt.Sprintf("%.0f deg", arcEnd), &e.slArcEnd, arcEnd, 15.0, 540.0)
				if ev.Changed || ev.DragEnd {
					v := ev.Value
					e.handleSliderChange(&e.slArcEnd, sIdx, sec, "Open Arc End", func(s *Section) {
						prevN := len(s.ContourYZ)
						if v <= s.OpenArcStartDeg+15.0 {
							v = s.OpenArcStartDeg + 15.0
						}
						s.OpenArcEndDeg = v
						resampleContourPreservingCount(s, prevN, e.vertexCount())
					})
				}
				return d
			}),
		)
	}

	dims := layout.Inset{Bottom: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	if e.sliderActive != nil && !e.sliderActive.Dragging() {
		e.finishSliderDrag()
	}
	return dims
}

func (e *Editor) mutateStation(sIdx int, desc string, mut func(*Section)) {
	if sIdx < 0 || sIdx >= len(e.sections) {
		return
	}
	if !e.autoApply {
		if e.pendingSec == nil {
			cp := e.sections[sIdx].Clone()
			e.pendingSec = &cp
		}
		mut(e.pendingSec)
		return
	}
	e.pendingSec = nil
	updated := e.sections[sIdx].Clone()
	mut(&updated)
	e.commitStation(sIdx, updated, desc)
}

func (e *Editor) applyPending() {
	if e.pendingSec == nil || len(e.sections) == 0 {
		return
	}
	sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
	cp := e.pendingSec.Clone()
	e.pendingSec = nil
	e.commitStation(sIdx, cp, "Apply Cross-Section")
}

func (e *Editor) previewStation(sIdx int, updated Section) {
	if sIdx >= 0 && sIdx < len(e.sections) {
		e.sections[sIdx] = updated.Clone()
	}
	if e.cb.OnPreview != nil {
		e.cb.OnPreview(sIdx, updated.Clone())
	}
}

func (e *Editor) commitStation(sIdx int, updated Section, desc string) {
	committedIdx := sIdx
	if sIdx >= 0 && sIdx < len(e.sections) {
		e.sections[sIdx] = updated.Clone()
		e.activeStation = SortSections(e.sections, sIdx)
		committedIdx = e.activeStation
	}
	if e.cb.OnCommit != nil {
		e.cb.OnCommit(committedIdx, updated.Clone(), desc)
	}
}

func (e *Editor) handleSliderChange(sl *widget.Float, sIdx int, sec Section, field string, mut func(*Section)) {
	if !e.autoApply {
		e.mutateStation(sIdx, field, mut)
		return
	}
	if sl != nil && sl.Dragging() {
		if e.sliderActive != sl {
			if e.sliderActive != nil {
				e.finishSliderDrag()
			}
			e.sliderActive = sl
			e.sliderField = field
			e.sliderStaIdx = sIdx
			e.sliderCurSec = sec.Clone()
			e.sliderDirty = false
		}
		mut(&e.sliderCurSec)
		e.sliderDirty = true
		e.previewStation(e.sliderStaIdx, e.sliderCurSec)
		return
	}
	if e.sliderActive == sl {
		mut(&e.sliderCurSec)
		e.sliderDirty = true
		e.finishSliderDrag()
		return
	}
	e.mutateStation(sIdx, field, mut)
}

func (e *Editor) finishSliderDrag() {
	if e.sliderActive == nil {
		return
	}
	sIdx := e.sliderStaIdx
	field := e.sliderField
	finalSec := e.sliderCurSec.Clone()
	dirty := e.sliderDirty
	e.sliderActive = nil
	e.sliderDirty = false
	if dirty {
		e.commitStation(sIdx, finalSec, field)
	}
}

func (e *Editor) splitStationLocally(sIdx int) {
	if len(e.sections) == 0 {
		return
	}
	sIdx = clampInt(sIdx, 0, len(e.sections)-1)
	sec := e.sections[sIdx]
	dx := 0.25
	if sIdx+1 < len(e.sections) {
		gap := e.sections[sIdx+1].StationX - sec.StationX
		if gap < 0.005 {
			return
		}
		dx = math.Min(dx, gap*0.45)
	}
	dup := sec.Clone()
	dup.StationX = sec.StationX + dx
	e.sections = append(e.sections[:sIdx+1], append([]Section{dup}, e.sections[sIdx+1:]...)...)
	e.activeStation = SortSections(e.sections, sIdx+1)
}

func (e *Editor) extrudeStationLocally(sIdx int) {
	if len(e.sections) == 0 {
		return
	}
	if sIdx == 0 {
		fwd := e.sections[0]
		ext := fwd.Clone()
		ext.StationX = fwd.StationX - 0.75
		ext.Width = math.Max(0.12, fwd.Width*0.75)
		ext.Height = math.Max(0.12, fwd.Height*0.75)
		for i := range ext.ContourYZ {
			ext.ContourYZ[i][0] *= 0.75
			ext.ContourYZ[i][1] *= 0.75
		}
		e.sections = append([]Section{ext}, e.sections...)
		e.activeStation = 0
		return
	}
	aft := e.sections[len(e.sections)-1]
	ext := aft.Clone()
	ext.StationX = aft.StationX + 0.85
	ext.Width = math.Max(0.18, aft.Width*0.92)
	ext.Height = math.Max(0.18, aft.Height*0.92)
	for i := range ext.ContourYZ {
		ext.ContourYZ[i][0] *= 0.92
		ext.ContourYZ[i][1] *= 0.92
	}
	e.sections = append(e.sections, ext)
	e.activeStation = len(e.sections) - 1
}

// resampleContourPreservingCount preserves a section's custom vertex density
// (e.g. 32v/64v) across parametric preset/exponent/open-arc edits while clearing
// ContourYZ back to nil for default-density sections.
func resampleContourPreservingCount(s *Section, prevCount, defaultCount int) {
	s.ContourYZ = nil
	s.VertexMeta = nil
	if prevCount >= 3 && prevCount != defaultCount {
		s.ContourYZ = ContourPoints(*s, prevCount)
		s.RotateDeg = 0
		s.OffsetY = 0
	}
}
