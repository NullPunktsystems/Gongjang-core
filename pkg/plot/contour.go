package plot

import "math"

// ExtractContours runs Marching Squares over a regular 2D grid to extract
// iso-contour segments (used for fighter EM Ps doghouse & TSFC carpet plots).
func ExtractContours(c *ContourData) []ContourLine {
	if c == nil || len(c.X) < 2 || len(c.Y) < 2 || len(c.Z) < len(c.X)*len(c.Y) {
		return nil
	}
	nx, ny := len(c.X), len(c.Y)
	levels := c.Levels
	if len(levels) == 0 {
		zMin, zMax := math.Inf(1), math.Inf(-1)
		for _, z := range c.Z {
			if !math.IsNaN(z) && !math.IsInf(z, 0) {
				if z < zMin {
					zMin = z
				}
				if z > zMax {
					zMax = z
				}
			}
		}
		levels = NiceTicks(zMin, zMax, 6)
	}

	out := make([]ContourLine, 0, len(levels))
	for _, lv := range levels {
		var segs [][2]Point2D
		for iy := 0; iy < ny-1; iy++ {
			y0, y1 := c.Y[iy], c.Y[iy+1]
			for ix := 0; ix < nx-1; ix++ {
				x0, x1 := c.X[ix], c.X[ix+1]
				// Cell corners: 0=BL, 1=BR, 2=TR, 3=TL
				z0 := c.Z[iy*nx+ix]
				z1 := c.Z[iy*nx+ix+1]
				z2 := c.Z[(iy+1)*nx+ix+1]
				z3 := c.Z[(iy+1)*nx+ix]

				var mask uint8
				if z0 >= lv {
					mask |= 1
				}
				if z1 >= lv {
					mask |= 2
				}
				if z2 >= lv {
					mask |= 4
				}
				if z3 >= lv {
					mask |= 8
				}
				if mask == 0 || mask == 15 {
					continue
				}

				// Edge midpoints: 0=bottom(0-1), 1=right(1-2), 2=top(3-2), 3=left(0-3)
				edgePt := func(edge int) Point2D {
					switch edge {
					case 0:
						return Point2D{X: interp(x0, x1, z0, z1, lv), Y: y0}
					case 1:
						return Point2D{X: x1, Y: interp(y0, y1, z1, z2, lv)}
					case 2:
						return Point2D{X: interp(x0, x1, z3, z2, lv), Y: y1}
					default:
						return Point2D{X: x0, Y: interp(y0, y1, z0, z3, lv)}
					}
				}

				for _, pair := range msTable[mask] {
					if pair[0] < 0 {
						break
					}
					segs = append(segs, [2]Point2D{edgePt(pair[0]), edgePt(pair[1])})
				}
			}
		}
		if len(segs) > 0 {
			out = append(out, ContourLine{Level: lv, Segments: segs})
		}
	}
	return out
}

func interp(a, b, za, zb, lv float64) float64 {
	d := zb - za
	if math.Abs(d) < 1e-12 {
		return 0.5 * (a + b)
	}
	t := (lv - za) / d
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return a + t*(b-a)
}

// Standard 16-case marching squares lookup table (up to 2 segments per cell).
var msTable = [16][2][2]int{
	{{-1, -1}, {-1, -1}}, // 0
	{{3, 0}, {-1, -1}},   // 1
	{{0, 1}, {-1, -1}},   // 2
	{{3, 1}, {-1, -1}},   // 3
	{{1, 2}, {-1, -1}},   // 4
	{{3, 2}, {0, 1}},     // 5 (saddle)
	{{0, 2}, {-1, -1}},   // 6
	{{3, 2}, {-1, -1}},   // 7
	{{2, 3}, {-1, -1}},   // 8
	{{0, 2}, {-1, -1}},   // 9
	{{0, 3}, {1, 2}},     // 10 (saddle)
	{{1, 2}, {-1, -1}},   // 11
	{{1, 3}, {-1, -1}},   // 12
	{{0, 1}, {-1, -1}},   // 13
	{{3, 0}, {-1, -1}},   // 14
	{{-1, -1}, {-1, -1}}, // 15
}
