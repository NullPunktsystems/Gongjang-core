package hlr

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/compute"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// MeshHLROptions controls feature-edge extraction, spatial-grid HLR occlusion,
// segment coalescing, and micro-segment pruning for 3D CAD meshes.
type MeshHLROptions struct {
	// CreaseDeg is the minimum dihedral angle (degrees) between adjacent faces
	// to emit a sharp crease edge. Defaults to 24.0 when <= 0.
	CreaseDeg float64
	// StrongCreaseDeg promotes sharper creases to LayerOMLVisible instead of
	// LayerIMLVisible. Defaults to 45.0 when <= 0.
	StrongCreaseDeg float64
	// IncludeHidden emits occluded edges on LayerHidden (true for orthographic
	// views, false for Isometric 3D views per ISO 128).
	IncludeHidden bool
	// SubSamples is the baseline number of occlusion test intervals per edge.
	// Long edges automatically subdivide further for accurate partial occlusion.
	// Defaults to 4 when <= 0.
	SubSamples int
	// MinPaperMM drops projected micro-segments shorter than this paper length
	// (mm). Defaults to 0.35 when <= 0.
	MinPaperMM float64
	// PaperScale is paper millimeters per model meter (1000 * viewScale).
	// Used with MinPaperMM when MinEdgeLenM <= 0.
	PaperScale float64
	// MinEdgeLenM optionally overrides the minimum projected segment length in
	// model meters directly.
	MinEdgeLenM float64
}

func extractFeatureEdgesFromTopology(
	edges []topoEdge,
	cam Camera,
	creaseDeg, strongCreaseDeg float64,
	dst []Edge3D,
) []Edge3D {
	if len(edges) == 0 {
		return dst[:0]
	}
	if creaseDeg <= 0 {
		creaseDeg = 30.0
	}
	if strongCreaseDeg <= 0 {
		strongCreaseDeg = 45.0
	}
	cosCrease := math.Cos(creaseDeg * math.Pi / 180.0)
	cosStrong := math.Cos(strongCreaseDeg * math.Pi / 180.0)

	out := dst[:0]
	if cap(out) < len(edges)/3 {
		out = make([]Edge3D, 0, len(edges)/3)
	}
	camN := cam.N
	for i := range edges {
		te := &edges[i]
		nf := te.faceCount
		if nf == 0 {
			continue
		}
		if nf == 1 {
			out = append(out, Edge3D{A: te.a, B: te.b, Layer: standards.LayerOMLVisible})
			continue
		}

		isSilhouette := false
		if nf == 2 {
			f0 := te.n0.Dot(camN)
			f1 := te.n1.Dot(camN)
			isSilhouette = (f0 > 1e-6 && f1 <= 1e-6) || (f1 > 1e-6 && f0 <= 1e-6)
		} else {
			hasFront := false
			hasBack := false
			if te.n0.Dot(camN) > 1e-6 {
				hasFront = true
			} else {
				hasBack = true
			}
			if te.n1.Dot(camN) > 1e-6 {
				hasFront = true
			} else {
				hasBack = true
			}
			for _, en := range te.extraNorms {
				if hasFront && hasBack {
					break
				}
				if en.Dot(camN) > 1e-6 {
					hasFront = true
				} else {
					hasBack = true
				}
			}
			isSilhouette = hasFront && hasBack
		}

		switch {
		case isSilhouette || te.minDot <= cosStrong:
			out = append(out, Edge3D{A: te.a, B: te.b, Layer: standards.LayerOMLVisible})
		case te.minDot <= cosCrease:
			out = append(out, Edge3D{A: te.a, B: te.b, Layer: standards.LayerIMLVisible})
		}
	}
	return out
}

// ExtractFeatureEdges extracts boundary, silhouette, and sharp-crease 3D edges
// from a triangle mesh for the given camera. Vertices are topologically welded
// at 1e-4 m (0.1 mm). Edges are classified onto LayerOMLVisible (silhouettes,
// boundaries, and creases >= 45 deg) or LayerIMLVisible (secondary creases
// between creaseDeg and 45 deg).
func ExtractFeatureEdges(tris []Tri3D, cam Camera, creaseDeg float64) []Edge3D {
	edges := buildMeshTopology(tris)
	return extractFeatureEdgesFromTopology(edges, cam, creaseDeg, 45.0, nil)
}

const hlrGridSize = 32

type occTri struct {
	a        math3d.Vec3
	e1, e2   math3d.Vec3
	h        math3d.Vec3
	invDet   float64
	minU     float64
	maxU     float64
	minV     float64
	maxV     float64
	maxDepth float64
	cx0, cx1 uint8
	cy0, cy1 uint8
}

// screenGrid stores projected triangles in a flat Compressed Sparse Row (CSR)
// 32x32 screen-space grid so cell construction uses one contiguous int32 slice
// instead of 1024 individually growing slices.
type screenGrid struct {
	tris         []occTri
	offsets      [hlrGridSize*hlrGridSize + 1]int32
	cellMaxDepth [hlrGridSize * hlrGridSize]float64
	cellTris     []int32
	minU, minV   float64
	invCellW     float64
	invCellH     float64
	diag2D       float64
	depthBias    float64
}

func (g *screenGrid) build(tris []Tri3D, cam Camera) {
	if cap(g.tris) < len(tris) {
		g.tris = make([]occTri, 0, len(tris))
	} else {
		g.tris = g.tris[:0]
	}
	g.minU = math.Inf(1)
	g.minV = math.Inf(1)
	maxU, maxV := math.Inf(-1), math.Inf(-1)
	minD, maxD := math.Inf(1), math.Inf(-1)

	for _, tr := range tris {
		e1 := tr.B.Sub(tr.A)
		e2 := tr.C.Sub(tr.A)
		h := cam.N.Cross(e2)
		det := e1.Dot(h)
		if math.Abs(det) < 1e-10 || math.IsNaN(det) || math.IsInf(det, 0) {
			continue
		}
		qa, da := cam.Project(tr.A)
		qb, db := cam.Project(tr.B)
		qc, dc := cam.Project(tr.C)

		tMinU := math.Min(qa.X, math.Min(qb.X, qc.X))
		tMaxU := math.Max(qa.X, math.Max(qb.X, qc.X))
		tMinV := math.Min(qa.Y, math.Min(qb.Y, qc.Y))
		tMaxV := math.Max(qa.Y, math.Max(qb.Y, qc.Y))
		tMaxD := math.Max(da, math.Max(db, dc))
		tMinD := math.Min(da, math.Min(db, dc))

		if tMinU < g.minU {
			g.minU = tMinU
		}
		if tMaxU > maxU {
			maxU = tMaxU
		}
		if tMinV < g.minV {
			g.minV = tMinV
		}
		if tMaxV > maxV {
			maxV = tMaxV
		}
		if tMinD < minD {
			minD = tMinD
		}
		if tMaxD > maxD {
			maxD = tMaxD
		}

		g.tris = append(g.tris, occTri{
			a:        tr.A,
			e1:       e1,
			e2:       e2,
			h:        h,
			invDet:   1.0 / det,
			minU:     tMinU,
			maxU:     tMaxU,
			minV:     tMinV,
			maxV:     tMaxV,
			maxDepth: tMaxD,
		})
	}

	if len(g.tris) == 0 {
		clear(g.offsets[:])
		g.cellTris = g.cellTris[:0]
		return
	}

	spanU := math.Max(maxU-g.minU, 1e-6)
	spanV := math.Max(maxV-g.minV, 1e-6)
	spanD := math.Max(maxD-minD, 1e-6)
	g.diag2D = math.Hypot(spanU, spanV)
	g.depthBias = math.Max(1e-4, spanD*3.5e-4)
	g.invCellW = float64(hlrGridSize) / spanU
	g.invCellH = float64(hlrGridSize) / spanV

	var counts [hlrGridSize * hlrGridSize]int32
	negInf := math.Inf(-1)
	for i := range g.cellMaxDepth {
		g.cellMaxDepth[i] = negInf
	}
	for i := range g.tris {
		ot := &g.tris[i]
		cx0 := clampCell(int((ot.minU - g.minU) * g.invCellW))
		cx1 := clampCell(int((ot.maxU - g.minU) * g.invCellW))
		cy0 := clampCell(int((ot.minV - g.minV) * g.invCellH))
		cy1 := clampCell(int((ot.maxV - g.minV) * g.invCellH))
		ot.cx0 = uint8(cx0)
		ot.cx1 = uint8(cx1)
		ot.cy0 = uint8(cy0)
		ot.cy1 = uint8(cy1)
		md := ot.maxDepth
		for cy := cy0; cy <= cy1; cy++ {
			row := cy * hlrGridSize
			for cx := cx0; cx <= cx1; cx++ {
				cell := row + cx
				counts[cell]++
				if md > g.cellMaxDepth[cell] {
					g.cellMaxDepth[cell] = md
				}
			}
		}
	}

	var total int32
	var writePos [hlrGridSize * hlrGridSize]int32
	for i := range counts {
		g.offsets[i] = total
		writePos[i] = total
		total += counts[i]
	}
	g.offsets[hlrGridSize*hlrGridSize] = total

	if int(total) > cap(g.cellTris) {
		g.cellTris = make([]int32, total)
	} else {
		g.cellTris = g.cellTris[:total]
	}

	for idx := range g.tris {
		ot := &g.tris[idx]
		cx0, cx1 := int(ot.cx0), int(ot.cx1)
		cy0, cy1 := int(ot.cy0), int(ot.cy1)
		triIdx := int32(idx)
		for cy := cy0; cy <= cy1; cy++ {
			row := cy * hlrGridSize
			for cx := cx0; cx <= cx1; cx++ {
				cell := row + cx
				g.cellTris[writePos[cell]] = triIdx
				writePos[cell]++
			}
		}
	}
}

func clampCell(c int) int {
	if c < 0 {
		return 0
	}
	if c >= hlrGridSize {
		return hlrGridSize - 1
	}
	return c
}

func (g *screenGrid) isOccluded(p math3d.Vec3, cam Camera) bool {
	if len(g.tris) == 0 {
		return false
	}
	q, depth := cam.Project(p)
	return g.isOccludedProjected(p, q.X, q.Y, depth, cam.N)
}

func (g *screenGrid) isOccludedProjected(p math3d.Vec3, qx, qy, depth float64, camN math3d.Vec3) bool {
	if len(g.tris) == 0 {
		return false
	}
	cx := clampCell(int((qx - g.minU) * g.invCellW))
	cy := clampCell(int((qy - g.minV) * g.invCellH))
	cell := cy*hlrGridSize + cx
	start, end := g.offsets[cell], g.offsets[cell+1]
	if start == end {
		return false
	}

	const uvEps = 1e-6
	bias := g.depthBias
	depthThresh := depth + bias
	if g.cellMaxDepth[cell] <= depthThresh {
		return false
	}
	tris := g.tris
	for _, idx := range g.cellTris[start:end] {
		tr := &tris[idx]
		if tr.maxDepth <= depthThresh {
			continue
		}
		if qx < tr.minU-uvEps || qx > tr.maxU+uvEps || qy < tr.minV-uvEps || qy > tr.maxV+uvEps {
			continue
		}
		sx := p.X - tr.a.X
		sy := p.Y - tr.a.Y
		sz := p.Z - tr.a.Z
		u := tr.invDet * (sx*tr.h.X + sy*tr.h.Y + sz*tr.h.Z)
		if u < -uvEps || u > 1.0+uvEps {
			continue
		}
		qvx := sy*tr.e1.Z - sz*tr.e1.Y
		qvy := sz*tr.e1.X - sx*tr.e1.Z
		qvz := sx*tr.e1.Y - sy*tr.e1.X
		v := tr.invDet * (camN.X*qvx + camN.Y*qvy + camN.Z*qvz)
		if v < -uvEps || u+v > 1.0+uvEps {
			continue
		}
		t := tr.invDet * (tr.e2.X*qvx + tr.e2.Y*qvy + tr.e2.Z*qvz)
		if t > bias {
			return true
		}
	}
	return false
}

type hlrViewScratch struct {
	grid         screenGrid
	edgesScratch []Edge3D
	rawScratch   []ProjectedSegment
	ivScratch    []taggedInterval
}

var (
	hlrViewScratchMu   sync.Mutex
	hlrViewScratchFree []*hlrViewScratch
)

func acquireHLRViewScratch() *hlrViewScratch {
	hlrViewScratchMu.Lock()
	if n := len(hlrViewScratchFree); n > 0 {
		sc := hlrViewScratchFree[n-1]
		hlrViewScratchFree[n-1] = nil
		hlrViewScratchFree = hlrViewScratchFree[:n-1]
		hlrViewScratchMu.Unlock()
		return sc
	}
	hlrViewScratchMu.Unlock()
	return &hlrViewScratch{}
}

func releaseHLRViewScratch(sc *hlrViewScratch) {
	if cap(sc.grid.tris) > 1<<18 || cap(sc.grid.cellTris) > 1<<19 || cap(sc.rawScratch) > 1<<18 {
		return
	}
	hlrViewScratchMu.Lock()
	if len(hlrViewScratchFree) < 8 {
		hlrViewScratchFree = append(hlrViewScratchFree, sc)
	}
	hlrViewScratchMu.Unlock()
}

// MeshProjector caches welded edge topology across multiple camera views of the
// same 3D mesh (e.g., Side/Top/Front/Iso on one part blueprint). Safe for
// concurrent Project / ProjectViews calls because per-view scratch is pooled.
type MeshProjector struct {
	tris []Tri3D
	topo []topoEdge
}

// NewMeshProjector builds the camera-independent edge topology for tris once
// so subsequent Project / ProjectViews calls reuse topology and pooled scratch.
func NewMeshProjector(tris []Tri3D) *MeshProjector {
	return &MeshProjector{
		tris: tris,
		topo: buildMeshTopology(tris),
	}
}

// ProjectViews runs spatial-grid HLR for all cams in parallel via pkg/compute,
// returning deterministic results identical to calling Project sequentially.
func (mp *MeshProjector) ProjectViews(cams []Camera, opts MeshHLROptions) [][]ProjectedSegment {
	if mp == nil || len(cams) == 0 {
		return nil
	}
	out := make([][]ProjectedSegment, len(cams))
	if len(mp.tris) == 0 {
		return out
	}
	compute.RunIndexedParallel(len(cams), len(cams), func(i int) {
		out[i] = mp.Project(cams[i], opts)
	})
	return out
}

// Project runs spatial-grid HLR for cam against the cached mesh topology.
func (mp *MeshProjector) Project(cam Camera, opts MeshHLROptions) []ProjectedSegment {
	if mp == nil || len(mp.tris) == 0 {
		return nil
	}
	creaseDeg := opts.CreaseDeg
	if math.IsNaN(creaseDeg) || math.IsInf(creaseDeg, 0) || creaseDeg <= 0 {
		creaseDeg = 30.0
	}
	strongDeg := opts.StrongCreaseDeg
	if math.IsNaN(strongDeg) || math.IsInf(strongDeg, 0) || strongDeg <= 0 {
		strongDeg = 45.0
	}
	baseSamples := opts.SubSamples
	if baseSamples <= 0 {
		baseSamples = 4
	}
	minPaperMM := opts.MinPaperMM
	if math.IsNaN(minPaperMM) || math.IsInf(minPaperMM, 0) || minPaperMM <= 0 {
		minPaperMM = 0.35
	}

	sc := acquireHLRViewScratch()
	defer releaseHLRViewScratch(sc)

	sc.edgesScratch = extractFeatureEdgesFromTopology(mp.topo, cam, creaseDeg, strongDeg, sc.edgesScratch)
	edges := sc.edgesScratch
	if len(edges) == 0 {
		return nil
	}
	sc.grid.build(mp.tris, cam)

	minLenM := opts.MinEdgeLenM
	if math.IsNaN(minLenM) || math.IsInf(minLenM, 0) || minLenM <= 0 {
		if !math.IsNaN(opts.PaperScale) && !math.IsInf(opts.PaperScale, 0) && opts.PaperScale > 0 {
			minLenM = minPaperMM / opts.PaperScale
		} else {
			minLenM = math.Max(1e-5, sc.grid.diag2D*0.002)
		}
	}

	if cap(sc.rawScratch) < len(edges)*2 {
		sc.rawScratch = make([]ProjectedSegment, 0, len(edges)*2)
	} else {
		sc.rawScratch = sc.rawScratch[:0]
	}
	raw := sc.rawScratch
	camN := cam.N
	for _, e := range edges {
		q0, d0 := cam.Project(e.A)
		q1, d1 := cam.Project(e.B)
		dqx := q1.X - q0.X
		dqy := q1.Y - q0.Y
		segLen := math.Sqrt(dqx*dqx + dqy*dqy)
		if !(segLen >= 1e-7) || math.IsInf(segLen, 0) {
			continue
		}

		// Adaptive sampling: short edges need 1-2 tests; long edges get finer visibility splits.
		nSub := baseSamples
		if sc.grid.diag2D > 1e-6 {
			rel := segLen / sc.grid.diag2D
			switch {
			case rel < 0.015:
				nSub = 1
			case rel < 0.04:
				nSub = 2
			case rel > 0.18:
				nSub = int(math.Ceil(rel / 0.04))
				if nSub > 12 {
					nSub = 12
				}
			}
		}

		var cur ProjectedSegment
		hasCur := false
		invN := 1.0 / float64(nSub)
		dd := d1 - d0
		for i := 0; i < nSub; i++ {
			t0 := float64(i) * invN
			t1 := float64(i+1) * invN
			tm := 0.5 * (t0 + t1)
			mid := e.A.Lerp(e.B, tm)
			hidden := sc.grid.isOccludedProjected(mid, q0.X+tm*dqx, q0.Y+tm*dqy, d0+tm*dd, camN)
			if hidden && !opts.IncludeHidden {
				if hasCur {
					raw = append(raw, cur)
					hasCur = false
				}
				continue
			}
			layer := e.Layer
			if hidden {
				layer = standards.LayerHidden
			}
			p0 := math3d.Vec2{X: q0.X + t0*dqx, Y: q0.Y + t0*dqy}
			p1 := math3d.Vec2{X: q0.X + t1*dqx, Y: q0.Y + t1*dqy}
			if hasCur && cur.Layer == layer && cur.Hidden == hidden {
				cur.B = p1
			} else {
				if hasCur {
					raw = append(raw, cur)
				}
				cur = ProjectedSegment{A: p0, B: p1, Layer: layer, Hidden: hidden}
				hasCur = true
			}
		}
		if hasCur {
			raw = append(raw, cur)
		}
	}
	sc.rawScratch = raw

	var out []ProjectedSegment
	out, sc.ivScratch = coalesceAndPruneSegmentsScratch(raw, minLenM, sc.ivScratch)
	return out
}

// ProjectMeshHLR extracts silhouette, boundary, and sharp-crease edges from a
// 3D triangle mesh, runs 32x32 screen-space grid accelerated Möller-Trumbore
// hidden-line removal, coalesces collinear adjacent segments, and prunes
// sub-threshold micro-segments.
func ProjectMeshHLR(tris []Tri3D, cam Camera, opts MeshHLROptions) []ProjectedSegment {
	if len(tris) == 0 {
		return nil
	}
	return NewMeshProjector(tris).Project(cam, opts)
}

type lineBucketKey struct {
	layer  standards.LayerID
	hidden bool
	angleQ int64 // quantized angle in [0, pi) at 0.25 deg resolution
	distQ  int64 // quantized signed perpendicular distance from origin
}

type interval1D struct {
	s0, s1 float64
	a, b   math3d.Vec2
}

type taggedInterval struct {
	key  lineBucketKey
	rank int
	iv   interval1D
}

func hlrLayerRank(l standards.LayerID) int {
	switch l {
	case standards.LayerHidden:
		return 0
	case standards.LayerIMLVisible:
		return 1
	default:
		return 2
	}
}

// coalesceAndPruneSegments merges overlapping/adjacent collinear segments on the
// same layer, drops hidden duplicates that are covered by visible lines, and
// removes micro-segments shorter than minLenM.
func coalesceAndPruneSegments(segs []ProjectedSegment, minLenM float64) []ProjectedSegment {
	out, _ := coalesceAndPruneSegmentsScratch(segs, minLenM, nil)
	return out
}

func coalesceAndPruneSegmentsScratch(
	segs []ProjectedSegment,
	minLenM float64,
	scratch []taggedInterval,
) ([]ProjectedSegment, []taggedInterval) {
	if len(segs) == 0 {
		return nil, scratch[:0]
	}
	// Quantize perpendicular offset at ~0.5 mm (or finer for tiny parts).
	distStep := math.Max(1e-4, minLenM*0.25)
	invDistStep := 1.0 / distStep
	gapTol := math.Max(2e-4, minLenM*0.6)

	if cap(scratch) < len(segs) {
		scratch = make([]taggedInterval, 0, len(segs))
	} else {
		scratch = scratch[:0]
	}

	const radToQuarterDeg = 180.0 / math.Pi * 4.0
	for _, s := range segs {
		dx := s.B.X - s.A.X
		dy := s.B.Y - s.A.Y
		l := math.Sqrt(dx*dx + dy*dy)
		if !(l >= 1e-7) || math.IsInf(l, 0) || math.IsNaN(s.A.X) || math.IsNaN(s.A.Y) || math.IsInf(s.A.X, 0) || math.IsInf(s.A.Y, 0) {
			continue
		}
		invL := 1.0 / l
		ux, uy := dx*invL, dy*invL
		// Canonicalize direction to upper half-plane (uy > 0, or uy == 0 && ux > 0).
		if uy < -1e-9 || (math.Abs(uy) <= 1e-9 && ux < 0) {
			ux, uy = -ux, -uy
		}
		ang := math.Atan2(uy, ux)
		if ang < 0 {
			ang += math.Pi
		}
		if ang >= math.Pi-1e-9 {
			ang = 0
		}
		angQ := int64(math.Round(ang * radToQuarterDeg)) // 0.25 deg bins
		// Signed perpendicular distance from origin along normal (-uy, ux).
		nx, ny := -uy, ux
		perpDist := s.A.X*nx + s.A.Y*ny
		distQ := int64(math.Round(perpDist * invDistStep))

		sA := s.A.X*ux + s.A.Y*uy
		sB := s.B.X*ux + s.B.Y*uy
		iv := interval1D{s0: sA, s1: sB, a: s.A, b: s.B}
		if sB < sA {
			iv = interval1D{s0: sB, s1: sA, a: s.B, b: s.A}
		}

		scratch = append(scratch, taggedInterval{
			key: lineBucketKey{
				layer:  s.Layer,
				hidden: s.Hidden,
				angleQ: angQ,
				distQ:  distQ,
			},
			rank: hlrLayerRank(s.Layer),
			iv:   iv,
		})
	}
	if len(scratch) == 0 {
		return nil, scratch
	}

	// Deterministic single flat sort: LayerHidden first, then LayerIMLVisible, then LayerOMLVisible
	// so visible OML lines always draw on top in SVG order, followed by interval start/end.
	slices.SortFunc(scratch, func(a, b taggedInterval) int {
		if c := cmp.Compare(a.rank, b.rank); c != 0 {
			return c
		}
		if c := cmp.Compare(a.key.angleQ, b.key.angleQ); c != 0 {
			return c
		}
		if c := cmp.Compare(a.key.distQ, b.key.distQ); c != 0 {
			return c
		}
		if a.key.hidden != b.key.hidden {
			if !a.key.hidden {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.iv.s0, b.iv.s0); c != 0 {
			return c
		}
		return cmp.Compare(a.iv.s1, b.iv.s1)
	})

	out := make([]ProjectedSegment, 0, len(scratch))
	i := 0
	for i < len(scratch) {
		k := scratch[i].key
		cur := scratch[i].iv
		thresh := minLenM
		if k.layer == standards.LayerOMLVisible {
			thresh *= 0.65
		}
		threshSq := thresh * thresh
		j := i + 1
		for j < len(scratch) && scratch[j].key == k {
			next := scratch[j].iv
			if next.s0 <= cur.s1+gapTol {
				if next.s1 > cur.s1 {
					cur.s1 = next.s1
					cur.b = next.b
				}
			} else {
				dx := cur.b.X - cur.a.X
				dy := cur.b.Y - cur.a.Y
				if dx*dx+dy*dy >= threshSq {
					out = append(out, ProjectedSegment{A: cur.a, B: cur.b, Layer: k.layer, Hidden: k.hidden})
				}
				cur = next
			}
			j++
		}
		dx := cur.b.X - cur.a.X
		dy := cur.b.Y - cur.a.Y
		if dx*dx+dy*dy >= threshSq {
			out = append(out, ProjectedSegment{A: cur.a, B: cur.b, Layer: k.layer, Hidden: k.hidden})
		}
		i = j
	}
	return out, scratch
}

type quantPt2 struct {
	x, y int64
}

func quantize2(p math3d.Vec2) quantPt2 {
	return quantPt2{
		x: int64(math.Round(p.X * 1e4)),
		y: int64(math.Round(p.Y * 1e4)),
	}
}

type sliceSeg2D struct {
	a, b   math3d.Vec2
	qa, qb quantPt2
	used   bool
}

// SliceMeshPlaneX intersects a 3D triangle mesh with the plane X = cutX and
// stitches the resulting intersection segments into closed (Y, Z) polygon loops
// (plus any open polylines for open-shell meshes), sorted deterministically by
// descending enclosed area.
func SliceMeshPlaneX(tris []Tri3D, cutX float64) [][]math3d.Vec2 {
	if len(tris) == 0 || math.IsNaN(cutX) || math.IsInf(cutX, 0) {
		return nil
	}

	segs := make([]sliceSeg2D, 0, len(tris)/8)
	adj := make(map[quantPt2][]int, len(tris)/4)

	signedX := func(x float64) float64 {
		d := x - cutX
		if d == 0 {
			// Simulation-of-simplicity: break exact on-plane ties consistently.
			return 1e-12
		}
		return d
	}

	interpYZ := func(p0, p1 math3d.Vec3, d0, d1 float64) math3d.Vec2 {
		t := d0 / (d0 - d1)
		return math3d.Vec2{
			X: p0.Y + t*(p1.Y-p0.Y),
			Y: p0.Z + t*(p1.Z-p0.Z),
		}
	}

	for _, tr := range tris {
		pts := [3]math3d.Vec3{tr.A, tr.B, tr.C}
		ds := [3]float64{signedX(tr.A.X), signedX(tr.B.X), signedX(tr.C.X)}
		var hits [2]math3d.Vec2
		nHit := 0
		for i := 0; i < 3; i++ {
			j := (i + 1) % 3
			if (ds[i] < 0 && ds[j] > 0) || (ds[i] > 0 && ds[j] < 0) {
				if nHit < 2 {
					hits[nHit] = interpYZ(pts[i], pts[j], ds[i], ds[j])
					nHit++
				}
			}
		}
		if nHit != 2 {
			continue
		}
		if math.IsNaN(hits[0].X) || math.IsNaN(hits[0].Y) || math.IsNaN(hits[1].X) || math.IsNaN(hits[1].Y) ||
			math.IsInf(hits[0].X, 0) || math.IsInf(hits[0].Y, 0) || math.IsInf(hits[1].X, 0) || math.IsInf(hits[1].Y, 0) {
			continue
		}
		segDist := hits[0].Dist(hits[1])
		if !(segDist >= 1e-6) || math.IsInf(segDist, 0) {
			continue
		}
		qa, qb := quantize2(hits[0]), quantize2(hits[1])
		if qa == qb {
			continue
		}
		idx := len(segs)
		segs = append(segs, sliceSeg2D{a: hits[0], b: hits[1], qa: qa, qb: qb})
		adj[qa] = append(adj[qa], idx)
		adj[qb] = append(adj[qb], idx)
	}

	if len(segs) == 0 {
		return nil
	}

	var loops [][]math3d.Vec2
	for startIdx := range segs {
		if segs[startIdx].used {
			continue
		}
		segs[startIdx].used = true
		chain := []math3d.Vec2{segs[startIdx].a, segs[startIdx].b}
		startQ := segs[startIdx].qa
		curQ := segs[startIdx].qb

		// Extend forward.
		for {
			if curQ == startQ && len(chain) >= 3 {
				break
			}
			nextIdx := -1
			for _, cand := range adj[curQ] {
				if !segs[cand].used {
					nextIdx = cand
					break
				}
			}
			if nextIdx < 0 {
				break
			}
			segs[nextIdx].used = true
			if segs[nextIdx].qa == curQ {
				chain = append(chain, segs[nextIdx].b)
				curQ = segs[nextIdx].qb
			} else {
				chain = append(chain, segs[nextIdx].a)
				curQ = segs[nextIdx].qa
			}
		}

		// If open, also extend backward from startQ.
		if curQ != startQ {
			var prefix []math3d.Vec2
			backQ := startQ
			for {
				nextIdx := -1
				for _, cand := range adj[backQ] {
					if !segs[cand].used {
						nextIdx = cand
						break
					}
				}
				if nextIdx < 0 {
					break
				}
				segs[nextIdx].used = true
				if segs[nextIdx].qa == backQ {
					prefix = append(prefix, segs[nextIdx].b)
					backQ = segs[nextIdx].qb
				} else {
					prefix = append(prefix, segs[nextIdx].a)
					backQ = segs[nextIdx].qa
				}
			}
			if len(prefix) > 0 {
				rev := make([]math3d.Vec2, 0, len(prefix)+len(chain))
				for i := len(prefix) - 1; i >= 0; i-- {
					rev = append(rev, prefix[i])
				}
				chain = append(rev, chain...)
			}
		}

		// Drop duplicate closing point if closed loop.
		if len(chain) > 2 && chain[0].Dist(chain[len(chain)-1]) < 1e-4 {
			chain = chain[:len(chain)-1]
		}
		if len(chain) >= 2 {
			loops = append(loops, chain)
		}
	}

	sort.Slice(loops, func(i, j int) bool {
		ai := math.Abs(polygonSignedArea2D(loops[i]))
		aj := math.Abs(polygonSignedArea2D(loops[j]))
		if math.Abs(ai-aj) > 1e-9 {
			return ai > aj
		}
		if len(loops[i]) != len(loops[j]) {
			return len(loops[i]) > len(loops[j])
		}
		if len(loops[i]) > 0 {
			if loops[i][0].X != loops[j][0].X {
				return loops[i][0].X < loops[j][0].X
			}
			return loops[i][0].Y < loops[j][0].Y
		}
		return false
	})
	return loops
}

func polygonSignedArea2D(poly []math3d.Vec2) float64 {
	if len(poly) < 3 {
		return 0
	}
	sum := 0.0
	for i := 0; i < len(poly); i++ {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		sum += a.X*b.Y - b.X*a.Y
	}
	return 0.5 * sum
}
