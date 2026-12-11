// Package standards defines ASME Y14.5-2018, ASME Y14.100, ISO 1101, ISO 128,
// and MIL-DTL-31000B aerospace drafting standards, sheet formats, line-weight
// taxonomy, GD&T feature control frames, materials, and hardware catalogs.
package standards

import "fmt"

// SheetFormat identifies standard ISO or ANSI aerospace engineering drawing sheets.
type SheetFormat string

const (
	FormatISOA0 SheetFormat = "ISO_A0"
	FormatISOA1 SheetFormat = "ISO_A1"
	FormatISOA2 SheetFormat = "ISO_A2"
	FormatISOA3 SheetFormat = "ISO_A3"
	FormatANSIE SheetFormat = "ANSI_E"
	FormatANSID SheetFormat = "ANSI_D"
	FormatANSIC SheetFormat = "ANSI_C"
)

// ProjectionAngle specifies first-angle (ISO) or third-angle (ASME) orthographic projection.
type ProjectionAngle string

const (
	ProjectionThirdAngle ProjectionAngle = "THIRD_ANGLE"
	ProjectionFirstAngle ProjectionAngle = "FIRST_ANGLE"
)

// UnitDisplayMode specifies primary/secondary drawing dimension units.
type UnitDisplayMode string

const (
	UnitsMM     UnitDisplayMode = "MM"
	UnitsIN     UnitDisplayMode = "IN"
	UnitsDualMM UnitDisplayMode = "MM_IN" // mm primary, [in] secondary
	UnitsDualIN UnitDisplayMode = "IN_MM" // in primary, [mm] secondary
)

// ReleaseStatus marks the manufacturing release authority of a drawing or TDP.
type ReleaseStatus string

const (
	ReleaseProduction      ReleaseStatus = "PRODUCTION_RELEASE"
	ReleasePrototypeWaiver ReleaseStatus = "PROTOTYPE_WAIVER"
	ReleasePreliminary     ReleaseStatus = "PRELIMINARY_NOT_FOR_MFG"
)

// SheetSpec holds exact sheet dimensions (mm), margins, zone grid, and title block geometry.
type SheetSpec struct {
	Format      SheetFormat
	WidthMM     float64
	HeightMM    float64
	MarginLeft  float64
	MarginRight float64
	MarginTop   float64
	MarginBot   float64
	ZoneRows    int // A..H
	ZoneCols    int // 1..12
	TitleBlockW float64
	TitleBlockH float64
	DefaultProj ProjectionAngle
}

// GetSheetSpec returns the canonical dimensions for a standard ISO/ANSI sheet format.
func GetSheetSpec(f SheetFormat) SheetSpec {
	switch f {
	case FormatISOA0:
		return SheetSpec{FormatISOA0, 1189, 841, 20, 10, 10, 10, 8, 12, 185, 65, ProjectionThirdAngle}
	case FormatISOA1:
		return SheetSpec{FormatISOA1, 841, 594, 20, 10, 10, 10, 6, 8, 185, 65, ProjectionThirdAngle}
	case FormatISOA2:
		return SheetSpec{FormatISOA2, 594, 420, 20, 10, 10, 10, 4, 6, 185, 55, ProjectionThirdAngle}
	case FormatISOA3:
		return SheetSpec{FormatISOA3, 420, 297, 20, 10, 10, 10, 4, 6, 180, 50, ProjectionThirdAngle}
	case FormatANSIE:
		return SheetSpec{FormatANSIE, 1117.6, 863.6, 25.4, 12.7, 12.7, 12.7, 8, 12, 203.2, 76.2, ProjectionThirdAngle}
	case FormatANSID:
		return SheetSpec{FormatANSID, 863.6, 558.8, 25.4, 12.7, 12.7, 12.7, 4, 8, 203.2, 76.2, ProjectionThirdAngle}
	case FormatANSIC:
		return SheetSpec{FormatANSIC, 558.8, 431.8, 19.05, 12.7, 12.7, 12.7, 4, 6, 177.8, 63.5, ProjectionThirdAngle}
	default:
		return SheetSpec{FormatISOA1, 841, 594, 20, 10, 10, 10, 6, 8, 185, 65, ProjectionThirdAngle}
	}
}

// PrintableRect returns the usable drawing area (minX, minY, maxX, maxY) in mm.
func (s SheetSpec) PrintableRect() (float64, float64, float64, float64) {
	return s.MarginLeft + 5, s.MarginBot + 5, s.WidthMM - s.MarginRight - 5, s.HeightMM - s.MarginTop - 5
}

// LayerID enumerates the canonical aerospace CAD/DXF/PDF layer taxonomy.
type LayerID string

const (
	LayerOMLVisible      LayerID = "OML_VISIBLE"
	LayerIMLVisible      LayerID = "IML_VISIBLE"
	LayerHidden          LayerID = "HIDDEN"
	LayerCenterline      LayerID = "CENTERLINE"
	LayerDatumGrid       LayerID = "DATUM_GRID"
	LayerSectionCut      LayerID = "SECTION_CUT"
	LayerDimGDT          LayerID = "DIM_GDT"
	LayerHatch           LayerID = "HATCH"
	LayerCutProfile1To1  LayerID = "CUT_PROFILE_1TO1"
	LayerBendLine        LayerID = "BEND_LINE"
	LayerBendRelief      LayerID = "BEND_RELIEF"
	LayerToolingHole     LayerID = "TOOLING_HOLE"
	LayerPlyBoundary     LayerID = "PLY_BOUNDARY"
	LayerCoreChamfer     LayerID = "CORE_CHAMFER"
	LayerFastenerCallout LayerID = "FASTENER_CALLOUT"
	LayerTitleBlock      LayerID = "TITLE_BLOCK"
	LayerDFMFlag         LayerID = "DFM_FLAG"
	LayerSignatureInk    LayerID = "SIGNATURE_INK"
	LayerApprovalStamp   LayerID = "APPROVAL_STAMP"
)

// HatchPattern selects an ISO 128-50 / ANSI Y14.2M material-specific section hatch.
type HatchPattern string

const (
	HatchAluminum45        HatchPattern = "ALUMINUM_45"
	HatchTitaniumPaired    HatchPattern = "TITANIUM_PAIRED"
	HatchCFRPCross         HatchPattern = "CFRP_CROSS"
	HatchInconelAltDash    HatchPattern = "INCONEL_ALT_DASH"
	HatchDielectricStipple HatchPattern = "DIELECTRIC_STIPPLE"
)

// LayerStyle defines ISO 128 / ASME Y14.2 line weight, dash pattern, print/screen color, and DXF ACI.
type LayerStyle struct {
	ID          LayerID
	WidthMM     float64
	DashMM      []float64 // nil = continuous
	PrintHex    string    // PDF/A archival print color
	ScreenHex   string    // Native Gio Blueprint Studio dark-theme color
	DXFACI      int       // AutoCAD Color Index (1..255)
	DXFLineType string    // CONTINUOUS, DASHED, CENTER, PHANTOM
}

// CanonicalLayers returns the deterministic ordered layer taxonomy with strict
// 4-tier ISO 128-24 / ASME Y14.2M line weight hierarchy (0.70 / 0.42 / 0.24 / 0.14 mm).
func CanonicalLayers() []LayerStyle {
	return []LayerStyle{
		{LayerOMLVisible, 0.70, nil, "#000000", "#E6EDF3", 7, "CONTINUOUS"},
		{LayerIMLVisible, 0.42, nil, "#111111", "#C9D1D9", 7, "CONTINUOUS"},
		{LayerHidden, 0.24, []float64{3.0, 1.4}, "#333333", "#8B949E", 8, "DASHED"},
		{LayerCenterline, 0.14, []float64{12.0, 1.6, 2.0, 1.6}, "#1F4E79", "#58A6FF", 1, "CENTER"},
		{LayerDatumGrid, 0.14, []float64{12.0, 1.6, 2.0, 1.6}, "#2E75B6", "#388BFD", 5, "CENTER"},
		{LayerSectionCut, 0.65, []float64{14.0, 2.0, 2.0, 2.0, 2.0, 2.0}, "#000000", "#F0883E", 3, "PHANTOM"},
		{LayerDimGDT, 0.15, nil, "#000000", "#79C0FF", 4, "CONTINUOUS"},
		{LayerHatch, 0.14, nil, "#444444", "#6E7681", 9, "CONTINUOUS"},
		{LayerCutProfile1To1, 0.28, nil, "#000000", "#3FB950", 3, "CONTINUOUS"},
		{LayerBendLine, 0.24, []float64{5.0, 2.0}, "#B00020", "#F85149", 1, "DASHED"},
		{LayerBendRelief, 0.24, nil, "#000000", "#D29922", 2, "CONTINUOUS"},
		{LayerToolingHole, 0.24, nil, "#6A1B9A", "#BC8CFF", 6, "CONTINUOUS"},
		{LayerPlyBoundary, 0.24, nil, "#00695C", "#39D353", 30, "CONTINUOUS"},
		{LayerCoreChamfer, 0.24, []float64{4.0, 2.0}, "#E65100", "#FFA657", 40, "DASHED"},
		{LayerFastenerCallout, 0.15, nil, "#000000", "#A5D6FF", 4, "CONTINUOUS"},
		{LayerTitleBlock, 0.35, nil, "#000000", "#E6EDF3", 7, "CONTINUOUS"},
		{LayerDFMFlag, 0.35, nil, "#D32F2F", "#FF7B72", 1, "CONTINUOUS"},
		{LayerSignatureInk, 0.26, nil, "#1B3A7A", "#79C0FF", 5, "CONTINUOUS"},
		{LayerApprovalStamp, 0.28, nil, "#B42318", "#FF7B72", 1, "CONTINUOUS"},
	}
}

// StyleForLayer looks up the canonical LayerStyle for a given LayerID.
func StyleForLayer(id LayerID) LayerStyle {
	for _, s := range CanonicalLayers() {
		if s.ID == id {
			return s
		}
	}
	return LayerStyle{id, 0.25, nil, "#000000", "#E6EDF3", 7, "CONTINUOUS"}
}

// GDTSymbol enumerates ASME Y14.5-2018 / ISO 1101 geometric characteristic symbols.
type GDTSymbol string

const (
	GDTProfileSurface   GDTSymbol = "PROFILE_SURFACE"
	GDTProfileLine      GDTSymbol = "PROFILE_LINE"
	GDTFlatness         GDTSymbol = "FLATNESS"
	GDTStraightness     GDTSymbol = "STRAIGHTNESS"
	GDTCircularity      GDTSymbol = "CIRCULARITY"
	GDTCylindricity     GDTSymbol = "CYLINDRICITY"
	GDTParallelism      GDTSymbol = "PARALLELISM"
	GDTPerpendicularity GDTSymbol = "PERPENDICULARITY"
	GDTAngularity       GDTSymbol = "ANGULARITY"
	GDTPosition         GDTSymbol = "POSITION"
	GDTConcentricity    GDTSymbol = "CONCENTRICITY"
	GDTRunout           GDTSymbol = "RUNOUT"
	GDTTotalRunout      GDTSymbol = "TOTAL_RUNOUT"
)

// GDTModifier specifies material condition modifiers (MMC, LMC, RFS).
type GDTModifier string

const (
	ModNone GDTModifier = ""
	ModMMC  GDTModifier = "M"
	ModLMC  GDTModifier = "L"
)

// DatumRef is a single datum reference compartment inside an FCF.
type DatumRef struct {
	Label    string      `json:"label"`
	Modifier GDTModifier `json:"modifier,omitempty"`
}

// FeatureControlFrame represents a complete ASME Y14.5-2018 GD&T Feature Control Frame.
type FeatureControlFrame struct {
	Symbol       GDTSymbol   `json:"symbol"`
	DiameterZone bool        `json:"diameter_zone,omitempty"`
	ToleranceMM  float64     `json:"tolerance_mm"`
	Modifier     GDTModifier `json:"modifier,omitempty"`
	Datums       []DatumRef  `json:"datums,omitempty"`
}

// FormatASCII returns a compact deterministic text representation (e.g. "[PROF_SURF | 0.25 | A | B | C]").
func (f FeatureControlFrame) FormatASCII() string {
	dia := ""
	if f.DiameterZone {
		dia = "DIA "
	}
	mod := ""
	if f.Modifier != ModNone {
		mod = " (" + string(f.Modifier) + ")"
	}
	out := fmt.Sprintf("[%s | %s%.3f%s", f.Symbol, dia, f.ToleranceMM, mod)
	for _, d := range f.Datums {
		dm := ""
		if d.Modifier != ModNone {
			dm = "(" + string(d.Modifier) + ")"
		}
		out += " | " + d.Label + dm
	}
	return out + "]"
}

// SurfaceFinish defines an ASME B46.1 / ISO 1302 surface texture callout.
type SurfaceFinish struct {
	RaMicron      float64 `json:"ra_micron"`
	RzMicron      float64 `json:"rz_micron,omitempty"`
	Lay           string  `json:"lay,omitempty"` // "=", "X", "M", "C", "R"
	MachiningReqd bool    `json:"machining_reqd"`
}

// RevisionEntry records one row in the drawing revision history block.
type RevisionEntry struct {
	Rev         string `json:"rev"`
	Zone        string `json:"zone"`
	Description string `json:"description"`
	Date        string `json:"date"`
	ApprovedBy  string `json:"approved_by"`
}

// TitleBlockData holds all fields rendered in the aerospace title & provenance block.
type TitleBlockData struct {
	Organization   string          `json:"organization"`
	CageCode       string          `json:"cage_code"`
	DrawingTitle   string          `json:"drawing_title"`
	DrawingNumber  string          `json:"drawing_number"`
	PartNumber     string          `json:"part_number"`
	Revision       string          `json:"revision"`
	ReleaseStatus  ReleaseStatus   `json:"release_status"`
	ScaleLabel     string          `json:"scale_label"`
	Units          UnitDisplayMode `json:"units"`
	Projection     ProjectionAngle `json:"projection"`
	MassKg         float64         `json:"mass_kg"`
	MaterialSpec   string          `json:"material_spec"`
	FinishSpec     string          `json:"finish_spec"`
	GeneralTolNote string          `json:"general_tol_note"`
	SheetNumber    int             `json:"sheet_number"`
	TotalSheets    int             `json:"total_sheets"`
	RevisionID     string          `json:"revision_id"`
	ProvenanceHash string          `json:"provenance_hash"`
	DFMSummary     string          `json:"dfm_summary"`
	GeneralNotes   []string        `json:"general_notes,omitempty"`
	DesignedBy     string          `json:"designed_by,omitempty"`
	CheckedBy      string          `json:"checked_by,omitempty"`
	ApprovedBy     string          `json:"approved_by,omitempty"`
	ReleaseDate    string          `json:"release_date,omitempty"`
	Revisions      []RevisionEntry `json:"revisions,omitempty"`
}

// PreferredScales lists ASME/ISO standard drawing scales from largest to smallest.
var PreferredScales = []float64{
	4.0, 2.0, 1.0, 0.5, 0.2, 0.1, 0.05, 0.04, 0.02, 0.01, 0.005, 0.002,
}

// FormatScale returns a canonical scale label such as "1:1", "1:20", or "2:1".
func FormatScale(s float64) string {
	if s >= 1.0 {
		return fmt.Sprintf("%.0f:1", s)
	}
	return fmt.Sprintf("1:%.0f", 1.0/s)
}

// AlloyBendRule holds sheet-metal minimum inside bend radius ratio (R/t) and default K-factor.
type AlloyBendRule struct {
	Alloy        string
	Spec         string
	MinBendRatio float64 // R_inside / t
	DefaultK     float64
	DensityKgM3  float64
	FtyMPa       float64
	FtuMPa       float64
	FbruMPa      float64
}

// AerospaceAlloys is the canonical AMS/MIL metallic material database for DFM, BOM, and unfolding.
var AerospaceAlloys = map[string]AlloyBendRule{
	"AL 2024-T3":   {"AL 2024-T3", "AMS 4037", 3.0, 0.40, 2780, 324, 441, 820},
	"AL 6061-T6":   {"AL 6061-T6", "AMS 4027", 1.5, 0.38, 2700, 276, 310, 607},
	"AL 7050-T7451": {"AL 7050-T7451", "AMS 4050", 4.5, 0.44, 2830, 469, 524, 990},
	"AL 7075-T6":    {"AL 7075-T6", "AMS 4045", 4.0, 0.42, 2810, 503, 572, 1075},
	"AL 7075-T651":  {"AL 7075-T651", "AMS 4078", 4.5, 0.44, 2810, 503, 572, 1075},
	"TI-6AL-4V":    {"TI-6AL-4V", "AMS 4911", 5.0, 0.45, 4430, 880, 950, 1790},
	"4130 STEEL":   {"4130 STEEL", "AMS 6350", 2.0, 0.40, 7850, 517, 655, 1240},
	"INCONEL 718":  {"INCONEL 718", "AMS 5596", 3.0, 0.42, 8190, 1034, 1241, 2100},
}

// LookupAlloy resolves an alloy rule by substring or exact name, defaulting to AL 7075-T6.
func LookupAlloy(spec string) AlloyBendRule {
	if r, ok := AerospaceAlloys[spec]; ok {
		return r
	}
	for k, r := range AerospaceAlloys {
		if containsCI(spec, k) || containsCI(spec, r.Spec) {
			return r
		}
	}
	return AerospaceAlloys["AL 7075-T6"]
}

func containsCI(s, sub string) bool {
	if len(sub) == 0 || len(s) < len(sub) {
		return false
	}
	for i := 0; i <= len(s)-len(sub); i++ {
		match := true
		for j := 0; j < len(sub); j++ {
			a, b := s[i+j], sub[j]
			if a >= 'a' && a <= 'z' {
				a -= 32
			}
			if b >= 'a' && b <= 'z' {
				b -= 32
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
