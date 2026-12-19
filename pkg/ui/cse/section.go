// Package cse implements a generic, vehicle-agnostic interactive 2D
// Cross-Section / Loop Editor Gio widget for lofted fuselages, marine hull
// frames, automotive body sections, and industrial ducts.
package cse

import (
	"math"
	"sort"
)

// DefaultVertexCount is the default number of control vertices materialized
// when switching a parametric cross-section into freeform vertex editing.
const DefaultVertexCount = 16

// MaxCoordM is the symmetric coordinate bound (+-250 m) for 2D cross-section vertices.
const MaxCoordM = 250.0

// PresetKind selects a canonical target contour shape for blending or presets.
type PresetKind int

const (
	PresetCircle PresetKind = iota
	PresetSquare
	PresetChine
	PresetSuperellipse
	PresetClipboard
)

// MaterialTag describes a selectable panel/skin material tag on a section.
type MaterialTag struct {
	ID    string
	Label string
}

// DefaultMaterialTags returns the standard cross-section panel material tags.
func DefaultMaterialTags() []MaterialTag {
	return []MaterialTag{
		{ID: "default", Label: "Hull"},
		{ID: "glass", Label: "Glass"},
		{ID: "hole", Label: "Hole"},
	}
}

// Section defines a single 2D cross-section station in local (Y, Z) coordinates
// positioned along a longitudinal X axis.
type Section struct {
	StationX        float64      `json:"station_x"`
	Width           float64      `json:"width"`
	Height          float64      `json:"height"`
	OffsetY         float64      `json:"offset_y,omitempty"`
	CenterZ         float64      `json:"center_z,omitempty"`
	RotateDeg       float64      `json:"rotate_deg,omitempty"`
	Shape           string       `json:"shape,omitempty"` // "ellipse", "chine", "superellipse", "square"
	ExpTop          float64      `json:"exp_top,omitempty"`
	ExpBot          float64      `json:"exp_bot,omitempty"`
	OpenLoop        bool         `json:"open_loop,omitempty"`
	OpenArcStartDeg float64      `json:"open_arc_start_deg,omitempty"`
	OpenArcEndDeg   float64      `json:"open_arc_end_deg,omitempty"`
	ContourYZ       [][2]float64        `json:"contour_yz,omitempty"`
	SmoothContour   bool                `json:"smooth_contour,omitempty"`
	VertexMeta      []ContourVertexMeta `json:"vertex_meta,omitempty"`
	PanelMaterial   string              `json:"panel_material,omitempty"`
}

// Clone returns a deep copy of s including its freeform ContourYZ slice.
func (s Section) Clone() Section {
	cp := s
	if len(s.ContourYZ) > 0 {
		cp.ContourYZ = make([][2]float64, len(s.ContourYZ))
		copy(cp.ContourYZ, s.ContourYZ)
	}
	cp.VertexMeta = cloneVertexMeta(s.VertexMeta)
	return cp
}

// EffectiveOpenArc returns whether s is an open half-shell arc and its angular
// start/end bounds in degrees.
func (s Section) EffectiveOpenArc() (open bool, startDeg, endDeg float64) {
	if !s.OpenLoop {
		return false, 0, 360
	}
	startDeg = s.OpenArcStartDeg
	endDeg = s.OpenArcEndDeg
	if startDeg == 0 && endDeg == 0 {
		startDeg = 180.0
		endDeg = 360.0
	}
	if endDeg <= startDeg {
		endDeg = startDeg + 180.0
	}
	return true, startDeg, endDeg
}

// EvaluatePoint computes the local (Y, Z) coordinates on section s at polar
// angle theta (radians, 0 = +Y right, pi/2 = +Z top). When s.ContourYZ has at
// least 3 vertices, it smoothly resamples the normalized CCW freeform contour
// by arc length anchored at top-dead-center (theta = pi/2).
func EvaluatePoint(s Section, theta float64) (float64, float64) {
	if len(s.ContourYZ) >= 3 {
		frac := (theta - math.Pi*0.5) / (2.0 * math.Pi)
		var y, z float64
		if s.SmoothContour {
			y, z = evaluateSmoothContourLocal(s, frac)
		} else {
			y, z = sampleContourYZ(s.ContourYZ, frac, true)
		}
		return applyTransformYZ(s, y, z)
	}
	rx := math.Max(s.Width*0.5, 0.005)
	rz := math.Max(s.Height*0.5, 0.005)
	ct, st := math.Cos(theta), math.Sin(theta)

	exp := s.ExpTop
	if st < 0 {
		exp = s.ExpBot
	}
	if exp <= 0 {
		switch s.Shape {
		case "square":
			exp = 4.5
		case "superellipse":
			exp = 3.0
		case "chine":
			if st < 0 {
				exp = 1.6
			} else {
				exp = 2.2
			}
		default:
			exp = 2.0
		}
	}
	if s.Shape == "chine" {
		exp = math.Max(1.0, exp)
		y := rx * ct
		mag := math.Max(0, 1.0-math.Pow(math.Abs(ct), exp))
		if st < 0 {
			return applyTransformYZ(s, y, -rz*mag)
		}
		return applyTransformYZ(s, y, rz*mag)
	}
	inv := 2.0 / exp
	return applyTransformYZ(s, rx*signPow(ct, inv), rz*signPow(st, inv))
}

// ContourPoints returns the active 2D control vertices of s. If s.ContourYZ
// already has >= 3 vertices, a copy of it is returned; otherwise vertexCount
// vertices are sampled from the parametric shape (defaulting to DefaultVertexCount).
func ContourPoints(s Section, vertexCount int) [][2]float64 {
	if len(s.ContourYZ) >= 3 {
		out := make([][2]float64, len(s.ContourYZ))
		for i, pt := range s.ContourYZ {
			y, z := applyTransformYZ(s, pt[0], pt[1])
			out[i] = [2]float64{y, z}
		}
		return out
	}
	if vertexCount < 3 {
		vertexCount = DefaultVertexCount
	}
	open, startDeg, endDeg := s.EffectiveOpenArc()
	pts := make([][2]float64, vertexCount)
	if open {
		startRad := startDeg * math.Pi / 180.0
		endRad := endDeg * math.Pi / 180.0
		for i := 0; i < vertexCount; i++ {
			frac := float64(i) / float64(vertexCount-1)
			th := startRad + frac*(endRad-startRad)
			y, z := EvaluatePoint(s, th)
			pts[i] = [2]float64{y, z}
		}
		return pts
	}
	for i := 0; i < vertexCount; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(vertexCount)
		y, z := EvaluatePoint(s, th)
		pts[i] = [2]float64{y, z}
	}
	return pts
}

// MirrorPartners records the geometrically matched symmetry partners of a
// contour vertex across the vertical (Y=AxisY) and horizontal (Z=0) axes.
type MirrorPartners struct {
	XIdx      int
	YIdx      int
	XYIdx     int
	IsCenterY bool
	IsCenterZ bool
	AxisY     float64
}

// CaptureMirrorPartners locates symmetry partners for vertex idx in pts around Y=0.
func CaptureMirrorPartners(pts [][2]float64, idx int) MirrorPartners {
	return captureMirrorPartners(pts, idx, 0)
}

func captureMirrorPartners(pts [][2]float64, idx int, offsetY float64) MirrorPartners {
	p := MirrorPartners{XIdx: -1, YIdx: -1, XYIdx: -1, AxisY: offsetY}
	n := len(pts)
	if idx < 0 || idx >= n {
		return p
	}
	maxHalf := 0.08
	for _, pt := range pts {
		maxHalf = math.Max(maxHalf, math.Max(math.Abs(pt[0]-offsetY), math.Abs(pt[1])))
	}
	localEdge := localEdgeLength(pts, idx)
	if localEdge <= 1e-6 {
		localEdge = 0.1 * maxHalf
	}
	tol := math.Max(1e-3, math.Min(0.35*localEdge, 0.08*maxHalf))

	const centerTol = 1e-3
	origY, origZ := pts[idx][0], pts[idx][1]
	relY := origY - offsetY
	p.IsCenterY = math.Abs(relY) <= centerTol
	p.IsCenterZ = math.Abs(origZ) <= centerTol
	if !p.IsCenterY {
		p.XIdx = findMirrorIdxFiltered(pts, idx, -1, 2*offsetY-origY, origZ, tol, func(pt [2]float64) bool {
			dY := pt[0] - offsetY
			return math.Abs(dY) > centerTol && dY*relY < 0
		})
	}
	if !p.IsCenterZ {
		p.YIdx = findMirrorIdxFiltered(pts, idx, p.XIdx, origY, -origZ, tol, func(pt [2]float64) bool {
			return math.Abs(pt[1]) > centerTol && pt[1]*origZ < 0
		})
	}
	if !p.IsCenterY && !p.IsCenterZ {
		xy := findMirrorIdxFiltered(pts, idx, -1, 2*offsetY-origY, -origZ, tol, func(pt [2]float64) bool {
			dY := pt[0] - offsetY
			return math.Abs(dY) > centerTol && math.Abs(pt[1]) > centerTol && dY*relY < 0 && pt[1]*origZ < 0
		})
		if xy >= 0 && xy != p.XIdx && xy != p.YIdx {
			p.XYIdx = xy
		}
	}
	return p
}

func localEdgeLength(pts [][2]float64, idx int) float64 {
	n := len(pts)
	if n < 2 || idx < 0 || idx >= n {
		return 0
	}
	prev := (idx - 1 + n) % n
	next := (idx + 1) % n
	dPrev := math.Hypot(pts[idx][0]-pts[prev][0], pts[idx][1]-pts[prev][1])
	dNext := math.Hypot(pts[idx][0]-pts[next][0], pts[idx][1]-pts[next][1])
	if dPrev > 1e-6 && dNext > 1e-6 {
		return math.Min(dPrev, dNext)
	}
	return math.Max(dPrev, dNext)
}

func expandSelectionWithMirrors(pts [][2]float64, selected []int, offsetY float64, xMirror, yMirror bool) []int {
	if len(selected) == 0 || (!xMirror && !yMirror) {
		return filterSortedIndices(selected, len(pts))
	}
	expanded := make([]int, 0, len(selected)*2)
	for _, idx := range selected {
		if idx < 0 || idx >= len(pts) {
			continue
		}
		expanded = append(expanded, idx)
		mp := captureMirrorPartners(pts, idx, offsetY)
		if xMirror && mp.XIdx >= 0 {
			expanded = append(expanded, mp.XIdx)
		}
		if yMirror && mp.YIdx >= 0 {
			expanded = append(expanded, mp.YIdx)
		}
		if xMirror && yMirror && mp.XYIdx >= 0 {
			expanded = append(expanded, mp.XYIdx)
		}
	}
	return filterSortedIndices(expanded, len(pts))
}

// bakeContourTransform materializes ContourYZ from parametric shape when absent,
// and bakes/zeroes RotateDeg and OffsetY so downstream 3D lofting does not
// double-apply them.
func bakeContourTransform(out *Section, src Section, vertCount int) {
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	if len(out.ContourYZ) < 3 {
		out.ContourYZ = ContourPoints(src, vertCount)
		out.RotateDeg = 0
		out.OffsetY = 0
	} else if out.RotateDeg != 0 || out.OffsetY != 0 {
		rotateVertexMetaTangents(out, out.RotateDeg)
		out.ContourYZ = ContourPoints(*out, len(out.ContourYZ))
		out.RotateDeg = 0
		out.OffsetY = 0
	}
}

// ApplyVertexDrag materializes ContourYZ if needed, moves vertex idx (and its
// geometrically matched X/Y mirrored counterparts when enabled), and updates
// Width/Height bounds.
func ApplyVertexDrag(sec Section, idx int, yM, zM float64, xMirror, yMirror bool, partners *MirrorPartners) Section {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return applyVertexDragWithCount(sec, idx, yM, zM, xMirror, yMirror, partners, vertCount)
}

func applyVertexDragWithCount(sec Section, idx int, yM, zM float64, xMirror, yMirror bool, partners *MirrorPartners, vertCount int) Section {
	out := sec.Clone()
	axisY := sec.OffsetY
	bakeContourTransform(&out, sec, vertCount)
	n := len(out.ContourYZ)
	if idx < 0 || idx >= n {
		return out
	}

	var mp MirrorPartners
	if partners != nil {
		mp = *partners
	} else {
		mp = captureMirrorPartners(out.ContourYZ, idx, axisY)
	}

	yM = clampF64(yM, -MaxCoordM, MaxCoordM)
	zM = clampF64(zM, -MaxCoordM, MaxCoordM)

	if xMirror && mp.IsCenterY {
		yM = mp.AxisY
	}
	if yMirror && mp.IsCenterZ {
		zM = 0
	}

	mirrorY := clampF64(2*mp.AxisY-yM, -MaxCoordM, MaxCoordM)
	out.ContourYZ[idx] = [2]float64{yM, zM}
	if xMirror && mp.XIdx >= 0 && mp.XIdx < n && mp.XIdx != idx {
		out.ContourYZ[mp.XIdx] = [2]float64{mirrorY, zM}
	}
	if yMirror && mp.YIdx >= 0 && mp.YIdx < n && mp.YIdx != idx {
		out.ContourYZ[mp.YIdx] = [2]float64{yM, -zM}
	}
	if xMirror && yMirror && mp.XYIdx >= 0 && mp.XYIdx < n && mp.XYIdx != idx && mp.XYIdx != mp.XIdx && mp.XYIdx != mp.YIdx {
		out.ContourYZ[mp.XYIdx] = [2]float64{mirrorY, -zM}
	}

	recomputeSectionBounds(&out)
	return out
}

// ApplyMultiVertexDrag materializes ContourYZ if needed and rigidly translates
// every vertex in selected from startPts by the anchor delta from startPts[anchorIdx]
// to (targetY, targetZ). When xMirror/yMirror is active, mirror coordinates are
// applied only to symmetry partners outside selected so bilateral selections
// translate cleanly as one group without fighting themselves.
func ApplyMultiVertexDrag(
	sec Section,
	anchorIdx int,
	selected []int,
	startPts [][2]float64,
	targetY, targetZ float64,
	xMirror, yMirror bool,
	partners map[int]MirrorPartners,
) Section {
	out := sec.Clone()
	if len(out.ContourYZ) < 3 {
		vertCount := DefaultVertexCount
		if len(startPts) >= 3 {
			vertCount = len(startPts)
		}
		bakeContourTransform(&out, sec, vertCount)
	}
	n := len(out.ContourYZ)
	if anchorIdx < 0 || anchorIdx >= n {
		return out
	}
	basePts := startPts
	if len(basePts) != n {
		basePts = make([][2]float64, n)
		copy(basePts, out.ContourYZ)
	}

	valid := filterSortedIndices(selected, n)
	if len(valid) == 0 {
		return out
	}
	selSet := make(map[int]bool, len(valid))
	for _, idx := range valid {
		selSet[idx] = true
	}
	if !selSet[anchorIdx] {
		selSet[anchorIdx] = true
		valid = filterSortedIndices(append(valid, anchorIdx), n)
	}

	lookupPartner := func(idx int) MirrorPartners {
		if partners != nil {
			if mp, ok := partners[idx]; ok {
				return mp
			}
		}
		return captureMirrorPartners(basePts, idx, sec.OffsetY)
	}

	anchorMP := lookupPartner(anchorIdx)
	targetY = clampF64(targetY, -MaxCoordM, MaxCoordM)
	targetZ = clampF64(targetZ, -MaxCoordM, MaxCoordM)
	if xMirror && anchorMP.IsCenterY {
		targetY = anchorMP.AxisY
	}
	if yMirror && anchorMP.IsCenterZ {
		targetZ = 0
	}

	dy := targetY - basePts[anchorIdx][0]
	dz := targetZ - basePts[anchorIdx][1]

	for _, idx := range valid {
		mp := lookupPartner(idx)
		ny := clampF64(basePts[idx][0]+dy, -MaxCoordM, MaxCoordM)
		nz := clampF64(basePts[idx][1]+dz, -MaxCoordM, MaxCoordM)
		if xMirror && mp.IsCenterY {
			ny = mp.AxisY
		}
		if yMirror && mp.IsCenterZ {
			nz = 0
		}
		out.ContourYZ[idx] = [2]float64{ny, nz}

		mirrorY := clampF64(2*mp.AxisY-ny, -MaxCoordM, MaxCoordM)
		if xMirror && mp.XIdx >= 0 && mp.XIdx < n && mp.XIdx != idx && !selSet[mp.XIdx] {
			out.ContourYZ[mp.XIdx] = [2]float64{mirrorY, nz}
		}
		if yMirror && mp.YIdx >= 0 && mp.YIdx < n && mp.YIdx != idx && !selSet[mp.YIdx] {
			out.ContourYZ[mp.YIdx] = [2]float64{ny, -nz}
		}
		if xMirror && yMirror && mp.XYIdx >= 0 && mp.XYIdx < n &&
			mp.XYIdx != idx && mp.XYIdx != mp.XIdx && mp.XYIdx != mp.YIdx && !selSet[mp.XYIdx] {
			out.ContourYZ[mp.XYIdx] = [2]float64{mirrorY, -nz}
		}
	}

	recomputeSectionBounds(&out)
	return out
}

// StraightenVertices linearly interpolates the selected contour vertices
// between the first and last selected indices.
func StraightenVertices(sec Section, selected []int) Section {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return straightenVerticesMirrored(sec, selected, false, false, vertCount)
}

func straightenVerticesMirrored(sec Section, selected []int, xMirror, yMirror bool, vertCount int) Section {
	out := sec.Clone()
	if len(selected) < 3 {
		return out
	}
	axisY := sec.OffsetY
	bakeContourTransform(&out, sec, vertCount)
	n := len(out.ContourYZ)
	valid := filterSortedIndices(selected, n)
	if len(valid) < 3 {
		return out
	}
	origPts := make([][2]float64, n)
	copy(origPts, out.ContourYZ)
	selSet := make(map[int]bool, len(valid))
	for _, idx := range valid {
		selSet[idx] = true
	}

	first := origPts[valid[0]]
	last := origPts[valid[len(valid)-1]]
	denom := float64(len(valid) - 1)
	for i, idx := range valid {
		t := float64(i) / denom
		ny := first[0] + t*(last[0]-first[0])
		nz := first[1] + t*(last[1]-first[1])
		mp := captureMirrorPartners(origPts, idx, axisY)
		if xMirror && mp.IsCenterY {
			ny = mp.AxisY
		}
		if yMirror && mp.IsCenterZ {
			nz = 0
		}
		out.ContourYZ[idx] = [2]float64{ny, nz}
		mirrorY := 2*mp.AxisY - ny
		if xMirror && mp.XIdx >= 0 && mp.XIdx < n && mp.XIdx != idx && !selSet[mp.XIdx] {
			out.ContourYZ[mp.XIdx] = [2]float64{mirrorY, nz}
		}
		if yMirror && mp.YIdx >= 0 && mp.YIdx < n && mp.YIdx != idx && !selSet[mp.YIdx] {
			out.ContourYZ[mp.YIdx] = [2]float64{ny, -nz}
		}
		if xMirror && yMirror && mp.XYIdx >= 0 && mp.XYIdx < n &&
			mp.XYIdx != idx && mp.XYIdx != mp.XIdx && mp.XYIdx != mp.YIdx && !selSet[mp.XYIdx] {
			out.ContourYZ[mp.XYIdx] = [2]float64{mirrorY, -nz}
		}
	}
	recomputeSectionBounds(&out)
	return out
}

// MergeVertices collapses all selected contour vertices onto the first selected
// anchor vertex.
func MergeVertices(sec Section, selected []int) Section {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return mergeVerticesMirrored(sec, selected, false, false, vertCount)
}

func mergeVerticesMirrored(sec Section, selected []int, xMirror, yMirror bool, vertCount int) Section {
	out := sec.Clone()
	if len(selected) < 2 {
		return out
	}
	axisY := sec.OffsetY
	bakeContourTransform(&out, sec, vertCount)
	n := len(out.ContourYZ)
	valid := filterSortedIndices(selected, n)
	if len(valid) < 2 {
		return out
	}
	origPts := make([][2]float64, n)
	copy(origPts, out.ContourYZ)
	selSet := make(map[int]bool, len(valid))
	for _, idx := range valid {
		selSet[idx] = true
	}

	anchor := origPts[valid[0]]
	for _, idx := range valid {
		out.ContourYZ[idx] = anchor
		if !xMirror && !yMirror {
			continue
		}
		mp := captureMirrorPartners(origPts, idx, axisY)
		mirrorY := 2*mp.AxisY - anchor[0]
		if xMirror && mp.XIdx >= 0 && mp.XIdx < n && mp.XIdx != idx && !selSet[mp.XIdx] {
			out.ContourYZ[mp.XIdx] = [2]float64{mirrorY, anchor[1]}
		}
		if yMirror && mp.YIdx >= 0 && mp.YIdx < n && mp.YIdx != idx && !selSet[mp.YIdx] {
			out.ContourYZ[mp.YIdx] = [2]float64{anchor[0], -anchor[1]}
		}
		if xMirror && yMirror && mp.XYIdx >= 0 && mp.XYIdx < n &&
			mp.XYIdx != idx && mp.XYIdx != mp.XIdx && mp.XYIdx != mp.YIdx && !selSet[mp.XYIdx] {
			out.ContourYZ[mp.XYIdx] = [2]float64{mirrorY, -anchor[1]}
		}
	}
	recomputeSectionBounds(&out)
	return out
}

// DeleteVertices removes the selected contour vertices from sec, refusing to
// drop below 4 vertices on a closed loop or 3 vertices on an open arc.
func DeleteVertices(sec Section, selected []int) (Section, bool) {
	return deleteVerticesWithDefault(sec, selected, DefaultVertexCount)
}

func deleteVerticesWithDefault(sec Section, selected []int, defaultCount int) (Section, bool) {
	if len(selected) == 0 {
		return sec.Clone(), false
	}
	out := sec.Clone()
	bakeContourTransform(&out, sec, defaultCount)
	n := len(out.ContourYZ)
	valid := filterSortedIndices(selected, n)
	if len(valid) == 0 {
		return sec.Clone(), false
	}
	minVerts := 4
	if out.OpenLoop {
		minVerts = 3
	}
	if n-len(valid) < minVerts {
		return sec.Clone(), false
	}
	delSet := make(map[int]bool, len(valid))
	for _, idx := range valid {
		delSet[idx] = true
	}
	kept := make([][2]float64, 0, n-len(valid))
	for i, pt := range out.ContourYZ {
		if !delSet[i] {
			kept = append(kept, pt)
		}
	}
	out.ContourYZ = kept
	out.VertexMeta = filterVertexMetaOnDelete(out.VertexMeta, delSet, n-len(valid))
	recomputeSectionBounds(&out)
	return out, true
}

// NudgeVertices translates all selected contour vertices by (dy, dz).
func NudgeVertices(sec Section, selected []int, dy, dz float64) Section {
	out := sec.Clone()
	if len(selected) == 0 {
		return out
	}
	vertCount := len(out.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	bakeContourTransform(&out, sec, vertCount)
	n := len(out.ContourYZ)
	for _, idx := range selected {
		if idx >= 0 && idx < n {
			out.ContourYZ[idx][0] += dy
			out.ContourYZ[idx][1] += dz
		}
	}
	recomputeSectionBounds(&out)
	return out
}

// PresetSection constructs a parametric target section matching kind using base
// dimensions (or clipboard when kind == PresetClipboard and clipboard != nil).
func PresetSection(base Section, kind PresetKind, clipboard *Section) Section {
	target := base.Clone()
	target.ContourYZ = nil
	target.VertexMeta = nil
	switch kind {
	case PresetCircle:
		target.Shape = "ellipse"
		target.ExpTop, target.ExpBot = 2.0, 2.0
	case PresetSquare:
		target.Shape = "superellipse"
		target.ExpTop, target.ExpBot = 4.5, 4.5
	case PresetChine:
		target.Shape = "chine"
		target.ExpTop, target.ExpBot = 2.2, 1.6
	case PresetSuperellipse:
		target.Shape = "superellipse"
		target.ExpTop, target.ExpBot = 3.0, 2.6
	case PresetClipboard:
		if clipboard != nil {
			target = clipboard.Clone()
		}
	}
	return target
}

// BlendSection blends sec's contour vertices toward target by alpha in [0, 1].
func BlendSection(sec, target Section, alpha float64) Section {
	vertCount := len(sec.ContourYZ)
	if vertCount < 3 {
		vertCount = DefaultVertexCount
	}
	return blendSectionWithCount(sec, target, alpha, vertCount)
}

func blendSectionWithCount(sec, target Section, alpha float64, vertCount int) Section {
	out := sec.Clone()
	if alpha <= 0 {
		return out
	}
	if alpha > 1 {
		alpha = 1
	}
	bakeContourTransform(&out, sec, vertCount)
	n := len(out.ContourYZ)
	if n < 3 {
		return out
	}
	open, startDeg, endDeg := out.EffectiveOpenArc()
	for i := 0; i < n; i++ {
		var th float64
		if open {
			startRad := startDeg * math.Pi / 180.0
			endRad := endDeg * math.Pi / 180.0
			th = startRad + (endRad-startRad)*float64(i)/float64(n-1)
		} else {
			th = 2.0 * math.Pi * float64(i) / float64(n)
		}
		ty, tz := EvaluatePoint(target, th)
		out.ContourYZ[i][0] = out.ContourYZ[i][0]*(1-alpha) + ty*alpha
		out.ContourYZ[i][1] = out.ContourYZ[i][1]*(1-alpha) + tz*alpha
	}
	recomputeSectionBounds(&out)
	return out
}

// SortSections sorts sections monotonically by StationX in place and returns
// the updated index of the section that was originally at activeIdx.
func SortSections(sections []Section, activeIdx int) int {
	n := len(sections)
	if n == 0 {
		return -1
	}
	type indexed struct {
		sec Section
		idx int
	}
	items := make([]indexed, n)
	for i := 0; i < n; i++ {
		items[i] = indexed{sec: sections[i], idx: i}
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].sec.StationX < items[j].sec.StationX
	})
	newActive := activeIdx
	for i := 0; i < n; i++ {
		sections[i] = items[i].sec
		if items[i].idx == activeIdx {
			newActive = i
		}
	}
	return newActive
}

func recomputeSectionBounds(s *Section) {
	if len(s.ContourYZ) < 3 {
		return
	}
	minY, maxY := s.ContourYZ[0][0], s.ContourYZ[0][0]
	minZ, maxZ := s.ContourYZ[0][1], s.ContourYZ[0][1]
	for _, pt := range s.ContourYZ[1:] {
		minY = math.Min(minY, pt[0])
		maxY = math.Max(maxY, pt[0])
		minZ = math.Min(minZ, pt[1])
		maxZ = math.Max(maxZ, pt[1])
	}
	s.Width = clampF64(maxY-minY, 0.05, 2*MaxCoordM)
	s.Height = clampF64(maxZ-minZ, 0.05, 2*MaxCoordM)
}

func findMirrorIdxFiltered(pts [][2]float64, skipIdx, excludeIdx int, targetY, targetZ, tol float64, accept func([2]float64) bool) int {
	best := -1
	bestD := tol
	for i, pt := range pts {
		if i == skipIdx || i == excludeIdx {
			continue
		}
		if accept != nil && !accept(pt) {
			continue
		}
		d := math.Hypot(pt[0]-targetY, pt[1]-targetZ)
		if d < bestD {
			bestD = d
			best = i
		}
	}
	return best
}

func filterSortedIndices(indices []int, n int) []int {
	out := make([]int, 0, len(indices))
	seen := make(map[int]bool, len(indices))
	for _, idx := range indices {
		if idx >= 0 && idx < n && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	sort.Ints(out)
	return out
}

func applyTransformYZ(s Section, y, z float64) (float64, float64) {
	if s.RotateDeg != 0 {
		rad := s.RotateDeg * math.Pi / 180.0
		cr, sr := math.Cos(rad), math.Sin(rad)
		y, z = y*cr-z*sr, y*sr+z*cr
	}
	return y + s.OffsetY, z
}

type contourArcTable struct {
	pts    [][2]float64
	cum    []float64
	total  float64
	closed bool
}

func cleanContourPoints(pts [][2]float64, closed bool) [][2]float64 {
	clean := make([][2]float64, 0, len(pts))
	for _, pt := range pts {
		if math.IsNaN(pt[0]) || math.IsInf(pt[0], 0) || math.IsNaN(pt[1]) || math.IsInf(pt[1], 0) {
			continue
		}
		if len(clean) > 0 {
			prev := clean[len(clean)-1]
			if math.Hypot(pt[0]-prev[0], pt[1]-prev[1]) <= 1e-9 {
				continue
			}
		}
		clean = append(clean, pt)
	}
	if closed && len(clean) > 1 {
		first := clean[0]
		last := clean[len(clean)-1]
		if math.Hypot(last[0]-first[0], last[1]-first[1]) <= 1e-9 {
			clean = clean[:len(clean)-1]
		}
	}
	return clean
}

func normalizeClosedContourYZ(pts [][2]float64) [][2]float64 {
	clean := cleanContourPoints(pts, true)
	n := len(clean)
	if n < 3 {
		return clean
	}

	var area2 float64
	minY, maxY := clean[0][0], clean[0][0]
	for i := 0; i < n; i++ {
		p0 := clean[i]
		p1 := clean[(i+1)%n]
		area2 += p0[0]*p1[1] - p1[0]*p0[1]
		if p0[0] < minY {
			minY = p0[0]
		}
		if p0[0] > maxY {
			maxY = p0[0]
		}
	}
	if area2 < 0 {
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			clean[i], clean[j] = clean[j], clean[i]
		}
	}

	yTarget := 0.0
	if minY > 1e-9 || maxY < -1e-9 {
		yTarget = 0.5 * (minY + maxY)
	}

	foundCross := false
	bestEdge := 0
	bestT := 0.0
	bestZ := math.Inf(-1)
	for i := 0; i < n; i++ {
		p0 := clean[i]
		p1 := clean[(i+1)%n]
		d0 := p0[0] - yTarget
		d1 := p1[0] - yTarget
		if math.Abs(d0) <= 1e-9 {
			if !foundCross || p0[1] > bestZ {
				foundCross = true
				bestEdge = i
				bestT = 0.0
				bestZ = p0[1]
			}
			continue
		}
		if d0*d1 < 0 {
			t := -d0 / (p1[0] - p0[0])
			zCross := p0[1] + t*(p1[1]-p0[1])
			if !foundCross || zCross > bestZ {
				foundCross = true
				bestEdge = i
				bestT = t
				bestZ = zCross
			}
		}
	}
	if !foundCross {
		bestDist := math.Inf(1)
		for i, p := range clean {
			dist := math.Abs(p[0] - yTarget)
			if p[1] > bestZ+1e-9 || (math.Abs(p[1]-bestZ) <= 1e-9 && dist < bestDist) {
				bestEdge = i
				bestT = 0.0
				bestZ = p[1]
				bestDist = dist
			}
		}
	}

	if bestT <= 1e-6 || bestT >= 1.0-1e-6 {
		startIdx := bestEdge
		if bestT >= 1.0-1e-6 {
			startIdx = (bestEdge + 1) % n
		}
		if startIdx == 0 {
			return clean
		}
		rot := make([][2]float64, n)
		copy(rot, clean[startIdx:])
		copy(rot[n-startIdx:], clean[:startIdx])
		return rot
	}

	rot := make([][2]float64, 0, n+1)
	rot = append(rot, [2]float64{yTarget, bestZ})
	rot = append(rot, clean[bestEdge+1:]...)
	rot = append(rot, clean[:bestEdge+1]...)
	return rot
}

func newContourArcTable(pts [][2]float64, closed bool) contourArcTable {
	var clean [][2]float64
	if closed {
		clean = normalizeClosedContourYZ(pts)
	} else {
		clean = cleanContourPoints(pts, false)
	}
	n := len(clean)
	if n < 2 {
		return contourArcTable{pts: clean, closed: closed}
	}
	nSegs := n - 1
	if closed {
		nSegs = n
	}
	cum := make([]float64, nSegs+1)
	for i := 0; i < nSegs; i++ {
		p0 := clean[i]
		p1 := clean[(i+1)%n]
		cum[i+1] = cum[i] + math.Hypot(p1[0]-p0[0], p1[1]-p0[1])
	}
	return contourArcTable{
		pts:    clean,
		cum:    cum,
		total:  cum[nSegs],
		closed: closed,
	}
}

func (ct contourArcTable) sample(frac float64) (float64, float64) {
	n := len(ct.pts)
	if n == 0 {
		return 0, 0
	}
	if n == 1 || ct.total <= 1e-12 {
		return ct.pts[0][0], ct.pts[0][1]
	}
	var u float64
	if ct.closed {
		u = math.Mod(frac, 1.0)
		if u < 0 {
			u += 1.0
		}
	} else {
		if frac <= 0 {
			return ct.pts[0][0], ct.pts[0][1]
		}
		if frac >= 1 {
			return ct.pts[n-1][0], ct.pts[n-1][1]
		}
		u = frac
	}

	target := u * ct.total
	nSegs := len(ct.cum) - 1
	lo, hi := 0, nSegs-1
	for lo < hi {
		mid := lo + (hi-lo)/2
		if ct.cum[mid+1] < target {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	segLen := ct.cum[lo+1] - ct.cum[lo]
	p0 := ct.pts[lo]
	p1 := ct.pts[(lo+1)%n]
	if segLen <= 1e-12 {
		return p0[0], p0[1]
	}
	t := (target - ct.cum[lo]) / segLen
	return p0[0] + t*(p1[0]-p0[0]), p0[1] + t*(p1[1]-p0[1])
}

func sampleContourYZ(pts [][2]float64, frac float64, closed bool) (float64, float64) {
	return newContourArcTable(pts, closed).sample(frac)
}
