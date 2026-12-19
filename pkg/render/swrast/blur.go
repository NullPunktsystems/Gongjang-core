package swrast

import (
	"image"
	"sync"
	"unsafe"
)

// BlurredBackdropImage downsamples src (1/4 res) and runs a creamy 3-pass Kawase blur
// (radius offsets 1, 2, 3) suitable for compositing real frosted Liquid Glass behind floating overlays.
func BlurredBackdropImage(src *image.RGBA) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return nil
	}
	b := src.Bounds()
	dw := max(1, (b.Dx()+3)/4)
	dh := max(1, (b.Dy()+3)/4)
	bufA := image.NewRGBA(image.Rect(0, 0, dw, dh))
	bufB := image.NewRGBA(image.Rect(0, 0, dw, dh))
	return computeBlurredBackdrop(src, bufA, bufB)
}

// LightFrostedBackdropImage downsamples src (1/2 res) and runs a gentle 1-pass Kawase frost
// keeping 3D grid lines and wing colors recognizable through Regular frosted glass sheets.
func LightFrostedBackdropImage(src *image.RGBA) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return nil
	}
	b := src.Bounds()
	dw := max(1, (b.Dx()+1)/2)
	dh := max(1, (b.Dy()+1)/2)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	lightFrostedFused(src, dst, 0, 0, dw, dh)
	return dst
}

// LightFrostedBackdropImageForRects computes the exact same 1/2-res 1-pass Kawase frosted backdrop
// as LightFrostedBackdropImage, but only blurs the padded regions covered by rects (screen-space)
// when their combined area is < 45% of src.Bounds(). Outside rects, pixels are left untouched.
func LightFrostedBackdropImageForRects(src *image.RGBA, rects []image.Rectangle) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return nil
	}
	b := src.Bounds()
	dw := max(1, (b.Dx()+1)/2)
	dh := max(1, (b.Dy()+1)/2)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	computeLightFrostedForRects(src, dst, rects)
	return dst
}

// BackdropBlurCache caches the blurred backdrop keyed by sceneVersion and source bounds,
// guaranteeing 0 ms CPU cost and 0 allocations on idle frames.
type BackdropBlurCache struct {
	mu             sync.Mutex
	lastVersion    uint64
	lastBounds     image.Rectangle
	cached         *image.RGBA
	scratch        *image.RGBA
	lightVersion   uint64
	lightBounds    image.Rectangle
	lightFull      bool
	lightRectCount int
	lightRects     [16]image.Rectangle
	lightCached    *image.RGBA
}

// GetLightFrosted returns a cached 1/2-res gently frosted backdrop when sceneVersion (non-zero)
// and src.Bounds() match the previous call (0 allocs / 0 ms on idle hit).
func (c *BackdropBlurCache) GetLightFrosted(src *image.RGBA, sceneVersion uint64) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return nil
	}
	if c == nil {
		return LightFrostedBackdropImage(src)
	}
	b := src.Bounds()
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.lightCached != nil && c.lightFull && sceneVersion != 0 && c.lightVersion == sceneVersion && c.lightBounds == b {
		return c.lightCached
	}
	dw := max(1, (b.Dx()+1)/2)
	dh := max(1, (b.Dy()+1)/2)
	if c.lightCached == nil || c.lightCached.Bounds().Dx() != dw || c.lightCached.Bounds().Dy() != dh {
		c.lightCached = image.NewRGBA(image.Rect(0, 0, dw, dh))
	}
	lightFrostedFused(src, c.lightCached, 0, 0, dw, dh)
	c.lightVersion = sceneVersion
	c.lightBounds = b
	c.lightFull = true
	c.lightRectCount = 0
	return c.lightCached
}

// GetLightFrostedForRects returns a cached 1/2-res frosted backdrop where only the padded screen-space
// rects of active frosted sheets are blurred when total sheet coverage is < 45% of the viewport.
// Pixels inside every rect are bit-for-bit identical to GetLightFrosted.
func (c *BackdropBlurCache) GetLightFrostedForRects(src *image.RGBA, sceneVersion uint64, rects []image.Rectangle) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return nil
	}
	if len(rects) == 0 {
		return c.GetLightFrosted(src, sceneVersion)
	}
	if c == nil {
		return LightFrostedBackdropImageForRects(src, rects)
	}
	b := src.Bounds()
	dw := max(1, (b.Dx()+1)/2)
	dh := max(1, (b.Dy()+1)/2)

	var clamped [16]image.Rectangle
	n, totalArea, forceFull := normalizeFrostedHalfRects(b, dw, dh, rects, &clamped)

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.lightCached != nil && sceneVersion != 0 && c.lightVersion == sceneVersion && c.lightBounds == b {
		if c.lightFull {
			return c.lightCached
		}
		if !forceFull && rectsCoveredBy(clamped[:n], c.lightRects[:c.lightRectCount]) {
			return c.lightCached
		}
	}
	if c.lightCached == nil || c.lightCached.Bounds().Dx() != dw || c.lightCached.Bounds().Dy() != dh {
		c.lightCached = image.NewRGBA(image.Rect(0, 0, dw, dh))
	}
	if forceFull {
		lightFrostedFused(src, c.lightCached, 0, 0, dw, dh)
		c.lightFull = true
		c.lightRectCount = 0
	} else {
		runLightFrostedHalfRects(src, c.lightCached, clamped[:n], totalArea)
		c.lightFull = false
		c.lightRectCount = n
		for i := 0; i < n; i++ {
			c.lightRects[i] = clamped[i]
		}
	}
	c.lightVersion = sceneVersion
	c.lightBounds = b
	return c.lightCached
}

// Get returns a cached blurred backdrop when sceneVersion (non-zero) and src.Bounds() match
// the previous call, or computes and caches a fresh 1/4-res blurred backdrop otherwise.
func (c *BackdropBlurCache) Get(src *image.RGBA, sceneVersion uint64) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return nil
	}
	if c == nil {
		return BlurredBackdropImage(src)
	}
	b := src.Bounds()
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.cached != nil && sceneVersion != 0 && c.lastVersion == sceneVersion && c.lastBounds == b {
		return c.cached
	}
	dw := max(1, (b.Dx()+3)/4)
	dh := max(1, (b.Dy()+3)/4)
	if c.cached == nil || c.cached.Bounds().Dx() != dw || c.cached.Bounds().Dy() != dh {
		c.cached = image.NewRGBA(image.Rect(0, 0, dw, dh))
		c.scratch = image.NewRGBA(image.Rect(0, 0, dw, dh))
	}
	c.cached = computeBlurredBackdrop(src, c.scratch, c.cached)
	c.lastVersion = sceneVersion
	c.lastBounds = b
	return c.cached
}

func computeBlurredBackdrop(src, scratch, dst *image.RGBA) *image.RGBA {
	downsampleQuarter(src, scratch)
	kawasePass(scratch, dst, 1)
	kawasePass(dst, scratch, 2)
	kawasePass(scratch, dst, 3)
	return dst
}

// normalizeFrostedHalfRects converts screen-space rects to padded half-res rects,
// merges any overlapping rects so the result is strictly disjoint (preventing
// concurrent worker writes to overlapping dst.Pix bytes), and reports whether
// full-frame blur should be used (>= 45% coverage or > len(out) disjoint rects).
func normalizeFrostedHalfRects(sb image.Rectangle, dw, dh int, rects []image.Rectangle, out *[16]image.Rectangle) (n int, totalArea int, forceFull bool) {
	if len(rects) == 0 || dw <= 0 || dh <= 0 {
		return 0, 0, true
	}
	// Pad each half-res rect by 14 half-res px (28 screen px) so Snell bezel refraction
	// (max ~18 px inward bend + bilinear filter) always samples valid blurred neighbors.
	const padHalf = 14
	for _, r := range rects {
		if r.Empty() {
			continue
		}
		x0 := max(0, (r.Min.X-sb.Min.X)/2-padHalf)
		y0 := max(0, (r.Min.Y-sb.Min.Y)/2-padHalf)
		x1 := min(dw, (r.Max.X-sb.Min.X+1)/2+padHalf)
		y1 := min(dh, (r.Max.Y-sb.Min.Y+1)/2+padHalf)
		if x0 >= x1 || y0 >= y1 {
			continue
		}
		cr := image.Rect(x0, y0, x1, y1)
		// Merge with any existing overlapping rect(s) to preserve strict disjointness.
		merged := true
		for merged {
			merged = false
			for i := 0; i < n; i++ {
				if cr.Overlaps(out[i]) {
					cr = cr.Union(out[i])
					out[i] = out[n-1]
					n--
					merged = true
					break
				}
			}
		}
		if n >= len(out) {
			return 0, 0, true
		}
		out[n] = cr
		n++
	}
	if n == 0 {
		return 0, 0, true
	}
	for i := 0; i < n; i++ {
		totalArea += out[i].Dx() * out[i].Dy()
	}
	if totalArea*100 >= dw*dh*45 {
		return 0, 0, true
	}
	return n, totalArea, false
}

func rectsCoveredBy(want, have []image.Rectangle) bool {
	if len(have) == 0 {
		return false
	}
	for _, wr := range want {
		covered := false
		for _, hr := range have {
			if wr.In(hr) {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

func computeLightFrostedForRects(src, dst *image.RGBA, rects []image.Rectangle) (usedFull bool) {
	sb := src.Bounds()
	db := dst.Bounds()
	dw, dh := db.Dx(), db.Dy()
	var clamped [16]image.Rectangle
	n, totalArea, forceFull := normalizeFrostedHalfRects(sb, dw, dh, rects, &clamped)
	if forceFull {
		lightFrostedFused(src, dst, 0, 0, dw, dh)
		return true
	}
	runLightFrostedHalfRects(src, dst, clamped[:n], totalArea)
	return false
}

func runLightFrostedHalfRects(src, dst *image.RGBA, clamped []image.Rectangle, totalArea int) {
	sb := src.Bounds()
	db := dst.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := db.Dx(), db.Dy()
	spix := src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y):]
	dpix := dst.Pix[dst.PixOffset(db.Min.X, db.Min.Y):]

	// Dispatch all strictly-disjoint HUD sheet rects in ONE worker-pool pass (zero extra barriers).
	if totalArea >= 8192 {
		pool := getRowPool()
		if pool.workers > 1 && pool.mu.TryLock() {
			totalRows := 0
			for _, r := range clamped {
				totalRows += r.Dy()
			}
			// Choose tileH so all rects always fit within len(pool.blurRects) without truncation.
			maxTiles := len(pool.blurRects)
			tileH := 48
			if len(clamped) < maxTiles {
				if needed := (totalRows + (maxTiles - len(clamped)) - 1) / (maxTiles - len(clamped)); needed > tileH {
					tileH = needed
				}
			}
			numTiles := 0
			overflow := false
			for _, r := range clamped {
				for y := r.Min.Y; y < r.Max.Y; y += tileH {
					if numTiles >= maxTiles {
						overflow = true
						break
					}
					y1 := min(y+tileH, r.Max.Y)
					pool.blurRects[numTiles] = blurRectTile{
						rx0: int32(r.Min.X),
						rx1: int32(r.Max.X),
						y0:  int32(y),
						y1:  int32(y1),
					}
					numTiles++
				}
				if overflow {
					break
				}
			}
			if !overflow && numTiles > 1 {
				pool.srcPix = spix
				pool.srcStride = src.Stride
				pool.srcW = sw
				pool.srcH = sh
				pool.dstPix = dpix
				pool.dstStride = dst.Stride
				pool.dstW = dw
				pool.dstH = dh
				pool.dispatchBlurRectTiles(numTiles, min(pool.workers-1, numTiles-1))
				pool.srcPix = nil
				pool.dstPix = nil
				pool.mu.Unlock()
				return
			}
			pool.mu.Unlock()
		}
	}

	for _, r := range clamped {
		lightFrostedFused(src, dst, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y)
	}
}

// lightFrostedFused runs 2x2 downsample + 1-pass Kawase (offset=1) in a single pass
// using a per-worker 3-row L1 ring buffer, eliminating the full-frame scratch write/readback.
func lightFrostedFused(src, dst *image.RGBA, rx0, ry0, rx1, ry1 int) {
	sb := src.Bounds()
	db := dst.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := db.Dx(), db.Dy()
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	rx0 = max(0, min(rx0, dw))
	rx1 = max(rx0, min(rx1, dw))
	ry0 = max(0, min(ry0, dh))
	ry1 = max(ry0, min(ry1, dh))
	if rx0 >= rx1 || ry0 >= ry1 {
		return
	}
	spix := src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y):]
	dpix := dst.Pix[dst.PixOffset(db.Min.X, db.Min.Y):]

	rows := ry1 - ry0
	pixels := (rx1 - rx0) * rows
	if pixels >= 8192 && rows >= 32 {
		pool := getRowPool()
		if pool.workers > 1 && pool.mu.TryLock() {
			tileH := 24
			if rows < 128 {
				tileH = 16
			}
			helpers := min(pool.workers-1, max(1, rows/tileH-1))
			if helpers > 0 {
				pool.srcPix = spix
				pool.srcStride = src.Stride
				pool.srcW = sw
				pool.srcH = sh
				pool.dstPix = dpix
				pool.dstStride = dst.Stride
				pool.dstW = dw
				pool.dstH = dh
				pool.rx0 = rx0
				pool.rx1 = rx1
				pool.dispatchOffset(rowTaskLightFrostedFused, ry0, rows, tileH, helpers)
				pool.srcPix = nil
				pool.dstPix = nil
				pool.mu.Unlock()
				return
			}
			pool.mu.Unlock()
		}
	}

	var stackRing [3 * 2048]uint32
	var ring []uint32
	if dw <= 2048 {
		ring = stackRing[:dw*3]
	} else {
		ring = make([]uint32, dw*3)
	}
	lightFrostedFusedRows(spix, src.Stride, sw, sh, dpix, dst.Stride, dw, dh, rx0, rx1, ry0, ry1, ring)
}

func downsampleHalfRowRangeU32(spix []byte, sstride, sw, sh int, out []uint32, dy, x0, x1 int) {
	sy0 := dy * 2
	fullPairs := min(x1, sw/2)
	if sy0+1 < sh && x0 < fullPairs {
		r0 := spix[sy0*sstride : sy0*sstride+sw*4]
		r1 := spix[(sy0+1)*sstride : (sy0+1)*sstride+sw*4]
		p0Base := unsafe.Pointer(&r0[0])
		p1Base := unsafe.Pointer(&r1[0])
		outBase := unsafe.Pointer(&out[0])
		dx := x0
		if hasAVX2 && fullPairs-dx >= 4 {
			n4 := (fullPairs - dx) >> 2
			downsampleHalfRowAVX2(
				unsafe.Add(p0Base, uintptr(dx)*8),
				unsafe.Add(p1Base, uintptr(dx)*8),
				unsafe.Add(outBase, uintptr(dx)*4),
				n4,
			)
			dx += n4 << 2
		}
		for ; dx < fullPairs; dx++ {
			off := uintptr(dx) * 8
			q0 := *(*uint64)(unsafe.Add(p0Base, off))
			q1 := *(*uint64)(unsafe.Add(p1Base, off))
			// 64-bit SWAR: load two horizontal RGBA pixels per row in one 64-bit load.
			rb64 := (q0 & 0x00FF00FF00FF00FF) + (q1 & 0x00FF00FF00FF00FF)
			rb := (((uint32(rb64) + uint32(rb64>>32)) + 0x00020002) >> 2) & 0x00FF00FF
			g64 := ((q0 >> 8) & 0x000000FF000000FF) + ((q1 >> 8) & 0x000000FF000000FF)
			g := (((uint32(g64) + uint32(g64>>32)) + 2) >> 2) << 8
			*(*uint32)(unsafe.Add(outBase, uintptr(dx)*4)) = rb | g | 0xFF000000
		}
		for dx := fullPairs; dx < x1; dx++ {
			out[dx] = downsampleBlockScalarU32(spix, sstride, sw, sh, dx*2, sy0, 2)
		}
		return
	}
	for dx := x0; dx < x1; dx++ {
		out[dx] = downsampleBlockScalarU32(spix, sstride, sw, sh, dx*2, sy0, 2)
	}
}

func lightFrostedFusedRows(spix []byte, sstride, sw, sh int, dpix []byte, dstride, dw, dh, rx0, rx1, y0, y1 int, ring []uint32) {
	if rx0 >= rx1 || y0 >= y1 {
		return
	}
	xm0 := max(0, rx0-1)
	xm1 := min(dw, rx1+1)

	slot0 := ring[0:dw]
	slot1 := ring[dw : dw*2]
	slot2 := ring[dw*2 : dw*3]
	slots := [3][]uint32{slot0, slot1, slot2}

	ym0 := max(0, y0-1)
	downsampleHalfRowRangeU32(spix, sstride, sw, sh, slots[0], ym0, xm0, xm1)
	if ym0 == y0 {
		copy(slots[1][xm0:xm1], slots[0][xm0:xm1])
	} else {
		downsampleHalfRowRangeU32(spix, sstride, sw, sh, slots[1], y0, xm0, xm1)
	}

	maxX := dw - 1
	inner0 := max(rx0, 1)
	inner1 := min(rx1, dw-1)
	slotIdx := 0

	for y := y0; y < y1; y++ {
		rM := slots[slotIdx]
		rC := slots[(slotIdx+1)%3]
		var rP []uint32
		if y+1 < dh {
			rP = slots[(slotIdx+2)%3]
			downsampleHalfRowRangeU32(spix, sstride, sw, sh, rP, y+1, xm0, xm1)
		} else {
			rP = rC
		}

		drow := dpix[y*dstride : y*dstride+dw*4]
		d32 := unsafe.Slice((*uint32)(unsafe.Pointer(&drow[0])), dw)

		if rx0 == 0 && rx1 > 0 {
			d32[0] = kawaseSampleClampedU32(rC, rM, rP, 0, maxX, 1)
		}
		if inner0 < inner1 {
			pC := unsafe.Pointer(&rC[0])
			pM := unsafe.Pointer(&rM[0])
			pP := unsafe.Pointer(&rP[0])
			pD := unsafe.Pointer(&d32[0])
			const maskRB = uint64(0x00FF00FF00FF00FF)
			const maskG = uint64(0x000000FF000000FF)
			x := inner0
			if hasAVX2 && inner1-x >= 8 {
				n8 := (inner1 - x) >> 3
				off0 := uintptr(x) * 4
				kawaseRowAVX2(
					unsafe.Add(pC, off0),
					unsafe.Add(pM, off0),
					unsafe.Add(pP, off0),
					unsafe.Add(pD, off0),
					n8,
				)
				x += n8 << 3
			}
			for ; x+1 < inner1; x += 2 {
				off := uintptr(x) * 4
				c := *(*uint64)(unsafe.Add(pC, off))
				mm := *(*uint64)(unsafe.Add(pM, off-4))
				mp := *(*uint64)(unsafe.Add(pM, off+4))
				pm := *(*uint64)(unsafe.Add(pP, off-4))
				pp := *(*uint64)(unsafe.Add(pP, off+4))

				rb := (c&maskRB)*2 + (mm & maskRB) + (mp & maskRB) + (pm & maskRB) + (pp & maskRB)
				g := ((c>>8)&maskG)*2 + ((mm>>8) & maskG) + ((mp>>8) & maskG) + ((pm>>8) & maskG) + ((pp>>8) & maskG)

				r0 := (((uint32(rb) & 0xFFFF) + 3) * 43691) >> 18
				b0 := (((uint32(rb) >> 16) + 3) * 43691) >> 18
				g0 := ((uint32(g) + 3) * 43691) >> 18
				rbHi := uint32(rb >> 32)
				r1 := (((rbHi & 0xFFFF) + 3) * 43691) >> 18
				b1 := (((rbHi >> 16) + 3) * 43691) >> 18
				g1 := ((uint32(g>>32) + 3) * 43691) >> 18

				px0 := uint64(r0 | (g0 << 8) | (b0 << 16) | 0xFF000000)
				px1 := uint64(r1 | (g1 << 8) | (b1 << 16) | 0xFF000000)
				*(*uint64)(unsafe.Add(pD, off)) = px0 | (px1 << 32)
			}
			for ; x < inner1; x++ {
				off := uintptr(x) * 4
				c := *(*uint32)(unsafe.Add(pC, off))
				mm := *(*uint32)(unsafe.Add(pM, off-4))
				mp := *(*uint32)(unsafe.Add(pM, off+4))
				pm := *(*uint32)(unsafe.Add(pP, off-4))
				pp := *(*uint32)(unsafe.Add(pP, off+4))

				rb := (c&0x00FF00FF)*2 + (mm & 0x00FF00FF) + (mp & 0x00FF00FF) + (pm & 0x00FF00FF) + (pp & 0x00FF00FF)
				rOut := (((rb & 0xFFFF) + 3) * 43691) >> 18
				bOut := (((rb >> 16) + 3) * 43691) >> 18
				gSum := ((c>>8)&0xFF)*2 + ((mm>>8) & 0xFF) + ((mp>>8) & 0xFF) + ((pm>>8) & 0xFF) + ((pp>>8) & 0xFF)
				gOut := ((gSum + 3) * 43691) >> 18
				*(*uint32)(unsafe.Add(pD, off)) = rOut | (gOut << 8) | (bOut << 16) | 0xFF000000
			}
		}
		if rx1 == dw && dw-1 >= max(rx0, inner1) {
			d32[dw-1] = kawaseSampleClampedU32(rC, rM, rP, dw-1, maxX, 1)
		}
		slotIdx++
		if slotIdx == 3 {
			slotIdx = 0
		}
	}
}

func dispatchBlurRows(kind rowTaskKind, spix []byte, sstride, sw, sh int, dpix []byte, dstride, dw, dh, offset, minPixels int) {
	if dw*dh >= minPixels && dh >= 32 {
		pool := getRowPool()
		if pool.workers > 1 && pool.mu.TryLock() {
			tileH := 16
			if dh >= 256 {
				tileH = 24
			}
			helpers := min(pool.workers-1, max(1, dh/tileH-1))
			if helpers > 0 {
				pool.srcPix = spix
				pool.srcStride = sstride
				pool.srcW = sw
				pool.srcH = sh
				pool.dstPix = dpix
				pool.dstStride = dstride
				pool.dstW = dw
				pool.dstH = dh
				pool.offset = offset
				pool.dispatch(kind, dh, tileH, helpers)
				pool.srcPix = nil
				pool.dstPix = nil
				pool.mu.Unlock()
				return
			}
			pool.mu.Unlock()
		}
	}
	switch kind {
	case rowTaskDownsampleHalf:
		downsampleHalfRows(spix, sstride, sw, sh, dpix, dstride, dw, 0, dh)
	case rowTaskDownsampleQuarter:
		downsampleQuarterRows(spix, sstride, sw, sh, dpix, dstride, dw, 0, dh)
	case rowTaskKawase:
		kawasePassRows(spix, sstride, dpix, dstride, sw, sh, offset, 0, dh)
	}
}

func downsampleHalf(src, dst *image.RGBA) {
	sb := src.Bounds()
	db := dst.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := db.Dx(), db.Dy()
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	spix := src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y):]
	dpix := dst.Pix[dst.PixOffset(db.Min.X, db.Min.Y):]
	dispatchBlurRows(rowTaskDownsampleHalf, spix, src.Stride, sw, sh, dpix, dst.Stride, dw, dh, 0, 8192)
}

func downsampleHalfRows(spix []byte, sstride, sw, sh int, dpix []byte, dstride, dw, y0, y1 int) {
	for dy := y0; dy < y1; dy++ {
		drow := dpix[dy*dstride : dy*dstride+dw*4]
		d32 := unsafe.Slice((*uint32)(unsafe.Pointer(&drow[0])), dw)
		downsampleHalfRowRangeU32(spix, sstride, sw, sh, d32, dy, 0, dw)
	}
}

func downsampleQuarter(src, dst *image.RGBA) {
	sb := src.Bounds()
	db := dst.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := db.Dx(), db.Dy()
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	spix := src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y):]
	dpix := dst.Pix[dst.PixOffset(db.Min.X, db.Min.Y):]
	dispatchBlurRows(rowTaskDownsampleQuarter, spix, src.Stride, sw, sh, dpix, dst.Stride, dw, dh, 0, 4096)
}

func downsampleQuarterRows(spix []byte, sstride, sw, sh int, dpix []byte, dstride, dw, y0, y1 int) {
	fullQuads := min(dw, sw/4)
	for dy := y0; dy < y1; dy++ {
		sy0 := dy * 4
		drow := dpix[dy*dstride : dy*dstride+dw*4]
		d32 := unsafe.Slice((*uint32)(unsafe.Pointer(&drow[0])), dw)
		if sy0+3 < sh && fullQuads > 0 {
			p0 := unsafe.Pointer(&spix[sy0*sstride])
			p1 := unsafe.Pointer(&spix[(sy0+1)*sstride])
			p2 := unsafe.Pointer(&spix[(sy0+2)*sstride])
			p3 := unsafe.Pointer(&spix[(sy0+3)*sstride])
			pD := unsafe.Pointer(&d32[0])
			dx := 0
			if hasAVX2 && fullQuads >= 2 {
				n2 := fullQuads >> 1
				downsampleQuarterRowAVX2(p0, p1, p2, p3, pD, n2)
				dx = n2 << 1
			}
			for ; dx < fullQuads; dx++ {
				off := uintptr(dx) * 16
				// 64-bit SWAR: 8 loads instead of 16 loads per 4x4 block.
				a0 := *(*uint64)(unsafe.Add(p0, off))
				a1 := *(*uint64)(unsafe.Add(p0, off+8))
				b0 := *(*uint64)(unsafe.Add(p1, off))
				b1 := *(*uint64)(unsafe.Add(p1, off+8))
				c0 := *(*uint64)(unsafe.Add(p2, off))
				c1 := *(*uint64)(unsafe.Add(p2, off+8))
				e0 := *(*uint64)(unsafe.Add(p3, off))
				e1 := *(*uint64)(unsafe.Add(p3, off+8))

				const maskRB = 0x00FF00FF00FF00FF
				const maskG = 0x000000FF000000FF
				rb64 := (a0 & maskRB) + (a1 & maskRB) + (b0 & maskRB) + (b1 & maskRB) +
					(c0 & maskRB) + (c1 & maskRB) + (e0 & maskRB) + (e1 & maskRB)
				rbOut := (((uint32(rb64) + uint32(rb64>>32)) + 0x00080008) >> 4) & 0x00FF00FF

				g64 := ((a0 >> 8) & maskG) + ((a1 >> 8) & maskG) + ((b0 >> 8) & maskG) + ((b1 >> 8) & maskG) +
					((c0 >> 8) & maskG) + ((c1 >> 8) & maskG) + ((e0 >> 8) & maskG) + ((e1 >> 8) & maskG)
				gOut := (((uint32(g64) + uint32(g64>>32)) + 8) >> 4) << 8

				*(*uint32)(unsafe.Add(pD, uintptr(dx)*4)) = rbOut | gOut | 0xFF000000
			}
			for dx := fullQuads; dx < dw; dx++ {
				d32[dx] = downsampleBlockScalarU32(spix, sstride, sw, sh, dx*4, sy0, 4)
			}
		} else {
			for dx := 0; dx < dw; dx++ {
				d32[dx] = downsampleBlockScalarU32(spix, sstride, sw, sh, dx*4, sy0, 4)
			}
		}
	}
}

func downsampleBlockScalarU32(spix []byte, sstride, sw, sh, sx0, sy0, step int) uint32 {
	sx1 := min(sx0+step, sw)
	sy1 := min(sy0+step, sh)
	var sr, sg, sbSum, count uint32
	for sy := sy0; sy < sy1; sy++ {
		rowOff := sy * sstride
		for sx := sx0; sx < sx1; sx++ {
			off := rowOff + sx*4
			sr += uint32(spix[off])
			sg += uint32(spix[off+1])
			sbSum += uint32(spix[off+2])
			count++
		}
	}
	if count == 0 {
		count = 1
	}
	r := (sr + count/2) / count
	g := (sg + count/2) / count
	b := (sbSum + count/2) / count
	return r | (g << 8) | (b << 16) | 0xFF000000
}

func kawasePass(src, dst *image.RGBA, offset int) {
	sb := src.Bounds()
	db := dst.Bounds()
	w, h := sb.Dx(), sb.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	spix := src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y):]
	dpix := dst.Pix[dst.PixOffset(db.Min.X, db.Min.Y):]
	dispatchBlurRows(rowTaskKawase, spix, src.Stride, w, h, dpix, dst.Stride, w, h, offset, 4096)
}

func kawasePassRows(spix []byte, sstride int, dpix []byte, dstride, w, h, offset, y0, y1 int) {
	maxX, maxY := w-1, h-1
	leftEnd := min(offset, w)
	rightStart := max(leftEnd, w-offset)
	offBytes := uintptr(offset) * 4

	for y := y0; y < y1; y++ {
		ym := max(0, y-offset)
		yp := min(maxY, y+offset)
		rC := unsafe.Slice((*uint32)(unsafe.Pointer(&spix[y*sstride])), w)
		rM := unsafe.Slice((*uint32)(unsafe.Pointer(&spix[ym*sstride])), w)
		rP := unsafe.Slice((*uint32)(unsafe.Pointer(&spix[yp*sstride])), w)
		d32 := unsafe.Slice((*uint32)(unsafe.Pointer(&dpix[y*dstride])), w)

		for x := 0; x < leftEnd; x++ {
			d32[x] = kawaseSampleClampedU32(rC, rM, rP, x, maxX, offset)
		}
		if leftEnd < rightStart {
			pC := unsafe.Pointer(&rC[0])
			pM := unsafe.Pointer(&rM[0])
			pP := unsafe.Pointer(&rP[0])
			pD := unsafe.Pointer(&d32[0])
			const maskRB = uint64(0x00FF00FF00FF00FF)
			const maskG = uint64(0x000000FF000000FF)
			x := leftEnd
			if hasAVX2 && rightStart-x >= 8 {
				n8 := (rightStart - x) >> 3
				off0 := uintptr(x) * 4
				kawaseRowOffsetAVX2(
					unsafe.Add(pC, off0),
					unsafe.Add(pM, off0-offBytes),
					unsafe.Add(pM, off0+offBytes),
					unsafe.Add(pP, off0-offBytes),
					unsafe.Add(pP, off0+offBytes),
					unsafe.Add(pD, off0),
					n8,
				)
				x += n8 << 3
			}
			for ; x+1 < rightStart; x += 2 {
				off := uintptr(x) * 4
				c := *(*uint64)(unsafe.Add(pC, off))
				mm := *(*uint64)(unsafe.Add(pM, off-offBytes))
				mp := *(*uint64)(unsafe.Add(pM, off+offBytes))
				pm := *(*uint64)(unsafe.Add(pP, off-offBytes))
				pp := *(*uint64)(unsafe.Add(pP, off+offBytes))

				rb := (c&maskRB)*2 + (mm & maskRB) + (mp & maskRB) + (pm & maskRB) + (pp & maskRB)
				g := ((c>>8)&maskG)*2 + ((mm>>8) & maskG) + ((mp>>8) & maskG) + ((pm>>8) & maskG) + ((pp>>8) & maskG)

				r0 := (((uint32(rb) & 0xFFFF) + 3) * 43691) >> 18
				b0 := (((uint32(rb) >> 16) + 3) * 43691) >> 18
				g0 := ((uint32(g) + 3) * 43691) >> 18
				rbHi := uint32(rb >> 32)
				r1 := (((rbHi & 0xFFFF) + 3) * 43691) >> 18
				b1 := (((rbHi >> 16) + 3) * 43691) >> 18
				g1 := ((uint32(g>>32) + 3) * 43691) >> 18

				px0 := uint64(r0 | (g0 << 8) | (b0 << 16) | 0xFF000000)
				px1 := uint64(r1 | (g1 << 8) | (b1 << 16) | 0xFF000000)
				*(*uint64)(unsafe.Add(pD, off)) = px0 | (px1 << 32)
			}
			for ; x < rightStart; x++ {
				off := uintptr(x) * 4
				c := *(*uint32)(unsafe.Add(pC, off))
				mm := *(*uint32)(unsafe.Add(pM, off-offBytes))
				mp := *(*uint32)(unsafe.Add(pM, off+offBytes))
				pm := *(*uint32)(unsafe.Add(pP, off-offBytes))
				pp := *(*uint32)(unsafe.Add(pP, off+offBytes))

				// Exact reciprocal of 6: ((sum + 3) * 43691) >> 18 == (sum + 3) / 6 for all sum in [0..1530].
				rb := (c&0x00FF00FF)*2 + (mm & 0x00FF00FF) + (mp & 0x00FF00FF) + (pm & 0x00FF00FF) + (pp & 0x00FF00FF)
				rOut := (((rb & 0xFFFF) + 3) * 43691) >> 18
				bOut := (((rb >> 16) + 3) * 43691) >> 18
				gSum := ((c>>8)&0xFF)*2 + ((mm>>8) & 0xFF) + ((mp>>8) & 0xFF) + ((pm>>8) & 0xFF) + ((pp>>8) & 0xFF)
				gOut := ((gSum + 3) * 43691) >> 18
				*(*uint32)(unsafe.Add(pD, off)) = rOut | (gOut << 8) | (bOut << 16) | 0xFF000000
			}
		}
		for x := rightStart; x < w; x++ {
			d32[x] = kawaseSampleClampedU32(rC, rM, rP, x, maxX, offset)
		}
	}
}

func kawaseSampleClampedU32(rC, rM, rP []uint32, x, maxX, offset int) uint32 {
	xm := max(0, x-offset)
	xp := min(maxX, x+offset)
	c := rC[x]
	mm := rM[xm]
	mp := rM[xp]
	pm := rP[xm]
	pp := rP[xp]
	rb := (c&0x00FF00FF)*2 + (mm & 0x00FF00FF) + (mp & 0x00FF00FF) + (pm & 0x00FF00FF) + (pp & 0x00FF00FF)
	rOut := (((rb & 0xFFFF) + 3) * 43691) >> 18
	bOut := (((rb >> 16) + 3) * 43691) >> 18
	gSum := ((c>>8)&0xFF)*2 + ((mm>>8) & 0xFF) + ((mp>>8) & 0xFF) + ((pm>>8) & 0xFF) + ((pp>>8) & 0xFF)
	gOut := ((gSum + 3) * 43691) >> 18
	return rOut | (gOut << 8) | (bOut << 16) | 0xFF000000
}
