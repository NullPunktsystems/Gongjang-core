package cse

import (
	"fmt"
	"image/color"
	"math"
	"sort"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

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
				e.mutateStation(sIdx, "Merge Vertices", func(s *Section) {
					*s = MergeVertices(*s, sel)
				})
			}
		}
	}

	matLabels := make([]string, len(e.cfg.MaterialTags))
	matIdx := 0
	for i := 0; i < len(e.cfg.MaterialTags); i++ {
		matLabels[i] = e.cfg.MaterialTags[i].Label
		if e.cfg.MaterialTags[i].ID == sec.PanelMaterial {
			matIdx = i
		}
	}
	if len(e.matClicks) != len(e.cfg.MaterialTags) {
		e.matClicks = make([]widget.Clickable, len(e.cfg.MaterialTags))
	}

	blendFactor := float64(e.slBlend.Value)
	if blendFactor <= 0 {
		blendFactor = 0.5
		e.slBlend.Value = 0.5
	}

	minVerts := 4
	if sec.OpenLoop {
		minVerts = 3
	}
	canDelete := len(sel) >= 1 && len(pts)-len(sel) >= minVerts

	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.FlyoutCategoryHeader(gtx, th, nil, "Vertex Tools & Panel Material", true, nil)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Constraints.Max.X
										return components.CompactActionButton(gtx, th, &e.btnStraighten, "Straighten", len(sel) >= 3, color.NRGBA{}, func() {
											if len(sel) < 3 {
												return
											}
											e.mutateStation(sIdx, "Straighten Vertices", func(s *Section) {
												*s = StraightenVertices(*s, sel)
											})
										})
									})
								}),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Constraints.Max.X
										return components.CompactActionButton(gtx, th, &e.btnMergeVerts, "Merge (M)", len(sel) >= 2, color.NRGBA{}, func() {
											if len(sel) < 2 {
												return
											}
											e.mutateStation(sIdx, "Merge Vertices", func(s *Section) {
												*s = MergeVertices(*s, sel)
											})
										})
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
									delAccent := color.NRGBA{}
									if canDelete {
										delAccent = th.Pal.StatusCritical
									}
									return components.CompactActionButton(gtx, th, &e.btnDelVerts, "Del Verts", canDelete, delAccent, func() {
										e.DeleteSelectedVertices()
									})
								})
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Left: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.X = gtx.Constraints.Max.X
									return components.CompactActionButton(gtx, th, &e.btnClearSel, "Clear", false, color.NRGBA{}, func() {
										clear(e.selectedVerts)
									})
								})
							}),
						)
					}),
				)
			})
		}),
	}

	if len(sel) >= 1 {
		vIdx := sel[0]
		pt := pts[vIdx]
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, fmt.Sprintf("V%d (%d sel)  Y:%+.2f  Z:%+.2f", vIdx, len(sel), pt[0], pt[1]))
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Typeface = font.Typeface("monospace")
						lbl.Color = th.Pal.TextPrimary
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactActionButton(gtx, th, &e.btnNudgeYM, "-Y", false, color.NRGBA{}, func() {
							e.mutateStation(sIdx, "Nudge Vertices", func(s *Section) { *s = NudgeVertices(*s, sel, -0.02, 0) })
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactActionButton(gtx, th, &e.btnNudgeYP, "+Y", false, color.NRGBA{}, func() {
							e.mutateStation(sIdx, "Nudge Vertices", func(s *Section) { *s = NudgeVertices(*s, sel, +0.02, 0) })
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactActionButton(gtx, th, &e.btnNudgeZM, "-Z", false, color.NRGBA{}, func() {
							e.mutateStation(sIdx, "Nudge Vertices", func(s *Section) { *s = NudgeVertices(*s, sel, 0, -0.02) })
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactActionButton(gtx, th, &e.btnNudgeZP, "+Z", false, color.NRGBA{}, func() {
							e.mutateStation(sIdx, "Nudge Vertices", func(s *Section) { *s = NudgeVertices(*s, sel, 0, +0.02) })
						})
					}),
				)
			})
		}))
	}

	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.SegmentedControlFull(gtx, th, []string{"Circle", "Square", "Chine", "Super", "Clip"}, e.blendTargetIdx, e.blendClicks[:], func(idx int) {
					e.blendTargetIdx = idx
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						d, _ := components.FlyoutSliderRow(gtx, th, "Blend", fmt.Sprintf("%.0f%%", blendFactor*100), &e.slBlend)
						return d
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.CompactActionButton(gtx, th, &e.btnApplyBlend, "Blend", false, color.NRGBA{}, func() {
								var clipPtr *Section
								if e.hasCopied {
									clipPtr = &e.copiedSec
								}
								alpha := float64(e.slBlend.Value)
								e.mutateStation(sIdx, "Blend Cross-Section", func(s *Section) {
									target := PresetSection(*s, PresetKind(e.blendTargetIdx), clipPtr)
									*s = BlendSection(*s, target, alpha)
								})
							})
						})
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(2), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, "Panel")
							lbl.TextSize = unit.Sp(12)
							lbl.Color = th.Pal.TextSecondary
							return lbl.Layout(gtx)
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.SegmentedControlFull(gtx, th, matLabels, matIdx, e.matClicks, func(idx int) {
							if idx >= 0 && idx < len(e.cfg.MaterialTags) {
								chosen := e.cfg.MaterialTags[idx].ID
								e.mutateStation(sIdx, "Panel Material", func(s *Section) {
									s.PanelMaterial = chosen
								})
							}
						})
					}),
				)
			})
		}),
	)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (e *Editor) layoutShapeSelector(gtx layout.Context, th *theme.Theme, sIdx int, sec Section) layout.Dimensions {
	activeShape := 0
	switch sec.Shape {
	case "chine":
		activeShape = 1
	case "superellipse", "square":
		activeShape = 2
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.FlyoutCategoryHeader(gtx, th, nil, "Cross-Section Shape & Transform", true, nil)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.SegmentedControlFull(gtx, th, []string{"Ellipse", "Chine", "Super"}, activeShape, e.shapeClicks[:], func(idx int) {
					shapes := []string{"ellipse", "chine", "superellipse"}
					chosen := shapes[idx]
					e.mutateStation(sIdx, "Station Shape", func(s *Section) {
						prevN := len(s.ContourYZ)
						s.Shape = chosen
						if chosen == "ellipse" {
							s.ExpTop = 2.0
							s.ExpBot = 2.0
						} else if chosen == "chine" && s.ExpTop < 1.2 {
							s.ExpTop = 2.2
							s.ExpBot = 1.6
						}
						resampleContourPreservingCount(s, prevN, e.vertexCount())
					})
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(2), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
}

func (e *Editor) layoutStationSliders(gtx layout.Context, th *theme.Theme, sIdx int, sec Section) layout.Dimensions {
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

	components.SetSliderNorm(&e.slRotateDeg, sec.RotateDeg, -180.0, 180.0)
	components.SetSliderNorm(&e.slExpTop, expTop, 0.4, 8.0)
	components.SetSliderNorm(&e.slExpBot, expBot, 0.4, 8.0)
	components.SetSliderNorm(&e.slArcStart, arcStart, 0.0, 360.0)
	components.SetSliderNorm(&e.slArcEnd, arcEnd, 15.0, 540.0)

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
			d, ch := components.FlyoutSliderRow(gtx, th, "Rotate (deg)", fmt.Sprintf("%.0f deg", sec.RotateDeg), &e.slRotateDeg)
			if ch {
				v := components.SliderValue(&e.slRotateDeg, -180.0, 180.0)
				e.handleSliderChange(&e.slRotateDeg, sIdx, sec, "Rotate", func(s *Section) { s.RotateDeg = v })
			}
			return d
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d, ch := components.FlyoutSliderRow(gtx, th, "Upper Chine / Exp", fmt.Sprintf("%.2f", expTop), &e.slExpTop)
			if ch {
				v := components.SliderValue(&e.slExpTop, 0.4, 8.0)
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
			d, ch := components.FlyoutSliderRow(gtx, th, "Lower Chine / Exp", fmt.Sprintf("%.2f", expBot), &e.slExpBot)
			if ch {
				v := components.SliderValue(&e.slExpBot, 0.4, 8.0)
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
				d, ch := components.FlyoutSliderRow(gtx, th, "Arc Start (deg)", fmt.Sprintf("%.0f deg", arcStart), &e.slArcStart)
				if ch {
					v := components.SliderValue(&e.slArcStart, 0.0, 360.0)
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
				d, ch := components.FlyoutSliderRow(gtx, th, "Arc End (deg)", fmt.Sprintf("%.0f deg", arcEnd), &e.slArcEnd)
				if ch {
					v := components.SliderValue(&e.slArcEnd, 15.0, 540.0)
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

	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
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
	if sIdx >= 0 && sIdx < len(e.sections) {
		e.sections[sIdx] = updated.Clone()
		e.activeStation = SortSections(e.sections, sIdx)
	}
	if e.cb.OnCommit != nil {
		e.cb.OnCommit(sIdx, updated.Clone(), desc)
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
	if prevCount >= 3 && prevCount != defaultCount {
		s.ContourYZ = ContourPoints(*s, prevCount)
		s.RotateDeg = 0
		s.OffsetY = 0
	}
}
