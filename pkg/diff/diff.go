// Package diff implements a domain-agnostic entity-graph structural diff engine
// with tolerance-based geometry comparison, deterministic change ordering, and
// 2D/3D diff overlay marker generation for engineering VCS workflows.
package diff

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// EntityKind classifies an engineering entity (e.g. "component", "trace", "via", "wing", "part").
type EntityKind string

// ChangeKind classifies how an entity changed between two revisions.
type ChangeKind string

const (
	ChangeAdded    ChangeKind = "added"
	ChangeRemoved  ChangeKind = "removed"
	ChangeModified ChangeKind = "modified"
	ChangeMoved    ChangeKind = "moved"
)

// Entity is a domain-agnostic structural node compared by DiffEntities.
type Entity struct {
	ID    string            `json:"id"`
	Kind  EntityKind        `json:"kind"`
	Layer string            `json:"layer,omitempty"`
	Pos   [3]float64        `json:"pos"`
	Size  [3]float64        `json:"size,omitempty"`
	Props map[string]string `json:"props,omitempty"`
}

// Options controls geometric tolerances and ignored property keys.
type Options struct {
	PosTol      float64  // Euclidean position/size tolerance (default 1e-6)
	IgnoreProps []string // Property keys excluded from modification checks
}

// PropDiff records a single property value change on an entity.
type PropDiff struct {
	Key    string `json:"key"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// Change describes one structural difference between before and after revisions.
type Change struct {
	ID        string     `json:"id"`
	Kind      EntityKind `json:"kind"`
	Change    ChangeKind `json:"change"`
	Layer     string     `json:"layer,omitempty"`
	Before    *Entity    `json:"before,omitempty"`
	After     *Entity    `json:"after,omitempty"`
	DeltaPos  [3]float64 `json:"delta_pos,omitempty"`
	DeltaDist float64    `json:"delta_dist,omitempty"`
	PropDiffs []PropDiff `json:"prop_diffs,omitempty"`
	Detail    string     `json:"detail"`
}

// Report summarizes all structural changes between two entity graphs.
type Report struct {
	BeforeCount int      `json:"before_count"`
	AfterCount  int      `json:"after_count"`
	Added       int      `json:"added"`
	Removed     int      `json:"removed"`
	Modified    int      `json:"modified"`
	Moved       int      `json:"moved"`
	Unchanged   int      `json:"unchanged"`
	Changes     []Change `json:"changes"`
}

// DiffEntities compares before and after entity sets deterministically using ID matching
// and tolerance-aware geometric & property comparison.
func DiffEntities(before, after []Entity, opts Options) *Report {
	tol := opts.PosTol
	if tol <= 0 || math.IsNaN(tol) {
		tol = 1e-6
	}
	ignore := make(map[string]bool, len(opts.IgnoreProps))
	for _, k := range opts.IgnoreProps {
		ignore[k] = true
	}

	bMap := make(map[string]Entity, len(before))
	for _, e := range before {
		bMap[e.ID] = e
	}
	aMap := make(map[string]Entity, len(after))
	for _, e := range after {
		aMap[e.ID] = e
	}

	rep := &Report{
		BeforeCount: len(before),
		AfterCount:  len(after),
	}

	// Collect all unique IDs in deterministic sorted order.
	idSet := make(map[string]struct{}, len(bMap)+len(aMap))
	for id := range bMap {
		idSet[id] = struct{}{}
	}
	for id := range aMap {
		idSet[id] = struct{}{}
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		bEnt, inB := bMap[id]
		aEnt, inA := aMap[id]
		switch {
		case !inB && inA:
			aCopy := cloneEntity(aEnt)
			rep.Added++
			rep.Changes = append(rep.Changes, Change{
				ID:     id,
				Kind:   aEnt.Kind,
				Change: ChangeAdded,
				Layer:  aEnt.Layer,
				After:  &aCopy,
				Detail: fmt.Sprintf("added %s %s", aEnt.Kind, id),
			})
		case inB && !inA:
			bCopy := cloneEntity(bEnt)
			rep.Removed++
			rep.Changes = append(rep.Changes, Change{
				ID:     id,
				Kind:   bEnt.Kind,
				Change: ChangeRemoved,
				Layer:  bEnt.Layer,
				Before: &bCopy,
				Detail: fmt.Sprintf("removed %s %s", bEnt.Kind, id),
			})
		default:
			dx := aEnt.Pos[0] - bEnt.Pos[0]
			dy := aEnt.Pos[1] - bEnt.Pos[1]
			dz := aEnt.Pos[2] - bEnt.Pos[2]
			dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
			moved := dist > tol

			sizeChanged := math.Abs(aEnt.Size[0]-bEnt.Size[0]) > tol ||
				math.Abs(aEnt.Size[1]-bEnt.Size[1]) > tol ||
				math.Abs(aEnt.Size[2]-bEnt.Size[2]) > tol
			layerChanged := aEnt.Layer != bEnt.Layer
			kindChanged := aEnt.Kind != bEnt.Kind
			pDiffs := diffProps(bEnt.Props, aEnt.Props, ignore)

			if !moved && !sizeChanged && !layerChanged && !kindChanged && len(pDiffs) == 0 {
				rep.Unchanged++
				continue
			}

			bCopy := cloneEntity(bEnt)
			aCopy := cloneEntity(aEnt)
			ch := Change{
				ID:        id,
				Kind:      aEnt.Kind,
				Layer:     aEnt.Layer,
				Before:    &bCopy,
				After:     &aCopy,
				DeltaPos:  [3]float64{dx, dy, dz},
				DeltaDist: dist,
				PropDiffs: pDiffs,
			}
			if moved && !sizeChanged && !layerChanged && !kindChanged && len(pDiffs) == 0 {
				ch.Change = ChangeMoved
				ch.Detail = fmt.Sprintf("moved %s %s by %.4g", aEnt.Kind, id, dist)
				rep.Moved++
			} else {
				ch.Change = ChangeModified
				var parts []string
				if moved {
					parts = append(parts, fmt.Sprintf("pos(%.4g)", dist))
				}
				if sizeChanged {
					parts = append(parts, "size")
				}
				if layerChanged {
					parts = append(parts, fmt.Sprintf("layer(%s->%s)", bEnt.Layer, aEnt.Layer))
				}
				if kindChanged {
					parts = append(parts, fmt.Sprintf("kind(%s->%s)", bEnt.Kind, aEnt.Kind))
				}
				if len(pDiffs) > 0 {
					parts = append(parts, fmt.Sprintf("%d props", len(pDiffs)))
				}
				ch.Detail = fmt.Sprintf("modified %s %s: %s", aEnt.Kind, id, strings.Join(parts, ", "))
				rep.Modified++
			}
			rep.Changes = append(rep.Changes, ch)
		}
	}
	return rep
}

// FilterByKind returns all changes matching kind (or all changes if kind is empty).
func (r *Report) FilterByKind(kind EntityKind) []Change {
	if r == nil {
		return nil
	}
	if kind == "" {
		out := make([]Change, len(r.Changes))
		copy(out, r.Changes)
		return out
	}
	var out []Change
	for _, c := range r.Changes {
		if c.Kind == kind {
			out = append(out, c)
		}
	}
	return out
}

// SummaryText returns a concise human-readable summary of the diff report.
func (r *Report) SummaryText() string {
	if r == nil {
		return "no diff report"
	}
	return fmt.Sprintf("+%d added, -%d removed, ~%d modified, >%d moved (%d unchanged)",
		r.Added, r.Removed, r.Modified, r.Moved, r.Unchanged)
}

func cloneEntity(e Entity) Entity {
	out := e
	if len(e.Props) > 0 {
		out.Props = make(map[string]string, len(e.Props))
		for k, v := range e.Props {
			out.Props[k] = v
		}
	}
	return out
}

func diffProps(before, after map[string]string, ignore map[string]bool) []PropDiff {
	keys := make(map[string]struct{}, len(before)+len(after))
	for k := range before {
		if !ignore[k] {
			keys[k] = struct{}{}
		}
	}
	for k := range after {
		if !ignore[k] {
			keys[k] = struct{}{}
		}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	var out []PropDiff
	for _, k := range sorted {
		bv, okB := before[k]
		av, okA := after[k]
		if okB != okA || bv != av {
			out = append(out, PropDiff{Key: k, Before: bv, After: av})
		}
	}
	return out
}
