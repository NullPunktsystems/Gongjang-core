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
	quantCoord := func(v float32) int32 {
		fv := float64(v) * 10000.0
		if math.IsNaN(fv) || math.IsInf(fv, 0) {
			return 0
		}
		if fv > math.MaxInt32 {
			return math.MaxInt32
		}
		if fv < math.MinInt32 {
			return math.MinInt32
		}
		return int32(math.Round(fv))
	}
	quant := func(comp uint32, x, y, z float32) weldKey {
		return weldKey{
			comp: comp,
			qx:   quantCoord(x),
			qy:   quantCoord(y),
			qz:   quantCoord(z),
		}
	}

	faceNorm := make([][3]float32, nTris)
	areaNorm := make([][3]float32, nTris)
	triGIDs := make([][3]int32, nTris)

	gidMap := make(map[weldKey]int32, nTris)
	counts := make([]int32, 0, nTris)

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
		pts := [3][3]float32{{p0x, p0y, p0z}, {p1x, p1y, p1z}, {p2x, p2y, p2z}}
		for k := 0; k < 3; k++ {
			wk := quant(comp, pts[k][0], pts[k][1], pts[k][2])
			gid, ok := gidMap[wk]
			if !ok {
				gid = int32(len(counts))
				gidMap[wk] = gid
				counts = append(counts, 0)
			}
			triGIDs[t][k] = gid
			counts[gid]++
		}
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
