package cadexport

import (
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

type quantVertexKey struct {
	x, y, z int64
}

func fastStepRound(v float64) int64 {
	if v >= 0 {
		return int64(v + 0.5)
	}
	return int64(v - 0.5)
}

func makeQuantVertexKey(p math3d.Vec3) quantVertexKey {
	return quantVertexKey{
		x: fastStepRound(p.X * stepVertexQuant),
		y: fastStepRound(p.Y * stepVertexQuant),
		z: fastStepRound(p.Z * stepVertexQuant),
	}
}

type stepWeldSlot struct {
	key     quantVertexKey
	idPlus1 uint32
}

type stepEdgeLink struct {
	vb   uint32
	next int32
}

type stepBRepScratch struct {
	weldSlots  []stepWeldSlot
	verts      []math3d.Vec3
	tris       []indexedTri
	edgeHead   []int32
	edgeLinks  []stepEdgeLink
	edgeOrder  []undirectedEdgeKey
	edgeCounts []edgeHalfCounts
	triEdges   [][3]int
	usedVert   []bool
	ptIDs      []int
	vertIDs    []int
}

var (
	stepBRepScratchMu   sync.Mutex
	stepBRepScratchFree []*stepBRepScratch
)

func acquireStepBRepScratch() *stepBRepScratch {
	stepBRepScratchMu.Lock()
	if n := len(stepBRepScratchFree); n > 0 {
		sc := stepBRepScratchFree[n-1]
		stepBRepScratchFree[n-1] = nil
		stepBRepScratchFree = stepBRepScratchFree[:n-1]
		stepBRepScratchMu.Unlock()
		return sc
	}
	stepBRepScratchMu.Unlock()
	return &stepBRepScratch{}
}

func releaseStepBRepScratch(sc *stepBRepScratch) {
	if cap(sc.weldSlots) > 1<<18 || cap(sc.edgeOrder) > 1<<18 || cap(sc.tris) > 1<<18 {
		return
	}
	stepBRepScratchMu.Lock()
	if len(stepBRepScratchFree) < 8 {
		stepBRepScratchFree = append(stepBRepScratchFree, sc)
	}
	stepBRepScratchMu.Unlock()
}

func nextStepPow2(n int) int {
	p := 64
	for p < n {
		p <<= 1
	}
	return p
}

func hashStepQuantKey(k quantVertexKey) uint64 {
	h := uint64(k.x)*0x9E3779B185EBCA87 ^
		uint64(k.y)*0xC2B2AE3D27D4EB4F ^
		uint64(k.z)*0x165667B19E3779F9
	return h ^ (h >> 32)
}

type undirectedEdgeKey struct {
	u, v int
}

func makeUndirectedEdgeKey(a, b int) undirectedEdgeKey {
	if a < b {
		return undirectedEdgeKey{u: a, v: b}
	}
	return undirectedEdgeKey{u: b, v: a}
}

type edgeHalfCounts struct {
	fwd int32
	rev int32
}

type indexedTri struct {
	a, b, c int
}
