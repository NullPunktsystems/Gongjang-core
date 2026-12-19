// Package rcs implements a 3D Electromagnetic Radar Cross Section (RCS) and
// Low-Observable (LO) Stealth solver directly on generic watertight or open
// surface triangle/quad meshes:
//   - Gordon (1975) exact closed-form polygonal Physical Optics (PO) with RAM TE/TM reflection
//   - Shooting-and-Bouncing Rays (SBR) multi-bounce raytracer (2-4 bounces) with BVH acceleration
//   - Ufimtsev Physical Theory of Diffraction (PTD) sharp-edge fringe-wave scattering
//   - 360-degree Azimuth x Elevation polar sweeps, sector budgets, per-facet dBsm hot-spot map.
package rcs

import (
	"cmp"
	"math"
	"slices"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// SurfaceMesh is a domain-agnostic triangle/quad surface mesh for EM scattering.
// Each face in Faces holds 3 vertex indices (when FaceIsTri[i] is true) or 4 indices (quad).
// Normals, ComponentID, and SurfaceID are optional; missing normals are computed from winding.
type SurfaceMesh struct {
	Vertices    []math3d.Vec3
	Faces       [][4]uint32
	FaceIsTri   []bool
	Normals     []math3d.Vec3
	ComponentID []uint32
	SurfaceID   []uint32
}

// FromTriangles constructs a SurfaceMesh from raw vertices and triangle index triples.
func FromTriangles(vertices []math3d.Vec3, tris [][3]uint32) *SurfaceMesh {
	nv := uint32(len(vertices))
	pm := &SurfaceMesh{
		Vertices:    vertices,
		Faces:       make([][4]uint32, 0, len(tris)),
		FaceIsTri:   make([]bool, 0, len(tris)),
		Normals:     make([]math3d.Vec3, 0, len(tris)),
		ComponentID: make([]uint32, 0, len(tris)),
		SurfaceID:   make([]uint32, 0, len(tris)),
	}
	for _, t := range tris {
		if t[0] >= nv || t[1] >= nv || t[2] >= nv {
			continue
		}
		v0, v1, v2 := vertices[t[0]], vertices[t[1]], vertices[t[2]]
		pm.Faces = append(pm.Faces, [4]uint32{t[0], t[1], t[2], 0})
		pm.FaceIsTri = append(pm.FaceIsTri, true)
		pm.Normals = append(pm.Normals, v1.Sub(v0).Cross(v2.Sub(v0)).Normalized())
		pm.ComponentID = append(pm.ComponentID, 0)
		pm.SurfaceID = append(pm.SurfaceID, 0)
	}
	return pm
}

// BuildSphereMesh builds a UV-discretized sphere mesh of radius r centered at the origin
// with outward-pointing normals (useful for analytical RCS V&V benchmarks).
func BuildSphereMesh(r float64, nLat, nLon int) *SurfaceMesh {
	if nLat < 4 {
		nLat = 4
	}
	if nLon < 6 {
		nLon = 6
	}
	verts := make([]math3d.Vec3, 0, (nLat+1)*nLon)
	for i := 0; i <= nLat; i++ {
		theta := math.Pi * float64(i) / float64(nLat) // 0 (+Z pole) to pi (-Z pole)
		st, ct := math.Sin(theta), math.Cos(theta)
		for j := 0; j < nLon; j++ {
			phi := 2.0 * math.Pi * float64(j) / float64(nLon)
			verts = append(verts, math3d.Vec3{
				X: r * st * math.Cos(phi),
				Y: r * st * math.Sin(phi),
				Z: r * ct,
			})
		}
	}
	idx := func(i, j int) uint32 {
		return uint32(i*nLon + (j % nLon))
	}
	pm := &SurfaceMesh{Vertices: verts}
	for i := 0; i < nLat; i++ {
		for j := 0; j < nLon; j++ {
			a, b := idx(i, j), idx(i+1, j)
			c, d := idx(i+1, j+1), idx(i, j+1)
			if i == 0 {
				n := verts[b].Sub(verts[a]).Cross(verts[c].Sub(verts[a])).Normalized()
				pm.Faces = append(pm.Faces, [4]uint32{a, b, c, 0})
				pm.FaceIsTri = append(pm.FaceIsTri, true)
				pm.Normals = append(pm.Normals, n)
			} else if i == nLat-1 {
				n := verts[b].Sub(verts[a]).Cross(verts[d].Sub(verts[a])).Normalized()
				pm.Faces = append(pm.Faces, [4]uint32{a, b, d, 0})
				pm.FaceIsTri = append(pm.FaceIsTri, true)
				pm.Normals = append(pm.Normals, n)
			} else {
				n := verts[c].Sub(verts[a]).Cross(verts[d].Sub(verts[b])).Normalized()
				pm.Faces = append(pm.Faces, [4]uint32{a, b, c, d})
				pm.FaceIsTri = append(pm.FaceIsTri, false)
				pm.Normals = append(pm.Normals, n)
			}
			pm.ComponentID = append(pm.ComponentID, 1)
			pm.SurfaceID = append(pm.SurfaceID, 1)
		}
	}
	return pm
}

func surfaceFaceIsTri(pm *SurfaceMesh, i int) bool {
	if i < len(pm.FaceIsTri) {
		return pm.FaceIsTri[i]
	}
	return pm.Faces[i][2] == pm.Faces[i][3]
}

func faceNormal(pm *SurfaceMesh, i int) math3d.Vec3 {
	if i < len(pm.Normals) && pm.Normals[i].NormSq() > 1e-12 {
		return pm.Normals[i]
	}
	f := pm.Faces[i]
	nv := uint32(len(pm.Vertices))
	if f[0] >= nv || f[1] >= nv || f[2] >= nv {
		return math3d.Vec3{}
	}
	isTri := surfaceFaceIsTri(pm, i)
	v0, v1, v2 := pm.Vertices[f[0]], pm.Vertices[f[1]], pm.Vertices[f[2]]
	if isTri {
		return v1.Sub(v0).Cross(v2.Sub(v0)).Normalized()
	}
	if f[3] >= nv {
		return v1.Sub(v0).Cross(v2.Sub(v0)).Normalized()
	}
	v3 := pm.Vertices[f[3]]
	return v2.Sub(v0).Cross(v3.Sub(v1)).Normalized()
}

// Tri is an immutable triangulated facet derived from a SurfaceMesh face.
type Tri struct {
	V0, V1, V2 math3d.Vec3
	E1, E2     math3d.Vec3 // V1-V0, V2-V0
	Normal     math3d.Vec3
	Centroid   math3d.Vec3
	Area       float64
	BBox       math3d.BBox3
	FaceID     uint32
	CompID     uint32
	SurfID     uint32
}

// SharpEdge represents a sharp geometric crease/edge for PTD diffraction.
type SharpEdge struct {
	P0, P1   math3d.Vec3
	Dir      math3d.Vec3 // Unit edge vector (P1-P0)/Len
	Mid      math3d.Vec3
	Len      float64
	N1, N2   math3d.Vec3 // Adjacent face outward normals
	WedgeRad float64     // Exterior wedge angle (rad)
	CompID   uint32
}

// Hit holds a ray-triangle intersection result.
type Hit struct {
	T      float64
	TriIdx int
	Point  math3d.Vec3
	Normal math3d.Vec3
}

type bvhNode struct {
	BBox  math3d.BBox3
	Left  int32 // -1 for leaf
	Right int32
	Start int32 // index into triIndices
	Count int32 // >0 for leaf
}

// BVH is a static median-split AABB Bounding Volume Hierarchy for fast ray tracing.
type BVH struct {
	Tris       []Tri
	triIndices []int32
	nodes      []bvhNode
	RootBBox   math3d.BBox3
	SharpEdges []SharpEdge
	NumFaces   int
}

// BuildBVH triangulates a SurfaceMesh, builds a median-split BVH, and extracts sharp
// edges (dihedral crease > 25 deg or open boundary edges) for PTD diffraction.
func BuildBVH(pm *SurfaceMesh) *BVH {
	if pm == nil || len(pm.Faces) == 0 {
		return &BVH{}
	}
	tris := make([]Tri, 0, len(pm.Faces)*4)
	rootBB := math3d.EmptyBBox3()

	addTri := func(v0, v1, v2 math3d.Vec3, faceID, compID, surfID uint32) {
		e1 := v1.Sub(v0)
		e2 := v2.Sub(v0)
		c := e1.Cross(e2)
		area := 0.5 * c.Norm()
		if area < 1e-12 {
			return
		}
		n := c.Normalized()
		bb := math3d.EmptyBBox3()
		bb.Expand(v0)
		bb.Expand(v1)
		bb.Expand(v2)
		rootBB = rootBB.Union(bb)
		tris = append(tris, Tri{
			V0:       v0,
			V1:       v1,
			V2:       v2,
			E1:       e1,
			E2:       e2,
			Normal:   n,
			Centroid: v0.Add(v1).Add(v2).Scale(1.0 / 3.0),
			Area:     area,
			BBox:     bb,
			FaceID:   faceID,
			CompID:   compID,
			SurfID:   surfID,
		})
	}

	nv := uint32(len(pm.Vertices))
	for i, f := range pm.Faces {
		if f[0] >= nv || f[1] >= nv || f[2] >= nv {
			continue
		}
		var compID, surfID uint32
		if i < len(pm.ComponentID) {
			compID = pm.ComponentID[i]
		}
		if i < len(pm.SurfaceID) {
			surfID = pm.SurfaceID[i]
		}
		isTri := surfaceFaceIsTri(pm, i)
		v0, v1, v2 := pm.Vertices[f[0]], pm.Vertices[f[1]], pm.Vertices[f[2]]
		if isTri {
			addTri(v0, v1, v2, uint32(i), compID, surfID)
		} else {
			if f[3] >= nv {
				continue
			}
			v3 := pm.Vertices[f[3]]
			c := v0.Add(v1).Add(v2).Add(v3).Scale(0.25)
			addTri(v0, v1, c, uint32(i), compID, surfID)
			addTri(v1, v2, c, uint32(i), compID, surfID)
			addTri(v2, v3, c, uint32(i), compID, surfID)
			addTri(v3, v0, c, uint32(i), compID, surfID)
		}
	}

	idx := make([]int32, len(tris))
	for i := range idx {
		idx[i] = int32(i)
	}

	b := &BVH{
		Tris:       tris,
		triIndices: idx,
		nodes:      make([]bvhNode, 0, len(tris)*2),
		RootBBox:   rootBB,
		NumFaces:   len(pm.Faces),
	}
	if len(tris) > 0 {
		b.buildNode(0, len(tris))
	}
	b.SharpEdges = extractSharpEdges(pm, 25.0*math.Pi/180.0)
	return b
}

func (b *BVH) buildNode(start, end int) int32 {
	nodeIdx := int32(len(b.nodes))
	b.nodes = append(b.nodes, bvhNode{Left: -1, Right: -1})

	bb := math3d.EmptyBBox3()
	centBB := math3d.EmptyBBox3()
	for i := start; i < end; i++ {
		t := &b.Tris[b.triIndices[i]]
		bb = bb.Union(t.BBox)
		centBB.Expand(t.Centroid)
	}
	b.nodes[nodeIdx].BBox = bb

	count := end - start
	if count <= 4 {
		b.nodes[nodeIdx].Start = int32(start)
		b.nodes[nodeIdx].Count = int32(count)
		return nodeIdx
	}

	// Split along longest centroid axis.
	ext := centBB.Size()
	axis := 0
	if ext.Y > ext.X && ext.Y >= ext.Z {
		axis = 1
	} else if ext.Z > ext.X && ext.Z > ext.Y {
		axis = 2
	}

	sub := b.triIndices[start:end]
	tris := b.Tris
	switch axis {
	case 0:
		slices.SortFunc(sub, func(a, c int32) int {
			return cmp.Compare(tris[a].Centroid.X, tris[c].Centroid.X)
		})
	case 1:
		slices.SortFunc(sub, func(a, c int32) int {
			return cmp.Compare(tris[a].Centroid.Y, tris[c].Centroid.Y)
		})
	default:
		slices.SortFunc(sub, func(a, c int32) int {
			return cmp.Compare(tris[a].Centroid.Z, tris[c].Centroid.Z)
		})
	}

	mid := start + count/2
	left := b.buildNode(start, mid)
	right := b.buildNode(mid, end)
	b.nodes[nodeIdx].Left = left
	b.nodes[nodeIdx].Right = right
	return nodeIdx
}

func rayIntersectsBBox(orig, invDir math3d.Vec3, bb *math3d.BBox3, tMin, tMax float64) bool {
	var tx1, tx2 float64
	if invDir.X >= 0 {
		tx1 = (bb.Min.X - orig.X) * invDir.X
		tx2 = (bb.Max.X - orig.X) * invDir.X
	} else {
		tx1 = (bb.Max.X - orig.X) * invDir.X
		tx2 = (bb.Min.X - orig.X) * invDir.X
	}
	if tx1 > tMin {
		tMin = tx1
	}
	if tx2 < tMax {
		tMax = tx2
	}
	if !(tMax >= tMin) {
		return false
	}

	var ty1, ty2 float64
	if invDir.Y >= 0 {
		ty1 = (bb.Min.Y - orig.Y) * invDir.Y
		ty2 = (bb.Max.Y - orig.Y) * invDir.Y
	} else {
		ty1 = (bb.Max.Y - orig.Y) * invDir.Y
		ty2 = (bb.Min.Y - orig.Y) * invDir.Y
	}
	if ty1 > tMin {
		tMin = ty1
	}
	if ty2 < tMax {
		tMax = ty2
	}
	if !(tMax >= tMin) {
		return false
	}

	var tz1, tz2 float64
	if invDir.Z >= 0 {
		tz1 = (bb.Min.Z - orig.Z) * invDir.Z
		tz2 = (bb.Max.Z - orig.Z) * invDir.Z
	} else {
		tz1 = (bb.Max.Z - orig.Z) * invDir.Z
		tz2 = (bb.Min.Z - orig.Z) * invDir.Z
	}
	if tz1 > tMin {
		tMin = tz1
	}
	if tz2 < tMax {
		tMax = tz2
	}
	return tMax >= tMin
}

func rayIntersectsBBoxNear(orig, invDir math3d.Vec3, bb *math3d.BBox3, tMin, tMax float64) (float64, bool) {
	var tx1, tx2 float64
	if invDir.X >= 0 {
		tx1 = (bb.Min.X - orig.X) * invDir.X
		tx2 = (bb.Max.X - orig.X) * invDir.X
	} else {
		tx1 = (bb.Max.X - orig.X) * invDir.X
		tx2 = (bb.Min.X - orig.X) * invDir.X
	}
	if tx1 > tMin {
		tMin = tx1
	}
	if tx2 < tMax {
		tMax = tx2
	}
	if !(tMax >= tMin) {
		return 0, false
	}

	var ty1, ty2 float64
	if invDir.Y >= 0 {
		ty1 = (bb.Min.Y - orig.Y) * invDir.Y
		ty2 = (bb.Max.Y - orig.Y) * invDir.Y
	} else {
		ty1 = (bb.Max.Y - orig.Y) * invDir.Y
		ty2 = (bb.Min.Y - orig.Y) * invDir.Y
	}
	if ty1 > tMin {
		tMin = ty1
	}
	if ty2 < tMax {
		tMax = ty2
	}
	if !(tMax >= tMin) {
		return 0, false
	}

	var tz1, tz2 float64
	if invDir.Z >= 0 {
		tz1 = (bb.Min.Z - orig.Z) * invDir.Z
		tz2 = (bb.Max.Z - orig.Z) * invDir.Z
	} else {
		tz1 = (bb.Max.Z - orig.Z) * invDir.Z
		tz2 = (bb.Min.Z - orig.Z) * invDir.Z
	}
	if tz1 > tMin {
		tMin = tz1
	}
	if tz2 < tMax {
		tMax = tz2
	}
	return tMin, tMax >= tMin
}

func safeInv(v float64) float64 {
	if math.Abs(v) < 1e-18 {
		if v < 0 {
			return -1e18
		}
		return 1e18
	}
	return 1.0 / v
}

func precomputeInvDir(dir math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: safeInv(dir.X), Y: safeInv(dir.Y), Z: safeInv(dir.Z)}
}

// Intersect finds the closest ray-triangle hit in [tMin, tMax].
func (b *BVH) Intersect(orig, dir math3d.Vec3, tMin, tMax float64) (Hit, bool) {
	return b.intersectPrecomp(orig, dir, precomputeInvDir(dir), tMin, tMax)
}

func (b *BVH) intersectPrecomp(orig, dir, invDir math3d.Vec3, tMin, tMax float64) (Hit, bool) {
	if len(b.nodes) == 0 {
		return Hit{}, false
	}
	nodes := b.nodes
	triIndices := b.triIndices
	tris := b.Tris

	bestT := tMax
	bestTri := int32(-1)

	if !rayIntersectsBBox(orig, invDir, &nodes[0].BBox, tMin, bestT) {
		return Hit{}, false
	}

	var stack [64]int32
	sp := 1
	stack[0] = 0

	for sp > 0 {
		sp--
		node := &nodes[stack[sp]]
		if node.Count > 0 {
			end := node.Start + node.Count
			for i := node.Start; i < end; i++ {
				tIdx := triIndices[i]
				if t, ok := rayTriIntersect(orig, dir, &tris[tIdx], tMin, bestT); ok {
					bestT = t
					bestTri = tIdx
				}
			}
		} else {
			var tL, tR float64
			var hitL, hitR bool
			if node.Left >= 0 {
				tL, hitL = rayIntersectsBBoxNear(orig, invDir, &nodes[node.Left].BBox, tMin, bestT)
			}
			if node.Right >= 0 {
				tR, hitR = rayIntersectsBBoxNear(orig, invDir, &nodes[node.Right].BBox, tMin, bestT)
			}
			if hitL && hitR {
				if sp+2 <= len(stack) {
					if tL <= tR {
						stack[sp] = node.Right
						stack[sp+1] = node.Left
					} else {
						stack[sp] = node.Left
						stack[sp+1] = node.Right
					}
					sp += 2
				}
			} else if hitL {
				if sp < len(stack) {
					stack[sp] = node.Left
					sp++
				}
			} else if hitR {
				if sp < len(stack) {
					stack[sp] = node.Right
					sp++
				}
			}
		}
	}

	if bestTri < 0 {
		return Hit{}, false
	}
	tri := &tris[bestTri]
	return Hit{
		T:      bestT,
		TriIdx: int(bestTri),
		Point:  orig.Add(dir.Scale(bestT)),
		Normal: tri.Normal,
	}, true
}

// Occluded returns true if any triangle blocks the ray segment [tMin, tMax].
func (b *BVH) Occluded(orig, dir math3d.Vec3, tMin, tMax float64) bool {
	return b.occludedPrecomp(orig, dir, precomputeInvDir(dir), tMin, tMax)
}

func (b *BVH) occludedPrecomp(orig, dir, invDir math3d.Vec3, tMin, tMax float64) bool {
	if len(b.nodes) == 0 {
		return false
	}
	nodes := b.nodes
	triIndices := b.triIndices
	tris := b.Tris

	var stack [64]int32
	sp := 1
	stack[0] = 0

	for sp > 0 {
		sp--
		node := &nodes[stack[sp]]
		if !rayIntersectsBBox(orig, invDir, &node.BBox, tMin, tMax) {
			continue
		}
		if node.Count > 0 {
			end := node.Start + node.Count
			for i := node.Start; i < end; i++ {
				if _, ok := rayTriIntersect(orig, dir, &tris[triIndices[i]], tMin, tMax); ok {
					return true
				}
			}
		} else {
			if node.Left >= 0 && sp < len(stack) {
				stack[sp] = node.Left
				sp++
			}
			if node.Right >= 0 && sp < len(stack) {
				stack[sp] = node.Right
				sp++
			}
		}
	}
	return false
}

// Möller-Trumbore ray-triangle intersection.
func rayTriIntersect(orig, dir math3d.Vec3, tri *Tri, tMin, tMax float64) (float64, bool) {
	pvec := dir.Cross(tri.E2)
	det := tri.E1.Dot(pvec)
	if math.Abs(det) < 1e-12 {
		return 0, false
	}
	invDet := 1.0 / det
	tvec := orig.Sub(tri.V0)
	u := tvec.Dot(pvec) * invDet
	if u < -1e-9 || u > 1.0+1e-9 {
		return 0, false
	}
	qvec := tvec.Cross(tri.E1)
	v := dir.Dot(qvec) * invDet
	if v < -1e-9 || u+v > 1.0+1e-9 {
		return 0, false
	}
	t := tri.E2.Dot(qvec) * invDet
	if t < tMin || t > tMax {
		return 0, false
	}
	return t, true
}

// extractSharpEdges finds all undirected mesh edges whose adjacent face normals
// differ by at least minCreaseRad (e.g. leading/trailing edges, chines, plate borders).
func extractSharpEdges(pm *SurfaceMesh, minCreaseRad float64) []SharpEdge {
	type edgeKey struct{ a, b uint32 }
	type adjFace struct {
		faceIdx int
	}
	edgeFaces := make(map[edgeKey][]adjFace, len(pm.Faces)*2)

	addE := func(u, v uint32, fIdx int) {
		if u == v {
			return
		}
		if u > v {
			u, v = v, u
		}
		k := edgeKey{u, v}
		edgeFaces[k] = append(edgeFaces[k], adjFace{faceIdx: fIdx})
	}

	nv := uint32(len(pm.Vertices))
	for i, f := range pm.Faces {
		if f[0] >= nv || f[1] >= nv || f[2] >= nv {
			continue
		}
		isTri := surfaceFaceIsTri(pm, i)
		if isTri {
			addE(f[0], f[1], i)
			addE(f[1], f[2], i)
			addE(f[2], f[0], i)
		} else {
			if f[3] >= nv {
				continue
			}
			addE(f[0], f[1], i)
			addE(f[1], f[2], i)
			addE(f[2], f[3], i)
			addE(f[3], f[0], i)
		}
	}

	cosThresh := math.Cos(minCreaseRad)
	var edges []SharpEdge
	for k, faces := range edgeFaces {
		p0, p1 := pm.Vertices[k.a], pm.Vertices[k.b]
		seg := p1.Sub(p0)
		length := seg.Norm()
		if length < 1e-6 {
			continue
		}
		if len(faces) == 1 {
			// Open boundary edge (e.g., thin flat plate or open dihedral): sharp 0-rad knife edge.
			f0 := faces[0].faceIdx
			n0 := faceNormal(pm, f0)
			var compID uint32
			if f0 < len(pm.ComponentID) {
				compID = pm.ComponentID[f0]
			}
			edges = append(edges, SharpEdge{
				P0:       p0,
				P1:       p1,
				Dir:      seg.Scale(1.0 / length),
				Mid:      p0.Add(p1).Scale(0.5),
				Len:      length,
				N1:       n0,
				N2:       n0.Neg(),
				WedgeRad: 2.0 * math.Pi,
				CompID:   compID,
			})
		} else if len(faces) >= 2 {
			f0, f1 := faces[0].faceIdx, faces[1].faceIdx
			n1, n2 := faceNormal(pm, f0), faceNormal(pm, f1)
			dot := n1.Dot(n2)
			if dot < cosThresh {
				if dot < -1 {
					dot = -1
				} else if dot > 1 {
					dot = 1
				}
				angle := math.Acos(dot)
				var compID uint32
				if f0 < len(pm.ComponentID) {
					compID = pm.ComponentID[f0]
				}
				edges = append(edges, SharpEdge{
					P0:       p0,
					P1:       p1,
					Dir:      seg.Scale(1.0 / length),
					Mid:      p0.Add(p1).Scale(0.5),
					Len:      length,
					N1:       n1,
					N2:       n2,
					WedgeRad: math.Pi + angle,
					CompID:   compID,
				})
			}
		}
	}
	return edges
}
