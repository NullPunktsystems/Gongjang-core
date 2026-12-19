package startscreen

import (
	"image"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func industrialPanel(gtx layout.Context, th *theme.Theme, elevated bool, content layout.Widget) layout.Dimensions {
	rad := gtx.Dp(hubPanelRadius)
	bg := th.Pal.BgPanel
	border := th.Pal.BorderSubtle
	if elevated {
		border = th.Pal.BorderStrong
	}
	macro := op.Record(gtx.Ops)
	dims := content(gtx)
	call := macro.Stop()

	w := max(dims.Size.X, gtx.Constraints.Min.X)
	h := max(dims.Size.Y, gtx.Constraints.Min.Y)
	box := image.Rect(0, 0, w, h)
	rr := clip.UniformRRect(box, rad)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	cStack := rr.Push(gtx.Ops)
	call.Add(gtx.Ops)
	cStack.Pop()
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	return layout.Dimensions{Size: box.Max}
}

func layoutHubTabs(gtx layout.Context, th *theme.Theme, labels []string, active int, clicks []widget.Clickable, onSelect func(int)) layout.Dimensions {
	tabH := gtx.Dp(unit.Dp(28))
	rad := gtx.Dp(hubControlRadius)
	tabBtn := func(idx int, lblText string) layout.FlexChild {
		if idx < len(clicks) {
			for clicks[idx].Clicked(gtx) {
				if onSelect != nil {
					onSelect(idx)
				}
			}
		}
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var clk *widget.Clickable
			if idx < len(clicks) {
				clk = &clicks[idx]
			}
			isActive := idx == active
			draw := func(gtx layout.Context) layout.Dimensions {
				hovered := false
				if clk != nil {
					hovered, _ = trackHover(gtx, clk)
				}
				macro := op.Record(gtx.Ops)
				dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, lblText)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					if isActive {
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
					} else {
						lbl.Font.Weight = font.Medium
						lbl.Color = th.Pal.TextSecondary
					}
					return components.CenteredLabel(gtx, tabH, layout.Center, lbl)
				})
				call := macro.Stop()
				rect := image.Rect(0, 0, dims.Size.X, tabH)
				rr := clip.UniformRRect(rect, rad)
				if isActive {
					paint.FillShape(gtx.Ops, th.Pal.BgActive, rr.Op(gtx.Ops))
					indH := max(2, gtx.Dp(unit.Dp(2)))
					paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{
						Min: image.Pt(gtx.Dp(unit.Dp(4)), tabH-indH),
						Max: image.Pt(max(gtx.Dp(unit.Dp(4))+1, dims.Size.X-gtx.Dp(unit.Dp(4))), tabH),
					}.Op())
				} else if hovered {
					paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
				}
				addPointerCursor(gtx, rect)
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: rect.Max}
			}
			if clk == nil {
				return draw(gtx)
			}
			return clk.Layout(gtx, draw)
		})
	}
	var children [3]layout.FlexChild
	n := min(len(labels), len(children))
	for i := 0; i < n; i++ {
		children[i] = tabBtn(i, labels[i])
	}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children[:n]...)
	})
	call := macro.Stop()
	frame := image.Rect(0, 0, dims.Size.X, dims.Size.Y)
	rr := clip.UniformRRect(frame, rad)
	paint.FillShape(gtx.Ops, th.Pal.BgControl, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: frame.Max}
}
