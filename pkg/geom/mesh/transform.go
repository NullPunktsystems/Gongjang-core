package mesh

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func isFiniteF64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func rotatePointRodrigues(p, origin, axis math3d.Vec3, angleRad float64) math3d.Vec3 {
	k := axis.Normalized()
	if k.NormSq() == 0 {
		return p
	}
	v := p.Sub(origin)
	sinA, cosA := math.Sincos(angleRad)
	// Rodrigues: v_rot = v*cos(a) + (k x v)*sin(a) + k*(k . v)*(1 - cos(a))
	rot := v.Scale(cosA).
		Add(k.Cross(v).Scale(sinA)).
		Add(k.Scale(k.Dot(v) * (1.0 - cosA)))
	return origin.Add(rot)
}

// ClonePanelMesh returns a deep copy of pm. Returns an empty *PanelMesh if pm is nil.
func ClonePanelMesh(pm *PanelMesh) *PanelMesh {
	if pm == nil {
		return &PanelMesh{}
	}
	nf := len(pm.Faces)
	out := &PanelMesh{
		Vertices:    make([]math3d.Vec3, len(pm.Vertices)),
		Faces:       make([][4]uint32, nf),
		FaceIsTri:   make([]bool, max(nf, len(pm.FaceIsTri))),
		Normals:     make([]math3d.Vec3, max(nf, len(pm.Normals))),
		Areas:       make([]float64, max(nf, len(pm.Areas))),
		TEEdges:     make([]Edge, len(pm.TEEdges)),
		ComponentID: make([]uint32, len(pm.ComponentID)),
		SurfaceID:   make([]uint32, len(pm.SurfaceID)),
	}
	copy(out.Vertices, pm.Vertices)
	copy(out.Faces, pm.Faces)
	copy(out.FaceIsTri, pm.FaceIsTri)
	copy(out.Normals, pm.Normals)
	copy(out.Areas, pm.Areas)
	copy(out.TEEdges, pm.TEEdges)
	copy(out.ComponentID, pm.ComponentID)
	copy(out.SurfaceID, pm.SurfaceID)
	return out
}

// RecomputeFaceNormalsAndAreas updates Normals and Areas in-place for every face in pm.
func RecomputeFaceNormalsAndAreas(pm *PanelMesh) {
	if pm == nil {
		return
	}
	nv := uint32(len(pm.Vertices))
	for i, f := range pm.Faces {
		if i >= len(pm.FaceIsTri) || i >= len(pm.Areas) || i >= len(pm.Normals) {
			break
		}
		if f[0] >= nv || f[1] >= nv || f[2] >= nv {
			pm.Areas[i] = 0
			pm.Normals[i] = math3d.Vec3{}
			continue
		}
		if pm.FaceIsTri[i] {
			p0, p1, p2 := pm.Vertices[f[0]], pm.Vertices[f[1]], pm.Vertices[f[2]]
			c := p1.Sub(p0).Cross(p2.Sub(p0))
			norm := c.Norm()
			pm.Areas[i] = 0.5 * norm
			if norm > 1e-12 {
				pm.Normals[i] = c.Scale(1.0 / norm)
			} else {
				pm.Normals[i] = math3d.Vec3{}
			}
		} else {
			if f[3] >= nv {
				pm.Areas[i] = 0
				pm.Normals[i] = math3d.Vec3{}
				continue
			}
			p0, p1, p2, p3 := pm.Vertices[f[0]], pm.Vertices[f[1]], pm.Vertices[f[2]], pm.Vertices[f[3]]
			c := p2.Sub(p0).Cross(p3.Sub(p1))
			norm := c.Norm()
			pm.Areas[i] = 0.5 * norm
			if norm > 1e-12 {
				pm.Normals[i] = c.Scale(1.0 / norm)
			} else {
				pm.Normals[i] = math3d.Vec3{}
			}
		}
	}
}

// RotateMeshRodrigues returns a cloned PanelMesh rotated about (origin, axis) by angleRad.
// Non-finite inputs or zero-length axis return an unmodified clone.
func RotateMeshRodrigues(pm *PanelMesh, origin, axis math3d.Vec3, angleRad float64) *PanelMesh {
	out := ClonePanelMesh(pm)
	if pm == nil || !isFiniteF64(angleRad) || !isFiniteVec3(origin) || !isFiniteVec3(axis) || axis.NormSq() == 0 || math.Abs(angleRad) == 0 {
		return out
	}
	k := axis.Normalized()
	if k.NormSq() == 0 {
		return out
	}
	sinA, cosA := math.Sincos(angleRad)
	oneMinusCos := 1.0 - cosA
	for i, p := range out.Vertices {
		vx, vy, vz := p.X-origin.X, p.Y-origin.Y, p.Z-origin.Z
		// k x v
		cx := k.Y*vz - k.Z*vy
		cy := k.Z*vx - k.X*vz
		cz := k.X*vy - k.Y*vx
		dot := (k.X*vx + k.Y*vy + k.Z*vz) * oneMinusCos
		out.Vertices[i] = math3d.Vec3{
			X: origin.X + vx*cosA + cx*sinA + k.X*dot,
			Y: origin.Y + vy*cosA + cy*sinA + k.Y*dot,
			Z: origin.Z + vz*cosA + cz*sinA + k.Z*dot,
		}
	}
	RecomputeFaceNormalsAndAreas(out)
	return out
}

// MirrorMeshY reflects a PanelMesh across the Y=0 symmetry plane (Y -> -Y) and
// flips face winding so outward CCW normals, IsWatertight(), and Volume() > 0 are preserved.
func MirrorMeshY(pm *PanelMesh) *PanelMesh {
	out := ClonePanelMesh(pm)
	if pm == nil {
		return out
	}
	for i, p := range out.Vertices {
		out.Vertices[i] = math3d.Vec3{X: p.X, Y: -p.Y, Z: p.Z}
	}
	for i, f := range out.Faces {
		if i < len(out.FaceIsTri) && out.FaceIsTri[i] {
			out.Faces[i] = [4]uint32{f[0], f[2], f[1], f[1]}
		} else {
			out.Faces[i] = [4]uint32{f[0], f[3], f[2], f[1]}
		}
	}
	RecomputeFaceNormalsAndAreas(out)
	return out
}
