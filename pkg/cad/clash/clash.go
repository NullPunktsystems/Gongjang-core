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
	id         string
	item       AssemblyItem
	bMin       [3]float64
	bMax       [3]float64
	hasMeshes  bool
	trisLoaded bool
	tris       []tri3
}

func (p *preparedItem) ensureTris() []tri3 {
	if p.trisLoaded {
		return p.tris
	}
	p.trisLoaded = true
	if !p.hasMeshes {
		return nil
	}
	totalTris := 0
	for _, mb := range p.item.Meshes {
		if mb != nil {
			totalTris += len(mb.Indices) / 3
		}
	}
	if totalTris == 0 {
		return nil
	}
	tris := make([]tri3, 0, totalTris)
	for _, mb := range p.item.Meshes {
		if mb == nil {
			continue
		}
		pos := mb.Positions
		idx := mb.Indices
		nVerts := len(pos) / 3
		for t := 0; t+2 < len(idx); t += 3 {
			i0, i1, i2 := int(idx[t]), int(idx[t+1]), int(idx[t+2])
			if i0 < 0 || i1 < 0 || i2 < 0 || i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
				continue
			}
			a := [3]float64{float64(pos[i0*3]), float64(pos[i0*3+1]), float64(pos[i0*3+2])}
			b := [3]float64{float64(pos[i1*3]), float64(pos[i1*3+1]), float64(pos[i1*3+2])}
			c := [3]float64{float64(pos[i2*3]), float64(pos[i2*3+1]), float64(pos[i2*3+2])}
			tbMin := [3]float64{min3(a[0], b[0], c[0]), min3(a[1], b[1], c[1]), min3(a[2], b[2], c[2])}
			tbMax := [3]float64{max3(a[0], b[0], c[0]), max3(a[1], b[1], c[1]), max3(a[2], b[2], c[2])}
			tris = append(tris, tri3{a: a, b: b, c: c, bMin: tbMin, bMax: tbMax})
		}
	}
	p.tris = tris
	return tris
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
		bMin, bMax, hasMeshes, err := prepareItemBounds(it)
		if err != nil {
			return nil, fmt.Errorf("clash: item %q: %w", id, err)
		}
		prepared[i] = preparedItem{id: id, item: it, bMin: bMin, bMax: bMax, hasMeshes: hasMeshes}
	}

	rep := &ClashReport{
		ItemCount:      len(items),
		MinClearanceMM: minClearanceMM,
	}

	const eps = 1e-12
	var scratch clashScratch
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

			if a.hasMeshes && b.hasMeshes {
				trisA := a.ensureTris()
				trisB := b.ensureTris()
				if len(trisA) > 0 && len(trisB) > 0 {
					hit, pen, dist, pt := scratch.narrowPhaseMeshPair(trisA, a.bMin, a.bMax, trisB, b.bMin, b.bMax, minClearanceM)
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

func prepareItemBounds(it AssemblyItem) ([3]float64, [3]float64, bool, error) {
	meshBBox := math3d.EmptyBBox3()
	hasTris := false
	for _, mb := range it.Meshes {
		if mb == nil {
			continue
		}
		pos := mb.Positions
		idx := mb.Indices
		nVerts := len(pos) / 3
		for t := 0; t+2 < len(idx); t += 3 {
			i0, i1, i2 := int(idx[t]), int(idx[t+1]), int(idx[t+2])
			if i0 < 0 || i1 < 0 || i2 < 0 || i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
				continue
			}
			a := [3]float64{float64(pos[i0*3]), float64(pos[i0*3+1]), float64(pos[i0*3+2])}
			b := [3]float64{float64(pos[i1*3]), float64(pos[i1*3+1]), float64(pos[i1*3+2])}
			c := [3]float64{float64(pos[i2*3]), float64(pos[i2*3+1]), float64(pos[i2*3+2])}
			if !finiteVec(a) || !finiteVec(b) || !finiteVec(c) {
				return [3]float64{}, [3]float64{}, false, errors.New("non-finite mesh vertex")
			}
			hasTris = true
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
		return [3]float64{}, [3]float64{}, false, errors.New("non-finite bounds")
	}
	for k := 0; k < 3; k++ {
		if bMin[k] > bMax[k] {
			return [3]float64{}, [3]float64{}, false, fmt.Errorf("inverted bounds on axis %d: %g > %g", k, bMin[k], bMax[k])
		}
	}
	return bMin, bMax, hasTris, nil
}

type clashBVHNode struct {
	bMin  [3]float64
	bMax  [3]float64
	left  int32 // >=0: left child index; <0: leaf with start = ^left
	right int32 // if internal: right child index; if leaf: count
}

type clashScratch struct {
	candA []int32
	candB []int32
	nodes []clashBVHNode
	stack [64]int32
}

func (sc *clashScratch) buildBVHRange(tris []tri3, start, end, depth int) int32 {
	nodeIdx := int32(len(sc.nodes))
	sc.nodes = append(sc.nodes, clashBVHNode{})
	first := &tris[sc.candB[start]]
	bMin := first.bMin
	bMax := first.bMax
	for i := start + 1; i < end; i++ {
		t := &tris[sc.candB[i]]
		for k := 0; k < 3; k++ {
			if t.bMin[k] < bMin[k] {
				bMin[k] = t.bMin[k]
			}
			if t.bMax[k] > bMax[k] {
				bMax[k] = t.bMax[k]
			}
		}
	}
	count := end - start
	if count <= 8 || depth >= 28 {
		sc.nodes[nodeIdx] = clashBVHNode{
			bMin:  bMin,
			bMax:  bMax,
			left:  ^int32(start),
			right: int32(count),
		}
		return nodeIdx
	}
	// Split along longest AABB axis at midpoint of centroids.
	axis := 0
	ext0 := bMax[0] - bMin[0]
	ext1 := bMax[1] - bMin[1]
	ext2 := bMax[2] - bMin[2]
	if ext1 > ext0 {
		axis = 1
		ext0 = ext1
	}
	if ext2 > ext0 {
		axis = 2
	}
	midVal := 0.5 * (bMin[axis] + bMax[axis])
	l, r := start, end-1
	for l <= r {
		t := &tris[sc.candB[l]]
		c := 0.5 * (t.bMin[axis] + t.bMax[axis])
		if c < midVal {
			l++
		} else {
			sc.candB[l], sc.candB[r] = sc.candB[r], sc.candB[l]
			r--
		}
	}
	mid := l
	if mid == start || mid == end {
		mid = start + count/2
	}
	leftChild := sc.buildBVHRange(tris, start, mid, depth+1)
	rightChild := sc.buildBVHRange(tris, mid, end, depth+1)
	sc.nodes[nodeIdx] = clashBVHNode{
		bMin:  bMin,
		bMax:  bMax,
		left:  leftChild,
		right: rightChild,
	}
	return nodeIdx
}

func (sc *clashScratch) narrowPhaseMeshPair(
	trisA []tri3, aMin, aMax [3]float64,
	trisB []tri3, bMin, bMax [3]float64,
	minClearanceM float64,
) (intersect bool, penM, minDist float64, contact [3]float64) {
	bestDistSq := math.Inf(1)
	cutoff := minClearanceM + 1e-12
	cutoffSq := cutoff * cutoff
	minDistSq := cutoffSq

	// Filter each mesh to triangles within cutoff of the partner's AABB.
	sc.candA = sc.candA[:0]
	for i := range trisA {
		if aabbDistSq(trisA[i].bMin, trisA[i].bMax, bMin, bMax) <= cutoffSq {
			sc.candA = append(sc.candA, int32(i))
		}
	}
	if len(sc.candA) == 0 {
		return false, 0, math.Inf(1), contact
	}
	sc.candB = sc.candB[:0]
	for j := range trisB {
		if aabbDistSq(trisB[j].bMin, trisB[j].bMax, aMin, aMax) <= cutoffSq {
			sc.candB = append(sc.candB, int32(j))
		}
	}
	if len(sc.candB) == 0 {
		return false, 0, math.Inf(1), contact
	}

	// Small candidate sets: direct tight scan without BVH build overhead.
	if len(sc.candA)*len(sc.candB) <= 256 || (len(sc.candA) <= 16 && len(sc.candB) <= 16) {
		for _, ia := range sc.candA {
			ta := &trisA[ia]
			for _, ib := range sc.candB {
				tb := &trisB[ib]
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
				tdSq, pt := triTriClosestDistSq(ta.a, ta.b, ta.c, tb.a, tb.b, tb.c)
				if tdSq < bestDistSq {
					bestDistSq = tdSq
					if tdSq < minDistSq {
						minDistSq = tdSq
					}
					contact = pt
				}
			}
		}
		if math.IsInf(bestDistSq, 1) {
			return false, 0, math.Inf(1), contact
		}
		return false, 0, math.Sqrt(bestDistSq), contact
	}

	// Build flat BVH over the larger candidate set so traversal cost is O(min * log(max)).
	if len(sc.candA) > len(sc.candB) {
		trisA, trisB = trisB, trisA
		sc.candA, sc.candB = sc.candB, sc.candA
	}
	sc.nodes = sc.nodes[:0]
	root := sc.buildBVHRange(trisB, 0, len(sc.candB), 0)
	for _, ia := range sc.candA {
		ta := &trisA[ia]
		sp := 1
		sc.stack[0] = root
		for sp > 0 {
			sp--
			n := &sc.nodes[sc.stack[sp]]
			ndSq := aabbDistSq(ta.bMin, ta.bMax, n.bMin, n.bMax)
			if ndSq > cutoffSq || (ndSq > 1e-18 && ndSq >= minDistSq) {
				continue
			}
			if n.left < 0 {
				start := int(^n.left)
				end := start + int(n.right)
				for k := start; k < end; k++ {
					tb := &trisB[sc.candB[k]]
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
					tdSq, pt := triTriClosestDistSq(ta.a, ta.b, ta.c, tb.a, tb.b, tb.c)
					if tdSq < bestDistSq {
						bestDistSq = tdSq
						if tdSq < minDistSq {
							minDistSq = tdSq
						}
						contact = pt
					}
				}
				continue
			}
			if sp+2 <= len(sc.stack) {
				sc.stack[sp] = n.right
				sc.stack[sp+1] = n.left
				sp += 2
			}
		}
	}
	if math.IsInf(bestDistSq, 1) {
		return false, 0, math.Inf(1), contact
	}
	return false, 0, math.Sqrt(bestDistSq), contact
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
	var dx, dy, dz float64
	if aMax[0] < bMin[0] {
		dx = bMin[0] - aMax[0]
	} else if bMax[0] < aMin[0] {
		dx = aMin[0] - bMax[0]
	}
	if aMax[1] < bMin[1] {
		dy = bMin[1] - aMax[1]
	} else if bMax[1] < aMin[1] {
		dy = aMin[1] - bMax[1]
	}
	if aMax[2] < bMin[2] {
		dz = bMin[2] - aMax[2]
	} else if bMax[2] < aMin[2] {
		dz = aMin[2] - bMax[2]
	}
	return dx*dx + dy*dy + dz*dz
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
// coplanar vertex containment, or coplanar edge-edge crossing) and returns a
// representative contact point.
func triTriIntersect(a0, a1, a2, b0, b1, b2 [3]float64) (bool, [3]float64) {
	e1B := sub3(b1, b0)
	e2B := sub3(b2, b0)
	if hit, pt := segTriIntersectEdges(a0, a1, b0, e1B, e2B); hit {
		return true, pt
	}
	if hit, pt := segTriIntersectEdges(a1, a2, b0, e1B, e2B); hit {
		return true, pt
	}
	if hit, pt := segTriIntersectEdges(a2, a0, b0, e1B, e2B); hit {
		return true, pt
	}
	e1A := sub3(a1, a0)
	e2A := sub3(a2, a0)
	if hit, pt := segTriIntersectEdges(b0, b1, a0, e1A, e2A); hit {
		return true, pt
	}
	if hit, pt := segTriIntersectEdges(b1, b2, a0, e1A, e2A); hit {
		return true, pt
	}
	if hit, pt := segTriIntersectEdges(b2, b0, a0, e1A, e2A); hit {
		return true, pt
	}
	// Coplanar containment check: vertex of A inside B or vertex of B inside A.
	for _, p := range [3][3]float64{a0, a1, a2} {
		dSq, cp := pointTriDistSq(p, b0, b1, b2)
		if dSq <= 1e-18 {
			return true, cp
		}
	}
	for _, p := range [3][3]float64{b0, b1, b2} {
		dSq, cp := pointTriDistSq(p, a0, a1, a2)
		if dSq <= 1e-18 {
			return true, cp
		}
	}
	// Coplanar edge-edge crossing check (e.g. Star-of-David overlap where no
	// vertex of either triangle lies inside the other).
	edgesA := [3][2][3]float64{{a0, a1}, {a1, a2}, {a2, a0}}
	edgesB := [3][2][3]float64{{b0, b1}, {b1, b2}, {b2, b0}}
	for _, ea := range edgesA {
		for _, eb := range edgesB {
			dSq, ca, cb := segSegClosestSq(ea[0], ea[1], eb[0], eb[1])
			if dSq <= 1e-18 {
				return true, [3]float64{0.5 * (ca[0] + cb[0]), 0.5 * (ca[1] + cb[1]), 0.5 * (ca[2] + cb[2])}
			}
		}
	}
	return false, [3]float64{}
}

// segTriIntersectEdges performs a Möller-Trumbore segment-vs-triangle test (t in [0,1])
// using precomputed triangle edges e1 = v1-v0 and e2 = v2-v0.
func segTriIntersectEdges(p0, p1, v0, e1, e2 [3]float64) (bool, [3]float64) {
	dir := sub3(p1, p0)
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
	dSq, pt := triTriClosestDistSq(a0, a1, a2, b0, b1, b2)
	return math.Sqrt(dSq), pt
}

func triTriClosestDistSq(a0, a1, a2, b0, b1, b2 [3]float64) (float64, [3]float64) {
	bestDSq := math.Inf(1)
	var bestPt [3]float64
	update := func(p, q [3]float64, dSq float64) {
		if dSq < bestDSq {
			bestDSq = dSq
			bestPt = [3]float64{0.5 * (p[0] + q[0]), 0.5 * (p[1] + q[1]), 0.5 * (p[2] + q[2])}
		}
	}
	for _, p := range [3][3]float64{a0, a1, a2} {
		dSq, cp := pointTriDistSq(p, b0, b1, b2)
		update(p, cp, dSq)
	}
	for _, p := range [3][3]float64{b0, b1, b2} {
		dSq, cp := pointTriDistSq(p, a0, a1, a2)
		update(cp, p, dSq)
	}
	edgesA := [3][2][3]float64{{a0, a1}, {a1, a2}, {a2, a0}}
	edgesB := [3][2][3]float64{{b0, b1}, {b1, b2}, {b2, b0}}
	for _, ea := range edgesA {
		for _, eb := range edgesB {
			dSq, ca, cb := segSegClosestSq(ea[0], ea[1], eb[0], eb[1])
			update(ca, cb, dSq)
		}
	}
	return bestDSq, bestPt
}

func pointSegDistSq(p, s0, s1 [3]float64) (float64, [3]float64) {
	d := sub3(s1, s0)
	lenSq := dot3(d, d)
	if lenSq <= 1e-28 {
		return distSq3(p, s0), s0
	}
	t := clamp01(dot3(sub3(p, s0), d) / lenSq)
	cp := addScaled3(s0, d, t)
	return distSq3(p, cp), cp
}

func pointDegenerateTriDistSq(p, a, b, c [3]float64) (float64, [3]float64) {
	bestD, bestCP := pointSegDistSq(p, a, b)
	if d, cp := pointSegDistSq(p, b, c); d < bestD {
		bestD, bestCP = d, cp
	}
	if d, cp := pointSegDistSq(p, c, a); d < bestD {
		bestD, bestCP = d, cp
	}
	return bestD, bestCP
}

func pointTriDist(p, a, b, c [3]float64) (float64, [3]float64) {
	dSq, cp := pointTriDistSq(p, a, b, c)
	return math.Sqrt(dSq), cp
}

func pointTriDistSq(p, a, b, c [3]float64) (float64, [3]float64) {
	ab := sub3(b, a)
	ac := sub3(c, a)
	n := cross3(ab, ac)
	if dot3(n, n) <= 1e-28 {
		return pointDegenerateTriDistSq(p, a, b, c)
	}
	ap := sub3(p, a)
	d1 := dot3(ab, ap)
	d2 := dot3(ac, ap)
	if d1 <= 0 && d2 <= 0 {
		return distSq3(p, a), a
	}
	bp := sub3(p, b)
	d3 := dot3(ab, bp)
	d4 := dot3(ac, bp)
	if d3 >= 0 && d4 <= d3 {
		return distSq3(p, b), b
	}
	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		if d1 == d3 {
			return distSq3(p, a), a
		}
		v := d1 / (d1 - d3)
		cp := addScaled3(a, ab, v)
		return distSq3(p, cp), cp
	}
	cpVec := sub3(p, c)
	d5 := dot3(ab, cpVec)
	d6 := dot3(ac, cpVec)
	if d6 >= 0 && d5 <= d6 {
		return distSq3(p, c), c
	}
	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		if d2 == d6 {
			return distSq3(p, a), a
		}
		w := d2 / (d2 - d6)
		cp := addScaled3(a, ac, w)
		return distSq3(p, cp), cp
	}
	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		denEdge := (d4 - d3) + (d5 - d6)
		if denEdge == 0 {
			return distSq3(p, b), b
		}
		w := (d4 - d3) / denEdge
		cp := addScaled3(b, sub3(c, b), w)
		return distSq3(p, cp), cp
	}
	sumBary := va + vb + vc
	if sumBary == 0 {
		return pointDegenerateTriDistSq(p, a, b, c)
	}
	denom := 1.0 / sumBary
	v := vb * denom
	w := vc * denom
	cp := [3]float64{
		a[0] + ab[0]*v + ac[0]*w,
		a[1] + ab[1]*v + ac[1]*w,
		a[2] + ab[2]*v + ac[2]*w,
	}
	return distSq3(p, cp), cp
}

func segSegClosestSq(p1, q1, p2, q2 [3]float64) (float64, [3]float64, [3]float64) {
	d1 := sub3(q1, p1)
	d2 := sub3(q2, p2)
	r := sub3(p1, p2)
	a := dot3(d1, d1)
	e := dot3(d2, d2)
	f := dot3(d2, r)
	var s, t float64
	if a <= 1e-14 && e <= 1e-14 {
		return distSq3(p1, p2), p1, p2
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
	return distSq3(c1, c2), c1, c2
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
func distSq3(a, b [3]float64) float64 {
	dx, dy, dz := a[0]-b[0], a[1]-b[1], a[2]-b[2]
	return dx*dx + dy*dy + dz*dz
}
func min3(a, b, c float64) float64 { return math.Min(a, math.Min(b, c)) }
func max3(a, b, c float64) float64 { return math.Max(a, math.Max(b, c)) }
