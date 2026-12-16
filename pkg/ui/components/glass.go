package components

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// GlassOpts configures a canonical iOS-26 Liquid Glass surface.
type GlassOpts struct {
	Radius           unit.Dp       // Defaults to th.RadiusCard (14dp) when <= 0
	Elevated         bool          // Uses th.Pal.GlassFillElevated instead of GlassFill
	FillOverride     color.NRGBA   // Optional tint override when A > 0
	BackdropOp       paint.ImageOp // Optional pre-blurred viewport backdrop (0ms idle upload)
	BackdropFullSize image.Point   // Full viewport pixel size that BackdropOp spans
	BackdropOffset   image.Point   // Top-left offset of this GlassSurface inside the viewport
	Padding          layout.Inset  // Optional inner padding
	NoShadow         bool          // Suppress outer drop shadow
	Hovered          bool          // Subtle specular brightness/rim lift
}

// GlassSurface renders a translucent iOS-26 Liquid Glass container with soft
// feathered drop shadow, stadium-safe rounded clip, optional cached frosted
// viewport backdrop, translucent glass fill, top-lit 1px specular rim, and
// inner top highlight sheen. Zero idle redraws.
func GlassSurface(gtx layout.Context, th *theme.Theme, opts GlassOpts, body layout.Widget) layout.Dimensions {
	layoutBody := func(gtx layout.Context) layout.Dimensions {
		if body == nil {
			return opts.Padding.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Min}
			})
		}
		return opts.Padding.Layout(gtx, body)
	}
	if th == nil {
		return layoutBody(gtx)
	}

	macro := op.Record(gtx.Ops)
	dims := layoutBody(gtx)
	call := macro.Stop()

	w := max(dims.Size.X, gtx.Constraints.Min.X)
	h := max(dims.Size.Y, gtx.Constraints.Min.Y)
	if gtx.Constraints.Max.X > 0 && w > gtx.Constraints.Max.X {
		w = gtx.Constraints.Max.X
	}
	if gtx.Constraints.Max.Y > 0 && h > gtx.Constraints.Max.Y {
		h = gtx.Constraints.Max.Y
	}
	if w <= 0 || h <= 0 {
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: image.Pt(max(0, w), max(0, h)), Baseline: dims.Baseline}
	}

	radDp := opts.Radius
	if radDp <= 0 {
		radDp = th.RadiusCard
		if radDp <= 0 {
			radDp = unit.Dp(14)
		}
	}
	r := clampRadiusPx(gtx.Dp(radDp), w, h)
	rect := image.Rect(0, 0, w, h)

	// 1. Soft 2-layer feathered outer drop shadow.
	if !opts.NoShadow && th.Pal.GlassShadow.A > 0 {
		drawGlassShadow(gtx, th.Pal.GlassShadow, rect, r)
	}

	// 2. Rounded clip for backdrop, translucent fill, and inner sheen.
	rr := clip.UniformRRect(rect, r)
	rrClip := rr.Push(gtx.Ops)

	// 3. Optional pre-blurred viewport backdrop (zero per-frame GPU texture upload).
	if imgSz := opts.BackdropOp.Size(); imgSz.X > 0 && imgSz.Y > 0 &&
		opts.BackdropFullSize.X > 0 && opts.BackdropFullSize.Y > 0 {
		sx := float32(opts.BackdropFullSize.X) / float32(imgSz.X)
		sy := float32(opts.BackdropFullSize.Y) / float32(imgSz.Y)
		off := op.Offset(image.Pt(-opts.BackdropOffset.X, -opts.BackdropOffset.Y)).Push(gtx.Ops)
		sc := op.Affine(f32.Affine2D{}.Scale(f32.Pt(0, 0), f32.Pt(sx, sy))).Push(gtx.Ops)
		opts.BackdropOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		sc.Pop()
		off.Pop()
	}

	// 4. Translucent glass fill with subtle hover specular lift.
	fill := glassFillColor(th, opts)
	if fill.A > 0 {
		paint.FillShape(gtx.Ops, fill, clip.Rect(rect).Op())
	}

	// 5a. 1px inner top highlight sheen inside the rounded clip.
	drawGlassInnerSheen(gtx.Ops, th, rect, r, opts.Hovered)

	// 6. Clipped child body.
	call.Add(gtx.Ops)
	rrClip.Pop()

	// 5b. Top-lit 1px specular rim stroke (top arc, side rim, bottom rim).
	drawGlassRim(gtx.Ops, th, rect, r, opts.Hovered)

	return layout.Dimensions{Size: rect.Max, Baseline: dims.Baseline}
}

func clampRadiusPx(r, w, h int) int {
	if r <= 0 || w <= 0 || h <= 0 {
		return 0
	}
	half := min(w, h) / 2
	if r > half {
		return half
	}
	return r
}

func themeRadiusPx(gtx layout.Context, dp, fallback unit.Dp, w, h int) int {
	if dp <= 0 {
		dp = fallback
	}
	return clampRadiusPx(gtx.Dp(dp), w, h)
}

func glassFillColor(th *theme.Theme, opts GlassOpts) color.NRGBA {
	var fill color.NRGBA
	switch {
	case opts.FillOverride.A > 0:
		fill = opts.FillOverride
	case opts.Elevated:
		fill = th.Pal.GlassFillElevated
	default:
		fill = th.Pal.GlassFill
	}
	if fill.A == 0 {
		if opts.Elevated {
			fill = th.Pal.BgElevated
		} else {
			fill = th.Pal.BgPanel
		}
	}
	if opts.Hovered {
		fill = liftGlassFill(fill, th.Dark)
	}
	return fill
}

func liftGlassFill(c color.NRGBA, dark bool) color.NRGBA {
	if dark {
		return color.NRGBA{
			R: addClampedU8(c.R, 14),
			G: addClampedU8(c.G, 14),
			B: addClampedU8(c.B, 18),
			A: addClampedU8(c.A, 10),
		}
	}
	return color.NRGBA{
		R: addClampedU8(c.R, 8),
		G: addClampedU8(c.G, 8),
		B: addClampedU8(c.B, 8),
		A: addClampedU8(c.A, 14),
	}
}

func liftRimAlpha(c color.NRGBA, delta uint8) color.NRGBA {
	if c.A == 0 {
		return c
	}
	c.A = addClampedU8(c.A, delta)
	return c
}

func addClampedU8(v, delta uint8) uint8 {
	sum := int(v) + int(delta)
	if sum > 255 {
		return 255
	}
	return uint8(sum)
}

func drawGlassShadow(gtx layout.Context, shadow color.NRGBA, rect image.Rectangle, r int) {
	dp1 := max(1, gtx.Dp(unit.Dp(1)))
	dp2 := max(2, gtx.Dp(unit.Dp(2)))
	dp4 := max(3, gtx.Dp(unit.Dp(4)))

	outer := image.Rect(rect.Min.X-dp2, rect.Min.Y-dp1, rect.Max.X+dp2, rect.Max.Y+dp4)
	outerCol := shadow
	outerCol.A = uint8(int(shadow.A) * 42 / 100)
	if outerCol.A > 0 {
		paint.FillShape(gtx.Ops, outerCol, clip.UniformRRect(outer, r+dp2).Op(gtx.Ops))
	}

	inner := image.Rect(rect.Min.X-dp1, rect.Min.Y, rect.Max.X+dp1, rect.Max.Y+dp2)
	innerCol := shadow
	innerCol.A = uint8(int(shadow.A) * 72 / 100)
	if innerCol.A > 0 {
		paint.FillShape(gtx.Ops, innerCol, clip.UniformRRect(inner, r+dp1).Op(gtx.Ops))
	}
}

func drawGlassInnerSheen(ops *op.Ops, th *theme.Theme, rect image.Rectangle, r int, hovered bool) {
	sheen := th.Pal.GlassInnerHighlight
	if sheen.A == 0 || rect.Dx() < 4 || rect.Dy() < 4 {
		return
	}
	if hovered {
		sheen = liftRimAlpha(sheen, 12)
	}
	inner := image.Rect(rect.Min.X+1, rect.Min.Y+1, rect.Max.X-1, rect.Max.Y-1)
	innerR := max(0, r-1)
	topH := max(2, min(inner.Dy()/3, innerR+2))
	st := clip.Rect{
		Min: image.Pt(rect.Min.X, rect.Min.Y),
		Max: image.Pt(rect.Max.X, rect.Min.Y+1+topH),
	}.Push(ops)
	paint.FillShape(ops, sheen, clip.Stroke{
		Path:  clip.UniformRRect(inner, innerR).Path(ops),
		Width: 1,
	}.Op())
	st.Pop()
}

// drawGlassRim strokes a top-lit 3-zone 1px specular rim around rect:
// brighter top arc (GlassRimTop), subtle side rim (GlassRimSide), and subtle
// bottom rim (GlassRimBottom).
func drawGlassRim(ops *op.Ops, th *theme.Theme, rect image.Rectangle, r int, hovered bool) {
	if th == nil || rect.Empty() {
		return
	}
	rimTop := th.Pal.GlassRimTop
	rimSide := th.Pal.GlassRimSide
	rimBottom := th.Pal.GlassRimBottom
	if rimTop.A == 0 && rimSide.A == 0 && rimBottom.A == 0 {
		col := th.Pal.BorderSubtle
		if hovered {
			col = hoverBorderLift(th)
		}
		if col.A > 0 {
			rr := clip.UniformRRect(rect, r)
			paint.FillShape(ops, col, clip.Stroke{Path: rr.Path(ops), Width: 1}.Op())
		}
		return
	}
	if hovered {
		rimTop = liftRimAlpha(rimTop, 24)
		rimSide = liftRimAlpha(rimSide, 14)
	}

	h := rect.Dy()
	band := max(2, min(h/3, r+2))
	topEnd := rect.Min.Y + band
	botStart := max(topEnd, rect.Max.Y-band)

	if rimTop.A > 0 {
		st := clip.Rect{
			Min: image.Pt(rect.Min.X-1, rect.Min.Y-1),
			Max: image.Pt(rect.Max.X+1, topEnd),
		}.Push(ops)
		rr := clip.UniformRRect(rect, r)
		paint.FillShape(ops, rimTop, clip.Stroke{Path: rr.Path(ops), Width: 1}.Op())
		st.Pop()
	}
	if rimSide.A > 0 && botStart > topEnd {
		st := clip.Rect{
			Min: image.Pt(rect.Min.X-1, topEnd),
			Max: image.Pt(rect.Max.X+1, botStart),
		}.Push(ops)
		rr := clip.UniformRRect(rect, r)
		paint.FillShape(ops, rimSide, clip.Stroke{Path: rr.Path(ops), Width: 1}.Op())
		st.Pop()
	}
	if rimBottom.A > 0 && rect.Max.Y > botStart {
		st := clip.Rect{
			Min: image.Pt(rect.Min.X-1, botStart),
			Max: image.Pt(rect.Max.X+1, rect.Max.Y+1),
		}.Push(ops)
		rr := clip.UniformRRect(rect, r)
		paint.FillShape(ops, rimBottom, clip.Stroke{Path: rr.Path(ops), Width: 1}.Op())
		st.Pop()
	}
}
