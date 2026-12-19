package engpanels

import (
	"image"
	"math"
	"strings"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const minPanelTextSize = unit.Sp(12)

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func panelScrollList(
	gtx layout.Context,
	th *theme.Theme,
	list *widget.List,
	length int,
	element layout.ListElement,
) layout.Dimensions {
	if list == nil {
		return layout.Dimensions{}
	}
	list.Axis = layout.Vertical
	return list.Layout(gtx, length, element)
}

func toolbarLabel(gtx layout.Context, th *theme.Theme, text string) layout.Dimensions {
	lbl := components.Label(th, text)
	lbl.TextSize = minPanelTextSize
	lbl.Color = th.Pal.TextMuted
	lbl.MaxLines = 1
	return lbl.Layout(gtx, th)
}

func textLinesPanel(gtx layout.Context, th *theme.Theme, lines []string) layout.Dimensions {
	if len(lines) == 0 {
		return layout.Dimensions{}
	}
	return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := components.Label(th, strings.Join(lines, "\n"))
		lbl.TextSize = minPanelTextSize
		lbl.Color = th.Pal.TextMuted
		return lbl.Layout(gtx, th)
	})
}

func hairlineDivider(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(w, 1)}.Op())
	return layout.Dimensions{Size: image.Pt(w, 1)}
}
