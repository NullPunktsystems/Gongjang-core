package scene

import (
	"image/color"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// MergeBuffers concatenates multiple MeshBuffers into one immutable MeshBuffer,
// re-indexing triangle indices and computing the combined BBox.
func MergeBuffers(buffers ...*MeshBuffer) *MeshBuffer {
	var totalPos, totalIdx, totalTri int
	for _, b := range buffers {
		if b == nil || b.TriangleCount() == 0 {
			continue
		}
		totalPos += len(b.Positions)
		totalIdx += len(b.Indices)
		totalTri += b.TriangleCount()
	}
	out := &MeshBuffer{
		Positions:   make([]float32, 0, totalPos),
		Normals:     make([]float32, 0, totalPos),
		Indices:     make([]uint32, 0, totalIdx),
		ComponentID: make([]uint32, 0, totalTri),
		PanelID:     make([]uint32, 0, totalTri),
		BBox:        math3d.EmptyBBox3(),
	}
	for _, b := range buffers {
		if b == nil || b.TriangleCount() == 0 {
			continue
		}
		vertOffset := uint32(len(out.Positions) / 3)
		out.Positions = append(out.Positions, b.Positions...)
		if len(b.Normals) == len(b.Positions) {
			out.Normals = append(out.Normals, b.Normals...)
		} else {
			for i := 0; i < len(b.Positions)/3; i++ {
				out.Normals = append(out.Normals, 0, 0, 1)
			}
		}
		for _, idx := range b.Indices {
			out.Indices = append(out.Indices, idx+vertOffset)
		}
		nTris := b.TriangleCount()
		for t := 0; t < nTris; t++ {
			var cid, pid uint32
			if t < len(b.ComponentID) {
				cid = b.ComponentID[t]
			}
			if t < len(b.PanelID) {
				pid = b.PanelID[t]
			}
			out.ComponentID = append(out.ComponentID, cid)
			out.PanelID = append(out.PanelID, pid)
		}
	}
	out.ComputeBBox()
	return out
}

// ComputeBounds returns the combined finite 3D bounding box across all buffers.
func ComputeBounds(buffers ...*MeshBuffer) math3d.BBox3 {
	bb := math3d.EmptyBBox3()
	for _, b := range buffers {
		if b == nil {
			continue
		}
		for i := 0; i+2 < len(b.Positions); i += 3 {
			v := math3d.Vec3{
				X: float64(b.Positions[i]),
				Y: float64(b.Positions[i+1]),
				Z: float64(b.Positions[i+2]),
			}
			if v.IsFinite() {
				bb.Expand(v)
			}
		}
	}
	return bb
}

// TransformBuffer returns a cloned MeshBuffer with scale, intrinsic XYZ Euler
// rotation (rotEulerRad), and translation applied to all vertices and normals.
func TransformBuffer(mb *MeshBuffer, translate, rotEulerRad, scale math3d.Vec3) *MeshBuffer {
	if mb == nil {
		return &MeshBuffer{BBox: math3d.EmptyBBox3()}
	}
	if scale.X == 0 && scale.Y == 0 && scale.Z == 0 {
		scale = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	sx, cx := math.Sincos(rotEulerRad.X)
	sy, cy := math.Sincos(rotEulerRad.Y)
	sz, cz := math.Sincos(rotEulerRad.Z)

	// R = Rz * Ry * Rx
	r00 := cz * cy
	r01 := cz*sy*sx - sz*cx
	r02 := cz*sy*cx + sz*sx
	r10 := sz * cy
	r11 := sz*sy*sx + cz*cx
	r12 := sz*sy*cx - cz*sx
	r20 := -sy
	r21 := cy * sx
	r22 := cy * cx

	out := &MeshBuffer{
		RevisionID:  mb.RevisionID,
		Positions:   make([]float32, len(mb.Positions)),
		Normals:     make([]float32, len(mb.Normals)),
		Indices:     append([]uint32(nil), mb.Indices...),
		ComponentID: append([]uint32(nil), mb.ComponentID...),
		PanelID:     append([]uint32(nil), mb.PanelID...),
		BBox:        math3d.EmptyBBox3(),
	}

	for i := 0; i+2 < len(mb.Positions); i += 3 {
		x := float64(mb.Positions[i]) * scale.X
		y := float64(mb.Positions[i+1]) * scale.Y
		z := float64(mb.Positions[i+2]) * scale.Z
		nx := r00*x + r01*y + r02*z + translate.X
		ny := r10*x + r11*y + r12*z + translate.Y
		nz := r20*x + r21*y + r22*z + translate.Z
		out.Positions[i] = float32(nx)
		out.Positions[i+1] = float32(ny)
		out.Positions[i+2] = float32(nz)
		out.BBox.Expand(math3d.Vec3{X: nx, Y: ny, Z: nz})
	}
	for i := 0; i+2 < len(mb.Normals); i += 3 {
		x := float64(mb.Normals[i])
		y := float64(mb.Normals[i+1])
		z := float64(mb.Normals[i+2])
		v := math3d.Vec3{
			X: r00*x + r01*y + r02*z,
			Y: r10*x + r11*y + r12*z,
			Z: r20*x + r21*y + r22*z,
		}.Normalized()
		out.Normals[i] = float32(v.X)
		out.Normals[i+1] = float32(v.Y)
		out.Normals[i+2] = float32(v.Z)
	}
	return out
}

// RecalcSmoothNormals recomputes area-weighted auto-smooth vertex normals on mb
// using creaseAngleDeg (defaults to 42 deg if <= 0).
func RecalcSmoothNormals(mb *MeshBuffer, creaseAngleDeg float64) {
	if mb == nil {
		return
	}
	if creaseAngleDeg <= 0 {
		creaseAngleDeg = defaultSmoothCreaseAngleDeg
	}
	mb.ComputeSmoothNormals(creaseAngleDeg)
}

// SliceMeshByPlane intersects mb with the plane (origin, normal) and returns all
// 3D cross-section intersection segments for cutaway caps and section views.
func SliceMeshByPlane(mb *MeshBuffer, origin, normal math3d.Vec3, col color.RGBA) []LineSegment {
	if mb == nil || mb.TriangleCount() == 0 || normal.NormSq() < 1e-12 {
		return nil
	}
	n := normal.Normalized()
	nVerts := len(mb.Positions) / 3
	nTris := mb.TriangleCount()
	readP := func(vi int) math3d.Vec3 {
		return math3d.Vec3{
			X: float64(mb.Positions[vi*3]),
			Y: float64(mb.Positions[vi*3+1]),
			Z: float64(mb.Positions[vi*3+2]),
		}
	}

	var segs []LineSegment
	for t := 0; t < nTris; t++ {
		i0, i1, i2 := int(mb.Indices[t*3]), int(mb.Indices[t*3+1]), int(mb.Indices[t*3+2])
		if i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
			continue
		}
		pts := [3]math3d.Vec3{readP(i0), readP(i1), readP(i2)}
		ds := [3]float64{
			pts[0].Sub(origin).Dot(n),
			pts[1].Sub(origin).Dot(n),
			pts[2].Sub(origin).Dot(n),
		}
		var hits [2]math3d.Vec3
		hitCount := 0
		for e := 0; e < 3 && hitCount < 2; e++ {
			a, b := e, (e+1)%3
			da, db := ds[a], ds[b]
			if (da > 0 && db < 0) || (da < 0 && db > 0) {
				u := da / (da - db)
				hits[hitCount] = pts[a].Lerp(pts[b], u)
				hitCount++
			} else if math.Abs(da) <= 1e-9 && math.Abs(db) > 1e-9 {
				hits[hitCount] = pts[a]
				hitCount++
			}
		}
		if hitCount == 2 && hits[0].Dist(hits[1]) > 1e-7 {
			segs = append(segs, LineSegment{A: hits[0], B: hits[1], Color: col, Major: true})
		}
	}
	return segs
}

// BuildWireframeEdges extracts deduplicated triangle wireframe edges from mb.
func BuildWireframeEdges(mb *MeshBuffer, col color.RGBA) []LineSegment {
	if mb == nil || mb.TriangleCount() == 0 {
		return nil
	}
	type edgeKey struct{ a, b uint32 }
	seen := make(map[edgeKey]struct{}, mb.TriangleCount()*2)
	out := make([]LineSegment, 0, mb.TriangleCount()*2)
	nVerts := len(mb.Positions) / 3
	readP := func(vi uint32) math3d.Vec3 {
		b := int(vi) * 3
		return math3d.Vec3{X: float64(mb.Positions[b]), Y: float64(mb.Positions[b+1]), Z: float64(mb.Positions[b+2])}
	}
	addEdge := func(u, v uint32) {
		if int(u) >= nVerts || int(v) >= nVerts || u == v {
			return
		}
		if u > v {
			u, v = v, u
		}
		k := edgeKey{u, v}
		if _, exists := seen[k]; exists {
			return
		}
		seen[k] = struct{}{}
		out = append(out, LineSegment{A: readP(u), B: readP(v), Color: col})
	}
	for t := 0; t < mb.TriangleCount(); t++ {
		i0, i1, i2 := mb.Indices[t*3], mb.Indices[t*3+1], mb.Indices[t*3+2]
		addEdge(i0, i1)
		addEdge(i1, i2)
		addEdge(i2, i0)
	}
	return out
}
