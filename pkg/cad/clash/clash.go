// Package clash provides a shared, deterministic, pure-Go 3D assembly
// interference and clearance checker for Gongjang CAD/EDA applications.
// It pairs broad-phase AABB overlap/clearance culling with exact narrow-phase
// triangle-triangle intersection and closest-point distance queries.
package clash

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/cad/stepimport"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

const (
	// SeverityIntersection indicates hard geometric overlap between two items.
	SeverityIntersection = "INTERSECTION"
	// SeverityClearance indicates separation below the required minimum clearance.
	SeverityClearance = "CLEARANCE"
)

// AssemblyItem represents one solid or sub-assembly in meters for clash analysis.
type AssemblyItem struct {
	ID        string
	Name      string
	BoundsMin [3]float64
	BoundsMax [3]float64
	Meshes    []*scene.MeshBuffer
}

// ClashFinding describes a single interference or clearance violation between two items.
type ClashFinding struct {
	Severity     string     `json:"severity"`
	ItemA        string     `json:"item_a"`
	ItemB        string     `json:"item_b"`
	PenetrationM float64    `json:"penetration_m,omitempty"`
	GapM         float64    `json:"gap_m,omitempty"`
	ContactPoint [3]float64 `json:"contact_point"`
}

// ClashReport summarizes an assembly-wide interference and clearance check.
type ClashReport struct {
	Passed            bool           `json:"passed"`
	ItemCount         int            `json:"item_count"`
	PairsChecked      int            `json:"pairs_checked"`
	BroadPhaseHits    int            `json:"broad_phase_hits"`
	MinClearanceMM    float64        `json:"min_clearance_mm"`
	IntersectionCount int            `json:"intersection_count"`
	ClearanceCount    int            `json:"clearance_count"`
	Findings          []ClashFinding `json:"findings,omitempty"`
}

// FromImportedModel converts a stepimport.ImportedModel into a meter-scaled
// AssemblyItem ready for CheckAssemblyClash.
func FromImportedModel(id, name string, m *stepimport.ImportedModel) AssemblyItem {
	item := AssemblyItem{ID: id, Name: name}
	if m == nil {
		return item
	}
	scale := m.UnitScaleToMeters
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1.0
	}
	if m.HasBounds {
		item.BoundsMin = [3]float64{
			m.BoundsMin.X * scale,
			m.BoundsMin.Y * scale,
			m.BoundsMin.Z * scale,
		}
		item.BoundsMax = [3]float64{
			m.BoundsMax.X * scale,
			m.BoundsMax.Y * scale,
			m.BoundsMax.Z * scale,
		}
	}
	if len(m.MeshBuffers) == 0 {
		return item
	}
	if math.Abs(scale-1.0) <= 1e-12 {
		item.Meshes = m.MeshBuffers
		return item
	}
	scaled := make([]*scene.MeshBuffer, 0, len(m.MeshBuffers))
	fScale := float32(scale)
	for _, mb := range m.MeshBuffers {
		if mb == nil {
			continue
		}
		cp := &scene.MeshBuffer{
			RevisionID:  mb.RevisionID,
			Positions:   make([]float32, len(mb.Positions)),
			Normals:     append([]float32(nil), mb.Normals...),
			Indices:     append([]uint32(nil), mb.Indices...),
			ComponentID: append([]uint32(nil), mb.ComponentID...),
			PanelID:     append([]uint32(nil), mb.PanelID...),
		}
		for i, v := range mb.Positions {
			cp.Positions[i] = v * fScale
		}
		cp.ComputeBBox()
		scaled = append(scaled, cp)
	}
	item.Meshes = scaled
	return item
}

type tri3 struct {
	a, b, c [3]float64
	bMin    [3]float64
	bMax    [3]float64
}

type preparedItem struct {
	id   string
	bMin [3]float64
	bMax [3]float64
	tris []tri3
}

// CheckAssemblyClash performs broad-phase AABB culling and narrow-phase
// triangle-triangle interference/clearance checks across all pairs of items.
// Coordinates on items are in meters; minClearanceMM is in millimeters.
func CheckAssemblyClash(items []AssemblyItem, minClearanceMM float64) (*ClashReport, error) {
	if math.IsNaN(minClearanceMM) || math.IsInf(minClearanceMM, 0) || minClearanceMM < 0 {
		return nil, fmt.Errorf("clash: invalid minClearanceMM %v", minClearanceMM)
	}
	minClearanceM := minClearanceMM / 1000.0

	prepared := make([]preparedItem, len(items))
	for i, it := range items {
		id := it.ID
		if id == "" {
			id = it.Name
		}
		if id == "" {
			id = fmt.Sprintf("item_%d", i)
		}
		bMin, bMax, tris, err := prepareItem(it)
		if err != nil {
			return nil, fmt.Errorf("clash: item %q: %w", id, err)
		}
		prepared[i] = preparedItem{id: id, bMin: bMin, bMax: bMax, tris: tris}
	}

	rep := &ClashReport{
		ItemCount:      len(items),
		MinClearanceMM: minClearanceMM,
	}

	const eps = 1e-12
	for i := 0; i < len(prepared); i++ {
		for j := i + 1; j < len(prepared); j++ {
			rep.PairsChecked++
			a := &prepared[i]
			b := &prepared[j]

			gap, contact := aabbGapAndContact(a.bMin, a.bMax, b.bMin, b.bMax)
			if gap > minClearanceM+eps {
				continue
			}
			rep.BroadPhaseHits++

			itemA, itemB := a.id, b.id
			if itemA > itemB {
				itemA, itemB = itemB, itemA
			}

			if len(a.tris) > 0 && len(b.tris) > 0 {
				hit, pen, dist, pt := narrowPhaseMeshPair(a.tris, b.tris, minClearanceM)
				if hit {
					if pen <= 0 {
						pen = aabbOverlapDepth(a.bMin, a.bMax, b.bMin, b.bMax)
					}
					rep.IntersectionCount++
					rep.Findings = append(rep.Findings, ClashFinding{
						Severity:     SeverityIntersection,
						ItemA:        itemA,
						ItemB:        itemB,
						PenetrationM: pen,
						ContactPoint: pt,
					})
				} else if dist < minClearanceM-eps {
					rep.ClearanceCount++
					rep.Findings = append(rep.Findings, ClashFinding{
						Severity:     SeverityClearance,
						ItemA:        itemA,
						ItemB:        itemB,
						GapM:         dist,
						ContactPoint: pt,
					})
				}
				continue
			}

			// AABB fallback when one or both items do not carry triangle meshes.
			if gap <= eps {
				pen := aabbOverlapDepth(a.bMin, a.bMax, b.bMin, b.bMax)
				rep.IntersectionCount++
				rep.Findings = append(rep.Findings, ClashFinding{
					Severity:     SeverityIntersection,
					ItemA:        itemA,
					ItemB:        itemB,
					PenetrationM: pen,
					ContactPoint: contact,
				})
			} else if gap < minClearanceM-eps {
				rep.ClearanceCount++
				rep.Findings = append(rep.Findings, ClashFinding{
					Severity:     SeverityClearance,
					ItemA:        itemA,
					ItemB:        itemB,
					GapM:         gap,
					ContactPoint: contact,
				})
			}
		}
	}

	sort.Slice(rep.Findings, func(i, j int) bool {
		fi, fj := rep.Findings[i], rep.Findings[j]
		if fi.Severity != fj.Severity {
			return fi.Severity == SeverityIntersection
		}
		if fi.ItemA != fj.ItemA {
			return fi.ItemA < fj.ItemA
		}
		return fi.ItemB < fj.ItemB
	})
	rep.Passed = len(rep.Findings) == 0
	return rep, nil
}

func prepareItem(it AssemblyItem) ([3]float64, [3]float64, []tri3, error) {
	var tris []tri3
	meshBBox := math3d.EmptyBBox3()
	for _, mb := range it.Meshes {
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
			if !finiteVec(a) || !finiteVec(b) || !finiteVec(c) {
				return [3]float64{}, [3]float64{}, nil, errors.New("non-finite mesh vertex")
			}
			tbMin := [3]float64{min3(a[0], b[0], c[0]), min3(a[1], b[1], c[1]), min3(a[2], b[2], c[2])}
			tbMax := [3]float64{max3(a[0], b[0], c[0]), max3(a[1], b[1], c[1]), max3(a[2], b[2], c[2])}
			tris = append(tris, tri3{a: a, b: b, c: c, bMin: tbMin, bMax: tbMax})
			meshBBox.Expand(math3d.Vec3{X: a[0], Y: a[1], Z: a[2]})
			meshBBox.Expand(math3d.Vec3{X: b[0], Y: b[1], Z: b[2]})
			meshBBox.Expand(math3d.Vec3{X: c[0], Y: c[1], Z: c[2]})
		}
	}

	bMin, bMax := it.BoundsMin, it.BoundsMax
	if bMin == ([3]float64{}) && bMax == ([3]float64{}) && !meshBBox.IsEmpty() {
		bMin = [3]float64{meshBBox.Min.X, meshBBox.Min.Y, meshBBox.Min.Z}
		bMax = [3]float64{meshBBox.Max.X, meshBBox.Max.Y, meshBBox.Max.Z}
	}
	if !finiteVec(bMin) || !finiteVec(bMax) {
		return [3]float64{}, [3]float64{}, nil, errors.New("non-finite bounds")
	}
	for k := 0; k < 3; k++ {
		if bMin[k] > bMax[k] {
			return [3]float64{}, [3]float64{}, nil, fmt.Errorf("inverted bounds on axis %d: %g > %g", k, bMin[k], bMax[k])
		}
	}
	return bMin, bMax, tris, nil
}

func narrowPhaseMeshPair(trisA, trisB []tri3, minClearanceM float64) (intersect bool, penM, minDist float64, contact [3]float64) {
	minDist = math.Inf(1)
	cutoff := minClearanceM + 1e-12
	cutoffSq := cutoff * cutoff
	minDistSq := cutoffSq

	for i := range trisA {
		ta := &trisA[i]
		for j := range trisB {
			tb := &trisB[j]
			dSq := aabbDistSq(ta.bMin, ta.bMax, tb.bMin, tb.bMax)
			if dSq > cutoffSq {
				continue
			}
			if dSq <= 1e-18 {
				if hit, pt := triTriIntersect(ta.a, ta.b, ta.c, tb.a, tb.b, tb.c); hit {
					ov := aabbOverlapDepth(ta.bMin, ta.bMax, tb.bMin, tb.bMax)
					if ov < 1e-6 {
						ov = 1e-6
					}
					return true, ov, 0, pt
				}
			} else if dSq >= minDistSq {
				continue
			}
			d, pt := triTriClosestDist(ta.a, ta.b, ta.c, tb.a, tb.b, tb.c)
			if d < minDist {
				minDist = d
				if sq := d * d; sq < minDistSq {
					minDistSq = sq
				}
				contact = pt
			}
		}
	}
	return false, 0, minDist, contact
}

func aabbDistSq(aMin, aMax, bMin, bMax [3]float64) float64 {
	var sum float64
	for k := 0; k < 3; k++ {
		var d float64
		if aMax[k] < bMin[k] {
			d = bMin[k] - aMax[k]
		} else if bMax[k] < aMin[k] {
			d = aMin[k] - bMax[k]
		}
		sum += d * d
	}
	return sum
}

func aabbGapAndContact(aMin, aMax, bMin, bMax [3]float64) (float64, [3]float64) {
	var sum float64
	var contact [3]float64
	for k := 0; k < 3; k++ {
		if aMax[k] < bMin[k] {
			d := bMin[k] - aMax[k]
			sum += d * d
			contact[k] = 0.5 * (aMax[k] + bMin[k])
		} else if bMax[k] < aMin[k] {
			d := aMin[k] - bMax[k]
			sum += d * d
			contact[k] = 0.5 * (bMax[k] + aMin[k])
		} else {
			lo := math.Max(aMin[k], bMin[k])
			hi := math.Min(aMax[k], bMax[k])
			contact[k] = 0.5 * (lo + hi)
		}
	}
	return math.Sqrt(sum), contact
}

func aabbOverlapDepth(aMin, aMax, bMin, bMax [3]float64) float64 {
	minOv := math.Inf(1)
	for k := 0; k < 3; k++ {
		ov := math.Min(aMax[k], bMax[k]) - math.Max(aMin[k], bMin[k])
		if ov < 0 {
			return 0
		}
		if ov < minOv {
			minOv = ov
		}
	}
	if math.IsInf(minOv, 0) {
		return 0
	}
	return minOv
}

// triTriIntersect tests whether two 3D triangles intersect (piercing, edge-face,
// or coplanar overlap) and returns a representative contact point.
func triTriIntersect(a0, a1, a2, b0, b1, b2 [3]float64) (bool, [3]float64) {
	edgesA := [3][2][3]float64{{a0, a1}, {a1, a2}, {a2, a0}}
	for _, e := range edgesA {
		if hit, pt := segTriIntersect(e[0], e[1], b0, b1, b2); hit {
			return true, pt
		}
	}
	edgesB := [3][2][3]float64{{b0, b1}, {b1, b2}, {b2, b0}}
	for _, e := range edgesB {
		if hit, pt := segTriIntersect(e[0], e[1], a0, a1, a2); hit {
			return true, pt
		}
	}
	// Coplanar containment check: vertex of A inside B or vertex of B inside A.
	for _, p := range [3][3]float64{a0, a1, a2} {
		d, cp := pointTriDist(p, b0, b1, b2)
		if d <= 1e-9 {
			return true, cp
		}
	}
	for _, p := range [3][3]float64{b0, b1, b2} {
		d, cp := pointTriDist(p, a0, a1, a2)
		if d <= 1e-9 {
			return true, cp
		}
	}
	return false, [3]float64{}
}

// segTriIntersect performs a Möller-Trumbore segment-vs-triangle test (t in [0,1]).
func segTriIntersect(p0, p1, v0, v1, v2 [3]float64) (bool, [3]float64) {
	dir := sub3(p1, p0)
	e1 := sub3(v1, v0)
	e2 := sub3(v2, v0)
	h := cross3(dir, e2)
	det := dot3(e1, h)
	if math.Abs(det) < 1e-12 {
		return false, [3]float64{}
	}
	invDet := 1.0 / det
	s := sub3(p0, v0)
	u := dot3(s, h) * invDet
	if u < -1e-9 || u > 1.0+1e-9 {
		return false, [3]float64{}
	}
	q := cross3(s, e1)
	v := dot3(dir, q) * invDet
	if v < -1e-9 || u+v > 1.0+1e-9 {
		return false, [3]float64{}
	}
	t := dot3(e2, q) * invDet
	if t < -1e-9 || t > 1.0+1e-9 {
		return false, [3]float64{}
	}
	return true, [3]float64{p0[0] + dir[0]*t, p0[1] + dir[1]*t, p0[2] + dir[2]*t}
}

func triTriClosestDist(a0, a1, a2, b0, b1, b2 [3]float64) (float64, [3]float64) {
	bestD := math.Inf(1)
	var bestPt [3]float64
	update := func(p, q [3]float64, d float64) {
		if d < bestD {
			bestD = d
			bestPt = [3]float64{0.5 * (p[0] + q[0]), 0.5 * (p[1] + q[1]), 0.5 * (p[2] + q[2])}
		}
	}
	for _, p := range [3][3]float64{a0, a1, a2} {
		d, cp := pointTriDist(p, b0, b1, b2)
		update(p, cp, d)
	}
	for _, p := range [3][3]float64{b0, b1, b2} {
		d, cp := pointTriDist(p, a0, a1, a2)
		update(cp, p, d)
	}
	edgesA := [3][2][3]float64{{a0, a1}, {a1, a2}, {a2, a0}}
	edgesB := [3][2][3]float64{{b0, b1}, {b1, b2}, {b2, b0}}
	for _, ea := range edgesA {
		for _, eb := range edgesB {
			d, ca, cb := segSegClosest(ea[0], ea[1], eb[0], eb[1])
			update(ca, cb, d)
		}
	}
	return bestD, bestPt
}

func pointSegDist(p, s0, s1 [3]float64) (float64, [3]float64) {
	d := sub3(s1, s0)
	lenSq := dot3(d, d)
	if lenSq <= 1e-28 {
		return dist3(p, s0), s0
	}
	t := clamp01(dot3(sub3(p, s0), d) / lenSq)
	cp := addScaled3(s0, d, t)
	return dist3(p, cp), cp
}

func pointDegenerateTriDist(p, a, b, c [3]float64) (float64, [3]float64) {
	bestD, bestCP := pointSegDist(p, a, b)
	if d, cp := pointSegDist(p, b, c); d < bestD {
		bestD, bestCP = d, cp
	}
	if d, cp := pointSegDist(p, c, a); d < bestD {
		bestD, bestCP = d, cp
	}
	return bestD, bestCP
}

func pointTriDist(p, a, b, c [3]float64) (float64, [3]float64) {
	ab := sub3(b, a)
	ac := sub3(c, a)
	n := cross3(ab, ac)
	if dot3(n, n) <= 1e-28 {
		return pointDegenerateTriDist(p, a, b, c)
	}
	ap := sub3(p, a)
	d1 := dot3(ab, ap)
	d2 := dot3(ac, ap)
	if d1 <= 0 && d2 <= 0 {
		return dist3(p, a), a
	}
	bp := sub3(p, b)
	d3 := dot3(ab, bp)
	d4 := dot3(ac, bp)
	if d3 >= 0 && d4 <= d3 {
		return dist3(p, b), b
	}
	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		if d1 == d3 {
			return dist3(p, a), a
		}
		v := d1 / (d1 - d3)
		cp := addScaled3(a, ab, v)
		return dist3(p, cp), cp
	}
	cpVec := sub3(p, c)
	d5 := dot3(ab, cpVec)
	d6 := dot3(ac, cpVec)
	if d6 >= 0 && d5 <= d6 {
		return dist3(p, c), c
	}
	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		if d2 == d6 {
			return dist3(p, a), a
		}
		w := d2 / (d2 - d6)
		cp := addScaled3(a, ac, w)
		return dist3(p, cp), cp
	}
	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		denEdge := (d4 - d3) + (d5 - d6)
		if denEdge == 0 {
			return dist3(p, b), b
		}
		w := (d4 - d3) / denEdge
		cp := addScaled3(b, sub3(c, b), w)
		return dist3(p, cp), cp
	}
	sumBary := va + vb + vc
	if sumBary == 0 {
		return pointDegenerateTriDist(p, a, b, c)
	}
	denom := 1.0 / sumBary
	v := vb * denom
	w := vc * denom
	cp := [3]float64{
		a[0] + ab[0]*v + ac[0]*w,
		a[1] + ab[1]*v + ac[1]*w,
		a[2] + ab[2]*v + ac[2]*w,
	}
	return dist3(p, cp), cp
}

func segSegClosest(p1, q1, p2, q2 [3]float64) (float64, [3]float64, [3]float64) {
	d1 := sub3(q1, p1)
	d2 := sub3(q2, p2)
	r := sub3(p1, p2)
	a := dot3(d1, d1)
	e := dot3(d2, d2)
	f := dot3(d2, r)
	var s, t float64
	if a <= 1e-14 && e <= 1e-14 {
		return dist3(p1, p2), p1, p2
	}
	if a <= 1e-14 {
		t = clamp01(f / e)
	} else {
		c := dot3(d1, r)
		if e <= 1e-14 {
			s = clamp01(-c / a)
		} else {
			b := dot3(d1, d2)
			denom := a*e - b*b
			if denom != 0 {
				s = clamp01((b*f - c*e) / denom)
			}
			t = (b*s + f) / e
			if t < 0 {
				t = 0
				s = clamp01(-c / a)
			} else if t > 1 {
				t = 1
				s = clamp01((b - c) / a)
			}
		}
	}
	c1 := addScaled3(p1, d1, s)
	c2 := addScaled3(p2, d2, t)
	return dist3(c1, c2), c1, c2
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func finiteVec(v [3]float64) bool {
	return !math.IsNaN(v[0]) && !math.IsInf(v[0], 0) &&
		!math.IsNaN(v[1]) && !math.IsInf(v[1], 0) &&
		!math.IsNaN(v[2]) && !math.IsInf(v[2], 0)
}

func sub3(a, b [3]float64) [3]float64 { return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func addScaled3(a, d [3]float64, s float64) [3]float64 {
	return [3]float64{a[0] + d[0]*s, a[1] + d[1]*s, a[2] + d[2]*s}
}
func dot3(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func dist3(a, b [3]float64) float64 {
	dx, dy, dz := a[0]-b[0], a[1]-b[1], a[2]-b[2]
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}
func min3(a, b, c float64) float64 { return math.Min(a, math.Min(b, c)) }
func max3(a, b, c float64) float64 { return math.Max(a, math.Max(b, c)) }
