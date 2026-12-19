package components

import (
	"image"
	"image/color"
	"sync"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/liquidglass"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// GlassStyle aliases Santokki's 7 calibrated optical Liquid Glass style presets.
type GlassStyle = liquidglass.StylePreset

const (
	GlassStyleClear        = liquidglass.StyleClear
	GlassStyleFrosted      = liquidglass.StyleFrosted
	GlassStyleDarkObsidian = liquidglass.StyleDarkObsidian
	GlassStyleTinted       = liquidglass.StyleTinted
	GlassStylePrism        = liquidglass.StylePrism
	GlassStyleUltraThin    = liquidglass.StyleUltraThin
	GlassStyleIndustrial   = liquidglass.StyleIndustrial
)

// AllGlassStyles returns all 7 calibrated optical Liquid Glass presets.
func AllGlassStyles() []GlassStyle {
	return liquidglass.AllStyles()
}

// GlassOpts configures an Industrial CAD translucent or opaque surface.
type GlassOpts struct {
	Radius           unit.Dp                    // Defaults to th.RadiusCADPanel (3dp) when <= 0
	Elevated         bool                       // Uses th.Pal.GlassFillElevated instead of GlassFill
	Clear            bool                       // Smoked translucent HUD glass for floating bars over 3D canvas
	UseStyle         bool                       // Use explicit Santokki Style preset via liquidglass.ParamsForStyle
	Style            GlassStyle                 // Optical style preset (Clear, Frosted, DarkObsidian, Tinted, Prism, UltraThin, Industrial)
	BackdropLuma     float32                    // Optional measured backdrop luminance in [0..1] (defaults by theme when <= 0)
	FillOverride     color.NRGBA                // Optional tint override when A > 0
	BorderColor      color.NRGBA                // Optional 1px HairlinePx border override (defaults to BorderSubtle / BorderStrong on hover)
	NoBorder         bool                       // Suppress 1px HairlinePx perimeter border
	BackdropOp       paint.ImageOp              // Legacy pre-blurred viewport backdrop ImageOp (0ms idle upload)
	BackdropImg      *image.RGBA                // Frosted viewport RGBA for Snell's Law Liquid Glass optics on Regular sheets
	SharpBackdropImg *image.RGBA                // Crisp full-res viewport RGBA preferred for Clear HUDs
	ExternalBackdrop *paint.ExternalImageHandle // Optional zero-copy GPU texture handle for native Vulkan/Metal/D3D11 Liquid Glass passes
	BackdropVersion  uint64                     // Monotonic scene version keying the 48-slot lens + ImageOp cache (0ms idle)
	BackdropFullSize image.Point                // Full viewport pixel size that BackdropOp / BackdropImg spans
	BackdropOffset   image.Point                // Top-left offset of this GlassSurface inside the viewport
	Padding          layout.Inset               // Optional inner padding
	NoShadow         bool                       // Suppress outer drop shadow
	Hovered          bool                       // Subtle specular brightness/rim lift
}

// TonalCard renders an Industrial CAD inner grouping sub-card using
// th.Pal.BgCardInset, th.RadiusCard (3dp), and a crisp 1px HairlinePx border.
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
	r := themeRadiusPx(gtx, th.RadiusCard, unit.Dp(3), w, h)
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
	DrawCADBorder(gtx.Ops, gtx, th, rect, r, th.Pal.BorderSubtle)
	return layout.Dimensions{Size: rect.Max, Baseline: dims.Baseline}
}

// GlassSurface renders an iOS-26 Liquid Glass floating surface with a wide
// 3-layer feathered drop shadow, stadium-safe rounded clip, optional cached
// frosted viewport backdrop, translucent smoked glass fill, crisp 1px inner
// top highlight at y=1px, and razor-thin 1px tapered specular rim. Zero idle redraws.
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
		radDp = th.RadiusCADPanel
		if radDp <= 0 {
			radDp = th.RadiusCard
		}
		if radDp <= 0 {
			radDp = unit.Dp(3)
		}
	}
	r := clampRadiusPx(gtx.Dp(radDp), w, h)
	rect := image.Rect(0, 0, w, h)

	// 1. Wide soft 3-layer feathered outer drop shadow.
	if !opts.NoShadow && th.Pal.GlassShadow.A > 0 {
		drawGlassShadow(gtx, th.Pal.GlassShadow, rect, r)
	}

	rr := clip.UniformRRect(rect, r)

	// 2a. Snell's Law Liquid Glass optics path (cached 32-slot lens + ImageOp:
	// 0 ms idle CPU & 0 ms idle GPU texture upload). Runs BOTH over live 3D
	// backdrops (preferring SharpBackdropImg for Clear pills, BackdropImg for
	// Regular sheets) AND with backdrop==nil (Start Screen, Popovers, Menus,
	// Simulate/Release) so every glass surface gets sculpted directional Fresnel rims.
	lensBackdrop := opts.BackdropImg
	if opts.Clear && opts.SharpBackdropImg != nil {
		lensBackdrop = opts.SharpBackdropImg
	} else if lensBackdrop == nil && opts.SharpBackdropImg != nil {
		lensBackdrop = opts.SharpBackdropImg
	}
	useLegacyBackdropOp := opts.ExternalBackdrop == nil && lensBackdrop == nil && opts.BackdropOp.Size().X > 0 && opts.BackdropFullSize.X > 0 && opts.BackdropFullSize.Y > 0
	if !useLegacyBackdropOp {
		fill := glassFillColor(th, opts)
		luma := opts.BackdropLuma
		if luma <= 0 {
			if th.Dark {
				luma = 0.15
			} else {
				luma = 0.85
			}
		}
		if opts.ExternalBackdrop != nil {
			var lgParams liquidglass.Params
			if opts.UseStyle {
				lgParams = liquidglass.ParamsForStyle(opts.Style, th.Dark, luma, float32(r))
				if opts.FillOverride.A > 0 {
					lgParams.Tint = opts.FillOverride
				}
			} else {
				lgParams = liquidglass.DefaultParams(th.Dark, opts.Clear, fill, float32(r))
			}
			if opts.Hovered {
				lgParams.SpecularStrength *= 1.22
			}
			lgOp := paint.NewLiquidGlassOp(opts.BackdropOffset, image.Pt(w, h), lgParams)
			lgOp.ExternalBackdrop = opts.ExternalBackdrop
			lgOp.Backdrop = lensBackdrop
			lgOp.Add(gtx.Ops)
			rrClip := rr.Push(gtx.Ops)
			call.Add(gtx.Ops)
			rrClip.Pop()
			if !opts.NoBorder {
				DrawCADBorder(gtx.Ops, gtx, th, rect, r, cadBorderColor(th, opts.BorderColor, opts.Hovered))
			}
			return layout.Dimensions{Size: rect.Max, Baseline: dims.Baseline}
		}
		params := swrast.DefaultLiquidLensParams(th.Dark, opts.Clear, fill, float32(r))
		if opts.Hovered {
			params.Specular *= 1.22
		}
		fullSz := opts.BackdropFullSize
		origin := opts.BackdropOffset
		ver := opts.BackdropVersion
		if lensBackdrop == nil {
			// Stable cache key for backdrop-free sculpted Fresnel glass surfaces.
			fullSz = image.Pt(w, h)
			origin = image.Point{}
			if ver == 0 {
				ver = 1
			}
		} else if fullSz.X <= 0 || fullSz.Y <= 0 {
			fullSz = lensBackdrop.Bounds().Size()
		}
		lensOp := getCachedLiquidLensOpStyled(
			lensBackdrop,
			ver,
			fullSz,
			origin,
			image.Pt(w, h),
			params,
			opts.Clear,
			opts.UseStyle,
			opts.Style,
			luma,
		)
		if lensOp.Size().X > 0 {
			lensOp.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			rrClip := rr.Push(gtx.Ops)
			call.Add(gtx.Ops)
			rrClip.Pop()
			if !opts.NoBorder {
				DrawCADBorder(gtx.Ops, gtx, th, rect, r, cadBorderColor(th, opts.BorderColor, opts.Hovered))
			}
			return layout.Dimensions{Size: rect.Max, Baseline: dims.Baseline}
		}
	}

	// 2b. Fallback vector path when BackdropImg is nil.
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

	// 4. Translucent smoked glass fill with subtle hover lift.
	fill := glassFillColor(th, opts)
	if fill.A > 0 {
		paint.FillShape(gtx.Ops, fill, clip.Rect(rect).Op())
	}

	// 5a. Crisp 1px inner top highlight at y=1px (zero Vista gloss band).
	drawGlassInnerTopLine(gtx.Ops, th, rect, r, opts.Hovered)

	// 6. Clipped child body.
	call.Add(gtx.Ops)
	rrClip.Pop()

	// 5b. Crisp 1px HairlinePx Industrial CAD perimeter border.
	if !opts.NoBorder {
		DrawCADBorder(gtx.Ops, gtx, th, rect, r, cadBorderColor(th, opts.BorderColor, opts.Hovered))
	} else {
		drawGlassRim(gtx.Ops, th, rect, r, opts.Hovered)
	}

	return layout.Dimensions{Size: rect.Max, Baseline: dims.Baseline}
}

const glassLensOpCacheSlots = 48

type glassLensOpKey struct {
	backdropVersion uint64
	hasBackdrop     bool
	origin          image.Point
	size            image.Point
	radiusPx        int
	tint            color.NRGBA
	dark            bool
	clear           bool
	useStyle        bool
	style           GlassStyle
	lumaQ           int
	specQ           int
}

type glassLensOpSlot struct {
	valid bool
	key   glassLensOpKey
	stamp uint64
	img   *image.RGBA
	op    paint.ImageOp
}

var (
	glassLensOpMu       sync.Mutex
	glassLensOpClock    uint64
	glassLensOpSlots    [glassLensOpCacheSlots]glassLensOpSlot
	santokkiGlassEngine = liquidglass.NewEngine()
)

func renderGlassLens(dst, backdrop *image.RGBA, fullSize, origin, size image.Point, p swrast.LiquidLensParams, clear, useStyle bool, style GlassStyle, luma float32) *image.RGBA {
	if backdrop != nil {
		var lgParams liquidglass.Params
		if useStyle {
			lgParams = liquidglass.ParamsForStyle(style, p.Dark, luma, p.Radius)
			if p.Tint.A > 0 {
				lgParams.Tint = p.Tint
			}
		} else {
			lgParams = liquidglass.DefaultParams(p.Dark, clear, p.Tint, p.Radius)
		}
		if p.Specular > 0 {
			lgParams.SpecularStrength = p.Specular
		}
		if img := santokkiGlassEngine.Render(dst, backdrop, origin, size, lgParams); img != nil {
			return img
		}
	}
	return swrast.RenderLiquidLens(dst, backdrop, fullSize, origin, size, p)
}

func getCachedLiquidLensOp(
	backdrop *image.RGBA,
	backdropVersion uint64,
	fullSize, origin, size image.Point,
	p swrast.LiquidLensParams,
	clear bool,
) paint.ImageOp {
	return getCachedLiquidLensOpStyled(backdrop, backdropVersion, fullSize, origin, size, p, clear, false, 0, 0)
}

func getCachedLiquidLensOpStyled(
	backdrop *image.RGBA,
	backdropVersion uint64,
	fullSize, origin, size image.Point,
	p swrast.LiquidLensParams,
	clear, useStyle bool,
	style GlassStyle,
	luma float32,
) paint.ImageOp {
	if size.X < 1 || size.Y < 1 {
		return paint.ImageOp{}
	}
	if backdropVersion == 0 {
		img := renderGlassLens(nil, backdrop, fullSize, origin, size, p, clear, useStyle, style, luma)
		if img == nil {
			return paint.ImageOp{}
		}
		return paint.NewImageOp(img)
	}
	key := glassLensOpKey{
		backdropVersion: backdropVersion,
		hasBackdrop:     backdrop != nil,
		origin:          origin,
		size:            size,
		radiusPx:        int(p.Radius + 0.5),
		tint:            p.Tint,
		dark:            p.Dark,
		clear:           clear,
		useStyle:        useStyle,
		style:           style,
		lumaQ:           int(luma*100 + 0.5),
		specQ:           int(p.Specular*100 + 0.5),
	}

	glassLensOpMu.Lock()
	defer glassLensOpMu.Unlock()

	glassLensOpClock++
	freeIdx := -1
	sameSizeIdx := -1
	sameSizeOldest := ^uint64(0)
	sameSizeCount := 0
	anyStaleIdx := -1
	anyStaleOldest := ^uint64(0)
	globalIdx := 0
	globalOldest := ^uint64(0)

	for i := range glassLensOpSlots {
		s := &glassLensOpSlots[i]
		if !s.valid {
			if freeIdx < 0 {
				freeIdx = i
			}
			continue
		}
		if s.key == key {
			s.stamp = glassLensOpClock
			return s.op
		}
		if s.stamp < globalOldest {
			globalOldest = s.stamp
			globalIdx = i
		}
		if s.key.size == size {
			sameSizeCount++
			if s.key.backdropVersion != backdropVersion && s.stamp < sameSizeOldest {
				sameSizeOldest = s.stamp
				sameSizeIdx = i
			}
		}
		if s.key.backdropVersion != backdropVersion && s.stamp < anyStaleOldest {
			anyStaleOldest = s.stamp
			anyStaleIdx = i
		}
	}

	// Keep >=2 backing RGBA buffers per widget size (double-buffered for Gio's GPU renderer)
	// and recycle matching-size stale buffers so interactive orbit allocates 0 image bytes.
	evictIdx := globalIdx
	switch {
	case sameSizeCount >= 2 && sameSizeIdx >= 0:
		evictIdx = sameSizeIdx
	case freeIdx >= 0:
		evictIdx = freeIdx
	case sameSizeIdx >= 0:
		evictIdx = sameSizeIdx
	case anyStaleIdx >= 0:
		evictIdx = anyStaleIdx
	}

	slot := &glassLensOpSlots[evictIdx]
	slot.img = renderGlassLens(slot.img, backdrop, fullSize, origin, size, p, clear, useStyle, style, luma)
	if slot.img == nil {
		slot.valid = false
		return paint.ImageOp{}
	}
	slot.op = paint.NewImageOp(slot.img)
	slot.key = key
	slot.stamp = glassLensOpClock
	slot.valid = true
	return slot.op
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
	case opts.Clear && th.Pal.GlassFillClear.A > 0:
		fill = th.Pal.GlassFillClear
	case opts.Clear && th.Dark:
		fill = color.NRGBA{R: 22, G: 24, B: 30, A: 143}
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
	if opts.Clear && th.Pal.GlassFillClear.A == 0 && !th.Dark && opts.FillOverride.A == 0 {
		fill.A = uint8(int(fill.A) * 78 / 100)
	}
	if opts.Hovered {
		fill = liftGlassFill(fill, th.Dark)
	}
	return fill
}

func liftGlassFill(c color.NRGBA, dark bool) color.NRGBA {
	if dark {
		return color.NRGBA{
			R: addClampedU8(c.R, 12),
			G: addClampedU8(c.G, 12),
			B: addClampedU8(c.B, 16),
			A: addClampedU8(c.A, 10),
		}
	}
	return color.NRGBA{
		R: addClampedU8(c.R, 6),
		G: addClampedU8(c.G, 6),
		B: addClampedU8(c.B, 6),
		A: addClampedU8(c.A, 10),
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

	l1 := image.Rect(rect.Min.X-s6, rect.Min.Y-s1, rect.Max.X+s6, rect.Max.Y+d10)
	c1 := shadow
	c1.A = uint8(int(shadow.A) * 20 / 100)
	if c1.A > 0 {
		paint.FillShape(gtx.Ops, c1, clip.UniformRRect(l1, r+s6).Op(gtx.Ops))
	}

	l2 := image.Rect(rect.Min.X-s3, rect.Min.Y, rect.Max.X+s3, rect.Max.Y+d5)
	c2 := shadow
	c2.A = uint8(int(shadow.A) * 38 / 100)
	if c2.A > 0 {
		paint.FillShape(gtx.Ops, c2, clip.UniformRRect(l2, r+s3).Op(gtx.Ops))
	}

	l3 := image.Rect(rect.Min.X-s1, rect.Min.Y, rect.Max.X+s1, rect.Max.Y+d2)
	c3 := shadow
	c3.A = uint8(int(shadow.A) * 62 / 100)
	if c3.A > 0 {
		paint.FillShape(gtx.Ops, c3, clip.UniformRRect(l3, r+s1).Op(gtx.Ops))
	}
}

// drawGlassInnerTopLine paints a strictly 1px inner top highlight at y=1px
// inside the rounded clip (zero thick Vista gloss band).
func drawGlassInnerTopLine(ops *op.Ops, th *theme.Theme, rect image.Rectangle, r int, hovered bool) {
	hl := th.Pal.GlassInnerHighlight
	if hl.A == 0 || rect.Dx() < 4 || rect.Dy() < 4 {
		return
	}
	if hovered {
		hl = liftRimAlpha(hl, 8)
	}
	inner := image.Rect(rect.Min.X+1, rect.Min.Y+1, rect.Max.X-1, rect.Max.Y-1)
	innerR := max(0, r-1)
	st := clip.Rect{
		Min: image.Pt(rect.Min.X, rect.Min.Y),
		Max: image.Pt(rect.Max.X, rect.Min.Y+2),
	}.Push(ops)
	paint.FillShape(ops, hl, clip.Stroke{
		Path:  clip.UniformRRect(inner, innerR).Path(ops),
		Width: 1,
	}.Op())
	st.Pop()
}

// drawActivePillTopEdge paints crisp top and subtle opposite-bottom curved
// Fresnel specular catch-light arcs on an active translucent glass lens pill
// (matching Apple HIG liquid-lens active pills without sRGB blowout).
func drawActivePillTopEdge(ops *op.Ops, th *theme.Theme, rect image.Rectangle, r int) {
	if th == nil || rect.Dx() < 4 || rect.Dy() < 6 {
		return
	}
	topCol := th.Pal.GlassRimTop
	if topCol.A == 0 {
		topCol = th.Pal.GlassInnerHighlight
	}
	if topCol.A > 0 {
		st := clip.Rect{
			Min: image.Pt(rect.Min.X-1, rect.Min.Y-1),
			Max: image.Pt(rect.Max.X+1, rect.Min.Y+2),
		}.Push(ops)
		rr := clip.UniformRRect(rect, r)
		paint.FillShape(ops, topCol, clip.Stroke{Path: rr.Path(ops), Width: 1}.Op())
		st.Pop()
	}
	botCol := topCol
	botCol.A = uint8(int(botCol.A) * 50 / 100)
	if botCol.A > 0 {
		st := clip.Rect{
			Min: image.Pt(rect.Min.X-1, rect.Max.Y-2),
			Max: image.Pt(rect.Max.X+1, rect.Max.Y+1),
		}.Push(ops)
		rr := clip.UniformRRect(rect, r)
		paint.FillShape(ops, botCol, clip.Stroke{Path: rr.Path(ops), Width: 1}.Op())
		st.Pop()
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

// drawGlassRim strokes a razor-thin 1px tapered specular rim around rect:
// crisp top arc (GlassRimTop) -> upper taper -> faint side rim (GlassRimSide)
// -> ultra-subtle bottom rim (GlassRimBottom).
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
		rimTop = liftRimAlpha(rimTop, 16)
		rimSide = liftRimAlpha(rimSide, 8)
	}
	rimMid := lerpNRGBA(rimTop, rimSide, 0.55)

	h := rect.Dy()
	topBand := max(2, min(h/4, max(2, r/2+1)))
	taperBand := max(2, min(h/4, max(3, r/2+2)))
	botBand := max(2, min(h/4, max(2, r/2+1)))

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
