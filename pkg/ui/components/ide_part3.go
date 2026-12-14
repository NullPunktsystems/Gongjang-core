package components

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

var contextMenuBlockerTag byte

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

	bg := withAlpha(th.Pal.BgElevated, 0xFA)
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
				var hovered bool
				if !it.Disabled {
					hovered, _ = trackHover(gtx, it.Click)
				}
				rowRect := image.Rect(0, 0, innerW, rowH)
				if hovered {
					hoverBg := th.Pal.BgHover
					hoverBorder := th.Pal.BorderSubtle
					if it.Danger {
						hoverBg = withAlpha(dangerCol, 42)
						hoverBorder = withAlpha(dangerCol, 140)
					}
					rr := clip.UniformRRect(rowRect, rowR)
					paint.FillShape(gtx.Ops, hoverBg, rr.Op(gtx.Ops))
					paint.FillShape(gtx.Ops, hoverBorder, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
				}
				if !it.Disabled && it.Click != nil {
					addPointerCursor(gtx, rowRect)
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
	if th.Dark {
		shadowRect := image.Rect(-1, -1, menuW+1, totalH+1)
		paint.FillShape(gtx.Ops, color.NRGBA{A: 72}, clip.UniformRRect(shadowRect, r+1).Op(gtx.Ops))
	}
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	blocker := clip.Rect(rect).Push(gtx.Ops)
	event.Op(gtx.Ops, &contextMenuBlockerTag)
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &contextMenuBlockerTag,
			Kinds:  pointer.Press | pointer.Release | pointer.Move | pointer.Enter | pointer.Leave,
		})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok {
			if pe.Kind == pointer.Move || pe.Kind == pointer.Enter || pe.Kind == pointer.Leave {
				gtx.Execute(op.InvalidateCmd{})
			}
		}
	}
	blocker.Pop()
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}
