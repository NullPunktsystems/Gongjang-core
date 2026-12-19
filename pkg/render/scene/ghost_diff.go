package scene

import (
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// GhostAABB is an axis-aligned 3D bounding box in CAD SI meters.
type GhostAABB struct {
	Min   math3d.Vec3 `json:"min"`
	Max   math3d.Vec3 `json:"max"`
	Valid bool        `json:"valid"`
}

// Center returns the midpoint of the bounding box.
func (b GhostAABB) Center() math3d.Vec3 {
	if !b.Valid {
		return math3d.Vec3{}
	}
	return b.Min.Lerp(b.Max, 0.5)
}

// Extent returns (dX, dY, dZ) dimensions in meters.
func (b GhostAABB) Extent() math3d.Vec3 {
	if !b.Valid {
		return math3d.Vec3{}
	}
	return math3d.Vec3{
		X: math.Max(0, b.Max.X-b.Min.X),
		Y: math.Max(0, b.Max.Y-b.Min.Y),
		Z: math.Max(0, b.Max.Z-b.Min.Z),
	}
}

func (b *GhostAABB) expand(p math3d.Vec3) {
	if !p.IsFinite() {
		return
	}
	if !b.Valid {
		b.Min = p
		b.Max = p
		b.Valid = true
		return
	}
	if p.X < b.Min.X {
		b.Min.X = p.X
	}
	if p.Y < b.Min.Y {
		b.Min.Y = p.Y
	}
	if p.Z < b.Min.Z {
		b.Min.Z = p.Z
	}
	if p.X > b.Max.X {
		b.Max.X = p.X
	}
	if p.Y > b.Max.Y {
		b.Max.Y = p.Y
	}
	if p.Z > b.Max.Z {
		b.Max.Z = p.Z
	}
}

// GhostChangeKind classifies a part-level geometric change in a 3D diff overlay.
type GhostChangeKind string

const (
	GhostChangeAdded    GhostChangeKind = "added"
	GhostChangeRemoved  GhostChangeKind = "removed"
	GhostChangeModified GhostChangeKind = "modified"
)

// GhostPartInput supplies one named part's triangle mesh and optional wireframe edges.
type GhostPartInput struct {
	ID       string
	Category string
	Verts    []math3d.Vec3
	Tris     [][3]uint32
	Edges    [][2]uint32 // Optional; derived from unique triangle edges when empty.
}

// GhostPartRange indexes a component's slice inside a packed GhostMesh buffer.
type GhostPartRange struct {
	ID          string    `json:"id"`
	Category    string    `json:"category"`
	VertexStart uint32    `json:"vertex_start"`
	VertexCount uint32    `json:"vertex_count"`
	IndexStart  uint32    `json:"index_start"`
	IndexCount  uint32    `json:"index_count"`
	EdgeStart   uint32    `json:"edge_start"`
	EdgeCount   uint32    `json:"edge_count"`
	Bounds      GhostAABB `json:"bounds"`
}

// GhostMesh packs triangles and wireframe edges in flat float32/uint32 buffers
// ready for direct viewport ghost overlay upload.
type GhostMesh struct {
	Positions   []float32        `json:"positions"`
	Indices     []uint32         `json:"indices"`
	WireIndices []uint32         `json:"wire_indices"`
	Parts       []GhostPartRange `json:"parts"`
	Bounds      GhostAABB        `json:"bounds"`
}

// VertexCount returns the number of 3D vertices in the packed buffer.
func (g GhostMesh) VertexCount() int { return len(g.Positions) / 3 }

// TriangleCount returns the number of triangles in the packed buffer.
func (g GhostMesh) TriangleCount() int { return len(g.Indices) / 3 }

// EdgeCount returns the number of wireframe edges in the packed buffer.
func (g GhostMesh) EdgeCount() int { return len(g.WireIndices) / 2 }

// ComponentGhostDelta summarizes per-part 3D spatial & mesh vertex displacement
// between baseline and candidate revisions.
type ComponentGhostDelta struct {
	ID              string          `json:"id"`
	Category        string          `json:"category"`
	Kind            GhostChangeKind `json:"kind,omitempty"`
	Changed         bool            `json:"changed"`
	BaselineAABB    *GhostAABB      `json:"baseline_aabb,omitempty"`
	CandidateAABB   *GhostAABB      `json:"candidate_aabb,omitempty"`
	CentroidShiftM  math3d.Vec3     `json:"centroid_shift_m"`
	MaxVertexDispM  float64         `json:"max_vertex_disp_m"`
	MeanVertexDispM float64         `json:"mean_vertex_disp_m"`
}

// GhostOverlay bundles the baseline ghost wireframe/mesh, candidate mesh,
// per-component 3D displacement metrics, and changed-part highlight IDs.
type GhostOverlay struct {
	BaselineGhostMesh      GhostMesh             `json:"baseline_ghost_mesh"`
	CandidateMesh          GhostMesh             `json:"candidate_mesh"`
	Parts                  []ComponentGhostDelta `json:"parts"`
	ChangedPartIDs         []string              `json:"changed_part_ids"`
	MaxVertexDisplacementM float64               `json:"max_vertex_displacement_m"`
}

type packedPart struct {
	GhostPartInput
	bounds GhostAABB
}

// BuildGhostOverlay computes a domain-agnostic 3D ghost diff overlay between baseline
// partsA and candidate partsB, with optional semantic change hints keyed by "category:id".
func BuildGhostOverlay(
	partsA, partsB []GhostPartInput,
	changeHints map[string]GhostChangeKind,
	eps float64,
) GhostOverlay {
	if math.IsNaN(eps) || math.IsInf(eps, 0) || eps < 0 {
		eps = 1e-6
	}
	prep := func(in []GhostPartInput) []packedPart {
		out := make([]packedPart, len(in))
		for i, p := range in {
			var bb GhostAABB
			for _, v := range p.Verts {
				bb.expand(v)
			}
			out[i] = packedPart{GhostPartInput: p, bounds: bb}
		}
		return out
	}
	paList := prep(partsA)
	pbList := prep(partsB)

	meshA := packGhostMesh(paList)
	meshB := packGhostMesh(pbList)

	mapA := make(map[string]packedPart, len(paList))
	mapB := make(map[string]packedPart, len(pbList))
	allKeys := make([]string, 0, len(paList)+len(pbList))
	seen := make(map[string]bool, len(paList)+len(pbList))

	for _, p := range paList {
		k := p.Category + ":" + p.ID
		mapA[k] = p
		if !seen[k] {
			allKeys = append(allKeys, k)
			seen[k] = true
		}
	}
	for _, p := range pbList {
		k := p.Category + ":" + p.ID
		mapB[k] = p
		if !seen[k] {
			allKeys = append(allKeys, k)
			seen[k] = true
		}
	}
	sort.Strings(allKeys)

	deltas := make([]ComponentGhostDelta, 0, len(allKeys))
	changedSet := make(map[string]bool)
	maxOverall := 0.0

	for _, k := range allKeys {
		pa, okA := mapA[k]
		pb, okB := mapB[k]
		switch {
		case !okA && okB:
			bCopy := pb.bounds
			diag := pb.bounds.Extent().Norm()
			deltas = append(deltas, ComponentGhostDelta{
				ID:              pb.ID,
				Category:        pb.Category,
				Kind:            GhostChangeAdded,
				Changed:         true,
				CandidateAABB:   &bCopy,
				MaxVertexDispM:  diag,
				MeanVertexDispM: diag,
			})
			changedSet[pb.ID] = true
			if diag > maxOverall {
				maxOverall = diag
			}
		case okA && !okB:
			aCopy := pa.bounds
			diag := pa.bounds.Extent().Norm()
			deltas = append(deltas, ComponentGhostDelta{
				ID:              pa.ID,
				Category:        pa.Category,
				Kind:            GhostChangeRemoved,
				Changed:         true,
				BaselineAABB:    &aCopy,
				MaxVertexDispM:  diag,
				MeanVertexDispM: diag,
			})
			changedSet[pa.ID] = true
			if diag > maxOverall {
				maxOverall = diag
			}
		default:
			aCopy := pa.bounds
			bCopy := pb.bounds
			maxDisp, meanDisp := computeGhostVertexDisp(pa.Verts, pb.Verts)
			shift := bCopy.Center().Sub(aCopy.Center())
			kind := changeHints[k]
			changed := kind != "" || maxDisp > eps
			if changed && kind == "" {
				kind = GhostChangeModified
			}
			if changed {
				changedSet[pb.ID] = true
				if maxDisp > maxOverall {
					maxOverall = maxDisp
				}
			}
			deltas = append(deltas, ComponentGhostDelta{
				ID:              pb.ID,
				Category:        pb.Category,
				Kind:            kind,
				Changed:         changed,
				BaselineAABB:    &aCopy,
				CandidateAABB:   &bCopy,
				CentroidShiftM:  shift,
				MaxVertexDispM:  maxDisp,
				MeanVertexDispM: meanDisp,
			})
		}
	}

	changedIDs := make([]string, 0, len(changedSet))
	for id := range changedSet {
		changedIDs = append(changedIDs, id)
	}
	sort.Strings(changedIDs)

	return GhostOverlay{
		BaselineGhostMesh:      meshA,
		CandidateMesh:          meshB,
		Parts:                  deltas,
		ChangedPartIDs:         changedIDs,
		MaxVertexDisplacementM: maxOverall,
	}
}

func packGhostMesh(parts []packedPart) GhostMesh {
	totalVerts, totalTris, totalEdges := 0, 0, 0
	for _, p := range parts {
		totalVerts += len(p.Verts)
		totalTris += len(p.Tris)
		if len(p.Edges) > 0 {
			totalEdges += len(p.Edges)
		} else {
			totalEdges += len(p.Tris) * 3
		}
	}
	gm := GhostMesh{
		Positions:   make([]float32, 0, totalVerts*3),
		Indices:     make([]uint32, 0, totalTris*3),
		WireIndices: make([]uint32, 0, totalEdges*2),
		Parts:       make([]GhostPartRange, 0, len(parts)),
	}
	for _, p := range parts {
		vStart := uint32(len(gm.Positions) / 3)
		iStart := uint32(len(gm.Indices))
		eStart := uint32(len(gm.WireIndices))

		for _, v := range p.Verts {
			gm.Positions = append(gm.Positions, float32(v.X), float32(v.Y), float32(v.Z))
			gm.Bounds.expand(v)
		}
		nV := uint32(len(p.Verts))
		for _, tri := range p.Tris {
			if tri[0] >= nV || tri[1] >= nV || tri[2] >= nV {
				continue
			}
			gm.Indices = append(gm.Indices, vStart+tri[0], vStart+tri[1], vStart+tri[2])
		}
		if len(p.Edges) > 0 {
			for _, e := range p.Edges {
				if e[0] >= nV || e[1] >= nV {
					continue
				}
				gm.WireIndices = append(gm.WireIndices, vStart+e[0], vStart+e[1])
			}
		} else if len(p.Tris) > 0 {
			seenEdge := make(map[uint64]struct{}, len(p.Tris)*2)
			addEdge := func(a, b uint32) {
				if a > b {
					a, b = b, a
				}
				key := (uint64(a) << 32) | uint64(b)
				if _, ok := seenEdge[key]; ok {
					return
				}
				seenEdge[key] = struct{}{}
				gm.WireIndices = append(gm.WireIndices, vStart+a, vStart+b)
			}
			for _, tri := range p.Tris {
				if tri[0] >= nV || tri[1] >= nV || tri[2] >= nV {
					continue
				}
				addEdge(tri[0], tri[1])
				addEdge(tri[1], tri[2])
				addEdge(tri[2], tri[0])
			}
		}

		gm.Parts = append(gm.Parts, GhostPartRange{
			ID:          p.ID,
			Category:    p.Category,
			VertexStart: vStart,
			VertexCount: nV,
			IndexStart:  iStart,
			IndexCount:  uint32(len(gm.Indices)) - iStart,
			EdgeStart:   eStart,
			EdgeCount:   (uint32(len(gm.WireIndices)) - eStart) / 2,
			Bounds:      p.bounds,
		})
	}
	return gm
}

func computeGhostVertexDisp(vertsA, vertsB []math3d.Vec3) (maxDisp, meanDisp float64) {
	if len(vertsA) == 0 || len(vertsB) == 0 {
		return 0, 0
	}
	if len(vertsA) == len(vertsB) {
		var sum float64
		for i := range vertsA {
			dx := vertsA[i].X - vertsB[i].X
			dy := vertsA[i].Y - vertsB[i].Y
			dz := vertsA[i].Z - vertsB[i].Z
			d := math.Sqrt(dx*dx + dy*dy + dz*dz)
			sum += d
			if d > maxDisp {
				maxDisp = d
			}
		}
		return maxDisp, sum / float64(len(vertsA))
	}
	var sum float64
	count := 0
	dirDist := func(src, dst []math3d.Vec3) {
		for _, p := range src {
			bestSq := math.Inf(1)
			for _, q := range dst {
				dx, dy, dz := p.X-q.X, p.Y-q.Y, p.Z-q.Z
				if d2 := dx*dx + dy*dy + dz*dz; d2 < bestSq {
					bestSq = d2
				}
			}
			d := math.Sqrt(bestSq)
			sum += d
			count++
			if d > maxDisp {
				maxDisp = d
			}
		}
	}
	dirDist(vertsA, vertsB)
	dirDist(vertsB, vertsA)
	if count == 0 {
		return 0, 0
	}
	return maxDisp, sum / float64(count)
}
