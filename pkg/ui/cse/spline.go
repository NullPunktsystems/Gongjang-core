package cse

import (
	"math"
	"sort"
)

// ContourVertexMeta stores per-vertex curve continuity and cubic Bezier tangent
// handle metadata aligned by index with Section.ContourYZ.
// All fields have backward-compatible zero values: smooth auto-Catmull-Rom
// tangents when Section.SmoothContour is true, and piecewise-linear polylines
// when Section.SmoothContour is false.
type ContourVertexMeta struct {
	// HardCorner marks a sharp chine crease (C0 discontinuity) at this vertex.
	HardCorner bool `json:"hard_corner,omitempty"`
	// HasInTangent reports whether TangentIn holds an explicit incoming handle offset.
	HasInTangent bool `json:"has_in_tangent,omitempty"`
	// HasOutTangent reports whether TangentOut holds an explicit outgoing handle offset.
	HasOutTangent bool `json:"has_out_tangent,omitempty"`
	// TangentIn is the incoming cubic Bezier handle offset (dY, dZ) relative to
	// vertex i, so the incoming control point is P_i + TangentIn.
	TangentIn [2]float64 `json:"tangent_in,omitempty"`
	// TangentOut is the outgoing cubic Bezier handle offset (dY, dZ) relative to
	// vertex i, so the outgoing control point is P_i + TangentOut.
	TangentOut [2]float64 `json:"tangent_out,omitempty"`
}

func cloneVertexMeta(src []ContourVertexMeta) []ContourVertexMeta {
	if len(src) == 0 {
		return nil
	}
	cp := make([]ContourVertexMeta, len(src))
	copy(cp, src)
	return cp
}

func vertexMetaAt(s Section, idx int) ContourVertexMeta {
	if idx < 0 || idx >= len(s.VertexMeta) {
		return ContourVertexMeta{}
	}
	return s.VertexMeta[idx]
}

func ensureVertexMeta(s *Section) {
	n := len(s.ContourYZ)
	if n == 0 {
		s.VertexMeta = nil
		return
	}
	if len(s.VertexMeta) == n {
		return
	}
	next := make([]ContourVertexMeta, n)
	copy(next, s.VertexMeta)
	s.VertexMeta = next
}

func sanitizeOffset(off [2]float64) [2]float64 {
	y := off[0]
	z := off[1]
	if math.IsNaN(y) || math.IsInf(y, 0) {
		y = 0
	}
	if math.IsNaN(z) || math.IsInf(z, 0) {
		z = 0
	}
	return [2]float64{
		clampF64(y, -MaxCoordM, MaxCoordM),
		clampF64(z, -MaxCoordM, MaxCoordM),
	}
}

func sanitizePoint(pt [2]float64) [2]float64 {
	y := pt[0]
	z := pt[1]
	if math.IsNaN(y) || math.IsInf(y, 0) {
		y = 0
	}
	if math.IsNaN(z) || math.IsInf(z, 0) {
		z = 0
	}
	return [2]float64{
		clampF64(y, -MaxCoordM, MaxCoordM),
		clampF64(z, -MaxCoordM, MaxCoordM),
	}
}

// EvalCubicBezier evaluates the 2D cubic Bezier curve defined by endpoints p0, p1
// and control points c1, c2 at parameter t clamped to [0, 1].
func EvalCubicBezier(p0, c1, c2, p1 [2]float64, t float64) [2]float64 {
	t = clampF64(t, 0, 1)
	u := 1.0 - t
	u2 := u * u
	t2 := t * t
	b0 := u2 * u
	b1 := 3.0 * u2 * t
	b2 := 3.0 * u * t2
	b3 := t2 * t
	return sanitizePoint([2]float64{
		b0*p0[0] + b1*c1[0] + b2*c2[0] + b3*p1[0],
		b0*p0[1] + b1*c1[1] + b2*c2[1] + b3*p1[1],
	})
}

// EffectiveTangents returns the incoming and outgoing cubic Bezier handle offsets
// (dY, dZ) in local ContourYZ coordinates for vertex idx.
// Smooth vertices without explicit handles receive chord-clamped Catmull-Rom
// tangents; HardCorner vertices without explicit handles receive straight-chord
// tangents to produce crisp C0 chine creases.
func EffectiveTangents(sec Section, idx int) (inOff, outOff [2]float64) {
	n := len(sec.ContourYZ)
	if n < 3 || idx < 0 || idx >= n {
		return [2]float64{}, [2]float64{}
	}
	cur := sanitizePoint(sec.ContourYZ[idx])
	hasPrev := !sec.OpenLoop || idx > 0
	hasNext := !sec.OpenLoop || idx < n-1

	var prev, next [2]float64
	if hasPrev {
		prev = sanitizePoint(sec.ContourYZ[(idx-1+n)%n])
	}
	if hasNext {
		next = sanitizePoint(sec.ContourYZ[(idx+1)%n])
	}

	meta := vertexMetaAt(sec, idx)

	// Compute automatic handles first.
	var autoIn, autoOut [2]float64
	if meta.HardCorner {
		if hasPrev {
			autoIn = [2]float64{(prev[0] - cur[0]) / 3.0, (prev[1] - cur[1]) / 3.0}
		}
		if hasNext {
			autoOut = [2]float64{(next[0] - cur[0]) / 3.0, (next[1] - cur[1]) / 3.0}
		}
	} else if hasPrev && hasNext {
		// Standard Catmull-Rom tangent (next - prev)/6, clamped to 0.45*chord
		// on each side to preserve G1 collinearity without overshoot loops.
		vx := (next[0] - prev[0]) / 6.0
		vy := (next[1] - prev[1]) / 6.0
		vLen := math.Hypot(vx, vy)
		if vLen > 1e-12 {
			dPrev := math.Hypot(cur[0]-prev[0], cur[1]-prev[1])
			dNext := math.Hypot(next[0]-cur[0], next[1]-cur[1])
			inLen := math.Min(vLen, 0.45*dPrev)
			outLen := math.Min(vLen, 0.45*dNext)
			ux, uy := vx/vLen, vy/vLen
			autoIn = [2]float64{-ux * inLen, -uy * inLen}
			autoOut = [2]float64{ux * outLen, uy * outLen}
		}
	} else if hasNext {
		autoOut = [2]float64{(next[0] - cur[0]) / 3.0, (next[1] - cur[1]) / 3.0}
	} else if hasPrev {
		autoIn = [2]float64{(prev[0] - cur[0]) / 3.0, (prev[1] - cur[1]) / 3.0}
	}

	inOff = autoIn
	outOff = autoOut
	if meta.HasInTangent {
		inOff = sanitizeOffset(meta.TangentIn)
	}
	if meta.HasOutTangent {
		outOff = sanitizeOffset(meta.TangentOut)
	}
	return inOff, outOff
}

// SegmentBezier returns the transformed world (Y, Z) cubic Bezier control points
// (p0, c1, c2, p1) for contour segment segIdx connecting vertex segIdx to
// (segIdx+1)%len(ContourYZ). When sec.SmoothContour is false, c1 and c2 lie
// strictly at the 1/3 and 2/3 chord points (exact straight segment).
func SegmentBezier(sec Section, segIdx int) (p0, c1, c2, p1 [2]float64, ok bool) {
	n := len(sec.ContourYZ)
	if n < 3 {
		return p0, c1, c2, p1, false
	}
	maxSeg := n - 1
	if sec.OpenLoop {
		maxSeg = n - 2
	}
	if segIdx < 0 || segIdx > maxSeg {
		return p0, c1, c2, p1, false
	}
	i0 := segIdx
	i1 := (segIdx + 1) % n
	lp0 := sanitizePoint(sec.ContourYZ[i0])
	lp1 := sanitizePoint(sec.ContourYZ[i1])

	var lc1, lc2 [2]float64
	if sec.SmoothContour {
		_, out0 := EffectiveTangents(sec, i0)
		in1, _ := EffectiveTangents(sec, i1)
		lc1 = sanitizePoint([2]float64{lp0[0] + out0[0], lp0[1] + out0[1]})
		lc2 = sanitizePoint([2]float64{lp1[0] + in1[0], lp1[1] + in1[1]})
	} else {
		lc1 = [2]float64{lp0[0] + (lp1[0]-lp0[0])/3.0, lp0[1] + (lp1[1]-lp0[1])/3.0}
		lc2 = [2]float64{lp0[0] + 2.0*(lp1[0]-lp0[0])/3.0, lp0[1] + 2.0*(lp1[1]-lp0[1])/3.0}
	}

	y0, z0 := applyTransformYZ(sec, lp0[0], lp0[1])
	cy1, cz1 := applyTransformYZ(sec, lc1[0], lc1[1])
	cy2, cz2 := applyTransformYZ(sec, lc2[0], lc2[1])
	y1, z1 := applyTransformYZ(sec, lp1[0], lp1[1])
	return sanitizePoint([2]float64{y0, z0}),
		sanitizePoint([2]float64{cy1, cz1}),
		sanitizePoint([2]float64{cy2, cz2}),
		sanitizePoint([2]float64{y1, z1}),
		true
}

// SampleContour evaluates the section contour deterministically into n points
// in transformed (Y, Z) coordinates. When s.SmoothContour is true, smooth
// segments are sampled along their cubic Bezier curves while preserving every
// control vertex (including all HardCorner sharp chines) verbatim when
// n >= len(s.ContourYZ). All returned coordinates are guaranteed finite.
func (s Section) SampleContour(n int) [][2]float64 {
	pts, _ := s.SampleContourWithFlags(n)
	return pts
}

// SampleContour is the package-level helper equivalent to s.SampleContour(n).
func SampleContour(s Section, n int) [][2]float64 {
	return s.SampleContour(n)
}

// SampleContourWithFlags evaluates the section contour into n finite (Y, Z)
// points along with a parallel hardCorners slice marking exact sharp chine
// crease locations for downstream lofting and STEP/STL edge splitting.
func (s Section) SampleContourWithFlags(n int) ([][2]float64, []bool) {
	m := len(s.ContourYZ)
	if n <= 0 {
		if m >= 3 {
			if s.SmoothContour {
				n = max(64, m*4)
			} else {
				n = m
			}
		} else {
			n = DefaultVertexCount
		}
	}
	if n < 3 {
		n = 3
	}

	if m < 3 {
		pts := ContourPoints(s, n)
		for i := range pts {
			pts[i] = sanitizePoint(pts[i])
		}
		flags := make([]bool, len(pts))
		return pts, flags
	}

	// When n < m, build a dense lossless spline representation first, then
	// arc-length resample to n points.
	if n < m {
		dense := s.sampleLossless(max(m*4, 64))
		out := make([][2]float64, n)
		flags := make([]bool, n)
		tbl := newContourArcTable(dense, !s.OpenLoop)
		for i := 0; i < n; i++ {
			var frac float64
			if s.OpenLoop {
				frac = float64(i) / float64(n-1)
			} else {
				frac = float64(i) / float64(n)
			}
			y, z := tbl.sample(frac)
			out[i] = sanitizePoint([2]float64{y, z})
		}
		return out, flags
	}

	return s.sampleLosslessWithFlags(n)
}

func (s Section) sampleLossless(n int) [][2]float64 {
	pts, _ := s.sampleLosslessWithFlags(n)
	return pts
}

func (s Section) sampleLosslessWithFlags(n int) ([][2]float64, []bool) {
	m := len(s.ContourYZ)
	nSegs := m
	totalSegSamples := n
	if s.OpenLoop {
		nSegs = m - 1
		totalSegSamples = n - 1
	}

	type segSpec struct {
		p0, c1, c2, p1 [2]float64
		arcLen         float64
	}
	segs := make([]segSpec, nSegs)
	totalLen := 0.0
	for i := 0; i < nSegs; i++ {
		p0, c1, c2, p1, _ := SegmentBezier(s, i)
		segLen := estimateBezierArcLen(p0, c1, c2, p1, s.SmoothContour)
		segs[i] = segSpec{p0: p0, c1: c1, c2: c2, p1: p1, arcLen: segLen}
		totalLen += segLen
	}

	subdiv := apportionSubdivisions(nSegs, totalSegSamples, segsArcLens(segs, totalLen))

	out := make([][2]float64, 0, n)
	flags := make([]bool, 0, n)
	for i := 0; i < nSegs; i++ {
		k := subdiv[i]
		seg := segs[i]
		out = append(out, seg.p0)
		flags = append(flags, vertexMetaAt(s, i).HardCorner)
		for j := 1; j < k; j++ {
			t := float64(j) / float64(k)
			if s.SmoothContour {
				out = append(out, EvalCubicBezier(seg.p0, seg.c1, seg.c2, seg.p1, t))
			} else {
				out = append(out, sanitizePoint([2]float64{
					seg.p0[0] + t*(seg.p1[0]-seg.p0[0]),
					seg.p0[1] + t*(seg.p1[1]-seg.p0[1]),
				}))
			}
			flags = append(flags, false)
		}
	}
	if s.OpenLoop {
		last := segs[nSegs-1].p1
		out = append(out, last)
		flags = append(flags, vertexMetaAt(s, m-1).HardCorner)
	}
	return out, flags
}

func estimateBezierArcLen(p0, c1, c2, p1 [2]float64, smooth bool) float64 {
	if !smooth {
		return math.Hypot(p1[0]-p0[0], p1[1]-p0[1])
	}
	const steps = 6
	prev := p0
	sum := 0.0
	for i := 1; i <= steps; i++ {
		cur := EvalCubicBezier(p0, c1, c2, p1, float64(i)/float64(steps))
		sum += math.Hypot(cur[0]-prev[0], cur[1]-prev[1])
		prev = cur
	}
	return sum
}

func segsArcLens[T interface{ ~struct {
	p0, c1, c2, p1 [2]float64
	arcLen         float64
} }](segs []T, totalLen float64) []float64 {
	weights := make([]float64, len(segs))
	if totalLen <= 1e-12 {
		w := 1.0 / float64(max(1, len(segs)))
		for i := range weights {
			weights[i] = w
		}
		return weights
	}
	for i := range segs {
		s := struct {
			p0, c1, c2, p1 [2]float64
			arcLen         float64
		}(segs[i])
		weights[i] = s.arcLen / totalLen
	}
	return weights
}

// apportionSubdivisions distributes totalSamples >= nSegs across nSegs segments
// with at least 1 sample per segment using deterministic largest-remainder rounding.
func apportionSubdivisions(nSegs, totalSamples int, weights []float64) []int {
	subdiv := make([]int, nSegs)
	for i := range subdiv {
		subdiv[i] = 1
	}
	extra := totalSamples - nSegs
	if extra <= 0 {
		return subdiv
	}
	type remItem struct {
		idx int
		rem float64
	}
	rems := make([]remItem, nSegs)
	used := 0
	for i := 0; i < nSegs; i++ {
		exact := weights[i] * float64(extra)
		whole := int(math.Floor(exact))
		subdiv[i] += whole
		used += whole
		rems[i] = remItem{idx: i, rem: exact - float64(whole)}
	}
	left := extra - used
	sort.SliceStable(rems, func(i, j int) bool {
		if rems[i].rem != rems[j].rem {
			return rems[i].rem > rems[j].rem
		}
		return rems[i].idx < rems[j].idx
	})
	for i := 0; i < left && i < nSegs; i++ {
		subdiv[rems[i].idx]++
	}
	return subdiv
}

// evaluateSmoothContourLocal samples a smooth ContourYZ in local coordinates
// (before RotateDeg/OffsetY) at closed/open arc-length fraction frac.
func evaluateSmoothContourLocal(s Section, frac float64) (float64, float64) {
	localSec := s.Clone()
	localSec.RotateDeg = 0
	localSec.OffsetY = 0
	dense := localSec.sampleLossless(max(len(s.ContourYZ)*12, 96))
	return sampleContourYZ(dense, frac, !s.OpenLoop)
}

// ToggleHardCorner toggles HardCorner on the selected vertices (and their
// symmetry partners when xMirror/yMirror is active). If any selected vertex is
// smooth, all selected vertices become HardCorner; otherwise they become smooth.
func ToggleHardCorner(sec Section, selected []int, xMirror, yMirror bool) Section {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return toggleHardCornerWithCount(sec, selected, xMirror, yMirror, vertCount)
}

func toggleHardCornerWithCount(sec Section, selected []int, xMirror, yMirror bool, vertCount int) Section {
	out := sec.Clone()
	if len(selected) == 0 {
		return out
	}
	axisY := sec.OffsetY
	bakeContourTransform(&out, sec, vertCount)
	n := len(out.ContourYZ)
	valid := filterSortedIndices(selected, n)
	if len(valid) == 0 {
		return out
	}
	ensureVertexMeta(&out)
	targetHard := false
	for _, idx := range valid {
		if !out.VertexMeta[idx].HardCorner {
			targetHard = true
			break
		}
	}
	expanded := expandSelectionWithMirrors(out.ContourYZ, valid, axisY, xMirror, yMirror)
	for _, idx := range expanded {
		out.VertexMeta[idx].HardCorner = targetHard
		if targetHard {
			out.VertexMeta[idx].HasInTangent = false
			out.VertexMeta[idx].HasOutTangent = false
			out.VertexMeta[idx].TangentIn = [2]float64{}
			out.VertexMeta[idx].TangentOut = [2]float64{}
		}
	}
	return out
}

// SetVertexHardCorner sets the HardCorner crease flag on vertex idx (and its
// symmetry partners when xMirror/yMirror is enabled).
func SetVertexHardCorner(sec Section, idx int, hard, xMirror, yMirror bool) Section {
	out := sec.Clone()
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	axisY := sec.OffsetY
	bakeContourTransform(&out, sec, vertCount)
	if idx < 0 || idx >= len(out.ContourYZ) {
		return out
	}
	ensureVertexMeta(&out)
	expanded := expandSelectionWithMirrors(out.ContourYZ, []int{idx}, axisY, xMirror, yMirror)
	for _, vi := range expanded {
		out.VertexMeta[vi].HardCorner = hard
		if hard {
			out.VertexMeta[vi].HasInTangent = false
			out.VertexMeta[vi].HasOutTangent = false
			out.VertexMeta[vi].TangentIn = [2]float64{}
			out.VertexMeta[vi].TangentOut = [2]float64{}
		}
	}
	return out
}

// SetVertexTangent sets an explicit incoming or outgoing cubic Bezier tangent
// handle offset (dY, dZ) on vertex idx. When !breakC1 and !HardCorner, the
// opposite handle is mirrored across the vertex to preserve C1 continuity.
// When xMirror or yMirror is enabled, symmetry partners receive orientation-
// aware mirrored handles (swapping in/out under reflection).
func SetVertexTangent(sec Section, idx int, isOut bool, offY, offZ float64, breakC1, xMirror, yMirror bool) Section {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return setVertexTangentWithCount(sec, idx, isOut, offY, offZ, breakC1, xMirror, yMirror, vertCount)
}

func setVertexTangentWithCount(sec Section, idx int, isOut bool, offY, offZ float64, breakC1, xMirror, yMirror bool, vertCount int) Section {
	out := sec.Clone()
	axisY := sec.OffsetY
	bakeContourTransform(&out, sec, vertCount)
	n := len(out.ContourYZ)
	if idx < 0 || idx >= n {
		return out
	}
	out.SmoothContour = true
	ensureVertexMeta(&out)

	off := sanitizeOffset([2]float64{offY, offZ})
	applyHandle := func(vIdx int, outSide bool, h [2]float64, mirrorOpposite bool) {
		if vIdx < 0 || vIdx >= n {
			return
		}
		m := &out.VertexMeta[vIdx]
		if outSide {
			m.HasOutTangent = true
			m.TangentOut = h
			if mirrorOpposite && !m.HardCorner {
				m.HasInTangent = true
				m.TangentIn = [2]float64{-h[0], -h[1]}
			}
		} else {
			m.HasInTangent = true
			m.TangentIn = h
			if mirrorOpposite && !m.HardCorner {
				m.HasOutTangent = true
				m.TangentOut = [2]float64{-h[0], -h[1]}
			}
		}
	}

	mp := captureMirrorPartners(out.ContourYZ, idx, axisY)
	// Centerline vertices under X/Y symmetry preserve symmetric tangent reflection.
	if xMirror && mp.IsCenterY && !breakC1 && !out.VertexMeta[idx].HardCorner {
		off[1] = 0
	}
	if yMirror && mp.IsCenterZ && !breakC1 && !out.VertexMeta[idx].HardCorner {
		off[0] = 0
	}
	applyHandle(idx, isOut, off, !breakC1)

	// Reflection across an axis reverses loop winding, so outgoing <-> incoming swap.
	if xMirror && mp.XIdx >= 0 && mp.XIdx < n && mp.XIdx != idx {
		applyHandle(mp.XIdx, !isOut, [2]float64{-off[0], off[1]}, !breakC1)
	}
	if yMirror && mp.YIdx >= 0 && mp.YIdx < n && mp.YIdx != idx {
		applyHandle(mp.YIdx, !isOut, [2]float64{off[0], -off[1]}, !breakC1)
	}
	// 180-degree rotation (X+Y mirror) preserves loop winding.
	if xMirror && yMirror && mp.XYIdx >= 0 && mp.XYIdx < n &&
		mp.XYIdx != idx && mp.XYIdx != mp.XIdx && mp.XYIdx != mp.YIdx {
		applyHandle(mp.XYIdx, isOut, [2]float64{-off[0], -off[1]}, !breakC1)
	}
	return out
}

// ResetVertexTangents clears explicit tangent handles on the selected vertices
// (and symmetry partners when enabled) so they revert to automatic Catmull-Rom.
func ResetVertexTangents(sec Section, selected []int, xMirror, yMirror bool) Section {
	out := sec.Clone()
	if len(out.VertexMeta) == 0 || len(selected) == 0 {
		return out
	}
	n := len(out.ContourYZ)
	if n < 3 {
		return out
	}
	valid := filterSortedIndices(selected, n)
	if len(valid) == 0 {
		return out
	}
	ensureVertexMeta(&out)
	expanded := expandSelectionWithMirrors(out.ContourYZ, valid, out.OffsetY, xMirror, yMirror)
	for _, idx := range expanded {
		out.VertexMeta[idx].HasInTangent = false
		out.VertexMeta[idx].HasOutTangent = false
		out.VertexMeta[idx].TangentIn = [2]float64{}
		out.VertexMeta[idx].TangentOut = [2]float64{}
	}
	return out
}

func scaleVertexMetaTangents(s *Section, scaleY, scaleZ float64) {
	for i := range s.VertexMeta {
		if s.VertexMeta[i].HasInTangent {
			s.VertexMeta[i].TangentIn[0] = clampF64(s.VertexMeta[i].TangentIn[0]*scaleY, -MaxCoordM, MaxCoordM)
			s.VertexMeta[i].TangentIn[1] = clampF64(s.VertexMeta[i].TangentIn[1]*scaleZ, -MaxCoordM, MaxCoordM)
		}
		if s.VertexMeta[i].HasOutTangent {
			s.VertexMeta[i].TangentOut[0] = clampF64(s.VertexMeta[i].TangentOut[0]*scaleY, -MaxCoordM, MaxCoordM)
			s.VertexMeta[i].TangentOut[1] = clampF64(s.VertexMeta[i].TangentOut[1]*scaleZ, -MaxCoordM, MaxCoordM)
		}
	}
}

func rotateVertexMetaTangents(s *Section, rotateDeg float64) {
	if rotateDeg == 0 || len(s.VertexMeta) == 0 {
		return
	}
	rad := rotateDeg * math.Pi / 180.0
	cr, sr := math.Cos(rad), math.Sin(rad)
	for i := range s.VertexMeta {
		if s.VertexMeta[i].HasInTangent {
			y, z := s.VertexMeta[i].TangentIn[0], s.VertexMeta[i].TangentIn[1]
			s.VertexMeta[i].TangentIn = sanitizeOffset([2]float64{y*cr - z*sr, y*sr + z*cr})
		}
		if s.VertexMeta[i].HasOutTangent {
			y, z := s.VertexMeta[i].TangentOut[0], s.VertexMeta[i].TangentOut[1]
			s.VertexMeta[i].TangentOut = sanitizeOffset([2]float64{y*cr - z*sr, y*sr + z*cr})
		}
	}
}

func filterVertexMetaOnDelete(meta []ContourVertexMeta, delSet map[int]bool, keptCap int) []ContourVertexMeta {
	if len(meta) == 0 {
		return nil
	}
	kept := make([]ContourVertexMeta, 0, keptCap)
	for i, m := range meta {
		if !delSet[i] {
			kept = append(kept, m)
		}
	}
	return kept
}

func insertVertexMetaOnEdges(meta []ContourVertexMeta, n int, inserts map[int][2]float64) []ContourVertexMeta {
	if len(meta) == 0 {
		return nil
	}
	next := make([]ContourVertexMeta, 0, n+len(inserts))
	for i := 0; i < n; i++ {
		if i < len(meta) {
			next = append(next, meta[i])
		} else {
			next = append(next, ContourVertexMeta{})
		}
		if _, ok := inserts[i]; ok {
			next = append(next, ContourVertexMeta{})
		}
	}
	return next
}
