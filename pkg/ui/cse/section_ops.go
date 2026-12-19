package cse

import (
	"math"
	"strconv"
	"strings"
)

// InsertVertexOnEdge inserts a vertex on edge edgeIdx (connecting edgeIdx to
// edgeIdx+1 mod n) at parameter t in [0.05, 0.95], honoring xMirror (SYM Y)
// and yMirror (SYM Z) symmetry by also inserting mirrored vertices on the
// corresponding mirrored edges. It returns the updated Section and the sorted
// indices of all newly inserted vertices.
func InsertVertexOnEdge(sec Section, edgeIdx int, t float64, xMirror, yMirror bool) (Section, []int) {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return insertVertexOnEdgeWithCount(sec, edgeIdx, t, xMirror, yMirror, vertCount)
}

func insertVertexOnEdgeWithCount(sec Section, edgeIdx int, t float64, xMirror, yMirror bool, vertCount int) (Section, []int) {
	out := sec.Clone()
	axisY := sec.OffsetY
	bakeContourTransform(&out, sec, vertCount)
	n := len(out.ContourYZ)
	maxEdge := n - 1
	if out.OpenLoop {
		maxEdge = n - 2
	}
	if n < 3 || edgeIdx < 0 || edgeIdx > maxEdge {
		return out, nil
	}
	t = clampF64(t, 0.05, 0.95)
	inserts := make(map[int][2]float64, 4)
	addEdgeInsertWithMirrors(out, axisY, edgeIdx, t, xMirror, yMirror, inserts)
	return applyEdgeInserts(out, inserts)
}

// SubdivideSelectedEdges subdivides edges implied by selected vertices:
//   - If 2+ adjacent vertices are selected, every edge connecting two selected
//     vertices is subdivided at its midpoint.
//   - Otherwise, if 1+ vertices are selected, the edge following each selected
//     vertex is subdivided at its midpoint.
//   - If selected is empty, the longest contour edge is subdivided.
//
// SYM Y (xMirror) and SYM Z (yMirror) mirroring are honored.
func SubdivideSelectedEdges(sec Section, selected []int, xMirror, yMirror bool) (Section, []int) {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return subdivideSelectedEdgesWithCount(sec, selected, xMirror, yMirror, vertCount)
}

func subdivideSelectedEdgesWithCount(sec Section, selected []int, xMirror, yMirror bool, vertCount int) (Section, []int) {
	out := sec.Clone()
	axisY := sec.OffsetY
	bakeContourTransform(&out, sec, vertCount)
	n := len(out.ContourYZ)
	if n < 3 {
		return out, nil
	}
	nEdges := n
	if out.OpenLoop {
		nEdges = n - 1
	}

	valid := filterSortedIndices(selected, n)
	var targetEdges []int
	if len(valid) >= 2 {
		selSet := make(map[int]bool, len(valid))
		for _, idx := range valid {
			selSet[idx] = true
		}
		for eIdx := 0; eIdx < nEdges; eIdx++ {
			next := (eIdx + 1) % n
			if selSet[eIdx] && selSet[next] {
				targetEdges = append(targetEdges, eIdx)
			}
		}
	}
	if len(targetEdges) == 0 && len(valid) >= 1 {
		for _, idx := range valid {
			eIdx := idx
			if out.OpenLoop && eIdx >= n-1 {
				eIdx = n - 2
			}
			targetEdges = append(targetEdges, eIdx)
		}
	}
	if len(targetEdges) == 0 {
		bestEdge := 0
		bestLen := -1.0
		for eIdx := 0; eIdx < nEdges; eIdx++ {
			p0 := out.ContourYZ[eIdx]
			p1 := out.ContourYZ[(eIdx+1)%n]
			d := math.Hypot(p1[0]-p0[0], p1[1]-p0[1])
			if d > bestLen {
				bestLen = d
				bestEdge = eIdx
			}
		}
		targetEdges = []int{bestEdge}
	}

	inserts := make(map[int][2]float64, len(targetEdges)*2)
	for _, eIdx := range targetEdges {
		addEdgeInsertWithMirrors(out, axisY, eIdx, 0.5, xMirror, yMirror, inserts)
	}
	return applyEdgeInserts(out, inserts)
}

func addEdgeInsertWithMirrors(sec Section, axisY float64, edgeIdx int, t float64, xMirror, yMirror bool, inserts map[int][2]float64) {
	pts := sec.ContourYZ
	open := sec.OpenLoop
	n := len(pts)
	i := edgeIdx
	j := (edgeIdx + 1) % n
	p0, p1 := pts[i], pts[j]
	var newPt [2]float64
	if sec.SmoothContour {
		if bp0, bc1, bc2, bp1, ok := SegmentBezier(sec, edgeIdx); ok {
			newPt = EvalCubicBezier(bp0, bc1, bc2, bp1, t)
		} else {
			newPt = sanitizePoint([2]float64{p0[0] + t*(p1[0]-p0[0]), p0[1] + t*(p1[1]-p0[1])})
		}
	} else {
		newPt = [2]float64{
			clampF64(p0[0]+t*(p1[0]-p0[0]), -MaxCoordM, MaxCoordM),
			clampF64(p0[1]+t*(p1[1]-p0[1]), -MaxCoordM, MaxCoordM),
		}
	}
	if _, exists := inserts[edgeIdx]; !exists {
		inserts[edgeIdx] = newPt
	}
	if !xMirror && !yMirror {
		return
	}

	mpI := captureMirrorPartners(pts, i, axisY)
	mpJ := captureMirrorPartners(pts, j, axisY)

	mirrorIdxX := func(idx int, mp MirrorPartners) int {
		if mp.IsCenterY {
			return idx
		}
		return mp.XIdx
	}
	mirrorIdxY := func(idx int, mp MirrorPartners) int {
		if mp.IsCenterZ {
			return idx
		}
		return mp.YIdx
	}
	mirrorIdxXY := func(idx int, mp MirrorPartners) int {
		if mp.IsCenterY && mp.IsCenterZ {
			return idx
		}
		if mp.IsCenterY {
			return mp.YIdx
		}
		if mp.IsCenterZ {
			return mp.XIdx
		}
		return mp.XYIdx
	}

	tryMirror := func(mi, mj int, targetPt [2]float64) {
		if mi < 0 || mj < 0 || mi == mj {
			return
		}
		me, ok := findEdgeIndex(mi, mj, n, open)
		if !ok || me == edgeIdx {
			return
		}
		if _, exists := inserts[me]; !exists {
			inserts[me] = [2]float64{
				clampF64(targetPt[0], -MaxCoordM, MaxCoordM),
				clampF64(targetPt[1], -MaxCoordM, MaxCoordM),
			}
		}
	}

	mirrorY := 2*axisY - newPt[0]
	if xMirror {
		tryMirror(mirrorIdxX(i, mpI), mirrorIdxX(j, mpJ), [2]float64{mirrorY, newPt[1]})
	}
	if yMirror {
		tryMirror(mirrorIdxY(i, mpI), mirrorIdxY(j, mpJ), [2]float64{newPt[0], -newPt[1]})
	}
	if xMirror && yMirror {
		tryMirror(mirrorIdxXY(i, mpI), mirrorIdxXY(j, mpJ), [2]float64{mirrorY, -newPt[1]})
	}
}

func findEdgeIndex(a, b, n int, open bool) (int, bool) {
	if a < 0 || b < 0 || a >= n || b >= n {
		return -1, false
	}
	if (a+1)%n == b {
		if open && a == n-1 {
			return -1, false
		}
		return a, true
	}
	if (b+1)%n == a {
		if open && b == n-1 {
			return -1, false
		}
		return b, true
	}
	return -1, false
}

func applyEdgeInserts(out Section, inserts map[int][2]float64) (Section, []int) {
	if len(inserts) == 0 {
		return out, nil
	}
	n := len(out.ContourYZ)
	nextPts := make([][2]float64, 0, n+len(inserts))
	insertedIdx := make([]int, 0, len(inserts))
	for i := 0; i < n; i++ {
		nextPts = append(nextPts, out.ContourYZ[i])
		if pt, ok := inserts[i]; ok {
			insertedIdx = append(insertedIdx, len(nextPts))
			nextPts = append(nextPts, pt)
		}
	}
	out.ContourYZ = nextPts
	out.VertexMeta = insertVertexMetaOnEdges(out.VertexMeta, n, inserts)
	recomputeSectionBounds(&out)
	return out, insertedIdx
}

// NudgeVerticesMirrored translates selected contour vertices by (dy, dz) in meters,
// clamping coordinates to +-MaxCoordM and mirroring unselected symmetry partners
// when xMirror (SYM Y) or yMirror (SYM Z) is active.
func NudgeVerticesMirrored(sec Section, selected []int, dy, dz float64, xMirror, yMirror bool) Section {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return nudgeVerticesMirroredWithCount(sec, selected, dy, dz, xMirror, yMirror, vertCount)
}

func nudgeVerticesMirroredWithCount(sec Section, selected []int, dy, dz float64, xMirror, yMirror bool, vertCount int) Section {
	if len(selected) == 0 || (dy == 0 && dz == 0) {
		return sec.Clone()
	}
	pts := ContourPoints(sec, vertCount)
	valid := filterSortedIndices(selected, len(pts))
	if len(valid) == 0 {
		return sec.Clone()
	}
	partners := make(map[int]MirrorPartners, len(valid))
	for _, idx := range valid {
		partners[idx] = captureMirrorPartners(pts, idx, sec.OffsetY)
	}
	anchor := valid[0]
	targetY := pts[anchor][0] + dy
	targetZ := pts[anchor][1] + dz
	return ApplyMultiVertexDrag(sec, anchor, valid, pts, targetY, targetZ, xMirror, yMirror, partners)
}

// BlendBetweenNeighbors interpolates sec's contour and transform smoothly between
// prev and next stations weighted by sec.StationX's longitudinal position.
func BlendBetweenNeighbors(sec, prev, next Section) Section {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return blendBetweenNeighborsWithCount(sec, prev, next, vertCount)
}

func blendBetweenNeighborsWithCount(sec, prev, next Section, vertCount int) Section {
	out := sec.Clone()
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	n := len(out.ContourYZ)
	if n < 3 {
		n = vertCount
	}
	t := 0.5
	if span := next.StationX - prev.StationX; span > 1e-6 {
		t = clampF64((sec.StationX-prev.StationX)/span, 0.0, 1.0)
	}

	out.CenterZ = prev.CenterZ*(1-t) + next.CenterZ*t
	if prev.ExpTop > 0 && next.ExpTop > 0 {
		out.ExpTop = prev.ExpTop*(1-t) + next.ExpTop*t
	}
	if prev.ExpBot > 0 && next.ExpBot > 0 {
		out.ExpBot = prev.ExpBot*(1-t) + next.ExpBot*t
	}

	open, startDeg, endDeg := out.EffectiveOpenArc()
	blended := make([][2]float64, n)
	startRad := startDeg * math.Pi / 180.0
	endRad := endDeg * math.Pi / 180.0
	for i := 0; i < n; i++ {
		var th float64
		if open {
			th = startRad + (endRad-startRad)*float64(i)/float64(n-1)
		} else {
			th = 2.0 * math.Pi * float64(i) / float64(n)
		}
		py, pz := EvaluatePoint(prev, th)
		ny, nz := EvaluatePoint(next, th)
		blended[i] = [2]float64{
			clampF64(py*(1-t)+ny*t, -MaxCoordM, MaxCoordM),
			clampF64(pz*(1-t)+nz*t, -MaxCoordM, MaxCoordM),
		}
	}
	out.ContourYZ = blended
	out.RotateDeg = 0
	out.OffsetY = 0
	recomputeSectionBounds(&out)
	return out
}

// parseCoordMeters parses a coordinate string in meters, supporting optional
// mm, cm, m, in, and ft suffixes.
func parseCoordMeters(raw string) (float64, bool) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return 0, false
	}
	scale := 1.0
	switch {
	case strings.HasSuffix(s, "mm"):
		scale = 0.001
		s = strings.TrimSpace(strings.TrimSuffix(s, "mm"))
	case strings.HasSuffix(s, "cm"):
		scale = 0.01
		s = strings.TrimSpace(strings.TrimSuffix(s, "cm"))
	case strings.HasSuffix(s, "in"):
		scale = 0.0254
		s = strings.TrimSpace(strings.TrimSuffix(s, "in"))
	case strings.HasSuffix(s, "ft"):
		scale = 0.3048
		s = strings.TrimSpace(strings.TrimSuffix(s, "ft"))
	case strings.HasSuffix(s, "m"):
		scale = 1.0
		s = strings.TrimSpace(strings.TrimSuffix(s, "m"))
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return clampF64(v*scale, -MaxCoordM, MaxCoordM), true
}

func signPow(x, p float64) float64 {
	if x < 0 {
		return -math.Pow(-x, p)
	}
	return math.Pow(x, p)
}

func clampF64(v, lo, hi float64) float64 {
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

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
