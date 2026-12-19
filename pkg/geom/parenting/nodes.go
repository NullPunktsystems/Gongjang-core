package parenting

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// SnapNodeKind categorizes a 3D attachment snap anchor.
type SnapNodeKind string

const (
	NodeOrigin SnapNodeKind = "origin"
	NodeEnd    SnapNodeKind = "end"
	NodeTop    SnapNodeKind = "top"
	NodeBottom SnapNodeKind = "bottom"
	NodeSide   SnapNodeKind = "side"
	NodeRoot   SnapNodeKind = "root"
	NodeMid    SnapNodeKind = "mid"
	NodeTip    SnapNodeKind = "tip"
)

// SnapNode represents one 3D attachment snap point on a component.
type SnapNode struct {
	ID            string
	ComponentID   string
	ComponentKind ComponentKind
	Label         string
	Kind          SnapNodeKind
	PositionCAD   math3d.Vec3
	NormalCAD     math3d.Vec3
	AttachMode    AttachMode
	U             float64
	W             float64
	Side          int
}

// AttachmentForChild builds an AttachmentSpec targeting this snap node for childID.
func (n SnapNode) AttachmentForChild(childID string) AttachmentSpec {
	return AttachmentSpec{
		ChildID:  childID,
		ParentID: n.ComponentID,
		Mode:     n.AttachMode,
		RotMode:  RotRelative,
		U:        n.U,
		W:        n.W,
		Side:     n.Side,
	}
}

// FindNearestSnapNode finds the closest snap node within maxDistM of pos,
// skipping any node belonging to excludeComponentID.
func FindNearestSnapNode(nodes []SnapNode, pos math3d.Vec3, excludeComponentID string, maxDistM float64) (SnapNode, float64, bool) {
	if len(nodes) == 0 || !isFiniteVec3(pos) || !isFinite(maxDistM) || maxDistM < 0 {
		return SnapNode{}, 0, false
	}
	bestDistSq := math.Inf(1)
	maxDistSq := maxDistM * maxDistM
	bestIdx := -1
	for i := range nodes {
		n := &nodes[i]
		if excludeComponentID != "" && n.ComponentID == excludeComponentID {
			continue
		}
		if !isFiniteVec3(n.PositionCAD) {
			continue
		}
		dx := pos.X - n.PositionCAD.X
		dy := pos.Y - n.PositionCAD.Y
		dz := pos.Z - n.PositionCAD.Z
		d2 := dx*dx + dy*dy + dz*dz
		if d2 <= maxDistSq && d2 < bestDistSq {
			bestDistSq = d2
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return SnapNode{}, 0, false
	}
	return nodes[bestIdx], math.Sqrt(bestDistSq), true
}
