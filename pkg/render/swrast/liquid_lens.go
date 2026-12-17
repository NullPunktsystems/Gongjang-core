package swrast

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"sync"
	"unsafe"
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

type interiorScaleMode uint8

const (
	interiorScaleGeneric interiorScaleMode = iota
	interiorScaleUnit
	interiorScaleHalf
)

type liquidLensTask struct {
	plan        *compiledLensPlan
	dpix        []byte
	dstride     int
	hasBackdrop bool
	bPix        []byte
	bStride     int
	bw, bh      int
	scaleX      float32
	scaleY      float32
	originX     int
	originY     int
	oxBase      float32
	oyBase      float32
	tintR       float32
	tintG       float32
	tintB       float32
	invTA       float32
	vibrancy    float32
	vibInv65536 float32
	maxVib      float32
	invW        float32
	invH        float32
	dark        bool
	hasChroma   bool
	chromaHalf  float32
	chromaFull  float32
	scaleMode   interiorScaleMode
	tones       *cachedToneTables
}

func (t *liquidLensTask) renderRows(y0, y1 int) {
	w := t.plan.w
	rows := t.plan.rows
	pixels := t.plan.pixels

	for y := y0; y < y1; y++ {
		span := rows[y]
		drow := t.dpix[y*t.dstride : y*t.dstride+w*4]

		if span.xStart >= span.xEnd {
			clear(drow)
			continue
		}
		if span.xStart > 0 {
			clear(drow[:int(span.xStart)*4])
		}
		if int(span.xEnd) < w {
			clear(drow[int(span.xEnd)*4:])
		}

		sy := t.oyBase + float32(y)
		vFrac := float32(y) * t.invH

		leftLen := int(span.xFlat0 - span.xStart)
		if leftLen > 0 {
			t.renderBezelSegment(drow, int(span.xStart), pixels[span.leftOff:int(span.leftOff)+leftLen], sy, vFrac)
		}

		if span.xFlat1 > span.xFlat0 {
			t.renderFlatSegment(drow, y, int(span.xFlat0), int(span.xFlat1), sy, vFrac)
		}

		rightLen := int(span.xEnd - span.xFlat1)
		if rightLen > 0 {
			t.renderBezelSegment(drow, int(span.xFlat1), pixels[span.rightOff:int(span.rightOff)+rightLen], sy, vFrac)
		}
	}
}

func (t *liquidLensTask) renderBezelSegment(drow []byte, x0 int, seg []bezelPixel, sy, vFrac float32) {
	if len(seg) == 0 {
		return
	}
	d32 := unsafe.Slice((*uint32)(unsafe.Pointer(&drow[0])), len(drow)/4)
	if !t.hasBackdrop {
		for i := range seg {
			bp := &seg[i]
			x := x0 + i
			ar, ag, ab := studioAmbientBase(t.dark, float32(x)*t.invW, vFrac)
			cr := t.tintR + ar*t.invTA + bp.addR
			cg := t.tintG + ag*t.invTA + bp.addG
			cb := t.tintB + ab*t.invTA + bp.addB
			if (bp.flags & bezelFlagPartialCov) != 0 {
				cov := bp.cov
				d32[x] = uint32(clampByte(cr*cov)) | (uint32(clampByte(cg*cov)) << 8) | (uint32(clampByte(cb*cov)) << 16) | (uint32(bp.covA) << 24)
			} else {
				d32[x] = uint32(clampByte(cr)) | (uint32(clampByte(cg)) << 8) | (uint32(clampByte(cb)) << 16) | 0xFF000000
			}
		}
		return
	}

	bPix := t.bPix
	bStride := t.bStride
	bw, bh := t.bw, t.bh
	scaleX, scaleY := t.scaleX, t.scaleY
	oxBase := t.oxBase
	tintR, tintG, tintB := t.tintR, t.tintG, t.tintB
	vibScale := t.vibInv65536
	maxVib := t.maxVib
	hasChroma := t.hasChroma
	chromaHalf, chromaFull := t.chromaHalf, t.chromaFull
	pBase := unsafe.Pointer(&bPix[0])
	maxX256 := (bw - 1) << 8
	maxY256 := (bh - 1) << 8

	for i := range seg {
		bp := &seg[i]
		x := x0 + i
		sx := oxBase + float32(x)
		dx, dy := bp.dx, bp.dy
		var sr, sg, sb float32
		if hasChroma && (bp.flags&bezelFlagChromaBend) != 0 {
			sr = sampleBackdropChannelFast(pBase, bStride, bw, bh, maxX256, maxY256, (sx+dx)*scaleX, (sy+dy)*scaleY, 0)
			sg = sampleBackdropChannelFast(pBase, bStride, bw, bh, maxX256, maxY256, (sx+dx*chromaHalf)*scaleX, (sy+dy*chromaHalf)*scaleY, 1)
			sb = sampleBackdropChannelFast(pBase, bStride, bw, bh, maxX256, maxY256, (sx+dx*chromaFull)*scaleX, (sy+dy*chromaFull)*scaleY, 2)
		} else {
			sr, sg, sb = sampleBackdropBilinearFast(pBase, bStride, bw, bh, maxX256, maxY256, (sx+dx)*scaleX, (sy+dy)*scaleY)
		}
		cr := tintR + min(sr*vibScale, maxVib) + bp.addR
		cg := tintG + min(sg*vibScale, maxVib) + bp.addG
		cb := tintB + min(sb*vibScale, maxVib) + bp.addB

		if (bp.flags & bezelFlagPartialCov) != 0 {
			cov := bp.cov
			d32[x] = uint32(clampByte(cr*cov)) | (uint32(clampByte(cg*cov)) << 8) | (uint32(clampByte(cb*cov)) << 16) | (uint32(bp.covA) << 24)
		} else {
			d32[x] = uint32(clampByte(cr)) | (uint32(clampByte(cg)) << 8) | (uint32(clampByte(cb)) << 16) | 0xFF000000
		}
	}
}

func (t *liquidLensTask) renderFlatSegment(drow []byte, y, x0, x1 int, sy, vFrac float32) {
	if !t.hasBackdrop {
		for x := x0; x < x1; x++ {
			ar, ag, ab := studioAmbientBase(t.dark, float32(x)*t.invW, vFrac)
			off := x * 4
			drow[off] = clampByte(t.tintR + ar*t.invTA)
			drow[off+1] = clampByte(t.tintG + ag*t.invTA)
			drow[off+2] = clampByte(t.tintB + ab*t.invTA)
			drow[off+3] = 255
		}
		return
	}

	switch t.scaleMode {
	case interiorScaleUnit:
		by := min(max(t.originY+y, 0), t.bh-1)
		srow := t.bPix[by*t.bStride : by*t.bStride+t.bw*4]
		lutR := &t.tones.lut256[0]
		lutG := &t.tones.lut256[1]
		lutB := &t.tones.lut256[2]
		if t.originX+x0 >= 0 && t.originX+x1 <= t.bw {
			s32 := unsafe.Slice((*uint32)(unsafe.Pointer(&srow[0])), t.bw)
			d32 := unsafe.Slice((*uint32)(unsafe.Pointer(&drow[0])), len(drow)/4)
			pS := unsafe.Pointer(&s32[t.originX+x0])
			pD := unsafe.Pointer(&d32[x0])
			n := x1 - x0
			for i := 0; i < n; i++ {
				sp := *(*uint32)(unsafe.Add(pS, uintptr(i)*4))
				px := uint32(lutR[sp&0xFF]) |
					(uint32(lutG[(sp>>8)&0xFF]) << 8) |
					(uint32(lutB[(sp>>16)&0xFF]) << 16) |
					0xFF000000
				*(*uint32)(unsafe.Add(pD, uintptr(i)*4)) = px
			}
		} else {
			for x := x0; x < x1; x++ {
				bx := min(max(t.originX+x, 0), t.bw-1) * 4
				px := uint32(lutR[srow[bx]]) |
					(uint32(lutG[srow[bx+1]]) << 8) |
					(uint32(lutB[srow[bx+2]]) << 16) |
					0xFF000000
				binary.LittleEndian.PutUint32(drow[x*4:], px)
			}
		}

	case interiorScaleHalf:
		v := t.originY + y
		var by0, by1 int
		var wy0, wy1 uint32
		if v <= 0 {
			by0, by1, wy0, wy1 = 0, 0, 4, 0
		} else if v >= 2*t.bh-1 {
			by0, by1, wy0, wy1 = t.bh-1, t.bh-1, 4, 0
		} else {
			by0 = (v - 1) >> 1
			by1 = by0 + 1
			if (v & 1) != 0 {
				wy0, wy1 = 3, 1
			} else {
				wy0, wy1 = 1, 3
			}
		}
		r0 := t.bPix[by0*t.bStride : by0*t.bStride+t.bw*4]
		r1 := t.bPix[by1*t.bStride : by1*t.bStride+t.bw*4]
		lutR := &t.tones.lut16[0]
		lutG := &t.tones.lut16[1]
		lutB := &t.tones.lut16[2]
		maxU := 2*t.bw - 1

		// Fast unrolled pair loop carrying (vr0, vg0, vb0) = (vr1, vg1, vb1) across steps
		// so each half-res source column is loaded and vertically blended once instead of twice.
		x := x0
		if t.originX+x0 >= 1 && t.originX+x1-1 < maxU {
			if ((t.originX + x) & 1) == 0 {
				t.writeHalfScaleSingle(drow, r0, r1, lutR, lutG, lutB, wy0, wy1, maxU, x)
				x++
			}
			if x+1 < x1 {
				r0u := unsafe.Slice((*uint32)(unsafe.Pointer(&r0[0])), t.bw)
				r1u := unsafe.Slice((*uint32)(unsafe.Pointer(&r1[0])), t.bw)
				d32 := unsafe.Slice((*uint32)(unsafe.Pointer(&drow[0])), len(drow)/4)
				k := ((t.originX + x) - 1) >> 1
				pR0 := unsafe.Pointer(&r0u[0])
				pR1 := unsafe.Pointer(&r1u[0])
				pD := unsafe.Pointer(&d32[0])

				c0 := *(*uint32)(unsafe.Add(pR0, uintptr(k)*4))
				c1 := *(*uint32)(unsafe.Add(pR1, uintptr(k)*4))
				vr0 := (c0&0xFF)*wy0 + (c1&0xFF)*wy1
				vg0 := ((c0>>8)&0xFF)*wy0 + ((c1>>8)&0xFF)*wy1
				vb0 := ((c0>>16)&0xFF)*wy0 + ((c1>>16)&0xFF)*wy1

				for ; x+1 < x1; x += 2 {
					k++
					n0 := *(*uint32)(unsafe.Add(pR0, uintptr(k)*4))
					n1 := *(*uint32)(unsafe.Add(pR1, uintptr(k)*4))
					vr1 := (n0&0xFF)*wy0 + (n1&0xFF)*wy1
					vg1 := ((n0>>8)&0xFF)*wy0 + ((n1>>8)&0xFF)*wy1
					vb1 := ((n0>>16)&0xFF)*wy0 + ((n1>>16)&0xFF)*wy1

					srSum := vr0 + vr1
					sgSum := vg0 + vg1
					sbSum := vb0 + vb1

					px0 := uint64(lutR[srSum+(vr0<<1)]) | (uint64(lutG[sgSum+(vg0<<1)]) << 8) | (uint64(lutB[sbSum+(vb0<<1)]) << 16) | 0xFF000000
					px1 := uint64(lutR[srSum+(vr1<<1)]) | (uint64(lutG[sgSum+(vg1<<1)]) << 8) | (uint64(lutB[sbSum+(vb1<<1)]) << 16) | 0xFF000000
					*(*uint64)(unsafe.Add(pD, uintptr(x)*4)) = px0 | (px1 << 32)

					vr0, vg0, vb0 = vr1, vg1, vb1
				}
			}
		}
		for ; x < x1; x++ {
			t.writeHalfScaleSingle(drow, r0, r1, lutR, lutG, lutB, wy0, wy1, maxU, x)
		}

	default:
		syScaled := sy * t.scaleY
		for x := x0; x < x1; x++ {
			sx := t.oxBase + float32(x)
			br, bg, bb := sampleBackdropBilinear(t.bPix, t.bStride, t.bw, t.bh, sx*t.scaleX, syScaled)
			off := x * 4
			drow[off] = clampByte(t.tintR + min(br*t.vibrancy, 255)*t.invTA)
			drow[off+1] = clampByte(t.tintG + min(bg*t.vibrancy, 255)*t.invTA)
			drow[off+2] = clampByte(t.tintB + min(bb*t.vibrancy, 255)*t.invTA)
			drow[off+3] = 255
		}
	}
}

func (t *liquidLensTask) writeHalfScaleSingle(drow, r0, r1 []byte, lutR, lutG, lutB *[4081]uint8, wy0, wy1 uint32, maxU, x int) {
	u := t.originX + x
	var bx0, bx1 int
	var wx0, wx1 uint32
	if u <= 0 {
		bx0, bx1, wx0, wx1 = 0, 0, 4, 0
	} else if u >= maxU {
		bx0, bx1, wx0, wx1 = t.bw-1, t.bw-1, 4, 0
	} else {
		bx0 = (u - 1) >> 1
		bx1 = bx0 + 1
		if (u & 1) != 0 {
			wx0, wx1 = 3, 1
		} else {
			wx0, wx1 = 1, 3
		}
	}
	o0 := bx0 * 4
	o1 := bx1 * 4
	w00 := wx0 * wy0
	w10 := wx1 * wy0
	w01 := wx0 * wy1
	w11 := wx1 * wy1
	sr := uint32(r0[o0])*w00 + uint32(r0[o1])*w10 + uint32(r1[o0])*w01 + uint32(r1[o1])*w11
	sg := uint32(r0[o0+1])*w00 + uint32(r0[o1+1])*w10 + uint32(r1[o0+1])*w01 + uint32(r1[o1+1])*w11
	sb := uint32(r0[o0+2])*w00 + uint32(r0[o1+2])*w10 + uint32(r1[o0+2])*w01 + uint32(r1[o1+2])*w11
	px := uint32(lutR[sr]) | (uint32(lutG[sg]) << 8) | (uint32(lutB[sb]) << 16) | 0xFF000000
	binary.LittleEndian.PutUint32(drow[x*4:], px)
}

func prepareLiquidLensTask(task *liquidLensTask, dst, backdrop *image.RGBA, fullSize, origin, size image.Point, p LiquidLensParams) *image.RGBA {
	w, h := size.X, size.Y
	if w < 1 || h < 1 {
		return nil
	}
	if dst == nil || dst.Bounds().Min.X != 0 || dst.Bounds().Min.Y != 0 || dst.Bounds().Dx() != w || dst.Bounds().Dy() != h {
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
	}

	plan := getCompiledLensPlan(w, h, p)

	hasBackdrop := backdrop != nil && !backdrop.Bounds().Empty()
	var bw, bh, bStride int
	var bPix []byte
	var scaleX, scaleY float32
	scaleMode := interiorScaleGeneric
	if hasBackdrop {
		bb := backdrop.Bounds()
		bw, bh = bb.Dx(), bb.Dy()
		bStride = backdrop.Stride
		bPix = backdrop.Pix[backdrop.PixOffset(bb.Min.X, bb.Min.Y):]
		fw, fh := fullSize.X, fullSize.Y
		if fw < 1 {
			fw = bw
		}
		if fh < 1 {
			fh = bh
		}
		scaleX = float32(bw) / float32(fw)
		scaleY = float32(bh) / float32(fh)
		if bw == fw && bh == fh {
			scaleMode = interiorScaleUnit
		} else if bw*2 == fw && bh*2 == fh {
			scaleMode = interiorScaleHalf
		}
	}

	var tones *cachedToneTables
	if plan.hasFlatInterior && hasBackdrop && (scaleMode == interiorScaleUnit || scaleMode == interiorScaleHalf) {
		tones = getCachedToneTables(p.Tint, p.Dark)
	}

	ta := float32(p.Tint.A) / 255.0
	invTA := 1.0 - ta
	vibrancy := float32(1.0)
	if p.Dark {
		vibrancy = 1.22
	}

	task.plan = plan
	task.dpix = dst.Pix
	task.dstride = dst.Stride
	task.hasBackdrop = hasBackdrop
	task.bPix = bPix
	task.bStride = bStride
	task.bw = bw
	task.bh = bh
	task.scaleX = scaleX
	task.scaleY = scaleY
	task.originX = origin.X
	task.originY = origin.Y
	task.oxBase = float32(origin.X) + 0.5
	task.oyBase = float32(origin.Y) + 0.5
	task.tintR = float32(p.Tint.R) * ta
	task.tintG = float32(p.Tint.G) * ta
	task.tintB = float32(p.Tint.B) * ta
	task.invTA = invTA
	task.vibrancy = vibrancy
	task.vibInv65536 = vibrancy * (1.0 / 65536.0) * invTA
	task.maxVib = 255.0 * invTA
	task.invW = float32(1.0) / float2Max1(w-1)
	task.invH = float32(1.0) / float2Max1(h-1)
	task.dark = p.Dark
	task.hasChroma = p.Chroma > 1e-4
	task.chromaHalf = 1.0 + p.Chroma*0.5
	task.chromaFull = 1.0 + p.Chroma
	task.scaleMode = scaleMode
	task.tones = tones
	return dst
}

// RenderLiquidLens renders a physically-inspired Snell's Law refractive Liquid Glass surface
// into dst (reusing dst when dimensions match) by sampling backdrop at screen-space origin.
// Output pixels are premultiplied RGBA with 1px anti-aliased rounded-rect coverage.
func RenderLiquidLens(dst, backdrop *image.RGBA, fullSize, origin, size image.Point, p LiquidLensParams) *image.RGBA {
	w, h := size.X, size.Y
	if w < 1 || h < 1 {
		return nil
	}
	if w*h >= 12000 && h >= 32 {
		pool := getRowPool()
		if pool.workers > 1 && pool.mu.TryLock() {
			tileH := 32
			if h < 128 {
				tileH = 12
			}
			helpers := min(pool.workers-1, max(1, h/tileH-1))
			if h < 128 {
				helpers = min(helpers, 3)
			}
			if helpers > 0 {
				dst = prepareLiquidLensTask(&pool.lens, dst, backdrop, fullSize, origin, size, p)
				pool.dispatch(rowTaskLiquidLens, h, tileH, helpers)
				pool.lens.dpix = nil
				pool.lens.bPix = nil
				pool.lens.plan = nil
				pool.lens.tones = nil
				pool.mu.Unlock()
				return dst
			}
			pool.mu.Unlock()
		}
	}

	var local liquidLensTask
	dst = prepareLiquidLensTask(&local, dst, backdrop, fullSize, origin, size, p)
	local.renderRows(0, h)
	return dst
}

func float2Max1(v int) float32 {
	if v < 1 {
		return 1
	}
	return float32(v)
}

func studioAmbientBase(dark bool, u, v float32) (r, g, b float32) {
	t := min(max(0.5*(u+v), 0), 1)
	if dark {
		return 18.0 - 8.0*t, 21.0 - 9.0*t, 30.0 - 12.0*t
	}
	return 250.0 - 14.0*t, 249.0 - 15.0*t, 246.0 - 19.0*t
}

func sampleBackdropChannel(pix []byte, stride, w, h int, fx, fy float32, ch int) float32 {
	maxX256 := (w - 1) << 8
	maxY256 := (h - 1) << 8
	fx256 := int((fx - 0.5) * 256.0)
	fy256 := int((fy - 0.5) * 256.0)

	var x0, x1, y0, y1 int
	var tx, ty uint32
	if fx256 <= 0 {
		x0, x1 = 0, 0
	} else if fx256 >= maxX256 {
		x0, x1 = w-1, w-1
	} else {
		x0 = fx256 >> 8
		x1 = x0 + 1
		tx = uint32(fx256 & 0xFF)
	}
	if fy256 <= 0 {
		y0, y1 = 0, 0
	} else if fy256 >= maxY256 {
		y0, y1 = h-1, h-1
	} else {
		y0 = fy256 >> 8
		y1 = y0 + 1
		ty = uint32(fy256 & 0xFF)
	}
	ix := 256 - tx
	iy := 256 - ty

	row0 := y0 * stride
	row1 := y1 * stride
	sum := uint32(pix[row0+x0*4+ch])*(ix*iy) +
		uint32(pix[row0+x1*4+ch])*(tx*iy) +
		uint32(pix[row1+x0*4+ch])*(ix*ty) +
		uint32(pix[row1+x1*4+ch])*(tx*ty)
	return float32(sum) * (1.0 / 65536.0)
}

func sampleBackdropChannelFast(pBase unsafe.Pointer, stride, w, h, maxX256, maxY256 int, fx, fy float32, ch uintptr) float32 {
	fx256 := int((fx - 0.5) * 256.0)
	fy256 := int((fy - 0.5) * 256.0)

	var x0, x1, y0, y1 int
	var tx, ty uint32
	if fx256 <= 0 {
		x0, x1 = 0, 0
	} else if fx256 >= maxX256 {
		x0, x1 = w-1, w-1
	} else {
		x0 = fx256 >> 8
		x1 = x0 + 1
		tx = uint32(fx256 & 0xFF)
	}
	if fy256 <= 0 {
		y0, y1 = 0, 0
	} else if fy256 >= maxY256 {
		y0, y1 = h-1, h-1
	} else {
		y0 = fy256 >> 8
		y1 = y0 + 1
		ty = uint32(fy256 & 0xFF)
	}
	ix := 256 - tx
	iy := 256 - ty

	row0 := uintptr(y0 * stride)
	row1 := uintptr(y1 * stride)
	ox0 := uintptr(x0*4) + ch
	ox1 := uintptr(x1*4) + ch
	sum := uint32(*(*byte)(unsafe.Add(pBase, row0+ox0)))*(ix*iy) +
		uint32(*(*byte)(unsafe.Add(pBase, row0+ox1)))*(tx*iy) +
		uint32(*(*byte)(unsafe.Add(pBase, row1+ox0)))*(ix*ty) +
		uint32(*(*byte)(unsafe.Add(pBase, row1+ox1)))*(tx*ty)
	return float32(sum)
}

func sampleBackdropBilinearFast(pBase unsafe.Pointer, stride, w, h, maxX256, maxY256 int, fx, fy float32) (r, g, b float32) {
	fx256 := int((fx - 0.5) * 256.0)
	fy256 := int((fy - 0.5) * 256.0)

	var x0, x1, y0, y1 int
	var tx, ty uint32
	if fx256 <= 0 {
		x0, x1 = 0, 0
	} else if fx256 >= maxX256 {
		x0, x1 = w-1, w-1
	} else {
		x0 = fx256 >> 8
		x1 = x0 + 1
		tx = uint32(fx256 & 0xFF)
	}
	if fy256 <= 0 {
		y0, y1 = 0, 0
	} else if fy256 >= maxY256 {
		y0, y1 = h-1, h-1
	} else {
		y0 = fy256 >> 8
		y1 = y0 + 1
		ty = uint32(fy256 & 0xFF)
	}
	ix := 256 - tx
	iy := 256 - ty

	row0 := uintptr(y0 * stride)
	row1 := uintptr(y1 * stride)
	p00 := *(*uint32)(unsafe.Add(pBase, row0+uintptr(x0*4)))
	p10 := *(*uint32)(unsafe.Add(pBase, row0+uintptr(x1*4)))
	p01 := *(*uint32)(unsafe.Add(pBase, row1+uintptr(x0*4)))
	p11 := *(*uint32)(unsafe.Add(pBase, row1+uintptr(x1*4)))

	w00 := uint64(ix * iy)
	w10 := uint64(tx * iy)
	w01 := uint64(ix * ty)
	w11 := uint64(tx * ty)

	// 64-bit SWAR: blend R (bits 0..23) and B (bits 32..55) in one multiply-add chain.
	rb := (uint64(p00&0xFF)|(uint64((p00>>16)&0xFF)<<32))*w00 +
		(uint64(p10&0xFF)|(uint64((p10>>16)&0xFF)<<32))*w10 +
		(uint64(p01&0xFF)|(uint64((p01>>16)&0xFF)<<32))*w01 +
		(uint64(p11&0xFF)|(uint64((p11>>16)&0xFF)<<32))*w11
	gSum := ((p00>>8)&0xFF)*uint32(w00) + ((p10>>8)&0xFF)*uint32(w10) + ((p01>>8)&0xFF)*uint32(w01) + ((p11>>8)&0xFF)*uint32(w11)
	return float32(uint32(rb)), float32(gSum), float32(uint32(rb >> 32))
}

func sampleBackdropBilinear(pix []byte, stride, w, h int, fx, fy float32) (r, g, b float32) {
	maxX256 := (w - 1) << 8
	maxY256 := (h - 1) << 8
	fx256 := int((fx - 0.5) * 256.0)
	fy256 := int((fy - 0.5) * 256.0)

	var x0, x1, y0, y1 int
	var tx, ty uint32
	if fx256 <= 0 {
		x0, x1 = 0, 0
	} else if fx256 >= maxX256 {
		x0, x1 = w-1, w-1
	} else {
		x0 = fx256 >> 8
		x1 = x0 + 1
		tx = uint32(fx256 & 0xFF)
	}
	if fy256 <= 0 {
		y0, y1 = 0, 0
	} else if fy256 >= maxY256 {
		y0, y1 = h-1, h-1
	} else {
		y0 = fy256 >> 8
		y1 = y0 + 1
		ty = uint32(fy256 & 0xFF)
	}
	ix := 256 - tx
	iy := 256 - ty

	row0 := y0 * stride
	row1 := y1 * stride
	p00 := binary.LittleEndian.Uint32(pix[row0+x0*4:])
	p10 := binary.LittleEndian.Uint32(pix[row0+x1*4:])
	p01 := binary.LittleEndian.Uint32(pix[row1+x0*4:])
	p11 := binary.LittleEndian.Uint32(pix[row1+x1*4:])

	w00 := ix * iy
	w10 := tx * iy
	w01 := ix * ty
	w11 := tx * ty

	const inv65536 = float32(1.0 / 65536.0)
	r = float32((p00&0xFF)*w00+(p10&0xFF)*w10+(p01&0xFF)*w01+(p11&0xFF)*w11) * inv65536
	g = float32(((p00>>8)&0xFF)*w00+((p10>>8)&0xFF)*w10+((p01>>8)&0xFF)*w01+((p11>>8)&0xFF)*w11) * inv65536
	b = float32(((p00>>16)&0xFF)*w00+((p10>>16)&0xFF)*w10+((p01>>16)&0xFF)*w01+((p11>>16)&0xFF)*w11) * inv65536
	return r, g, b
}

func clampByte(v float32) uint8 {
	return uint8(min(max(v, 0), 255) + 0.5)
}

const liquidLensCacheSlots = 48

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

// LiquidLensCache is a thread-safe, bounded 48-slot LRU cache of rendered Liquid Glass lenses.
// Size-affinity eviction reuses matching *image.RGBA buffers across double-buffered orbit frames
// (0 B/op, 0 allocs/op on both idle hits and interactive orbit frames).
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
	freeIdx := -1
	sameSizeIdx := -1
	sameSizeOldest := ^uint64(0)
	sameSizeCount := 0
	anyStaleIdx := -1
	anyStaleOldest := ^uint64(0)
	globalIdx := 0
	globalOldest := ^uint64(0)

	for i := range c.slots {
		s := &c.slots[i]
		if !s.valid {
			if freeIdx < 0 {
				freeIdx = i
			}
			continue
		}
		if s.key == key {
			s.stamp = c.clock
			return s.img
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

	slot := &c.slots[evictIdx]
	slot.img = RenderLiquidLens(slot.img, backdrop, fullSize, origin, size, p)
	slot.key = key
	slot.stamp = c.clock
	slot.valid = true
	return slot.img
}
