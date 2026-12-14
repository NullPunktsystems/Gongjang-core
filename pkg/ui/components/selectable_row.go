package components

import (
	"image"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// SelectableListRowOpts configures the canonical SelectableListRow primitive.
type SelectableListRowOpts struct {
	Selected      bool
	HeightDp      unit.Dp // 0 defaults to 26dp
	PadH          unit.Dp // 0 defaults to 8dp
	HideAccentBar bool    // false draws crisp 2px left AccentPrimary bar when Selected
	Disabled      bool
}

// SelectableListRow renders a sharp-cornered industrial selectable list row
// with unified hover lift, subtle border contrast, CursorPointer feedback,
// immediate hover invalidation, and optional 2px left AccentPrimary bar.
func SelectableListRow(
	gtx layout.Context,
	th *theme.Theme,
	click *widget.Clickable,
	opts SelectableListRowOpts,
	body layout.Widget,
) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	hDp := opts.HeightDp
	if hDp <= 0 {
		hDp = unit.Dp(26)
	}
	padH := opts.PadH
	if padH <= 0 {
		padH = unit.Dp(8)
	}
	h := gtx.Dp(hDp)
	w := gtx.Constraints.Max.X
	if w < gtx.Constraints.Min.X {
		w = gtx.Constraints.Min.X
	}

	draw := func(gtx layout.Context) layout.Dimensions {
		var hovered, pressed bool
		if !opts.Disabled && click != nil {
			hovered, pressed = trackHover(gtx, click)
		}
		rect := image.Rect(0, 0, w, h)
		switch {
		case opts.Selected:
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			if hovered {
				paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
			}
			if !opts.HideAccentBar && w >= 2 {
				paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, h)}.Op())
			}
		case pressed:
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
		case hovered:
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
		}
		if !opts.Disabled && click != nil {
			addPointerCursor(gtx, rect)
		}
		if body != nil {
			cl := clip.Rect(rect).Push(gtx.Ops)
			rgtx := gtx
			rgtx.Constraints = layout.Exact(rect.Max)
			layout.Inset{Left: padH, Right: padH}.Layout(rgtx, body)
			cl.Pop()
		}
		return layout.Dimensions{Size: rect.Max}
	}

	if opts.Disabled || click == nil {
		return draw(gtx)
	}
	return click.Layout(gtx, draw)
}

// SelectableTextRow renders a standard single-line selectable list row with a
// left-aligned primary label (>=12sp) and optional right-aligned detail text.
func SelectableTextRow(
	gtx layout.Context,
	th *theme.Theme,
	click *widget.Clickable,
	label, detail string,
	selected bool,
) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	h := gtx.Dp(unit.Dp(26))
	return SelectableListRow(gtx, th, click, SelectableListRowOpts{
		Selected: selected,
		HeightDp: unit.Dp(26),
		PadH:     unit.Dp(8),
	}, func(gtx layout.Context) layout.Dimensions {
		return HRow(gtx, h, 0,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				if selected {
					lbl.Font.Weight = font.SemiBold
				}
				return CenteredLabel(gtx, h, layout.W, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if detail == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, detail)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextMuted
					return CenteredLabel(gtx, h, layout.E, lbl)
				})
			}),
		)
	})
}
