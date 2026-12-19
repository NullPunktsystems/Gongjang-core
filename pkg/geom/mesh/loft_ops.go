package mesh

import (
	"math"
	"strconv"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFiniteVec3(v math3d.Vec3) bool {
	return isFiniteFloat(v.X) && isFiniteFloat(v.Y) && isFiniteFloat(v.Z)
}

//syubil:ensures finite(result)
//syubil:no_nan
func sanitizeOBJFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) < 0.5e-6 {
		return 0
	}
	return v
}

func faceIsTri(m *PanelMesh, i int) bool {
	if i < len(m.FaceIsTri) {
		return m.FaceIsTri[i]
	}
	return m.Faces[i][2] == m.Faces[i][3]
}

// forEachValidTri invokes fn for each triangle decomposed from valid mesh faces
// whose vertex indices are in bounds and have finite coordinates.
func forEachValidTri(m *PanelMesh, fn func(p0, p1, p2 math3d.Vec3)) {
	if m == nil || len(m.Vertices) == 0 || len(m.Faces) == 0 {
		return
	}
	nv := uint32(len(m.Vertices))
	for i, f := range m.Faces {
		if f[0] >= nv || f[1] >= nv || f[2] >= nv {
			continue
		}
		p0, p1, p2 := m.Vertices[f[0]], m.Vertices[f[1]], m.Vertices[f[2]]
		if isFiniteVec3(p0) && isFiniteVec3(p1) && isFiniteVec3(p2) {
			fn(p0, p1, p2)
		}
		if !faceIsTri(m, i) {
			if f[3] >= nv {
				continue
			}
			p3 := m.Vertices[f[3]]
			if isFiniteVec3(p0) && isFiniteVec3(p2) && isFiniteVec3(p3) {
				fn(p0, p2, p3)
			}
		}
	}
}

// ComputeLoftWettedArea returns the total surface area of a lofted PanelMesh (m^2),
// computed directly from vertex positions and skipping faces with non-finite coordinates
// or out-of-bounds indices.
func ComputeLoftWettedArea(mesh *PanelMesh) float64 {
	var total float64
	forEachValidTri(mesh, func(p0, p1, p2 math3d.Vec3) {
		area := 0.5 * p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
		if isFiniteFloat(area) {
			total += area
		}
	})
	if !isFiniteFloat(total) {
		return 0
	}
	return total
}

// ComputeLoftEnclosedVolume returns the signed enclosed volume of a closed PanelMesh (m^3)
// via the signed tetrahedron sum (3D Divergence Theorem), skipping non-finite or
// out-of-bounds faces. Outward CCW winding yields positive volume.
func ComputeLoftEnclosedVolume(mesh *PanelMesh) float64 {
	var vol6 float64
	forEachValidTri(mesh, func(p0, p1, p2 math3d.Vec3) {
		contrib := p0.Dot(p1.Cross(p2))
		if isFiniteFloat(contrib) {
			vol6 += contrib
		}
	})
	vol := vol6 / 6.0
	if !isFiniteFloat(vol) {
		return 0
	}
	return vol
}

// ComputeLoftCentroid returns the volume-weighted centroid of a closed PanelMesh in CAD
// frame (m). For degenerate zero-volume meshes it falls back to the area-weighted surface
// centroid, and then to the arithmetic mean of finite vertices.
func ComputeLoftCentroid(mesh *PanelMesh) math3d.Vec3 {
	if mesh == nil || len(mesh.Vertices) == 0 {
		return math3d.Vec3{}
	}

	var ref math3d.Vec3
	hasRef := false
	for _, v := range mesh.Vertices {
		if isFiniteVec3(v) {
			ref = v
			hasRef = true
			break
		}
	}
	if !hasRef {
		return math3d.Vec3{}
	}

	var vol6Sum float64
	var volMoment math3d.Vec3
	var areaSum float64
	var areaMoment math3d.Vec3

	forEachValidTri(mesh, func(p0, p1, p2 math3d.Vec3) {
		q0 := p0.Sub(ref)
		q1 := p1.Sub(ref)
		q2 := p2.Sub(ref)

		v6 := q0.Dot(q1.Cross(q2))
		if isFiniteFloat(v6) {
			vol6Sum += v6
			volMoment = volMoment.Add(q0.Add(q1).Add(q2).Scale(v6))
		}

		area := 0.5 * q1.Sub(q0).Cross(q2.Sub(q0)).Norm()
		if isFiniteFloat(area) && area > 0 {
			areaSum += area
			areaMoment = areaMoment.Add(q0.Add(q1).Add(q2).Scale(area / 3.0))
		}
	})

	if isFiniteFloat(vol6Sum) && math.Abs(vol6Sum) > 1e-15 {
		c := ref.Add(volMoment.Scale(1.0 / (4.0 * vol6Sum)))
		if isFiniteVec3(c) {
			return c
		}
	}

	if isFiniteFloat(areaSum) && areaSum > 1e-15 {
		c := ref.Add(areaMoment.Scale(1.0 / areaSum))
		if isFiniteVec3(c) {
			return c
		}
	}

	var sum math3d.Vec3
	var count int
	for _, v := range mesh.Vertices {
		if isFiniteVec3(v) {
			sum = sum.Add(v)
			count++
		}
	}
	if count == 0 {
		return math3d.Vec3{}
	}
	c := sum.Scale(1.0 / float64(count))
	if !isFiniteVec3(c) {
		return math3d.Vec3{}
	}
	return c
}

// ExportPanelMeshOBJ serializes a PanelMesh to deterministic Wavefront OBJ format
// using %.6f vertex coordinates. Non-finite coordinates (NaN/Inf) are sanitized to
// 0.000000 and out-of-bounds faces are omitted.
func ExportPanelMeshOBJ(mesh *PanelMesh) string {
	if mesh == nil || len(mesh.Vertices) == 0 {
		return ""
	}

	var b strings.Builder
	b.Grow(len(mesh.Vertices)*32 + len(mesh.Faces)*24)
	var buf [96]byte

	for _, v := range mesh.Vertices {
		line := append(buf[:0], 'v', ' ')
		line = strconv.AppendFloat(line, sanitizeOBJFloat(v.X), 'f', 6, 64)
		line = append(line, ' ')
		line = strconv.AppendFloat(line, sanitizeOBJFloat(v.Y), 'f', 6, 64)
		line = append(line, ' ')
		line = strconv.AppendFloat(line, sanitizeOBJFloat(v.Z), 'f', 6, 64)
		line = append(line, '\n')
		b.Write(line)
	}

	nv := uint32(len(mesh.Vertices))
	for i, f := range mesh.Faces {
		if faceIsTri(mesh, i) {
			if f[0] >= nv || f[1] >= nv || f[2] >= nv {
				continue
			}
			line := append(buf[:0], 'f', ' ')
			line = strconv.AppendUint(line, uint64(f[0])+1, 10)
			line = append(line, ' ')
			line = strconv.AppendUint(line, uint64(f[1])+1, 10)
			line = append(line, ' ')
			line = strconv.AppendUint(line, uint64(f[2])+1, 10)
			line = append(line, '\n')
			b.Write(line)
		} else {
			if f[0] >= nv || f[1] >= nv || f[2] >= nv || f[3] >= nv {
				continue
			}
			line := append(buf[:0], 'f', ' ')
			line = strconv.AppendUint(line, uint64(f[0])+1, 10)
			line = append(line, ' ')
			line = strconv.AppendUint(line, uint64(f[1])+1, 10)
			line = append(line, ' ')
			line = strconv.AppendUint(line, uint64(f[2])+1, 10)
			line = append(line, ' ')
			line = strconv.AppendUint(line, uint64(f[3])+1, 10)
			line = append(line, '\n')
			b.Write(line)
		}
	}

	return b.String()
}
