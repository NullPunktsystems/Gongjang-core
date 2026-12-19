// Package hlr implements exact orthographic and isometric projection,
// hidden-line removal (HLR) via 2D/3D ray-cast occlusion testing, and
// planar section-cut slicing for aerospace B-Rep and structural solids.
package hlr

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// ViewType enumerates standard aerospace orthographic and pictorial views.
type ViewType string

const (
	ViewTop   ViewType = "TOP"
	ViewSide  ViewType = "SIDE"
	ViewFront ViewType = "FRONT"
	ViewIso   ViewType = "ISO"
)

// Camera defines an orthonormal orthographic projection basis in CAD frame (+X aft, +Y right, +Z up).
type Camera struct {
	Type    ViewType
	U, V, N math3d.Vec3 // U = screen right, V = screen up, N = toward viewer
}

// StandardCamera returns the canonical aerospace projection camera for a ViewType.
func StandardCamera(vt ViewType) Camera {
	switch vt {
	case ViewTop:
		// Nose left (+X right), port up (-Y up), looking down from +Z.
		return Camera{Type: ViewTop, U: math3d.Vec3{X: 1, Y: 0, Z: 0}, V: math3d.Vec3{X: 0, Y: -1, Z: 0}, N: math3d.Vec3{X: 0, Y: 0, Z: 1}}
	case ViewSide:
		// Port elevation: nose left (+X right), +Z up, looking from -Y.
		return Camera{Type: ViewSide, U: math3d.Vec3{X: 1, Y: 0, Z: 0}, V: math3d.Vec3{X: 0, Y: 0, Z: 1}, N: math3d.Vec3{X: 0, Y: -1, Z: 0}}
	case ViewFront:
		// Nose view: port left (-Y right? no, looking from -X toward +X: right wing is on viewer's left -> -Y right).
		return Camera{Type: ViewFront, U: math3d.Vec3{X: 0, Y: -1, Z: 0}, V: math3d.Vec3{X: 0, Y: 0, Z: 1}, N: math3d.Vec3{X: -1, Y: 0, Z: 0}}
	default: // ViewIso
		n := math3d.Vec3{X: -1, Y: -1, Z: 0.75}.Normalized()
		u := math3d.Vec3{X: 1, Y: -1, Z: 0}.Normalized()
		v := n.Cross(u).Normalized()
		return Camera{Type: ViewIso, U: u, V: v, N: n}
	}
}

// Project maps a 3D CAD point (meters) to 2D view coordinates (meters) and depth along N.
func (c Camera) Project(p math3d.Vec3) (math3d.Vec2, float64) {
	return math3d.Vec2{X: p.Dot(c.U), Y: p.Dot(c.V)}, p.Dot(c.N)
}

// Edge3D is a 3D feature or silhouette edge tagged with its drawing layer.
type Edge3D struct {
	A, B  math3d.Vec3
	Layer standards.LayerID
}

// Tri3D is an occluding surface triangle used for exact HLR ray-visibility testing.
type Tri3D struct {
	A, B, C math3d.Vec3
}

// Scene3D holds 3D feature edges and occluding faces for HLR projection.
type Scene3D struct {
	Edges []Edge3D
	Tris  []Tri3D
}

// ProjectedSegment is a classified visible or hidden 2D segment in view meters.
type ProjectedSegment struct {
	A, B   math3d.Vec2
	Layer  standards.LayerID
	Hidden bool
}

// precompTri caches per-view Möller-Trumbore constants and 2D screen-space AABB
// so orthographic HLR queries reject non-overlapping triangles in O(1) via a 2D grid.
type precompTri struct {
	a, e1, e2, h math3d.Vec3
	f            float64
	minU, maxU   float64
	minV, maxV   float64
	maxDepth     float64
}

type hlrOccGrid struct {
	tris       []precompTri
	nx, ny     int
	minU, minV float64
	invDU      float64
	invDV      float64
	cellOff    []int32
	cellIdx    []int32
	viewDir    math3d.Vec3
}

func buildHLROccGrid(raw []Tri3D, cam Camera) *hlrOccGrid {
	const eps = 1e-6
	g := &hlrOccGrid{
		tris:    make([]precompTri, 0, len(raw)),
		viewDir: cam.N,
	}
	gMinU, gMinV := math.Inf(1), math.Inf(1)
	gMaxU, gMaxV := math.Inf(-1), math.Inf(-1)

	for _, tr := range raw {
		e1 := tr.B.Sub(tr.A)
		e2 := tr.C.Sub(tr.A)
		h := cam.N.Cross(e2)
		a := e1.Dot(h)
		if math.Abs(a) < 1e-10 || math.IsNaN(a) || math.IsInf(a, 0) {
			continue
		}
		au, av, ad := tr.A.Dot(cam.U), tr.A.Dot(cam.V), tr.A.Dot(cam.N)
		bu, bv, bd := tr.B.Dot(cam.U), tr.B.Dot(cam.V), tr.B.Dot(cam.N)
		cu, cv, cd := tr.C.Dot(cam.U), tr.C.Dot(cam.V), tr.C.Dot(cam.N)
		minU := math.Min(au, math.Min(bu, cu))
		maxU := math.Max(au, math.Max(bu, cu))
		minV := math.Min(av, math.Min(bv, cv))
		maxV := math.Max(av, math.Max(bv, cv))
		maxD := math.Max(ad, math.Max(bd, cd))
		if math.IsNaN(minU) || math.IsNaN(maxU) || math.IsNaN(minV) || math.IsNaN(maxV) || math.IsNaN(maxD) {
			continue
		}
		// Conservative AABB pad matching the 1e-6 barycentric tolerance in Möller-Trumbore.
		padU := 1e-5*(maxU-minU) + 1e-5
		padV := 1e-5*(maxV-minV) + 1e-5
		minU -= padU
		maxU += padU
		minV -= padV
		maxV += padV

		g.tris = append(g.tris, precompTri{
			a: tr.A, e1: e1, e2: e2, h: h, f: 1.0 / a,
			minU: minU, maxU: maxU, minV: minV, maxV: maxV, maxDepth: maxD,
		})
		if minU < gMinU {
			gMinU = minU
		}
		if maxU > gMaxU {
			gMaxU = maxU
		}
		if minV < gMinV {
			gMinV = minV
		}
		if maxV > gMaxV {
			gMaxV = maxV
		}
	}
	if len(g.tris) < 16 {
		return g
	}
	spanU := gMaxU - gMinU
	spanV := gMaxV - gMinV
	if spanU <= eps || spanV <= eps || math.IsInf(spanU, 0) || math.IsInf(spanV, 0) {
		return g
	}
	res := int(math.Sqrt(float64(len(g.tris))))
	if res < 8 {
		res = 8
	} else if res > 48 {
		res = 48
	}
	g.nx = res
	g.ny = res
	g.minU = gMinU
	g.minV = gMinV
	g.invDU = float64(res) / spanU
	g.invDV = float64(res) / spanV

	nCells := res * res
	counts := make([]int32, nCells)
	clampCell := func(v, n int) int {
		if v < 0 {
			return 0
		}
		if v >= n {
			return n - 1
		}
		return v
	}
	totalRefs := 0
	for i := range g.tris {
		t := &g.tris[i]
		x0 := clampCell(int((t.minU-gMinU)*g.invDU), res)
		x1 := clampCell(int((t.maxU-gMinU)*g.invDU), res)
		y0 := clampCell(int((t.minV-gMinV)*g.invDV), res)
		y1 := clampCell(int((t.maxV-gMinV)*g.invDV), res)
		for cy := y0; cy <= y1; cy++ {
			row := cy * res
			for cx := x0; cx <= x1; cx++ {
				counts[row+cx]++
				totalRefs++
			}
		}
	}
	g.cellOff = make([]int32, nCells+1)
	for i := 0; i < nCells; i++ {
		g.cellOff[i+1] = g.cellOff[i] + counts[i]
	}
	g.cellIdx = make([]int32, totalRefs)
	cursor := make([]int32, nCells)
	copy(cursor, g.cellOff[:nCells])
	for i := range g.tris {
		t := &g.tris[i]
		x0 := clampCell(int((t.minU-gMinU)*g.invDU), res)
		x1 := clampCell(int((t.maxU-gMinU)*g.invDU), res)
		y0 := clampCell(int((t.minV-gMinV)*g.invDV), res)
		y1 := clampCell(int((t.maxV-gMinV)*g.invDV), res)
		ti := int32(i)
		for cy := y0; cy <= y1; cy++ {
			row := cy * res
			for cx := x0; cx <= x1; cx++ {
				c := row + cx
				g.cellIdx[cursor[c]] = ti
				cursor[c]++
			}
		}
	}
	return g
}

func (g *hlrOccGrid) isOccluded(p math3d.Vec3, pu, pv, pDepth float64) bool {
	const eps = 1e-6
	if len(g.tris) == 0 {
		return false
	}
	if g.nx == 0 {
		for i := range g.tris {
			if g.hitTri(&g.tris[i], p, pu, pv, pDepth) {
				return true
			}
		}
		return false
	}
	cx := int((pu - g.minU) * g.invDU)
	cy := int((pv - g.minV) * g.invDV)
	if cx < 0 || cx >= g.nx || cy < 0 || cy >= g.ny {
		return false
	}
	cell := cy*g.nx + cx
	start, end := g.cellOff[cell], g.cellOff[cell+1]
	for k := start; k < end; k++ {
		if g.hitTri(&g.tris[g.cellIdx[k]], p, pu, pv, pDepth) {
			return true
		}
	}
	return false
}

func (g *hlrOccGrid) hitTri(tr *precompTri, p math3d.Vec3, pu, pv, pDepth float64) bool {
	const eps = 1e-6
	if tr.maxDepth <= pDepth+eps || pu < tr.minU || pu > tr.maxU || pv < tr.minV || pv > tr.maxV {
		return false
	}
	s := p.Sub(tr.a)
	u := tr.f * s.Dot(tr.h)
	if u < -1e-6 || u > 1.0+1e-6 {
		return false
	}
	q := s.Cross(tr.e1)
	v := tr.f * g.viewDir.Dot(q)
	if v < -1e-6 || u+v > 1.0+1e-6 {
		return false
	}
	t := tr.f * tr.e2.Dot(q)
	return t > eps
}

// ProjectWithHLR projects all 3D edges into 2D view space, subdivides each edge,
// and tests midpoint visibility against all occluding triangles along the view ray.
func ProjectWithHLR(scene Scene3D, cam Camera, subSamples int) []ProjectedSegment {
	if subSamples < 1 {
		subSamples = 4
	}
	grid := buildHLROccGrid(scene.Tris, cam)
	out := make([]ProjectedSegment, 0, len(scene.Edges)*subSamples)
	invSub := 1.0 / float64(subSamples)
	for _, e := range scene.Edges {
		qA, dA := cam.Project(e.A)
		qB, dB := cam.Project(e.B)
		dqX, dqY := qB.X-qA.X, qB.Y-qA.Y
		if math.Hypot(dqX, dqY)*invSub < 1e-9 && !math.IsNaN(dqX) && !math.IsNaN(dqY) {
			continue
		}
		for i := 0; i < subSamples; i++ {
			t0 := float64(i) * invSub
			t1 := float64(i+1) * invSub
			tMid := 0.5 * (t0 + t1)
			q0 := math3d.Vec2{X: qA.X + dqX*t0, Y: qA.Y + dqY*t0}
			q1 := math3d.Vec2{X: qA.X + dqX*t1, Y: qA.Y + dqY*t1}
			d := q0.Dist(q1)
			if !(d >= 1e-9) || math.IsInf(d, 0) {
				continue
			}
			mid := e.A.Lerp(e.B, tMid)
			midU := qA.X + dqX*tMid
			midV := qA.Y + dqY*tMid
			midDepth := dA + (dB-dA)*tMid
			hidden := grid.isOccluded(mid, midU, midV, midDepth)
			layer := e.Layer
			if hidden {
				layer = standards.LayerHidden
			}
			// Coalesce contiguous segments with identical visibility & layer.
			if n := len(out); n > 0 && out[n-1].Layer == layer && out[n-1].Hidden == hidden && out[n-1].B.Dist(q0) < 1e-7 {
				out[n-1].B = q1
			} else {
				out = append(out, ProjectedSegment{A: q0, B: q1, Layer: layer, Hidden: hidden})
			}
		}
	}
	return out
}

// isOccluded casts a ray from p along viewDir (+N toward viewer) using Möller-Trumbore.
func isOccluded(p, viewDir math3d.Vec3, tris []Tri3D) bool {
	const eps = 1e-6
	for _, tr := range tris {
		e1 := tr.B.Sub(tr.A)
		e2 := tr.C.Sub(tr.A)
		h := viewDir.Cross(e2)
		a := e1.Dot(h)
		if math.Abs(a) < 1e-10 {
			continue
		}
		f := 1.0 / a
		s := p.Sub(tr.A)
		u := f * s.Dot(h)
		if u < -1e-6 || u > 1.0+1e-6 {
			continue
		}
		q := s.Cross(e1)
		v := f * viewDir.Dot(q)
		if v < -1e-6 || u+v > 1.0+1e-6 {
			continue
		}
		t := f * e2.Dot(q)
		if t > eps {
			return true
		}
	}
	return false
}

// BBoxOfSegments computes the 2D bounding box of projected segments (in meters).
func BBoxOfSegments(segs []ProjectedSegment) vector.BBox2D {
	if len(segs) == 0 {
		return vector.BBox2D{}
	}
	b := vector.BBox2D{MinX: math.Inf(1), MinY: math.Inf(1), MaxX: math.Inf(-1), MaxY: math.Inf(-1)}
	found := false
	for _, s := range segs {
		for _, p := range [2]math3d.Vec2{s.A, s.B} {
			if math.IsNaN(p.X) || math.IsInf(p.X, 0) || math.IsNaN(p.Y) || math.IsInf(p.Y, 0) {
				continue
			}
			found = true
			if p.X < b.MinX {
				b.MinX = p.X
			}
			if p.Y < b.MinY {
				b.MinY = p.Y
			}
			if p.X > b.MaxX {
				b.MaxX = p.X
			}
			if p.Y > b.MaxY {
				b.MaxY = p.Y
			}
		}
	}
	if !found {
		return vector.BBox2D{}
	}
	return b
}

// RenderSegmentsToSheet maps projected segments (meters) into a SheetDocument at
// a given paper scale (mm/mm, e.g. 0.05 for 1:20) and sheet origin (mm).
func RenderSegmentsToSheet(doc *vector.SheetDocument, segs []ProjectedSegment, viewOriginMM math3d.Vec2, scale float64) {
	mmPerM := 1000.0 * scale
	for _, s := range segs {
		x1 := viewOriginMM.X + s.A.X*mmPerM
		y1 := viewOriginMM.Y + s.A.Y*mmPerM
		x2 := viewOriginMM.X + s.B.X*mmPerM
		y2 := viewOriginMM.Y + s.B.Y*mmPerM
		doc.AddLine(s.Layer, x1, y1, x2, y2)
	}
}
