package swrast

import (
	"image/color"
	"math"
	"runtime"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
)

// parallelBandWorkers returns the optimal worker count for horizontal scanline
// band parallelism, capped at 12 bands so goroutine overhead stays tiny while
// saturating modern desktop CPUs with zero lock contention.
func parallelBandWorkers(rows int) int {
	n := runtime.GOMAXPROCS(0)
	if n > 12 {
		n = 12
	}
	if n > rows {
		n = rows
	}
	if n < 1 {
		n = 1
	}
	return n
}

// downsample2x2 resolves a 2W×2H supersampled framebuffer (src) into a W×H
// destination framebuffer (dst) using a crisp 2×2 box filter for RGBA color,
// min-depth resolve for Depth, and gizmo-prioritized 1× pick resolve for PickIDs.
func downsample2x2(src, dst *Framebuffer) {
	srcW, srcH := src.Width, src.Height
	dstW, dstH := dst.Width, dst.Height
	if dstW < 1 || dstH < 1 || srcW < 2 || srcH < 2 {
		return
	}
	srcPix, dstPix := src.Image.Pix, dst.Image.Pix
	srcStride, dstStride := src.Image.Stride, dst.Image.Stride
	srcDepth, dstDepth := src.Depth, dst.Depth
	srcPick, dstPick := src.PickIDs, dst.PickIDs

	workers := parallelBandWorkers(dstH)
	var wg sync.WaitGroup
	wg.Add(workers)
	for wi := 0; wi < workers; wi++ {
		yStart := wi * dstH / workers
		yEnd := (wi + 1) * dstH / workers
		go func(y0, y1 int) {
			defer wg.Done()
			for dy := y0; dy < y1; dy++ {
				sy0 := dy * 2
				sy1 := sy0 + 1
				if sy1 >= srcH {
					sy1 = srcH - 1
				}
				sRow0 := srcPix[sy0*srcStride:]
				sRow1 := srcPix[sy1*srcStride:]
				dRow := dstPix[dy*dstStride:]

				sdRow0 := srcDepth[sy0*srcW:]
				sdRow1 := srcDepth[sy1*srcW:]
				ddRow := dstDepth[dy*dstW:]

				spRow0 := srcPick[sy0*srcW:]
				spRow1 := srcPick[sy1*srcW:]
				dpRow := dstPick[dy*dstW:]

				for dx := 0; dx < dstW; dx++ {
					sx0 := dx * 2
					sx1 := sx0 + 1
					if sx1 >= srcW {
						sx1 = srcW - 1
					}
					o00 := sx0 * 4
					o10 := sx1 * 4

					// Crisp 2×2 box filter with rounding (+2 before >>2)
					r := (uint32(sRow0[o00]) + uint32(sRow0[o10]) + uint32(sRow1[o00]) + uint32(sRow1[o10]) + 2) >> 2
					g := (uint32(sRow0[o00+1]) + uint32(sRow0[o10+1]) + uint32(sRow1[o00+1]) + uint32(sRow1[o10+1]) + 2) >> 2
					b := (uint32(sRow0[o00+2]) + uint32(sRow0[o10+2]) + uint32(sRow1[o00+2]) + uint32(sRow1[o10+2]) + 2) >> 2

					do := dx * 4
					dRow[do] = uint8(r)
					dRow[do+1] = uint8(g)
					dRow[do+2] = uint8(b)
					dRow[do+3] = 255

					// Minimum depth across the 2×2 footprint
					dMin := sdRow0[sx0]
					if v := sdRow0[sx1]; v < dMin {
						dMin = v
					}
					if v := sdRow1[sx0]; v < dMin {
						dMin = v
					}
					if v := sdRow1[sx1]; v < dMin {
						dMin = v
					}
					ddRow[dx] = dMin

					// Resolve PickID: prioritize gizmo hits, otherwise first non-zero sample
					p00 := spRow0[sx0]
					p10 := spRow0[sx1]
					p01 := spRow1[sx0]
					p11 := spRow1[sx1]
					if p00 == p10 && p00 == p01 && p00 == p11 {
						dpRow[dx] = p00
					} else {
						dpRow[dx] = resolvePick2x2(p00, p10, p01, p11)
					}
				}
			}
		}(yStart, yEnd)
	}
	wg.Wait()
}

func resolvePick2x2(p00, p10, p01, p11 uint32) uint32 {
	var first uint32
	for _, p := range [4]uint32{p00, p10, p01, p11} {
		if p == 0 {
			continue
		}
		if first == 0 {
			first = p
		}
		comp, _ := pick.DecodePickID(p)
		if _, isGizmo := pick.IsGizmoComp(comp); isGizmo {
			return p
		}
	}
	return first
}

// rgbLuma returns Rec.601 integer luma in [0, 255] with zero floating-point ops.
func rgbLuma(r, g, b uint8) int {
	return (77*int(r) + 150*int(g) + 29*int(b)) >> 8
}

// applyFXAA runs a fast, deterministic, race-free parallel FXAA luma-edge
// anti-aliasing pass over fb.Image using a reusable scratch buffer (fb.fxaaBuf).
// Non-edge pixels exit in a handful of integer operations so interactive 1:1
// orbit/drag frames stay well above 60 FPS without jagged silhouette edges.
func applyFXAA(fb *Framebuffer) {
	if fb == nil || fb.Width < 3 || fb.Height < 3 {
		return
	}
	w, h := fb.Width, fb.Height
	dst := fb.Image.Pix
	stride := fb.Image.Stride

	if len(fb.fxaaBuf) != len(dst) {
		fb.fxaaBuf = make([]byte, len(dst))
	}
	src := fb.fxaaBuf
	copy(src, dst)

	interiorH := h - 2
	workers := parallelBandWorkers(interiorH)
	var wg sync.WaitGroup
	wg.Add(workers)

	for wi := 0; wi < workers; wi++ {
		yStart := 1 + wi*interiorH/workers
		yEnd := 1 + (wi+1)*interiorH/workers
		go func(y0, y1 int) {
			defer wg.Done()
			for y := y0; y < y1; y++ {
				rowOff := y * stride
				upOff := rowOff - stride
				dnOff := rowOff + stride

				for x := 1; x < w-1; x++ {
					x4 := x * 4
					oM := rowOff + x4
					oN := upOff + x4
					oS := dnOff + x4
					oW := oM - 4
					oE := oM + 4

					lM := rgbLuma(src[oM], src[oM+1], src[oM+2])
					lN := rgbLuma(src[oN], src[oN+1], src[oN+2])
					lS := rgbLuma(src[oS], src[oS+1], src[oS+2])
					lW := rgbLuma(src[oW], src[oW+1], src[oW+2])
					lE := rgbLuma(src[oE], src[oE+1], src[oE+2])

					lMin := lM
					lMax := lM
					if lN < lMin {
						lMin = lN
					} else if lN > lMax {
						lMax = lN
					}
					if lS < lMin {
						lMin = lS
					} else if lS > lMax {
						lMax = lS
					}
					if lW < lMin {
						lMin = lW
					} else if lW > lMax {
						lMax = lW
					}
					if lE < lMin {
						lMin = lE
					} else if lE > lMax {
						lMax = lE
					}

					lRange := lMax - lMin
					thresh := lMax >> 3
					if thresh < 12 {
						thresh = 12
					}
					if lRange < thresh {
						continue
					}

					// Sample diagonal corners for edge orientation & subpixel coverage
					oNW := oN - 4
					oNE := oN + 4
					oSW := oS - 4
					oSE := oS + 4
					lNW := rgbLuma(src[oNW], src[oNW+1], src[oNW+2])
					lNE := rgbLuma(src[oNE], src[oNE+1], src[oNE+2])
					lSW := rgbLuma(src[oSW], src[oSW+1], src[oSW+2])
					lSE := rgbLuma(src[oSE], src[oSE+1], src[oSE+2])

					edgeH := absInt(lNW-2*lN+lNE) + 2*absInt(lW-2*lM+lE) + absInt(lSW-2*lS+lSE)
					edgeV := absInt(lNW-2*lW+lSW) + 2*absInt(lN-2*lM+lS) + absInt(lNE-2*lE+lSE)
					isHoriz := edgeH >= edgeV

					// Subpixel aliasing blend (smoothstepped, capped at 0.75)
					lAvg := (2*(lN+lS+lW+lE) + lNW + lNE + lSW + lSE + 6) / 12
					subpix := float32(absInt(lAvg-lM)) / float32(lRange)
					if subpix > 1.0 {
						subpix = 1.0
					}
					subpix = (-2.0*subpix + 3.0) * subpix * subpix
					blend := subpix * subpix * 0.75

					// Choose perpendicular blend neighbor with steeper luma gradient
					var oStep int
					var gradPos, gradNeg int
					var tanDX, tanDY int
					if isHoriz {
						gradNeg = absInt(lN - lM)
						gradPos = absInt(lS - lM)
						if gradNeg >= gradPos {
							oStep = oN
						} else {
							oStep = oS
						}
						tanDX, tanDY = 1, 0
					} else {
						gradNeg = absInt(lW - lM)
						gradPos = absInt(lE - lM)
						if gradNeg >= gradPos {
							oStep = oW
						} else {
							oStep = oE
						}
						tanDX, tanDY = 0, 1
					}

					// Short 3-step tangent search for shallow-angle stair-step smoothing
					lStep := rgbLuma(src[oStep], src[oStep+1], src[oStep+2])
					lEdge := (lM + lStep) >> 1
					gradScaled := max(gradNeg, gradPos) >> 2
					if gradScaled < 4 {
						gradScaled = 4
					}
					distNeg := 3
					for step := 1; step <= 3; step++ {
						sx, sy := x-tanDX*step, y-tanDY*step
						if sx < 0 || sy < 0 {
							distNeg = step
							break
						}
						oo := sy*stride + sx*4
						if absInt(rgbLuma(src[oo], src[oo+1], src[oo+2])-lEdge) >= gradScaled {
							distNeg = step
							break
						}
					}
					distPos := 3
					for step := 1; step <= 3; step++ {
						sx, sy := x+tanDX*step, y+tanDY*step
						if sx >= w || sy >= h {
							distPos = step
							break
						}
						oo := sy*stride + sx*4
						if absInt(rgbLuma(src[oo], src[oo+1], src[oo+2])-lEdge) >= gradScaled {
							distPos = step
							break
						}
					}
					minDist := distNeg
					if distPos < minDist {
						minDist = distPos
					}
					span := distNeg + distPos
					if span > 0 {
						edgeBlend := 0.5 - float32(minDist)/float32(span)
						if edgeBlend > blend {
							blend = edgeBlend
						}
					}

					if blend <= 0.01 {
						continue
					}
					inv := 1.0 - blend
					dst[oM] = clampU8f(float32(src[oM])*inv + float32(src[oStep])*blend)
					dst[oM+1] = clampU8f(float32(src[oM+1])*inv + float32(src[oStep+1])*blend)
					dst[oM+2] = clampU8f(float32(src[oM+2])*inv + float32(src[oStep+2])*blend)
				}
			}
		}(yStart, yEnd)
	}
	wg.Wait()
}

// clipLine2D clips a 2D line segment with interpolated Z against [minX, maxX] x [minY, maxY]
// using Liang-Barsky so off-screen perspective segments never waste iterations.
func clipLine2D(x0, y0, z0, x1, y1, z1, minX, minY, maxX, maxY float32) (float32, float32, float32, float32, float32, float32, bool) {
	dx := x1 - x0
	dy := y1 - y0
	t0, t1 := float32(0.0), float32(1.0)

	clipEdge := func(p, q float32) bool {
		if p == 0 {
			return q >= 0
		}
		r := q / p
		if p < 0 {
			if r > t1 {
				return false
			}
			if r > t0 {
				t0 = r
			}
		} else {
			if r < t0 {
				return false
			}
			if r < t1 {
				t1 = r
			}
		}
		return true
	}

	if !clipEdge(-dx, x0-minX) ||
		!clipEdge(dx, maxX-x0) ||
		!clipEdge(-dy, y0-minY) ||
		!clipEdge(dy, maxY-y0) {
		return 0, 0, 0, 0, 0, 0, false
	}

	dz := z1 - z0
	nx0, ny0, nz0 := x0+t0*dx, y0+t0*dy, z0+t0*dz
	nx1, ny1, nz1 := x0+t1*dx, y0+t1*dy, z0+t1*dz
	return nx0, ny0, nz0, nx1, ny1, nz1, true
}

// drawLineAA renders a sub-pixel Xiaolin Wu anti-aliased line segment with
// optional per-pixel depth testing and alpha blending so studio floor grids,
// Mach cone wireframes, streamlines, and triads never stair-step.
func drawLineAA(fb *Framebuffer, x0, y0, z0, x1, y1, z1 float32, col color.RGBA, alpha float32, depthTest bool) {
	if fb == nil || alpha <= 0.001 || fb.Width < 1 || fb.Height < 1 {
		return
	}
	w, h := fb.Width, fb.Height
	cx0, cy0, cz0, cx1, cy1, cz1, ok := clipLine2D(x0, y0, z0, x1, y1, z1, -1, -1, float32(w), float32(h))
	if !ok {
		return
	}
	x0, y0, z0, x1, y1, z1 = cx0, cy0, cz0, cx1, cy1, cz1

	pix := fb.Image.Pix
	stride := fb.Image.Stride
	depth := fb.Depth
	cr, cg, cb := float32(col.R), float32(col.G), float32(col.B)

	plot := func(x, y int, z, cov float32) {
		if x < 0 || y < 0 || x >= w || y >= h {
			return
		}
		a := alpha * cov
		if a <= 0.004 {
			return
		}
		if depthTest && z > depth[y*w+x]+0.002 {
			return
		}
		off := y*stride + x*4
		if a >= 0.996 {
			pix[off] = col.R
			pix[off+1] = col.G
			pix[off+2] = col.B
			pix[off+3] = 255
			return
		}
		inv := 1.0 - a
		pix[off] = clampU8f(cr*a + float32(pix[off])*inv)
		pix[off+1] = clampU8f(cg*a + float32(pix[off+1])*inv)
		pix[off+2] = clampU8f(cb*a + float32(pix[off+2])*inv)
	}

	steep := abs32(y1-y0) > abs32(x1-x0)
	if steep {
		x0, y0 = y0, x0
		x1, y1 = y1, x1
	}
	if x0 > x1 {
		x0, x1 = x1, x0
		y0, y1 = y1, y0
		z0, z1 = z1, z0
	}

	dx := x1 - x0
	dy := y1 - y0
	dz := z1 - z0
	if dx < 1e-4 {
		ix := int(math.Round(float64(x0)))
		iy := int(math.Round(float64(y0)))
		if steep {
			plot(iy, ix, z0, 1.0)
		} else {
			plot(ix, iy, z0, 1.0)
		}
		return
	}

	gradient := dy / dx
	zGrad := dz / dx

	fpart := func(v float32) float32 {
		return v - float32(math.Floor(float64(v)))
	}
	rfpart := func(v float32) float32 {
		return 1.0 - fpart(v)
	}

	// First endpoint
	xend := float32(math.Round(float64(x0)))
	yend := y0 + gradient*(xend-x0)
	xgap := rfpart(x0 + 0.5)
	xpxl1 := int(xend)
	ypxl1 := int(math.Floor(float64(yend)))
	if steep {
		plot(ypxl1, xpxl1, z0, rfpart(yend)*xgap)
		plot(ypxl1+1, xpxl1, z0, fpart(yend)*xgap)
	} else {
		plot(xpxl1, ypxl1, z0, rfpart(yend)*xgap)
		plot(xpxl1, ypxl1+1, z0, fpart(yend)*xgap)
	}
	intery := yend + gradient

	// Second endpoint
	xend = float32(math.Round(float64(x1)))
	yend = y1 + gradient*(xend-x1)
	xgap = fpart(x1 + 0.5)
	xpxl2 := int(xend)
	ypxl2 := int(math.Floor(float64(yend)))
	if steep {
		plot(ypxl2, xpxl2, z1, rfpart(yend)*xgap)
		plot(ypxl2+1, xpxl2, z1, fpart(yend)*xgap)
	} else {
		plot(xpxl2, ypxl2, z1, rfpart(yend)*xgap)
		plot(xpxl2, ypxl2+1, z1, fpart(yend)*xgap)
	}

	// Main interior loop
	if steep {
		for x := xpxl1 + 1; x < xpxl2; x++ {
			iy := int(math.Floor(float64(intery)))
			fp := intery - float32(iy)
			z := z0 + (float32(x)-x0)*zGrad
			plot(iy, x, z, 1.0-fp)
			plot(iy+1, x, z, fp)
			intery += gradient
		}
	} else {
		for x := xpxl1 + 1; x < xpxl2; x++ {
			iy := int(math.Floor(float64(intery)))
			fp := intery - float32(iy)
			z := z0 + (float32(x)-x0)*zGrad
			plot(x, iy, z, 1.0-fp)
			plot(x, iy+1, z, fp)
			intery += gradient
		}
	}
}
