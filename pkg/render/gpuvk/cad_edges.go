package gpuvk

import (
	"math"
	"runtime"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// ViewportShadingMode selects the CAD viewport surface and edge display style.
type ViewportShadingMode uint8

const (
	// ShadingCADWithEdges renders CATIA-style full-colored solid CAD overlaid with crisp dark edges (default).
	ShadingCADWithEdges ViewportShadingMode = iota
	// ShadingCAD renders CATIA-style full-colored solid CAD without edge lines.
	ShadingCAD
	// ShadingWireframe renders clean depth-buffered technical CAD hard-edge wireframe.
	ShadingWireframe
	// ShadingStudioPBR renders the dedicated Studio PBR 4x MSAA renderer.
	ShadingStudioPBR
)

// Backwards-compatible aliases (do not break external callers).
const (
	ShadingPBR          = ShadingCAD
	ShadingPBRWithEdges = ShadingCADWithEdges
)

// String returns the compact industrial toolbar label for the shading mode.
func (m ViewportShadingMode) String() string {
	switch m {
	case ShadingCADWithEdges:
		return "EDGES"
	case ShadingCAD:
		return "SHADED"
	case ShadingWireframe:
		return "WIRE"
	case ShadingStudioPBR:
		return "STUDIO"
	default:
		return "EDGES"
	}
}

// DefaultCADCreaseAngleDeg is the default dihedral angle threshold (degrees)
// above which an edge between two adjacent faces is emitted as a CAD hard edge.
const DefaultCADCreaseAngleDeg = 42.0

const (
	cadEdgeWeldScale  = 10000.0 // 1e-4 m (0.1 mm) vertex welding precision
	cadEdgeOffsetM    = 0.0022  // 2.2 mm outward bisector lift for zero z-fighting
	cadEdgeMinNormLen = 1e-6
)

// CADTriangle holds three 3D triangle vertices and an optional component ID for
// topological hard-edge extraction.
type CADTriangle struct {
	V0, V1, V2  [3]float32
	ComponentID uint32
}

// CADEdge represents an extracted topological crease, open boundary, or part-seam edge.
type CADEdge struct {
	A, B         [3]float32
	OffsetNormal [3]float32
	IsBoundary   bool
	IsCrease     bool
}

type weldPosKey32 struct {
	x, y, z int32
}

type weldSlot struct {
	key      weldPosKey32
	idPlus1  uint32 // 0 = empty slot, otherwise vertex ID + 1
}

type weldTable struct {
	slots  []weldSlot
	pos    [][3]float32
	head   []int32 // 1-based index into edge recs per welded vertex ID (0 = empty)
	mask   uint64
	nextID uint32
}

type cadEdgeScratch struct {
	slots   []weldSlot
	pos     [][3]float32
	head    []int32
	links   []edgeLink
	recs    []cadEdgeRec
	vertIDs []uint32
	hard    []CADEdge
	seams   []seamEdge
}

// Persistent bounded scratch pool (not evicted by GC between geometry rebuilds).
var (
	cadScratchMu   sync.Mutex
	cadScratchFree []*cadEdgeScratch
)

func acquireCADScratch() *cadEdgeScratch {
	cadScratchMu.Lock()
	if n := len(cadScratchFree); n > 0 {
		sc := cadScratchFree[n-1]
		cadScratchFree[n-1] = nil
		cadScratchFree = cadScratchFree[:n-1]
		cadScratchMu.Unlock()
		return sc
	}
	cadScratchMu.Unlock()
	return &cadEdgeScratch{}
}

func releaseCADScratch(sc *cadEdgeScratch) {
	// Cap retained capacity so one giant mesh doesn't pin >16 MB forever.
	if cap(sc.slots) > 1<<18 || cap(sc.recs) > 1<<18 || cap(sc.hard) > 1<<17 || cap(sc.seams) > 1<<17 {
		return
	}
	cadScratchMu.Lock()
	if len(cadScratchFree) < 12 {
		cadScratchFree = append(cadScratchFree, sc)
	}
	cadScratchMu.Unlock()
}

func nextPow2(n int) int {
	p := 64
	for p < n {
		p <<= 1
	}
	return p
}

func (sc *cadEdgeScratch) resetWeld(nTris int) weldTable {
	// Closed triangle meshes have ~nTris/2 unique vertices; size to nextPow2(nTris+nTris/4)
	// for ~0.40 load factor so the weld table stays hot in L2 cache.
	sz := nextPow2(nTris + nTris/4)
	if cap(sc.slots) < sz {
		sc.slots = make([]weldSlot, sz)
	} else {
		sc.slots = sc.slots[:sz]
		clear(sc.slots)
	}
	wantPos := nTris/2 + 64
	if cap(sc.pos) < wantPos {
		sc.pos = make([][3]float32, 0, wantPos)
	} else {
		sc.pos = sc.pos[:0]
	}
	if cap(sc.head) < wantPos {
		sc.head = make([]int32, 0, wantPos)
	} else {
		sc.head = sc.head[:0]
	}
	return weldTable{
		slots: sc.slots,
		pos:   sc.pos,
		head:  sc.head,
		mask:  uint64(sz - 1),
	}
}

func (sc *cadEdgeScratch) resetRecs(nTris int) ([]edgeLink, []cadEdgeRec) {
	expectedEdges := nTris + nTris/2 + nTris/8
	if cap(sc.links) < expectedEdges {
		sc.links = make([]edgeLink, 0, expectedEdges)
	} else {
		sc.links = sc.links[:0]
	}
	if cap(sc.recs) < expectedEdges {
		sc.recs = make([]cadEdgeRec, 0, expectedEdges)
	} else {
		sc.recs = sc.recs[:0]
	}
	return sc.links, sc.recs
}

func (sc *cadEdgeScratch) resetVertIDs(nVerts int) []uint32 {
	if cap(sc.vertIDs) < nVerts {
		sc.vertIDs = make([]uint32, nVerts)
	} else {
		sc.vertIDs = sc.vertIDs[:nVerts]
	}
	return sc.vertIDs
}

func fastWeldCoord(v float32) int32 {
	s := v * cadEdgeWeldScale
	if s >= 0 {
		return int32(s + 0.5)
	}
	return int32(s - 0.5)
}

func hashWeldKey32(k weldPosKey32) uint64 {
	h := uint64(uint32(k.x))*0x9E3779B185EBCA87 ^
		uint64(uint32(k.y))*0xC2B2AE3D27D4EB4F ^
		uint64(uint32(k.z))*0x165667B19E3779F9
	return h ^ (h >> 32)
}

func (wt *weldTable) grow() {
	old := wt.slots
	newSz := len(old) * 2
	slots := make([]weldSlot, newSz)
	mask := uint64(newSz - 1)
	for i := range old {
		s := old[i]
		if s.idPlus1 == 0 {
			continue
		}
		p := hashWeldKey32(s.key) & mask
		for slots[p].idPlus1 != 0 {
			p = (p + 1) & mask
		}
		slots[p] = s
	}
	wt.slots = slots
	wt.mask = mask
}

func (wt *weldTable) intern(x, y, z float32) uint32 {
	k := weldPosKey32{
		x: fastWeldCoord(x),
		y: fastWeldCoord(y),
		z: fastWeldCoord(z),
	}
	slots := wt.slots
	mask := wt.mask
	p := hashWeldKey32(k) & mask
	for {
		s := &slots[p]
		if s.idPlus1 == 0 {
			id := wt.nextID
			wt.nextID++
			s.key = k
			s.idPlus1 = id + 1
			wt.pos = append(wt.pos, [3]float32{x, y, z})
			wt.head = append(wt.head, 0)
			if int(wt.nextID)*10 >= len(slots)*7 {
				wt.grow()
			}
			return id
		}
		if s.key == k {
			return s.idPlus1 - 1
		}
		p = (p + 1) & mask
	}
}

const (
	cadEdgeFlagCrease    uint8 = 1 << 0
	cadEdgeFlagPartBound uint8 = 1 << 1
)

// edgeLink holds the 8-byte hot traversal fields (8 links per cache line) so
// adjacency walks never touch the larger cadEdgeRec payload until a match is found.
type edgeLink struct {
	vb   uint32
	next int32 // 1-based index into links/recs for next edge sharing vertex va (0 = end)
}

type cadEdgeRec struct {
	n0       [3]float32
	nSum     [3]float32
	centroid [3]float32
	va       uint32
	vb       uint32
	comp0    uint32
	count    uint16
	flags    uint8
}

// edgeAdjacency indexes undirected edges (va < vb) via a per-vertex singly-linked
// list into parallel flat []edgeLink and []cadEdgeRec slices.
type edgeAdjacency struct {
	head  []int32 // 1-based index into links/recs per welded vertex ID (0 = empty)
	links []edgeLink
	recs  []cadEdgeRec
}

func triFaceNormal(v0, v1, v2 [3]float32) ([3]float32, bool) {
	e1x, e1y, e1z := v1[0]-v0[0], v1[1]-v0[1], v1[2]-v0[2]
	e2x, e2y, e2z := v2[0]-v0[0], v2[1]-v0[1], v2[2]-v0[2]
	nx := e1y*e2z - e1z*e2y
	ny := e1z*e2x - e1x*e2z
	nz := e1x*e2y - e1y*e2x
	l := float32(math.Sqrt(float64(nx*nx + ny*ny + nz*nz)))
	if l <= cadEdgeMinNormLen {
		return [3]float32{}, false
	}
	invL := 1.0 / l
	return [3]float32{nx * invL, ny * invL, nz * invL}, true
}

func resolveEdgeOffsetNormal(rec *cadEdgeRec, p0, p1 [3]float32) [3]float32 {
	bx, by, bz := rec.nSum[0], rec.nSum[1], rec.nSum[2]
	bl := float32(math.Sqrt(float64(bx*bx + by*by + bz*bz)))
	if bl > 1e-4 {
		invBL := 1.0 / bl
		return [3]float32{bx * invBL, by * invBL, bz * invBL}
	}
	// Knife-edge fallback (e.g. 180 deg trailing edge): offset outward away from triangle centroid.
	mx := 0.5 * (p0[0] + p1[0])
	my := 0.5 * (p0[1] + p1[1])
	mz := 0.5 * (p0[2] + p1[2])
	ox, oy, oz := mx-rec.centroid[0], my-rec.centroid[1], mz-rec.centroid[2]
	ol := float32(math.Sqrt(float64(ox*ox + oy*oy + oz*oz)))
	if ol > 1e-5 {
		invOL := 1.0 / ol
		return [3]float32{ox * invOL, oy * invOL, oz * invOL}
	}
	return rec.n0
}

func (ea *edgeAdjacency) recordEdge(
	a, b uint32,
	fn, cent [3]float32,
	compID uint32,
	cosThresh float32,
) {
	if a == b {
		return
	}
	if b < a {
		a, b = b, a
	}
	links := ea.links
	for idx := ea.head[a]; idx != 0; {
		lk := links[idx-1]
		if lk.vb == b {
			rec := &ea.recs[idx-1]
			if rec.count < math.MaxUint16 {
				rec.count++
			}
			rec.nSum[0] += fn[0]
			rec.nSum[1] += fn[1]
			rec.nSum[2] += fn[2]
			if compID != 0 && rec.comp0 != 0 && compID != rec.comp0 {
				rec.flags |= cadEdgeFlagPartBound
			}
			dot := rec.n0[0]*fn[0] + rec.n0[1]*fn[1] + rec.n0[2]*fn[2]
			if dot <= cosThresh {
				rec.flags |= cadEdgeFlagCrease
			}
			return
		}
		idx = lk.next
	}
	newIdx := int32(len(ea.recs) + 1)
	ea.links = append(ea.links, edgeLink{vb: b, next: ea.head[a]})
	ea.recs = append(ea.recs, cadEdgeRec{
		n0:       fn,
		nSum:     fn,
		centroid: cent,
		va:       a,
		vb:       b,
		comp0:    compID,
		count:    1,
	})
	ea.head[a] = newIdx
}

func (ea *edgeAdjacency) recordTriangle(
	id0, id1, id2 uint32,
	v0, v1, v2 [3]float32,
	compID uint32,
	cosThresh float32,
) {
	fn, ok := triFaceNormal(v0, v1, v2)
	if !ok {
		return
	}
	const inv3 = float32(1.0 / 3.0)
	cent := [3]float32{
		(v0[0] + v1[0] + v2[0]) * inv3,
		(v0[1] + v1[1] + v2[1]) * inv3,
		(v0[2] + v1[2] + v2[2]) * inv3,
	}
	ea.recordEdge(id0, id1, fn, cent, compID, cosThresh)
	ea.recordEdge(id1, id2, fn, cent, compID, cosThresh)
	ea.recordEdge(id2, id0, fn, cent, compID, cosThresh)
}

func countHardEdges(recs []cadEdgeRec) int {
	hardCount := 0
	for i := range recs {
		rec := &recs[i]
		if rec.count == 1 || rec.count >= 3 || (rec.flags&(cadEdgeFlagCrease|cadEdgeFlagPartBound)) != 0 {
			hardCount++
		}
	}
	return hardCount
}

func appendHardEdges(out []CADEdge, recs []cadEdgeRec, weldPos [][3]float32) []CADEdge {
	for i := range recs {
		rec := &recs[i]
		isBoundary := rec.count == 1
		isCrease := (rec.flags&(cadEdgeFlagCrease|cadEdgeFlagPartBound)) != 0 || rec.count >= 3
		if !isBoundary && !isCrease {
			continue
		}
		p0 := weldPos[rec.va]
		p1 := weldPos[rec.vb]
		out = append(out, CADEdge{
			A:            p0,
			B:            p1,
			OffsetNormal: resolveEdgeOffsetNormal(rec, p0, p1),
			IsBoundary:   isBoundary,
			IsCrease:     isCrease,
		})
	}
	return out
}

func collectHardEdges(recs []cadEdgeRec, weldPos [][3]float32) []CADEdge {
	hardCount := countHardEdges(recs)
	if hardCount == 0 {
		return []CADEdge{}
	}
	out := make([]CADEdge, 0, hardCount)
	return appendHardEdges(out, recs, weldPos)
}

// seamEdge carries an open chunk-boundary edge (local count == 1) so parallel
// chunk workers only serialize the ~3-5% of edges that cross chunk boundaries.
type seamEdge struct {
	p0, p1   [3]float32
	n0       [3]float32
	centroid [3]float32
	compID   uint32
}

func splitHardAndSeamEdgesScratch(recs []cadEdgeRec, weldPos [][3]float32, dstHard []CADEdge, dstSeams []seamEdge) (hard []CADEdge, seams []seamEdge) {
	hardCount := 0
	seamCount := 0
	for i := range recs {
		rec := &recs[i]
		if rec.count == 1 {
			seamCount++
		} else if rec.count >= 3 || (rec.flags&(cadEdgeFlagCrease|cadEdgeFlagPartBound)) != 0 {
			hardCount++
		}
	}
	if cap(dstHard) < hardCount {
		hard = make([]CADEdge, 0, hardCount)
	} else {
		hard = dstHard[:0]
	}
	if cap(dstSeams) < seamCount {
		seams = make([]seamEdge, 0, seamCount)
	} else {
		seams = dstSeams[:0]
	}
	for i := range recs {
		rec := &recs[i]
		if rec.count == 1 {
			p0 := weldPos[rec.va]
			p1 := weldPos[rec.vb]
			seams = append(seams, seamEdge{
				p0:       p0,
				p1:       p1,
				n0:       rec.n0,
				centroid: rec.centroid,
				compID:   rec.comp0,
			})
			continue
		}
		if rec.count >= 3 || (rec.flags&(cadEdgeFlagCrease|cadEdgeFlagPartBound)) != 0 {
			p0 := weldPos[rec.va]
			p1 := weldPos[rec.vb]
			hard = append(hard, CADEdge{
				A:            p0,
				B:            p1,
				OffsetNormal: resolveEdgeOffsetNormal(rec, p0, p1),
				IsBoundary:   false,
				IsCrease:     true,
			})
		}
	}
	return hard, seams
}

func mergeChunkScratches(scratches []*cadEdgeScratch, cosThresh float32) []CADEdge {
	totalSeams := 0
	totalHard := 0
	for _, sc := range scratches {
		if sc == nil {
			continue
		}
		totalHard += len(sc.hard)
		totalSeams += len(sc.seams)
	}
	var mergeSc *cadEdgeScratch
	var mergeRecs []cadEdgeRec
	var mergePos [][3]float32
	seamHardCount := 0
	if totalSeams > 0 {
		mergeSc = acquireCADScratch()
		wt := mergeSc.resetWeld(totalSeams)
		links, recs := mergeSc.resetRecs(totalSeams)
		ea := edgeAdjacency{links: links, recs: recs}
		for _, sc := range scratches {
			if sc == nil {
				continue
			}
			sl := sc.seams
			for i := range sl {
				se := &sl[i]
				id0 := wt.intern(se.p0[0], se.p0[1], se.p0[2])
				id1 := wt.intern(se.p1[0], se.p1[1], se.p1[2])
				ea.head = wt.head
				ea.recordEdge(id0, id1, se.n0, se.centroid, se.compID, cosThresh)
			}
		}
		mergeRecs = ea.recs
		mergePos = wt.pos
		seamHardCount = countHardEdges(mergeRecs)
		mergeSc.slots = wt.slots
		mergeSc.pos = wt.pos
		mergeSc.head = wt.head
		mergeSc.links = ea.links
		mergeSc.recs = ea.recs
	}
	total := totalHard + seamHardCount
	var out []CADEdge
	if total == 0 {
		out = []CADEdge{}
	} else {
		out = make([]CADEdge, 0, total)
		for _, sc := range scratches {
			if sc != nil && len(sc.hard) > 0 {
				out = append(out, sc.hard...)
			}
		}
		if seamHardCount > 0 {
			out = appendHardEdges(out, mergeRecs, mergePos)
		}
	}
	if mergeSc != nil {
		releaseCADScratch(mergeSc)
	}
	for _, sc := range scratches {
		if sc != nil {
			releaseCADScratch(sc)
		}
	}
	return out
}

func extractCADChunk(tris []CADTriangle, cosThresh float32) *cadEdgeScratch {
	nTris := len(tris)
	sc := acquireCADScratch()
	wt := sc.resetWeld(nTris)
	links, recs := sc.resetRecs(nTris)
	ea := edgeAdjacency{links: links, recs: recs}
	const inv3 = float32(1.0 / 3.0)
	for t := range tris {
		tri := &tris[t]
		fn, ok := triFaceNormal(tri.V0, tri.V1, tri.V2)
		if !ok {
			continue
		}
		id0 := wt.intern(tri.V0[0], tri.V0[1], tri.V0[2])
		id1 := wt.intern(tri.V1[0], tri.V1[1], tri.V1[2])
		id2 := wt.intern(tri.V2[0], tri.V2[1], tri.V2[2])
		ea.head = wt.head
		cent := [3]float32{
			(tri.V0[0] + tri.V1[0] + tri.V2[0]) * inv3,
			(tri.V0[1] + tri.V1[1] + tri.V2[1]) * inv3,
			(tri.V0[2] + tri.V1[2] + tri.V2[2]) * inv3,
		}
		ea.recordEdge(id0, id1, fn, cent, tri.ComponentID, cosThresh)
		ea.recordEdge(id1, id2, fn, cent, tri.ComponentID, cosThresh)
		ea.recordEdge(id2, id0, fn, cent, tri.ComponentID, cosThresh)
	}
	sc.hard, sc.seams = splitHardAndSeamEdgesScratch(ea.recs, wt.pos, sc.hard, sc.seams)
	sc.slots = wt.slots
	sc.pos = wt.pos
	sc.head = wt.head
	sc.links = ea.links
	sc.recs = ea.recs
	return sc
}

func extractMeshChunk(pos []float32, indices, compIDs []uint32, t0, t1 int, cosThresh float32) *cadEdgeScratch {
	nTris := t1 - t0
	sc := acquireCADScratch()
	wt := sc.resetWeld(nTris)
	links, recs := sc.resetRecs(nTris)
	ea := edgeAdjacency{links: links, recs: recs}
	const inv3 = float32(1.0 / 3.0)
	hasComps := len(compIDs) >= t1
	for t := t0; t < t1; t++ {
		t3 := t * 3
		vi0 := indices[t3]
		vi1 := indices[t3+1]
		vi2 := indices[t3+2]
		p0b, p1b, p2b := vi0*3, vi1*3, vi2*3
		v0 := [3]float32{pos[p0b], pos[p0b+1], pos[p0b+2]}
		v1 := [3]float32{pos[p1b], pos[p1b+1], pos[p1b+2]}
		v2 := [3]float32{pos[p2b], pos[p2b+1], pos[p2b+2]}
		fn, ok := triFaceNormal(v0, v1, v2)
		if !ok {
			continue
		}
		id0 := wt.intern(v0[0], v0[1], v0[2])
		id1 := wt.intern(v1[0], v1[1], v1[2])
		id2 := wt.intern(v2[0], v2[1], v2[2])
		ea.head = wt.head
		var compID uint32
		if hasComps {
			compID = compIDs[t]
		} else if t < len(compIDs) {
			compID = compIDs[t]
		}
		cent := [3]float32{
			(v0[0] + v1[0] + v2[0]) * inv3,
			(v0[1] + v1[1] + v2[1]) * inv3,
			(v0[2] + v1[2] + v2[2]) * inv3,
		}
		ea.recordEdge(id0, id1, fn, cent, compID, cosThresh)
		ea.recordEdge(id1, id2, fn, cent, compID, cosThresh)
		ea.recordEdge(id2, id0, fn, cent, compID, cosThresh)
	}
	sc.hard, sc.seams = splitHardAndSeamEdgesScratch(ea.recs, wt.pos, sc.hard, sc.seams)
	sc.slots = wt.slots
	sc.pos = wt.pos
	sc.head = wt.head
	sc.links = ea.links
	sc.recs = ea.recs
	return sc
}

// ExtractCADHardEdges welds vertices at 1e-4 m precision and returns only
// topological hard/crease edges (dihedral angle >= creaseAngleDeg), non-manifold
// junctions, component seams, and open boundary edges (count == 1).
// Smooth curved tessellation edges and coplanar quad diagonals are suppressed.
func ExtractCADHardEdges(tris []CADTriangle, creaseAngleDeg float64) []CADEdge {
	if len(tris) == 0 {
		return []CADEdge{}
	}
	if creaseAngleDeg <= 0 {
		creaseAngleDeg = DefaultCADCreaseAngleDeg
	}
	cosThresh := float32(math.Cos(creaseAngleDeg * math.Pi / 180.0))

	nTris := len(tris)
	workers := min(max(runtime.GOMAXPROCS(0), 1), 6)
	if nTris >= 2048 && workers > 1 {
		if nTris < 8192 {
			workers = min(workers, 4)
		}
		var scratchesBuf [6]*cadEdgeScratch
		workers = min(workers, len(scratchesBuf))
		scratches := scratchesBuf[:workers]
		chunk := (nTris + workers - 1) / workers
		var wg sync.WaitGroup
		for w := 1; w < workers; w++ {
			s0 := w * chunk
			if s0 >= nTris {
				break
			}
			s1 := min(s0+chunk, nTris)
			wg.Add(1)
			go func(idx, a, b int) {
				defer wg.Done()
				scratches[idx] = extractCADChunk(tris[a:b], cosThresh)
			}(w, s0, s1)
		}
		scratches[0] = extractCADChunk(tris[:min(chunk, nTris)], cosThresh)
		wg.Wait()
		return mergeChunkScratches(scratches, cosThresh)
	}

	sc := acquireCADScratch()
	wt := sc.resetWeld(nTris)
	links, recs := sc.resetRecs(nTris)
	ea := edgeAdjacency{links: links, recs: recs}

	const inv3 = float32(1.0 / 3.0)
	for t := range tris {
		tri := &tris[t]
		fn, ok := triFaceNormal(tri.V0, tri.V1, tri.V2)
		if !ok {
			continue
		}
		id0 := wt.intern(tri.V0[0], tri.V0[1], tri.V0[2])
		id1 := wt.intern(tri.V1[0], tri.V1[1], tri.V1[2])
		id2 := wt.intern(tri.V2[0], tri.V2[1], tri.V2[2])
		ea.head = wt.head
		cent := [3]float32{
			(tri.V0[0] + tri.V1[0] + tri.V2[0]) * inv3,
			(tri.V0[1] + tri.V1[1] + tri.V2[1]) * inv3,
			(tri.V0[2] + tri.V1[2] + tri.V2[2]) * inv3,
		}
		ea.recordEdge(id0, id1, fn, cent, tri.ComponentID, cosThresh)
		ea.recordEdge(id1, id2, fn, cent, tri.ComponentID, cosThresh)
		ea.recordEdge(id2, id0, fn, cent, tri.ComponentID, cosThresh)
	}
	out := collectHardEdges(ea.recs, wt.pos)

	sc.slots = wt.slots
	sc.pos = wt.pos
	sc.head = wt.head
	sc.links = ea.links
	sc.recs = ea.recs
	releaseCADScratch(sc)
	return out
}

// ExtractMeshCADHardEdges extracts CAD hard/boundary edges directly from a
// scene.MeshBuffer without allocating an intermediate triangle slice.
func ExtractMeshCADHardEdges(m *scene.MeshBuffer, creaseAngleDeg float64) []CADEdge {
	return extractMeshCADHardEdgesWorkers(m, creaseAngleDeg, 6)
}

func extractMeshCADHardEdgesWorkers(m *scene.MeshBuffer, creaseAngleDeg float64, maxWorkers int) []CADEdge {
	if m == nil || m.TriangleCount() == 0 {
		return []CADEdge{}
	}
	if creaseAngleDeg <= 0 {
		creaseAngleDeg = DefaultCADCreaseAngleDeg
	}
	cosThresh := float32(math.Cos(creaseAngleDeg * math.Pi / 180.0))
	nTris := m.TriangleCount()
	pos := m.Positions
	indices := m.Indices
	compIDs := m.ComponentID
	nVerts := len(pos) / 3

	workers := min(max(runtime.GOMAXPROCS(0), 1), maxWorkers)
	if nTris >= 2048 && workers > 1 {
		if nTris < 8192 {
			workers = min(workers, 4)
		}
		var scratchesBuf [6]*cadEdgeScratch
		workers = min(workers, len(scratchesBuf))
		scratches := scratchesBuf[:workers]
		chunk := (nTris + workers - 1) / workers
		var wg sync.WaitGroup
		for w := 1; w < workers; w++ {
			s0 := w * chunk
			if s0 >= nTris {
				break
			}
			s1 := min(s0+chunk, nTris)
			wg.Add(1)
			go func(idx, a, b int) {
				defer wg.Done()
				scratches[idx] = extractMeshChunk(pos, indices, compIDs, a, b, cosThresh)
			}(w, s0, s1)
		}
		scratches[0] = extractMeshChunk(pos, indices, compIDs, 0, min(chunk, nTris), cosThresh)
		wg.Wait()
		return mergeChunkScratches(scratches, cosThresh)
	}

	sc := acquireCADScratch()
	wt := sc.resetWeld(nTris)
	links, recs := sc.resetRecs(nTris)
	ea := edgeAdjacency{links: links, recs: recs}

	const inv3 = float32(1.0 / 3.0)
	if nVerts <= nTris*2 {
		// Indexed mesh with shared vertices: weld each vertex once.
		vertIDs := sc.resetVertIDs(nVerts)
		for v := range nVerts {
			b := v * 3
			vertIDs[v] = wt.intern(pos[b], pos[b+1], pos[b+2])
		}
		ea.head = wt.head
		for t := range nTris {
			t3 := t * 3
			vi0 := indices[t3]
			vi1 := indices[t3+1]
			vi2 := indices[t3+2]
			p0b, p1b, p2b := vi0*3, vi1*3, vi2*3
			v0 := [3]float32{pos[p0b], pos[p0b+1], pos[p0b+2]}
			v1 := [3]float32{pos[p1b], pos[p1b+1], pos[p1b+2]}
			v2 := [3]float32{pos[p2b], pos[p2b+1], pos[p2b+2]}
			var compID uint32
			if t < len(compIDs) {
				compID = compIDs[t]
			}
			ea.recordTriangle(vertIDs[vi0], vertIDs[vi1], vertIDs[vi2], v0, v1, v2, compID, cosThresh)
		}
	} else {
		// Unindexed triangle soup (nVerts ~ 3*nTris): single-pass weld + edge accumulation.
		for t := range nTris {
			t3 := t * 3
			vi0 := indices[t3]
			vi1 := indices[t3+1]
			vi2 := indices[t3+2]
			p0b, p1b, p2b := vi0*3, vi1*3, vi2*3
			v0 := [3]float32{pos[p0b], pos[p0b+1], pos[p0b+2]}
			v1 := [3]float32{pos[p1b], pos[p1b+1], pos[p1b+2]}
			v2 := [3]float32{pos[p2b], pos[p2b+1], pos[p2b+2]}
			fn, ok := triFaceNormal(v0, v1, v2)
			if !ok {
				continue
			}
			id0 := wt.intern(v0[0], v0[1], v0[2])
			id1 := wt.intern(v1[0], v1[1], v1[2])
			id2 := wt.intern(v2[0], v2[1], v2[2])
			ea.head = wt.head
			var compID uint32
			if t < len(compIDs) {
				compID = compIDs[t]
			}
			cent := [3]float32{
				(v0[0] + v1[0] + v2[0]) * inv3,
				(v0[1] + v1[1] + v2[1]) * inv3,
				(v0[2] + v1[2] + v2[2]) * inv3,
			}
			ea.recordEdge(id0, id1, fn, cent, compID, cosThresh)
			ea.recordEdge(id1, id2, fn, cent, compID, cosThresh)
			ea.recordEdge(id2, id0, fn, cent, compID, cosThresh)
		}
	}

	out := collectHardEdges(ea.recs, wt.pos)
	sc.slots = wt.slots
	sc.pos = wt.pos
	sc.head = wt.head
	sc.links = ea.links
	sc.recs = ea.recs
	releaseCADScratch(sc)
	return out
}

// cadHardEdgeColor returns the crisp SolidWorks/CATIA ink color for the active
// viewport shading mode and UI theme.
func cadHardEdgeColor(mode ViewportShadingMode, darkTheme bool) [4]float32 {
	if mode == ShadingWireframe {
		if darkTheme {
			return [4]float32{210.0 / 255.0, 224.0 / 255.0, 240.0 / 255.0, 0.94}
		}
		return [4]float32{17.0 / 255.0, 21.0 / 255.0, 28.0 / 255.0, 0.95}
	}
	// ShadingCADWithEdges: crisp dark charcoal/black ink (#0D1016 dark, #0A0D12 light).
	if darkTheme {
		return [4]float32{13.0 / 255.0, 16.0 / 255.0, 22.0 / 255.0, 0.95}
	}
	return [4]float32{10.0 / 255.0, 13.0 / 255.0, 18.0 / 255.0, 0.96}
}

func appendCADEdgeVerts(
	dst []lineVertex,
	edges []CADEdge,
	col [4]float32,
	offsetM float32,
) []lineVertex {
	if len(edges) == 0 {
		return dst
	}
	if need := len(dst) + len(edges)*2; cap(dst) < need {
		grown := make([]lineVertex, len(dst), need)
		copy(grown, dst)
		dst = grown
	}
	r, g, b, a := col[0], col[1], col[2], col[3]
	for _, e := range edges {
		ox := e.OffsetNormal[0] * offsetM
		oy := e.OffsetNormal[1] * offsetM
		oz := e.OffsetNormal[2] * offsetM
		dst = append(dst,
			lineVertex{
				px: e.A[0] + ox, py: e.A[1] + oy, pz: e.A[2] + oz,
				r: r, g: g, b: b, a: a,
			},
			lineVertex{
				px: e.B[0] + ox, py: e.B[1] + oy, pz: e.B[2] + oz,
				r: r, g: g, b: b, a: a,
			},
		)
	}
	return dst
}

func appendCADHardEdgeLines(
	dst []lineVertex,
	m *scene.MeshBuffer,
	creaseAngleDeg float64,
	col [4]float32,
	offsetM float32,
) []lineVertex {
	edges := ExtractMeshCADHardEdges(m, creaseAngleDeg)
	return appendCADEdgeVerts(dst, edges, col, offsetM)
}
