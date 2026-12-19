package workbench

import (
	"image"
	"math"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Quad CAD pane indices for a 4-pane interactive workspace.
const (
	QuadPaneIso   = 0
	QuadPaneTop   = 1
	QuadPaneLeft  = 2
	QuadPaneFront = 3
)

// QuadPaneSpec describes the label and default projection of one quad viewport pane.
type QuadPaneSpec struct {
	Label  string
	Preset camera.Preset
	Ortho  bool
	Accent bool
}

// DefaultQuadPaneSpecs returns the standard 4-view CAD layout (Iso/Top/Left/Front).
func DefaultQuadPaneSpecs() [4]QuadPaneSpec {
	return [4]QuadPaneSpec{
		{Label: "ISO · PERSP", Preset: camera.PresetIso, Ortho: false, Accent: true},
		{Label: "TOP · ORTHO", Preset: camera.PresetTop, Ortho: true, Accent: false},
		{Label: "LEFT · ORTHO", Preset: camera.PresetLeft, Ortho: true, Accent: false},
		{Label: "FRONT · ORTHO", Preset: camera.PresetFront, Ortho: true, Accent: false},
	}
}

// QuadWorkspaceState tracks the split ratios, active pane, and maximize toggle
// for a 2x2 draggable quad viewport workspace.
type QuadWorkspaceState struct {
	ColRatio   float32
	RowRatio   float32
	ActivePane int
	Maximized  bool
	MaxPaneIdx int
	colSplit   components.DragSplitter
	rowSplit   components.DragSplitter
}

// ToggleMaximize toggles full-area expansion for paneIdx (0..3).
func (q *QuadWorkspaceState) ToggleMaximize(paneIdx int) {
	if q == nil || paneIdx < 0 || paneIdx >= 4 {
		return
	}
	if q.Maximized && q.MaxPaneIdx == paneIdx {
		q.Maximized = false
		return
	}
	q.Maximized = true
	q.MaxPaneIdx = paneIdx
	q.ActivePane = paneIdx
}

// LayoutQuadWorkspace renders either the single maximized pane or a 2x2 grid
// of panes separated by draggable vertical/horizontal splitters.
func LayoutQuadWorkspace(
	gtx layout.Context,
	th *theme.Theme,
	st *QuadWorkspaceState,
	renderPane func(gtx layout.Context, paneIdx int) layout.Dimensions,
) layout.Dimensions {
	if st == nil || renderPane == nil {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	if st.ColRatio == 0 {
		st.ColRatio = 0.5
	}
	if st.RowRatio == 0 {
		st.RowRatio = 0.5
	}
	if st.Maximized && st.MaxPaneIdx >= 0 && st.MaxPaneIdx < 4 {
		return renderPane(gtx, st.MaxPaneIdx)
	}

	totalW := max(2, gtx.Constraints.Max.X)
	totalH := max(2, gtx.Constraints.Max.Y)
	splitPx := max(DockSplitterHitDp, gtx.Dp(unit.Dp(DockSplitterHitDp)))
	availW := max(2, totalW-splitPx)
	availH := max(2, totalH-splitPx)
	minW := gtx.Dp(unit.Dp(120))
	minH := gtx.Dp(unit.Dp(90))

	st.ColRatio = ClampDockSplitRatio(st.ColRatio, availW, minW, minW)
	st.RowRatio = ClampDockSplitRatio(st.RowRatio, availH, minH, minH)

	leftW := int(math.Round(float64(availW) * float64(st.ColRatio)))
	rightW := max(1, availW-leftW)
	topH := int(math.Round(float64(availH) * float64(st.RowRatio)))
	botH := max(1, availH-topH)

	layoutRow := func(gtx layout.Context, rowH, leftIdx, rightIdx int) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				pgtx := gtx
				pgtx.Constraints = layout.Exact(image.Pt(leftW, rowH))
				return renderPane(pgtx, leftIdx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				sgtx := gtx
				sgtx.Constraints = layout.Exact(image.Pt(splitPx, rowH))
				var dx int
				dims := st.colSplit.LayoutVertical(sgtx, th, &dx)
				if dx != 0 && availW > 0 {
					st.ColRatio = ClampDockSplitRatio(st.ColRatio+float32(dx)/float32(availW), availW, minW, minW)
				}
				return dims
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				pgtx := gtx
				pgtx.Constraints = layout.Exact(image.Pt(rightW, rowH))
				return renderPane(pgtx, rightIdx)
			}),
		)
	}

	paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect{Max: image.Pt(totalW, totalH)}.Op())
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutRow(gtx, topH, QuadPaneIso, QuadPaneTop)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sgtx := gtx
			sgtx.Constraints = layout.Exact(image.Pt(totalW, splitPx))
			var dy int
			dims := st.rowSplit.LayoutHorizontal(sgtx, th, &dy)
			if dy != 0 && availH > 0 {
				st.RowRatio = ClampDockSplitRatio(st.RowRatio+float32(dy)/float32(availH), availH, minH, minH)
			}
			return dims
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutRow(gtx, botH, QuadPaneLeft, QuadPaneFront)
		}),
	)
}
