// Package nesting implements 1:1 CNC laser-cut and router sheet nesting,
// kerf-compensated 2D profile preparation with interlocking tab & slot cutouts,
// and watertight thin-wall 3D shell slicing and export (.stl / .3mf).
package nesting

import (
	"errors"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// Sentinel errors returned by nesting, export, and slicer preparation routines.
var (
	ErrInvalidPart      = errors.New("nesting: invalid 2D kit part")
	ErrInvalidStock     = errors.New("nesting: invalid stock sheet specification")
	ErrPartExceedsStock = errors.New("nesting: part exceeds usable stock sheet bounds")
	ErrOverlapDetected  = errors.New("nesting: geometric overlap or spacing violation")
	ErrInvalidHotWire   = errors.New("nesting: invalid 4-axis hot-wire foam core specification")
	ErrInvalidShellSpec = errors.New("nesting: invalid 3D shell slicer specification")
	ErrNonManifoldMesh  = errors.New("nesting: non-manifold or non-watertight triangle mesh")
)

// PartKind classifies a 2D fabricated kit component.
type PartKind string

const (
	PartRib          PartKind = "RIB"
	PartBulkhead     PartKind = "BULKHEAD"
	PartFin          PartKind = "FIN"
	PartFormer       PartKind = "FORMER"
	PartFoamTemplate PartKind = "FOAM_TEMPLATE"
)

// GrainLock constrains part rotation relative to the stock sheet's +X grain axis.
type GrainLock uint8

const (
	// GrainFree allows 0, 90, 180, and 270 degree rotations (isotropic foam/acrylic/metal).
	GrainFree GrainLock = iota
	// GrainLock0 locks the part's grain vector strictly to +0 degrees along sheet +X.
	GrainLock0
	// GrainLock0Or180 allows 0 or 180 degrees so plywood/balsa grain stays parallel to X.
	GrainLock0Or180
)

// TabSlotKind specifies how an interlocking structural feature modifies a 2D part.
type TabSlotKind string

const (
	SlotNotch      TabSlotKind = "SLOT_NOTCH"
	TabProjection  TabSlotKind = "TAB_PROJECTION"
	InteriorCutout TabSlotKind = "INTERIOR_CUTOUT"
)

// TabSlotSpec defines an interlocking slot, notch, or mating tab on a 2D profile.
type TabSlotSpec struct {
	Kind      TabSlotKind `json:"kind"`
	PosFrac   float64     `json:"pos_frac"`   // Normalized X fraction [0.05, 0.95] along part length
	UpperEdge bool        `json:"upper_edge"` // True = upper (+Y) perimeter edge; False = lower (-Y) edge
	WidthMM   float64     `json:"width_mm"`
	DepthMM   float64     `json:"depth_mm"`
}

// KitPart2D describes a 1:1 millimeter 2D profile ready for kerf compensation and sheet nesting.
type KitPart2D struct {
	ID           string          `json:"id"`
	Label        string          `json:"label"`
	Kind         PartKind        `json:"kind"`
	Quantity     int             `json:"quantity"`
	OuterLoop    []math3d.Vec2   `json:"outer_loop"` // Closed 2D polygon in millimeters
	Cutouts      [][]math3d.Vec2 `json:"cutouts,omitempty"`
	TabSlots     []TabSlotSpec   `json:"tab_slots,omitempty"`
	GrainAxisDeg float64         `json:"grain_axis_deg"` // Native grain direction in part coords (default 0 = +X)
	GrainLock    GrainLock       `json:"grain_lock"`
}

// BaffleMode selects internal shear-web reinforcement topology for thin-wall 3D shells.
type BaffleMode string

const (
	BaffleDiagonalLattice BaffleMode = "DIAGONAL_LATTICE"
	BaffleSparShearWebs   BaffleMode = "SPAR_SHEAR_WEBS"
	BaffleVaseSingleWall  BaffleMode = "VASE_SINGLE_WALL"
)

// TriangleMM represents one oriented 3D mesh triangle in millimeters.
type TriangleMM struct {
	N math3d.Vec3 `json:"n"`
	A math3d.Vec3 `json:"a"`
	B math3d.Vec3 `json:"b"`
	C math3d.Vec3 `json:"c"`
}

// AlignmentFeatureReport documents a generated male alignment pin or female socket on a split plane.
type AlignmentFeatureReport struct {
	Role       string      `json:"role"` // "MALE_KEYED_PIN" | "FEMALE_KEYED_SOCKET"
	CenterMM   math3d.Vec3 `json:"center_mm"`
	RadiusMM   float64     `json:"radius_mm"`
	DepthOrHMM float64     `json:"depth_or_h_mm"`
}

// MeshValidationReport summarizes manifoldness and geometric integrity checks on a triangle mesh.
type MeshValidationReport struct {
	TriangleCount    int     `json:"triangle_count"`
	UniqueVertices   int     `json:"unique_vertices"`
	BoundaryEdges    int     `json:"boundary_edges"`
	NonManifoldEdges int     `json:"non_manifold_edges"`
	SignedVolumeMM3  float64 `json:"signed_volume_mm3"`
	Watertight       bool    `json:"watertight"`
}

// ShellSectionMesh represents one print-bed-sized watertight thin-wall shell piece.
type ShellSectionMesh struct {
	Index       int                      `json:"index"`
	Name        string                   `json:"name"`
	ZMinMM      float64                  `json:"z_min_mm"`
	ZMaxMM      float64                  `json:"z_max_mm"`
	HeightMM    float64                  `json:"height_mm"`
	BaffleCount int                      `json:"baffle_count"`
	Pins        []AlignmentFeatureReport `json:"pins,omitempty"`
	Triangles   []TriangleMM             `json:"triangles"`
	Validation  MeshValidationReport     `json:"validation"`
}

// ShellGridS is the fixed chordwise index grid count guaranteeing 1-to-1 vertex
// topology across thin-wall outer skins, hollow internal cells, and alignment bosses.
const ShellGridS = 36

const shellGridS = ShellGridS

// WebBand defines one internal reinforcement web band along the ShellGridS index grid.
type WebBand struct {
	SL, SR  int
	HasBoss bool
}

type webBand = WebBand

// LayerGrid holds outer and inner lofted ring vertices at one Z slice.
type LayerGrid struct {
	ZMM      float64
	UpperOut [ShellGridS + 1]math3d.Vec3
	LowerOut [ShellGridS + 1]math3d.Vec3
	UpperIn  [ShellGridS + 1]math3d.Vec3
	LowerIn  [ShellGridS + 1]math3d.Vec3
}

type layerGrid = LayerGrid

func sanitizeHeaderText(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 32 && c <= 126 {
			b = append(b, c)
		}
	}
	return string(b)
}

func xmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return r.Replace(s)
}

func validateSafeOutputPath(path string) error {
	return safeio.ValidateSafePath(path)
}
