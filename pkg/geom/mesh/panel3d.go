// Package mesh implements watertight 3D panel meshes, closed surface lofting,
// Mach-plane area distribution slicing, smooth/crease render buffer conversion,
// and broad-phase B-Rep clash detection.
package mesh

import (
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/geom/nurbs"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Edge tags a sharp trailing-edge segment for Kutta wake shedding in 3D panel solvers.
type Edge struct {
	V0, V1     uint32
	FaceUpper  uint32
	FaceLower  uint32
	WakeBisect math3d.Vec3
}

// PanelMesh is a watertight 3D surface mesh (quads/triangles, outward CCW winding) in CAD frame (m).
type PanelMesh struct {
	Vertices    []math3d.Vec3
	Faces       [][4]uint32 // Tri if FaceIsTri[i] (V3 == V2), Quad otherwise
	FaceIsTri   []bool
	Normals     []math3d.Vec3
	Areas       []float64
	TEEdges     []Edge
	ComponentID []uint32
	SurfaceID   []uint32
}

// RenderBuffers provides flat []float32 SoA GPU/swrast upload buffers aligned with pkg/render/scene.
type RenderBuffers struct {
	Positions   []float32 // 3*Nverts (XYZ)
	Normals     []float32 // 3*Nverts (XYZ)
	Indices     []uint32  // 3*Ntris
	PanelID     []uint32  // per-triangle face index
	ComponentID []uint32  // per-triangle component ID
}

// AreaDistribution holds oblique Mach-plane cross-sectional areas A(x, theta) for wave drag.
type AreaDistribution struct {
	Mach       float64
	RollAngles []float64   // theta in [0, 2*pi) (rad)
	XStations  []float64   // axial stations in CAD frame (m)
	Areas      [][]float64 // Areas[rollIdx][xIdx] (m^2)
	MaxArea    float64
	Length     float64
	Volume     float64
}

func (m *PanelMesh) addTri(v0, v1, v2, compID, surfID uint32) {
	p0, p1, p2 := m.Vertices[v0], m.Vertices[v1], m.Vertices[v2]
	c := p1.Sub(p0).Cross(p2.Sub(p0))
	area := 0.5 * c.Norm()
	m.Faces = append(m.Faces, [4]uint32{v0, v1, v2, v2})
	m.FaceIsTri = append(m.FaceIsTri, true)
	m.Normals = append(m.Normals, c.Normalized())
	m.Areas = append(m.Areas, area)
	m.ComponentID = append(m.ComponentID, compID)
	m.SurfaceID = append(m.SurfaceID, surfID)
}

func (m *PanelMesh) addQuad(v0, v1, v2, v3, compID, surfID uint32) {
	p0, p1, p2, p3 := m.Vertices[v0], m.Vertices[v1], m.Vertices[v2], m.Vertices[v3]
	c := p2.Sub(p0).Cross(p3.Sub(p1))
	area := 0.5 * c.Norm()
	m.Faces = append(m.Faces, [4]uint32{v0, v1, v2, v3})
	m.FaceIsTri = append(m.FaceIsTri, false)
	m.Normals = append(m.Normals, c.Normalized())
	m.Areas = append(m.Areas, area)
	m.ComponentID = append(m.ComponentID, compID)
	m.SurfaceID = append(m.SurfaceID, surfID)
}

// ComputeBBox returns the axis-aligned bounding box of all mesh vertices.
func (m *PanelMesh) ComputeBBox() math3d.BBox3 {
	bb := math3d.EmptyBBox3()
	if m == nil {
		return bb
	}
	for _, v := range m.Vertices {
		bb.Expand(v)
	}
	return bb
}

// IsWatertight returns true iff every undirected edge is shared by exactly 2 faces
// with opposite directed half-edge orientations (2-manifold, zero boundary edges).
func (m *PanelMesh) IsWatertight() bool {
	if m == nil || len(m.Faces) == 0 {
		return false
	}
	type dirEdge struct{ a, b uint32 }
	type undirEdge struct{ a, b uint32 }
	dirCount := make(map[dirEdge]int, len(m.Faces)*4)
	undirCount := make(map[undirEdge]int, len(m.Faces)*2)

	addE := func(u, v uint32) {
		dirCount[dirEdge{u, v}]++
		if u < v {
			undirCount[undirEdge{u, v}]++
		} else {
			undirCount[undirEdge{v, u}]++
		}
	}

	for i, f := range m.Faces {
		if m.FaceIsTri[i] {
			addE(f[0], f[1])
			addE(f[1], f[2])
			addE(f[2], f[0])
		} else {
			addE(f[0], f[1])
			addE(f[1], f[2])
			addE(f[2], f[3])
			addE(f[3], f[0])
		}
	}

	for e, cnt := range undirCount {
		if cnt != 2 {
			return false
		}
		if dirCount[dirEdge{e.a, e.b}] != 1 || dirCount[dirEdge{e.b, e.a}] != 1 {
			return false
		}
	}
	return true
}

// EulerCharacteristic computes V - E + F over the active vertices, undirected edges, and faces.
// Every closed genus-0 shell MUST return 2.
func (m *PanelMesh) EulerCharacteristic() int {
	if m == nil {
		return 0
	}
	usedV := make(map[uint32]struct{}, len(m.Vertices))
	type undirEdge struct{ a, b uint32 }
	edges := make(map[undirEdge]struct{}, len(m.Faces)*2)

	addE := func(u, v uint32) {
		usedV[u] = struct{}{}
		usedV[v] = struct{}{}
		if u < v {
			edges[undirEdge{u, v}] = struct{}{}
		} else {
			edges[undirEdge{v, u}] = struct{}{}
		}
	}

	for i, f := range m.Faces {
		if m.FaceIsTri[i] {
			addE(f[0], f[1])
			addE(f[1], f[2])
			addE(f[2], f[0])
		} else {
			addE(f[0], f[1])
			addE(f[1], f[2])
			addE(f[2], f[3])
			addE(f[3], f[0])
		}
	}
	return len(usedV) - len(edges) + len(m.Faces)
}

// WetArea returns the total surface area of the mesh (m^2).
func (m *PanelMesh) WetArea() float64 {
	if m == nil {
		return 0
	}
	var sum float64
	for _, a := range m.Areas {
		sum += a
	}
	return sum
}

// Volume returns the signed enclosed volume of the mesh (m^3) via the 3D Divergence Theorem.
func (m *PanelMesh) Volume() float64 {
	if m == nil {
		return 0
	}
	var vol6 float64
	for i, f := range m.Faces {
		v0, v1, v2 := m.Vertices[f[0]], m.Vertices[f[1]], m.Vertices[f[2]]
		vol6 += v0.Dot(v1.Cross(v2))
		if !m.FaceIsTri[i] {
			v3 := m.Vertices[f[3]]
			vol6 += v0.Dot(v2.Cross(v3))
		}
	}
	return vol6 / 6.0
}

// ToRenderBuffers converts PanelMesh into flat []float32 SoA buffers for pkg/render
// using crease-angle vertex normal splitting (creaseAngle = 42 deg): vertices shared
// by smooth adjacent faces (<= 42 deg) receive area-weighted smooth normals, while
// sharp creases (> 42 deg) split cleanly with crisp normals.
func (m *PanelMesh) ToRenderBuffers() *RenderBuffers {
	if m == nil {
		return &RenderBuffers{}
	}
	nv := len(m.Vertices)
	nf := len(m.Faces)
	if nv == 0 || nf == 0 {
		return &RenderBuffers{}
	}

	const creaseAngleDeg = 42.0
	cosCrease := math.Cos(creaseAngleDeg * math.Pi / 180.0)

	vertFaces := make([][]int, nv)
	for fi, f := range m.Faces {
		vertFaces[f[0]] = append(vertFaces[f[0]], fi)
		vertFaces[f[1]] = append(vertFaces[f[1]], fi)
		vertFaces[f[2]] = append(vertFaces[f[2]], fi)
		if !m.FaceIsTri[fi] {
			vertFaces[f[3]] = append(vertFaces[f[3]], fi)
		}
	}

	type emittedVert struct {
		outIdx uint32
		normal math3d.Vec3
	}
	emitted := make([][]emittedVert, nv)
	pos := make([]float32, 0, nv*3)
	nrm := make([]float32, 0, nv*3)

	emitCorner := func(v uint32, fi int) uint32 {
		fn := m.Normals[fi]
		var acc math3d.Vec3
		for _, nb := range vertFaces[v] {
			nbN := m.Normals[nb]
			if fn.Dot(nbN) >= cosCrease {
				w := m.Areas[nb]
				if w > 1e-12 {
					acc = acc.Add(nbN.Scale(w))
				}
			}
		}
		sn := acc.Normalized()
		if sn.NormSq() == 0 {
			sn = fn
		}
		for _, ev := range emitted[v] {
			if ev.normal.Dot(sn) > 0.9999 {
				return ev.outIdx
			}
		}
		outIdx := uint32(len(pos) / 3)
		p := m.Vertices[v]
		pos = append(pos, float32(p.X), float32(p.Y), float32(p.Z))
		nrm = append(nrm, float32(sn.X), float32(sn.Y), float32(sn.Z))
		emitted[v] = append(emitted[v], emittedVert{outIdx: outIdx, normal: sn})
		return outIdx
	}

	indices := make([]uint32, 0, nf*6)
	panelID := make([]uint32, 0, nf*2)
	compID := make([]uint32, 0, nf*2)

	for fi, f := range m.Faces {
		o0 := emitCorner(f[0], fi)
		o1 := emitCorner(f[1], fi)
		o2 := emitCorner(f[2], fi)
		indices = append(indices, o0, o1, o2)
		panelID = append(panelID, uint32(fi))
		compID = append(compID, m.ComponentID[fi])
		if !m.FaceIsTri[fi] {
			o3 := emitCorner(f[3], fi)
			indices = append(indices, o0, o2, o3)
			panelID = append(panelID, uint32(fi))
			compID = append(compID, m.ComponentID[fi])
		}
	}

	return &RenderBuffers{
		Positions:   pos,
		Normals:     nrm,
		Indices:     indices,
		PanelID:     panelID,
		ComponentID: compID,
	}
}

// projectRing2D projects a 3D closed point ring onto its 2D Newell best-fit
// plane with the ring centroid at (0, 0) and guaranteed CCW winding (area2 > 0).
func projectRing2D(pts []math3d.Vec3) ([]math3d.Vec2, float64, bool) {
	n := len(pts)
	if n < 3 {
		return nil, 0, false
	}
	var c math3d.Vec3
	for _, p := range pts {
		c = c.Add(p)
	}
	c = c.Scale(1.0 / float64(n))

	var nrm math3d.Vec3
	for i := 0; i < n; i++ {
		p := pts[i].Sub(c)
		q := pts[(i+1)%n].Sub(c)
		nrm.X += (p.Y - q.Y) * (p.Z + q.Z)
		nrm.Y += (p.Z - q.Z) * (p.X + q.X)
		nrm.Z += (p.X - q.X) * (p.Y + q.Y)
	}
	unitN := nrm.Normalized()
	if unitN.NormSq() == 0 {
		return nil, 0, false
	}

	ref := math3d.Vec3{X: 1, Y: 0, Z: 0}
	if math.Abs(unitN.X) > 0.9 {
		ref = math3d.Vec3{X: 0, Y: 1, Z: 0}
	}
	uAxis := unitN.Cross(ref).Normalized()
	vAxis := unitN.Cross(uAxis)

	pts2D := make([]math3d.Vec2, n)
	for i, p := range pts {
		d := p.Sub(c)
		pts2D[i] = math3d.Vec2{X: d.Dot(uAxis), Y: d.Dot(vAxis)}
	}
	var area2 float64
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		area2 += pts2D[i].X*pts2D[j].Y - pts2D[j].X*pts2D[i].Y
	}
	if math.Abs(area2) <= 1e-18 {
		return nil, 0, false
	}
	if area2 < 0 {
		for i := range pts2D {
			pts2D[i].Y = -pts2D[i].Y
		}
		area2 = -area2
	}
	return pts2D, area2, true
}

// isRingStrictlyStarShaped2D reports whether the origin (ring centroid) lies
// strictly inside the kernel of CCW 2D polygon pts2D, meaning a centroid pole
// fan produces zero self-intersections and zero inverted triangles.
func isRingStrictlyStarShaped2D(pts2D []math3d.Vec2, area2 float64) bool {
	n := len(pts2D)
	if n < 3 || area2 <= 0 {
		return false
	}
	eps := 1e-9 * area2 / float64(n)
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		cross := pts2D[i].X*pts2D[j].Y - pts2D[i].Y*pts2D[j].X
		if cross <= eps {
			return false
		}
	}
	return true
}

func orient2D(a, b, c math3d.Vec2) float64 {
	return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X)
}

func pointInTri2D(p, a, b, c math3d.Vec2, eps float64) bool {
	return orient2D(a, b, p) >= -eps && orient2D(b, c, p) >= -eps && orient2D(c, a, p) >= -eps
}

// triangulateRingEarClip2D triangulates a simple CCW 2D polygon into n-2
// triangles using quality-maximizing ear-clipping with only the original
// boundary vertices. Returned triples follow the polygon's forward boundary
// index direction (0 -> 1 -> ... -> n-1).
func triangulateRingEarClip2D(pts2D []math3d.Vec2, area2 float64) [][3]int {
	n := len(pts2D)
	if n < 3 {
		return nil
	}
	rem := make([]int, n)
	for i := 0; i < n; i++ {
		rem[i] = i
	}
	tris := make([][3]int, 0, n-2)
	eps := 1e-12 * area2

	findBestEar := func(tol float64, requireInteriorFree bool) int {
		k := len(rem)
		bestIdx := -1
		bestQuality := -1.0
		for i := 0; i < k; i++ {
			ip := rem[(i-1+k)%k]
			ic := rem[i]
			in := rem[(i+1)%k]
			a, b, c := pts2D[ip], pts2D[ic], pts2D[in]
			triArea2 := orient2D(a, b, c)
			if triArea2 <= tol {
				continue
			}
			if requireInteriorFree {
				blocked := false
				for j := 0; j < k; j++ {
					m := rem[j]
					if m == ip || m == ic || m == in {
						continue
					}
					p := pts2D[m]
					if p.Sub(a).NormSq() <= 1e-24 || p.Sub(b).NormSq() <= 1e-24 || p.Sub(c).NormSq() <= 1e-24 {
						continue
					}
					if pointInTri2D(p, a, b, c, tol) {
						blocked = true
						break
					}
				}
				if blocked {
					continue
				}
			}
			perimSq := b.Sub(a).NormSq() + c.Sub(b).NormSq() + a.Sub(c).NormSq()
			q := triArea2
			if perimSq > 0 {
				q = triArea2 / perimSq
			}
			if q > bestQuality {
				bestQuality = q
				bestIdx = i
			}
		}
		return bestIdx
	}

	for len(rem) > 3 {
		ear := findBestEar(eps, true)
		if ear < 0 {
			ear = findBestEar(0, true)
		}
		if ear < 0 {
			ear = findBestEar(-math.MaxFloat64, false)
		}
		if ear < 0 {
			ear = 0
		}
		k := len(rem)
		ip := rem[(ear-1+k)%k]
		ic := rem[ear]
		in := rem[(ear+1)%k]
		tris = append(tris, [3]int{ip, ic, in})
		rem = append(rem[:ear], rem[ear+1:]...)
	}
	tris = append(tris, [3]int{rem[0], rem[1], rem[2]})
	return tris
}

// BuildClosedLoftMesh constructs a guaranteed watertight, outward-CCW genus-0 PanelMesh
// (EulerCharacteristic == 2) from ordered closed point rings (each ring of length nLoop,
// NOT repeating the first vertex at the end). Strictly star-shaped end-cap rings use a
// centroid pole fan; non-star-shaped/concave rings (e.g. cambered/reflex airfoils) use
// exact 2D Newell-plane ear-clipping triangulation on the ring boundary vertices.
func BuildClosedLoftMesh(rings [][]math3d.Vec3, compID, surfID uint32) *PanelMesh {
	nRings := len(rings)
	if nRings < 2 || len(rings[0]) < 3 {
		return &PanelMesh{}
	}
	nLoop := len(rings[0])
	for _, r := range rings {
		if len(r) != nLoop {
			return &PanelMesh{}
		}
	}
	vCap := nRings*nLoop + 2
	fCap := (nRings-1)*nLoop + 2*nLoop
	m := &PanelMesh{
		Vertices:    make([]math3d.Vec3, 0, vCap),
		Faces:       make([][4]uint32, 0, fCap),
		FaceIsTri:   make([]bool, 0, fCap),
		Normals:     make([]math3d.Vec3, 0, fCap),
		Areas:       make([]float64, 0, fCap),
		ComponentID: make([]uint32, 0, fCap),
		SurfaceID:   make([]uint32, 0, fCap),
	}

	ringBase := make([]uint32, nRings)
	for r := 0; r < nRings; r++ {
		ringBase[r] = uint32(len(m.Vertices))
		m.Vertices = append(m.Vertices, rings[r]...)
	}

	capCenter := func(pts []math3d.Vec3) math3d.Vec3 {
		var c math3d.Vec3
		for _, p := range pts {
			c = c.Add(p)
		}
		return c.Scale(1.0 / float64(len(pts)))
	}

	start2D, startArea2, startOK := projectRing2D(rings[0])
	startStar := !startOK || isRingStrictlyStarShaped2D(start2D, startArea2)
	end2D, endArea2, endOK := projectRing2D(rings[nRings-1])
	endStar := !endOK || isRingStrictlyStarShaped2D(end2D, endArea2)

	var vStartCap, vEndCap uint32
	if startStar {
		vStartCap = uint32(len(m.Vertices))
		m.Vertices = append(m.Vertices, capCenter(rings[0]))
	}
	if endStar {
		vEndCap = uint32(len(m.Vertices))
		m.Vertices = append(m.Vertices, capCenter(rings[nRings-1]))
	}

	for r := 0; r < nRings-1; r++ {
		b0, b1 := ringBase[r], ringBase[r+1]
		for j := 0; j < nLoop; j++ {
			jn := (j + 1) % nLoop
			m.addQuad(b0+uint32(j), b0+uint32(jn), b1+uint32(jn), b1+uint32(j), compID, surfID)
		}
	}

	if startStar {
		for j := 0; j < nLoop; j++ {
			jn := (j + 1) % nLoop
			m.addTri(vStartCap, ringBase[0]+uint32(jn), ringBase[0]+uint32(j), compID, surfID)
		}
	} else {
		for _, t := range triangulateRingEarClip2D(start2D, startArea2) {
			m.addTri(ringBase[0]+uint32(t[2]), ringBase[0]+uint32(t[1]), ringBase[0]+uint32(t[0]), compID, surfID)
		}
	}

	lastBase := ringBase[nRings-1]
	if endStar {
		for j := 0; j < nLoop; j++ {
			jn := (j + 1) % nLoop
			m.addTri(vEndCap, lastBase+uint32(j), lastBase+uint32(jn), compID, surfID)
		}
	} else {
		for _, t := range triangulateRingEarClip2D(end2D, endArea2) {
			m.addTri(lastBase+uint32(t[0]), lastBase+uint32(t[1]), lastBase+uint32(t[2]), compID, surfID)
		}
	}

	if m.Volume() < 0 {
		for i := range m.Faces {
			f := m.Faces[i]
			if m.FaceIsTri[i] {
				m.Faces[i] = [4]uint32{f[0], f[2], f[1], f[1]}
			} else {
				m.Faces[i] = [4]uint32{f[0], f[3], f[2], f[1]}
			}
			m.Normals[i] = m.Normals[i].Neg()
		}
	}
	return m
}

// TagTrailingEdges appends Kutta trailing-edge tags along index 0 of each station ring.
func TagTrailingEdges(m *PanelMesh, nRings, nLoop int, bluntTE, reverseEdge bool) {
	if m == nil || nRings < 2 || nLoop < 3 {
		return
	}
	lowerOff := nLoop - 1
	if bluntTE {
		lowerOff = nLoop - 2
	}
	for r := 0; r < nRings-1; r++ {
		v0 := uint32(r * nLoop)
		v1 := uint32((r + 1) * nLoop)
		if reverseEdge {
			v0, v1 = v1, v0
		}
		faceUpper := uint32(r * nLoop)
		faceLower := uint32(r*nLoop + lowerOff)
		m.TEEdges = append(m.TEEdges, Edge{
			V0:         v0,
			V1:         v1,
			FaceUpper:  faceUpper,
			FaceLower:  faceLower,
			WakeBisect: math3d.Vec3{X: 1, Y: 0, Z: 0},
		})
	}
}

// BuildMirroredLoftMeshes constructs watertight 3D lofted shells from station rings
// (automatically stripping duplicate closing points and tagging trailing edges).
// When symmetric is true, a second shell mirrored across Y=0 is returned with
// guaranteed outward CCW winding.
func BuildMirroredLoftMeshes(stationRings [][]math3d.Vec3, symmetric bool, compID, surfID uint32) []*PanelMesh {
	if len(stationRings) < 2 {
		return nil
	}
	rings := make([][]math3d.Vec3, len(stationRings))
	bluntTE := false
	for i, raw := range stationRings {
		n := len(raw)
		if n < 3 {
			return nil
		}
		if n > 3 && raw[0].Dist(raw[n-1]) < 1e-9 {
			n--
		} else if i == 0 && n > 3 {
			bluntTE = true
		}
		rings[i] = raw[:n]
	}

	right := BuildClosedLoftMesh(rings, compID, surfID)
	TagTrailingEdges(right, len(rings), len(rings[0]), bluntTE, false)
	if !symmetric {
		return []*PanelMesh{right}
	}

	mirRings := make([][]math3d.Vec3, len(rings))
	for i, ring := range rings {
		mir := make([]math3d.Vec3, len(ring))
		for j, p := range ring {
			mir[j] = math3d.Vec3{X: p.X, Y: -p.Y, Z: p.Z}
		}
		mirRings[i] = mir
	}
	left := BuildClosedLoftMesh(mirRings, compID, surfID)
	TagTrailingEdges(left, len(mirRings), len(mirRings[0]), bluntTE, true)
	return []*PanelMesh{right, left}
}

// BuildSphereMesh creates a watertight UV-sphere of radius R centered at origin (V-E+F == 2).
func BuildSphereMesh(radius float64, nLat, nLon int) *PanelMesh {
	if nLat < 4 {
		nLat = 16
	}
	if nLon < 6 {
		nLon = 32
	}
	// Precompute azimuth sin/cos once instead of nLat*nLon times and pack rings in one slab.
	var trigStack [128]float64
	var cosTh, sinTh []float64
	if 2*nLon <= len(trigStack) {
		cosTh = trigStack[:nLon]
		sinTh = trigStack[nLon : 2*nLon]
	} else {
		trig := make([]float64, 2*nLon)
		cosTh = trig[:nLon]
		sinTh = trig[nLon:]
	}
	dTh := 2.0 * math.Pi / float64(nLon)
	for j := 0; j < nLon; j++ {
		st, ct := math.Sincos(dTh * float64(j))
		cosTh[j] = ct
		sinTh[j] = st
	}

	nRings := nLat - 1
	slab := make([]math3d.Vec3, nRings*nLon)
	rings := make([][]math3d.Vec3, nRings)
	dPhi := math.Pi / float64(nLat)
	for i := 1; i < nLat; i++ {
		sp, cp := math.Sincos(dPhi * float64(i))
		x := radius * cp
		rRing := radius * sp
		ring := slab[(i-1)*nLon : i*nLon : i*nLon]
		for j := 0; j < nLon; j++ {
			ring[j] = math3d.Vec3{X: x, Y: rRing * cosTh[j], Z: rRing * sinTh[j]}
		}
		rings[i-1] = ring
	}
	m := BuildClosedLoftMesh(rings, 0, 0)
	nv := len(m.Vertices)
	m.Vertices[nv-2] = math3d.Vec3{X: radius, Y: 0, Z: 0}
	m.Vertices[nv-1] = math3d.Vec3{X: -radius, Y: 0, Z: 0}
	return m
}

// SearsHaackMesh generates an exact analytical Sears-Haack minimum-wave-drag body of
// length L and max radius rMax along +X in [0, L]: r(x) = rMax * [4*(x/L)*(1 - x/L)]^(3/4).
func SearsHaackMesh(length, rMax float64, nAxial, nCirc int) *PanelMesh {
	if nAxial < 10 {
		nAxial = 40
	}
	if nCirc < 12 {
		nCirc = 36
	}
	var trigStack [128]float64
	var cosTh, sinTh []float64
	if 2*nCirc <= len(trigStack) {
		cosTh = trigStack[:nCirc]
		sinTh = trigStack[nCirc : 2*nCirc]
	} else {
		trig := make([]float64, 2*nCirc)
		cosTh = trig[:nCirc]
		sinTh = trig[nCirc:]
	}
	dTh := 2.0 * math.Pi / float64(nCirc)
	for j := 0; j < nCirc; j++ {
		st, ct := math.Sincos(dTh * float64(j))
		cosTh[j] = ct
		sinTh[j] = st
	}

	nRings := nAxial - 1
	slab := make([]math3d.Vec3, nRings*nCirc)
	rings := make([][]math3d.Vec3, nRings)
	dPhi := math.Pi / float64(nAxial)
	for i := 1; i < nAxial; i++ {
		xi := 0.5 * (1.0 - math.Cos(dPhi*float64(i)))
		x := xi * length
		r := rMax * math.Pow(4.0*xi*(1.0-xi), 0.75)
		ring := slab[(i-1)*nCirc : i*nCirc : i*nCirc]
		for j := 0; j < nCirc; j++ {
			ring[j] = math3d.Vec3{X: x, Y: r * cosTh[j], Z: r * sinTh[j]}
		}
		rings[i-1] = ring
	}
	m := BuildClosedLoftMesh(rings, 0, 0)
	nv := len(m.Vertices)
	m.Vertices[nv-2] = math3d.Vec3{X: 0, Y: 0, Z: 0}
	m.Vertices[nv-1] = math3d.Vec3{X: length, Y: 0, Z: 0}
	return m
}

// ComputeAreaDistribution slices a watertight PanelMesh with oblique Mach cutting planes
// (x - x0) - beta*(y*cos(theta) + z*sin(theta)) = 0, where beta = sqrt(max(M^2 - 1, 0)),
// and computes projected cross-sectional area A(x0, theta) in the Y-Z plane via Green's theorem.
func ComputeAreaDistribution(m *PanelMesh, mach float64, rollAngles, xStations []float64) AreaDistribution {
	beta := 0.0
	if mach > 1.0 {
		beta = math.Sqrt(mach*mach - 1.0)
	}
	if len(rollAngles) == 0 {
		rollAngles = []float64{0}
	}
	type tri struct{ a, b, c math3d.Vec3 }
	tris := make([]tri, 0, len(m.Faces)*2)
	xMin, xMax := math.Inf(1), math.Inf(-1)
	for i, f := range m.Faces {
		v0, v1, v2 := m.Vertices[f[0]], m.Vertices[f[1]], m.Vertices[f[2]]
		tris = append(tris, tri{v0, v1, v2})
		if !m.FaceIsTri[i] {
			v3 := m.Vertices[f[3]]
			tris = append(tris, tri{v0, v2, v3})
		}
	}
	for _, v := range m.Vertices {
		if v.X < xMin {
			xMin = v.X
		}
		if v.X > xMax {
			xMax = v.X
		}
	}
	if len(xStations) == 0 {
		const nDefault = 51
		xStations = make([]float64, nDefault)
		for i := 0; i < nDefault; i++ {
			xStations[i] = xMin + (xMax-xMin)*float64(i)/float64(nDefault-1)
		}
	}

	areas := make([][]float64, len(rollAngles))
	var maxArea float64

	for ri, theta := range rollAngles {
		ct, st := math.Cos(theta), math.Sin(theta)
		nPlane := math3d.Vec3{X: 1.0, Y: -beta * ct, Z: -beta * st}
		row := make([]float64, len(xStations))

		for xi, x0 := range xStations {
			var area2 float64
			for _, t := range tris {
				d0 := nPlane.Dot(t.a) - x0
				d1 := nPlane.Dot(t.b) - x0
				d2 := nPlane.Dot(t.c) - x0

				var seg [2]math3d.Vec3
				count := 0
				checkEdge := func(pa, pb math3d.Vec3, da, db float64) {
					if (da < 0 && db >= 0) || (da >= 0 && db < 0) {
						alpha := da / (da - db)
						if count < 2 {
							seg[count] = pa.Lerp(pb, alpha)
							count++
						}
					}
				}
				checkEdge(t.a, t.b, d0, d1)
				checkEdge(t.b, t.c, d1, d2)
				checkEdge(t.c, t.a, d2, d0)
				if count == 2 {
					nTri := t.b.Sub(t.a).Cross(t.c.Sub(t.a))
					tanDir := nPlane.Cross(nTri)
					p0, p1 := seg[0], seg[1]
					if p1.Sub(p0).Dot(tanDir) < 0 {
						p0, p1 = p1, p0
					}
					area2 += p0.Y*p1.Z - p1.Y*p0.Z
				}
			}
			a := 0.5 * math.Abs(area2)
			row[xi] = a
			if a > maxArea {
				maxArea = a
			}
		}
		areas[ri] = row
	}

	var vol float64
	for xi := 0; xi < len(xStations)-1; xi++ {
		var a0, a1 float64
		for ri := range rollAngles {
			a0 += areas[ri][xi]
			a1 += areas[ri][xi+1]
		}
		a0 /= float64(len(rollAngles))
		a1 /= float64(len(rollAngles))
		vol += 0.5 * (a0 + a1) * (xStations[xi+1] - xStations[xi])
	}

	return AreaDistribution{
		Mach:       mach,
		RollAngles: append([]float64(nil), rollAngles...),
		XStations:  append([]float64(nil), xStations...),
		Areas:      areas,
		MaxArea:    maxArea,
		Length:     xMax - xMin,
		Volume:     vol,
	}
}

// DetectClashes performs deterministic AABB broad-phase interference checking
// across all BRepSolids.
func DetectClashes(solids []nurbs.BRepSolid) []nurbs.ClashResult {
	var results []nurbs.ClashResult
	for i := 0; i < len(solids); i++ {
		for j := i + 1; j < len(solids); j++ {
			a, b := solids[i], solids[j]
			if a.BBox.IsEmpty() || b.BBox.IsEmpty() {
				continue
			}
			if a.BBox.Intersects(b.BBox) {
				ox := math.Min(a.BBox.Max.X, b.BBox.Max.X) - math.Max(a.BBox.Min.X, b.BBox.Min.X)
				oy := math.Min(a.BBox.Max.Y, b.BBox.Max.Y) - math.Max(a.BBox.Min.Y, b.BBox.Min.Y)
				oz := math.Min(a.BBox.Max.Z, b.BBox.Max.Z) - math.Max(a.BBox.Min.Z, b.BBox.Min.Z)
				pen := math.Min(ox, math.Min(oy, oz))
				if pen > 1e-6 {
					loc := math3d.Vec3{
						X: 0.5 * (math.Max(a.BBox.Min.X, b.BBox.Min.X) + math.Min(a.BBox.Max.X, b.BBox.Max.X)),
						Y: 0.5 * (math.Max(a.BBox.Min.Y, b.BBox.Min.Y) + math.Min(a.BBox.Max.Y, b.BBox.Max.Y)),
						Z: 0.5 * (math.Max(a.BBox.Min.Z, b.BBox.Min.Z) + math.Min(a.BBox.Max.Z, b.BBox.Max.Z)),
					}
					results = append(results, nurbs.ClashResult{
						PartA:        a.PartNumber,
						PartB:        b.PartNumber,
						PenetrationM: pen,
						LocationCAD:  loc,
					})
				}
			}
		}
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].PartA != results[j].PartA {
			return results[i].PartA < results[j].PartA
		}
		return results[i].PartB < results[j].PartB
	})
	return results
}
