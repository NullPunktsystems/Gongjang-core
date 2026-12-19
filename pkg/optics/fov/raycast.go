// Package fov implements operator over-the-nose visibility ergonomics and
// parametric 3D camera, LiDAR, and gimbal sensor field-of-view (FOV) frustum
// raycast occlusion analysis in standard CAD coordinates (+X aft, +Y right, +Z up).
package fov

import (
	"errors"
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/geom/mesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

var (
	ErrNonFiniteInput = errors.New("fov: non-finite input parameter")
	ErrInvalidFOV     = errors.New("fov: field-of-view angle must lie in (0, 179) degrees")
	ErrInvalidRange   = errors.New("fov: requires 0 <= MinRangeM < MaxRangeM")
	ErrInvalidDisk    = errors.New("fov: invalid disk occluder dimensions")
	ErrNilPanelMesh   = errors.New("fov: nil PanelMesh")
)

// Triangle is a 3D surface triangle in CAD frame (+X aft, +Y right, +Z up) [m].
type Triangle struct {
	V0, V1, V2 math3d.Vec3
}

// Occluder represents an opaque or partially transmissive 3D component mesh
// (such as housing, frame, panel, or strut).
type Occluder struct {
	ID            string
	Category      string // e.g. "body", "panel", "strut", "frame"
	Triangles     []Triangle
	Transmittance float64 // Optical transmittance in [0, 1); 0 = fully opaque solid structure
	BBox          math3d.BBox3
}

// DiskOccluder models a spinning rotor, fan, or circular aperture disk in CAD frame.
type DiskOccluder struct {
	ID              string
	Category        string      // Optional category tag (defaults to "disk_occluder")
	CenterCAD       math3d.Vec3
	AxisCAD         math3d.Vec3 // Disk normal axis (zero defaults to forward (-1, 0, 0))
	RadiusM         float64     // Outer radius [m]
	HubRadiusM      float64     // Solid central hub radius [m]
	NumBlades       int         // Blade count for time-averaged optical solidity
	MeanBladeChordM float64     // Mean blade chord [m] for time-averaged optical blockage
	OpaqueSweptDisk bool        // When true, treats entire swept disk r <= RadiusM as obstructed keepout
}

// RayHit records the closest intersection along a sensor or observer sightline ray.
type RayHit struct {
	Hit           bool
	DistanceM     float64
	PointCAD      math3d.Vec3
	OccluderID    string
	Category      string
	Transmittance float64 // 0 = completely blocked, (0,1) = partial spinning prop attenuation
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// NewOccluder validates triangles and precomputes the broad-phase AABB for fast ray culling.
func NewOccluder(id, category string, tris []Triangle) (Occluder, error) {
	bb := math3d.EmptyBBox3()
	clean := make([]Triangle, 0, len(tris))
	for i, tri := range tris {
		if !tri.V0.IsFinite() || !tri.V1.IsFinite() || !tri.V2.IsFinite() {
			return Occluder{}, fmt.Errorf("%w: occluder %q triangle %d", ErrNonFiniteInput, id, i)
		}
		if tri.V1.Sub(tri.V0).Cross(tri.V2.Sub(tri.V0)).NormSq() < 1e-20 {
			continue
		}
		bb.Expand(tri.V0)
		bb.Expand(tri.V1)
		bb.Expand(tri.V2)
		clean = append(clean, tri)
	}
	if category == "" {
		category = id
	}
	return Occluder{
		ID:        id,
		Category:  category,
		Triangles: clean,
		BBox:      bb,
	}, nil
}

// OccluderFromPanelMesh converts a watertight/surface PanelMesh (triangles and quads)
// into a raycast Occluder.
func OccluderFromPanelMesh(id, category string, pm *mesh.PanelMesh) (Occluder, error) {
	if pm == nil {
		return Occluder{}, ErrNilPanelMesh
	}
	nVerts := uint32(len(pm.Vertices))
	tris := make([]Triangle, 0, len(pm.Faces)*2)
	for i, f := range pm.Faces {
		if f[0] >= nVerts || f[1] >= nVerts || f[2] >= nVerts || f[3] >= nVerts {
			return Occluder{}, fmt.Errorf("fov: PanelMesh %q face %d vertex index out of bounds", id, i)
		}
		isTri := i < len(pm.FaceIsTri) && pm.FaceIsTri[i]
		v0, v1, v2, v3 := pm.Vertices[f[0]], pm.Vertices[f[1]], pm.Vertices[f[2]], pm.Vertices[f[3]]
		tris = append(tris, Triangle{V0: v0, V1: v1, V2: v2})
		if !isTri && f[3] != f[2] {
			tris = append(tris, Triangle{V0: v0, V1: v2, V2: v3})
		}
	}
	return NewOccluder(id, category, tris)
}

type prepTri struct {
	v0, e1, e2 math3d.Vec3
	bMin, bMax math3d.Vec3
	centroid   math3d.Vec3
}

type bvhNode struct {
	bMin, bMax math3d.Vec3
	left       int32 // >=0: left child index; <0: leaf (start = ^left)
	right      int32 // >=0: right child index; <0: leaf count = ^right
}

type preparedOccluder struct {
	id            string
	category      string
	transmittance float64
	bbox          math3d.BBox3
	tris          []prepTri
	nodes         []bvhNode
}

func buildOccluderBVH(tris []prepTri) []bvhNode {
	n := len(tris)
	if n == 0 {
		return nil
	}
	nodes := make([]bvhNode, 0, 2*n)
	var build func(start, end int) int32
	build = func(start, end int) int32 {
		nodeIdx := int32(len(nodes))
		nodes = append(nodes, bvhNode{})
		bMin := tris[start].bMin
		bMax := tris[start].bMax
		cMin := tris[start].centroid
		cMax := tris[start].centroid
		for i := start + 1; i < end; i++ {
			t := &tris[i]
			if t.bMin.X < bMin.X {
				bMin.X = t.bMin.X
			}
			if t.bMin.Y < bMin.Y {
				bMin.Y = t.bMin.Y
			}
			if t.bMin.Z < bMin.Z {
				bMin.Z = t.bMin.Z
			}
			if t.bMax.X > bMax.X {
				bMax.X = t.bMax.X
			}
			if t.bMax.Y > bMax.Y {
				bMax.Y = t.bMax.Y
			}
			if t.bMax.Z > bMax.Z {
				bMax.Z = t.bMax.Z
			}
			if t.centroid.X < cMin.X {
				cMin.X = t.centroid.X
			}
			if t.centroid.Y < cMin.Y {
				cMin.Y = t.centroid.Y
			}
			if t.centroid.Z < cMin.Z {
				cMin.Z = t.centroid.Z
			}
			if t.centroid.X > cMax.X {
				cMax.X = t.centroid.X
			}
			if t.centroid.Y > cMax.Y {
				cMax.Y = t.centroid.Y
			}
			if t.centroid.Z > cMax.Z {
				cMax.Z = t.centroid.Z
			}
		}
		count := end - start
		if count <= 8 {
			nodes[nodeIdx] = bvhNode{bMin: bMin, bMax: bMax, left: ^int32(start), right: ^int32(count)}
			return nodeIdx
		}
		ex, ey, ez := cMax.X-cMin.X, cMax.Y-cMin.Y, cMax.Z-cMin.Z
		axis := 0
		split := 0.5 * (cMin.X + cMax.X)
		if ey >= ex && ey >= ez {
			axis = 1
			split = 0.5 * (cMin.Y + cMax.Y)
		} else if ez >= ex && ez >= ey {
			axis = 2
			split = 0.5 * (cMin.Z + cMax.Z)
		}
		// Partition in-place around centroid midpoint.
		mid := start
		for i := start; i < end; i++ {
			var cv float64
			switch axis {
			case 0:
				cv = tris[i].centroid.X
			case 1:
				cv = tris[i].centroid.Y
			default:
				cv = tris[i].centroid.Z
			}
			if cv < split {
				tris[mid], tris[i] = tris[i], tris[mid]
				mid++
			}
		}
		if mid == start || mid == end {
			mid = start + count/2
		}
		leftIdx := build(start, mid)
		rightIdx := build(mid, end)
		nodes[nodeIdx] = bvhNode{bMin: bMin, bMax: bMax, left: leftIdx, right: rightIdx}
		return nodeIdx
	}
	build(0, n)
	return nodes
}

func validateOccluders(occs []Occluder, disks []DiskOccluder) ([]preparedOccluder, []DiskOccluder, error) {
	prepOccs := make([]preparedOccluder, len(occs))
	for i, occ := range occs {
		if !isFinite(occ.Transmittance) || occ.Transmittance < 0 || occ.Transmittance >= 1.0 {
			return nil, nil, fmt.Errorf("%w: occluder %q transmittance %.3f must be in [0, 1)", ErrNonFiniteInput, occ.ID, occ.Transmittance)
		}
		bb := math3d.EmptyBBox3()
		ptris := make([]prepTri, len(occ.Triangles))
		for j, tri := range occ.Triangles {
			if !tri.V0.IsFinite() || !tri.V1.IsFinite() || !tri.V2.IsFinite() {
				return nil, nil, fmt.Errorf("%w: occluder %q triangle %d", ErrNonFiniteInput, occ.ID, j)
			}
			bb.Expand(tri.V0)
			bb.Expand(tri.V1)
			bb.Expand(tri.V2)
			bMin := math3d.Vec3{
				X: math.Min(tri.V0.X, math.Min(tri.V1.X, tri.V2.X)),
				Y: math.Min(tri.V0.Y, math.Min(tri.V1.Y, tri.V2.Y)),
				Z: math.Min(tri.V0.Z, math.Min(tri.V1.Z, tri.V2.Z)),
			}
			bMax := math3d.Vec3{
				X: math.Max(tri.V0.X, math.Max(tri.V1.X, tri.V2.X)),
				Y: math.Max(tri.V0.Y, math.Max(tri.V1.Y, tri.V2.Y)),
				Z: math.Max(tri.V0.Z, math.Max(tri.V1.Z, tri.V2.Z)),
			}
			ptris[j] = prepTri{
				v0:   tri.V0,
				e1:   tri.V1.Sub(tri.V0),
				e2:   tri.V2.Sub(tri.V0),
				bMin: bMin,
				bMax: bMax,
				centroid: math3d.Vec3{
					X: (tri.V0.X + tri.V1.X + tri.V2.X) * (1.0 / 3.0),
					Y: (tri.V0.Y + tri.V1.Y + tri.V2.Y) * (1.0 / 3.0),
					Z: (tri.V0.Z + tri.V1.Z + tri.V2.Z) * (1.0 / 3.0),
				},
			}
		}
		cat := occ.Category
		if cat == "" {
			cat = occ.ID
		}
		var nodes []bvhNode
		if len(ptris) > 16 {
			nodes = buildOccluderBVH(ptris)
		}
		prepOccs[i] = preparedOccluder{
			id:            occ.ID,
			category:      cat,
			transmittance: occ.Transmittance,
			bbox:          bb,
			tris:          ptris,
			nodes:         nodes,
		}
	}

	prepDisks := make([]DiskOccluder, len(disks))
	for i, pd := range disks {
		if !pd.CenterCAD.IsFinite() || !pd.AxisCAD.IsFinite() ||
			!isFinite(pd.RadiusM) || !isFinite(pd.HubRadiusM) || !isFinite(pd.MeanBladeChordM) {
			return nil, nil, fmt.Errorf("%w: disk occluder %q", ErrNonFiniteInput, pd.ID)
		}
		if pd.RadiusM <= 0 || pd.HubRadiusM < 0 || pd.HubRadiusM > pd.RadiusM || pd.MeanBladeChordM < 0 {
			return nil, nil, fmt.Errorf("%w: disk occluder %q radius=%.3f hub=%.3f", ErrInvalidDisk, pd.ID, pd.RadiusM, pd.HubRadiusM)
		}
		p := pd
		if p.AxisCAD.NormSq() < 1e-12 {
			p.AxisCAD = math3d.Vec3{X: -1, Y: 0, Z: 0}
		} else {
			p.AxisCAD = p.AxisCAD.Normalized()
		}
		if p.ID == "" {
			p.ID = fmt.Sprintf("disk_occluder_%d", i)
		}
		if p.Category == "" {
			p.Category = "disk_occluder"
		}
		prepDisks[i] = p
	}
	return prepOccs, prepDisks, nil
}

// intersectRayAABB performs slab-method ray vs axis-aligned bounding-box culling over [tMin, tMax].
func intersectRayAABB(orig, dir math3d.Vec3, bb math3d.BBox3, tMin, tMax float64) bool {
	if bb.IsEmpty() {
		return false
	}
	axesO := [3]float64{orig.X, orig.Y, orig.Z}
	axesD := [3]float64{dir.X, dir.Y, dir.Z}
	axesMin := [3]float64{bb.Min.X, bb.Min.Y, bb.Min.Z}
	axesMax := [3]float64{bb.Max.X, bb.Max.Y, bb.Max.Z}

	lo, hi := tMin, tMax
	for a := 0; a < 3; a++ {
		d := axesD[a]
		if math.Abs(d) < 1e-15 {
			if axesO[a] < axesMin[a]-1e-9 || axesO[a] > axesMax[a]+1e-9 {
				return false
			}
			continue
		}
		invD := 1.0 / d
		t0 := (axesMin[a] - axesO[a]) * invD
		t1 := (axesMax[a] - axesO[a]) * invD
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		if t0 > lo {
			lo = t0
		}
		if t1 < hi {
			hi = t1
		}
		if hi < lo-1e-9 {
			return false
		}
	}
	return true
}

// intersectRayPrepTri runs two-sided Moller-Trumbore ray-triangle intersection on precomputed edges.
func intersectRayPrepTri(orig, dir math3d.Vec3, tri *prepTri, tMin, tMax float64) (float64, bool) {
	const eps = 1e-11
	pvec := dir.Cross(tri.e2)
	det := tri.e1.Dot(pvec)
	if math.Abs(det) < eps {
		return 0, false
	}
	invDet := 1.0 / det
	tvec := orig.Sub(tri.v0)
	u := tvec.Dot(pvec) * invDet
	if u < -1e-9 || u > 1.0+1e-9 {
		return 0, false
	}
	qvec := tvec.Cross(tri.e1)
	v := dir.Dot(qvec) * invDet
	if v < -1e-9 || u+v > 1.0+1e-9 {
		return 0, false
	}
	t := tri.e2.Dot(qvec) * invDet
	if t < tMin || t > tMax {
		return 0, false
	}
	return t, true
}

func intersectRayBounds(orig, dir, bMin, bMax math3d.Vec3, tMin, tMax float64) bool {
	lo, hi := tMin, tMax
	if math.Abs(dir.X) < 1e-15 {
		if orig.X < bMin.X-1e-9 || orig.X > bMax.X+1e-9 {
			return false
		}
	} else {
		inv := 1.0 / dir.X
		t0, t1 := (bMin.X-orig.X)*inv, (bMax.X-orig.X)*inv
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		if t0 > lo {
			lo = t0
		}
		if t1 < hi {
			hi = t1
		}
		if hi < lo-1e-9 {
			return false
		}
	}
	if math.Abs(dir.Y) < 1e-15 {
		if orig.Y < bMin.Y-1e-9 || orig.Y > bMax.Y+1e-9 {
			return false
		}
	} else {
		inv := 1.0 / dir.Y
		t0, t1 := (bMin.Y-orig.Y)*inv, (bMax.Y-orig.Y)*inv
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		if t0 > lo {
			lo = t0
		}
		if t1 < hi {
			hi = t1
		}
		if hi < lo-1e-9 {
			return false
		}
	}
	if math.Abs(dir.Z) < 1e-15 {
		if orig.Z < bMin.Z-1e-9 || orig.Z > bMax.Z+1e-9 {
			return false
		}
	} else {
		inv := 1.0 / dir.Z
		t0, t1 := (bMin.Z-orig.Z)*inv, (bMax.Z-orig.Z)*inv
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		if t0 > lo {
			lo = t0
		}
		if t1 < hi {
			hi = t1
		}
		if hi < lo-1e-9 {
			return false
		}
	}
	return true
}

// traceRay finds the closest intersection (or cumulative blockage) along orig + t*dir for t in [tMin, tMax].
func traceRay(orig, dir math3d.Vec3, tMin, tMax float64, occs []preparedOccluder, disks []DiskOccluder) RayHit {
	bestT := tMax
	var best RayHit
	best.Transmittance = 1.0

	for i := range occs {
		occ := &occs[i]
		if !intersectRayAABB(orig, dir, occ.bbox, tMin, bestT) {
			continue
		}
		if len(occ.nodes) == 0 {
			for j := range occ.tris {
				if t, ok := intersectRayPrepTri(orig, dir, &occ.tris[j], tMin, bestT); ok {
					bestT = t
					best = RayHit{
						Hit:           true,
						DistanceM:     t,
						PointCAD:      orig.Add(dir.Scale(t)),
						OccluderID:    occ.id,
						Category:      occ.category,
						Transmittance: occ.transmittance,
					}
				}
			}
			continue
		}
		var stack [64]int32
		sp := 1
		stack[0] = 0
		for sp > 0 {
			sp--
			nd := &occ.nodes[stack[sp]]
			if !intersectRayBounds(orig, dir, nd.bMin, nd.bMax, tMin, bestT) {
				continue
			}
			if nd.left < 0 {
				start := int(^nd.left)
				end := start + int(^nd.right)
				for j := start; j < end; j++ {
					if t, ok := intersectRayPrepTri(orig, dir, &occ.tris[j], tMin, bestT); ok {
						bestT = t
						best = RayHit{
							Hit:           true,
							DistanceM:     t,
							PointCAD:      orig.Add(dir.Scale(t)),
							OccluderID:    occ.id,
							Category:      occ.category,
							Transmittance: occ.transmittance,
						}
					}
				}
			} else if sp+2 <= len(stack) {
				stack[sp] = nd.right
				stack[sp+1] = nd.left
				sp += 2
			}
		}
	}

	for i := range disks {
		pd := &disks[i]
		denom := dir.Dot(pd.AxisCAD)
		if math.Abs(denom) < 1e-12 {
			continue
		}
		t := pd.CenterCAD.Sub(orig).Dot(pd.AxisCAD) / denom
		if t < tMin || t > bestT {
			continue
		}
		pt := orig.Add(dir.Scale(t))
		radial := pt.Sub(pd.CenterCAD)
		// Project onto disk plane for exact radial check.
		radialInPlane := radial.Sub(pd.AxisCAD.Scale(radial.Dot(pd.AxisCAD)))
		r := radialInPlane.Norm()
		if r > pd.RadiusM {
			continue
		}
		trans := 0.0
		if r > pd.HubRadiusM && !pd.OpaqueSweptDisk && pd.NumBlades > 0 && pd.MeanBladeChordM > 0 {
			cosInc := math.Max(0.15, math.Abs(denom))
			solidity := (float64(pd.NumBlades) * pd.MeanBladeChordM) / (2.0 * math.Pi * math.Max(1e-3, r) * cosInc)
			if solidity < 1.0 {
				trans = 1.0 - solidity
			}
		}
		bestT = t
		best = RayHit{
			Hit:           true,
			DistanceM:     t,
			PointCAD:      pt,
			OccluderID:    pd.ID,
			Category:      pd.Category,
			Transmittance: trans,
		}
	}
	return best
}

// dirFromAzElCAD maps spherical operator/sensor angles (azRad, elRad) to a unit direction
// in standard CAD coordinates (+X aft, +Y right, +Z up):
//   - az = 0, el = 0   -> (-1,  0,  0) straight forward
//   - az = +pi/2, el=0 -> ( 0, +1,  0) right (+Y)
//   - az = 0, el > 0   -> upward (+Z), el < 0 -> downward (-Z)
func dirFromAzElCAD(azRad, elRad float64) math3d.Vec3 {
	ce, se := math.Cos(elRad), math.Sin(elRad)
	return math3d.Vec3{
		X: -ce * math.Cos(azRad),
		Y: ce * math.Sin(azRad),
		Z: se,
	}
}

// sensorBasisCAD constructs the orthonormal sensor frame (boresight, right, up) in CAD coordinates
// for gimbal angles (panDeg, tiltDeg, rollDeg).
func sensorBasisCAD(panDeg, tiltDeg, rollDeg float64) (boresight, right, up math3d.Vec3) {
	pan := panDeg * math.Pi / 180.0
	tilt := tiltDeg * math.Pi / 180.0
	roll := rollDeg * math.Pi / 180.0

	boresight = dirFromAzElCAD(pan, tilt).Normalized()
	// Horizontal right vector at zero roll: d/d(pan) at el=0 -> (sin(pan), cos(pan), 0).
	right0 := math3d.Vec3{X: math.Sin(pan), Y: math.Cos(pan), Z: 0}.Normalized()
	up0 := right0.Cross(boresight).Normalized()
	// Note: in CAD (+X aft, +Y right, +Z up), forward=(-1,0,0), right0=(0,1,0):
	// boresight x right0 = (-1,0,0) x (0,1,0) = (0,0,-1), so right0 x boresight = (0,0,+1) (+Z up!).
	cr, sr := math.Cos(roll), math.Sin(roll)
	right = right0.Scale(cr).Add(up0.Scale(sr)).Normalized()
	up = up0.Scale(cr).Sub(right0.Scale(sr)).Normalized()
	return boresight, right, up
}
