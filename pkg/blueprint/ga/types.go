// Package ga implements a domain-agnostic ASME Y14.5 / ISO 128 Multi-View
// General Arrangement (GA) sheet layout engine supporting orthographic 3-views,
// isometric and exploded pictorial views, tiered dimension chains, numbered
// callout balloons, BOM/specification tables, and clickable part hit regions.
package ga

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/hlr"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// ViewMesh represents one named 3D component or sub-assembly in a GA drawing.
type ViewMesh struct {
	PartID        string
	PartNumber    string
	Name          string
	Category      string
	Material      string
	Qty           int
	MassKg        float64
	TargetSheetID string
	ExplodeOffset math3d.Vec3 // Optional explicit explosion displacement [m]; auto-computed if zero
	Scene         hlr.Scene3D
}

// ComputeBounds returns the 3D bounding box of all edges and triangles in m.Scene.
func (m ViewMesh) ComputeBounds() math3d.BBox3 {
	bb := math3d.EmptyBBox3()
	for _, e := range m.Scene.Edges {
		bb.Expand(e.A)
		bb.Expand(e.B)
	}
	for _, tr := range m.Scene.Tris {
		bb.Expand(tr.A)
		bb.Expand(tr.B)
		bb.Expand(tr.C)
	}
	return bb
}

// BoxPart constructs a wireframe + occluding-surface ViewMesh for an axis-aligned box.
func BoxPart(id, name, category string, minPt, maxPt math3d.Vec3) ViewMesh {
	c := [8]math3d.Vec3{
		{X: minPt.X, Y: minPt.Y, Z: minPt.Z},
		{X: maxPt.X, Y: minPt.Y, Z: minPt.Z},
		{X: maxPt.X, Y: maxPt.Y, Z: minPt.Z},
		{X: minPt.X, Y: maxPt.Y, Z: minPt.Z},
		{X: minPt.X, Y: minPt.Y, Z: maxPt.Z},
		{X: maxPt.X, Y: minPt.Y, Z: maxPt.Z},
		{X: maxPt.X, Y: maxPt.Y, Z: maxPt.Z},
		{X: minPt.X, Y: maxPt.Y, Z: maxPt.Z},
	}
	edgePairs := [12][2]int{
		{0, 1}, {1, 2}, {2, 3}, {3, 0},
		{4, 5}, {5, 6}, {6, 7}, {7, 4},
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
	}
	edges := make([]hlr.Edge3D, 0, 12)
	for _, ep := range edgePairs {
		edges = append(edges, hlr.Edge3D{A: c[ep[0]], B: c[ep[1]], Layer: standards.LayerOMLVisible})
	}
	quads := [6][4]int{
		{0, 3, 2, 1}, {4, 5, 6, 7},
		{0, 1, 5, 4}, {2, 3, 7, 6},
		{1, 2, 6, 5}, {3, 0, 4, 7},
	}
	tris := make([]hlr.Tri3D, 0, 12)
	for _, q := range quads {
		tris = append(tris,
			hlr.Tri3D{A: c[q[0]], B: c[q[1]], C: c[q[2]]},
			hlr.Tri3D{A: c[q[0]], B: c[q[2]], C: c[q[3]]},
		)
	}
	return ViewMesh{
		PartID:   id,
		Name:     name,
		Category: category,
		Qty:      1,
		Scene:    hlr.Scene3D{Edges: edges, Tris: tris},
	}
}

// DimOrientation selects horizontal or vertical paper-space dimensioning.
type DimOrientation string

const (
	DimHorizontal DimOrientation = "HORIZONTAL"
	DimVertical   DimOrientation = "VERTICAL"
)

// DimCallout defines a linear ASME Y14.5 dimension anchored to two 3D model points.
type DimCallout struct {
	View        hlr.ViewType   // ViewTop, ViewSide, ViewFront
	Orientation DimOrientation // Horizontal or Vertical
	P1, P2      math3d.Vec3    // 3D anchor points in CAD meters
	Label       string         // Optional custom text (formatted from distance if empty)
	OffsetMM    float64        // Paper offset from geometry [mm] (auto-tiered if 0)
	ChainGroup  string         // Optional chain group ID for stacked tiering
	ToleranceMM float64        // Optional +/- bilateral tolerance appended to label
}

// BalloonCallout defines a numbered ASME Y14.5 assembly callout balloon with leader.
type BalloonCallout struct {
	ItemNumber     int          // 1-based item index (auto-assigned if <= 0)
	View           hlr.ViewType // Target view (ViewTop, ViewSide, ViewFront, ViewIso)
	Anchor3D       math3d.Vec3  // 3D point on the referenced part [m]
	PartID         string       // Optional part identifier
	Label          string       // Optional short text beside/below balloon
	LeaderOffsetMM math3d.Vec2  // Preferred balloon offset from anchor in paper mm
}

// SpecRow is a single key-value entry in the GA engineering specification block.
type SpecRow struct {
	Key   string
	Value string
}

// GASpec is the complete domain-agnostic input to the GA sheet layout engine.
type GASpec struct {
	SheetID         string
	SheetNumber     int
	Title           string
	Format          standards.SheetFormat
	Units           standards.UnitDisplayMode
	Projection      standards.ProjectionAngle
	ReleaseStatus   standards.ReleaseStatus
	TitleBlock      standards.TitleBlockData
	Parts           []ViewMesh
	Dimensions      []DimCallout
	Balloons        []BalloonCallout
	Specs           []SpecRow
	GDTFrames       []standards.FeatureControlFrame
	IncludeIso      bool    // Render isometric pictorial view
	IncludeExploded bool    // Render exploded pictorial view (replaces or sits beside Iso)
	ExplodeFactor   float64 // Multiplier for explosion displacement (default 1.0)
	HLRSubSamples   int     // HLR edge subdivisions (default 4)
	ScaleOverride   float64 // Optional fixed paper scale (e.g. 0.05 for 1:20)
}

// ViewportRect describes the paper-space placement and projection mapping of one view.
type ViewportRect struct {
	View     hlr.ViewType
	Camera   hlr.Camera
	X0, Y0   float64     // Zone lower-left [mm]
	X1, Y1   float64     // Zone upper-right [mm]
	OriginMM math3d.Vec2 // Paper coordinate corresponding to projected (0,0) [mm]
	Scale    float64     // Paper scale (mm/mm)
}

// MapPoint projects a 3D CAD point (meters) into sheet paper coordinates (mm).
func (v ViewportRect) MapPoint(p math3d.Vec3) math3d.Vec2 {
	q, _ := v.Camera.Project(p)
	mmPerM := 1000.0 * v.Scale
	return math3d.Vec2{
		X: v.OriginMM.X + q.X*mmPerM,
		Y: v.OriginMM.Y + q.Y*mmPerM,
	}
}

// LayoutResult holds the generated GA SheetDocument and placement diagnostics.
type LayoutResult struct {
	Doc              *vector.SheetDocument
	Viewports        map[hlr.ViewType]ViewportRect
	ExplodedViewport *ViewportRect
	MainScale        float64
	FrontScale       float64
	IsoScale         float64
	PartCount        int
	DimensionCount   int
	BalloonCount     int
}

func clampF(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func nonEmptyStr(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}
