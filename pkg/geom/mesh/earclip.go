package mesh

import "math"

func isFinite2D(p [2]float64) bool {
	return !math.IsNaN(p[0]) && !math.IsInf(p[0], 0) &&
		!math.IsNaN(p[1]) && !math.IsInf(p[1], 0)
}

// PolygonSignedArea2D returns twice the signed area of a 2D polygon.
// Positive area indicates counter-clockwise winding.
func PolygonSignedArea2D(pts [][2]float64) float64 {
	n := len(pts)
	if n < 3 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		if !isFinite2D(pts[i]) {
			return 0
		}
		j := (i + 1) % n
		sum += pts[i][0]*pts[j][1] - pts[j][0]*pts[i][1]
	}
	return sum
}

func cross2D(a, b, c [2]float64) float64 {
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

func distSq2D(a, b [2]float64) float64 {
	dx := a[0] - b[0]
	dy := a[1] - b[1]
	return dx*dx + dy*dy
}

func pointInTriCCW2D(p, a, b, c [2]float64, eps float64) bool {
	return cross2D(a, b, p) >= -eps &&
		cross2D(b, c, p) >= -eps &&
		cross2D(c, a, p) >= -eps
}

// EarClip2D triangulates an arbitrary simple (convex or concave) 2D polygon
// using deterministic ear-clipping. Every returned triangle [a, b, c]
// references indices into pts and is guaranteed CCW (positive 2D cross product).
// Returns nil for degenerate, <3-vertex, or non-finite polygons.
func EarClip2D(pts [][2]float64) [][3]int {
	n := len(pts)
	if n < 3 {
		return nil
	}
	for _, p := range pts {
		if !isFinite2D(p) {
			return nil
		}
	}

	const dupEpsSq = 1e-16
	idx := make([]int, 0, n)
	for i := 0; i < n; i++ {
		if len(idx) > 0 && distSq2D(pts[i], pts[idx[len(idx)-1]]) <= dupEpsSq {
			continue
		}
		idx = append(idx, i)
	}
	for len(idx) > 2 && distSq2D(pts[idx[0]], pts[idx[len(idx)-1]]) <= dupEpsSq {
		idx = idx[:len(idx)-1]
	}
	if len(idx) < 3 {
		return nil
	}

	var area2 float64
	for i := 0; i < len(idx); i++ {
		a := pts[idx[i]]
		b := pts[idx[(i+1)%len(idx)]]
		area2 += a[0]*b[1] - b[0]*a[1]
	}
	if math.Abs(area2) <= 1e-14 {
		return nil
	}
	if area2 < 0 {
		for l, r := 0, len(idx)-1; l < r; l, r = l+1, r-1 {
			idx[l], idx[r] = idx[r], idx[l]
		}
	}

	const relEps = 1e-12
	areaEps := math.Abs(area2) * relEps

	tris := make([][3]int, 0, len(idx)-2)

	// Track reflex vertices (cross2D <= areaEps). A convex vertex of a simple
	// polygon cannot lie strictly inside another ear triangle, so testing only
	// reflex vertices avoids O(N^3) scans on convex and mostly-convex loops.
	reflex := make([]int, 0, len(idx))
	refreshReflex := func() {
		reflex = reflex[:0]
		m := len(idx)
		for k := 0; k < m; k++ {
			a := pts[idx[(k-1+m)%m]]
			b := pts[idx[k]]
			c := pts[idx[(k+1)%m]]
			if cross2D(a, b, c) <= areaEps {
				reflex = append(reflex, idx[k])
			}
		}
	}
	refreshReflex()

	isEar := func(pos int, allowCollinear bool, maxDiag float64) (bool, float64) {
		m := len(idx)
		prevIdx := idx[(pos-1+m)%m]
		currIdx := idx[pos]
		nextIdx := idx[(pos+1)%m]
		a, b, c := pts[prevIdx], pts[currIdx], pts[nextIdx]
		diagSq := distSq2D(a, c)
		if diagSq >= maxDiag {
			return false, 0
		}
		cr := cross2D(a, b, c)
		if allowCollinear {
			if cr < -areaEps {
				return false, 0
			}
		} else {
			if cr <= areaEps {
				return false, 0
			}
		}
		if len(reflex) > 0 {
			minX := min(a[0], min(b[0], c[0])) - 1e-9
			maxX := max(a[0], max(b[0], c[0])) + 1e-9
			minY := min(a[1], min(b[1], c[1])) - 1e-9
			maxY := max(a[1], max(b[1], c[1])) + 1e-9
			for _, vIdx := range reflex {
				if vIdx == prevIdx || vIdx == currIdx || vIdx == nextIdx {
					continue
				}
				p := pts[vIdx]
				if p[0] < minX || p[0] > maxX || p[1] < minY || p[1] > maxY {
					continue
				}
				if distSq2D(p, a) <= dupEpsSq || distSq2D(p, b) <= dupEpsSq || distSq2D(p, c) <= dupEpsSq {
					continue
				}
				if pointInTriCCW2D(p, a, b, c, areaEps) {
					return false, 0
				}
			}
		}
		return true, diagSq
	}

	for len(idx) > 3 {
		bestPos := -1
		bestDiag := math.Inf(1)

		// Pass 1: strictly convex empty ear with shortest closing diagonal.
		for i := 0; i < len(idx); i++ {
			if ok, diagSq := isEar(i, false, bestDiag); ok {
				bestDiag = diagSq
				bestPos = i
			}
		}

		// Pass 2: allow collinear ears along straight polygon edges.
		if bestPos < 0 {
			for i := 0; i < len(idx); i++ {
				if ok, diagSq := isEar(i, true, bestDiag); ok {
					bestDiag = diagSq
					bestPos = i
				}
			}
		}

		// Pass 3: fallback for near-degenerate/self-touching contours.
		if bestPos < 0 {
			bestCross := -math.Inf(1)
			m := len(idx)
			for i := 0; i < m; i++ {
				a := pts[idx[(i-1+m)%m]]
				b := pts[idx[i]]
				c := pts[idx[(i+1)%m]]
				if cr := cross2D(a, b, c); cr > bestCross {
					bestCross = cr
					bestPos = i
				}
			}
		}
		if bestPos < 0 {
			break
		}

		m := len(idx)
		prevIdx := idx[(bestPos-1+m)%m]
		currIdx := idx[bestPos]
		nextIdx := idx[(bestPos+1)%m]
		if cross2D(pts[prevIdx], pts[currIdx], pts[nextIdx]) > 1e-14 {
			tris = append(tris, [3]int{prevIdx, currIdx, nextIdx})
		}
		idx = append(idx[:bestPos], idx[bestPos+1:]...)
		if len(reflex) > 0 {
			refreshReflex()
		}
	}

	if len(idx) == 3 {
		if cross2D(pts[idx[0]], pts[idx[1]], pts[idx[2]]) > 1e-14 {
			tris = append(tris, [3]int{idx[0], idx[1], idx[2]})
		}
	}
	return tris
}
