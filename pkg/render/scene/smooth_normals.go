package scene

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/NullPunktsystems/Gongjang-core/pkg/compute"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// RecalcSmoothNormalsFast computes crease-angle-aware smooth vertex normals
// into m.SmoothNormals and updates m.Normals when corners are identity-indexed.
func RecalcSmoothNormalsFast(m *MeshBuffer, creaseAngleDeg float64) {
	recalcSmoothNormalsFast(m, creaseAngleDeg)
}

// RecalcSmoothNormalsFastSerialNoFlatWithBBox computes smooth normals and BBox
// serially without mutating m.Normals.
func RecalcSmoothNormalsFastSerialNoFlatWithBBox(m *MeshBuffer, creaseAngleDeg float64) {
	recalcSmoothNormalsFastSerialNoFlatWithBBox(m, creaseAngleDeg)
}

// ComputeSmoothNormalsFast computes crease-angle-aware smooth normals across
// all triangles using parallel spatial welding when profitable.
func ComputeSmoothNormalsFast(m *MeshBuffer, creaseAngleDeg float64) {
	computeSmoothNormalsFast(m, creaseAngleDeg)
}

// ComputeSmoothNormalsFastWithWorkers computes smooth normals with an explicit
// worker cap (<= 1 runs serially).
func ComputeSmoothNormalsFastWithWorkers(m *MeshBuffer, creaseAngleDeg float64, maxWorkers int) {
	computeSmoothNormalsFastWithWorkers(m, creaseAngleDeg, maxWorkers)
}

type fastSmoothVertKey struct {
	comp uint32
	x    int32
	y    int32
	z    int32
}

type fastSmoothSlot struct {
	key     fastSmoothVertKey
	idPlus1 uint32
	gen     uint32
}

type fastTriNormalData struct {
	ux, uy, uz float64
	wx, wy, wz float64
	degen      bool
}

const smoothNormalsTileTris = 65536

type fastQuantizedTriKeys struct {
	comp       uint32
	x0, y0, z0 int32
	x1, y1, z1 int32
	x2, y2, z2 int32
	h0, h1, h2 uint32
	valid      bool
}

type fastSmoothSlot3D struct {
	x       int32
	y       int32
	z       int32
	idPlus1 uint32
}

type smoothNormalsScratch struct {
	tris      []fastTriNormalData
	qkeys     []fastQuantizedTriKeys
	cornerVID []uint32
	next      []int32
	head      []int32
	slots     []fastSmoothSlot
	slots3D   []fastSmoothSlot3D
	seenVert  []bool
	gen       uint32
}

var smoothNormalsPool = sync.Pool{
	New: func() any {
		return &smoothNormalsScratch{}
	},
}

func hashFastSmoothKey(k fastSmoothVertKey) uint32 {
	h := k.comp * 0x9e3779b1
	h ^= uint32(k.x) * 0x85ebca6b
	h = (h << 13) | (h >> 19)
	h ^= uint32(k.y) * 0xc2b2ae35
	h = (h << 15) | (h >> 17)
	h ^= uint32(k.z) * 0x27d4eb2f
	h ^= h >> 16
	return h
}

func quantizeCoordFast(v float32) int32 {
	f := float64(v)
	if f > -2e5 && f < 2e5 {
		x := f * 1e4
		if x >= 0 {
			return int32(x + 0.5)
		}
		return int32(x - 0.5)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if f >= 2e5 {
		return math.MaxInt32
	}
	return math.MinInt32
}

func fallbackTriNormalFast(normals []float32, vIdx uint32) (float64, float64, float64) {
	base := int(vIdx) * 3
	if base >= 0 && base+2 < len(normals) {
		nx, ny, nz := float64(normals[base]), float64(normals[base+1]), float64(normals[base+2])
		l := math.Sqrt(nx*nx + ny*ny + nz*nz)
		if l > 1e-12 && !math.IsNaN(l) && !math.IsInf(l, 0) {
			inv := 1.0 / l
			return nx * inv, ny * inv, nz * inv
		}
	}
	return 0, 0, 1
}

func (s *smoothNormalsScratch) resetTable(estVerts int) {
	size := 64
	need := estVerts * 2
	for size < need {
		size <<= 1
	}
	if cap(s.slots) < size {
		s.slots = make([]fastSmoothSlot, size)
		s.gen = 1
	} else {
		s.slots = s.slots[:size]
		s.gen++
		if s.gen == 0 {
			clear(s.slots)
			s.gen = 1
		}
	}
	if cap(s.head) < estVerts {
		s.head = make([]int32, 0, estVerts)
	} else {
		s.head = s.head[:0]
	}
}

func (s *smoothNormalsScratch) growTable() {
	old := s.slots
	gen := s.gen
	newSlots := make([]fastSmoothSlot, len(old)*2)
	mask := uint32(len(newSlots) - 1)
	for i := range old {
		if old[i].gen != gen {
			continue
		}
		p := hashFastSmoothKey(old[i].key) & mask
		for newSlots[p].gen == gen {
			p = (p + 1) & mask
		}
		newSlots[p] = old[i]
	}
	s.slots = newSlots
}

func (s *smoothNormalsScratch) resetTable3D(estVerts int) {
	size := 64
	need := estVerts * 2
	for size < need {
		size <<= 1
	}
	if cap(s.slots3D) < size {
		s.slots3D = make([]fastSmoothSlot3D, size)
	} else {
		s.slots3D = s.slots3D[:size]
		clear(s.slots3D)
	}
	if cap(s.head) < estVerts {
		s.head = make([]int32, 0, estVerts)
	} else {
		s.head = s.head[:0]
	}
}

func (s *smoothNormalsScratch) growTable3D() {
	old := s.slots3D
	newSlots := make([]fastSmoothSlot3D, len(old)*2)
	mask := uint32(len(newSlots) - 1)
	for i := range old {
		if old[i].idPlus1 == 0 {
			continue
		}
		h := uint32(old[i].x) * 0x85ebca6b
		h = (h << 13) | (h >> 19)
		h ^= uint32(old[i].y) * 0xc2b2ae35
		h = (h << 15) | (h >> 17)
		h ^= uint32(old[i].z) * 0x27d4eb2f
		h ^= h >> 16
		p := h & mask
		for newSlots[p].idPlus1 != 0 {
			p = (p + 1) & mask
		}
		newSlots[p] = old[i]
	}
	s.slots3D = newSlots
}

func (s *smoothNormalsScratch) internHashed(k fastSmoothVertKey, h uint32) uint32 {
	slots := s.slots
	gen := s.gen
	mask := uint32(len(slots) - 1)
	p := h & mask
	for {
		slot := &slots[p]
		if slot.gen != gen {
			id := uint32(len(s.head))
			slot.key = k
			slot.idPlus1 = id + 1
			slot.gen = gen
			s.head = append(s.head, 0)
			if len(s.head)*10 >= len(slots)*7 {
				s.growTable()
			}
			return id
		}
		if slot.key == k {
			return slot.idPlus1 - 1
		}
		p = (p + 1) & mask
	}
}

func (s *smoothNormalsScratch) intern(k fastSmoothVertKey) uint32 {
	return s.internHashed(k, hashFastSmoothKey(k))
}

// recalcSmoothNormalsFast computes area-weighted auto-smooth vertex normals
// bit-identically to gjscene.RecalcSmoothNormals while pooling scratch tables
// and parallelizing across disjoint ComponentID runs or corners for large meshes.
func recalcSmoothNormalsFast(m *MeshBuffer, creaseAngleDeg float64) {
	if m == nil {
		return
	}
	if creaseAngleDeg <= 0 {
		creaseAngleDeg = defaultSmoothCreaseAngleDeg
	}
	computeSmoothNormalsFastWithWorkers(m, creaseAngleDeg, 0)
}

func recalcSmoothNormalsFastSerial(m *MeshBuffer, creaseAngleDeg float64) {
	recalcSmoothNormalsFastSerialOpt(m, creaseAngleDeg, true, false)
}

func recalcSmoothNormalsFastSerialNoFlatWithBBox(m *MeshBuffer, creaseAngleDeg float64) {
	recalcSmoothNormalsFastSerialOpt(m, creaseAngleDeg, false, true)
}

func recalcSmoothNormalsFastSerialOpt(m *MeshBuffer, creaseAngleDeg float64, updateFlat, computeBBox bool) {
	if m == nil {
		return
	}
	if creaseAngleDeg <= 0 {
		creaseAngleDeg = defaultSmoothCreaseAngleDeg
	}
	triCount := m.TriangleCount()
	if triCount == 0 {
		m.SmoothNormals = nil
		if computeBBox {
			m.BBox = math3d.EmptyBBox3()
		}
		return
	}
	nCorners := triCount * 3
	if len(m.ComponentID) == triCount && len(m.Indices) >= nCorners && len(m.Positions) >= nCorners*3 {
		if cap(m.SmoothNormals) >= nCorners {
			m.SmoothNormals = m.SmoothNormals[:nCorners]
		} else {
			m.SmoothNormals = make([][3]float32, nCorners)
		}
		if math.IsNaN(creaseAngleDeg) || creaseAngleDeg < 0 {
			creaseAngleDeg = 0
		} else if creaseAngleDeg > 180 {
			creaseAngleDeg = 180
		}
		cosCrease := math.Cos(creaseAngleDeg * math.Pi / 180.0)
		cosHalf := math.Cos(0.5*creaseAngleDeg*math.Pi/180.0) + 1e-9
		canUpdateFlat := updateFlat && len(m.Normals) == len(m.Positions) && len(m.Positions)/3 >= nCorners
		computeSmoothNormalsRangeSerial(m, 0, triCount, cosCrease, cosHalf, canUpdateFlat, computeBBox)
		return
	}
	if computeBBox {
		m.ComputeBBox()
	}
	computeSmoothNormalsFastWithWorkers(m, creaseAngleDeg, 1)
}

type compTriRange struct {
	lo, hi int
}

// detectDisjointComponentRanges returns contiguous [lo, hi) triangle ranges
// when m.ComponentID partitions into >= 2 disjoint component runs and indices
// are identity-ordered (0..nCorners-1), allowing bit-exact lock-free parallel
// smooth normal computation per component.
func detectDisjointComponentRanges(m *MeshBuffer, triCount int) ([]compTriRange, bool) {
	if len(m.ComponentID) != triCount || triCount < 4096 {
		return nil, false
	}
	nCorners := triCount * 3
	if len(m.Indices) < nCorners || len(m.Positions) < nCorners*3 {
		return nil, false
	}
	var ranges []compTriRange
	seen := make(map[uint32]struct{}, 32)
	curComp := m.ComponentID[0]
	start := 0
	for t := 1; t < triCount; t++ {
		c := m.ComponentID[t]
		if c != curComp {
			if _, dup := seen[c]; dup {
				return nil, false
			}
			seen[curComp] = struct{}{}
			ranges = append(ranges, compTriRange{lo: start, hi: t})
			curComp = c
			start = t
		}
	}
	ranges = append(ranges, compTriRange{lo: start, hi: triCount})
	if len(ranges) < 2 {
		return nil, false
	}
	// Verify identity indices so each component writes disjoint vertex normals.
	indices := m.Indices
	for c := 0; c < nCorners; c++ {
		if indices[c] != uint32(c) {
			return nil, false
		}
	}
	return ranges, true
}

func computeSmoothNormalsRangeSerial(m *MeshBuffer, loTri, hiTri int, cosCrease, cosHalf float64, canUpdateFlat, computeBBox bool) {
	triCount := hiTri - loTri
	if triCount <= 0 {
		return
	}
	nCorners := triCount * 3
	pos := m.Positions
	normals := m.Normals
	smoothNormals := m.SmoothNormals

	sc := smoothNormalsPool.Get().(*smoothNormalsScratch)
	defer func() {
		if cap(sc.slots) <= 256<<10 && cap(sc.slots3D) <= 256<<10 {
			smoothNormalsPool.Put(sc)
		}
	}()

	if cap(sc.tris) < triCount {
		sc.tris = make([]fastTriNormalData, triCount)
	} else {
		sc.tris = sc.tris[:triCount]
	}
	if cap(sc.next) < nCorners {
		sc.next = make([]int32, nCorners)
	} else {
		sc.next = sc.next[:nCorners]
	}

	estVerts := triCount/2 + 64
	if estVerts < 16 {
		estVerts = 16
	}
	sc.resetTable3D(estVerts)

	tris := sc.tris
	next := sc.next
	slots := sc.slots3D
	mask := uint32(len(slots) - 1)

	intern3D := func(px, py, pz float32) uint32 {
		kx := quantizeCoordFast(px)
		ky := quantizeCoordFast(py)
		kz := quantizeCoordFast(pz)
		h := uint32(kx) * 0x85ebca6b
		h = (h << 13) | (h >> 19)
		h ^= uint32(ky) * 0xc2b2ae35
		h = (h << 15) | (h >> 17)
		h ^= uint32(kz) * 0x27d4eb2f
		h ^= h >> 16
		p := h & mask
		for {
			slot := &slots[p]
			if slot.idPlus1 == 0 {
				id := uint32(len(sc.head))
				slot.x = kx
				slot.y = ky
				slot.z = kz
				slot.idPlus1 = id + 1
				sc.head = append(sc.head, 0)
				if len(sc.head)*10 >= len(slots)*7 {
					sc.growTable3D()
					slots = sc.slots3D
					mask = uint32(len(slots) - 1)
				}
				return id
			}
			if slot.x == kx && slot.y == ky && slot.z == kz {
				return slot.idPlus1 - 1
			}
			p = (p + 1) & mask
		}
	}

	minX, minY, minZ := float32(math.Inf(1)), float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY, maxZ := float32(math.Inf(-1)), float32(math.Inf(-1)), float32(math.Inf(-1))

	for lt := 0; lt < triCount; lt++ {
		gt := loTri + lt
		gt3 := gt * 3
		lt3 := lt * 3
		b0 := gt3 * 3
		f0x, f0y, f0z := pos[b0], pos[b0+1], pos[b0+2]
		f1x, f1y, f1z := pos[b0+3], pos[b0+4], pos[b0+5]
		f2x, f2y, f2z := pos[b0+6], pos[b0+7], pos[b0+8]
		if computeBBox {
			minX = min(minX, f0x, f1x, f2x)
			maxX = max(maxX, f0x, f1x, f2x)
			minY = min(minY, f0y, f1y, f2y)
			maxY = max(maxY, f0y, f1y, f2y)
			minZ = min(minZ, f0z, f1z, f2z)
			maxZ = max(maxZ, f0z, f1z, f2z)
		}
		p0x, p0y, p0z := float64(f0x), float64(f0y), float64(f0z)
		e1x, e1y, e1z := float64(f1x)-p0x, float64(f1y)-p0y, float64(f1z)-p0z
		e2x, e2y, e2z := float64(f2x)-p0x, float64(f2y)-p0y, float64(f2z)-p0z

		cx := e1y*e2z - e1z*e2y
		cy := e1z*e2x - e1x*e2z
		cz := e1x*e2y - e1y*e2x
		cLen := math.Sqrt(cx*cx + cy*cy + cz*cz)
		if cLen > 1e-12 && cLen < math.MaxFloat64 {
			invLen := 1.0 / cLen
			tris[lt] = fastTriNormalData{
				ux: cx * invLen, uy: cy * invLen, uz: cz * invLen,
				wx: cx, wy: cy, wz: cz,
			}
		} else {
			ux, uy, uz := fallbackTriNormalFast(normals, uint32(gt3))
			tris[lt] = fastTriNormalData{ux: ux, uy: uy, uz: uz, degen: true}
		}

		vid0 := intern3D(f0x, f0y, f0z)
		next[lt3] = sc.head[vid0]
		sc.head[vid0] = int32(lt3 + 1)

		vid1 := intern3D(f1x, f1y, f1z)
		next[lt3+1] = sc.head[vid1]
		sc.head[vid1] = int32(lt3 + 2)

		vid2 := intern3D(f2x, f2y, f2z)
		next[lt3+2] = sc.head[vid2]
		sc.head[vid2] = int32(lt3 + 3)
	}
	if computeBBox {
		m.BBox = math3d.BBox3{
			Min: math3d.Vec3{X: float64(minX), Y: float64(minY), Z: float64(minZ)},
			Max: math3d.Vec3{X: float64(maxX), Y: float64(maxY), Z: float64(maxZ)},
		}
	}

	head := sc.head
	baseCorner := loTri * 3
	for vid := range head {
		h := head[vid]
		if h == 0 {
			continue
		}
		ftd := tris[(h-1)/3]
		allSmooth := !ftd.degen
		var accX, accY, accZ float64
		if allSmooth {
			ux0, uy0, uz0 := ftd.ux, ftd.uy, ftd.uz
			accX, accY, accZ = ftd.wx, ftd.wy, ftd.wz
			for e := next[h-1]; e != 0; e = next[e-1] {
				ntd := tris[(e-1)/3]
				if ntd.degen || ux0*ntd.ux+uy0*ntd.uy+uz0*ntd.uz < cosHalf {
					allSmooth = false
					break
				}
				accX += ntd.wx
				accY += ntd.wy
				accZ += ntd.wz
			}
		}
		if allSmooth {
			accLen := math.Sqrt(accX*accX + accY*accY + accZ*accZ)
			var out [3]float32
			if accLen > 1e-12 && !math.IsInf(accLen, 0) {
				invAcc := 1.0 / accLen
				out = [3]float32{float32(accX * invAcc), float32(accY * invAcc), float32(accZ * invAcc)}
			} else {
				out = [3]float32{float32(ftd.ux), float32(ftd.uy), float32(ftd.uz)}
			}
			for e := h; e != 0; e = next[e-1] {
				gc := baseCorner + int(e-1)
				smoothNormals[gc] = out
				if canUpdateFlat {
					vb := gc * 3
					normals[vb] = out[0]
					normals[vb+1] = out[1]
					normals[vb+2] = out[2]
				}
			}
			continue
		}

		for e := h; e != 0; e = next[e-1] {
			cIdx := int(e - 1)
			td := tris[cIdx/3]
			ux, uy, uz := td.ux, td.uy, td.uz
			tDegen := td.degen
			var ax, ay, az float64
			for ne := h; ne != 0; ne = next[ne-1] {
				ntd := tris[(ne-1)/3]
				if ntd.degen {
					continue
				}
				dot := ux*ntd.ux + uy*ntd.uy + uz*ntd.uz
				if (tDegen && dot >= 0) || (!tDegen && dot >= cosCrease) {
					ax += ntd.wx
					ay += ntd.wy
					az += ntd.wz
				}
			}
			accLen := math.Sqrt(ax*ax + ay*ay + az*az)
			var out [3]float32
			if accLen > 1e-12 && !math.IsInf(accLen, 0) {
				invAcc := 1.0 / accLen
				out = [3]float32{float32(ax * invAcc), float32(ay * invAcc), float32(az * invAcc)}
			} else {
				out = [3]float32{float32(ux), float32(uy), float32(uz)}
			}
			gc := baseCorner + cIdx
			smoothNormals[gc] = out
			if canUpdateFlat {
				vb := gc * 3
				normals[vb] = out[0]
				normals[vb+1] = out[1]
				normals[vb+2] = out[2]
			}
		}
	}
}

func computeSmoothNormalsFast(m *MeshBuffer, creaseAngleDeg float64) {
	computeSmoothNormalsFastWithWorkers(m, creaseAngleDeg, 0)
}

func computeSmoothNormalsFastWithWorkers(m *MeshBuffer, creaseAngleDeg float64, maxWorkers int) {
	if m == nil {
		return
	}
	triCount := m.TriangleCount()
	if triCount == 0 {
		m.SmoothNormals = nil
		return
	}

	if math.IsNaN(creaseAngleDeg) || creaseAngleDeg < 0 {
		creaseAngleDeg = 0
	} else if creaseAngleDeg > 180 {
		creaseAngleDeg = 180
	}
	cosCrease := math.Cos(creaseAngleDeg * math.Pi / 180.0)
	cosHalf := math.Cos(0.5*creaseAngleDeg*math.Pi/180.0) + 1e-9

	workers := runtime.GOMAXPROCS(0)
	if workers > 16 {
		workers = 16
	}
	if maxWorkers > 0 && maxWorkers < workers {
		workers = maxWorkers
	}

	if workers > 1 {
		if ranges, ok := detectDisjointComponentRanges(m, triCount); ok {
			nCorners := triCount * 3
			if cap(m.SmoothNormals) >= nCorners {
				m.SmoothNormals = m.SmoothNormals[:nCorners]
			} else {
				m.SmoothNormals = make([][3]float32, nCorners)
			}
			canUpdateFlat := len(m.Normals) == len(m.Positions) && len(m.Positions)/3 >= nCorners
			compute.RunIndexedParallel(len(ranges), workers, func(i int) {
				r := ranges[i]
				computeSmoothNormalsRangeSerial(m, r.lo, r.hi, cosCrease, cosHalf, canUpdateFlat, false)
			})
			return
		}
	}

	pos := m.Positions
	indices := m.Indices
	compIDs := m.ComponentID
	normals := m.Normals
	nPos := len(pos)
	nVerts := nPos / 3
	nCorners := triCount * 3

	sc := smoothNormalsPool.Get().(*smoothNormalsScratch)
	defer func() {
		// Avoid retaining oversized scratch buffers indefinitely (>256k slots).
		if cap(sc.slots) <= 256<<10 {
			smoothNormalsPool.Put(sc)
		}
	}()

	if cap(sc.tris) < triCount {
		sc.tris = make([]fastTriNormalData, triCount)
	} else {
		sc.tris = sc.tris[:triCount]
	}
	if cap(sc.cornerVID) < nCorners {
		sc.cornerVID = make([]uint32, nCorners)
	} else {
		sc.cornerVID = sc.cornerVID[:nCorners]
	}
	if cap(sc.next) < nCorners {
		sc.next = make([]int32, nCorners)
	} else {
		sc.next = sc.next[:nCorners]
	}

	estVerts := triCount
	if estVerts < 16 {
		estVerts = 16
	}
	sc.resetTable(estVerts)

	// Fast path: most scene meshes have sequential unique indices (0, 1, 2, ...).
	// Only allocate/touch seenVert if an index deviates from identity order.
	canUpdateFlat := len(normals) == nPos && nVerts > 0
	identityIndices := canUpdateFlat && nVerts >= nCorners
	var seenVert []bool

	tris := sc.tris
	cornerVID := sc.cornerVID
	next := sc.next
	nComp := len(compIDs)

	// Parallelize per-triangle face normal computation and vertex-key quantization
	// for large meshes; table interning remains deterministic and sequential.
	type quantizedTriKeys struct {
		k0, k1, k2 fastSmoothVertKey
		valid      bool
	}

	if triCount >= 4096 && workers > 1 && identityIndices {
		// Tile parallel face-normal + quantization + sequential interning in
		// L2/L3-friendly chunks so qkeys stays <= ~850 KB even on 300k+ tri meshes.
		tileCap := smoothNormalsTileTris
		if triCount < tileCap {
			tileCap = triCount
		}
		if cap(sc.qkeys) < tileCap {
			sc.qkeys = make([]fastQuantizedTriKeys, tileCap)
		} else {
			sc.qkeys = sc.qkeys[:tileCap]
		}
		qkeys := sc.qkeys
		var nonIdentity int32
		for tileStart := 0; tileStart < triCount; tileStart += smoothNormalsTileTris {
			tileEnd := tileStart + smoothNormalsTileTris
			if tileEnd > triCount {
				tileEnd = triCount
			}
			tileLen := tileEnd - tileStart
			chunk := (tileLen + workers - 1) / workers
			var wg sync.WaitGroup
			for w := 0; w < workers; w++ {
				loOff := w * chunk
				if loOff >= tileLen {
					break
				}
				hiOff := loOff + chunk
				if hiOff > tileLen {
					hiOff = tileLen
				}
				wg.Add(1)
				go func(aOff, bOff int) {
					defer wg.Done()
					localNonID := false
					for off := aOff; off < bOff; off++ {
						t := tileStart + off
						t3 := t * 3
						i0, i1, i2 := indices[t3], indices[t3+1], indices[t3+2]
						if i0 != uint32(t3) || i1 != uint32(t3+1) || i2 != uint32(t3+2) {
							localNonID = true
						}
						b0, b1, b2 := int(i0)*3, int(i1)*3, int(i2)*3
						if b0+2 >= nPos || b1+2 >= nPos || b2+2 >= nPos {
							ux, uy, uz := fallbackTriNormalFast(normals, i0)
							tris[t] = fastTriNormalData{ux: ux, uy: uy, uz: uz, degen: true}
							qkeys[off].valid = false
							continue
						}
						p0x, p0y, p0z := float64(pos[b0]), float64(pos[b0+1]), float64(pos[b0+2])
						p1x, p1y, p1z := float64(pos[b1]), float64(pos[b1+1]), float64(pos[b1+2])
						p2x, p2y, p2z := float64(pos[b2]), float64(pos[b2+1]), float64(pos[b2+2])
						e1x, e1y, e1z := p1x-p0x, p1y-p0y, p1z-p0z
						e2x, e2y, e2z := p2x-p0x, p2y-p0y, p2z-p0z
						cx := e1y*e2z - e1z*e2y
						cy := e1z*e2x - e1x*e2z
						cz := e1x*e2y - e1y*e2x
						cLen := math.Sqrt(cx*cx + cy*cy + cz*cz)
						if cLen > 1e-12 && !math.IsInf(cLen, 0) {
							invLen := 1.0 / cLen
							tris[t] = fastTriNormalData{
								ux: cx * invLen, uy: cy * invLen, uz: cz * invLen,
								wx: cx, wy: cy, wz: cz,
							}
						} else {
							ux, uy, uz := fallbackTriNormalFast(normals, i0)
							tris[t] = fastTriNormalData{ux: ux, uy: uy, uz: uz, degen: true}
						}
						var comp uint32
						if t < nComp {
							comp = compIDs[t]
						}
						x0, y0, z0 := quantizeCoordFast(pos[b0]), quantizeCoordFast(pos[b0+1]), quantizeCoordFast(pos[b0+2])
						x1, y1, z1 := quantizeCoordFast(pos[b1]), quantizeCoordFast(pos[b1+1]), quantizeCoordFast(pos[b1+2])
						x2, y2, z2 := quantizeCoordFast(pos[b2]), quantizeCoordFast(pos[b2+1]), quantizeCoordFast(pos[b2+2])
						qkeys[off] = fastQuantizedTriKeys{
							comp: comp,
							x0:   x0, y0: y0, z0: z0,
							x1:   x1, y1: y1, z1: z1,
							x2:   x2, y2: y2, z2: z2,
							h0:    hashFastSmoothKey(fastSmoothVertKey{comp: comp, x: x0, y: y0, z: z0}),
							h1:    hashFastSmoothKey(fastSmoothVertKey{comp: comp, x: x1, y: y1, z: z1}),
							h2:    hashFastSmoothKey(fastSmoothVertKey{comp: comp, x: x2, y: y2, z: z2}),
							valid: true,
						}
					}
					if localNonID {
						atomic.StoreInt32(&nonIdentity, 1)
					}
				}(loOff, hiOff)
			}
			wg.Wait()

			for off := 0; off < tileLen; off++ {
				qk := &qkeys[off]
				if !qk.valid {
					continue
				}
				t3 := (tileStart + off) * 3
				vid0 := sc.internHashed(fastSmoothVertKey{comp: qk.comp, x: qk.x0, y: qk.y0, z: qk.z0}, qk.h0)
				cornerVID[t3] = vid0
				next[t3] = sc.head[vid0]
				sc.head[vid0] = int32(t3 + 1)

				vid1 := sc.internHashed(fastSmoothVertKey{comp: qk.comp, x: qk.x1, y: qk.y1, z: qk.z1}, qk.h1)
				cornerVID[t3+1] = vid1
				next[t3+1] = sc.head[vid1]
				sc.head[vid1] = int32(t3 + 2)

				vid2 := sc.internHashed(fastSmoothVertKey{comp: qk.comp, x: qk.x2, y: qk.y2, z: qk.z2}, qk.h2)
				cornerVID[t3+2] = vid2
				next[t3+2] = sc.head[vid2]
				sc.head[vid2] = int32(t3 + 3)
			}
		}

		if nonIdentity != 0 {
			identityIndices = false
			if cap(sc.seenVert) < nVerts {
				sc.seenVert = make([]bool, nVerts)
			} else {
				sc.seenVert = sc.seenVert[:nVerts]
				clear(sc.seenVert)
			}
			seenVert = sc.seenVert
			for c := 0; c < nCorners; c++ {
				vi := indices[c]
				if int(vi) >= nVerts || seenVert[vi] {
					canUpdateFlat = false
					break
				}
				seenVert[vi] = true
			}
		}
		_ = quantizedTriKeys{}
	} else {
		for t := 0; t < triCount; t++ {
			t3 := t * 3
			i0, i1, i2 := indices[t3], indices[t3+1], indices[t3+2]
			var comp uint32
			if t < nComp {
				comp = compIDs[t]
			}

			if canUpdateFlat {
				if identityIndices {
					if i0 != uint32(t3) || i1 != uint32(t3+1) || i2 != uint32(t3+2) {
						identityIndices = false
						if cap(sc.seenVert) < nVerts {
							sc.seenVert = make([]bool, nVerts)
						} else {
							sc.seenVert = sc.seenVert[:nVerts]
							clear(sc.seenVert)
						}
						seenVert = sc.seenVert
						for prev := 0; prev < t3; prev++ {
							seenVert[prev] = true
						}
					}
				}
				if !identityIndices {
					if seenVert == nil {
						if cap(sc.seenVert) < nVerts {
							sc.seenVert = make([]bool, nVerts)
						} else {
							sc.seenVert = sc.seenVert[:nVerts]
							clear(sc.seenVert)
						}
						seenVert = sc.seenVert
					}
					if int(i0) >= nVerts || seenVert[i0] {
						canUpdateFlat = false
					} else {
						seenVert[i0] = true
						if int(i1) >= nVerts || seenVert[i1] {
							canUpdateFlat = false
						} else {
							seenVert[i1] = true
							if int(i2) >= nVerts || seenVert[i2] {
								canUpdateFlat = false
							} else {
								seenVert[i2] = true
							}
						}
					}
				}
			}

			b0, b1, b2 := int(i0)*3, int(i1)*3, int(i2)*3
			if b0+2 >= nPos || b1+2 >= nPos || b2+2 >= nPos {
				ux, uy, uz := fallbackTriNormalFast(normals, i0)
				tris[t] = fastTriNormalData{ux: ux, uy: uy, uz: uz, degen: true}
				continue
			}

			p0x, p0y, p0z := float64(pos[b0]), float64(pos[b0+1]), float64(pos[b0+2])
			e1x, e1y, e1z := float64(pos[b1])-p0x, float64(pos[b1+1])-p0y, float64(pos[b1+2])-p0z
			e2x, e2y, e2z := float64(pos[b2])-p0x, float64(pos[b2+1])-p0y, float64(pos[b2+2])-p0z

			cx := e1y*e2z - e1z*e2y
			cy := e1z*e2x - e1x*e2z
			cz := e1x*e2y - e1y*e2x
			cLen := math.Sqrt(cx*cx + cy*cy + cz*cz)
			if cLen > 1e-12 && !math.IsInf(cLen, 0) {
				invLen := 1.0 / cLen
				tris[t] = fastTriNormalData{
					ux: cx * invLen, uy: cy * invLen, uz: cz * invLen,
					wx: cx, wy: cy, wz: cz,
				}
			} else {
				ux, uy, uz := fallbackTriNormalFast(normals, i0)
				tris[t] = fastTriNormalData{ux: ux, uy: uy, uz: uz, degen: true}
			}

			vid0 := sc.intern(fastSmoothVertKey{
				comp: comp,
				x:    quantizeCoordFast(pos[b0]),
				y:    quantizeCoordFast(pos[b0+1]),
				z:    quantizeCoordFast(pos[b0+2]),
			})
			cornerVID[t3] = vid0
			next[t3] = sc.head[vid0]
			sc.head[vid0] = int32(t3 + 1)

			vid1 := sc.intern(fastSmoothVertKey{
				comp: comp,
				x:    quantizeCoordFast(pos[b1]),
				y:    quantizeCoordFast(pos[b1+1]),
				z:    quantizeCoordFast(pos[b1+2]),
			})
			cornerVID[t3+1] = vid1
			next[t3+1] = sc.head[vid1]
			sc.head[vid1] = int32(t3 + 2)

			vid2 := sc.intern(fastSmoothVertKey{
				comp: comp,
				x:    quantizeCoordFast(pos[b2]),
				y:    quantizeCoordFast(pos[b2+1]),
				z:    quantizeCoordFast(pos[b2+2]),
			})
			cornerVID[t3+2] = vid2
			next[t3+2] = sc.head[vid2]
			sc.head[vid2] = int32(t3 + 3)
		}
	}

	if cap(m.SmoothNormals) >= nCorners {
		m.SmoothNormals = m.SmoothNormals[:nCorners]
	} else {
		m.SmoothNormals = make([][3]float32, nCorners)
	}
	smoothNormals := m.SmoothNormals
	head := sc.head

	processRange := func(lo, hi int) {
		for t := lo; t < hi; t++ {
			td := tris[t]
			ux, uy, uz := td.ux, td.uy, td.uz
			tDegen := td.degen
			t3 := t * 3
			for k := 0; k < 3; k++ {
				cIdx := t3 + k
				var accX, accY, accZ float64
				for e := head[cornerVID[cIdx]]; e != 0; e = next[e-1] {
					nt := (e - 1) / 3
					ntd := tris[nt]
					if ntd.degen {
						continue
					}
					dot := ux*ntd.ux + uy*ntd.uy + uz*ntd.uz
					if (tDegen && dot >= 0) || (!tDegen && dot >= cosCrease) {
						accX += ntd.wx
						accY += ntd.wy
						accZ += ntd.wz
					}
				}

				accLen := math.Sqrt(accX*accX + accY*accY + accZ*accZ)
				var out [3]float32
				if accLen > 1e-12 && !math.IsInf(accLen, 0) {
					invAcc := 1.0 / accLen
					out = [3]float32{float32(accX * invAcc), float32(accY * invAcc), float32(accZ * invAcc)}
				} else {
					out = [3]float32{float32(ux), float32(uy), float32(uz)}
				}
				smoothNormals[cIdx] = out
				if canUpdateFlat {
					vb := indices[cIdx] * 3
					normals[vb] = out[0]
					normals[vb+1] = out[1]
					normals[vb+2] = out[2]
				}
			}
		}
	}

	if triCount >= 4096 && workers > 1 {
		chunk := (triCount + workers - 1) / workers
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			lo := w * chunk
			if lo >= triCount {
				break
			}
			hi := lo + chunk
			if hi > triCount {
				hi = triCount
			}
			wg.Add(1)
			go func(a, b int) {
				defer wg.Done()
				processRange(a, b)
			}(lo, hi)
		}
		wg.Wait()
	} else {
		processRange(0, triCount)
	}
}
