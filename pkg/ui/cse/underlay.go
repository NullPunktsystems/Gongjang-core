package cse

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// DefaultUnderlayOpacity is the default alpha blend factor for calibrated CSE
// reference image backdrops.
const DefaultUnderlayOpacity = 0.35

// UnderlayConfig describes a calibrated 2D reference image backdrop rendered
// directly across the CSE Y-Z coordinate plane behind grid lines and contours.
type UnderlayConfig struct {
	Enabled      bool    `json:"enabled,omitempty"`
	ImagePath    string  `json:"image_path,omitempty"`
	WorldWidthM  float64 `json:"world_width_m,omitempty"`
	WorldHeightM float64 `json:"world_height_m,omitempty"`
	CenterYM     float64 `json:"center_y_m,omitempty"`
	CenterZM     float64 `json:"center_z_m,omitempty"`
	Opacity      float64 `json:"opacity,omitempty"`
	Scale        float64 `json:"scale,omitempty"`
	FlipH        bool    `json:"flip_h,omitempty"`
	FlipV        bool    `json:"flip_v,omitempty"`
}

// DefaultUnderlayConfig returns a calibrated UnderlayConfig with sensible defaults.
func DefaultUnderlayConfig() UnderlayConfig {
	return UnderlayConfig{
		Opacity: DefaultUnderlayOpacity,
		Scale:   1.0,
	}
}

// Sanitized returns a copy of c with finite, clamped numeric parameters.
func (c UnderlayConfig) Sanitized() UnderlayConfig {
	out := c
	if math.IsNaN(out.Opacity) || math.IsInf(out.Opacity, 0) || out.Opacity < 0 {
		out.Opacity = DefaultUnderlayOpacity
	}
	out.Opacity = clampF64(out.Opacity, 0.0, 1.0)

	if math.IsNaN(out.Scale) || math.IsInf(out.Scale, 0) || out.Scale <= 0 {
		out.Scale = 1.0
	}
	out.Scale = clampF64(out.Scale, 0.01, 100.0)

	if math.IsNaN(out.WorldWidthM) || math.IsInf(out.WorldWidthM, 0) || out.WorldWidthM < 0 {
		out.WorldWidthM = 0
	}
	if math.IsNaN(out.WorldHeightM) || math.IsInf(out.WorldHeightM, 0) || out.WorldHeightM < 0 {
		out.WorldHeightM = 0
	}
	out.WorldWidthM = clampF64(out.WorldWidthM, 0, 2*MaxCoordM)
	out.WorldHeightM = clampF64(out.WorldHeightM, 0, 2*MaxCoordM)

	if math.IsNaN(out.CenterYM) || math.IsInf(out.CenterYM, 0) {
		out.CenterYM = 0
	}
	if math.IsNaN(out.CenterZM) || math.IsInf(out.CenterZM, 0) {
		out.CenterZM = 0
	}
	out.CenterYM = clampF64(out.CenterYM, -MaxCoordM, MaxCoordM)
	out.CenterZM = clampF64(out.CenterZM, -MaxCoordM, MaxCoordM)
	return out
}

// WorldBounds computes the calibrated world-space (Y, Z) rectangle occupied by
// an underlay image of pixel dimensions (imgW, imgH).
func (c UnderlayConfig) WorldBounds(imgW, imgH int) (minY, maxY, minZ, maxZ float64, ok bool) {
	if imgW <= 0 || imgH <= 0 {
		return 0, 0, 0, 0, false
	}
	sc := c.Sanitized()
	aspect := float64(imgW) / float64(imgH)
	wM := sc.WorldWidthM
	hM := sc.WorldHeightM
	switch {
	case wM <= 0 && hM <= 0:
		wM = 2.0
		hM = wM / aspect
	case wM > 0 && hM <= 0:
		hM = wM / aspect
	case hM > 0 && wM <= 0:
		wM = hM * aspect
	}
	wM = clampF64(wM*sc.Scale, 0.005, 2*MaxCoordM)
	hM = clampF64(hM*sc.Scale, 0.005, 2*MaxCoordM)
	return sc.CenterYM - 0.5*wM, sc.CenterYM + 0.5*wM, sc.CenterZM - 0.5*hM, sc.CenterZM + 0.5*hM, true
}

// underlayState holds the decoded reference image, calibrated config, GPU-ready
// cached ImageOp, and inline controls owned by Editor.
type underlayState struct {
	src         image.Image
	cfg         UnderlayConfig
	cachedSrc   image.Image
	cachedAlpha uint8
	cachedFlipH bool
	cachedFlipV bool
	bakedImg    *image.NRGBA
	imageOp     paint.ImageOp
	hasOp       bool

	btnEnabled widget.Clickable
	btnFlipH   widget.Clickable
	btnFlipV   widget.Clickable
	slOpacity  widget.Float
}

func (u *underlayState) set(img image.Image, cfg UnderlayConfig) {
	u.src = img
	u.cfg = cfg.Sanitized()
	if img == nil {
		u.cachedSrc = nil
		u.bakedImg = nil
		u.hasOp = false
	}
}

func (u *underlayState) setConfig(cfg UnderlayConfig) {
	u.cfg = cfg.Sanitized()
}

func (u *underlayState) clear() {
	u.src = nil
	u.cfg.Enabled = false
	u.cachedSrc = nil
	u.bakedImg = nil
	u.hasOp = false
}

func (u *underlayState) alphaByte() uint8 {
	opVal := clampF64(u.cfg.Opacity, 0.0, 1.0)
	return uint8(math.Round(opVal * 255.0))
}

func (u *underlayState) ensureImageOp() bool {
	if u.src == nil {
		return false
	}
	alpha := u.alphaByte()
	if alpha == 0 {
		return false
	}
	if u.hasOp && u.cachedSrc == u.src && u.cachedAlpha == alpha &&
		u.cachedFlipH == u.cfg.FlipH && u.cachedFlipV == u.cfg.FlipV {
		return true
	}
	u.bakedImg = bakeUnderlayNRGBA(u.src, alpha, u.cfg.FlipH, u.cfg.FlipV)
	if u.bakedImg == nil {
		u.hasOp = false
		return false
	}
	u.imageOp = paint.NewImageOp(u.bakedImg)
	u.cachedSrc = u.src
	u.cachedAlpha = alpha
	u.cachedFlipH = u.cfg.FlipH
	u.cachedFlipV = u.cfg.FlipV
	u.hasOp = true
	return true
}

// bakeUnderlayNRGBA produces a flipped and alpha-modulated NRGBA copy of src.
func bakeUnderlayNRGBA(src image.Image, alpha uint8, flipH, flipV bool) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	aScale := uint32(alpha)

	if nrgba, ok := src.(*image.NRGBA); ok {
		for y := 0; y < h; y++ {
			sy := y
			if flipV {
				sy = h - 1 - y
			}
			srcRow := (b.Min.Y + sy - nrgba.Rect.Min.Y) * nrgba.Stride
			dstRow := y * dst.Stride
			for x := 0; x < w; x++ {
				sx := x
				if flipH {
					sx = w - 1 - x
				}
				si := srcRow + (b.Min.X+sx-nrgba.Rect.Min.X)*4
				di := dstRow + x*4
				dst.Pix[di+0] = nrgba.Pix[si+0]
				dst.Pix[di+1] = nrgba.Pix[si+1]
				dst.Pix[di+2] = nrgba.Pix[si+2]
				dst.Pix[di+3] = uint8((uint32(nrgba.Pix[si+3])*aScale + 127) / 255)
			}
		}
		return dst
	}

	for y := 0; y < h; y++ {
		sy := y
		if flipV {
			sy = h - 1 - y
		}
		for x := 0; x < w; x++ {
			sx := x
			if flipH {
				sx = w - 1 - x
			}
			c := color.NRGBAModel.Convert(src.At(b.Min.X+sx, b.Min.Y+sy)).(color.NRGBA)
			c.A = uint8((uint32(c.A)*aScale + 127) / 255)
			dst.SetNRGBA(x, y, c)
		}
	}
	return dst
}

// drawOnCanvas renders the calibrated reference image pan/zoom-locked to CSE
// world coordinates inside the active canvas clip region.
func (u *underlayState) drawOnCanvas(ops *op.Ops, sz image.Point, toScreen func(yM, zM float64) f32.Point) bool {
	if !u.cfg.Enabled || !u.ensureImageOp() {
		return false
	}
	imgB := u.bakedImg.Bounds()
	imgW, imgH := imgB.Dx(), imgB.Dy()
	minY, maxY, minZ, maxZ, ok := u.cfg.WorldBounds(imgW, imgH)
	if !ok {
		return false
	}
	tl := toScreen(minY, maxZ)
	br := toScreen(maxY, minZ)
	dstW := br.X - tl.X
	dstH := br.Y - tl.Y
	if dstW <= 0.5 || dstH <= 0.5 {
		return false
	}
	if br.X <= 0 || br.Y <= 0 || tl.X >= float32(sz.X) || tl.Y >= float32(sz.Y) {
		return false
	}
	sx := dstW / float32(imgW)
	sy := dstH / float32(imgH)
	aff := op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(sx, sy)).Offset(tl)).Push(ops)
	u.imageOp.Add(ops)
	paint.PaintOp{}.Add(ops)
	aff.Pop()
	return true
}

// SetUnderlay attaches a calibrated reference image and configuration to Editor.
func (e *Editor) SetUnderlay(img image.Image, cfg UnderlayConfig) {
	e.underlay.set(img, cfg)
}

// SetUnderlayConfig updates the calibrated underlay parameters without replacing
// the currently loaded reference image.
func (e *Editor) SetUnderlayConfig(cfg UnderlayConfig) {
	e.underlay.setConfig(cfg)
}

// UnderlayConfig returns the current sanitized calibrated underlay configuration.
func (e *Editor) UnderlayConfig() UnderlayConfig {
	return e.underlay.cfg
}

// HasUnderlayImage reports whether a reference image is currently attached.
func (e *Editor) HasUnderlayImage() bool {
	return e.underlay.src != nil
}

// ClearUnderlay detaches the reference image and disables underlay rendering.
func (e *Editor) ClearUnderlay() {
	e.underlay.clear()
}

func (e *Editor) notifyUnderlayChange() {
	if e.cb.OnUnderlayChange != nil {
		e.cb.OnUnderlayChange(e.underlay.cfg)
	}
}

func (e *Editor) layoutUnderlayControls(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if e.underlay.src == nil {
		return layout.Dimensions{}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CategoryHeader(gtx, th, nil, "Calibrated Underlay", true, nil)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(4), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return compactCheckbox(gtx, th, &e.underlay.btnEnabled, "Underlay", e.underlay.cfg.Enabled, func() {
								e.underlay.cfg.Enabled = !e.underlay.cfg.Enabled
								e.notifyUnderlayChange()
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return compactCheckbox(gtx, th, &e.underlay.btnFlipH, "Flip H", e.underlay.cfg.FlipH, func() {
								e.underlay.cfg.FlipH = !e.underlay.cfg.FlipH
								e.notifyUnderlayChange()
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return compactCheckbox(gtx, th, &e.underlay.btnFlipV, "Flip V", e.underlay.cfg.FlipV, func() {
							e.underlay.cfg.FlipV = !e.underlay.cfg.FlipV
							e.notifyUnderlayChange()
						})
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			pct := int(math.Round(e.underlay.cfg.Opacity * 100.0))
			d, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Underlay Opacity", fmt.Sprintf("%d%%", pct), &e.underlay.slOpacity, e.underlay.cfg.Opacity, 0.0, 1.0)
			if ev.Changed || ev.DragEnd {
				e.underlay.cfg.Opacity = clampF64(ev.Value, 0.0, 1.0)
				e.notifyUnderlayChange()
			}
			return d
		}),
	)
}
