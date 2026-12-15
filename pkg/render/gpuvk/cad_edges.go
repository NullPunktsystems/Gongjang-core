package gpuvk

import (
	"math"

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
const DefaultCADCreaseAngleDeg = 28.0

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
	mask   uint64
	nextID uint32
}

func nextPow2(n int) int {
	p := 64
	for p < n {
		p <<= 1
	}
	return p
}

func newWeldTable(nTris int) weldTable {
	// Closed triangle meshes have ~nTris/2 unique vertices; size to nextPow2(nTris*2)
	// for ~0.25 load factor (minimal linear-probe chains).
	sz := nextPow2(nTris * 2)
	return weldTable{
		slots: make([]weldSlot, sz),
		pos:   make([][3]float32, 0, nTris/2+64),
		mask:  uint64(sz - 1),
	}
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
		x: int32(math.Round(float64(x) * cadEdgeWeldScale)),
		y: int32(math.Round(float64(y) * cadEdgeWeldScale)),
		z: int32(math.Round(float64(z) * cadEdgeWeldScale)),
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

type cadEdgeRec struct {
	n0       [3]float32
	nSum     [3]float32
	centroid [3]float32
	next     int32 // 1-based index into recs for next edge sharing vertex va (0 = end)
	va       uint32
	vb       uint32
	comp0    uint32
	count    uint16
	flags    uint8
}

// edgeAdjacency indexes undirected edges (va < vb) via a per-vertex singly-linked
// list into a flat []cadEdgeRec slice. Because triangle meshes have average degree ~6,
// each vertex's list averages ~3 entries, eliminating the 4 MB edge hash table.
type edgeAdjacency struct {
	head []int32 // 1-based index into recs per welded vertex ID (0 = empty)
	recs []cadEdgeRec
}

func newEdgeAdjacency(numVerts, nTris int) edgeAdjacency {
	expectedEdges := nTris + nTris/2 + nTris/8
	return edgeAdjacency{
		head: make([]int32, numVerts),
		recs: make([]cadEdgeRec, 0, expectedEdges),
	}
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
	recs := ea.recs
	for idx := ea.head[a]; idx != 0; idx = recs[idx-1].next {
		rec := &recs[idx-1]
		if rec.vb == b {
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
	}
	newIdx := int32(len(ea.recs) + 1)
	ea.recs = append(ea.recs, cadEdgeRec{
		n0:       fn,
		nSum:     fn,
		centroid: cent,
		next:     ea.head[a],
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

func collectHardEdges(recs []cadEdgeRec, weldPos [][3]float32) []CADEdge {
	hardCount := 0
	for i := range recs {
		rec := &recs[i]
		if rec.count == 1 || rec.count >= 3 || (rec.flags&(cadEdgeFlagCrease|cadEdgeFlagPartBound)) != 0 {
			hardCount++
		}
	}
	if hardCount == 0 {
		return []CADEdge{}
	}
	out := make([]CADEdge, 0, hardCount)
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

	// Pass 1: weld unique vertex positions into dense uint32 IDs via a flat open-addressed table.
	nTris := len(tris)
	wt := newWeldTable(nTris)
	vIDs := make([]uint32, nTris*3)
	for t := range tris {
		tri := &tris[t]
		base := t * 3
		vIDs[base] = wt.intern(tri.V0[0], tri.V0[1], tri.V0[2])
		vIDs[base+1] = wt.intern(tri.V1[0], tri.V1[1], tri.V1[2])
		vIDs[base+2] = wt.intern(tri.V2[0], tri.V2[1], tri.V2[2])
	}

	// Pass 2: accumulate undirected edges in per-vertex adjacency lists backed by flat []cadEdgeRec.
	ea := newEdgeAdjacency(int(wt.nextID), nTris)
	for t := range tris {
		tri := &tris[t]
		base := t * 3
		ea.recordTriangle(
			vIDs[base],
			vIDs[base+1],
			vIDs[base+2],
			tri.V0,
			tri.V1,
			tri.V2,
			tri.ComponentID,
			cosThresh,
		)
	}
	return collectHardEdges(ea.recs, wt.pos)
}

// ExtractMeshCADHardEdges extracts CAD hard/boundary edges directly from a
// scene.MeshBuffer without allocating an intermediate triangle slice.
func ExtractMeshCADHardEdges(m *scene.MeshBuffer, creaseAngleDeg float64) []CADEdge {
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

	// Pass 1: weld unique vertex positions once per vertex into dense uint32 IDs.
	wt := newWeldTable(max(nTris, nVerts))
	vertIDs := make([]uint32, nVerts)
	for v := range nVerts {
		b := v * 3
		vertIDs[v] = wt.intern(pos[b], pos[b+1], pos[b+2])
	}

	// Pass 2: accumulate undirected edges in per-vertex adjacency lists backed by flat []cadEdgeRec.
	ea := newEdgeAdjacency(int(wt.nextID), nTris)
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
		ea.recordTriangle(
			vertIDs[vi0],
			vertIDs[vi1],
			vertIDs[vi2],
			v0,
			v1,
			v2,
			compID,
			cosThresh,
		)
	}
	return collectHardEdges(ea.recs, wt.pos)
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
