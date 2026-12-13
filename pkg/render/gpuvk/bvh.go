package gpuvk

import (
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

// BVHNode is a cache-friendly 32-byte flat BVH node matching VkBVHNode in
// vk_engine.h and std430 layout in pathtrace.comp byte-for-byte.
type BVHNode struct {
	MinX, MinY, MinZ float32
	LeftFirst        uint32 // leaf (TriCount > 0): first triangle index; internal: left child index (right = left + 1)
	MaxX, MaxY, MaxZ float32
	TriCount         uint32 // > 0 indicates leaf node
}

// PTTri is a 128-byte (8 x vec4) path-tracing triangle with smooth vertex
// normals and physically-based material parameters matching VkPTTri in
// vk_engine.h and std430 layout in pathtrace.comp byte-for-byte.
type PTTri struct {
	V0X, V0Y, V0Z, Metallic     float32
	E1X, E1Y, E1Z, Roughness    float32
	E2X, E2Y, E2Z, Transmission float32
	N0X, N0Y, N0Z, IOR          float32
	N1X, N1Y, N1Z, EmissR       float32
	N2X, N2Y, N2Z, EmissG       float32
	AlbR, AlbG, AlbB, AlbA      float32
	EmissB, CoatWeight          float32
	Flags, Pad                  float32
}

// SceneBVH holds the flattened SAH BVH nodes, reordered triangles, and overall
// scene bounding box for GPU compute path tracing.
type SceneBVH struct {
	Nodes          []BVHNode
	Tris           []PTTri
	BBox           math3d.BBox3
	DecalUBO       gpuDecalUBO
	DecalAtlasRGBA []byte
	DecalAtlasW    int
	DecalAtlasH    int
}

const (
	sahBinCount    = 12
	bvhMaxLeafTris = 4
)

// BuildSceneBVH extracts all visible scene geometry with 42-degree auto-split
// smooth vertex normals and aerospace PBR materials, then builds a flat
// SAH-binned BVH.
func BuildSceneBVH(s *scene.Scene, opts swrast.Options) SceneBVH {
	if s == nil {
		return SceneBVH{}
	}

	var tris []PTTri
	bbox := math3d.EmptyBBox3()
	failingComps := s.ResolvedFailingComps()
	focusGhostRT := isFocusActive(s) && s.FocusDimAlpha < 0.25

	var liv *livery.LiverySpec
	if !isBlankLivery(s.Livery) {
		liv = s.Livery
	}
	hasDedicatedCanopy := hasDedicatedCanopyComp(s.CompNames, s.MovingParts)

	emptyPrimary := s.Primary == nil || s.Primary.TriangleCount() == 0
	var primaryBBox math3d.BBox3
	var decalUBO gpuDecalUBO
	var decalAtlas []byte
	var decalW, decalH int
	cpuLiv := liv
	if !emptyPrimary {
		primaryBBox = s.Primary.BBox
		if primaryBBox.IsEmpty() {
			primaryBBox = computeMeshBBox32(s.Primary)
		}
		if liv != nil && len(liv.Decals) > 0 {
			decalUBO, decalAtlas, decalW, decalH, cpuLiv = buildGPUDecals(liv, primaryBBox)
		}
		tris = appendPrimaryPTTris(tris, s.Primary, failingComps, cpuLiv, s.CompNames, primaryBBox, hasDedicatedCanopy, s, focusGhostRT)
		expandBBox(&bbox, primaryBBox)
	}

	for _, mp := range s.MovingParts {
		if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
			continue
		}
		ghostPart := focusGhostRT && !isFocusedComp(s, meshFirstCompID(mp.Mesh))
		tris = appendMovingPartPTTris(tris, mp, cpuLiv, primaryBBox, ghostPart, s.FocusDimAlpha)
		expandBBox(&bbox, computeMeshBBox32(mp.Mesh))
	}

	for _, hp := range s.HardwareParts {
		if hp.Mesh == nil || hp.Mesh.TriangleCount() == 0 {
			continue
		}
		hwComp := meshFirstCompID(hp.Mesh)
		isFocusedHW := focusGhostRT && isFocusedComp(s, hwComp)
		if !emptyPrimary && !isFocusedHW && !hp.External && !isAlwaysVisibleHardwareRole(hp.Role) {
			continue
		}
		ghostPart := focusGhostRT && !isFocusedHW
		tris = appendMovingPartPTTris(tris, hp, nil, primaryBBox, ghostPart, s.FocusDimAlpha)
		expandBBox(&bbox, computeMeshBBox32(hp.Mesh))
	}

	if len(tris) == 0 {
		return SceneBVH{BBox: defaultEmptyGridBBox()}
	}

	nodes, ordered := BuildBVH(tris)
	return SceneBVH{
		Nodes:          nodes,
		Tris:           ordered,
		BBox:           bbox,
		DecalUBO:       decalUBO,
		DecalAtlasRGBA: decalAtlas,
		DecalAtlasW:    decalW,
		DecalAtlasH:    decalH,
	}
}

// BuildBVH constructs a compact flat SAH-binned BVH over tris and returns the
// flat node slice together with triangles reordered into contiguous leaf order.
func BuildBVH(tris []PTTri) ([]BVHNode, []PTTri) {
	n := len(tris)
	if n == 0 {
		return nil, nil
	}

	triMin := make([][3]float32, n)
	triMax := make([][3]float32, n)
	triCent := make([][3]float32, n)
	triIdx := make([]uint32, n)

	for i := 0; i < n; i++ {
		t := &tris[i]
		p0x, p0y, p0z := t.V0X, t.V0Y, t.V0Z
		p1x, p1y, p1z := p0x+t.E1X, p0y+t.E1Y, p0z+t.E1Z
		p2x, p2y, p2z := p0x+t.E2X, p0y+t.E2Y, p0z+t.E2Z

		mnX := min3f(p0x, p1x, p2x)
		mnY := min3f(p0y, p1y, p2y)
		mnZ := min3f(p0z, p1z, p2z)
		mxX := max3f(p0x, p1x, p2x)
		mxY := max3f(p0y, p1y, p2y)
		mxZ := max3f(p0z, p1z, p2z)

		triMin[i] = [3]float32{mnX, mnY, mnZ}
		triMax[i] = [3]float32{mxX, mxY, mxZ}
		triCent[i] = [3]float32{0.5 * (mnX + mxX), 0.5 * (mnY + mxY), 0.5 * (mnZ + mxZ)}
		triIdx[i] = uint32(i)
	}

	nodes := make([]BVHNode, 1, 2*n)
	updateNodeBounds(&nodes[0], 0, uint32(n), triIdx, triMin, triMax)
	subdivideBVH(&nodes, 0, triIdx, triMin, triMax, triCent)

	ordered := make([]PTTri, n)
	for i, idx := range triIdx {
		ordered[i] = tris[idx]
	}
	return nodes, ordered
}

func updateNodeBounds(node *BVHNode, first, count uint32, triIdx []uint32, triMin, triMax [][3]float32) {
	mnX, mnY, mnZ := float32(math.MaxFloat32), float32(math.MaxFloat32), float32(math.MaxFloat32)
	mxX, mxY, mxZ := float32(-math.MaxFloat32), float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	end := first + count
	for i := first; i < end; i++ {
		id := triIdx[i]
		mn := triMin[id]
		mx := triMax[id]
		if mn[0] < mnX {
			mnX = mn[0]
		}
		if mn[1] < mnY {
			mnY = mn[1]
		}
		if mn[2] < mnZ {
			mnZ = mn[2]
		}
		if mx[0] > mxX {
			mxX = mx[0]
		}
		if mx[1] > mxY {
			mxY = mx[1]
		}
		if mx[2] > mxZ {
			mxZ = mx[2]
		}
	}
	node.MinX, node.MinY, node.MinZ = mnX, mnY, mnZ
	node.MaxX, node.MaxY, node.MaxZ = mxX, mxY, mxZ
	node.LeftFirst = first
	node.TriCount = count
}

type sahBin struct {
	mn    [3]float32
	mx    [3]float32
	count int32
}

func subdivideBVH(
	nodes *[]BVHNode,
	nodeIdx uint32,
	triIdx []uint32,
	triMin, triMax, triCent [][3]float32,
) {
	node := (*nodes)[nodeIdx]
	first := node.LeftFirst
	count := node.TriCount
	if count <= bvhMaxLeafTris {
		return
	}

	cMin := [3]float32{float32(math.MaxFloat32), float32(math.MaxFloat32), float32(math.MaxFloat32)}
	cMax := [3]float32{float32(-math.MaxFloat32), float32(-math.MaxFloat32), float32(-math.MaxFloat32)}
	end := first + count
	for i := first; i < end; i++ {
		c := triCent[triIdx[i]]
		for a := 0; a < 3; a++ {
			if c[a] < cMin[a] {
				cMin[a] = c[a]
			}
			if c[a] > cMax[a] {
				cMax[a] = c[a]
			}
		}
	}

	bestAxis := -1
	bestPos := float32(0)
	bestCost := float32(math.MaxFloat32)

	var bins [sahBinCount]sahBin
	var leftArea [sahBinCount - 1]float32
	var leftCount [sahBinCount - 1]int32

	for axis := 0; axis < 3; axis++ {
		extent := cMax[axis] - cMin[axis]
		if extent < 1e-6 {
			continue
		}
		for b := 0; b < sahBinCount; b++ {
			bins[b] = sahBin{
				mn: [3]float32{float32(math.MaxFloat32), float32(math.MaxFloat32), float32(math.MaxFloat32)},
				mx: [3]float32{float32(-math.MaxFloat32), float32(-math.MaxFloat32), float32(-math.MaxFloat32)},
			}
		}
		scale := float32(sahBinCount) / extent
		for i := first; i < end; i++ {
			id := triIdx[i]
			bi := int((triCent[id][axis] - cMin[axis]) * scale)
			if bi < 0 {
				bi = 0
			} else if bi >= sahBinCount {
				bi = sahBinCount - 1
			}
			b := &bins[bi]
			b.count++
			expandBox3(&b.mn, &b.mx, triMin[id], triMax[id])
		}

		// Prefix sweep from left
		lMn := [3]float32{float32(math.MaxFloat32), float32(math.MaxFloat32), float32(math.MaxFloat32)}
		lMx := [3]float32{float32(-math.MaxFloat32), float32(-math.MaxFloat32), float32(-math.MaxFloat32)}
		lSum := int32(0)
		for b := 0; b < sahBinCount-1; b++ {
			if bins[b].count > 0 {
				expandBox3(&lMn, &lMx, bins[b].mn, bins[b].mx)
				lSum += bins[b].count
			}
			leftCount[b] = lSum
			leftArea[b] = boxHalfArea(lMn, lMx)
		}

		// Suffix sweep from right
		rMn := [3]float32{float32(math.MaxFloat32), float32(math.MaxFloat32), float32(math.MaxFloat32)}
		rMx := [3]float32{float32(-math.MaxFloat32), float32(-math.MaxFloat32), float32(-math.MaxFloat32)}
		rSum := int32(0)
		for b := sahBinCount - 2; b >= 0; b-- {
			if bins[b+1].count > 0 {
				expandBox3(&rMn, &rMx, bins[b+1].mn, bins[b+1].mx)
				rSum += bins[b+1].count
			}
			if leftCount[b] == 0 || rSum == 0 {
				continue
			}
			cost := float32(leftCount[b])*leftArea[b] + float32(rSum)*boxHalfArea(rMn, rMx)
			if cost < bestCost {
				bestCost = cost
				bestAxis = axis
				bestPos = cMin[axis] + extent*float32(b+1)/float32(sahBinCount)
			}
		}
	}

	if bestAxis < 0 {
		return
	}

	parentArea := boxHalfArea(
		[3]float32{node.MinX, node.MinY, node.MinZ},
		[3]float32{node.MaxX, node.MaxY, node.MaxZ},
	)
	if count <= 8 && bestCost >= float32(count)*parentArea {
		return
	}

	// Partition triIdx[first..end) in place.
	i := int(first)
	j := int(end) - 1
	for i <= j {
		if triCent[triIdx[i]][bestAxis] < bestPos {
			i++
		} else {
			triIdx[i], triIdx[j] = triIdx[j], triIdx[i]
			j--
		}
	}

	leftCountU := uint32(i) - first
	if leftCountU == 0 || leftCountU == count {
		// Fallback to midpoint split if all centroids coincided on split plane.
		leftCountU = count / 2
	}

	leftChildIdx := uint32(len(*nodes))
	*nodes = append(*nodes, BVHNode{}, BVHNode{})

	updateNodeBounds(&(*nodes)[leftChildIdx], first, leftCountU, triIdx, triMin, triMax)
	updateNodeBounds(&(*nodes)[leftChildIdx+1], first+leftCountU, count-leftCountU, triIdx, triMin, triMax)

	(*nodes)[nodeIdx].LeftFirst = leftChildIdx
	(*nodes)[nodeIdx].TriCount = 0

	subdivideBVH(nodes, leftChildIdx, triIdx, triMin, triMax, triCent)
	subdivideBVH(nodes, leftChildIdx+1, triIdx, triMin, triMax, triCent)
}

func expandBox3(mn, mx *[3]float32, aMin, aMax [3]float32) {
	if aMin[0] < mn[0] {
		mn[0] = aMin[0]
	}
	if aMin[1] < mn[1] {
		mn[1] = aMin[1]
	}
	if aMin[2] < mn[2] {
		mn[2] = aMin[2]
	}
	if aMax[0] > mx[0] {
		mx[0] = aMax[0]
	}
	if aMax[1] > mx[1] {
		mx[1] = aMax[1]
	}
	if aMax[2] > mx[2] {
		mx[2] = aMax[2]
	}
}

func boxHalfArea(mn, mx [3]float32) float32 {
	dx := mx[0] - mn[0]
	dy := mx[1] - mn[1]
	dz := mx[2] - mn[2]
	if dx <= 0 && dy <= 0 && dz <= 0 {
		return 0
	}
	return dx*dy + dy*dz + dz*dx
}

func min3f(a, b, c float32) float32 {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}

func max3f(a, b, c float32) float32 {
	if b > a {
		a = b
	}
	if c > a {
		a = c
	}
	return a
}

func srgbToLin32(v float32) float32 {
	if v <= 0 {
		return 0
	}
	return float32(math.Pow(float64(v), 2.2))
}

func hasDedicatedCanopyComp(compNames map[uint32]string, moving []scene.MovingPartMesh) bool {
	for _, name := range compNames {
		if livery.NormalizeComponentRole(name) == "canopy" {
			return true
		}
		low := strings.ToLower(name)
		if strings.Contains(low, "canopy") || strings.Contains(low, "cockpit") {
			return true
		}
	}
	for _, mp := range moving {
		low := strings.ToLower(mp.Role)
		if strings.Contains(low, "canopy") || strings.Contains(low, "glass") {
			return true
		}
	}
	return false
}

func computeMeshBBox32(m *scene.MeshBuffer) math3d.BBox3 {
	if m == nil {
		return math3d.EmptyBBox3()
	}
	if !m.BBox.IsEmpty() {
		return m.BBox
	}
	b := math3d.EmptyBBox3()
	for i := 0; i+2 < len(m.Positions); i += 3 {
		x, y, z := float64(m.Positions[i]), float64(m.Positions[i+1]), float64(m.Positions[i+2])
		if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) || math.IsNaN(z) || math.IsInf(z, 0) {
			continue
		}
		b.Expand(math3d.Vec3{X: x, Y: y, Z: z})
	}
	return b
}

func expandBBox(dst *math3d.BBox3, src math3d.BBox3) {
	if src.IsEmpty() {
		return
	}
	dst.Expand(src.Min)
	dst.Expand(src.Max)
}

func appendPrimaryPTTris(
	dst []PTTri,
	m *scene.MeshBuffer,
	failingComps map[uint32]bool,
	liv *livery.LiverySpec,
	compNames map[uint32]string,
	bbox math3d.BBox3,
	hasDedicatedCanopy bool,
	sc *scene.Scene,
	focusGhostRT bool,
) []PTTri {
	nTris := m.TriangleCount()
	if nTris == 0 {
		return dst
	}
	smoothN := computeAutoSplitSmoothNormals(m, defaultCreaseAngleDeg)
	nVerts := len(m.Positions) / 3
	acLen := bbox.Max.X - bbox.Min.X
	acH := bbox.Max.Z - bbox.Min.Z

	for t := 0; t < nTris; t++ {
		vi0 := int(m.Indices[t*3])
		vi1 := int(m.Indices[t*3+1])
		vi2 := int(m.Indices[t*3+2])
		if vi0 >= nVerts || vi1 >= nVerts || vi2 >= nVerts {
			continue
		}

		p0x, p0y, p0z := m.Positions[vi0*3], m.Positions[vi0*3+1], m.Positions[vi0*3+2]
		p1x, p1y, p1z := m.Positions[vi1*3], m.Positions[vi1*3+1], m.Positions[vi1*3+2]
		p2x, p2y, p2z := m.Positions[vi2*3], m.Positions[vi2*3+1], m.Positions[vi2*3+2]
		e1x, e1y, e1z := p1x-p0x, p1y-p0y, p1z-p0z
		e2x, e2y, e2z := p2x-p0x, p2y-p0y, p2z-p0z

		// Skip degenerate or non-finite triangles.
		cx := e1y*e2z - e1z*e2y
		cy := e1z*e2x - e1x*e2z
		cz := e1x*e2y - e1y*e2x
		area2 := cx*cx + cy*cy + cz*cz
		if !(area2 > 1e-14) || math.IsNaN(float64(area2)) || math.IsInf(float64(area2), 0) {
			continue
		}

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}
		var compName string
		if compNames != nil {
			compName = compNames[compID]
		}

		cent := math3d.Vec3{
			X: float64(p0x+p1x+p2x) / 3.0,
			Y: float64(p0y+p1y+p2y) / 3.0,
			Z: float64(p0z+p1z+p2z) / 3.0,
		}
		fn := math3d.Vec3{X: float64(cx), Y: float64(cy), Z: float64(cz)}.Normalized()

		// Default brushed aerospace aluminum material (linear space).
		albR, albG, albB, albA := float32(0.58), float32(0.62), float32(0.68), float32(1.0)
		met, rough, trans, ior, coat := float32(0.84), float32(0.24), float32(0.0), float32(1.5), float32(0.18)
		emR, emG, emB := float32(0), float32(0), float32(0)

		role := livery.NormalizeComponentRole(compName)
		if role == "fuselage" && acLen > 1e-3 {
			xFrac := (cent.X - bbox.Min.X) / acLen
			zFrac := 0.5
			if acH > 1e-3 {
				zFrac = (cent.Z - bbox.Min.Z) / acH
			}
			isDorsalCanopy := !hasDedicatedCanopy && xFrac >= 0.18 && xFrac <= 0.36 &&
				fn.Z > 0.35 && zFrac > 0.52 && math.Abs(cent.Y) < 0.75
			switch {
			case isDorsalCanopy:
				role = "canopy"
			case xFrac > 0.88:
				role = "aft_deck"
			}
		}

		if focusGhostRT && !isFocusedComp(sc, compID) {
			// Ultra-subtle studio ghost glass so Live GPU RT showcases the focused hero part.
			albR, albG, albB, albA = 0.72, 0.76, 0.82, sc.FocusDimAlpha
			met, rough, trans, ior, coat = 0.02, 0.14, 0.94, 1.02, 0.0
			emR, emG, emB = 0, 0, 0
		} else {
			switch {
			case failingComps != nil && failingComps[compID]:
				albR, albG, albB = 0.75, 0.04, 0.04
				met, rough, coat = 0.15, 0.30, 0.10
				emR, emG, emB = 0.45, 0.04, 0.04
			case (panelID & scene.PanelFlagCockpitInterior) != 0:
				albR, albG, albB = 0.04, 0.045, 0.055
				met, rough, coat = 0.08, 0.80, 0.0
			case role == "canopy":
				// Crystal-clear glossy thin-walled Gold-ITO fighter canopy glass (IOR 1.50)
				albR, albG, albB = 0.94, 0.88, 0.72
				met, rough, trans, ior, coat = 0.0, 0.015, 0.88, 1.50, 1.0
			case role == "radome":
				albR, albG, albB = 0.10, 0.11, 0.13
				met, rough, coat = 0.05, 0.36, 0.15
			case role == "aft_deck":
				albR, albG, albB = 0.16, 0.15, 0.15
				met, rough, coat = 0.90, 0.28, 0.10
			case liv != nil:
				p0 := math3d.Vec3{X: float64(p0x), Y: float64(p0y), Z: float64(p0z)}
				p1 := math3d.Vec3{X: float64(p1x), Y: float64(p1y), Z: float64(p1z)}
				p2 := math3d.Vec3{X: float64(p2x), Y: float64(p2y), Z: float64(p2z)}
				albR, albG, albB, met, rough = sampleLiveryTriangle(liv, compName, p0, p1, p2, cent, fn, bbox)
				coat = 0.16
			}
		}

		dst = append(dst, PTTri{
			V0X: p0x, V0Y: p0y, V0Z: p0z, Metallic: met,
			E1X: e1x, E1Y: e1y, E1Z: e1z, Roughness: rough,
			E2X: e2x, E2Y: e2y, E2Z: e2z, Transmission: trans,
			N0X: smoothN[t][0][0], N0Y: smoothN[t][0][1], N0Z: smoothN[t][0][2], IOR: ior,
			N1X: smoothN[t][1][0], N1Y: smoothN[t][1][1], N1Z: smoothN[t][1][2], EmissR: emR,
			N2X: smoothN[t][2][0], N2Y: smoothN[t][2][1], N2Z: smoothN[t][2][2], EmissG: emG,
			AlbR: albR, AlbG: albG, AlbB: albB, AlbA: albA,
			EmissB: emB, CoatWeight: coat, Flags: decalRoleClass(compName),
		})
	}
	return dst
}

func appendMovingPartPTTris(
	dst []PTTri,
	mp scene.MovingPartMesh,
	liv *livery.LiverySpec,
	aircraftBBox math3d.BBox3,
	focusGhost bool,
	focusDimAlpha float32,
) []PTTri {
	m := mp.Mesh
	if m == nil || m.TriangleCount() == 0 {
		return dst
	}
	smoothN := computeAutoSplitSmoothNormals(m, defaultCreaseAngleDeg)
	nTris := m.TriangleCount()
	nVerts := len(m.Positions) / 3

	role := strings.ToLower(strings.TrimSpace(mp.Role))
	rStyle, gStyle, bStyle, alpha, _, _, _, _, _ := movingPartStyle(mp.Role, mp.Color, mp.Deflected)
	albR := srgbToLin32(rStyle / 255.0)
	albG := srgbToLin32(gStyle / 255.0)
	albB := srgbToLin32(bStyle / 255.0)
	met, rough, trans, ior, coat := float32(0.75), float32(0.28), float32(0.0), float32(1.50), float32(0.15)
	emR, emG, emB := float32(0), float32(0), float32(0)

	switch {
	case strings.Contains(role, "clash"):
		albR, albG, albB = 0.78, 0.04, 0.04
		met, rough = 0.15, 0.30
		emR, emG, emB = 0.50, 0.05, 0.05
	case strings.Contains(role, "canopy") || strings.Contains(role, "glass"):
		albR, albG, albB = 0.94, 0.88, 0.72
		met, rough, trans, ior, coat = 0.0, 0.015, 0.88, 1.50, 1.0
	case strings.Contains(role, "cockpit") || strings.Contains(role, "seat") || strings.Contains(role, "interior"):
		albR, albG, albB = 0.04, 0.045, 0.055
		met, rough, coat = 0.15, 0.64, 0.05
	case strings.Contains(role, "nozzle") || strings.Contains(role, "tvc") || strings.Contains(role, "exhaust") || strings.Contains(role, "petal") || strings.Contains(role, "hot"):
		albR, albG, albB = 0.22, 0.15, 0.11
		met, rough, coat = 0.93, 0.26, 0.12
	case strings.Contains(role, "tire") || strings.Contains(role, "wheel"):
		albR, albG, albB = 0.03, 0.035, 0.04
		met, rough, coat = 0.0, 0.80, 0.0
	case strings.Contains(role, "strut") || strings.Contains(role, "oleo") || strings.Contains(role, "gear"):
		albR, albG, albB = 0.62, 0.66, 0.72
		met, rough, coat = 0.90, 0.20, 0.10
	case strings.Contains(role, "fan") || strings.Contains(role, "spinner"):
		albR, albG, albB = 0.45, 0.49, 0.55
		met, rough, coat = 0.94, 0.18, 0.10
	case alpha < 0.95:
		trans = clamp01(1.0 - alpha)
		met, rough, ior = 0.04, 0.04, 1.50
	}

	if focusGhost {
		albR, albG, albB, alpha = 0.72, 0.76, 0.82, focusDimAlpha
		met, rough, trans, ior, coat = 0.02, 0.14, 0.94, 1.02, 0.0
		emR, emG, emB = 0, 0, 0
	}
	useLiv := !focusGhost && liv != nil && mp.Color.A == 0 && isLiveryControlSurfaceRole(mp.Role)

	for t := 0; t < nTris; t++ {
		vi0 := int(m.Indices[t*3])
		vi1 := int(m.Indices[t*3+1])
		vi2 := int(m.Indices[t*3+2])
		if vi0 >= nVerts || vi1 >= nVerts || vi2 >= nVerts {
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
		area2 := cx*cx + cy*cy + cz*cz
		if !(area2 > 1e-14) || math.IsNaN(float64(area2)) || math.IsInf(float64(area2), 0) {
			continue
		}

		r, g, b, mVal, rVal := albR, albG, albB, met, rough
		if useLiv {
			p0 := math3d.Vec3{X: float64(p0x), Y: float64(p0y), Z: float64(p0z)}
			p1 := math3d.Vec3{X: float64(p1x), Y: float64(p1y), Z: float64(p1z)}
			p2 := math3d.Vec3{X: float64(p2x), Y: float64(p2y), Z: float64(p2z)}
			cent := math3d.Vec3{
				X: float64(p0x+p1x+p2x) / 3.0,
				Y: float64(p0y+p1y+p2y) / 3.0,
				Z: float64(p0z+p1z+p2z) / 3.0,
			}
			fn := math3d.Vec3{X: float64(cx), Y: float64(cy), Z: float64(cz)}.Normalized()
			sr, sg, sb, sm, srgh := sampleLiveryTriangle(liv, mp.Role, p0, p1, p2, cent, fn, aircraftBBox)
			r, g, b = sr*0.94, sg*0.94, sb*0.94
			mVal = sm
			rVal = srgh
		}

		partRoleClass := float32(4.0)
		if liv != nil {
			partRoleClass = decalRoleClass(mp.Role)
		}
		dst = append(dst, PTTri{
			V0X: p0x, V0Y: p0y, V0Z: p0z, Metallic: mVal,
			E1X: e1x, E1Y: e1y, E1Z: e1z, Roughness: rVal,
			E2X: e2x, E2Y: e2y, E2Z: e2z, Transmission: trans,
			N0X: smoothN[t][0][0], N0Y: smoothN[t][0][1], N0Z: smoothN[t][0][2], IOR: ior,
			N1X: smoothN[t][1][0], N1Y: smoothN[t][1][1], N1Z: smoothN[t][1][2], EmissR: emR,
			N2X: smoothN[t][2][0], N2Y: smoothN[t][2][1], N2Z: smoothN[t][2][2], EmissG: emG,
			AlbR: r, AlbG: g, AlbB: b, AlbA: alpha,
			EmissB: emB, CoatWeight: coat, Flags: partRoleClass,
		})
	}
	return dst
}

// sampleLiveryTriangle averages livery.SampleLiveryAt across the 3 triangle
// vertices and centroid in linear RGB space so high-contrast livery bands and
// markings blend smoothly without single-triangle sawtooth aliasing.
func sampleLiveryTriangle(
	liv *livery.LiverySpec,
	compName string,
	p0, p1, p2, cent, fn math3d.Vec3,
	bbox math3d.BBox3,
) (r, g, b, met, rough float32) {
	if liv != nil && len(liv.Decals) == 0 {
		mat := livery.ResolveMaterial(liv, compName, cent, fn, bbox)
		r = srgbToLin32(float32(mat.Albedo.R) / 255.0)
		g = srgbToLin32(float32(mat.Albedo.G) / 255.0)
		b = srgbToLin32(float32(mat.Albedo.B) / 255.0)
		met = clamp01(mat.Metallic)
		rough = clamp01(mat.Roughness)
		if rough < 0.08 {
			rough = 0.08
		}
		return r, g, b, met, rough
	}

	coarse := isCoarseTriangle(
		float32(p0.X), float32(p0.Y), float32(p0.Z),
		float32(p1.X), float32(p1.Y), float32(p1.Z),
		float32(p2.X), float32(p2.Y), float32(p2.Z),
	)
	pts := [4]math3d.Vec3{p0, p1, p2, cent}
	for _, pt := range pts {
		sr, sg, sb, mVal, rVal := sampleCrispSurfaceMaterial(liv, compName, pt, fn, bbox, coarse)
		r += srgbToLin32(sr)
		g += srgbToLin32(sg)
		b += srgbToLin32(sb)
		met += clamp01(mVal)
		rough += clamp01(rVal)
	}
	const inv = 0.25
	r *= inv
	g *= inv
	b *= inv
	met *= inv
	rough *= inv
	if rough < 0.08 {
		rough = 0.08
	}
	return r, g, b, met, rough
}
