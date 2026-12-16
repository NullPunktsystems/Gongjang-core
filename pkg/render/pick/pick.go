// Package pick provides O(1) R32_UINT ID-buffer decoding and exact Möller–Trumbore
// ray-triangle picking over scene.MeshBuffer for CAD component and panel selection.
package pick

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

const (
	// Reserved pick component IDs for the 3D interactive translation gizmo axes.
	CompGizmoX uint32 = 65531
	CompGizmoY uint32 = 65532
	CompGizmoZ uint32 = 65533

	// PickPanelMask24 masks the 24-bit triangle/panel index in EncodePickID24
	// (up to 16,777,215 panels/triangles without 16-bit 65,534 index wrap).
	PickPanelMask24 uint32 = 0x00FFFFFF
)

// IsGizmoComp reports whether compID is a reserved 3D translation gizmo axis
// component ID, returning the axis index (0=X, 1=Y, 2=Z) and true if so.
func IsGizmoComp(compID uint32) (axis int, ok bool) {
	switch compID {
	case CompGizmoX:
		return 0, true
	case CompGizmoY:
		return 1, true
	case CompGizmoZ:
		return 2, true
	default:
		return -1, false
	}
}

// EncodePickID packs (componentID [16-bit], panelID [16-bit]) into a uint32 R32_UINT ID.
func EncodePickID(componentID, panelID uint32) uint32 {
	return (componentID << 16) | (panelID & 0xFFFF)
}

// DecodePickID unpacks an R32_UINT attachment value into (componentID, panelID).
func DecodePickID(id uint32) (componentID, panelID uint32) {
	return id >> 16, id & 0xFFFF
}

// EncodePickID24 packs (componentID [8-bit], panelID [24-bit]) into a uint32 R32_UINT ID,
// eliminating the 16-bit 65,534 triangle/panel index wrap on dense meshes.
func EncodePickID24(componentID, panelID uint32) uint32 {
	return ((componentID & 0xFF) << 24) | (panelID & PickPanelMask24)
}

// DecodePickID24 unpacks a 24-bit panel R32_UINT value into (componentID [8-bit], panelID [24-bit]).
func DecodePickID24(id uint32) (componentID, panelID uint32) {
	return id >> 24, id & PickPanelMask24
}

// Hit describes an exact 3D ray intersection with a MeshBuffer triangle.
type Hit struct {
	Found       bool
	Distance    float64
	Point       math3d.Vec3
	Normal      math3d.Vec3
	TriangleIdx int
	ComponentID uint32
	PanelID     uint32
}

// RayMesh casts a ray (origin, unit dir) against mesh and returns the closest hit.
func RayMesh(mesh *scene.MeshBuffer, origin, dir math3d.Vec3) Hit {
	if mesh == nil || len(mesh.Indices) < 3 {
		return Hit{}
	}
	if !rayHitsBBox(origin, dir, mesh.BBox) {
		return Hit{}
	}
	best := Hit{Distance: math.Inf(1)}
	nTris := len(mesh.Indices) / 3
	nVerts := len(mesh.Positions) / 3
	for t := 0; t < nTris; t++ {
		vIdx0 := int(mesh.Indices[t*3])
		vIdx1 := int(mesh.Indices[t*3+1])
		vIdx2 := int(mesh.Indices[t*3+2])
		if vIdx0 < 0 || vIdx1 < 0 || vIdx2 < 0 || vIdx0 >= nVerts || vIdx1 >= nVerts || vIdx2 >= nVerts {
			continue
		}
		i0, i1, i2 := vIdx0*3, vIdx1*3, vIdx2*3
		v0 := math3d.Vec3{X: float64(mesh.Positions[i0]), Y: float64(mesh.Positions[i0+1]), Z: float64(mesh.Positions[i0+2])}
		v1 := math3d.Vec3{X: float64(mesh.Positions[i1]), Y: float64(mesh.Positions[i1+1]), Z: float64(mesh.Positions[i1+2])}
		v2 := math3d.Vec3{X: float64(mesh.Positions[i2]), Y: float64(mesh.Positions[i2+1]), Z: float64(mesh.Positions[i2+2])}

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
	if !best.Found {
		return Hit{}
	}
	return best
}

func rayTriangle(orig, dir, v0, v1, v2 math3d.Vec3) (float64, bool) {
	const eps = 1e-9
	e1 := v1.Sub(v0)
	e2 := v2.Sub(v0)
	h := dir.Cross(e2)
	a := e1.Dot(h)
	if a > -eps && a < eps {
		return 0, false
	}
	f := 1.0 / a
	s := orig.Sub(v0)
	u := f * s.Dot(h)
	if u < 0 || u > 1 {
		return 0, false
	}
	q := s.Cross(e1)
	v := f * dir.Dot(q)
	if v < 0 || u+v > 1 {
		return 0, false
	}
	t := f * e2.Dot(q)
	if t <= eps {
		return 0, false
	}
	return t, true
}

func rayHitsBBox(orig, dir math3d.Vec3, b math3d.BBox3) bool {
	if b.IsEmpty() {
		return true
	}
	tmin := math.Inf(-1)
	tmax := math.Inf(1)
	axes := [3][3]float64{
		{orig.X, dir.X, b.Min.X},
		{orig.Y, dir.Y, b.Min.Y},
		{orig.Z, dir.Z, b.Min.Z},
	}
	maxes := [3]float64{b.Max.X, b.Max.Y, b.Max.Z}
	for i := 0; i < 3; i++ {
		o, d, lo, hi := axes[i][0], axes[i][1], axes[i][2], maxes[i]
		if math.Abs(d) < 1e-12 {
			if o < lo || o > hi {
				return false
			}
			continue
		}
		t1 := (lo - o) / d
		t2 := (hi - o) / d
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 > tmin {
			tmin = t1
		}
		if t2 < tmax {
			tmax = t2
		}
		if tmin > tmax {
			return false
		}
	}
	return tmax >= 0
}
