// Package parenting implements domain-agnostic hierarchical parent-child
// 3D component attachment (U/W surface parenting, end-station/tip parenting,
// and relative offsets), deterministic topological transform propagation with
// cycle detection, and 3D snap-point lookup.
package parenting

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

var (
	// ErrCycleDetected is returned when a parent-child attachment graph contains a cycle.
	ErrCycleDetected = errors.New("parenting: cycle detected in component hierarchy")
	// ErrMissingComponent is returned when an attachment references an unknown component ID.
	ErrMissingComponent = errors.New("parenting: referenced component not found in model")
	// ErrInvalidSpec is returned when an attachment specification has non-finite or out-of-range fields.
	ErrInvalidSpec = errors.New("parenting: invalid attachment specification")
)

// ComponentKind classifies a component participating in a parenting hierarchy.
type ComponentKind string

// AttachMode selects how a child component's origin attaches to its parent.
type AttachMode string

const (
	AttachNone     AttachMode = "none"
	AttachAbsolute AttachMode = "absolute"
	AttachRelative AttachMode = "relative"
	AttachUV       AttachMode = "uv"
	AttachTip      AttachMode = "tip"
)

// RotationMode selects how a child component inherits parent orientation.
type RotationMode string

const (
	RotNone          RotationMode = "none"
	RotRelative      RotationMode = "relative"
	RotSurfaceNormal RotationMode = "surface_normal"
)

// AttachmentSpec binds ChildID to ParentID using U/W surface, tip, or relative coordinates.
type AttachmentSpec struct {
	ChildID     string       `json:"child_id"`
	ParentID    string       `json:"parent_id"`
	Mode        AttachMode   `json:"mode"`
	RotMode     RotationMode `json:"rot_mode,omitempty"`
	U           float64      `json:"u"`
	W           float64      `json:"w"`
	Side        int          `json:"side,omitempty"`
	OffsetCAD   math3d.Vec3  `json:"offset_cad,omitempty"`
	RotationDeg math3d.Vec3  `json:"rotation_deg,omitempty"`
}

// ResolvedTransform holds the deterministic world-space CAD transform of one component.
type ResolvedTransform struct {
	ComponentID string
	Kind        ComponentKind
	ParentID    string
	OriginCAD   math3d.Vec3
	RotationDeg math3d.Vec3
	AnchorWorld math3d.Vec3
	Basis       [3]math3d.Vec3
	Depth       int
}

// ResolvedHierarchy contains topologically sorted resolved transforms.
type ResolvedHierarchy struct {
	Order      []string
	Transforms map[string]ResolvedTransform
}

// NodeInput describes a component's base local transform prior to hierarchy resolution.
type NodeInput struct {
	ID          string
	Kind        ComponentKind
	OriginCAD   math3d.Vec3
	RotationDeg math3d.Vec3
}

// AnchorEvaluator resolves a parent's world anchor point and orthonormal basis frame
// given the parent's already-resolved transform and the child's attachment spec.
type AnchorEvaluator func(parent ResolvedTransform, spec AttachmentSpec) (anchor math3d.Vec3, basis [3]math3d.Vec3, err error)

// HierarchyGraph manages parent-child attachment validation and topological ordering.
type HierarchyGraph struct {
	byChild map[string]AttachmentSpec
}

// NewHierarchyGraph builds and validates a HierarchyGraph from attachment specs.
func NewHierarchyGraph(specs []AttachmentSpec) (*HierarchyGraph, error) {
	g := &HierarchyGraph{
		byChild: make(map[string]AttachmentSpec, len(specs)),
	}
	for i, s := range specs {
		if err := ValidateSpec(s); err != nil {
			return nil, fmt.Errorf("spec[%d] (%s -> %s): %w", i, s.ParentID, s.ChildID, err)
		}
		if s.Mode == "" || s.Mode == AttachNone || s.ParentID == "" {
			continue
		}
		if _, dup := g.byChild[s.ChildID]; dup {
			return nil, fmt.Errorf("%w: duplicate attachment for child %q", ErrInvalidSpec, s.ChildID)
		}
		g.byChild[s.ChildID] = s
	}
	if err := g.Validate(); err != nil {
		return nil, err
	}
	return g, nil
}

// ValidateSpec checks a single AttachmentSpec for empty IDs, non-finite values, or out-of-range U/W.
func ValidateSpec(s AttachmentSpec) error {
	if strings.TrimSpace(s.ChildID) == "" {
		return fmt.Errorf("%w: empty child_id", ErrInvalidSpec)
	}
	if !isFinite(s.U) || !isFinite(s.W) ||
		!isFiniteVec3(s.OffsetCAD) || !isFiniteVec3(s.RotationDeg) {
		return fmt.Errorf("%w: non-finite attachment parameter", ErrInvalidSpec)
	}
	switch s.Mode {
	case "", AttachNone:
		return nil
	case AttachAbsolute, AttachRelative, AttachUV, AttachTip:
	default:
		return fmt.Errorf("%w: unknown attach mode %q", ErrInvalidSpec, s.Mode)
	}
	if strings.TrimSpace(s.ParentID) == "" && s.Mode != AttachAbsolute {
		return fmt.Errorf("%w: mode %q requires parent_id", ErrInvalidSpec, s.Mode)
	}
	if s.Mode == AttachUV && (s.U < 0 || s.U > 1 || s.W < 0 || s.W > 1) {
		return fmt.Errorf("%w: UV parameters must be in [0, 1] (got U=%g, W=%g)", ErrInvalidSpec, s.U, s.W)
	}
	if s.Mode == AttachTip && (s.W < 0 || s.W > 1) {
		return fmt.Errorf("%w: tip W fraction must be in [0, 1] (got W=%g)", ErrInvalidSpec, s.W)
	}
	return nil
}

// Attachment returns the AttachmentSpec for childID if present.
func (g *HierarchyGraph) Attachment(childID string) (AttachmentSpec, bool) {
	if g == nil {
		return AttachmentSpec{}, false
	}
	s, ok := g.byChild[childID]
	return s, ok
}

// Validate checks the graph for self-parenting and multi-node cycles using 3-color DFS.
func (g *HierarchyGraph) Validate() error {
	if g == nil {
		return nil
	}
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(g.byChild))
	keys := make([]string, 0, len(g.byChild))
	for k := range g.byChild {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var visit func(id string) error
	visit = func(id string) error {
		switch state[id] {
		case visiting:
			return fmt.Errorf("%w: cycle involving %q", ErrCycleDetected, id)
		case visited:
			return nil
		}
		state[id] = visiting
		if spec, ok := g.byChild[id]; ok && spec.ParentID != "" {
			if spec.ParentID == id {
				return fmt.Errorf("%w: self-parenting on %q", ErrCycleDetected, id)
			}
			if err := visit(spec.ParentID); err != nil {
				return err
			}
		}
		state[id] = visited
		return nil
	}

	for _, k := range keys {
		if err := visit(k); err != nil {
			return err
		}
	}
	return nil
}

// TopologicalOrder returns all component IDs ordered so every parent appears before its children.
func (g *HierarchyGraph) TopologicalOrder(allIDs []string) ([]string, error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	present := make(map[string]bool, len(allIDs))
	unique := make([]string, 0, len(allIDs))
	for _, id := range allIDs {
		if id == "" || present[id] {
			continue
		}
		present[id] = true
		unique = append(unique, id)
	}
	sort.Strings(unique)

	if g != nil {
		for child, spec := range g.byChild {
			if !present[child] {
				return nil, fmt.Errorf("%w: child %q", ErrMissingComponent, child)
			}
			if spec.ParentID != "" && !present[spec.ParentID] {
				return nil, fmt.Errorf("%w: parent %q of %q", ErrMissingComponent, spec.ParentID, child)
			}
		}
	}

	visited := make(map[string]bool, len(unique))
	order := make([]string, 0, len(unique))
	var emit func(id string)
	emit = func(id string) {
		if visited[id] {
			return
		}
		visited[id] = true
		if g != nil {
			if spec, ok := g.byChild[id]; ok && spec.ParentID != "" {
				emit(spec.ParentID)
			}
		}
		order = append(order, id)
	}
	for _, id := range unique {
		emit(id)
	}
	return order, nil
}

// IdentityBasis returns the standard right-handed Cartesian basis (X, Y, Z).
func IdentityBasis() [3]math3d.Vec3 {
	return [3]math3d.Vec3{
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: 0, Z: 1},
	}
}

// Resolve propagates world-space transforms through the hierarchy in deterministic topological order.
// When eval is nil, parent attachments default to parent.OriginCAD with parent.Basis.
func (g *HierarchyGraph) Resolve(nodes []NodeInput, eval AnchorEvaluator) (*ResolvedHierarchy, error) {
	byID := make(map[string]NodeInput, len(nodes))
	ids := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if !isFiniteVec3(n.OriginCAD) || !isFiniteVec3(n.RotationDeg) {
			return nil, fmt.Errorf("%w: non-finite node transform on %q", ErrInvalidSpec, n.ID)
		}
		byID[n.ID] = n
		ids = append(ids, n.ID)
	}
	order, err := g.TopologicalOrder(ids)
	if err != nil {
		return nil, err
	}

	transforms := make(map[string]ResolvedTransform, len(order))
	for _, id := range order {
		n := byID[id]
		tr := ResolvedTransform{
			ComponentID: n.ID,
			Kind:        n.Kind,
			OriginCAD:   n.OriginCAD,
			RotationDeg: n.RotationDeg,
			AnchorWorld: n.OriginCAD,
			Basis:       IdentityBasis(),
		}
		if spec, attached := g.Attachment(id); attached && spec.ParentID != "" {
			parent := transforms[spec.ParentID]
			anchor := parent.OriginCAD
			basis := parent.Basis
			if eval != nil {
				var evalErr error
				anchor, basis, evalErr = eval(parent, spec)
				if evalErr != nil {
					return nil, fmt.Errorf("parenting: resolve %s -> %s: %w", spec.ParentID, id, evalErr)
				}
				if !isFiniteVec3(anchor) {
					return nil, fmt.Errorf("%w: non-finite anchor for %q", ErrInvalidSpec, id)
				}
			}
			worldOffset := basis[0].Scale(spec.OffsetCAD.X).
				Add(basis[1].Scale(spec.OffsetCAD.Y)).
				Add(basis[2].Scale(spec.OffsetCAD.Z))
			tr.ParentID = spec.ParentID
			tr.AnchorWorld = anchor
			tr.OriginCAD = anchor.Add(worldOffset)
			tr.Basis = basis
			tr.Depth = parent.Depth + 1
			if spec.RotMode == RotRelative {
				tr.RotationDeg = parent.RotationDeg.Add(spec.RotationDeg)
			} else {
				tr.RotationDeg = spec.RotationDeg
			}
		}
		transforms[id] = tr
	}
	return &ResolvedHierarchy{Order: order, Transforms: transforms}, nil
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFiniteVec3(v math3d.Vec3) bool {
	return isFinite(v.X) && isFinite(v.Y) && isFinite(v.Z)
}
