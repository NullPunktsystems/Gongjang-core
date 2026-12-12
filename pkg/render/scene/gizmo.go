package scene

import (
	"image/color"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Canonical industrial CAD gizmo axis colors.
var (
	AxisColorX      = color.RGBA{R: 217, G: 91, B: 91, A: 255}
	AxisColorY      = color.RGBA{R: 76, G: 168, B: 107, A: 255}
	AxisColorZ      = color.RGBA{R: 82, G: 136, B: 204, A: 255}
	AxisColorActive = color.RGBA{R: 232, G: 111, B: 58, A: 255}
)

// GizmoGeometry bundles solid shaded handle meshes and optional wireframe guide lines
// for a 3D CAD manipulator or origin triad.
type GizmoGeometry struct {
	Meshes []MovingPartMesh
	Lines  []LineSegment
}

// BuildGizmo generates 3D geometry for st according to st.Mode (Translate, Scale, or Rotate).
func BuildGizmo(st GizmoState) GizmoGeometry {
	if !st.Visible {
		return GizmoGeometry{}
	}
	sc := st.Scale
	if sc <= 0 || math.IsNaN(sc) || math.IsInf(sc, 0) {
		sc = 1.0
	}
	switch st.Mode {
	case GizmoScale:
		return BuildScaleGizmo(st.Origin, sc, st.ActiveAxis)
	case GizmoRotate:
		return BuildRotateGizmo(st.Origin, sc, st.ActiveAxis, 48)
	default:
		return BuildTranslateGizmo(st.Origin, sc, st.ActiveAxis)
	}
}

// BuildTranslateGizmo creates 3 RGB arrow handles (+X, +Y, +Z) centered at origin.
func BuildTranslateGizmo(origin math3d.Vec3, scale float64, activeAxis int) GizmoGeometry {
	if scale <= 0 {
		scale = 1.0
	}
	axes := [3]struct {
		dir  math3d.Vec3
		role string
		col  color.RGBA
	}{
		{math3d.Vec3{X: 1}, "gizmo_translate_x", AxisColorX},
		{math3d.Vec3{Y: 1}, "gizmo_translate_y", AxisColorY},
		{math3d.Vec3{Z: 1}, "gizmo_translate_z", AxisColorZ},
	}

	shaftLen := 0.78 * scale
	shaftR := 0.028 * scale
	coneLen := 0.22 * scale
	coneR := 0.075 * scale

	out := GizmoGeometry{
		Meshes: make([]MovingPartMesh, 0, 3),
		Lines:  make([]LineSegment, 0, 3),
	}
	for i, ax := range axes {
		col := ax.col
		if activeAxis == i {
			col = AxisColorActive
		}
		mb := &MeshBuffer{BBox: math3d.EmptyBBox3()}
		tipBase := origin.Add(ax.dir.Scale(shaftLen))
		tipEnd := origin.Add(ax.dir.Scale(shaftLen + coneLen))
		appendCylinder(mb, origin, tipBase, shaftR, 12, uint32(i+1))
		appendCone(mb, tipBase, tipEnd, coneR, 12, uint32(i+1))
		mb.ComputeBBox()

		out.Meshes = append(out.Meshes, MovingPartMesh{
			Mesh:      mb,
			Role:      ax.role,
			Deflected: activeAxis == i,
			Color:     col,
			External:  true,
		})
		out.Lines = append(out.Lines, LineSegment{A: origin, B: tipEnd, Color: col, Major: true})
	}
	return out
}

// BuildScaleGizmo creates a 6-handle directional scale gizmo (+X, -X, +Y, -Y, +Z, -Z)
// with cubic end-caps for symmetric or one-sided CAD scaling.
func BuildScaleGizmo(origin math3d.Vec3, scale float64, activeAxis int) GizmoGeometry {
	if scale <= 0 {
		scale = 1.0
	}
	handles := [6]struct {
		dir   math3d.Vec3
		axisI int
		role  string
		col   color.RGBA
	}{
		{math3d.Vec3{X: 1}, 0, "gizmo_scale_px", AxisColorX},
		{math3d.Vec3{X: -1}, 0, "gizmo_scale_nx", AxisColorX},
		{math3d.Vec3{Y: 1}, 1, "gizmo_scale_py", AxisColorY},
		{math3d.Vec3{Y: -1}, 1, "gizmo_scale_ny", AxisColorY},
		{math3d.Vec3{Z: 1}, 2, "gizmo_scale_pz", AxisColorZ},
		{math3d.Vec3{Z: -1}, 2, "gizmo_scale_nz", AxisColorZ},
	}

	shaftLen := 0.84 * scale
	shaftR := 0.024 * scale
	cubeHalf := 0.065 * scale

	out := GizmoGeometry{
		Meshes: make([]MovingPartMesh, 0, 6),
		Lines:  make([]LineSegment, 0, 6),
	}
	for i, h := range handles {
		col := h.col
		if activeAxis == h.axisI {
			col = AxisColorActive
		}
		mb := &MeshBuffer{BBox: math3d.EmptyBBox3()}
		endPt := origin.Add(h.dir.Scale(shaftLen))
		appendCylinder(mb, origin, endPt, shaftR, 10, uint32(i+1))
		appendBox(mb, endPt, cubeHalf, uint32(i+1))
		mb.ComputeBBox()

		out.Meshes = append(out.Meshes, MovingPartMesh{
			Mesh:      mb,
			Role:      h.role,
			Deflected: activeAxis == h.axisI,
			Color:     col,
			External:  true,
		})
		out.Lines = append(out.Lines, LineSegment{A: origin, B: endPt, Color: col, Major: true})
	}
	return out
}

// BuildRotateGizmo creates 3 orthogonal rotation rings around X, Y, and Z axes.
func BuildRotateGizmo(origin math3d.Vec3, radius float64, activeAxis, segments int) GizmoGeometry {
	if radius <= 0 {
		radius = 1.0
	}
	if segments < 12 {
		segments = 48
	}
	rings := [3]struct {
		u, v math3d.Vec3
		role string
		col  color.RGBA
	}{
		{math3d.Vec3{Y: 1}, math3d.Vec3{Z: 1}, "gizmo_rotate_x", AxisColorX},
		{math3d.Vec3{X: 1}, math3d.Vec3{Z: 1}, "gizmo_rotate_y", AxisColorY},
		{math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}, "gizmo_rotate_z", AxisColorZ},
	}

	tubeR := 0.022 * radius
	out := GizmoGeometry{
		Meshes: make([]MovingPartMesh, 0, 3),
		Lines:  make([]LineSegment, 0, 3*segments),
	}

	for i, rg := range rings {
		col := rg.col
		if activeAxis == i {
			col = AxisColorActive
		}
		mb := &MeshBuffer{BBox: math3d.EmptyBBox3()}
		for s := 0; s < segments; s++ {
			a0 := 2.0 * math.Pi * float64(s) / float64(segments)
			a1 := 2.0 * math.Pi * float64(s+1) / float64(segments)
			p0 := origin.Add(rg.u.Scale(radius * math.Cos(a0))).Add(rg.v.Scale(radius * math.Sin(a0)))
			p1 := origin.Add(rg.u.Scale(radius * math.Cos(a1))).Add(rg.v.Scale(radius * math.Sin(a1)))
			appendCylinder(mb, p0, p1, tubeR, 6, uint32(i+1))
			out.Lines = append(out.Lines, LineSegment{A: p0, B: p1, Color: col, Major: true})
		}
		mb.ComputeBBox()
		out.Meshes = append(out.Meshes, MovingPartMesh{
			Mesh:      mb,
			Role:      rg.role,
			Deflected: activeAxis == i,
			Color:     col,
			External:  true,
		})
	}
	return out
}

// BuildOriginTriad creates a compact XYZ reference triad at origin.
func BuildOriginTriad(origin math3d.Vec3, axisLen float64) GizmoGeometry {
	return BuildTranslateGizmo(origin, axisLen, -1)
}

func orthoBasis(axis math3d.Vec3) (u, v math3d.Vec3) {
	n := axis.Normalized()
	ref := math3d.Vec3{X: 0, Y: 0, Z: 1}
	if math.Abs(n.Z) > 0.9 {
		ref = math3d.Vec3{X: 1, Y: 0, Z: 0}
	}
	u = n.Cross(ref).Normalized()
	v = n.Cross(u).Normalized()
	return u, v
}

func appendTriToBuffer(mb *MeshBuffer, p0, p1, p2 math3d.Vec3, compID uint32) {
	n := p1.Sub(p0).Cross(p2.Sub(p0)).Normalized()
	base := uint32(len(mb.Positions) / 3)
	for _, p := range []math3d.Vec3{p0, p1, p2} {
		mb.Positions = append(mb.Positions, float32(p.X), float32(p.Y), float32(p.Z))
		mb.Normals = append(mb.Normals, float32(n.X), float32(n.Y), float32(n.Z))
	}
	mb.Indices = append(mb.Indices, base, base+1, base+2)
	mb.ComponentID = append(mb.ComponentID, compID)
	mb.PanelID = append(mb.PanelID, compID)
}

func appendCylinder(mb *MeshBuffer, p0, p1 math3d.Vec3, radius float64, segs int, compID uint32) {
	axis := p1.Sub(p0)
	if axis.NormSq() < 1e-12 || radius <= 0 {
		return
	}
	u, v := orthoBasis(axis)
	for i := 0; i < segs; i++ {
		a0 := 2.0 * math.Pi * float64(i) / float64(segs)
		a1 := 2.0 * math.Pi * float64(i+1) / float64(segs)
		r0 := u.Scale(radius * math.Cos(a0)).Add(v.Scale(radius * math.Sin(a0)))
		r1 := u.Scale(radius * math.Cos(a1)).Add(v.Scale(radius * math.Sin(a1)))
		b0, b1 := p0.Add(r0), p0.Add(r1)
		t0, t1 := p1.Add(r0), p1.Add(r1)
		appendTriToBuffer(mb, b0, b1, t1, compID)
		appendTriToBuffer(mb, b0, t1, t0, compID)
	}
}

func appendCone(mb *MeshBuffer, basePt, tipPt math3d.Vec3, radius float64, segs int, compID uint32) {
	axis := tipPt.Sub(basePt)
	if axis.NormSq() < 1e-12 || radius <= 0 {
		return
	}
	u, v := orthoBasis(axis)
	for i := 0; i < segs; i++ {
		a0 := 2.0 * math.Pi * float64(i) / float64(segs)
		a1 := 2.0 * math.Pi * float64(i+1) / float64(segs)
		b0 := basePt.Add(u.Scale(radius * math.Cos(a0))).Add(v.Scale(radius * math.Sin(a0)))
		b1 := basePt.Add(u.Scale(radius * math.Cos(a1))).Add(v.Scale(radius * math.Sin(a1)))
		appendTriToBuffer(mb, b0, b1, tipPt, compID)
		appendTriToBuffer(mb, basePt, b1, b0, compID)
	}
}

func appendBox(mb *MeshBuffer, c math3d.Vec3, h float64, compID uint32) {
	v := [8]math3d.Vec3{
		{X: c.X - h, Y: c.Y - h, Z: c.Z - h},
		{X: c.X + h, Y: c.Y - h, Z: c.Z - h},
		{X: c.X + h, Y: c.Y + h, Z: c.Z - h},
		{X: c.X - h, Y: c.Y + h, Z: c.Z - h},
		{X: c.X - h, Y: c.Y - h, Z: c.Z + h},
		{X: c.X + h, Y: c.Y - h, Z: c.Z + h},
		{X: c.X + h, Y: c.Y + h, Z: c.Z + h},
		{X: c.X - h, Y: c.Y + h, Z: c.Z + h},
	}
	quads := [6][4]int{
		{0, 3, 2, 1}, {4, 5, 6, 7},
		{0, 1, 5, 4}, {2, 3, 7, 6},
		{1, 2, 6, 5}, {3, 0, 4, 7},
	}
	for _, q := range quads {
		appendTriToBuffer(mb, v[q[0]], v[q[1]], v[q[2]], compID)
		appendTriToBuffer(mb, v[q[0]], v[q[2]], v[q[3]], compID)
	}
}
