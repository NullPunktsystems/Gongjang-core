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

// ToolRailItem defines a single vertical tool button inside a desktop ToolRail.
type ToolRailItem struct {
	ID       string
	Label    string
	Tooltip  string
	Shortcut string
	Active   bool
	Click    *widget.Clickable
	OnClick  func()
}

// ToolRail renders a vertical industrial tool rail with crisp 1px right
// hairline, optically centered labels, and a 2px left Signal Orange bar on the
// active tool. Zero pill radii, zero green/purple chrome.
func ToolRail(gtx layout.Context, th *theme.Theme, widthDp unit.Dp, items []ToolRailItem) layout.Dimensions {
	if widthDp <= 0 {
		widthDp = unit.Dp(44)
	}
	w := gtx.Dp(widthDp)
	totalH := gtx.Constraints.Max.Y
	itemH := gtx.Dp(unit.Dp(32))

	if totalH <= 0 {
		totalH = len(items) * itemH
	}

	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, totalH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(w-1, 0),
		Max: image.Pt(w, totalH),
	}.Op())

	railGtx := gtx
	railGtx.Constraints.Min = image.Pt(w, 0)
	railGtx.Constraints.Max = image.Pt(w, totalH)

	var list layout.List
	list.Axis = layout.Vertical
	list.Layout(railGtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
		it := items[i]
		if it.Click != nil {
			for it.Click.Clicked(gtx) {
				if it.OnClick != nil {
					it.OnClick()
				}
			}
		}

		draw := func(gtx layout.Context) layout.Dimensions {
			hovered := it.Click != nil && it.Click.Hovered()
			rect := image.Rect(0, 0, w-1, itemH)
			switch {
			case it.Active:
				paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
				paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, itemH)}.Op())
			case hovered:
				paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
			}

			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
				Min: image.Pt(0, itemH-1),
				Max: image.Pt(w-1, itemH),
			}.Op())

			cgtx := gtx
			cgtx.Constraints.Min = image.Pt(w-1, 0)
			cgtx.Constraints.Max = image.Pt(w-1, itemH)

			lbl := material.Body2(th.Mat, it.Label)
			lbl.TextSize = unit.Sp(12)
			lbl.MaxLines = 1
			if it.Active {
				lbl.Font.Weight = font.SemiBold
				lbl.Color = th.Pal.TextPrimary
			} else {
				lbl.Color = th.Pal.TextSecondary
			}
			CenteredLabel(cgtx, itemH, layout.Center, lbl)
			return layout.Dimensions{Size: image.Pt(w, itemH)}
		}

		if it.Click == nil {
			return draw(gtx)
		}
		return it.Click.Layout(gtx, draw)
	})

	return layout.Dimensions{Size: image.Pt(w, totalH)}
}
