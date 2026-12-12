package nurbs

import "github.com/NullPunktsystems/Gongjang-core/pkg/math3d"

// EdgeCurve defines a 3D B-Rep boundary or intersection curve and its 2D (u,v) p-curve.
type EdgeCurve struct {
	ID       string
	Curve3D  *NURBSCurve
	PCurveUV *NURBSCurve
	Sense    bool
}

// TrimLoop defines a closed outer boundary (Outer=true, CCW in UV) or hole/cutout (Outer=false, CW).
type TrimLoop struct {
	Outer bool
	Edges []EdgeCurve
}

// BRepFace represents an exact trimmed rational NURBS face with ASME Y14.5 PMI/DFM tags.
type BRepFace struct {
	ID          string
	ComponentID string
	Surface     *NURBSSurface
	Loops       []TrimLoop
	OutwardSign int8
	DatumTag    string  // e.g. "A", "B", "C"
	ProfileTol  float64 // Surface profile tolerance (m)
	SurfaceRa   float64 // Surface finish Ra (m)
	MinGauge    float64 // Local structural gauge (m)
}

// BRepSolid is a closed manifold solid of trimmed NURBS faces consumed by pkg/blueprint.
type BRepSolid struct {
	PartNumber   string
	ComponentID  string
	MaterialSpec string
	Faces        []BRepFace
	BBox         math3d.BBox3
}

// ClashResult reports exact geometric interference or minimum clearance between two solids.
type ClashResult struct {
	PartA         string
	PartB         string
	PenetrationM  float64     // > 0 if overlapping
	LocationCAD   math3d.Vec3 // Centroid of overlap region (CAD frame, m)
	ClearanceMinM float64     // >= 0 if separated
}
