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
	Radius           unit.Dp       // Defaults to th.RadiusCard (12dp) when <= 0
	Elevated         bool          // Uses th.Pal.GlassFillElevated instead of GlassFill
	Clear            bool          // Apple HIG Clear Liquid Glass (~55% opacity) for floating HUD pills over 3D canvas
	FillOverride     color.NRGBA   // Optional tint override when A > 0
	BackdropOp       paint.ImageOp // Optional pre-blurred viewport backdrop (0ms idle upload)
	BackdropFullSize image.Point   // Full viewport pixel size that BackdropOp spans
	BackdropOffset   image.Point   // Top-left offset of this GlassSurface inside the viewport
	Padding          layout.Inset  // Optional inner padding
	NoShadow         bool          // Suppress outer drop shadow
	Hovered          bool          // Subtle specular brightness/rim lift
}

// TonalCard renders a borderless rounded inner grouping sub-card using
// th.Pal.BgCardInset and th.RadiusCard (12dp) with zero outline strokes.
// When pad is zero, a default 12dp uniform inset is applied.
func TonalCard(gtx layout.Context, th *theme.Theme, pad layout.Inset, body layout.Widget) layout.Dimensions {
	if pad == (layout.Inset{}) {
		pad = layout.UniformInset(unit.Dp(12))
	}
	layoutBody := func(gtx layout.Context) layout.Dimensions {
		if body == nil {
			return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Min}
			})
		}
		return pad.Layout(gtx, body)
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

	rect := image.Rect(0, 0, w, h)
	r := themeRadiusPx(gtx, th.RadiusCard, unit.Dp(12), w, h)
	rr := clip.UniformRRect(rect, r)
	bg := th.Pal.BgCardInset
	if bg.A == 0 {
		bg = th.Pal.BgControl
	}
	if bg.A > 0 {
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	}
	cl := rr.Push(gtx.Ops)
	call.Add(gtx.Ops)
	cl.Pop()
	return layout.Dimensions{Size: rect.Max, Baseline: dims.Baseline}
}

// GlassSurface renders a smoked iOS-26 Liquid Glass floating surface with a
// wide 3-layer feathered drop shadow, stadium-safe rounded clip, optional
// cached frosted viewport backdrop, translucent smoked graphite fill, soft
// 14dp multi-band top light sheen, and smooth tapered specular rim. Zero idle redraws.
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
			radDp = unit.Dp(12)
		}
	}
	r := clampRadiusPx(gtx.Dp(radDp), w, h)
	rect := image.Rect(0, 0, w, h)

	// 1. Wide soft 3-layer feathered outer drop shadow.
	if !opts.NoShadow && th.Pal.GlassShadow.A > 0 {
		drawGlassShadow(gtx, th.Pal.GlassShadow, rect, r)
	}

	// 2. Rounded clip for backdrop, translucent fill, inner sheen, and child body.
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

	// 4. Translucent smoked glass fill with subtle hover specular lift.
	fill := glassFillColor(th, opts)
	if fill.A > 0 {
		paint.FillShape(gtx.Ops, fill, clip.Rect(rect).Op())
	}

	// 5a. Soft multi-band inner top sheen fading over top 14dp.
	drawGlassTopSheen(gtx, th, rect, opts.Hovered)

	// 6. Clipped child body.
	call.Add(gtx.Ops)
	rrClip.Pop()

	// 5b. Smooth tapered specular rim (top arc -> upper taper -> side -> bottom).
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
	if opts.Clear && opts.FillOverride.A == 0 {
		// Apple HIG Clear variant: lighter ~55% opacity so blurred 3D backdrop refracts clearly.
		fill.A = uint8(int(fill.A) * 76 / 100)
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
			A: addClampedU8(c.A, 12),
		}
	}
	return color.NRGBA{
		R: addClampedU8(c.R, 6),
		G: addClampedU8(c.G, 6),
		B: addClampedU8(c.B, 6),
		A: addClampedU8(c.A, 12),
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
	s1 := max(1, gtx.Dp(unit.Dp(1)))
	s3 := max(3, gtx.Dp(unit.Dp(3)))
	s6 := max(6, gtx.Dp(unit.Dp(6)))
	d2 := max(2, gtx.Dp(unit.Dp(2)))
	d5 := max(5, gtx.Dp(unit.Dp(5)))
	d10 := max(10, gtx.Dp(unit.Dp(10)))

	// Layer 1: Wide ambient shadow (6dp spread, 10dp vertical drop).
	l1 := image.Rect(rect.Min.X-s6, rect.Min.Y-s1, rect.Max.X+s6, rect.Max.Y+d10)
	c1 := shadow
	c1.A = uint8(int(shadow.A) * 20 / 100)
	if c1.A > 0 {
		paint.FillShape(gtx.Ops, c1, clip.UniformRRect(l1, r+s6).Op(gtx.Ops))
	}

	// Layer 2: Mid feathered shadow (3dp spread, 5dp vertical drop).
	l2 := image.Rect(rect.Min.X-s3, rect.Min.Y, rect.Max.X+s3, rect.Max.Y+d5)
	c2 := shadow
	c2.A = uint8(int(shadow.A) * 38 / 100)
	if c2.A > 0 {
		paint.FillShape(gtx.Ops, c2, clip.UniformRRect(l2, r+s3).Op(gtx.Ops))
	}

	// Layer 3: Contact shadow (1dp spread, 2dp vertical drop).
	l3 := image.Rect(rect.Min.X-s1, rect.Min.Y, rect.Max.X+s1, rect.Max.Y+d2)
	c3 := shadow
	c3.A = uint8(int(shadow.A) * 62 / 100)
	if c3.A > 0 {
		paint.FillShape(gtx.Ops, c3, clip.UniformRRect(l3, r+s1).Op(gtx.Ops))
	}
}

// drawGlassTopSheen paints a soft multi-band light wash fading smoothly from
// GlassInnerHighlight down to 0 over the top 14dp inside the rounded clip.
func drawGlassTopSheen(gtx layout.Context, th *theme.Theme, rect image.Rectangle, hovered bool) {
	sheen := th.Pal.GlassInnerHighlight
	if sheen.A == 0 || rect.Dx() < 4 || rect.Dy() < 6 {
		return
	}
	if hovered {
		sheen = liftRimAlpha(sheen, 10)
	}
	sheenH := min(rect.Dy()/2, max(4, gtx.Dp(unit.Dp(10))))
	const steps = 6
	for i := 0; i < steps; i++ {
		y0 := rect.Min.Y + (i*sheenH)/steps
		y1 := rect.Min.Y + ((i+1)*sheenH)/steps
		if y1 <= y0 {
			continue
		}
		// Quadratic falloff from top edge to zero at bottom of sheenH.
		rem := float64(steps-i) / float64(steps)
		a := uint8(float64(sheen.A) * rem * rem)
		if a == 0 {
			continue
		}
		col := sheen
		col.A = a
		band := image.Rect(rect.Min.X, y0, rect.Max.X, y1)
		paint.FillShape(gtx.Ops, col, clip.Rect(band).Op())
	}
}

func lerpNRGBA(a, b color.NRGBA, t float64) color.NRGBA {
	lerp := func(x, y uint8) uint8 {
		return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5)
	}
	return color.NRGBA{
		R: lerp(a.R, b.R),
		G: lerp(a.G, b.G),
		B: lerp(a.B, b.B),
		A: lerp(a.A, b.A),
	}
}

// drawGlassRim strokes a smooth tapered 1px specular rim around rect:
// bright top arc (GlassRimTop) -> soft mid-upper taper -> faint side rim
// (GlassRimSide) -> ultra-subtle bottom rim (GlassRimBottom).
func drawGlassRim(ops *op.Ops, th *theme.Theme, rect image.Rectangle, r int, hovered bool) {
	if th == nil || rect.Empty() {
		return
	}
	rimTop := th.Pal.GlassRimTop
	rimSide := th.Pal.GlassRimSide
	rimBottom := th.Pal.GlassRimBottom
	if rimTop.A == 0 && rimSide.A == 0 && rimBottom.A == 0 {
		return
	}
	if hovered {
		rimTop = liftRimAlpha(rimTop, 20)
		rimSide = liftRimAlpha(rimSide, 10)
	}
	rimMid := lerpNRGBA(rimTop, rimSide, 0.55)

	h := rect.Dy()
	topBand := max(2, min(h/4, max(2, r/2+2)))
	taperBand := max(2, min(h/4, max(3, r/2+3)))
	botBand := max(2, min(h/4, max(2, r/2+2)))

	y1 := min(rect.Max.Y, rect.Min.Y+topBand)
	y2 := min(rect.Max.Y, y1+taperBand)
	y3 := max(y2, rect.Max.Y-botBand)

	strokeBand := func(minY, maxY int, col color.NRGBA) {
		if col.A == 0 || maxY <= minY {
			return
		}
		st := clip.Rect{
			Min: image.Pt(rect.Min.X-1, minY),
			Max: image.Pt(rect.Max.X+1, maxY),
		}.Push(ops)
		rr := clip.UniformRRect(rect, r)
		paint.FillShape(ops, col, clip.Stroke{Path: rr.Path(ops), Width: 1}.Op())
		st.Pop()
	}

	strokeBand(rect.Min.Y-1, y1, rimTop)
	strokeBand(y1, y2, rimMid)
	strokeBand(y2, y3, rimSide)
	strokeBand(y3, rect.Max.Y+1, rimBottom)
}
