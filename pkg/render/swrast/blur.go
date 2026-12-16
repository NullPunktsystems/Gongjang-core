package swrast

import (
	"image"
	"sync"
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
	bufA := image.NewRGBA(image.Rect(0, 0, dw, dh))
	bufB := image.NewRGBA(image.Rect(0, 0, dw, dh))
	downsampleHalf(src, bufA)
	kawasePass(bufA, bufB, 1)
	return bufB
}

// BackdropBlurCache caches the blurred backdrop keyed by sceneVersion and source bounds,
// guaranteeing 0 ms CPU cost and 0 allocations on idle frames.
type BackdropBlurCache struct {
	mu           sync.Mutex
	lastVersion  uint64
	lastBounds   image.Rectangle
	cached       *image.RGBA
	scratch      *image.RGBA
	lightVersion uint64
	lightBounds  image.Rectangle
	lightCached  *image.RGBA
	lightScratch *image.RGBA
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

	if c.lightCached != nil && sceneVersion != 0 && c.lightVersion == sceneVersion && c.lightBounds == b {
		return c.lightCached
	}
	dw := max(1, (b.Dx()+1)/2)
	dh := max(1, (b.Dy()+1)/2)
	if c.lightCached == nil || c.lightCached.Bounds().Dx() != dw || c.lightCached.Bounds().Dy() != dh {
		c.lightCached = image.NewRGBA(image.Rect(0, 0, dw, dh))
		c.lightScratch = image.NewRGBA(image.Rect(0, 0, dw, dh))
	}
	downsampleHalf(src, c.lightScratch)
	kawasePass(c.lightScratch, c.lightCached, 1)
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

func downsampleHalf(src, dst *image.RGBA) {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	spix, sstride := src.Pix, src.Stride
	dpix, dstride := dst.Pix, dst.Stride

	for dy := 0; dy < dh; dy++ {
		sy0 := dy * 2
		sy1 := min(sy0+2, sh)
		drow := dpix[dy*dstride : dy*dstride+dw*4]
		for dx := 0; dx < dw; dx++ {
			sx0 := dx * 2
			sx1 := min(sx0+2, sw)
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
			doff := dx * 4
			drow[doff] = uint8((sr + count/2) / count)
			drow[doff+1] = uint8((sg + count/2) / count)
			drow[doff+2] = uint8((sbSum + count/2) / count)
			drow[doff+3] = 255
		}
	}
}

func downsampleQuarter(src, dst *image.RGBA) {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	spix, sstride := src.Pix, src.Stride
	dpix, dstride := dst.Pix, dst.Stride

	for dy := 0; dy < dh; dy++ {
		sy0 := dy * 4
		sy1 := min(sy0+4, sh)
		drow := dpix[dy*dstride : dy*dstride+dw*4]
		for dx := 0; dx < dw; dx++ {
			sx0 := dx * 4
			sx1 := min(sx0+4, sw)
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
			doff := dx * 4
			drow[doff] = uint8((sr + count/2) / count)
			drow[doff+1] = uint8((sg + count/2) / count)
			drow[doff+2] = uint8((sbSum + count/2) / count)
			drow[doff+3] = 255
		}
	}
}

func kawasePass(src, dst *image.RGBA, offset int) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	spix, sstride := src.Pix, src.Stride
	dpix, dstride := dst.Pix, dst.Stride
	maxX, maxY := w-1, h-1

	for y := 0; y < h; y++ {
		ym := max(0, y-offset)
		yp := min(maxY, y+offset)
		rowC := y * sstride
		rowM := ym * sstride
		rowP := yp * sstride
		drow := dpix[y*dstride : y*dstride+w*4]
		for x := 0; x < w; x++ {
			xm := max(0, x-offset) * 4
			xp := min(maxX, x+offset) * 4
			xc := x * 4

			// 5-tap Kawase kernel: center (weight 2) + 4 diagonal taps (weight 1 each) = 6.
			r := uint32(spix[rowC+xc])*2 +
				uint32(spix[rowM+xm]) + uint32(spix[rowM+xp]) +
				uint32(spix[rowP+xm]) + uint32(spix[rowP+xp])
			g := uint32(spix[rowC+xc+1])*2 +
				uint32(spix[rowM+xm+1]) + uint32(spix[rowM+xp+1]) +
				uint32(spix[rowP+xm+1]) + uint32(spix[rowP+xp+1])
			b := uint32(spix[rowC+xc+2])*2 +
				uint32(spix[rowM+xm+2]) + uint32(spix[rowM+xp+2]) +
				uint32(spix[rowP+xm+2]) + uint32(spix[rowP+xp+2])

			drow[xc] = uint8((r + 3) / 6)
			drow[xc+1] = uint8((g + 3) / 6)
			drow[xc+2] = uint8((b + 3) / 6)
			drow[xc+3] = 255
		}
	}
}
