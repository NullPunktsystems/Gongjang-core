package kinematics

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// ArticulateMode selects the rigid-body geometric articulation operator applied to a mesh.
type ArticulateMode string

const (
	ArticulateHinge  ArticulateMode = "hinge"  // Rodrigues rotation about (Origin, Axis) by AngleRad
	ArticulateSlide  ArticulateMode = "slide"  // Prismatic translation along Axis by DistanceM
	ArticulatePivot  ArticulateMode = "pivot"  // 3-axis Euler (X-roll, Y-pitch, Z-yaw) rotation about Origin
	ArticulateMatrix ArticulateMode = "matrix" // Arbitrary 4x4 affine rigid-body Mat4 transform
)

// MeshArticulationSpec configures vertex-level rigid-body articulation on a MeshBuffer.
type MeshArticulationSpec struct {
	Mode            ArticulateMode
	Origin          math3d.Vec3 // Pivot/hinge origin in CAD meters
	Axis            math3d.Vec3 // Hinge or slide axis (normalized internally)
	AngleRad        float64     // Rotation angle [rad] for ArticulateHinge
	DistanceM       float64     // Slide displacement [m] for ArticulateSlide
	EulerRad        math3d.Vec3 // Intrinsic XYZ Euler angles [rad] for ArticulatePivot
	Matrix          Mat4        // 4x4 homogeneous transform for ArticulateMatrix
	ComponentFilter uint32      // If >0, only vertices referenced by triangles with this ComponentID are moved
	RangeStart      int         // Optional inclusive start triangle index (0 = start of mesh)
	RangeEnd        int         // Optional exclusive end triangle index (0 = end of mesh)
}

// RotatePointsRodrigues returns a new slice of points rotated about (origin, axis) by angleRad.
func RotatePointsRodrigues(pts []math3d.Vec3, origin, axis math3d.Vec3, angleRad float64) []math3d.Vec3 {
	out := make([]math3d.Vec3, len(pts))
	copy(out, pts)
	if len(pts) == 0 || axis.NormSq() == 0 || angleRad == 0 || !isFinite(angleRad) {
		return out
	}
	u := axis.Normalized()
	s, c := math.Sincos(angleRad)
	oneMinusC := 1.0 - c
	for i, p := range out {
		r := p.Sub(origin)
		rot := r.Scale(c).
			Add(u.Cross(r).Scale(s)).
			Add(u.Scale(u.Dot(r) * oneMinusC))
		out[i] = origin.Add(rot)
	}
	return out
}

// SlidePoints translates pts along the normalized axis by distanceM meters.
func SlidePoints(pts []math3d.Vec3, axis math3d.Vec3, distanceM float64) []math3d.Vec3 {
	out := make([]math3d.Vec3, len(pts))
	copy(out, pts)
	if len(pts) == 0 || axis.NormSq() == 0 || distanceM == 0 || !isFinite(distanceM) {
		return out
	}
	delta := axis.Normalized().Scale(distanceM)
	for i, p := range out {
		out[i] = p.Add(delta)
	}
	return out
}

// PivotPointsEuler rotates pts around origin by Euler angles (X=roll, Y=pitch, Z=yaw) in radians.
func PivotPointsEuler(pts []math3d.Vec3, origin, eulerRad math3d.Vec3) []math3d.Vec3 {
	m := pivotEulerMat4(origin, eulerRad)
	out := make([]math3d.Vec3, len(pts))
	for i, p := range pts {
		q := m.TransformPoint([3]float64{p.X, p.Y, p.Z})
		out[i] = math3d.Vec3{X: q[0], Y: q[1], Z: q[2]}
	}
	return out
}

// MirrorPointsY reflects points across the Y=0 symmetry plane (Y -> -Y).
func MirrorPointsY(pts []math3d.Vec3) []math3d.Vec3 {
	out := make([]math3d.Vec3, len(pts))
	for i, p := range pts {
		out[i] = math3d.Vec3{X: p.X, Y: -p.Y, Z: p.Z}
	}
	return out
}

// BuildArticulationMatrix converts a MeshArticulationSpec into its equivalent 4x4 homogeneous Mat4.
func BuildArticulationMatrix(spec MeshArticulationSpec) Mat4 {
	switch spec.Mode {
	case ArticulateHinge:
		return RotationAroundPivotMat4(
			[3]float64{spec.Origin.X, spec.Origin.Y, spec.Origin.Z},
			[3]float64{spec.Axis.X, spec.Axis.Y, spec.Axis.Z},
			spec.AngleRad,
		)
	case ArticulateSlide:
		if spec.Axis.NormSq() == 0 || spec.DistanceM == 0 || !isFinite(spec.DistanceM) {
			return IdentityMat4()
		}
		d := spec.Axis.Normalized().Scale(spec.DistanceM)
		return TranslationMat4([3]float64{d.X, d.Y, d.Z})
	case ArticulatePivot:
		return pivotEulerMat4(spec.Origin, spec.EulerRad)
	case ArticulateMatrix:
		return spec.Matrix
	default:
		return IdentityMat4()
	}
}

func pivotEulerMat4(origin, eulerRad math3d.Vec3) Mat4 {
	p := [3]float64{origin.X, origin.Y, origin.Z}
	mx := RotationAroundPivotMat4(p, [3]float64{1, 0, 0}, eulerRad.X)
	my := RotationAroundPivotMat4(p, [3]float64{0, 1, 0}, eulerRad.Y)
	mz := RotationAroundPivotMat4(p, [3]float64{0, 0, 1}, eulerRad.Z)
	return mz.Mul(my).Mul(mx)
}

func transformNormal(m Mat4, nx, ny, nz float64) [3]float32 {
	x := m[0]*nx + m[1]*ny + m[2]*nz
	y := m[4]*nx + m[5]*ny + m[6]*nz
	z := m[8]*nx + m[9]*ny + m[10]*nz
	v := math3d.Vec3{X: x, Y: y, Z: z}.Normalized()
	return [3]float32{float32(v.X), float32(v.Y), float32(v.Z)}
}

// ArticulateMeshBuffer returns a cloned MeshBuffer with rigid-body hinge, slide,
// pivot, or matrix articulation applied to all vertices (or only the vertices
// selected by ComponentFilter / [RangeStart, RangeEnd)).
func ArticulateMeshBuffer(mb *scene.MeshBuffer, spec MeshArticulationSpec) *scene.MeshBuffer {
	out := cloneMeshBuffer(mb)
	if mb == nil || len(out.Positions) < 3 {
		return out
	}

	m := BuildArticulationMatrix(spec)
	nVerts := len(out.Positions) / 3
	nTris := out.TriangleCount()

	// Build vertex mask if filtering by ComponentFilter or triangle range.
	var mask []bool
	useFilter := spec.ComponentFilter != 0 || spec.RangeStart > 0 || (spec.RangeEnd > 0 && spec.RangeEnd < nTris)
	if useFilter {
		mask = make([]bool, nVerts)
		start := spec.RangeStart
		if start < 0 {
			start = 0
		}
		end := spec.RangeEnd
		if end <= 0 || end > nTris {
			end = nTris
		}
		for t := start; t < end; t++ {
			if spec.ComponentFilter != 0 {
				if t >= len(out.ComponentID) || out.ComponentID[t] != spec.ComponentFilter {
					continue
				}
			}
			for k := 0; k < 3; k++ {
				vi := int(out.Indices[t*3+k])
				if vi >= 0 && vi < nVerts {
					mask[vi] = true
				}
			}
		}
	}

	hasNormals := len(out.Normals) >= nVerts*3
	for v := 0; v < nVerts; v++ {
		if mask != nil && !mask[v] {
			continue
		}
		b := v * 3
		q := m.TransformPoint([3]float64{
			float64(out.Positions[b]),
			float64(out.Positions[b+1]),
			float64(out.Positions[b+2]),
		})
		out.Positions[b] = float32(q[0])
		out.Positions[b+1] = float32(q[1])
		out.Positions[b+2] = float32(q[2])

		if hasNormals {
			n := transformNormal(m, float64(out.Normals[b]), float64(out.Normals[b+1]), float64(out.Normals[b+2]))
			out.Normals[b] = n[0]
			out.Normals[b+1] = n[1]
			out.Normals[b+2] = n[2]
		}
	}

	if len(out.SmoothNormals) == nTris*3 {
		for t := 0; t < nTris; t++ {
			if useFilter {
				if t < spec.RangeStart || (spec.RangeEnd > 0 && t >= spec.RangeEnd) {
					continue
				}
				if spec.ComponentFilter != 0 && (t >= len(out.ComponentID) || out.ComponentID[t] != spec.ComponentFilter) {
					continue
				}
			}
			for k := 0; k < 3; k++ {
				sn := out.SmoothNormals[t*3+k]
				out.SmoothNormals[t*3+k] = transformNormal(m, float64(sn[0]), float64(sn[1]), float64(sn[2]))
			}
		}
	}

	out.ComputeBBox()
	return out
}

// ArticulateFromSnapshot transforms a map of base meshes (keyed by joint ID or PartTag)
// using the world 4x4 matrices in snap. Unmatched keys are cloned unchanged.
func ArticulateFromSnapshot(snap *KinematicSnapshot, baseMeshes map[string]*scene.MeshBuffer) map[string]*scene.MeshBuffer {
	out := make(map[string]*scene.MeshBuffer, len(baseMeshes))
	for key, mb := range baseMeshes {
		if mb == nil {
			continue
		}
		if snap != nil {
			if mat, ok := snap.WorldTransforms[key]; ok {
				out[key] = TransformMeshBuffer(mb, mat)
				continue
			}
			if mat, ok := snap.PartTransforms[key]; ok {
				out[key] = TransformMeshBuffer(mb, mat)
				continue
			}
		}
		out[key] = cloneMeshBuffer(mb)
	}
	return out
}
