package swrast

import (
	"image/color"
	"math"
	"sync"
)

const (
	bezelFlagPartialCov = 1 << 0
	bezelFlagChromaBend = 1 << 1
	lensPlanCacheSlots  = 48
)

type bezelPixel struct {
	dx, dy           float32
	addR, addG, addB float32
	cov              float32
	covA             uint8
	flags            uint8
	_pad             [6]byte
}

type lensRowSpan struct {
	xStart   int32
	xFlat0   int32
	xFlat1   int32
	xEnd     int32
	leftOff  int32
	rightOff int32
}

type compiledLensPlan struct {
	w, h            int
	hasFlatInterior bool
	rows            []lensRowSpan
	pixels          []bezelPixel
}

type lensPlanKey struct {
	w, h        int32
	radiusQ     int32
	bezelQ      int32
	curvQ       int32
	iorQ        int32
	refractionQ int32
	specQ       int32
	specWidthQ  int32
	lightAngleQ int32
	dark        bool
}

type lensPlanSlot struct {
	valid bool
	key   lensPlanKey
	stamp uint64
	plan  *compiledLensPlan
}

var (
	lensPlanMu    sync.Mutex
	lensPlanClock uint64
	lensPlanSlots [lensPlanCacheSlots]lensPlanSlot
)

type toneLUTKey struct {
	tint color.NRGBA
	dark bool
}

type cachedToneTables struct {
	lut256 [3][256]uint8
	lut16  [3][4081]uint8
}

type toneLUTSlot struct {
	valid bool
	key   toneLUTKey
	tbl   *cachedToneTables
}

var (
	toneLUTMu    sync.Mutex
	toneLUTClock int
	toneLUTSlots [16]toneLUTSlot
)

func getCachedToneTables(tint color.NRGBA, dark bool) *cachedToneTables {
	key := toneLUTKey{tint: tint, dark: dark}
	toneLUTMu.Lock()
	for i := range toneLUTSlots {
		if toneLUTSlots[i].valid && toneLUTSlots[i].key == key {
			tbl := toneLUTSlots[i].tbl
			toneLUTMu.Unlock()
			return tbl
		}
	}
	toneLUTMu.Unlock()

	ta := float32(tint.A) / 255.0
	invTA := 1.0 - ta
	tintR := float32(tint.R) * ta
	tintG := float32(tint.G) * ta
	tintB := float32(tint.B) * ta
	vibrancy := float32(1.0)
	if dark {
		vibrancy = 1.22
	}

	tbl := &cachedToneTables{}
	for v := 0; v < 256; v++ {
		fv := min(float32(v)*vibrancy, 255) * invTA
		tbl.lut256[0][v] = clampByte(tintR + fv)
		tbl.lut256[1][v] = clampByte(tintG + fv)
		tbl.lut256[2][v] = clampByte(tintB + fv)
	}
	const inv16 = float32(1.0 / 16.0)
	for s := 0; s <= 4080; s++ {
		fv := min(float32(s)*inv16*vibrancy, 255) * invTA
		tbl.lut16[0][s] = clampByte(tintR + fv)
		tbl.lut16[1][s] = clampByte(tintG + fv)
		tbl.lut16[2][s] = clampByte(tintB + fv)
	}

	toneLUTMu.Lock()
	for i := range toneLUTSlots {
		if toneLUTSlots[i].valid && toneLUTSlots[i].key == key {
			existing := toneLUTSlots[i].tbl
			toneLUTMu.Unlock()
			return existing
		}
	}
	idx := toneLUTClock & (len(toneLUTSlots) - 1)
	toneLUTClock++
	toneLUTSlots[idx] = toneLUTSlot{valid: true, key: key, tbl: tbl}
	toneLUTMu.Unlock()
	return tbl
}

// getCompiledLensPlan caches static SDF coverage, outward normals, Snell lateral
// bend vectors, Schlick Fresnel reflections, and directional specular rim terms
// per lens shape so interactive orbit frames perform zero trig/sqrt/Fresnel math.
func getCompiledLensPlan(w, h int, p LiquidLensParams) *compiledLensPlan {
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

	key := lensPlanKey{
		w:           int32(w),
		h:           int32(h),
		radiusQ:     int32(math.Round(float64(r) * 64)),
		bezelQ:      int32(math.Round(float64(bezelPx) * 64)),
		curvQ:       int32(math.Round(float64(p.Curvature) * 100)),
		iorQ:        int32(math.Round(float64(p.IOR) * 100)),
		refractionQ: int32(math.Round(float64(p.Refraction) * 64)),
		specQ:       int32(math.Round(float64(p.Specular) * 256)),
		specWidthQ:  int32(math.Round(float64(rimWidth) * 64)),
		lightAngleQ: int32(math.Round(float64(p.LightAngleDeg) * 16)),
		dark:        p.Dark,
	}

	lensPlanMu.Lock()
	lensPlanClock++
	evictIdx := 0
	oldest := ^uint64(0)
	for i := range lensPlanSlots {
		s := &lensPlanSlots[i]
		if s.valid && s.key == key {
			s.stamp = lensPlanClock
			plan := s.plan
			lensPlanMu.Unlock()
			return plan
		}
		if !s.valid {
			evictIdx = i
			oldest = 0
		} else if s.stamp < oldest {
			oldest = s.stamp
			evictIdx = i
		}
	}
	lensPlanMu.Unlock()

	built := buildCompiledLensPlan(w, h, r, bezelPx, rimWidth, p)

	lensPlanMu.Lock()
	for i := range lensPlanSlots {
		s := &lensPlanSlots[i]
		if s.valid && s.key == key {
			s.stamp = lensPlanClock
			plan := s.plan
			lensPlanMu.Unlock()
			return plan
		}
	}
	lensPlanClock++
	slot := &lensPlanSlots[evictIdx]
	slot.valid = true
	slot.key = key
	slot.stamp = lensPlanClock
	slot.plan = built
	lensPlanMu.Unlock()
	return built
}

func buildCompiledLensPlan(w, h int, r, bezelPx, rimWidth float32, p LiquidLensParams) *compiledLensPlan {
	hw, hh := float32(w)*0.5, float32(h)*0.5
	glowWidth := rimWidth * 5.0
	flatInset := max(bezelPx, glowWidth)
	lut := snellBendLUT(p.Curvature, p.IOR)
	rad := float64(p.LightAngleDeg) * math.Pi / 180.0
	lx, ly := float32(math.Cos(rad)), float32(math.Sin(rad))

	marginEst := int(flatInset) + 4
	bezelCap := w * h
	if w > marginEst*2 && h > marginEst*2 {
		bezelCap = w*h - (w-marginEst*2)*(h-marginEst*2)
	}
	rows := make([]lensRowSpan, h)
	pixels := make([]bezelPixel, 0, max(bezelCap, 64))
	hasFlat := false

	for y := 0; y < h; y++ {
		py := float32(y) + 0.5 - hh
		qy := abs32(py) - (hh - r)
		oy := max(qy, 0)

		xStart := -1
		xEnd := 0
		xFlat0 := -1
		xFlat1 := -1

		fastMidX0, fastMidX1 := 0, 0
		if oy == 0 {
			insetY := min(float32(y)+0.5, float32(h)-(float32(y)+0.5))
			if insetY >= flatInset {
				m := int(math.Ceil(float64(max(r, flatInset))))
				if m < w-m {
					fastMidX0 = m
					fastMidX1 = w - m
				}
			}
		}

		leftStartOff := int32(len(pixels))

		computeBezelPx := func(x int) (bp bezelPixel, covered, isFlat bool) {
			px := float32(x) + 0.5 - hw
			qx := abs32(px) - (hw - r)
			ox := max(qx, 0)
			corner := ox + oy
			if ox > 0 && oy > 0 {
				corner = float32(math.Sqrt(float64(ox*ox + oy*oy)))
			}
			dist := corner + min(max(qx, qy), 0) - r
			cov := 0.5 - dist
			if cov <= 0 {
				return bezelPixel{}, false, false
			}
			cov = min(cov, 1)
			inset := max(-dist, 0)
			if cov >= 1 && inset >= flatInset {
				return bezelPixel{}, true, true
			}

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

			var bendPx float32
			if inset < bezelPx && p.Refraction != 0 {
				idx := min(max(int(inset/bezelPx*float32(lensLUTSteps)+0.5), 0), lensLUTSteps)
				bendPx = lut[idx] * p.Refraction
			}

			f := nx*lx + ny*ly
			dirTerm := 0.55 * (-f)
			if f > 0 {
				dirTerm = f
			}

			var addR, addG, addB float32
			if p.Specular > 0 && inset < bezelPx {
				oneMinusCos := 1.0 - inset/bezelPx
				fresnel := 0.04 + 0.96*oneMinusCos*oneMinusCos*oneMinusCos
				env := fresnel * (0.05 + 0.19*dirTerm) * p.Specular
				if p.Dark {
					addR += env * 224.0
					addG += env * 232.0
					addB += env * 246.0
				} else {
					addR += env * 255.0
					addG += env * 255.0
					addB += env * 255.0
				}
			}
			if p.Specular > 0 && inset < glowWidth {
				crisp := max(1.0-inset/rimWidth, 0)
				glow := max(1.0-inset/glowWidth, 0)
				rim := p.Specular * (crisp*crisp + 0.3*glow*glow) * (0.12 + 0.88*dirTerm) * 255.0
				if p.Dark {
					addR += rim * 0.96
					addG += rim * 0.98
					addB += rim
				} else {
					addR += rim
					addG += rim
					addB += rim
				}
			}

			var flags uint8
			covA := uint8(255)
			if cov < 1 {
				flags |= bezelFlagPartialCov
				covA = clampByte(cov * 255.0)
			}
			if bendPx > 2.5 {
				// Only trigger 3-tap dispersion when R-vs-B lateral shift >= ~0.2-0.3 px.
				flags |= bezelFlagChromaBend
			}
			return bezelPixel{
				dx:    -nx * bendPx,
				dy:    -ny * bendPx,
				addR:  addR,
				addG:  addG,
				addB:  addB,
				cov:   cov,
				covA:  covA,
				flags: flags,
			}, true, false
		}

		x := 0
		for x < w {
			if fastMidX0 < fastMidX1 && x == fastMidX0 && xFlat0 >= 0 && xFlat1 == xFlat0 {
				xFlat1 = fastMidX1
				xEnd = fastMidX1
				x = fastMidX1
				continue
			}
			bp, covered, isFlat := computeBezelPx(x)
			if !covered {
				if xStart >= 0 {
					break
				}
				x++
				continue
			}
			if xStart < 0 {
				xStart = x
			}
			xEnd = x + 1
			if isFlat {
				if xFlat0 < 0 {
					xFlat0 = x
				}
				xFlat1 = x + 1
			} else {
				pixels = append(pixels, bp)
			}
			x++
		}

		if xStart < 0 {
			rows[y] = lensRowSpan{}
			continue
		}
		if xFlat0 < 0 {
			rows[y] = lensRowSpan{
				xStart:   int32(xStart),
				xFlat0:   int32(xEnd),
				xFlat1:   int32(xEnd),
				xEnd:     int32(xEnd),
				leftOff:  leftStartOff,
				rightOff: int32(len(pixels)),
			}
		} else {
			hasFlat = true
			leftCount := int32(xFlat0 - xStart)
			rows[y] = lensRowSpan{
				xStart:   int32(xStart),
				xFlat0:   int32(xFlat0),
				xFlat1:   int32(xFlat1),
				xEnd:     int32(xEnd),
				leftOff:  leftStartOff,
				rightOff: leftStartOff + leftCount,
			}
		}
	}

	return &compiledLensPlan{
		w:               w,
		h:               h,
		hasFlatInterior: hasFlat,
		rows:            rows,
		pixels:          pixels,
	}
}
