package components

import (
	"image"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// SegmentedStrip renders an Industrial CAD flush segmented switcher strip with
// BgSelection active fill, a crisp 2px bottom AccentPrimary hairline, and
// TextPrimary SemiBold active typography (zero solid orange fill pills).
func SegmentedStrip(
	gtx layout.Context,
	th *theme.Theme,
	clicks []*widget.Clickable,
	labels []string,
	active []bool,
	stripH int,
	onClick func(idx int),
) layout.Dimensions {
	if th == nil || len(labels) == 0 || len(clicks) == 0 {
		return layout.Dimensions{}
	}
	n := min(len(labels), len(clicks))
	if stripH <= 0 {
		stripH = gtx.Dp(unit.Dp(24))
	}
	radius := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(unit.Dp(1)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		curX := 0
		for i := 0; i < n; i++ {
			clk := clicks[i]
			if clk == nil {
				continue
			}
			for clk.Clicked(gtx) {
				if onClick != nil {
					onClick(i)
				}
			}
			isActive := i < len(active) && active[i]
			lblText := labels[i]

			off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
			segGtx := gtx
			segGtx.Constraints.Min = image.Point{}
			segGtx.Constraints.Max = image.Pt(max(0, gtx.Constraints.Max.X-curX), stripH)

			d := clk.Layout(segGtx, func(gtx layout.Context) layout.Dimensions {
				hovered := clk.Hovered()
				innerMacro := op.Record(gtx.Ops)
				innerDims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, lblText)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					if isActive {
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
					} else {
						lbl.Color = th.Pal.TextSecondary
					}
					return CenteredLabel(gtx, stripH, layout.Center, lbl)
				})
				innerCall := innerMacro.Stop()

				segW := innerDims.Size.X
				segRect := image.Rect(0, 0, segW, stripH)
				if isActive {
					paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(segRect).Op())
					paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{
						Min: image.Pt(0, max(0, stripH-2)),
						Max: image.Pt(segW, stripH),
					}.Op())
				} else if hovered {
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(segRect).Op())
				}
				if i > 0 {
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(1, stripH)}.Op())
				}
				innerCall.Add(gtx.Ops)
				return layout.Dimensions{Size: image.Pt(segW, stripH)}
			})
			off.Pop()
			curX += d.Size.X
		}
		return layout.Dimensions{Size: image.Pt(curX, stripH)}
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, dims.Size.X, dims.Size.Y)
	rr := clip.UniformRRect(rect, radius)
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return dims
}
