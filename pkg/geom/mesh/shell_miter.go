package mesh

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func segmentsProperlyIntersect2D(a, b, c, d [2]float64) bool {
	if math.Max(a[0], b[0]) < math.Min(c[0], d[0])-1e-9 ||
		math.Max(c[0], d[0]) < math.Min(a[0], b[0])-1e-9 ||
		math.Max(a[1], b[1]) < math.Min(c[1], d[1])-1e-9 ||
		math.Max(c[1], d[1]) < math.Min(a[1], b[1])-1e-9 {
		return false
	}
	d1 := cross2D(a, b, c)
	d2 := cross2D(a, b, d)
	d3 := cross2D(c, d, a)
	d4 := cross2D(c, d, b)
	return ((d1 > 1e-12 && d2 < -1e-12) || (d1 < -1e-12 && d2 > 1e-12)) &&
		((d3 > 1e-12 && d4 < -1e-12) || (d3 < -1e-12 && d4 > 1e-12))
}

// InsetClosedRing2D offsets a closed 2D contour inward by wall thickness using
// clamped corner miters (<= 1.5x thickness) plus local edge-length and
// self-intersection relaxation so sharp concave/convex corners never fold over,
// self-intersect, or flip inner-wall winding.
func InsetClosedRing2D(pts [][2]float64, thick float64) [][2]float64 {
	n := len(pts)
	out := make([][2]float64, n)
	copy(out, pts)
	if n < 3 || math.IsNaN(thick) || math.IsInf(thick, 0) || thick <= 1e-9 {
		return out
	}
	for _, p := range pts {
		if !isFinite2D(p) {
			return out
		}
	}

	area2 := PolygonSignedArea2D(pts)
	if math.Abs(area2) <= 1e-12 {
		return out
	}
	inwardSign := 1.0
	if area2 < 0 {
		inwardSign = -1.0
	}

	var cx, cy float64
	for _, p := range pts {
		cx += p[0]
		cy += p[1]
	}
	cx /= float64(n)
	cy /= float64(n)

	edgeLen := make([]float64, n)
	edgeNX := make([]float64, n)
	edgeNY := make([]float64, n)
	for k := 0; k < n; k++ {
		kn := (k + 1) % n
		ex := pts[kn][0] - pts[k][0]
		ey := pts[kn][1] - pts[k][1]
		l := math.Hypot(ex, ey)
		edgeLen[k] = l
		if l > 1e-12 {
			edgeNX[k] = -inwardSign * ey / l
			edgeNY[k] = inwardSign * ex / l
		}
	}

	bisX := make([]float64, n)
	bisY := make([]float64, n)
	dist := make([]float64, n)
	const maxMiterRatio = 1.5
	const smoothCosHalf = 0.9659258262890683 // cos(15 deg) -> exterior turn < 30 deg
	allSmooth := true
	maxCurvRatio := 0.0
	minX, maxX := pts[0][0], pts[0][0]
	minY, maxY := pts[0][1], pts[0][1]
	for k := 0; k < n; k++ {
		if pts[k][0] < minX {
			minX = pts[k][0]
		}
		if pts[k][0] > maxX {
			maxX = pts[k][0]
		}
		if pts[k][1] < minY {
			minY = pts[k][1]
		}
		if pts[k][1] > maxY {
			maxY = pts[k][1]
		}
		prev := (k + n - 1) % n
		bx := edgeNX[prev] + edgeNX[k]
		by := edgeNY[prev] + edgeNY[k]
		bLen := math.Hypot(bx, by)
		miter := 1.0
		denom := 1.0
		if bLen > 1e-9 {
			bx /= bLen
			by /= bLen
			denom = bx*edgeNX[k] + by*edgeNY[k]
			if denom < 1.0/maxMiterRatio {
				miter = maxMiterRatio
			} else {
				miter = 1.0 / denom
			}
		} else {
			bx, by = edgeNX[k], edgeNY[k]
		}
		bisX[k], bisY[k] = bx, by
		if denom <= smoothCosHalf {
			allSmooth = false
		}

		d := thick * miter
		sinHalf := math.Sqrt(math.Max(0.0, 1.0-denom*denom))
		if sinHalf > 1e-4 {
			minEdge := math.Min(edgeLen[prev], edgeLen[k])
			if minEdge > 1e-9 {
				kn := (k + 1) % n
				e0x, e0y := pts[k][0]-pts[prev][0], pts[k][1]-pts[prev][1]
				e1x, e1y := pts[kn][0]-pts[k][0], pts[kn][1]-pts[k][1]
				if inwardSign*(e0x*e1y-e0y*e1x) > 0 {
					rCurv := minEdge / (2.0 * sinHalf)
					if ratio := d / rCurv; ratio > maxCurvRatio {
						maxCurvRatio = ratio
					}
				}
				if sinHalf > 0.05 {
					if maxCorner := (minEdge * 0.42) / sinHalf; d > maxCorner {
						d = maxCorner
					}
				}
			}
		}
		rad := math.Hypot(pts[k][0]-cx, pts[k][1]-cy)
		if rad > 1e-6 && d > rad*0.35 {
			d = rad * 0.35
		}
		if d < 0 {
			d = 0
		}
		dist[k] = d
	}

	// On smooth high-aspect-ratio closed rings where R_curv < thick, smoothly
	// blend toward an axis-aligned affine inset so the inner wall stays convex
	// and C1-smooth without evolute creases.
	halfW := 0.5 * (maxX - minX)
	halfH := 0.5 * (maxY - minY)
	if allSmooth && maxCurvRatio > 0.45 && halfW > 1e-4 && halfH > 1e-4 {
		alpha := math.Min(1.0, (maxCurvRatio-0.45)/0.55)
		scaleX := 1.0 - math.Min(thick/halfW, 0.35)
		scaleY := 1.0 - math.Min(thick/halfH, 0.35)
		aff := make([][2]float64, n)
		for k := 0; k < n; k++ {
			aff[k] = [2]float64{
				cx + (pts[k][0]-cx)*scaleX,
				cy + (pts[k][1]-cy)*scaleY,
			}
		}
		if alpha >= 1.0-1e-6 {
			return aff
		}
		par := make([][2]float64, n)
		for k := 0; k < n; k++ {
			par[k] = [2]float64{
				pts[k][0] + bisX[k]*dist[k],
				pts[k][1] + bisY[k]*dist[k],
			}
		}
		for k := 0; k < n; k++ {
			out[k] = [2]float64{
				(1.0-alpha)*par[k][0] + alpha*aff[k][0],
				(1.0-alpha)*par[k][1] + alpha*aff[k][1],
			}
		}
		if PolygonSignedArea2D(out)*area2 > 0 {
			return out
		}
	}

	for iter := 0; iter < 12; iter++ {
		for k := 0; k < n; k++ {
			out[k] = [2]float64{
				pts[k][0] + bisX[k]*dist[k],
				pts[k][1] + bisY[k]*dist[k],
			}
		}
		changed := false
		for k := 0; k < n; k++ {
			kn := (k + 1) % n
			l := edgeLen[k]
			if l <= 1e-12 {
				continue
			}
			ex := pts[kn][0] - pts[k][0]
			ey := pts[kn][1] - pts[k][1]
			ix := out[kn][0] - out[k][0]
			iy := out[kn][1] - out[k][1]
			if ix*ex+iy*ey <= 0.15*l*l {
				dist[k] *= 0.5
				dist[kn] *= 0.5
				changed = true
			}
		}
		for i := 0; i < n; i++ {
			in := (i + 1) % n
			for j := i + 2; j < n; j++ {
				if i == 0 && j == n-1 {
					continue
				}
				jn := (j + 1) % n
				if segmentsProperlyIntersect2D(out[i], out[in], out[j], out[jn]) {
					dist[i] *= 0.5
					dist[in] *= 0.5
					dist[j] *= 0.5
					dist[jn] *= 0.5
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}

	if PolygonSignedArea2D(out)*area2 <= 0 {
		for k := 0; k < n; k++ {
			out[k] = [2]float64{
				pts[k][0] + (cx-pts[k][0])*0.15,
				pts[k][1] + (cy-pts[k][1])*0.15,
			}
		}
	}
	return out
}

// InsetOpenArc2D offsets an open 2D arc inward using clamped corner miters and
// edge-inversion / self-intersection relaxation while keeping the two open arc
// endpoints flush on their radial rim rays.
func InsetOpenArc2D(pts [][2]float64, thick float64) [][2]float64 {
	n := len(pts)
	out := make([][2]float64, n)
	copy(out, pts)
	if n < 2 || math.IsNaN(thick) || math.IsInf(thick, 0) || thick <= 1e-9 {
		return out
	}
	for _, p := range pts {
		if !isFinite2D(p) {
			return out
		}
	}

	nSeg := n - 1
	edgeLen := make([]float64, nSeg)
	edgeNX := make([]float64, nSeg)
	edgeNY := make([]float64, nSeg)
	var signCheck float64
	for k := 0; k < nSeg; k++ {
		ex := pts[k+1][0] - pts[k][0]
		ey := pts[k+1][1] - pts[k][1]
		l := math.Hypot(ex, ey)
		edgeLen[k] = l
		if l > 1e-12 {
			nx := -ey / l
			ny := ex / l
			edgeNX[k] = nx
			edgeNY[k] = ny
			mx := 0.5 * (pts[k][0] + pts[k+1][0])
			my := 0.5 * (pts[k][1] + pts[k+1][1])
			signCheck += -(mx*nx + my*ny) * l
		}
	}
	if signCheck < 0 {
		for k := 0; k < nSeg; k++ {
			edgeNX[k] = -edgeNX[k]
			edgeNY[k] = -edgeNY[k]
		}
	}

	bisX := make([]float64, n)
	bisY := make([]float64, n)
	capDist := make([]float64, n)
	dist := make([]float64, n)
	isSmooth := make([]bool, n)
	const maxMiterRatio = 1.5
	const smoothCosHalf = 0.9659258262890683
	for k := 0; k < n; k++ {
		var bx, by float64
		miter := 1.0
		denom := 1.0
		rad := math.Hypot(pts[k][0], pts[k][1])
		switch {
		case k == 0 || k == n-1:
			if rad > 1e-6 {
				bx, by = -pts[k][0]/rad, -pts[k][1]/rad
			} else if k == 0 {
				bx, by = edgeNX[0], edgeNY[0]
			} else {
				bx, by = edgeNX[nSeg-1], edgeNY[nSeg-1]
			}
		default:
			bx = edgeNX[k-1] + edgeNX[k]
			by = edgeNY[k-1] + edgeNY[k]
			if bLen := math.Hypot(bx, by); bLen > 1e-9 {
				bx /= bLen
				by /= bLen
				denom = bx*edgeNX[k] + by*edgeNY[k]
				if denom < 1.0/maxMiterRatio {
					miter = maxMiterRatio
				} else {
					miter = 1.0 / denom
				}
			} else {
				bx, by = edgeNX[k], edgeNY[k]
			}
			isSmooth[k] = denom > smoothCosHalf
		}
		bisX[k], bisY[k] = bx, by
		d := thick * miter
		if k > 0 && k < n-1 {
			sinHalf := math.Sqrt(math.Max(0.0, 1.0-denom*denom))
			if sinHalf > 1e-4 {
				minEdge := math.Min(edgeLen[k-1], edgeLen[k])
				if minEdge > 1e-9 {
					if maxCorner := (minEdge * 0.30) / sinHalf; d > maxCorner {
						d = maxCorner
					}
				}
			}
		}
		if rad > 1e-6 && d > rad*0.45 {
			d = rad * 0.45
		}
		capDist[k] = d
		dist[k] = d
	}

	tmpDist := make([]float64, n)
	smoothOpenDist := func(passes int) {
		for p := 0; p < passes; p++ {
			copy(tmpDist, dist)
			for k := 1; k < n-1; k++ {
				if !isSmooth[k] {
					continue
				}
				v := 0.25*dist[k-1] + 0.5*dist[k] + 0.25*dist[k+1]
				if v > capDist[k] {
					v = capDist[k]
				}
				tmpDist[k] = v
			}
			copy(dist, tmpDist)
		}
	}
	smoothOpenDist(24)

	for iter := 0; iter < 10; iter++ {
		for k := 0; k < n; k++ {
			out[k] = [2]float64{
				pts[k][0] + bisX[k]*dist[k],
				pts[k][1] + bisY[k]*dist[k],
			}
		}
		// Keep interior open-shell wall vertices inside the half-plane bounded
		// by the open mouth chord (pts[0] -> pts[n-1]).
		chordX := pts[n-1][0] - pts[0][0]
		chordY := pts[n-1][1] - pts[0][1]
		if chordLen := math.Hypot(chordX, chordY); chordLen > 1e-6 {
			cnX, cnY := -chordY/chordLen, chordX/chordLen
			var outerSign float64
			allSameSide := true
			for k := 1; k < n-1; k++ {
				side := (pts[k][0]-pts[0][0])*cnX + (pts[k][1]-pts[0][1])*cnY
				if math.Abs(side) > 1e-6 {
					if outerSign == 0 {
						outerSign = side
					} else if outerSign*side < 0 {
						allSameSide = false
						break
					}
				}
			}
			if allSameSide && outerSign != 0 {
				if outerSign < 0 {
					cnX, cnY = -cnX, -cnY
				}
				for k := 1; k < n-1; k++ {
					side := (out[k][0]-pts[0][0])*cnX + (out[k][1]-pts[0][1])*cnY
					if side < 0 {
						out[k][0] -= side * cnX
						out[k][1] -= side * cnY
					}
				}
			}
		}
		changed := false
		for k := 0; k < nSeg; k++ {
			l := edgeLen[k]
			if l <= 1e-12 {
				continue
			}
			ex := pts[k+1][0] - pts[k][0]
			ey := pts[k+1][1] - pts[k][1]
			ix := out[k+1][0] - out[k][0]
			iy := out[k+1][1] - out[k][1]
			if ix*ex+iy*ey <= 0.15*l*l {
				dist[k] *= 0.65
				dist[k+1] *= 0.65
				capDist[k] = math.Min(capDist[k], dist[k])
				capDist[k+1] = math.Min(capDist[k+1], dist[k+1])
				changed = true
			}
		}
		for i := 0; i < nSeg; i++ {
			for j := i + 2; j < nSeg; j++ {
				if segmentsProperlyIntersect2D(out[i], out[i+1], out[j], out[j+1]) {
					dist[i] *= 0.65
					dist[i+1] *= 0.65
					dist[j] *= 0.65
					dist[j+1] *= 0.65
					capDist[i] = math.Min(capDist[i], dist[i])
					capDist[i+1] = math.Min(capDist[i+1], dist[i+1])
					capDist[j] = math.Min(capDist[j], dist[j])
					capDist[j+1] = math.Min(capDist[j+1], dist[j+1])
					changed = true
				}
			}
		}
		if !changed {
			break
		}
		smoothOpenDist(6)
	}
	return out
}

// InsetClosedRingYZ offsets a 3D ring lying in a constant-X (Y, Z) plane inward
// around (centerY, centerZ) by wall thickness thick.
func InsetClosedRingYZ(outer []math3d.Vec3, centerY, centerZ, thick float64) []math3d.Vec3 {
	n := len(outer)
	if n == 0 {
		return nil
	}
	yz := make([][2]float64, n)
	for k, p := range outer {
		yz[k] = [2]float64{p.Y - centerY, p.Z - centerZ}
	}
	inYZ := InsetClosedRing2D(yz, thick)
	inner := make([]math3d.Vec3, n)
	for k, p := range outer {
		inner[k] = math3d.Vec3{
			X: p.X,
			Y: centerY + inYZ[k][0],
			Z: centerZ + inYZ[k][1],
		}
	}
	return inner
}
