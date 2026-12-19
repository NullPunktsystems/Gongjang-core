package scene

import (
	"math"

	gjmesh "github.com/NullPunktsystems/Gongjang-core/pkg/geom/mesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func cross2D(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

// PolygonSignedArea2D computes the signed shoelace area of a closed 2D polygon.
func PolygonSignedArea2D(pts [][2]float64) float64 {
	n := len(pts)
	if n < 3 {
		return 0
	}
	var area2 float64
	for i := range n {
		j := i + 1
		if j == n {
			j = 0
		}
		area2 += pts[i][0]*pts[j][1] - pts[j][0]*pts[i][1]
	}
	return 0.5 * area2
}

func isSimpleConvexRing2D(pts [][2]float64, inwardSign float64) bool {
	n := len(pts)
	if n < 3 {
		return false
	}
	xChanges := 0
	prevDir := 0
	for k := range n {
		prev := k - 1
		if prev < 0 {
			prev = n - 1
		}
		kn := k + 1
		if kn == n {
			kn = 0
		}
		cr := cross2D(pts[prev], pts[k], pts[kn]) * inwardSign
		if cr <= 1e-12 {
			return false
		}
		dx := pts[kn][0] - pts[k][0]
		if dx > 1e-12 {
			if prevDir < 0 {
				xChanges++
			}
			prevDir = 1
		} else if dx < -1e-12 {
			if prevDir > 0 {
				xChanges++
			}
			prevDir = -1
		}
	}
	return xChanges <= 2
}

func fastSegmentsProperlyIntersect2D(a, b, c, d [2]float64) bool {
	d1 := cross2D(a, b, c)
	d2 := cross2D(a, b, d)
	if !((d1 > 1e-12 && d2 < -1e-12) || (d1 < -1e-12 && d2 > 1e-12)) {
		return false
	}
	d3 := cross2D(c, d, a)
	d4 := cross2D(c, d, b)
	return (d3 > 1e-12 && d4 < -1e-12) || (d3 < -1e-12 && d4 > 1e-12)
}

// InsetClosedRing2D offsets a closed 2D contour inward by wall thickness using
// clamped corner miters (<= 1.5x thickness) plus edge-length and
// self-intersection relaxation. Simple convex rings fast-path in O(N) instead
// of running O(N^2) pairwise segment intersection checks.
func InsetClosedRing2D(pts [][2]float64, thick float64) [][2]float64 {
	n := len(pts)
	out := make([][2]float64, n)
	copy(out, pts)
	if n < 3 || math.IsNaN(thick) || math.IsInf(thick, 0) || thick <= 1e-9 {
		return out
	}
	var area2, cx, cy float64
	minX, maxX := pts[0][0], pts[0][0]
	minY, maxY := pts[0][1], pts[0][1]
	for k := range n {
		p := pts[k]
		if math.IsNaN(p[0]) || math.IsInf(p[0], 0) || math.IsNaN(p[1]) || math.IsInf(p[1], 0) {
			return out
		}
		cx += p[0]
		cy += p[1]
		if p[0] < minX {
			minX = p[0]
		}
		if p[0] > maxX {
			maxX = p[0]
		}
		if p[1] < minY {
			minY = p[1]
		}
		if p[1] > maxY {
			maxY = p[1]
		}
		kn := k + 1
		if kn == n {
			kn = 0
		}
		area2 += p[0]*pts[kn][1] - pts[kn][0]*p[1]
	}
	if math.Abs(area2) <= 1e-12 {
		return out
	}
	inwardSign := 1.0
	if area2 < 0 {
		inwardSign = -1.0
	}
	cx /= float64(n)
	cy /= float64(n)

	slab := make([]float64, n*6)
	edgeLen := slab[0:n]
	edgeNX := slab[n : 2*n]
	edgeNY := slab[2*n : 3*n]
	bisX := slab[3*n : 4*n]
	bisY := slab[4*n : 5*n]
	dist := slab[5*n : 6*n]

	for k := range n {
		kn := k + 1
		if kn == n {
			kn = 0
		}
		ex := pts[kn][0] - pts[k][0]
		ey := pts[kn][1] - pts[k][1]
		l := math.Sqrt(ex*ex + ey*ey)
		edgeLen[k] = l
		if l > 1e-12 {
			invL := 1.0 / l
			edgeNX[k] = -inwardSign * ey * invL
			edgeNY[k] = inwardSign * ex * invL
		}
	}

	const maxMiterRatio = 1.5
	const smoothCosHalf = 0.9659258262890683
	allSmooth := true
	maxCurvRatio := 0.0
	for k := range n {
		prev := k - 1
		if prev < 0 {
			prev = n - 1
		}
		bx := edgeNX[prev] + edgeNX[k]
		by := edgeNY[prev] + edgeNY[k]
		bLen := math.Sqrt(bx*bx + by*by)
		miter := 1.0
		denom := 1.0
		if bLen > 1e-9 {
			invB := 1.0 / bLen
			bx *= invB
			by *= invB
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
		omd2 := 1.0 - denom*denom
		if omd2 > 0 {
			sinHalf := math.Sqrt(omd2)
			if sinHalf > 1e-4 {
				minEdge := min(edgeLen[prev], edgeLen[k])
				if minEdge > 1e-9 {
					kn := k + 1
					if kn == n {
						kn = 0
					}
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
		}
		dx, dy := pts[k][0]-cx, pts[k][1]-cy
		rad := math.Sqrt(dx*dx + dy*dy)
		if rad > 1e-6 && d > rad*0.35 {
			d = rad * 0.35
		}
		if d < 0 {
			d = 0
		}
		dist[k] = d
	}

	halfW := 0.5 * (maxX - minX)
	halfH := 0.5 * (maxY - minY)
	if allSmooth && maxCurvRatio > 0.45 && halfW > 1e-4 && halfH > 1e-4 {
		alpha := min((maxCurvRatio-0.45)/0.55, 1.0)
		rx := min(thick/halfW, 0.35)
		ry := min(thick/halfH, 0.35)
		scaleX := 1.0 - rx
		scaleY := 1.0 - ry
		if alpha >= 1.0-1e-6 {
			for k := range n {
				out[k] = [2]float64{
					cx + (pts[k][0]-cx)*scaleX,
					cy + (pts[k][1]-cy)*scaleY,
				}
			}
			return out
		}
		for k := range n {
			affX := cx + (pts[k][0]-cx)*scaleX
			affY := cy + (pts[k][1]-cy)*scaleY
			parX := pts[k][0] + bisX[k]*dist[k]
			parY := pts[k][1] + bisY[k]*dist[k]
			out[k] = [2]float64{
				(1.0-alpha)*parX + alpha*affX,
				(1.0-alpha)*parY + alpha*affY,
			}
		}
		if PolygonSignedArea2D(out)*area2 > 0 {
			return out
		}
	}

	var eMinX, eMaxX, eMinY, eMaxY []float64
	for range 12 {
		for k := range n {
			out[k] = [2]float64{
				pts[k][0] + bisX[k]*dist[k],
				pts[k][1] + bisY[k]*dist[k],
			}
		}
		changed := false
		for k := range n {
			kn := k + 1
			if kn == n {
				kn = 0
			}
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
		if !isSimpleConvexRing2D(out, inwardSign) {
			if eMinX == nil {
				bb := make([]float64, n*4)
				eMinX = bb[0:n]
				eMaxX = bb[n : 2*n]
				eMinY = bb[2*n : 3*n]
				eMaxY = bb[3*n : 4*n]
			}
			for i := range n {
				in := i + 1
				if in == n {
					in = 0
				}
				ax, ay := out[i][0], out[i][1]
				bx, by := out[in][0], out[in][1]
				eMinX[i], eMaxX[i] = min(ax, bx), max(ax, bx)
				eMinY[i], eMaxY[i] = min(ay, by), max(ay, by)
			}
			for i := range n {
				in := i + 1
				if in == n {
					in = 0
				}
				ax0, ax1, ay0, ay1 := eMinX[i]-1e-9, eMaxX[i]+1e-9, eMinY[i]-1e-9, eMaxY[i]+1e-9
				for j := i + 2; j < n; j++ {
					if i == 0 && j == n-1 {
						continue
					}
					if ax1 < eMinX[j] || eMaxX[j] < ax0 || ay1 < eMinY[j] || eMaxY[j] < ay0 {
						continue
					}
					jn := j + 1
					if jn == n {
						jn = 0
					}
					if fastSegmentsProperlyIntersect2D(out[i], out[in], out[j], out[jn]) {
						dist[i] *= 0.5
						dist[in] *= 0.5
						dist[j] *= 0.5
						dist[jn] *= 0.5
						changed = true
					}
				}
			}
		}
		if !changed {
			break
		}
	}

	if PolygonSignedArea2D(out)*area2 <= 0 {
		for k := range n {
			out[k] = [2]float64{
				pts[k][0] + (cx-pts[k][0])*0.15,
				pts[k][1] + (cy-pts[k][1])*0.15,
			}
		}
	}
	return out
}

// InsetOpenArc2D offsets an open 2D arc inward using clamped-miter offsets
// while keeping open endpoints flush on their radial rims.
func InsetOpenArc2D(pts [][2]float64, thick float64) [][2]float64 {
	return gjmesh.InsetOpenArc2D(pts, thick)
}

// InsetClosedRingYZ offsets a closed 3D YZ-plane ring inward by thick while
// preserving each vertex's X station coordinate.
func InsetClosedRingYZ(outer []math3d.Vec3, thick float64) []math3d.Vec3 {
	n := len(outer)
	if n < 3 {
		return append([]math3d.Vec3(nil), outer...)
	}
	yz := make([][2]float64, n)
	for k, p := range outer {
		yz[k] = [2]float64{p.Y, p.Z}
	}
	inYZ := InsetClosedRing2D(yz, thick)
	inner := make([]math3d.Vec3, n)
	for k := range outer {
		inner[k] = math3d.Vec3{X: outer[k].X, Y: inYZ[k][0], Z: inYZ[k][1]}
	}
	return inner
}
