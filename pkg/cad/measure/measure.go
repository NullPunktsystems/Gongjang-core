// Package measure provides shared cross-app 3D caliper and measurement math
// (component/Euclidean deltas, exact point-to-triangle distance, mesh nearest
// surface/vertex snapping, and unit-aware length formatting).
package measure

import (
	"errors"
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// UnitSystem selects display units for FormatLength.
type UnitSystem string

const (
	UnitSI       UnitSystem = "si"
	UnitMetricMM UnitSystem = "mm"
	UnitAviation UnitSystem = "aviation"
	UnitImperial UnitSystem = "imperial"
)

// Delta3D holds component-wise and Euclidean distances between two 3D points.
type Delta3D struct {
	A         [3]float64 `json:"a"`
	B         [3]float64 `json:"b"`
	DX        float64    `json:"dx"`
	DY        float64    `json:"dy"`
	DZ        float64    `json:"dz"`
	Euclidean float64    `json:"euclidean"`
	PlanarXY  float64    `json:"planar_xy"`
}

// SnapHit describes the closest point on a set of scene.MeshBuffers to a query point.
type SnapHit struct {
	Point       [3]float64 `json:"point"`
	Distance    float64    `json:"distance"`
	MeshIndex   int        `json:"mesh_index"`
	TriangleIdx int        `json:"triangle_idx"`
	ComponentID uint32     `json:"component_id"`
	IsVertex    bool       `json:"is_vertex"`
}

// ComputeDelta computes component and Euclidean deltas from point a to point b.
// Returns an error if any coordinate is NaN or Inf.
func ComputeDelta(a, b [3]float64) (Delta3D, error) {
	if !isFiniteVec(a) || !isFiniteVec(b) {
		return Delta3D{}, errors.New("measure: non-finite point coordinate")
	}
	dx := b[0] - a[0]
	dy := b[1] - a[1]
	dz := b[2] - a[2]
	return Delta3D{
		A:         a,
		B:         b,
		DX:        dx,
		DY:        dy,
		DZ:        dz,
		Euclidean: math.Sqrt(dx*dx + dy*dy + dz*dz),
		PlanarXY:  math.Hypot(dx, dy),
	}, nil
}

// PointToTriangleDist computes the exact Euclidean distance from point p to
// triangle (a, b, c) and returns the closest point on the triangle.
func PointToTriangleDist(p, a, b, c [3]float64) (float64, [3]float64) {
	ab := sub(b, a)
	ac := sub(c, a)
	ap := sub(p, a)

	d1 := dot(ab, ap)
	d2 := dot(ac, ap)
	if d1 <= 0 && d2 <= 0 {
		return dist(p, a), a
	}

	bp := sub(p, b)
	d3 := dot(ab, bp)
	d4 := dot(ac, bp)
	if d3 >= 0 && d4 <= d3 {
		return dist(p, b), b
	}

	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		v := d1 / (d1 - d3)
		cp := addScaled(a, ab, v)
		return dist(p, cp), cp
	}

	cpVec := sub(p, c)
	d5 := dot(ab, cpVec)
	d6 := dot(ac, cpVec)
	if d6 >= 0 && d5 <= d6 {
		return dist(p, c), c
	}

	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		w := d2 / (d2 - d6)
		cp := addScaled(a, ac, w)
		return dist(p, cp), cp
	}

	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		w := (d4 - d3) / ((d4 - d3) + (d5 - d6))
		cp := addScaled(b, sub(c, b), w)
		return dist(p, cp), cp
	}

	denom := 1.0 / (va + vb + vc)
	v := vb * denom
	w := vc * denom
	closest := [3]float64{
		a[0] + ab[0]*v + ac[0]*w,
		a[1] + ab[1]*v + ac[1]*w,
		a[2] + ab[2]*v + ac[2]*w,
	}
	return dist(p, closest), closest
}

// PointToMeshNearest finds the closest surface or vertex point across all
// triangles in meshes to query point p.
func PointToMeshNearest(p [3]float64, meshes []*scene.MeshBuffer) (SnapHit, bool) {
	if !isFiniteVec(p) || len(meshes) == 0 {
		return SnapHit{}, false
	}

	best := SnapHit{Distance: math.Inf(1)}
	found := false

	for mIdx, mb := range meshes {
		if mb == nil {
			continue
		}
		nVerts := len(mb.Positions) / 3
		for t := 0; t+2 < len(mb.Indices); t += 3 {
			i0, i1, i2 := int(mb.Indices[t]), int(mb.Indices[t+1]), int(mb.Indices[t+2])
			if i0 < 0 || i1 < 0 || i2 < 0 || i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
				continue
			}
			a := [3]float64{float64(mb.Positions[i0*3]), float64(mb.Positions[i0*3+1]), float64(mb.Positions[i0*3+2])}
			b := [3]float64{float64(mb.Positions[i1*3]), float64(mb.Positions[i1*3+1]), float64(mb.Positions[i1*3+2])}
			c := [3]float64{float64(mb.Positions[i2*3]), float64(mb.Positions[i2*3+1]), float64(mb.Positions[i2*3+2])}
			if !isFiniteVec(a) || !isFiniteVec(b) || !isFiniteVec(c) {
				continue
			}
			d, cp := PointToTriangleDist(p, a, b, c)
			if !found || d < best.Distance {
				triIdx := t / 3
				var compID uint32
				if triIdx < len(mb.ComponentID) {
					compID = mb.ComponentID[triIdx]
				}
				isVert := dist(cp, a) <= 1e-5 || dist(cp, b) <= 1e-5 || dist(cp, c) <= 1e-5
				best = SnapHit{
					Point:       cp,
					Distance:    d,
					MeshIndex:   mIdx,
					TriangleIdx: triIdx,
					ComponentID: compID,
					IsVertex:    isVert,
				}
				found = true
			}
		}
	}
	return best, found
}

// FormatLength formats a length in meters according to unitSystem (SI m/mm,
// Metric mm, Aviation/Imperial ft/in). Returns "—" for non-finite values.
func FormatLength(meters float64, unitSystem UnitSystem) string {
	if math.IsNaN(meters) || math.IsInf(meters, 0) {
		return "—"
	}
	absM := math.Abs(meters)
	switch unitSystem {
	case UnitMetricMM:
		return fmt.Sprintf("%.2f mm", meters*1000.0)
	case UnitAviation, UnitImperial:
		feet := meters / 0.3048
		if math.Abs(feet) < 1.0 && absM > 0 {
			return fmt.Sprintf("%.2f in", meters/0.0254)
		}
		return fmt.Sprintf("%.3f ft", feet)
	default: // UnitSI
		if absM < 1.0 && absM > 0 {
			return fmt.Sprintf("%.2f mm", meters*1000.0)
		}
		return fmt.Sprintf("%.3f m", meters)
	}
}

func isFiniteVec(v [3]float64) bool {
	return !math.IsNaN(v[0]) && !math.IsInf(v[0], 0) &&
		!math.IsNaN(v[1]) && !math.IsInf(v[1], 0) &&
		!math.IsNaN(v[2]) && !math.IsInf(v[2], 0)
}

func sub(a, b [3]float64) [3]float64 { return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func addScaled(a, d [3]float64, s float64) [3]float64 {
	return [3]float64{a[0] + d[0]*s, a[1] + d[1]*s, a[2] + d[2]*s}
}
func dot(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func dist(a, b [3]float64) float64 {
	dx, dy, dz := a[0]-b[0], a[1]-b[1], a[2]-b[2]
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}
