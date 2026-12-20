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

// GlassBackdrop holds the live per-frame viewport RGBA backdrop and its
// screen-space rectangle so floating GlassSurface panels, toolbars, ViewCubes,
// and dropdown menus refract live 3D pixels automatically via santokki/liquidglass.
type GlassBackdrop struct {
	Img          *image.RGBA
	External     *paint.ExternalImageHandle
	ViewportRect image.Rectangle
	Version      uint64
}

var (
	frameBackdropMu    sync.RWMutex
	frameBackdropState GlassBackdrop
	frameBackdropSeq   uint64

	ambientBackdropOnce  sync.Once
	ambientBackdropDark  *image.RGBA
	ambientBackdropLight *image.RGBA
)

// SetFrameBackdrop publishes the live viewport RGBA frame and its screen-space
// rectangle for all floating GlassSurface overlays painted later in the frame.
// Zero heap allocations per call.
func SetFrameBackdrop(img *image.RGBA, viewportRect image.Rectangle) {
	frameBackdropMu.Lock()
	if img == nil || img.Bounds().Empty() {
		frameBackdropState = GlassBackdrop{}
		frameBackdropMu.Unlock()
		return
	}
	frameBackdropSeq++
	if viewportRect.Empty() {
		viewportRect = image.Rectangle{Max: img.Bounds().Size()}
	}
	frameBackdropState = GlassBackdrop{
		Img:          img,
		ViewportRect: viewportRect,
		Version:      frameBackdropSeq,
	}
	frameBackdropMu.Unlock()
}

// SetFrameBackdropVersion publishes the live viewport RGBA frame with an
// explicit monotonic version so idle frames hit the 48-slot lens cache with
// zero re-renders and zero heap allocations.
func SetFrameBackdropVersion(img *image.RGBA, viewportRect image.Rectangle, version uint64) {
	frameBackdropMu.Lock()
	if img == nil || img.Bounds().Empty() {
		frameBackdropState = GlassBackdrop{}
		frameBackdropMu.Unlock()
		return
	}
	if version == 0 {
		frameBackdropSeq++
		version = frameBackdropSeq
	}
	if viewportRect.Empty() {
		viewportRect = image.Rectangle{Max: img.Bounds().Size()}
	}
	frameBackdropState = GlassBackdrop{
		Img:          img,
		ViewportRect: viewportRect,
		Version:      version,
	}
	frameBackdropMu.Unlock()
}

// ClearFrameBackdrop clears the active per-frame viewport backdrop.
func ClearFrameBackdrop() {
	frameBackdropMu.Lock()
	frameBackdropState = GlassBackdrop{}
	frameBackdropMu.Unlock()
}

// FrameBackdrop returns a snapshot of the active per-frame viewport backdrop.
func FrameBackdrop() GlassBackdrop {
	frameBackdropMu.RLock()
	fb := frameBackdropState
	frameBackdropMu.RUnlock()
	return fb
}

// SetFrameExternalBackdrop publishes a zero-copy GPU texture handle (e.g. DMABUF)
// and its screen-space viewport rectangle for all floating GlassSurface overlays
// painted later in the frame, enabling native GPU LiquidGlassOp passes with zero
// CPU readback.
func SetFrameExternalBackdrop(handle *paint.ExternalImageHandle, viewportRect image.Rectangle, version uint64) {
	frameBackdropMu.Lock()
	if handle == nil {
		frameBackdropState.External = nil
		frameBackdropMu.Unlock()
		return
	}
	if version == 0 {
		frameBackdropSeq++
		version = frameBackdropSeq
	}
	frameBackdropState.External = handle
	if !viewportRect.Empty() {
		frameBackdropState.ViewportRect = viewportRect
	}
	frameBackdropState.Version = version
	frameBackdropMu.Unlock()
}

// FrameExternalBackdrop returns the active per-frame zero-copy GPU external
// backdrop handle, its viewport rectangle, and its monotonic version.
func FrameExternalBackdrop() (*paint.ExternalImageHandle, image.Rectangle, uint64) {
	frameBackdropMu.RLock()
	h := frameBackdropState.External
	rect := frameBackdropState.ViewportRect
	ver := frameBackdropState.Version
	frameBackdropMu.RUnlock()
	return h, rect, ver
}

func ambientGlassBackdrop(dark bool) *image.RGBA {
	ambientBackdropOnce.Do(func() {
		const sz = 512
		ambientBackdropDark = buildAmbientGlassTile(sz, sz, true)
		ambientBackdropLight = buildAmbientGlassTile(sz, sz, false)
	})
	if dark {
		return ambientBackdropDark
	}
	return ambientBackdropLight
}

func buildAmbientGlassTile(w, h int, dark bool) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		t := float32(y) / float32(max(1, h-1))
		rowOff := y * img.Stride
		gridY := (y % 32) == 0
		for x := 0; x < w; x++ {
			u := float32(x) / float32(max(1, w-1))
			gridX := (x % 32) == 0
			var r, g, b float32
			if dark {
				r = 16 + 18*(1-t) + 8*u
				g = 20 + 22*(1-t) + 10*(1-u)
				b = 28 + 30*(1-t) + 14*u
				if gridX || gridY {
					r += 14
					g += 17
					b += 24
				}
			} else {
				r = 226 + 18*(1-t) - 6*u
				g = 229 + 17*(1-t) - 5*u
				b = 235 + 15*(1-t) + 4*u
				if gridX || gridY {
					r -= 16
					g -= 15
					b -= 12
				}
			}
			off := rowOff + x*4
			img.Pix[off+0] = uint8(min(255, max(0, int(r))))
			img.Pix[off+1] = uint8(min(255, max(0, int(g))))
			img.Pix[off+2] = uint8(min(255, max(0, int(b))))
			img.Pix[off+3] = 255
		}
	}
	return img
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
	Backdrop         *GlassBackdrop             // Optional explicit live backdrop context (defaults to FrameBackdrop())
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
	r := themeRadiusPx(gtx, th.RadiusCard, unit.Dp(10), w, h)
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
			radDp = unit.Dp(16)
		}
	}
	r := clampRadiusPx(gtx.Dp(radDp), w, h)
	rect := image.Rect(0, 0, w, h)

	// 1. Wide soft 3-layer feathered outer drop shadow.
	if !opts.NoShadow && th.Pal.GlassShadow.A > 0 {
		drawGlassShadow(gtx, th.Pal.GlassShadow, rect, r)
	}

	rr := clip.UniformRRect(rect, r)

	// 2. Resolve live RGBA backdrop for software fallback while letting native
	// GPU LiquidGlassOp capture directly from the live composited framebuffer at
	// exact window coordinates (preserving Single 3D, 4-Quad, MenuBar, and Modal
	// scrim alignment with 0-pixel offset).
	lensBackdrop := opts.SharpBackdropImg
	if lensBackdrop == nil {
		lensBackdrop = opts.BackdropImg
	} else if opts.BackdropImg != nil && opts.BackdropImg.Bounds().Dx() > lensBackdrop.Bounds().Dx() {
		lensBackdrop = opts.BackdropImg
	}
	if lensBackdrop == nil {
		var fb GlassBackdrop
		if opts.Backdrop != nil {
			fb = *opts.Backdrop
		} else {
			fb = FrameBackdrop()
		}
		if fb.Img != nil && !fb.Img.Bounds().Empty() {
			lensBackdrop = fb.Img
		}
	}

	// If a legacy pre-blurred BackdropOp was explicitly provided without an
	// RGBA backdrop, paint it underneath so Carbon C2 LiquidGlassOp refracts
	// it live on the GPU framebuffer.
	if imgSz := opts.BackdropOp.Size(); lensBackdrop == nil &&
		imgSz.X > 0 && imgSz.Y > 0 &&
		opts.BackdropFullSize.X > 0 && opts.BackdropFullSize.Y > 0 {
		rrBg := rr.Push(gtx.Ops)
		sx := float32(opts.BackdropFullSize.X) / float32(imgSz.X)
		sy := float32(opts.BackdropFullSize.Y) / float32(imgSz.Y)
		off := op.Offset(image.Pt(-opts.BackdropOffset.X, -opts.BackdropOffset.Y)).Push(gtx.Ops)
		sc := op.Affine(f32.Affine2D{}.Scale(f32.Pt(0, 0), f32.Pt(sx, sy))).Push(gtx.Ops)
		opts.BackdropOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		sc.Pop()
		off.Pop()
		rrBg.Pop()
	}

	// 3. Always render translucent floating glass surfaces via Santokki's native
	// Carbon C2 GPU LiquidGlassOp against the live GPU framebuffer (with automatic
	// AVX2 CPU fallback via Backdrop).
	luma := opts.BackdropLuma
	if luma <= 0 {
		if th.Dark {
			luma = 0.15
		} else {
			luma = 0.85
		}
	}
	effUseStyle := opts.UseStyle
	effStyle := opts.Style
	if !effUseStyle {
		if opts.Clear {
			effStyle = GlassStyleClear
		} else {
			effStyle = GlassStyleFrosted
		}
	}
	lgParams := liquidglass.ParamsForStyle(effStyle, th.Dark, luma, float32(r))
	if opts.FillOverride.A > 0 {
		lgParams.Tint = opts.FillOverride
	}
	if opts.Hovered {
		lgParams.SpecularStrength *= 1.18
	}
	lgOp := paint.NewLiquidGlassOp(image.Point{}, image.Pt(w, h), lgParams)
	if lensBackdrop != nil {
		lgOp.Backdrop = lensBackdrop
	} else {
		lgOp.Backdrop = ambientGlassBackdrop(th.Dark)
	}
	lgOp.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)

	rrClip := rr.Push(gtx.Ops)
	call.Add(gtx.Ops)
	rrClip.Pop()

	if !opts.NoBorder && opts.BorderColor.A > 0 {
		DrawCADBorder(gtx.Ops, gtx, th, rect, r, cadBorderColor(th, opts.BorderColor, opts.Hovered))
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
	sample := backdrop
	sampleOrigin := origin
	if sample == nil || sample.Bounds().Empty() {
		sample = ambientGlassBackdrop(p.Dark)
		sampleOrigin = image.Point{}
	} else {
		bw := sample.Bounds().Dx()
		bh := sample.Bounds().Dy()
		if fullSize.X > 0 && fullSize.Y > 0 && (bw != fullSize.X || bh != fullSize.Y) {
			// Map full-viewport coordinates proportionally into downsampled backdrop space.
			sampleOrigin.X = (origin.X * bw) / fullSize.X
			sampleOrigin.Y = (origin.Y * bh) / fullSize.Y
		}
		if maxOx := max(0, bw-size.X); sampleOrigin.X > maxOx {
			sampleOrigin.X = maxOx
		}
		if maxOy := max(0, bh-size.Y); sampleOrigin.Y > maxOy {
			sampleOrigin.Y = maxOy
		}
		if sampleOrigin.X < 0 {
			sampleOrigin.X = 0
		}
		if sampleOrigin.Y < 0 {
			sampleOrigin.Y = 0
		}
	}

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
	if img := santokkiGlassEngine.Render(dst, sample, sampleOrigin, size, lgParams); img != nil {
		return img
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

// GlassActiveFill returns the canonical soft luminous frosted active pill fill:
// rgba(255,255,255,0.14) in Precision Dark and rgba(0,0,0,0.08) in Technical Daylight.
func GlassActiveFill(th *theme.Theme) color.NRGBA {
	if th == nil {
		return color.NRGBA{R: 255, G: 255, B: 255, A: 36}
	}
	if !th.Dark {
		return color.NRGBA{R: 0, G: 0, B: 0, A: 20}
	}
	return color.NRGBA{R: 255, G: 255, B: 255, A: 36}
}

// GlassHoverFill returns the canonical whisper-soft frosted hover pill fill:
// rgba(255,255,255,0.08) in Precision Dark and rgba(0,0,0,0.05) in Technical Daylight.
func GlassHoverFill(th *theme.Theme) color.NRGBA {
	if th == nil {
		return color.NRGBA{R: 255, G: 255, B: 255, A: 20}
	}
	if !th.Dark {
		return color.NRGBA{R: 0, G: 0, B: 0, A: 13}
	}
	return color.NRGBA{R: 255, G: 255, B: 255, A: 20}
}

// GlassActivePill paints the single canonical concentric inset Liquid Glass
// active selection pill across all floating capsule bars, segmented switchers,
// Left Tool Rail items, ViewCube buttons, Inspector sub-tabs, dropdown rows,
// and modal tabs. Pass radius <= 0 for a full stadium capsule (min(w,h)/2).
func GlassActivePill(ops *op.Ops, gtx layout.Context, th *theme.Theme, rect image.Rectangle, radius int, accentIcon bool) {
	_ = accentIcon
	if ops == nil || th == nil || rect.Dx() <= 0 || rect.Dy() <= 0 {
		return
	}
	r := radius
	if r <= 0 {
		r = min(rect.Dx(), rect.Dy()) / 2
	} else {
		r = clampRadiusPx(r, rect.Dx(), rect.Dy())
	}
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(ops, GlassActiveFill(th), rr.Op(ops))

	if rect.Dx() >= 4 && rect.Dy() >= 4 {
		bw := float32(th.HairlinePx(gtx.Metric))
		hl := color.NRGBA{R: 255, G: 255, B: 255, A: 38}
		if !th.Dark {
			hl = color.NRGBA{R: 255, G: 255, B: 255, A: 165}
		}
		topBand := clip.Rect{
			Min: image.Pt(rect.Min.X, rect.Min.Y),
			Max: image.Pt(rect.Max.X, rect.Min.Y+max(2, int(bw)+1)),
		}.Push(ops)
		paint.FillShape(ops, hl, clip.Stroke{Path: rr.Path(ops), Width: bw}.Op())
		topBand.Pop()
	}
}

// GlassHoverPill paints the matching concentric hover pill with stadium-safe radius.
func GlassHoverPill(ops *op.Ops, th *theme.Theme, rect image.Rectangle, radius int) {
	if ops == nil || th == nil || rect.Dx() <= 0 || rect.Dy() <= 0 {
		return
	}
	r := radius
	if r <= 0 {
		r = min(rect.Dx(), rect.Dy()) / 2
	} else {
		r = clampRadiusPx(r, rect.Dx(), rect.Dy())
	}
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(ops, GlassHoverFill(th), rr.Op(ops))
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
