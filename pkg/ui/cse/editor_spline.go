package cse

import (
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// ToggleSmoothContour toggles smooth cubic Bezier/Catmull-Rom interpolation on
// the active station, materializing ContourYZ from the parametric shape if needed.
func (e *Editor) ToggleSmoothContour() bool {
	if len(e.sections) == 0 {
		return false
	}
	sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
	vertCount := e.vertexCount()
	e.mutateStation(sIdx, "Toggle Smooth Contour", func(s *Section) {
		nextSmooth := !s.SmoothContour
		if nextSmooth {
			bakeContourTransform(s, *s, vertCount)
		}
		s.SmoothContour = nextSmooth
	})
	return true
}

// SetSmoothContour explicitly sets smooth spline mode on the active station.
func (e *Editor) SetSmoothContour(smooth bool) bool {
	if len(e.sections) == 0 {
		return false
	}
	sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
	sec := e.currentSection(sIdx)
	if sec.SmoothContour == smooth {
		return false
	}
	vertCount := e.vertexCount()
	e.mutateStation(sIdx, "Contour Curve Mode", func(s *Section) {
		if smooth {
			bakeContourTransform(s, *s, vertCount)
		}
		s.SmoothContour = smooth
	})
	return true
}

// ToggleSelectedHardCorner toggles the HardCorner (sharp chine crease) flag on
// all currently selected vertices (and their symmetry partners when enabled).
func (e *Editor) ToggleSelectedHardCorner() bool {
	if len(e.sections) == 0 {
		return false
	}
	sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
	sec := e.currentSection(sIdx)
	pts := ContourPoints(sec, e.vertexCount())
	sel := e.sortedSelectedVerts(len(pts))
	if len(sel) == 0 {
		return false
	}
	updated := toggleHardCornerWithCount(sec, sel, e.xMirror, e.yMirror, len(pts))
	e.mutateStation(sIdx, "Toggle Sharp Chine", func(s *Section) {
		*s = updated.Clone()
	})
	return true
}

// ResetSelectedTangents resets explicit tangent handles on the currently
// selected vertices back to automatic Catmull-Rom synthesis.
func (e *Editor) ResetSelectedTangents() bool {
	if len(e.sections) == 0 {
		return false
	}
	sIdx := clampInt(e.activeStation, 0, len(e.sections)-1)
	sec := e.currentSection(sIdx)
	pts := ContourPoints(sec, e.vertexCount())
	sel := e.sortedSelectedVerts(len(pts))
	if len(sel) == 0 {
		return false
	}
	updated := ResetVertexTangents(sec, sel, e.xMirror, e.yMirror)
	e.mutateStation(sIdx, "Reset Vertex Tangents", func(s *Section) {
		*s = updated.Clone()
	})
	return true
}

func (e *Editor) layoutCurveModeControls(
	gtx layout.Context,
	th *theme.Theme,
	sIdx int,
	sec Section,
	sel []int,
) layout.Dimensions {
	modeIdx := 0
	if sec.SmoothContour {
		modeIdx = 1
	}
	anyHard := false
	hasExplicitTan := false
	for _, idx := range sel {
		m := vertexMetaAt(sec, idx)
		if m.HardCorner {
			anyHard = true
		}
		if m.HasInTangent || m.HasOutTangent {
			hasExplicitTan = true
		}
	}

	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(2), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.SegmentedControl(gtx, th, []string{"Polyline", "Smooth Spline"}, modeIdx, e.curveModeClicks[:], components.SegmentedOpts{FullWidth: true, HeightDp: unit.Dp(24)}, func(idx int) {
						e.SetSmoothContour(idx == 1)
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return components.Button(gtx, th, &e.btnHardCorner, "Chine Crease (C)", components.ButtonSecondary, components.ButtonCompact, anyHard, func() {
								e.ToggleSelectedHardCorner()
							}, components.ButtonOpts{Disabled: len(sel) == 0, Machined: true})
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return components.Button(gtx, th, &e.btnResetTangents, "Auto Tangents", components.ButtonSecondary, components.ButtonCompact, false, func() {
								e.ResetSelectedTangents()
							}, components.ButtonOpts{Disabled: !sec.SmoothContour || len(sel) == 0 || !hasExplicitTan, Machined: true})
						})
					}),
				)
			}),
		)
	})
}
