package ide

import (
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const (
	statusBarHeightDp       = 22
	orientationHintHeightDp = 28
)

// SplitMode selects single or dual-pane viewport layout.
type SplitMode uint8

const (
	SplitSingle SplitMode = iota
	SplitHorizontal
	SplitVertical
)

// SplitViewport manages a single or drag-resizable dual-pane viewport container.
type SplitViewport struct {
	Mode     SplitMode
	Ratio    float32 // 0.2..0.8 fraction allocated to primary viewport
	splitter components.DragSplitter
}

// NewSplitViewport constructs a single-pane SplitViewport with 50/50 split ratio.
func NewSplitViewport() *SplitViewport {
	return &SplitViewport{
		Mode:  SplitSingle,
		Ratio: 0.5,
	}
}

// ClampRatio keeps Ratio inside [0.2, 0.8].
func (sv *SplitViewport) ClampRatio() {
	if sv.Ratio <= 0 {
		sv.Ratio = 0.5
	}
	if sv.Ratio < 0.2 {
		sv.Ratio = 0.2
	}
	if sv.Ratio > 0.8 {
		sv.Ratio = 0.8
	}
}

// Layout draws primary alone when Mode == SplitSingle or secondary == nil,
// otherwise splits the available area with an interactive DragSplitter.
func (sv *SplitViewport) Layout(
	gtx layout.Context,
	th *theme.Theme,
	primary layout.Widget,
	secondary layout.Widget,
) layout.Dimensions {
	sv.ClampRatio()
	w := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y

	if sv.Mode == SplitSingle || secondary == nil {
		if primary == nil {
			return layout.Dimensions{Size: image.Pt(w, h)}
		}
		pgtx := gtx
		pgtx.Constraints = layout.Exact(image.Pt(w, h))
		return primary(pgtx)
	}

	var deltaPx int
	if sv.Mode == SplitHorizontal {
		splitW := max(5, gtx.Dp(unit.Dp(5)))
		availW := max(0, w-splitW)
		leftW := int(float32(availW) * sv.Ratio)
		rightW := max(0, availW-leftW)

		dims := layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				pgtx := gtx
				pgtx.Constraints = layout.Exact(image.Pt(leftW, h))
				if primary != nil {
					primary(pgtx)
				}
				return layout.Dimensions{Size: image.Pt(leftW, h)}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return sv.splitter.LayoutVertical(gtx, th, &deltaPx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				sgtx := gtx
				sgtx.Constraints = layout.Exact(image.Pt(rightW, h))
				secondary(sgtx)
				return layout.Dimensions{Size: image.Pt(rightW, h)}
			}),
		)
		if deltaPx != 0 && availW > 0 {
			sv.Ratio += float32(deltaPx) / float32(availW)
			sv.ClampRatio()
		}
		return dims
	}

	// SplitVertical
	splitH := max(5, gtx.Dp(unit.Dp(5)))
	availH := max(0, h-splitH)
	topH := int(float32(availH) * sv.Ratio)
	botH := max(0, availH-topH)

	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			pgtx := gtx
			pgtx.Constraints = layout.Exact(image.Pt(w, topH))
			if primary != nil {
				primary(pgtx)
			}
			return layout.Dimensions{Size: image.Pt(w, topH)}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return sv.splitter.LayoutHorizontal(gtx, th, &deltaPx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sgtx := gtx
			sgtx.Constraints = layout.Exact(image.Pt(w, botH))
			secondary(sgtx)
			return layout.Dimensions{Size: image.Pt(w, botH)}
		}),
	)
	if deltaPx != 0 && availH > 0 {
		sv.Ratio += float32(deltaPx) / float32(availH)
		sv.ClampRatio()
	}
	return dims
}

// OrientationHint renders a calm, dismissible first-run orientation strip
// across the top of the viewport (e.g., navigation controls & Ctrl+K hint).
type OrientationHint struct {
	Text       string
	Dismissed  bool
	dismissClk widget.Clickable
}

// Layout draws the dismissible orientation banner when !Dismissed and Text != "".
func (h *OrientationHint) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if h.Dismissed || strings.TrimSpace(h.Text) == "" || th == nil {
		return layout.Dimensions{}
	}
	barH := gtx.Dp(unit.Dp(orientationHintHeightDp))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgElevated, clip.Rect{Max: image.Pt(w, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(w, barH)}.Op())

	return components.HRow(gtx, barH, unit.Dp(10),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, h.Text)
			lbl.TextSize = ideMinTextSp
			lbl.Color = th.Pal.TextSecondary
			lbl.MaxLines = 1
			return components.CenteredLabel(gtx, barH, layout.W, lbl)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.ToolButton(gtx, th, &h.dismissClk, "Dismiss", false, func() {
				h.Dismissed = true
			})
		}),
	)
}

// StatusCell describes one inline monochrome telemetry cell in the 1px hairline
// bottom status bar (zero status dots, zero boxed pills).
type StatusCell struct {
	Label string
	Value string
	Right bool // true aligns cell to right side of status bar
}

// LayoutStatusBar draws a 22dp 1px-hairline bottom status bar with crisp
// inline monochrome telemetry cells separated by 1px vertical hairlines.
func LayoutStatusBar(gtx layout.Context, th *theme.Theme, cells []StatusCell) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	h := gtx.Dp(unit.Dp(statusBarHeightDp))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(w, 1)}.Op())

	var leftCells, rightCells []StatusCell
	for _, c := range cells {
		if c.Right {
			rightCells = append(rightCells, c)
		} else {
			leftCells = append(leftCells, c)
		}
	}

	children := make([]layout.FlexChild, 0, len(cells)*2+1)
	for i := 0; i < len(leftCells); i++ {
		cell := leftCells[i]
		if i > 0 {
			children = append(children, statusHairline(th, h))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutStatusCell(gtx, th, h, cell)
		}))
	}
	children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
	}))
	for i := 0; i < len(rightCells); i++ {
		cell := rightCells[i]
		if i > 0 {
			children = append(children, statusHairline(th, h))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutStatusCell(gtx, th, h, cell)
		}))
	}

	return components.HRow(gtx, h, unit.Dp(8), children...)
}

func statusHairline(th *theme.Theme, h int) layout.FlexChild {
	return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		pad := gtx.Dp(unit.Dp(4))
		return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
				Min: image.Pt(0, pad),
				Max: image.Pt(1, max(pad+1, h-pad)),
			}.Op())
			return layout.Dimensions{Size: image.Pt(1, h)}
		})
	})
}

func layoutStatusCell(gtx layout.Context, th *theme.Theme, h int, cell StatusCell) layout.Dimensions {
	text := cell.Value
	if cell.Label != "" {
		if text != "" {
			text = cell.Label + ": " + text
		} else {
			text = cell.Label
		}
	}
	lbl := material.Body2(th.Mat, text)
	lbl.TextSize = ideMinTextSp
	lbl.Font.Typeface = font.Typeface("monospace")
	lbl.Color = th.Pal.TextSecondary
	lbl.MaxLines = 1
	return components.CenteredLabel(gtx, h, layout.W, lbl)
}
