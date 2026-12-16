package swrast

import (
	"image"
	"image/color"
	"math"
	"sync"
)

// LiquidLensParams configures Snell's Law refractive Liquid Glass optics
// ported from gentpan/liquidglass (squircle bezel, edge dispersion, directional Fresnel rim).
type LiquidLensParams struct {
	Radius        float32
	Refraction    float32
	Bezel         float32
	Curvature     float32
	IOR           float32
	Chroma        float32
	Specular      float32
	SpecularWidth float32
	LightAngleDeg float32
	Tint          color.NRGBA
	Dark          bool
}

// DefaultLiquidLensParams returns calibrated V4 gentpan/liquidglass optical parameters
// for floating pills (clear=true) or side sheets (clear=false) in Dark or Daylight.
func DefaultLiquidLensParams(dark, clear bool, tint color.NRGBA, radius float32) LiquidLensParams {
	refraction := float32(16.0)
	bezel := float32(0.28)
	chroma := float32(0.08)
	spec := float32(0.62)
	specW := float32(1.6)
	if !dark {
		spec = 0.78
	}
	if clear {
		refraction = 18.0
		bezel = 0.68
		chroma = 0.12
		spec = 0.78
		if !dark {
			spec = 0.90
		}
		specW = 1.8
	}
	return LiquidLensParams{
		Radius:        radius,
		Refraction:    refraction,
		Bezel:         bezel,
		Curvature:     4.0,
		IOR:           1.5,
		Chroma:        chroma,
		Specular:      spec,
		SpecularWidth: specW,
		LightAngleDeg: -120.0,
		Tint:          tint,
		Dark:          dark,
	}
}

const lensLUTSteps = 256

type lensLUTKey struct {
	curvQ int32
	iorQ  int32
}

var (
	defaultLensLUT = buildSnellBendLUT(4.0, 1.5)
	lensLUTCache   sync.Map // map[lensLUTKey]*[lensLUTSteps + 1]float32
)

func snellBendLUT(curvature, ior float32) *[lensLUTSteps + 1]float32 {
	if curvature <= 0.5 {
		curvature = 4.0
	}
	if ior <= 1.01 {
		ior = 1.5
	}
	if math.Abs(float64(curvature-4.0)) < 1e-3 && math.Abs(float64(ior-1.5)) < 1e-3 {
		return &defaultLensLUT
	}
	key := lensLUTKey{
		curvQ: int32(math.Round(float64(curvature) * 100)),
		iorQ:  int32(math.Round(float64(ior) * 100)),
	}
	if v, ok := lensLUTCache.Load(key); ok {
		return v.(*[lensLUTSteps + 1]float32)
	}
	lut := buildSnellBendLUT(float64(key.curvQ)/100.0, float64(key.iorQ)/100.0)
	actual, _ := lensLUTCache.LoadOrStore(key, &lut)
	return actual.(*[lensLUTSteps + 1]float32)
}

// buildSnellBendLUT precomputes normalized lateral bend m(s) in [0, 1] for s in [0, 1]
// from squircle surface height h(s) = (1 - (1 - s)^k)^(1/k) and Snell's Law (ior).
func buildSnellBendLUT(k, ior float64) [lensLUTSteps + 1]float32 {
	var lut [lensLUTSteps + 1]float32
	var maxBend float64
	invK := 1.0 / k
	for i := 0; i <= lensLUTSteps; i++ {
		s := float64(i) / float64(lensLUTSteps)
		if s > 1.0-1e-6 {
			s = 1.0 - 1e-6
		}
		oneMinusS := 1.0 - s
		a := math.Pow(oneMinusS, k)
		base := 1.0 - a
		if base < 1e-9 {
			base = 1e-9
		}
		slope := math.Pow(oneMinusS, k-1.0) * math.Pow(base, invK-1.0)
		theta := math.Atan(slope)
		sinRefr := math.Sin(theta) / ior
		if sinRefr > 1.0 {
			sinRefr = 1.0
		}
		refracted := math.Asin(sinRefr)
		bend := math.Tan(theta - refracted)
		lut[i] = float32(bend)
		if bend > maxBend {
			maxBend = bend
		}
	}
	if maxBend > 1e-9 {
		invMax := float32(1.0 / maxBend)
		for i := range lut {
			lut[i] *= invMax
		}
	}
	lut[lensLUTSteps] = 0
	return lut
}

// RenderLiquidLens renders a physically-inspired Snell's Law refractive Liquid Glass surface
// into dst (reusing dst when dimensions match) by sampling backdrop at screen-space origin.
// Output pixels are premultiplied RGBA with 1px anti-aliased rounded-rect coverage.
func RenderLiquidLens(dst, backdrop *image.RGBA, fullSize, origin, size image.Point, p LiquidLensParams) *image.RGBA {
	w, h := size.X, size.Y
	if w < 1 || h < 1 {
		return nil
	}
	if dst == nil || dst.Bounds().Min.X != 0 || dst.Bounds().Min.Y != 0 || dst.Bounds().Dx() != w || dst.Bounds().Dy() != h {
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
	}

	hasBackdrop := backdrop != nil && !backdrop.Bounds().Empty()
	var bw, bh int
	var bStride int
	var bPix []byte
	var scaleX, scaleY float32
	if hasBackdrop {
		bb := backdrop.Bounds()
		bw, bh = bb.Dx(), bb.Dy()
		bStride = backdrop.Stride
		bPix = backdrop.Pix
		fw, fh := fullSize.X, fullSize.Y
		if fw < 1 {
			fw = bw
		}
		if fh < 1 {
			fh = bh
		}
		scaleX = float32(bw) / float32(fw)
		scaleY = float32(bh) / float32(fh)
	}

	hw, hh := float32(w)*0.5, float32(h)*0.5
	minHalf := min(hw, hh)
	r := min(max(p.Radius, 0), minHalf)
	bezelFrac := p.Bezel
	if bezelFrac <= 0 {
		bezelFrac = 0.4
	}
	maxBezelPx := float32(24.0)
	if bezelFrac >= 0.5 {
		maxBezelPx = 26.0
	}
	bezelPx := min(max(min(bezelFrac, 1)*minHalf, 1.0), maxBezelPx)
	rimWidth := max(p.SpecularWidth, 0.5)
	glowWidth := rimWidth * 5.0
	flatInset := max(bezelPx, glowWidth)

	lut := snellBendLUT(p.Curvature, p.IOR)
	rad := float64(p.LightAngleDeg) * math.Pi / 180.0
	lx, ly := float32(math.Cos(rad)), float32(math.Sin(rad))

	ta := float32(p.Tint.A) / 255.0
	invTA := 1.0 - ta
	tintR, tintG, tintB := float32(p.Tint.R)*ta, float32(p.Tint.G)*ta, float32(p.Tint.B)*ta
	vibrancy := float32(1.0)
	if p.Dark {
		vibrancy = 1.22
	}
	invW := float32(1.0) / float32(max(w-1, 1))
	invH := float32(1.0) / float32(max(h-1, 1))

	oxBase, oyBase := float32(origin.X)+0.5, float32(origin.Y)+0.5
	dpix, dstride := dst.Pix, dst.Stride
	hasChroma := p.Chroma > 1e-4
	chromaHalf, chromaFull := 1.0+p.Chroma*0.5, 1.0+p.Chroma

	for y := 0; y < h; y++ {
		py := float32(y) + 0.5 - hh
		qy := abs32(py) - (hh - r)
		oy := max(qy, 0)
		sy := oyBase + float32(y)
		vFrac := float32(y) * invH
		row := dpix[y*dstride : y*dstride+w*4]

		for x := 0; x < w; x++ {
			px := float32(x) + 0.5 - hw
			qx := abs32(px) - (hw - r)
			ox := max(qx, 0)
			corner := ox + oy
			if ox > 0 && oy > 0 {
				corner = float32(math.Sqrt(float64(ox*ox + oy*oy)))
			}
			dist := corner + min(max(qx, qy), 0) - r
			cov := 0.5 - dist
			off := x * 4
			if cov <= 0 {
				row[off], row[off+1], row[off+2], row[off+3] = 0, 0, 0, 0
				continue
			}
			cov = min(cov, 1)
			inset := max(-dist, 0)
			sx := oxBase + float32(x)

			// Fast flat-interior path: skip Snell bend, chroma, and Fresnel rim.
			if inset >= flatInset {
				cr, cg, cb := tintR, tintG, tintB
				if hasBackdrop {
					br, bg, bb := sampleBackdropBilinear(bPix, bStride, bw, bh, sx*scaleX, sy*scaleY)
					cr += min(br*vibrancy, 255) * invTA
					cg += min(bg*vibrancy, 255) * invTA
					cb += min(bb*vibrancy, 255) * invTA
				} else {
					ar, ag, ab := studioAmbientBase(p.Dark, float32(x)*invW, vFrac)
					cr += ar * invTA
					cg += ag * invTA
					cb += ab * invTA
				}
				row[off], row[off+1], row[off+2], row[off+3] = clampByte(cr), clampByte(cg), clampByte(cb), 255
				continue
			}

			// Outward normal (nx, ny) pointing away from lens center.
			var nx, ny float32
			if qx > 0 && qy > 0 && corner > 1e-6 {
				nx, ny = ox/corner, oy/corner
			} else if qx > qy {
				nx = 1
			} else {
				ny = 1
			}
			if px < 0 {
				nx = -nx
			}
			if py < 0 {
				ny = -ny
			}

			// Snell's Law lateral bend (convex lens samples inward along -n).
			var bendPx float32
			if inset < bezelPx && p.Refraction != 0 {
				idx := min(max(int(inset/bezelPx*float32(lensLUTSteps)+0.5), 0), lensLUTSteps)
				bendPx = lut[idx] * p.Refraction
			}

			cr, cg, cb := tintR, tintG, tintB
			if hasBackdrop {
				dx, dy := -nx*bendPx, -ny*bendPx
				if hasChroma && bendPx > 0.05 {
					br, _, _ := sampleBackdropBilinear(bPix, bStride, bw, bh, (sx+dx)*scaleX, (sy+dy)*scaleY)
					_, bg, _ := sampleBackdropBilinear(bPix, bStride, bw, bh, (sx+dx*chromaHalf)*scaleX, (sy+dy*chromaHalf)*scaleY)
					_, _, bb := sampleBackdropBilinear(bPix, bStride, bw, bh, (sx+dx*chromaFull)*scaleX, (sy+dy*chromaFull)*scaleY)
					cr += min(br*vibrancy, 255) * invTA
					cg += min(bg*vibrancy, 255) * invTA
					cb += min(bb*vibrancy, 255) * invTA
				} else {
					br, bg, bb := sampleBackdropBilinear(bPix, bStride, bw, bh, (sx+dx)*scaleX, (sy+dy)*scaleY)
					cr += min(br*vibrancy, 255) * invTA
					cg += min(bg*vibrancy, 255) * invTA
					cb += min(bb*vibrancy, 255) * invTA
				}
			} else {
				ar, ag, ab := studioAmbientBase(p.Dark, float32(x)*invW, vFrac)
				cr += ar * invTA
				cg += ag * invTA
				cb += ab * invTA
			}

			f := nx*lx + ny*ly
			dirTerm := 0.55 * (-f)
			if f > 0 {
				dirTerm = f
			}

			// Schlick Fresnel bezel environment reflection (cool-silver studio skylight + opposite bounce).
			if p.Specular > 0 && inset < bezelPx {
				oneMinusCos := 1.0 - inset/bezelPx
				fresnel := 0.04 + 0.96*oneMinusCos*oneMinusCos*oneMinusCos
				env := fresnel * (0.05 + 0.19*dirTerm) * p.Specular
				if p.Dark {
					cr += env * 224.0
					cg += env * 232.0
					cb += env * 246.0
				} else {
					cr += env * 255.0
					cg += env * 255.0
					cb += env * 255.0
				}
			}

			// Directional Fresnel rim highlight (top-left key + subtle opposite back-reflection).
			if p.Specular > 0 && inset < glowWidth {
				crisp := max(1.0-inset/rimWidth, 0)
				glow := max(1.0-inset/glowWidth, 0)
				rim := p.Specular * (crisp*crisp + 0.3*glow*glow) * (0.12 + 0.88*dirTerm) * 255.0
				if p.Dark {
					cr += rim * 0.96
					cg += rim * 0.98
					cb += rim
				} else {
					cr += rim
					cg += rim
					cb += rim
				}
			}

			// Premultiply by 1px AA coverage for image.RGBA.
			if cov < 1 {
				row[off], row[off+1], row[off+2], row[off+3] = clampByte(cr*cov), clampByte(cg*cov), clampByte(cb*cov), clampByte(cov*255.0)
			} else {
				row[off], row[off+1], row[off+2], row[off+3] = clampByte(cr), clampByte(cg), clampByte(cb), 255
			}
		}
	}
	return dst
}

func studioAmbientBase(dark bool, u, v float32) (r, g, b float32) {
	t := min(max(0.5*(u+v), 0), 1)
	if dark {
		return 18.0 - 8.0*t, 21.0 - 9.0*t, 30.0 - 12.0*t
	}
	return 250.0 - 14.0*t, 249.0 - 15.0*t, 246.0 - 19.0*t
}

func sampleBackdropBilinear(pix []byte, stride, w, h int, fx, fy float32) (r, g, b float32) {
	fx -= 0.5
	fy -= 0.5
	maxX := float32(w - 1)
	maxY := float32(h - 1)
	if fx < 0 {
		fx = 0
	} else if fx > maxX {
		fx = maxX
	}
	if fy < 0 {
		fy = 0
	} else if fy > maxY {
		fy = maxY
	}
	x0 := int(fx)
	y0 := int(fy)
	x1 := x0 + 1
	if x1 >= w {
		x1 = w - 1
	}
	y1 := y0 + 1
	if y1 >= h {
		y1 = h - 1
	}
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	ix := 1.0 - tx
	iy := 1.0 - ty

	row0 := y0 * stride
	row1 := y1 * stride
	o00 := row0 + x0*4
	o10 := row0 + x1*4
	o01 := row1 + x0*4
	o11 := row1 + x1*4

	w00 := ix * iy
	w10 := tx * iy
	w01 := ix * ty
	w11 := tx * ty

	r = float32(pix[o00])*w00 + float32(pix[o10])*w10 + float32(pix[o01])*w01 + float32(pix[o11])*w11
	g = float32(pix[o00+1])*w00 + float32(pix[o10+1])*w10 + float32(pix[o01+1])*w01 + float32(pix[o11+1])*w11
	b = float32(pix[o00+2])*w00 + float32(pix[o10+2])*w10 + float32(pix[o01+2])*w01 + float32(pix[o11+2])*w11
	return r, g, b
}

func clampByte(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

const liquidLensCacheSlots = 32

type liquidLensCacheKey struct {
	backdropVersion uint64
	origin          image.Point
	size            image.Point
	radiusQ         int32
	tint            color.NRGBA
	dark            bool
	clear           bool
}

type liquidLensSlot struct {
	valid bool
	key   liquidLensCacheKey
	stamp uint64
	img   *image.RGBA
}

// LiquidLensCache is a thread-safe, bounded 32-slot LRU cache of rendered Liquid Glass lenses.
// Cache hits execute in O(1) with 0 heap allocations and 0 ms CPU cost on idle frames.
type LiquidLensCache struct {
	mu    sync.Mutex
	clock uint64
	slots [liquidLensCacheSlots]liquidLensSlot
}

// Get returns a cached Liquid Glass lens image for the given key or renders and caches a new one.
// When backdropVersion == 0, caching is bypassed.
func (c *LiquidLensCache) Get(backdrop *image.RGBA, backdropVersion uint64, fullSize, origin, size image.Point, p LiquidLensParams, clear bool) *image.RGBA {
	if size.X < 1 || size.Y < 1 {
		return nil
	}
	if c == nil || backdropVersion == 0 {
		return RenderLiquidLens(nil, backdrop, fullSize, origin, size, p)
	}
	key := liquidLensCacheKey{
		backdropVersion: backdropVersion,
		origin:          origin,
		size:            size,
		radiusQ:         int32(math.Round(float64(p.Radius) * 4.0)),
		tint:            p.Tint,
		dark:            p.Dark,
		clear:           clear,
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.clock++
	evictIdx := 0
	oldestStamp := ^uint64(0)
	for i := range c.slots {
		s := &c.slots[i]
		if s.valid && s.key == key {
			s.stamp = c.clock
			return s.img
		}
		if !s.valid {
			evictIdx = i
			oldestStamp = 0
		} else if s.stamp < oldestStamp {
			oldestStamp = s.stamp
			evictIdx = i
		}
	}

	slot := &c.slots[evictIdx]
	slot.img = RenderLiquidLens(slot.img, backdrop, fullSize, origin, size, p)
	slot.key = key
	slot.stamp = c.clock
	slot.valid = true
	return slot.img
}
