package cadexport

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/geom/mesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func vec3FiniteCAD(v math3d.Vec3) bool {
	return !math.IsNaN(v.X) && !math.IsInf(v.X, 0) &&
		!math.IsNaN(v.Y) && !math.IsInf(v.Y, 0) &&
		!math.IsNaN(v.Z) && !math.IsInf(v.Z, 0)
}

// PanelMeshToMMTriangles converts a PanelMesh (in meters) into oriented
// millimeter Triangles, skipping degenerate or non-finite faces.
func PanelMeshToMMTriangles(pm *mesh.PanelMesh) []Triangle {
	if pm == nil || len(pm.Faces) == 0 {
		return nil
	}
	tris := make([]Triangle, 0, len(pm.Faces)*2)
	appendTri := func(aM, bM, cM math3d.Vec3) {
		a := aM.Scale(1000.0)
		b := bM.Scale(1000.0)
		c := cM.Scale(1000.0)
		if !vec3FiniteCAD(a) || !vec3FiniteCAD(b) || !vec3FiniteCAD(c) {
			return
		}
		cross := b.Sub(a).Cross(c.Sub(a))
		nLen := cross.Norm()
		if nLen < 1e-8 {
			return
		}
		tris = append(tris, Triangle{
			N: cross.Scale(1.0 / nLen),
			A: a,
			B: b,
			C: c,
		})
	}
	for i, f := range pm.Faces {
		if int(f[0]) >= len(pm.Vertices) || int(f[1]) >= len(pm.Vertices) || int(f[2]) >= len(pm.Vertices) {
			continue
		}
		v0, v1, v2 := pm.Vertices[f[0]], pm.Vertices[f[1]], pm.Vertices[f[2]]
		appendTri(v0, v1, v2)
		if i < len(pm.FaceIsTri) && !pm.FaceIsTri[i] && int(f[3]) < len(pm.Vertices) {
			v3 := pm.Vertices[f[3]]
			appendTri(v0, v2, v3)
		}
	}
	return tris
}

// BoxTrianglesMM generates 12 outward-oriented millimeter Triangles for an
// axis-aligned bounding box [minM, maxM] specified in meters.
func BoxTrianglesMM(minM, maxM math3d.Vec3) []Triangle {
	if !vec3FiniteCAD(minM) || !vec3FiniteCAD(maxM) {
		return nil
	}
	x0, y0, z0 := minM.X*1000.0, minM.Y*1000.0, minM.Z*1000.0
	x1, y1, z1 := maxM.X*1000.0, maxM.Y*1000.0, maxM.Z*1000.0
	if x1 <= x0+1e-3 || y1 <= y0+1e-3 || z1 <= z0+1e-3 {
		return nil
	}
	p000 := math3d.Vec3{X: x0, Y: y0, Z: z0}
	p100 := math3d.Vec3{X: x1, Y: y0, Z: z0}
	p110 := math3d.Vec3{X: x1, Y: y1, Z: z0}
	p010 := math3d.Vec3{X: x0, Y: y1, Z: z0}
	p001 := math3d.Vec3{X: x0, Y: y0, Z: z1}
	p101 := math3d.Vec3{X: x1, Y: y0, Z: z1}
	p111 := math3d.Vec3{X: x1, Y: y1, Z: z1}
	p011 := math3d.Vec3{X: x0, Y: y1, Z: z1}

	tri := func(a, b, c math3d.Vec3) Triangle {
		cr := b.Sub(a).Cross(c.Sub(a))
		if n := cr.Norm(); n > 0 {
			cr = cr.Scale(1.0 / n)
		}
		return Triangle{N: cr, A: a, B: b, C: c}
	}
	return []Triangle{
		tri(p000, p010, p110), tri(p000, p110, p100), // -Z
		tri(p001, p101, p111), tri(p001, p111, p011), // +Z
		tri(p000, p100, p101), tri(p000, p101, p001), // -Y
		tri(p010, p011, p111), tri(p010, p111, p110), // +Y
		tri(p000, p001, p011), tri(p000, p011, p010), // -X
		tri(p100, p110, p111), tri(p100, p111, p101), // +X
	}
}
