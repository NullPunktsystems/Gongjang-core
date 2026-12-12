package thermal

import (
	"image"
	"image/color"
	"math"
)

// PaletteKind selects the false-color thermal LUT used for RGBA heatmap rendering.
type PaletteKind string

const (
	// PaletteInferno is the perceptually uniform matplotlib Inferno palette.
	PaletteInferno PaletteKind = "inferno"
	// PaletteTurbo is Google's smooth rainbow-like Turbo palette.
	PaletteTurbo PaletteKind = "turbo"
	// PaletteIronbow is the classic FLIR thermal camera Ironbow palette.
	PaletteIronbow PaletteKind = "ironbow"
)

const maxHeatmapDim = 4096

type paletteStop struct {
	t       float64
	r, g, b float64
}

var (
	infernoPalette = []paletteStop{
		{0.000, 0.001, 0.000, 0.014},
		{0.125, 0.120, 0.047, 0.283},
		{0.250, 0.341, 0.062, 0.429},
		{0.375, 0.541, 0.135, 0.415},
		{0.500, 0.735, 0.216, 0.330},
		{0.625, 0.895, 0.351, 0.193},
		{0.750, 0.978, 0.557, 0.035},
		{0.875, 0.988, 0.798, 0.200},
		{1.000, 0.988, 0.998, 0.645},
	}

	turboPalette = []paletteStop{
		{0.000, 0.190, 0.072, 0.232},
		{0.125, 0.268, 0.335, 0.768},
		{0.250, 0.158, 0.553, 0.933},
		{0.375, 0.105, 0.768, 0.753},
		{0.500, 0.274, 0.892, 0.467},
		{0.625, 0.643, 0.988, 0.235},
		{0.750, 0.968, 0.659, 0.145},
		{0.875, 0.863, 0.232, 0.045},
		{1.000, 0.480, 0.016, 0.012},
	}

	ironbowPalette = []paletteStop{
		{0.000, 0.000, 0.000, 0.080},
		{0.150, 0.125, 0.000, 0.440},
		{0.300, 0.460, 0.020, 0.560},
		{0.450, 0.750, 0.110, 0.420},
		{0.600, 0.920, 0.320, 0.120},
		{0.750, 0.980, 0.620, 0.040},
		{0.900, 0.995, 0.890, 0.360},
		{1.000, 1.000, 1.000, 0.960},
	}
)

// SampleColor maps a normalized scalar norm in [0, 1] to an opaque NRGBA color
// using the requested thermal palette.
func SampleColor(norm float64, pal PaletteKind) color.NRGBA {
	if math.IsNaN(norm) || norm <= 0 {
		norm = 0
	} else if norm >= 1 {
		norm = 1
	}

	var stops []paletteStop
	switch pal {
	case PaletteTurbo:
		stops = turboPalette
	case PaletteIronbow:
		stops = ironbowPalette
	default:
		stops = infernoPalette
	}

	for i := 1; i < len(stops); i++ {
		if norm <= stops[i].t {
			s0 := stops[i-1]
			s1 := stops[i]
			span := s1.t - s0.t
			u := 0.0
			if span > 0 {
				u = (norm - s0.t) / span
			}
			r := s0.r + u*(s1.r-s0.r)
			g := s0.g + u*(s1.g-s0.g)
			b := s0.b + u*(s1.b-s0.b)
			return color.NRGBA{
				R: uint8(math.Round(clamp(r, 0, 1) * 255)),
				G: uint8(math.Round(clamp(g, 0, 1) * 255)),
				B: uint8(math.Round(clamp(b, 0, 1) * 255)),
				A: 255,
			}
		}
	}

	last := stops[len(stops)-1]
	return color.NRGBA{
		R: uint8(math.Round(last.r * 255)),
		G: uint8(math.Round(last.g * 255)),
		B: uint8(math.Round(last.b * 255)),
		A: 255,
	}
}

// RenderHeatmapRGBA renders a smooth bilinearly interpolated RGBA thermal
// heatmap of field at width x height pixels. Image row y=0 corresponds to the
// top (+Y) edge of the domain so it overlays directly onto 2D plan views.
func RenderHeatmapRGBA(field *ThermalField, width, height int, pal PaletteKind) *image.RGBA {
	if field == nil || field.NX <= 0 || field.NY <= 0 || len(field.GridC) != field.NX*field.NY {
		return nil
	}
	if width <= 0 || height <= 0 {
		return nil
	}
	if width > maxHeatmapDim {
		width = maxHeatmapDim
	}
	if height > maxHeatmapDim {
		height = maxHeatmapDim
	}

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	nx := field.NX
	ny := field.NY
	grid := field.GridC
	minC := field.MinC
	span := field.MaxC - field.MinC
	invSpan := 0.0
	if span > 1e-9 {
		invSpan = 1.0 / span
	}

	ix0Buf := make([]int, width)
	ix1Buf := make([]int, width)
	txBuf := make([]float64, width)
	for px := range width {
		u := (float64(px) + 0.5) / float64(width)
		fx := clamp(u*float64(nx)-0.5, 0, float64(nx-1))
		ix0 := int(math.Floor(fx))
		ix0Buf[px] = ix0
		ix1Buf[px] = min(ix0+1, nx-1)
		txBuf[px] = fx - float64(ix0)
	}

	for py := range height {
		v := 1.0 - (float64(py)+0.5)/float64(height)
		fy := clamp(v*float64(ny)-0.5, 0, float64(ny-1))
		iy0 := int(math.Floor(fy))
		iy1 := min(iy0+1, ny-1)
		ty := fy - float64(iy0)
		oneMinusTy := 1.0 - ty

		row0 := iy0 * nx
		row1 := iy1 * nx
		pixRow := py * img.Stride

		for px := range width {
			ix0 := ix0Buf[px]
			ix1 := ix1Buf[px]
			tx := txBuf[px]

			b0 := grid[row0+ix0]*(1.0-tx) + grid[row0+ix1]*tx
			b1 := grid[row1+ix0]*(1.0-tx) + grid[row1+ix1]*tx
			temp := b0*oneMinusTy + b1*ty

			norm := 0.5
			if invSpan > 0 {
				norm = (temp - minC) * invSpan
			}
			c := SampleColor(norm, pal)
			off := pixRow + px*4
			img.Pix[off+0] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = c.A
		}
	}
	return img
}

// IsothermSegment is a single straight drafting segment in domain-local mm.
type IsothermSegment struct {
	X1MM float64 `json:"x1_mm"`
	Y1MM float64 `json:"y1_mm"`
	X2MM float64 `json:"x2_mm"`
	Y2MM float64 `json:"y2_mm"`
}

// IsothermContour groups all marching-squares contour segments at one
// isothermal temperature level.
type IsothermContour struct {
	TempC    float64           `json:"temp_c"`
	Segments []IsothermSegment `json:"segments"`
}

// ExtractIsotherms runs marching squares over field for each temperature level
// in levelsC and returns isothermal contour segments in domain-local mm.
// If levelsC is empty, default drafting levels (40, 60, 80, 100 C) are used.
func ExtractIsotherms(field *ThermalField, levelsC []float64) []IsothermContour {
	if field == nil || field.NX < 2 || field.NY < 2 || len(field.GridC) != field.NX*field.NY {
		return []IsothermContour{}
	}
	if len(levelsC) == 0 {
		levelsC = []float64{40.0, 60.0, 80.0, 100.0}
	}

	dx := field.stepX()
	dy := field.stepY()
	contours := make([]IsothermContour, 0, len(levelsC))

	for _, level := range levelsC {
		if !isFinite(level) {
			continue
		}
		segs := extractSingleIsotherm(field, level, dx, dy)
		contours = append(contours, IsothermContour{
			TempC:    level,
			Segments: segs,
		})
	}
	return contours
}

func extractSingleIsotherm(field *ThermalField, level, dx, dy float64) []IsothermSegment {
	segs := []IsothermSegment{}
	if level < field.MinC || level > field.MaxC {
		return segs
	}

	nx := field.NX
	ny := field.NY
	grid := field.GridC

	for iy := range ny - 1 {
		y0 := field.OriginYMM + (float64(iy)+0.5)*dy
		y1 := y0 + dy
		row0 := iy * nx
		row1 := (iy + 1) * nx

		for ix := range nx - 1 {
			x0 := field.OriginXMM + (float64(ix)+0.5)*dx
			x1 := x0 + dx

			v0 := grid[row0+ix]
			v1 := grid[row0+ix+1]
			v2 := grid[row1+ix+1]
			v3 := grid[row1+ix]

			mask := 0
			if v0 >= level {
				mask |= 1
			}
			if v1 >= level {
				mask |= 2
			}
			if v2 >= level {
				mask |= 4
			}
			if v3 >= level {
				mask |= 8
			}
			if mask == 0 || mask == 15 {
				continue
			}

			edgePt := func(edge int) (float64, float64) {
				switch edge {
				case 0:
					return lerpCoord(x0, x1, v0, v1, level), y0
				case 1:
					return x1, lerpCoord(y0, y1, v1, v2, level)
				case 2:
					return lerpCoord(x0, x1, v3, v2, level), y1
				default:
					return x0, lerpCoord(y0, y1, v0, v3, level)
				}
			}

			addEdgePair := func(eA, eB int) {
				ax, ay := edgePt(eA)
				bx, by := edgePt(eB)
				segs = append(segs, IsothermSegment{
					X1MM: ax,
					Y1MM: ay,
					X2MM: bx,
					Y2MM: by,
				})
			}

			switch mask {
			case 1, 14:
				addEdgePair(3, 0)
			case 2, 13:
				addEdgePair(0, 1)
			case 3, 12:
				addEdgePair(3, 1)
			case 4, 11:
				addEdgePair(1, 2)
			case 6, 9:
				addEdgePair(0, 2)
			case 7, 8:
				addEdgePair(2, 3)
			case 5:
				center := 0.25 * (v0 + v1 + v2 + v3)
				if center >= level {
					addEdgePair(3, 2)
					addEdgePair(0, 1)
				} else {
					addEdgePair(3, 0)
					addEdgePair(1, 2)
				}
			case 10:
				center := 0.25 * (v0 + v1 + v2 + v3)
				if center >= level {
					addEdgePair(3, 0)
					addEdgePair(1, 2)
				} else {
					addEdgePair(3, 2)
					addEdgePair(0, 1)
				}
			}
		}
	}
	return segs
}

func lerpCoord(c0, c1, v0, v1, level float64) float64 {
	dv := v1 - v0
	if math.Abs(dv) < 1e-12 {
		return 0.5 * (c0 + c1)
	}
	t := clamp((level-v0)/dv, 0, 1)
	return c0 + t*(c1-c0)
}
