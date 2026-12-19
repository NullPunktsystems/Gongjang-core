package workbench

import (
	"image"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// HairlineDivider paints a crisp 1-physical-pixel divider (horizontal or
// vertical) at any fractional HiDPI scale (125%, 150%, 175%, 200%) using
// Santokki's unit.Metric.HairlinePx via theme.Theme.
func HairlineDivider(gtx layout.Context, th *theme.Theme, vertical bool) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	px := th.HairlinePx(gtx.Metric)
	var sz image.Point
	if vertical {
		h := max(gtx.Constraints.Min.Y, gtx.Constraints.Max.Y)
		sz = image.Pt(px, max(h, 0))
	} else {
		w := max(gtx.Constraints.Min.X, gtx.Constraints.Max.X)
		sz = image.Pt(max(w, 0), px)
	}
	if sz.X > 0 && sz.Y > 0 && gtx.Ops != nil {
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
	}
	return layout.Dimensions{Size: sz}
}
