package components

import (
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"image"
	"image/color"
)

// CompactActionButton renders a full-width or intrinsic 30dp bordered industrial
// button (used in the Cross-Section Editor and inspector toolbars).
func CompactActionButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, active bool, accentCol color.NRGBA, onClick func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onClick != nil {
				onClick()
			}
		}
	}
	h := gtx.Dp(unit.Dp(24))
	r := gtx.Dp(unit.Dp(1))

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered := clk != nil && clk.Hovered()
		macro := op.Record(gtx.Ops)
		igtx := gtx
		igtx.Constraints.Min = image.Pt(gtx.Constraints.Min.X, 0)
		igtx.Constraints.Max.Y = h
		dims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(11.5)
			lbl.MaxLines = 1
			if active || accentCol.A > 0 {
				lbl.Font.Weight = font.SemiBold
			}
			lbl.Color = th.Pal.TextPrimary
			return CenteredLabel(gtx, h, layout.Center, lbl)
		})
		call := macro.Stop()

		w := max(dims.Size.X, gtx.Constraints.Min.X)
		rect := image.Rect(0, 0, w, h)
		rr := clip.UniformRRect(rect, r)
		bg := th.Pal.BgElevated
		border := th.Pal.BorderSubtle
		if active {
			ac := th.Pal.AccentPrimary
			if accentCol.A > 0 {
				ac = accentCol
			}
			bg = th.Pal.BgSelection
			border = ac
		} else if accentCol.A > 0 {
			bg = th.Pal.BgElevated
			if hovered {
				bg = th.Pal.BgHover
			}
			border = accentCol
		} else if hovered {
			bg = th.Pal.BgHover
			border = th.Pal.BorderStrong
		}
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// ContextMenuItem describes one action entry in FloatingContextMenu.
type ContextMenuItem struct {
	Label    string
	Click    *widget.Clickable
	Danger   bool
	Disabled bool
}

// FloatingContextMenu renders a floating industrial context menu plate with a
// dark surface, 1px border, >=12.5sp item labels, hover highlight, and crimson
// danger styling.
func FloatingContextMenu(gtx layout.Context, th *theme.Theme, items []ContextMenuItem) layout.Dimensions {
	if len(items) == 0 {
		return layout.Dimensions{}
	}
	menuW := gtx.Dp(unit.Dp(196))
	if gtx.Constraints.Max.X > 0 && menuW > gtx.Constraints.Max.X {
		menuW = gtx.Constraints.Max.X
	}
	rowH := gtx.Dp(unit.Dp(26))
	padV := gtx.Dp(unit.Dp(4))
	r := gtx.Dp(unit.Dp(2))
	rowR := gtx.Dp(unit.Dp(1))

	bg := withAlpha(th.Pal.BgPanel, 0xF5)
	border := th.Pal.BorderStrong
	dangerCol := th.Pal.StatusCritical
	if dangerCol.A == 0 {
		dangerCol = color.NRGBA{R: 0xEF, G: 0x44, B: 0x44, A: 0xFF}
	}

	mgtx := gtx
	mgtx.Constraints = layout.Constraints{
		Min: image.Pt(menuW, 0),
		Max: image.Pt(menuW, gtx.Constraints.Max.Y),
	}

	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(mgtx, func(gtx layout.Context) layout.Dimensions {
		innerW := gtx.Constraints.Max.X
		var list layout.List
		list.Axis = layout.Vertical
		return list.Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
			it := items[i]
			drawRow := func(gtx layout.Context) layout.Dimensions {
				hovered := !it.Disabled && it.Click != nil && it.Click.Hovered()
				rowRect := image.Rect(0, 0, innerW, rowH)
				if hovered {
					hoverBg := th.Pal.BgHover
					if it.Danger {
						hoverBg = withAlpha(dangerCol, 42)
					}
					paint.FillShape(gtx.Ops, hoverBg, clip.UniformRRect(rowRect, rowR).Op(gtx.Ops))
				}
				rgtx := gtx
				rgtx.Constraints = layout.Exact(rowRect.Max)
				layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, it.Label)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					switch {
					case it.Disabled:
						lbl.Color = th.Pal.TextMuted
					case it.Danger:
						lbl.Color = dangerCol
						lbl.Font.Weight = font.Medium
					default:
						lbl.Color = th.Pal.TextPrimary
					}
					return CenteredLabel(gtx, rowH, layout.W, lbl)
				})
				return layout.Dimensions{Size: rowRect.Max}
			}

			if it.Disabled || it.Click == nil {
				return drawRow(gtx)
			}
			return it.Click.Layout(gtx, drawRow)
		})
	})
	call := macro.Stop()

	totalH := dims.Size.Y
	if totalH < len(items)*rowH+2*padV {
		totalH = len(items)*rowH + 2*padV
	}
	rect := image.Rect(0, 0, menuW, totalH)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}
