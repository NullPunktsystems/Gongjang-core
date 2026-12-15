package hlr

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

type quantPt3 struct {
	x, y, z int64
}

func quantize3(p math3d.Vec3) quantPt3 {
	return quantPt3{
		x: int64(math.Round(p.X * 1e4)),
		y: int64(math.Round(p.Y * 1e4)),
		z: int64(math.Round(p.Z * 1e4)),
	}
}

type hlrWeldSlot struct {
	key     quantPt3
	idPlus1 uint32
}

type hlrWeldTable struct {
	slots  []hlrWeldSlot
	mask   uint64
	nextID uint32
}

func nextHLRPow2(n int) int {
	p := 64
	for p < n {
		p <<= 1
	}
	return p
}

func newHLRWeldTable(nTris int) hlrWeldTable {
	sz := nextHLRPow2(nTris * 2)
	return hlrWeldTable{
		slots: make([]hlrWeldSlot, sz),
		mask:  uint64(sz - 1),
	}
}

func hashQuantPt3(k quantPt3) uint64 {
	h := uint64(k.x)*0x9E3779B185EBCA87 ^
		uint64(k.y)*0xC2B2AE3D27D4EB4F ^
		uint64(k.z)*0x165667B19E3779F9
	return h ^ (h >> 32)
}

func (wt *hlrWeldTable) grow() {
	old := wt.slots
	newSz := len(old) * 2
	slots := make([]hlrWeldSlot, newSz)
	mask := uint64(newSz - 1)
	for i := range old {
		s := old[i]
		if s.idPlus1 == 0 {
			continue
		}
		p := hashQuantPt3(s.key) & mask
		for slots[p].idPlus1 != 0 {
			p = (p + 1) & mask
		}
		slots[p] = s
	}
	wt.slots = slots
	wt.mask = mask
}

func (wt *hlrWeldTable) intern(p math3d.Vec3) uint32 {
	k := quantize3(p)
	slots := wt.slots
	mask := wt.mask
	idx := hashQuantPt3(k) & mask
	for {
		s := &slots[idx]
		if s.idPlus1 == 0 {
			id := wt.nextID
			wt.nextID++
			s.key = k
			s.idPlus1 = id + 1
			if int(wt.nextID)*10 >= len(slots)*7 {
				wt.grow()
			}
			return id
		}
		if s.key == k {
			return s.idPlus1 - 1
		}
		idx = (idx + 1) & mask
	}
}

type topoEdge struct {
	a, b       math3d.Vec3
	n0, n1     math3d.Vec3
	extraNorms []math3d.Vec3
	faceCount  int
	minDot     float64
	vb         uint32
	next       int32 // 1-based index into edges for next edge sharing vertex va (0 = end)
}

// buildMeshTopology welds triangle edges at 1e-4 m (0.1 mm) and precomputes
// camera-independent face normals and minimum dihedral dot products once per mesh.
func buildMeshTopology(tris []Tri3D) []topoEdge {
	nTris := len(tris)
	if nTris == 0 {
		return nil
	}

	// Pass 1: weld unique vertices into dense uint32 IDs via a flat open-addressed table.
	wt := newHLRWeldTable(nTris)
	vIDs := make([]uint32, nTris*3)
	for t := range tris {
		tr := &tris[t]
		base := t * 3
		vIDs[base] = wt.intern(tr.A)
		vIDs[base+1] = wt.intern(tr.B)
		vIDs[base+2] = wt.intern(tr.C)
	}

	// Pass 2: accumulate undirected edges in per-vertex linked lists backed by flat []topoEdge.
	head := make([]int32, wt.nextID)
	edges := make([]topoEdge, 0, nTris+nTris/2+nTris/8)

	addEdge := func(va, vb uint32, p0, p1, n math3d.Vec3) {
		if va == vb {
			return
		}
		if vb < va {
			va, vb = vb, va
			p0, p1 = p1, p0
		}
		for idx := head[va]; idx != 0; idx = edges[idx-1].next {
			te := &edges[idx-1]
			if te.vb == vb {
				switch te.faceCount {
				case 1:
					te.n1 = n
					te.minDot = te.n0.Dot(n)
				default:
					if d := te.n0.Dot(n); d < te.minDot {
						te.minDot = d
					}
					if d := te.n1.Dot(n); d < te.minDot {
						te.minDot = d
					}
					for _, en := range te.extraNorms {
						if d := en.Dot(n); d < te.minDot {
							te.minDot = d
						}
					}
					te.extraNorms = append(te.extraNorms, n)
				}
				te.faceCount++
				return
			}
		}
		newIdx := int32(len(edges) + 1)
		edges = append(edges, topoEdge{
			a:         p0,
			b:         p1,
			n0:        n,
			faceCount: 1,
			minDot:    1.0,
			vb:        vb,
			next:      head[va],
		})
		head[va] = newIdx
	}

	for t := range tris {
		tr := &tris[t]
		e1 := tr.B.Sub(tr.A)
		e2 := tr.C.Sub(tr.A)
		n := e1.Cross(e2)
		nLen := math.Sqrt(n.Dot(n))
		if nLen < 1e-12 || math.IsNaN(nLen) || math.IsInf(nLen, 0) {
			continue
		}
		n = n.Scale(1.0 / nLen)
		base := t * 3
		id0, id1, id2 := vIDs[base], vIDs[base+1], vIDs[base+2]
		addEdge(id0, id1, tr.A, tr.B, n)
		addEdge(id1, id2, tr.B, tr.C, n)
		addEdge(id2, id0, tr.C, tr.A, n)
	}
	return edges
}
