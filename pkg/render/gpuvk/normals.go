package gpuvk

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

const defaultCreaseAngleDeg = 28.0

// computeAutoSplitSmoothNormals computes area-weighted per-triangle corner
// normals for m using a dihedral crease split threshold (degrees). Vertices
// within 0.5 mm belonging to the same component are welded so curved noses,
// canopies, and fuselages shade seamlessly while sharp chines and trailing
// edges stay crisp.
func computeAutoSplitSmoothNormals(m *scene.MeshBuffer, creaseAngleDeg float64) [][3][3]float32 {
	if m == nil {
		return nil
	}
	nTris := m.TriangleCount()
	if nTris == 0 {
		return nil
	}

	if len(m.SmoothNormals) == nTris*3 {
		out := make([][3][3]float32, nTris)
		for t := 0; t < nTris; t++ {
			base := t * 3
			out[t][0] = m.SmoothNormals[base]
			out[t][1] = m.SmoothNormals[base+1]
			out[t][2] = m.SmoothNormals[base+2]
		}
		return out
	}

	cosCrease := float32(math.Cos(creaseAngleDeg * math.Pi / 180.0))

	type weldKey struct {
		comp uint32
		qx   int32
		qy   int32
		qz   int32
	}
	type weldEntry struct {
		key      weldKey
		gidPlus1 int32
	}
	quantCoord := func(v float32) int32 {
		fv := float64(v) * 10000.0
		if !(fv > -2e9 && fv < 2e9) {
			if math.IsNaN(fv) || math.IsInf(fv, 0) {
				return 0
			}
			if fv > math.MaxInt32 {
				return math.MaxInt32
			}
			return math.MinInt32
		}
		return int32(math.Round(fv))
	}
	hashWeld := func(k weldKey) uint64 {
		h := uint64(k.comp)*0x9E3779B185EBCA87 ^
			uint64(uint32(k.qx))*0xC2B2AE3D27D4EB4F ^
			uint64(uint32(k.qy))*0x165667B19E3779F9 ^
			uint64(uint32(k.qz))*0x85EBCA77C2B2AE63
		return h ^ (h >> 32)
	}

	faceNorm := make([][3]float32, nTris)
	areaNorm := make([][3]float32, nTris)
	triGIDs := make([][3]int32, nTris)

	tableSz := nextPow2(nTris * 2)
	slots := make([]weldEntry, tableSz)
	mask := uint64(tableSz - 1)
	counts := make([]int32, 0, nTris/2+64)
	internWeld := func(k weldKey) int32 {
		p := hashWeld(k) & mask
		for {
			s := &slots[p]
			if s.gidPlus1 == 0 {
				gid := int32(len(counts))
				s.key = k
				s.gidPlus1 = gid + 1
				counts = append(counts, 0)
				if len(counts)*10 >= len(slots)*7 {
					newSz := len(slots) * 2
					newSlots := make([]weldEntry, newSz)
					newMask := uint64(newSz - 1)
					for i := range slots {
						e := slots[i]
						if e.gidPlus1 == 0 {
							continue
						}
						np := hashWeld(e.key) & newMask
						for newSlots[np].gidPlus1 != 0 {
							np = (np + 1) & newMask
						}
						newSlots[np] = e
					}
					slots = newSlots
					mask = newMask
				}
				return gid
			}
			if s.key == k {
				return s.gidPlus1 - 1
			}
			p = (p + 1) & mask
		}
	}

	nVerts := len(m.Positions) / 3
	for t := 0; t < nTris; t++ {
		vi0 := int(m.Indices[t*3])
		vi1 := int(m.Indices[t*3+1])
		vi2 := int(m.Indices[t*3+2])
		if vi0 >= nVerts || vi1 >= nVerts || vi2 >= nVerts {
			faceNorm[t] = [3]float32{0, 0, 1}
			continue
		}

		p0x, p0y, p0z := m.Positions[vi0*3], m.Positions[vi0*3+1], m.Positions[vi0*3+2]
		p1x, p1y, p1z := m.Positions[vi1*3], m.Positions[vi1*3+1], m.Positions[vi1*3+2]
		p2x, p2y, p2z := m.Positions[vi2*3], m.Positions[vi2*3+1], m.Positions[vi2*3+2]

		e1x, e1y, e1z := p1x-p0x, p1y-p0y, p1z-p0z
		e2x, e2y, e2z := p2x-p0x, p2y-p0y, p2z-p0z
		cx := e1y*e2z - e1z*e2y
		cy := e1z*e2x - e1x*e2z
		cz := e1x*e2y - e1y*e2x
		cl := float32(math.Sqrt(float64(cx*cx + cy*cy + cz*cz)))
		if cl > 1e-8 && !math.IsInf(float64(cl), 0) && !math.IsNaN(float64(cl)) {
			inv := 1.0 / cl
			faceNorm[t] = [3]float32{cx * inv, cy * inv, cz * inv}
			areaNorm[t] = [3]float32{cx * 0.5, cy * 0.5, cz * 0.5}
		} else {
			faceNorm[t] = [3]float32{0, 0, 1}
			areaNorm[t] = [3]float32{0, 0, 0}
		}

		var comp uint32
		if t < len(m.ComponentID) {
			comp = m.ComponentID[t]
		}
		gid0 := internWeld(weldKey{comp: comp, qx: quantCoord(p0x), qy: quantCoord(p0y), qz: quantCoord(p0z)})
		triGIDs[t][0] = gid0
		counts[gid0]++
		gid1 := internWeld(weldKey{comp: comp, qx: quantCoord(p1x), qy: quantCoord(p1y), qz: quantCoord(p1z)})
		triGIDs[t][1] = gid1
		counts[gid1]++
		gid2 := internWeld(weldKey{comp: comp, qx: quantCoord(p2x), qy: quantCoord(p2y), qz: quantCoord(p2z)})
		triGIDs[t][2] = gid2
		counts[gid2]++
	}

	// Build flat CSR adjacency list: group -> incident triangle indices.
	nGroups := len(counts)
	offsets := make([]int32, nGroups+1)
	for g := 0; g < nGroups; g++ {
		offsets[g+1] = offsets[g] + counts[g]
	}
	incident := make([]int32, offsets[nGroups])
	cursor := make([]int32, nGroups)
	copy(cursor, offsets[:nGroups])

	for t := 0; t < nTris; t++ {
		for k := 0; k < 3; k++ {
			gid := triGIDs[t][k]
			incident[cursor[gid]] = int32(t)
			cursor[gid]++
		}
	}

	out := make([][3][3]float32, nTris)
	for t := 0; t < nTris; t++ {
		fn := faceNorm[t]
		for k := 0; k < 3; k++ {
			gid := triGIDs[t][k]
			start, end := offsets[gid], offsets[gid+1]
			var sx, sy, sz float32
			for idx := start; idx < end; idx++ {
				adj := incident[idx]
				afn := faceNorm[adj]
				dot := fn[0]*afn[0] + fn[1]*afn[1] + fn[2]*afn[2]
				if dot >= cosCrease {
					an := areaNorm[adj]
					sx += an[0]
					sy += an[1]
					sz += an[2]
				}
			}
			sl := float32(math.Sqrt(float64(sx*sx + sy*sy + sz*sz)))
			if sl > 1e-10 && !math.IsInf(float64(sl), 0) && !math.IsNaN(float64(sl)) {
				inv := 1.0 / sl
				out[t][k] = [3]float32{sx * inv, sy * inv, sz * inv}
			} else {
				out[t][k] = fn
			}
		}
	}
	return out
}
