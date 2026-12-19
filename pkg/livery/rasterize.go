package livery

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"
)

var decalBitmapCache sync.Map // map[uint64]*image.RGBA

// RasterizeDecal renders a crisp, anti-aliased RGBA bitmap (res x res) for any
// built-in marking kind or decodes and scales a user-supplied CustomPNG logo.
func RasterizeDecal(d DecalSpec, res int) (*image.RGBA, error) {
	if res < 16 {
		res = 16
	}
	if res > 1024 {
		res = 1024
	}

	switch strings.ToLower(strings.TrimSpace(d.Kind)) {
	case DecalCustomPNGLogo:
		return rasterizeCustomPNG(d, res)
	case DecalStarAndBarsLowVis:
		return rasterizeStarAndBars(d, res, false), nil
	case DecalStarAndBarsHiVis:
		return rasterizeStarAndBars(d, res, true), nil
	case DecalRoundelTactical:
		return rasterizeRoundel(d, res), nil
	case DecalTailChevron:
		return rasterizeTailChevron(d, res), nil
	case DecalDangerIntake:
		return rasterizeDangerIntake(d, res), nil
	case DecalTailSerial:
		return rasterizeTailSerial(d, res), nil
	case DecalAirlineStripe:
		return rasterizeAirlineStripe(d, res), nil
	default:
		return nil, fmt.Errorf("livery: unknown decal kind %q", d.Kind)
	}
}

func rasterizeCached(d DecalSpec, res int) (*image.RGBA, error) {
	key := decalCacheKey(d, res)
	if v, ok := decalBitmapCache.Load(key); ok {
		return v.(*image.RGBA), nil
	}
	img, err := RasterizeDecal(d, res)
	if err != nil {
		return nil, err
	}
	decalBitmapCache.Store(key, img)
	return img, nil
}

func decalCacheKey(d DecalSpec, res int) uint64 {
	h := fnv.New64a()
	var buf [8]byte
	binary.LittleEndian.PutUint32(buf[:4], uint32(res))
	_, _ = h.Write(buf[:4])
	_, _ = h.Write([]byte(d.Kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(d.Text))
	_, _ = h.Write([]byte{d.Tint.R, d.Tint.G, d.Tint.B, d.Tint.A})
	if len(d.CustomPNG) > 0 {
		_, _ = h.Write(d.CustomPNG)
	}
	return h.Sum64()
}

func rasterizeCustomPNG(d DecalSpec, res int) (*image.RGBA, error) {
	if len(d.CustomPNG) == 0 {
		return nil, fmt.Errorf("livery: custom_png_logo decal %q has empty CustomPNG bytes", d.ID)
	}
	src, err := png.Decode(bytes.NewReader(d.CustomPNG))
	if err != nil {
		return nil, fmt.Errorf("livery: decode custom PNG logo %q: %w", d.ID, err)
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return nil, fmt.Errorf("livery: custom PNG logo %q has zero dimensions", d.ID)
	}

	// Convert source to NRGBA for clean bilinear interpolation.
	nrgba := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			nrgba.Set(x, y, src.At(sb.Min.X+x, sb.Min.Y+y))
		}
	}

	// Fit preserving aspect ratio centered inside res x res.
	scale := float64(res) / math.Max(float64(sw), float64(sh))
	dw := float64(sw) * scale
	dh := float64(sh) * scale
	ox := (float64(res) - dw) * 0.5
	oy := (float64(res) - dh) * 0.5

	applyTint := d.Tint.A > 0 && !(d.Tint.R == 255 && d.Tint.G == 255 && d.Tint.B == 255)
	tr, tg, tb := float64(d.Tint.R)/255.0, float64(d.Tint.G)/255.0, float64(d.Tint.B)/255.0

	dst := image.NewRGBA(image.Rect(0, 0, res, res))
	for y := 0; y < res; y++ {
		fy := (float64(y) + 0.5 - oy) / scale - 0.5
		if fy < -0.5 || fy > float64(sh)-0.5 {
			continue
		}
		for x := 0; x < res; x++ {
			fx := (float64(x) + 0.5 - ox) / scale - 0.5
			if fx < -0.5 || fx > float64(sw)-0.5 {
				continue
			}
			r, g, b, a := sampleNRGBABilinear(nrgba, fx, fy)
			if a < 1e-3 {
				continue
			}
			if applyTint {
				r *= tr
				g *= tg
				b *= tb
			}
			// Premultiplied RGBA for image.RGBA
			dst.SetRGBA(x, y, color.RGBA{
				R: clampU8(r * a * 255.0),
				G: clampU8(g * a * 255.0),
				B: clampU8(b * a * 255.0),
				A: clampU8(a * 255.0),
			})
		}
	}
	return dst, nil
}

func sampleNRGBABilinear(img *image.NRGBA, fx, fy float64) (r, g, b, a float64) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	fx = clampF(fx, 0, float64(w-1))
	fy = clampF(fy, 0, float64(h-1))
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	x1 := min(x0+1, w-1)
	y1 := min(y0+1, h-1)
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	c00 := img.NRGBAAt(x0, y0)
	c10 := img.NRGBAAt(x1, y0)
	c01 := img.NRGBAAt(x0, y1)
	c11 := img.NRGBAAt(x1, y1)

	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty

	r = (float64(c00.R)*w00 + float64(c10.R)*w10 + float64(c01.R)*w01 + float64(c11.R)*w11) / 255.0
	g = (float64(c00.G)*w00 + float64(c10.G)*w10 + float64(c01.G)*w01 + float64(c11.G)*w11) / 255.0
	b = (float64(c00.B)*w00 + float64(c10.B)*w10 + float64(c01.B)*w01 + float64(c11.B)*w11) / 255.0
	a = (float64(c00.A)*w00 + float64(c10.A)*w10 + float64(c01.A)*w01 + float64(c11.A)*w11) / 255.0
	return
}

// 2x2 supersampled renderer helper for crisp anti-aliased procedural markings.
func renderSSAA(res int, eval func(u, v float64) color.NRGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, res, res))
	const ss = 2
	invRes := 1.0 / float64(res)
	offsets := [2]float64{0.25, 0.75}

	for y := 0; y < res; y++ {
		for x := 0; x < res; x++ {
			var rSum, gSum, bSum, aSum float64
			for _, oy := range offsets {
				v := (float64(y) + oy) * invRes
				for _, ox := range offsets {
					u := (float64(x) + ox) * invRes
					c := eval(u, v)
					af := float64(c.A) / 255.0
					rSum += float64(c.R) * af
					gSum += float64(c.G) * af
					bSum += float64(c.B) * af
					aSum += af
				}
			}
			const invN = 1.0 / float64(ss*ss)
			aAvg := aSum * invN
			if aAvg < 1e-3 {
				continue
			}
			img.SetRGBA(x, y, color.RGBA{
				R: clampU8(rSum * invN),
				G: clampU8(gSum * invN),
				B: clampU8(bSum * invN),
				A: clampU8(aAvg * 255.0),
			})
		}
	}
	return img
}

func rasterizeStarAndBars(d DecalSpec, res int, hiVis bool) *image.RGBA {
	tint := d.Tint
	if tint.A == 0 {
		tint = color.RGBA{R: 120, G: 128, B: 138, A: 255}
	}
	navy := color.NRGBA{R: 18, G: 44, B: 96, A: 255}
	white := color.NRGBA{R: 244, G: 246, B: 250, A: 255}
	red := color.NRGBA{R: 198, G: 32, B: 42, A: 255}
	lv := color.NRGBA{R: tint.R, G: tint.G, B: tint.B, A: 255}

	return renderSSAA(res, func(u, v float64) color.NRGBA {
		// Coordinates centered at (0.5, 0.5) in [-1, 1] x [-1, 1]
		x := (u - 0.5) * 2.0
		y := (v - 0.5) * 2.0
		r := math.Hypot(x, y)

		inOuterCircle := r <= 0.44
		inInnerCircle := r <= 0.37
		inStar := inside5PointStar(x, y, 0.36, 0.145)

		ax, ay := math.Abs(x), math.Abs(y)
		inOuterBar := ax >= 0.34 && ax <= 0.94 && ay <= 0.21
		inInnerBar := ax >= 0.38 && ax <= 0.90 && ay <= 0.15
		inCenterStripe := ax >= 0.38 && ax <= 0.90 && ay <= 0.05

		if hiVis {
			if inStar {
				return white
			}
			if inOuterCircle {
				return navy
			}
			if inCenterStripe {
				return red
			}
			if inInnerBar {
				return white
			}
			if inOuterBar {
				return navy
			}
			return color.NRGBA{}
		}

		// Low-vis tactical: crisp outline + star + flanking bars with cutout center stripe
		if inStar {
			return lv
		}
		if inOuterCircle && !inInnerCircle {
			return lv
		}
		if inOuterBar && !inInnerBar {
			return lv
		}
		if inCenterStripe && !inOuterCircle {
			return lv
		}
		return color.NRGBA{}
	})
}

func inside5PointStar(x, y, rOuter, rInner float64) bool {
	// Evaluate polar angle with top point pointing up (-y in image space).
	ang := math.Atan2(y, x) + math.Pi*0.5
	if ang < 0 {
		ang += 2 * math.Pi
	}
	sector := 2 * math.Pi / 5.0
	local := math.Mod(ang, sector)
	if local > sector*0.5 {
		local = sector - local
	}
	// Linear edge between outer vertex (theta=0, r=rOuter) and inner vertex (theta=pi/5, r=rInner).
	t0 := 0.0
	t1 := sector * 0.5
	x0, y0 := rOuter*math.Cos(t0), rOuter*math.Sin(t0)
	x1, y1 := rInner*math.Cos(t1), rInner*math.Sin(t1)
	px, py := math.Hypot(x, y)*math.Cos(local), math.Hypot(x, y)*math.Sin(local)
	// Cross product test: point is inside if on same side of edge as origin.
	cross := (x1-x0)*(py-y0) - (y1-y0)*(px-x0)
	return cross >= 0
}

func rasterizeRoundel(d DecalSpec, res int) *image.RGBA {
	tint := d.Tint
	if tint.A == 0 {
		tint = color.RGBA{R: 112, G: 120, B: 132, A: 255}
	}
	outer := color.NRGBA{R: tint.R, G: tint.G, B: tint.B, A: 255}
	mid := color.NRGBA{
		R: clampU8(float64(tint.R) * 0.55),
		G: clampU8(float64(tint.G) * 0.55),
		B: clampU8(float64(tint.B) * 0.55),
		A: 255,
	}
	return renderSSAA(res, func(u, v float64) color.NRGBA {
		r := math.Hypot((u-0.5)*2.0, (v-0.5)*2.0)
		switch {
		case r <= 0.24:
			return outer
		case r <= 0.46:
			return color.NRGBA{}
		case r <= 0.68:
			return mid
		case r <= 0.88:
			return outer
		default:
			return color.NRGBA{}
		}
	})
}

func rasterizeTailChevron(d DecalSpec, res int) *image.RGBA {
	tint := d.Tint
	if tint.A == 0 {
		tint = color.RGBA{R: 224, G: 178, B: 32, A: 255}
	}
	primary := color.NRGBA{R: tint.R, G: tint.G, B: tint.B, A: 255}
	dark := color.NRGBA{
		R: clampU8(float64(tint.R) * 0.35),
		G: clampU8(float64(tint.G) * 0.35),
		B: clampU8(float64(tint.B) * 0.35),
		A: 255,
	}
	return renderSSAA(res, func(u, v float64) color.NRGBA {
		// Swept double aerospace chevron pointing forward (-u)
		s := u - 0.55*math.Abs(v-0.5)
		if v < 0.14 || v > 0.86 {
			return color.NRGBA{}
		}
		if s >= 0.12 && s <= 0.34 {
			return primary
		}
		if s >= 0.40 && s <= 0.54 {
			return dark
		}
		if s >= 0.58 && s <= 0.68 {
			return primary
		}
		return color.NRGBA{}
	})
}

func rasterizeDangerIntake(d DecalSpec, res int) *image.RGBA {
	tint := d.Tint
	if tint.A == 0 {
		tint = color.RGBA{R: 215, G: 38, B: 32, A: 255}
	}
	red := color.NRGBA{R: tint.R, G: tint.G, B: tint.B, A: 255}
	white := color.NRGBA{R: 242, G: 244, B: 248, A: 255}

	return renderSSAA(res, func(u, v float64) color.NRGBA {
		// Authentic jet-intake danger triangle pointing aft (+u) with exclamation mark
		dy := math.Abs(v - 0.5)
		if u >= 0.08 && u <= 0.92 {
			halfH := 0.42 * (1.0 - (u-0.08)/0.84)
			if dy <= halfH {
				// Border
				if dy >= halfH-0.065 || u <= 0.145 {
					return red
				}
				// Exclamation mark inside triangle
				if u >= 0.24 && u <= 0.52 && dy <= 0.045 {
					return red
				}
				if u >= 0.58 && u <= 0.66 && dy <= 0.045 {
					return red
				}
				return white
			}
		}
		return color.NRGBA{}
	})
}

func rasterizeAirlineStripe(d DecalSpec, res int) *image.RGBA {
	tint := d.Tint
	if tint.A == 0 {
		tint = color.RGBA{R: 18, G: 84, B: 178, A: 255}
	}
	mainCol := color.NRGBA{R: tint.R, G: tint.G, B: tint.B, A: 255}
	accentCol := color.NRGBA{
		R: clampU8(float64(tint.R)*0.6 + 96),
		G: clampU8(float64(tint.G)*0.6 + 96),
		B: clampU8(float64(tint.B)*0.6 + 96),
		A: 255,
	}
	return renderSSAA(res, func(u, v float64) color.NRGBA {
		if u < 0.03 || u > 0.97 {
			return color.NRGBA{}
		}
		// Sleek tapered fuselage cheatline with upper & lower pinstripe
		taper := 1.0
		if u < 0.12 {
			taper = (u - 0.03) / 0.09
		} else if u > 0.88 {
			taper = (0.97 - u) / 0.09
		}
		dy := math.Abs(v - 0.5)
		if dy <= 0.18*taper {
			return mainCol
		}
		if dy >= 0.23*taper && dy <= 0.30*taper {
			return accentCol
		}
		return color.NRGBA{}
	})
}

// Crisp 5x7 military/aviation stencil bitmap font for tail numbers and codes.
var stencilFont5x7 = map[rune][7]string{
	'A': {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B': {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C': {"01110", "10001", "10000", "10000", "10000", "10001", "01110"},
	'D': {"11110", "10001", "10001", "10001", "10001", "10001", "11110"},
	'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F': {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G': {"01110", "10001", "10000", "10111", "10001", "10001", "01111"},
	'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'I': {"01110", "00100", "00100", "00100", "00100", "00100", "01110"},
	'J': {"00111", "00010", "00010", "00010", "10010", "10010", "01100"},
	'K': {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
	'M': {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N': {"10001", "11001", "10101", "10011", "10001", "10001", "10001"},
	'O': {"01110", "10001", "10001", "10001", "10001", "10001", "01110"},
	'P': {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q': {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R': {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S': {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T': {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U': {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V': {"10001", "10001", "10001", "10001", "10001", "01010", "00100"},
	'W': {"10001", "10001", "10001", "10101", "10101", "11011", "10001"},
	'X': {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y': {"10001", "10001", "01010", "00100", "00100", "00100", "00100"},
	'Z': {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
	'0': {"01110", "10011", "10101", "10101", "11001", "10001", "01110"},
	'1': {"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	'2': {"01110", "10001", "00001", "00110", "01000", "10000", "11111"},
	'3': {"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	'4': {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5': {"11111", "10000", "11110", "00001", "00001", "10001", "01110"},
	'6': {"01110", "10000", "11110", "10001", "10001", "10001", "01110"},
	'7': {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8': {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9': {"01110", "10001", "10001", "01111", "00001", "00001", "01110"},
	'-': {"00000", "00000", "00000", "11111", "00000", "00000", "00000"},
	'.': {"00000", "00000", "00000", "00000", "00000", "01100", "01100"},
	' ': {"00000", "00000", "00000", "00000", "00000", "00000", "00000"},
}

func rasterizeTailSerial(d DecalSpec, res int) *image.RGBA {
	text := strings.ToUpper(strings.TrimSpace(d.Text))
	if text == "" {
		text = "AF 26-001"
	}
	tint := d.Tint
	if tint.A == 0 {
		tint = color.RGBA{R: 32, G: 38, B: 46, A: 255}
	}
	fg := color.NRGBA{R: tint.R, G: tint.G, B: tint.B, A: 255}
	runes := []rune(text)
	totalCols := len(runes)*6 - 1
	if totalCols < 5 {
		totalCols = 5
	}

	return renderSSAA(res, func(u, v float64) color.NRGBA {
		// Margins around serial string
		const marginX, marginY = 0.06, 0.22
		if u < marginX || u > 1-marginX || v < marginY || v > 1-marginY {
			return color.NRGBA{}
		}
		nu := (u - marginX) / (1 - 2*marginX)
		nv := (v - marginY) / (1 - 2*marginY)
		col := int(math.Floor(nu * float64(totalCols)))
		row := int(math.Floor(nv * 7.0))
		if row < 0 || row >= 7 || col < 0 || col >= totalCols {
			return color.NRGBA{}
		}
		charIdx := col / 6
		charCol := col % 6
		if charIdx >= len(runes) || charCol >= 5 {
			return color.NRGBA{}
		}
		glyph, ok := stencilFont5x7[runes[charIdx]]
		if !ok {
			return color.NRGBA{}
		}
		if glyph[row][charCol] == '1' {
			return fg
		}
		return color.NRGBA{}
	})
}

//syubil:no_nan
func clampF(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

//syubil:no_nan
func clampU8(v float64) uint8 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}
