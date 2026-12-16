package pick

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

const (
	bvhMaxLeafTris = 4
	bvhMaxDepth    = 32
)

type bvhNode struct {
	minX, minY, minZ float64
	maxX, maxY, maxZ float64
	// When triCount > 0 this is a leaf node and leftFirst indexes into triIDs.
	// When triCount == 0 this is an internal node with children leftFirst and leftFirst+1.
	leftFirst int32
	triCount  int32
}

// MeshBVH is a read-only, concurrency-safe Axis-Aligned Bounding Box BVH over a
// scene.MeshBuffer supporting >65,535 triangles with full 32-bit triangle indices.
type MeshBVH struct {
	mesh   *scene.MeshBuffer
	nodes  []bvhNode
	triIDs []int32
}

type triBounds struct {
	minX, minY, minZ float64
	maxX, maxY, maxZ float64
	cx, cy, cz       float64
}

// BuildMeshBVH builds an AABB BVH over mesh for O(log N) exact Möller–Trumbore
// raycasting. Out-of-bounds triangles are safely ignored.
func BuildMeshBVH(mesh *scene.MeshBuffer) *MeshBVH {
	if mesh == nil || len(mesh.Indices) < 3 || len(mesh.Positions) < 9 {
		return &MeshBVH{mesh: mesh}
	}
	nTris := len(mesh.Indices) / 3
	nVerts := len(mesh.Positions) / 3

	triIDs := make([]int32, 0, nTris)
	bounds := make([]triBounds, nTris)
	for t := 0; t < nTris; t++ {
		v0 := int(mesh.Indices[t*3])
		v1 := int(mesh.Indices[t*3+1])
		v2 := int(mesh.Indices[t*3+2])
		if v0 < 0 || v1 < 0 || v2 < 0 || v0 >= nVerts || v1 >= nVerts || v2 >= nVerts {
			continue
		}
		i0, i1, i2 := v0*3, v1*3, v2*3
		x0, y0, z0 := float64(mesh.Positions[i0]), float64(mesh.Positions[i0+1]), float64(mesh.Positions[i0+2])
		x1, y1, z1 := float64(mesh.Positions[i1]), float64(mesh.Positions[i1+1]), float64(mesh.Positions[i1+2])
		x2, y2, z2 := float64(mesh.Positions[i2]), float64(mesh.Positions[i2+1]), float64(mesh.Positions[i2+2])

		tb := triBounds{
			minX: min3(x0, x1, x2),
			minY: min3(y0, y1, y2),
			minZ: min3(z0, z1, z2),
			maxX: max3(x0, x1, x2),
			maxY: max3(y0, y1, y2),
			maxZ: max3(z0, z1, z2),
			cx:   (x0 + x1 + x2) / 3.0,
			cy:   (y0 + y1 + y2) / 3.0,
			cz:   (z0 + z1 + z2) / 3.0,
		}
		bounds[t] = tb
		triIDs = append(triIDs, int32(t))
	}
	if len(triIDs) == 0 {
		return &MeshBVH{mesh: mesh}
	}

	b := &MeshBVH{
		mesh:   mesh,
		nodes:  make([]bvhNode, 1, min(len(triIDs)*2, 1<<20)),
		triIDs: triIDs,
	}
	b.nodes[0] = bvhNode{leftFirst: 0, triCount: int32(len(triIDs))}
	b.updateBounds(0, bounds)
	b.subdivide(0, 0, bounds)
	return b
}

// TriangleCount returns the number of valid triangles indexed in the BVH.
func (b *MeshBVH) TriangleCount() int {
	if b == nil {
		return 0
	}
	return len(b.triIDs)
}

func (b *MeshBVH) updateBounds(nodeIdx int32, bounds []triBounds) {
	n := &b.nodes[nodeIdx]
	minX, minY, minZ := math.Inf(1), math.Inf(1), math.Inf(1)
	maxX, maxY, maxZ := math.Inf(-1), math.Inf(-1), math.Inf(-1)
	end := n.leftFirst + n.triCount
	for i := n.leftFirst; i < end; i++ {
		tb := bounds[b.triIDs[i]]
		if tb.minX < minX {
			minX = tb.minX
		}
		if tb.minY < minY {
			minY = tb.minY
		}
		if tb.minZ < minZ {
			minZ = tb.minZ
		}
		if tb.maxX > maxX {
			maxX = tb.maxX
		}
		if tb.maxY > maxY {
			maxY = tb.maxY
		}
		if tb.maxZ > maxZ {
			maxZ = tb.maxZ
		}
	}
	n.minX, n.minY, n.minZ = minX, minY, minZ
	n.maxX, n.maxY, n.maxZ = maxX, maxY, maxZ
}

func (b *MeshBVH) subdivide(nodeIdx int32, depth int, bounds []triBounds) {
	first := b.nodes[nodeIdx].leftFirst
	count := b.nodes[nodeIdx].triCount
	if count <= bvhMaxLeafTris || depth >= bvhMaxDepth {
		return
	}

	// Compute centroid bounds to choose split axis and midpoint.
	cMinX, cMinY, cMinZ := math.Inf(1), math.Inf(1), math.Inf(1)
	cMaxX, cMaxY, cMaxZ := math.Inf(-1), math.Inf(-1), math.Inf(-1)
	end := first + count
	for i := first; i < end; i++ {
		tb := bounds[b.triIDs[i]]
		if tb.cx < cMinX {
			cMinX = tb.cx
		}
		if tb.cy < cMinY {
			cMinY = tb.cy
		}
		if tb.cz < cMinZ {
			cMinZ = tb.cz
		}
		if tb.cx > cMaxX {
			cMaxX = tb.cx
		}
		if tb.cy > cMaxY {
			cMaxY = tb.cy
		}
		if tb.cz > cMaxZ {
			cMaxZ = tb.cz
		}
	}

	extX, extY, extZ := cMaxX-cMinX, cMaxY-cMinY, cMaxZ-cMinZ
	axis := 0
	splitPos := (cMinX + cMaxX) * 0.5
	maxExt := extX
	if extY > maxExt {
		axis = 1
		splitPos = (cMinY + cMaxY) * 0.5
		maxExt = extY
	}
	if extZ > maxExt {
		axis = 2
		splitPos = (cMinZ + cMaxZ) * 0.5
		maxExt = extZ
	}
	if maxExt <= 1e-12 {
		return
	}

	i, j := first, end-1
	for i <= j {
		tb := bounds[b.triIDs[i]]
		var c float64
		switch axis {
		case 0:
			c = tb.cx
		case 1:
			c = tb.cy
		default:
			c = tb.cz
		}
		if c < splitPos {
			i++
		} else {
			b.triIDs[i], b.triIDs[j] = b.triIDs[j], b.triIDs[i]
			j--
		}
	}
	leftCount := i - first
	if leftCount == 0 || leftCount == count {
		return
	}

	leftIdx := int32(len(b.nodes))
	rightIdx := leftIdx + 1
	b.nodes = append(b.nodes,
		bvhNode{leftFirst: first, triCount: leftCount},
		bvhNode{leftFirst: i, triCount: count - leftCount},
	)
	b.nodes[nodeIdx].leftFirst = leftIdx
	b.nodes[nodeIdx].triCount = 0

	b.updateBounds(leftIdx, bounds)
	b.updateBounds(rightIdx, bounds)
	b.subdivide(leftIdx, depth+1, bounds)
	b.subdivide(rightIdx, depth+1, bounds)
}

// Raycast casts a ray (origin, unit dir) against the BVH and returns the closest
// triangle hit with exact 32-bit TriangleIdx, ComponentID, and PanelID.
// Safe for concurrent calls from multiple goroutines.
func (b *MeshBVH) Raycast(origin, dir math3d.Vec3) Hit {
	if b == nil || b.mesh == nil || len(b.nodes) == 0 || len(b.triIDs) == 0 {
		return Hit{}
	}
	best := Hit{Distance: math.Inf(1)}
	if _, ok := rayHitsNode(&b.nodes[0], origin, dir, best.Distance); !ok {
		return Hit{}
	}

	var stack [64]int32
	sp := 0
	stack[sp] = 0
	sp++

	mesh := b.mesh
	pos := mesh.Positions
	idx := mesh.Indices

	for sp > 0 {
		sp--
		n := &b.nodes[stack[sp]]
		if n.triCount > 0 {
			end := n.leftFirst + n.triCount
			for k := n.leftFirst; k < end; k++ {
				t := int(b.triIDs[k])
				i0 := int(idx[t*3]) * 3
				i1 := int(idx[t*3+1]) * 3
				i2 := int(idx[t*3+2]) * 3
				v0 := math3d.Vec3{X: float64(pos[i0]), Y: float64(pos[i0+1]), Z: float64(pos[i0+2])}
				v1 := math3d.Vec3{X: float64(pos[i1]), Y: float64(pos[i1+1]), Z: float64(pos[i1+2])}
				v2 := math3d.Vec3{X: float64(pos[i2]), Y: float64(pos[i2+1]), Z: float64(pos[i2+2])}

				dist, ok := rayTriangle(origin, dir, v0, v1, v2)
				if ok && dist > 1e-6 && dist < best.Distance {
					best.Found = true
					best.Distance = dist
					best.Point = origin.Add(dir.Scale(dist))
					best.Normal = v1.Sub(v0).Cross(v2.Sub(v0)).Normalized()
					best.TriangleIdx = t
					if t < len(mesh.ComponentID) {
						best.ComponentID = mesh.ComponentID[t]
					}
					if t < len(mesh.PanelID) {
						best.PanelID = mesh.PanelID[t]
					}
				}
			}
			continue
		}

		leftIdx := n.leftFirst
		rightIdx := leftIdx + 1
		dL, hitL := rayHitsNode(&b.nodes[leftIdx], origin, dir, best.Distance)
		dR, hitR := rayHitsNode(&b.nodes[rightIdx], origin, dir, best.Distance)

		if hitL && hitR {
			// Push farther child first so closer child is popped first.
			if dL <= dR {
				stack[sp] = rightIdx
				stack[sp+1] = leftIdx
			} else {
				stack[sp] = leftIdx
				stack[sp+1] = rightIdx
			}
			sp += 2
		} else if hitL {
			stack[sp] = leftIdx
			sp++
		} else if hitR {
			stack[sp] = rightIdx
			sp++
		}
	}

	if !best.Found {
		return Hit{}
	}
	return best
}

func rayHitsNode(n *bvhNode, orig, dir math3d.Vec3, maxDist float64) (float64, bool) {
	tmin := 0.0
	tmax := maxDist

	if !slabInterval(orig.X, dir.X, n.minX, n.maxX, &tmin, &tmax) {
		return 0, false
	}
	if !slabInterval(orig.Y, dir.Y, n.minY, n.maxY, &tmin, &tmax) {
		return 0, false
	}
	if !slabInterval(orig.Z, dir.Z, n.minZ, n.maxZ, &tmin, &tmax) {
		return 0, false
	}
	return tmin, tmax >= 0
}

func slabInterval(o, d, lo, hi float64, tmin, tmax *float64) bool {
	if math.Abs(d) < 1e-12 {
		return o >= lo && o <= hi
	}
	invD := 1.0 / d
	t1 := (lo - o) * invD
	t2 := (hi - o) * invD
	if t1 > t2 {
		t1, t2 = t2, t1
	}
	if t1 > *tmin {
		*tmin = t1
	}
	if t2 < *tmax {
		*tmax = t2
	}
	return *tmin <= *tmax
}

func min3(a, b, c float64) float64 {
	return math.Min(a, math.Min(b, c))
}

func max3(a, b, c float64) float64 {
	return math.Max(a, math.Max(b, c))
}
