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

// ProjectWithHLR projects all 3D edges into 2D view space, subdivides each edge,
// and tests midpoint visibility against all occluding triangles along the view ray.
func ProjectWithHLR(scene Scene3D, cam Camera, subSamples int) []ProjectedSegment {
	if subSamples < 1 {
		subSamples = 4
	}
	out := make([]ProjectedSegment, 0, len(scene.Edges)*subSamples)
	for _, e := range scene.Edges {
		for i := 0; i < subSamples; i++ {
			t0 := float64(i) / float64(subSamples)
			t1 := float64(i+1) / float64(subSamples)
			p0 := e.A.Lerp(e.B, t0)
			p1 := e.A.Lerp(e.B, t1)
			mid := e.A.Lerp(e.B, 0.5*(t0+t1))
			q0, _ := cam.Project(p0)
			q1, _ := cam.Project(p1)
			d := q0.Dist(q1)
			if !(d >= 1e-9) || math.IsInf(d, 0) {
				continue
			}
			hidden := isOccluded(mid, cam.N, scene.Tris)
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
	for _, s := range segs {
		for _, p := range []math3d.Vec2{s.A, s.B} {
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
