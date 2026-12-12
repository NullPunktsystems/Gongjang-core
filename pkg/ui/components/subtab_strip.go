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

// SubTabStrip renders a flush 24dp secondary workspace sub-tab bar with a
// BgHeader fill, 1px BorderSubtle bottom hairline, 0dp radius, 1px right
// separators per tab, and a BgSelection active surface with a 2px bottom
// AccentPrimary hairline.
func SubTabStrip(
	gtx layout.Context,
	th *theme.Theme,
	clicks []widget.Clickable,
	labels []string,
	activeIdx int,
	onSelect func(idx int),
) layout.Dimensions {
	if th == nil || len(labels) == 0 {
		return layout.Dimensions{}
	}
	barH := gtx.Dp(unit.Dp(24))
	barW := gtx.Constraints.Max.X
	if barW < 0 {
		barW = 0
	}

	// Flush 0dp bar background and 1px bottom hairline.
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(barW, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, max(0, barH-1)),
		Max: image.Pt(barW, barH),
	}.Op())

	n := min(len(labels), len(clicks))
	curX := 0
	for i := 0; i < n; i++ {
		lblText := labels[i]
		for clicks[i].Clicked(gtx) {
			if onSelect != nil {
				onSelect(i)
			}
		}
		if curX >= barW {
			break
		}
		off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
		tabGtx := gtx
		tabGtx.Constraints.Min = image.Point{}
		tabGtx.Constraints.Max = image.Pt(max(0, barW-curX), barH)

		d := clicks[i].Layout(tabGtx, func(gtx layout.Context) layout.Dimensions {
			isActive := i == activeIdx
			hovered := clicks[i].Hovered()

			innerMacro := op.Record(gtx.Ops)
			innerDims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, lblText)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				if isActive {
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextPrimary
				} else {
					lbl.Color = th.Pal.TextSecondary
				}
				return CenteredLabel(gtx, barH, layout.Center, lbl)
			})
			innerCall := innerMacro.Stop()

			tabW := innerDims.Size.X
			tabRect := image.Rect(0, 0, tabW, barH)
			if isActive {
				paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(tabRect).Op())
				paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{
					Min: image.Pt(0, max(0, barH-2)),
					Max: image.Pt(tabW, barH),
				}.Op())
			} else if hovered {
				paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(tabRect).Op())
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
					Min: image.Pt(0, max(0, barH-1)),
					Max: image.Pt(tabW, barH),
				}.Op())
			}

			// 1px right separator hairline.
			if tabW > 0 {
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
					Min: image.Pt(tabW-1, 0),
					Max: image.Pt(tabW, barH),
				}.Op())
			}

			innerCall.Add(gtx.Ops)
			return layout.Dimensions{Size: image.Pt(tabW, barH)}
		})
		off.Pop()
		curX += d.Size.X
	}

	return layout.Dimensions{Size: image.Pt(barW, barH)}
}
