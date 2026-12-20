package components

import (
	"image"
	"image/color"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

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
	padX := gtx.Dp(unit.Dp(10))
	dangerCol := th.Pal.StatusCritical
	if dangerCol.A == 0 {
		dangerCol = color.NRGBA{R: 0xEF, G: 0x44, B: 0x44, A: 0xFF}
	}

	mgtx := gtx
	mgtx.Constraints = layout.Constraints{
		Min: image.Pt(menuW, 0),
		Max: image.Pt(menuW, gtx.Constraints.Max.Y),
	}

	return GlassSurface(mgtx, th, GlassOpts{
		Radius:   th.RadiusCADPanel,
		Elevated: true,
		UseStyle: true,
		Style:    GlassStyleFrosted,
		NoBorder: true,
		Padding:  layout.UniformInset(unit.Dp(4)),
	}, func(gtx layout.Context) layout.Dimensions {
		innerW := gtx.Constraints.Max.X
		totalH := len(items) * rowH
		blocker := clip.Rect{Max: image.Pt(innerW, totalH)}.Push(gtx.Ops)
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

		rowRect := image.Rect(0, 0, innerW, rowH)
		rowR := themeRadiusPx(gtx, th.RadiusRow, unit.Dp(8), rowRect.Dx(), rowRect.Dy())
		labelW := max(0, innerW-2*padX)
		dangerHoverBg := withAlpha(dangerCol, 42)

		drawRowAt := func(gtx layout.Context, it ContextMenuItem) layout.Dimensions {
			var hovered bool
			if !it.Disabled {
				hovered, _ = trackHover(gtx, it.Click)
			}
			if hovered {
				if it.Danger {
					rr := clip.UniformRRect(rowRect, rowR)
					paint.FillShape(gtx.Ops, dangerHoverBg, rr.Op(gtx.Ops))
				} else {
					GlassHoverPill(gtx.Ops, th, rowRect, rowR)
				}
			}
			if !it.Disabled && it.Click != nil {
				addPointerCursor(gtx, rowRect)
			}
			lbl := LabelStyle{
				Text:     it.Label,
				TextSize: unit.Sp(12),
				MaxLines: 1,
			}
			switch {
			case it.Disabled:
				lbl.Color = th.Pal.TextMuted
			case it.Danger:
				lbl.Color = dangerCol
				lbl.Font.Weight = font.Medium
			default:
				lbl.Color = th.Pal.TextPrimary
			}
			off := op.Offset(image.Pt(padX, 0)).Push(gtx.Ops)
			lgtx := gtx
			lgtx.Constraints = layout.Constraints{
				Min: image.Point{},
				Max: image.Pt(labelW, rowH),
			}
			CenteredText(lgtx, th, rowH, layout.W, lbl)
			off.Pop()
			return layout.Dimensions{Size: rowRect.Max}
		}

		if gtx.Constraints.Max.Y > 0 && totalH > gtx.Constraints.Max.Y {
			var list layout.List
			list.Axis = layout.Vertical
			return list.Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
				it := items[i]
				if it.Disabled || it.Click == nil {
					return drawRowAt(gtx, it)
				}
				return it.Click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return drawRowAt(gtx, it)
				})
			})
		}

		curY := 0
		for i := range items {
			it := items[i]
			off := op.Offset(image.Pt(0, curY)).Push(gtx.Ops)
			rgtx := gtx
			rgtx.Constraints = layout.Exact(rowRect.Max)
			if it.Disabled || it.Click == nil {
				drawRowAt(rgtx, it)
			} else {
				it.Click.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
					return drawRowAt(gtx, it)
				})
			}
			off.Pop()
			curY += rowH
		}
		return layout.Dimensions{Size: image.Pt(innerW, totalH)}
	})
}
