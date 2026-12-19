package hlr

import (
	"math"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

type quantPt3 struct {
	x, y, z int64
}

func fastRoundInt64(v float64) int64 {
	if v >= 0 {
		return int64(v + 0.5)
	}
	return int64(v - 0.5)
}

func quantize3(p math3d.Vec3) quantPt3 {
	return quantPt3{
		x: fastRoundInt64(p.X * 1e4),
		y: fastRoundInt64(p.Y * 1e4),
		z: fastRoundInt64(p.Z * 1e4),
	}
}

type hlrWeldSlot struct {
	key     quantPt3
	idPlus1 uint32
}

type hlrEdgeLink struct {
	vb   uint32
	next int32 // 1-based index into edges/links for next edge sharing vertex va (0 = end)
}

type hlrTopoScratch struct {
	slots []hlrWeldSlot
	head  []int32
	links []hlrEdgeLink
}

var (
	hlrTopoScratchMu   sync.Mutex
	hlrTopoScratchFree []*hlrTopoScratch
)

func acquireHLRTopoScratch() *hlrTopoScratch {
	hlrTopoScratchMu.Lock()
	if n := len(hlrTopoScratchFree); n > 0 {
		sc := hlrTopoScratchFree[n-1]
		hlrTopoScratchFree[n-1] = nil
		hlrTopoScratchFree = hlrTopoScratchFree[:n-1]
		hlrTopoScratchMu.Unlock()
		return sc
	}
	hlrTopoScratchMu.Unlock()
	return &hlrTopoScratch{}
}

func releaseHLRTopoScratch(sc *hlrTopoScratch) {
	if cap(sc.slots) > 1<<18 || cap(sc.links) > 1<<18 {
		return
	}
	hlrTopoScratchMu.Lock()
	if len(hlrTopoScratchFree) < 8 {
		hlrTopoScratchFree = append(hlrTopoScratchFree, sc)
	}
	hlrTopoScratchMu.Unlock()
}

type hlrWeldTable struct {
	slots  []hlrWeldSlot
	head   []int32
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

func (sc *hlrTopoScratch) resetWeld(nTris int) hlrWeldTable {
	sz := nextHLRPow2(nTris + nTris/4)
	if cap(sc.slots) < sz {
		sc.slots = make([]hlrWeldSlot, sz)
	} else {
		sc.slots = sc.slots[:sz]
		clear(sc.slots)
	}
	wantHead := nTris/2 + 64
	if cap(sc.head) < wantHead {
		sc.head = make([]int32, 0, wantHead)
	} else {
		sc.head = sc.head[:0]
	}
	return hlrWeldTable{
		slots: sc.slots,
		head:  sc.head,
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
			wt.head = append(wt.head, 0)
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
	minDot     float64
	faceCount  int
}

// buildMeshTopology welds triangle edges at 1e-4 m (0.1 mm) and precomputes
// camera-independent face normals and minimum dihedral dot products once per mesh.
func buildMeshTopology(tris []Tri3D) []topoEdge {
	nTris := len(tris)
	if nTris == 0 {
		return nil
	}

	sc := acquireHLRTopoScratch()
	wt := sc.resetWeld(nTris)
	edgeCap := nTris + nTris/2 + nTris/8
	if cap(sc.links) < edgeCap {
		sc.links = make([]hlrEdgeLink, 0, edgeCap)
	} else {
		sc.links = sc.links[:0]
	}
	links := sc.links
	edges := make([]topoEdge, 0, edgeCap)

	addEdge := func(va, vb uint32, p0, p1, n math3d.Vec3) {
		if va == vb {
			return
		}
		if vb < va {
			va, vb = vb, va
			p0, p1 = p1, p0
		}
		head := wt.head
		for idx := head[va]; idx != 0; {
			lk := links[idx-1]
			if lk.vb == vb {
				te := &edges[idx-1]
				if te.faceCount == 1 {
					te.n1 = n
					te.minDot = te.n0.Dot(n)
				} else {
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
			idx = lk.next
		}
		newIdx := int32(len(edges) + 1)
		links = append(links, hlrEdgeLink{vb: vb, next: head[va]})
		edges = append(edges, topoEdge{
			a:         p0,
			b:         p1,
			n0:        n,
			faceCount: 1,
			minDot:    1.0,
		})
		head[va] = newIdx
	}

	for t := range tris {
		tr := &tris[t]
		e1 := tr.B.Sub(tr.A)
		e2 := tr.C.Sub(tr.A)
		n := e1.Cross(e2)
		nLenSq := n.X*n.X + n.Y*n.Y + n.Z*n.Z
		if nLenSq < 1e-24 || math.IsNaN(nLenSq) || math.IsInf(nLenSq, 0) {
			continue
		}
		n = n.Scale(1.0 / math.Sqrt(nLenSq))
		id0 := wt.intern(tr.A)
		id1 := wt.intern(tr.B)
		id2 := wt.intern(tr.C)
		addEdge(id0, id1, tr.A, tr.B, n)
		addEdge(id1, id2, tr.B, tr.C, n)
		addEdge(id2, id0, tr.C, tr.A, n)
	}

	sc.slots = wt.slots
	sc.head = wt.head
	sc.links = links
	releaseHLRTopoScratch(sc)
	return edges
}
