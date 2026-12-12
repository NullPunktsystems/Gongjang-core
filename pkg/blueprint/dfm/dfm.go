// Package dfm implements Gongjang-core's 24-rule Design for Manufacturability
// (DFM) Release Gate validator (DFM-001 through DFM-024) and generic physical
// buildability & assembly clearance checker. Any HARD_BLOCK violation prevents
// PRODUCTION_RELEASE until resolved or explicitly waived to PROTOTYPE_WAIVER.
package dfm

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Severity classifies DFM findings as release-blocking or advisory.
type Severity string

const (
	SeverityHardBlock Severity = "HARD_BLOCK"
	SeverityBlock     Severity = SeverityHardBlock
	SeverityWarning   Severity = "WARNING"
)

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func allFinite(vals ...float64) bool {
	for _, v := range vals {
		if !isFinite(v) {
			return false
		}
	}
	return true
}

// Finding records a single DFM violation with 2D sheet & 3D CAD anchors.
type Finding struct {
	RuleID          string      `json:"rule_id"`
	Category        string      `json:"category"`
	Severity        Severity    `json:"severity"`
	PartNumber      string      `json:"part_number"`
	SheetID         string      `json:"sheet_id,omitempty"`
	SheetPosMM      math3d.Vec2 `json:"sheet_pos_mm,omitempty"`
	WorldPosM       math3d.Vec3 `json:"world_pos_m,omitempty"`
	MeasuredValue   float64     `json:"measured_value"`
	LimitValue      float64     `json:"limit_value"`
	Units           string      `json:"units"`
	Message         string      `json:"message"`
	RemediationHint string      `json:"remediation_hint"`
}

// AuditInput aggregates all manufacturing metrics checked by DFM-001..024.
type AuditInput struct {
	PartNumber            string
	MaterialSpec          string
	ThicknessMM           float64
	InsideBendRadiusMM    float64
	FlangeLengthMM        float64
	HasBendRelief         bool
	HoleToBendDistMM      float64
	FastenerDiaMM         float64
	FastenerEdgeDistMM    float64
	FastenerPitchMM       float64
	ToolAccessClear       bool
	CountersinkDepthMM    float64
	SkinThicknessMM       float64
	IsCompositeFastener   bool
	PocketCornerRadiusMM  float64
	MinCutterRadiusMM     float64
	PocketDepthRatio      float64
	MinWallThicknessMM    float64
	HasImpossibleUndercut bool
	PlyDropOffRatio       float64 // dt/ds (must be <= 0.05 for 1:20)
	MinPlyAreaMM2         float64
	DrapingShearDeg       float64
	CoreChamferDeg        float64
	TrailingEdgeThickMM   float64
	IsCompositeTE         bool
	MaxBRepGapM           float64
	StaticClashMM         float64
	KinematicClashMM      float64
	MinStructuralMoS      float64
	TubeBendRatioRD       float64
	FuelElecSepMM         float64
	PitotCleanRadiusMM    float64
	Has321ToolingHoles    bool
	SheetTextOverlaps     int
	MaxBuyToFlyRatio      float64
}

// DefaultCleanAuditInput returns a fully compliant production-ready AuditInput
// (zero violations across all 24 DFM rules).
func DefaultCleanAuditInput(partNumber, materialSpec string) AuditInput {
	if materialSpec == "" {
		materialSpec = "AL 7075-T6"
	}
	alloy := standards.LookupAlloy(materialSpec)
	thicknessMM := 2.0
	bendR := math.Max(10.5, alloy.MinBendRatio*thicknessMM+0.5)
	flangeMM := math.Max(20.0, 4.0*thicknessMM+bendR+2.0)
	h2bMM := math.Max(14.0, 2.0*thicknessMM+bendR+1.5)
	return AuditInput{
		PartNumber:           partNumber,
		MaterialSpec:         materialSpec,
		ThicknessMM:          thicknessMM,
		InsideBendRadiusMM:   bendR,
		FlangeLengthMM:       flangeMM,
		HasBendRelief:        true,
		HoleToBendDistMM:     h2bMM,
		FastenerDiaMM:        4.7625,
		FastenerEdgeDistMM:   10.5, // >= 2.0D
		FastenerPitchMM:      24.0, // 5.0D in [4D, 8D]
		ToolAccessClear:      true,
		CountersinkDepthMM:   1.0,
		SkinThicknessMM:      2.0, // 1.0 <= 0.70*2.0
		PocketCornerRadiusMM: 4.0,
		MinCutterRadiusMM:    3.0,
		PocketDepthRatio:     3.5,
		MinWallThicknessMM:   1.5,
		PlyDropOffRatio:      0.04, // 1:25 <= 1:20
		MinPlyAreaMM2:        2500.0,
		DrapingShearDeg:      8.0,
		CoreChamferDeg:       25.0,
		TrailingEdgeThickMM:  1.0,
		MaxBRepGapM:          1e-7,
		StaticClashMM:        0.0,
		KinematicClashMM:     0.0,
		MinStructuralMoS:     0.25,
		TubeBendRatioRD:      3.5,
		FuelElecSepMM:        65.0,
		PitotCleanRadiusMM:   180.0,
		Has321ToolingHoles:   true,
		SheetTextOverlaps:    0,
		MaxBuyToFlyRatio:     6.5,
	}
}

// Report summarizes the outcome of the 24-rule DFM Release Gate and physical buildability checks.
type Report struct {
	Passed        bool                    `json:"passed"`
	ReleaseStatus standards.ReleaseStatus `json:"release_status"`
	HardBlocks    int                     `json:"hard_blocks"`
	Warnings      int                     `json:"warnings"`
	RulesChecked  int                     `json:"rules_checked"`
	Findings      []Finding               `json:"findings,omitempty"`
	Buildability  *BuildabilityReport     `json:"buildability,omitempty"`
}

// Audit runs both the 24-rule manufacturing DFM gate (Validate) and the generic
// physical buildability gate (EvaluateBuildability).
func Audit(assy *BuildAssembly, in AuditInput, allowPrototypeWaiver bool) Report {
	rep := Validate(in, allowPrototypeWaiver)
	if assy != nil {
		bRep := EvaluateBuildability(*assy)
		rep.Buildability = &bRep
		if len(bRep.Findings) > 0 {
			rep.Findings = append(rep.Findings, bRep.Findings...)
			rep.HardBlocks += bRep.BlockerCount
			rep.Warnings += bRep.WarningCount
		}
		if rep.HardBlocks > 0 {
			rep.Passed = false
			if allowPrototypeWaiver {
				rep.ReleaseStatus = standards.ReleasePrototypeWaiver
			} else {
				rep.ReleaseStatus = standards.ReleasePreliminary
			}
		}
	}
	return rep
}

// Validate evaluates all 24 DFM rules (DFM-001 through DFM-024) deterministically.
func Validate(in AuditInput, allowPrototypeWaiver bool) Report {
	alloy := standards.LookupAlloy(in.MaterialSpec)
	var findings []Finding
	add := func(id, cat string, sev Severity, meas, lim float64, unit, msg, hint string) {
		if !isFinite(meas) {
			meas = 0
		}
		if !isFinite(lim) {
			lim = 0
		}
		findings = append(findings, Finding{
			RuleID: id, Category: cat, Severity: sev, PartNumber: in.PartNumber,
			MeasuredValue: meas, LimitValue: lim, Units: unit, Message: msg, RemediationHint: hint,
		})
	}
	addNonFinite := func(id, cat, metric string) {
		add(id, cat, SeverityHardBlock, 0, 0, "invalid",
			fmt.Sprintf("Non-finite (NaN/Inf) metric in %s (%s)", id, metric),
			"Resolve upstream NaN/Inf calculation before release")
	}

	// DFM-001: Minimum inside bend radius.
	if !allFinite(in.ThicknessMM, in.InsideBendRadiusMM) {
		addNonFinite("DFM-001", "SHEET_METAL", "ThicknessMM/InsideBendRadiusMM")
	} else {
		minR := alloy.MinBendRatio * in.ThicknessMM
		if in.InsideBendRadiusMM < minR-1e-6 {
			add("DFM-001", "SHEET_METAL", SeverityHardBlock, in.InsideBendRadiusMM, minR, "mm",
				fmt.Sprintf("Bend radius %.2fmm < min %.2fmm for %s", in.InsideBendRadiusMM, minR, alloy.Alloy),
				"Increase inside bend radius or switch to a more formable temper")
		}
	}
	// DFM-002: Minimum flange length >= 4t + R_in.
	if !allFinite(in.ThicknessMM, in.InsideBendRadiusMM, in.FlangeLengthMM) {
		addNonFinite("DFM-002", "SHEET_METAL", "FlangeLengthMM")
	} else {
		minFlange := 4.0*in.ThicknessMM + in.InsideBendRadiusMM
		if in.FlangeLengthMM < minFlange-1e-6 {
			add("DFM-002", "SHEET_METAL", SeverityHardBlock, in.FlangeLengthMM, minFlange, "mm",
				"Flange length below press-brake minimum 4t + R_in", "Extend flange length")
		}
	}
	// DFM-003: Bend relief notch.
	if !in.HasBendRelief {
		add("DFM-003", "SHEET_METAL", SeverityHardBlock, 0, 1, "bool",
			"Missing bend relief notch at flange intersection", "Add rectangular/obround relief (w>=t, d>=R+t)")
	}
	// DFM-004: Hole-to-bend distance >= 2t + R_in.
	if !allFinite(in.ThicknessMM, in.InsideBendRadiusMM, in.HoleToBendDistMM) {
		addNonFinite("DFM-004", "SHEET_METAL", "HoleToBendDistMM")
	} else {
		minH2B := 2.0*in.ThicknessMM + in.InsideBendRadiusMM
		if in.HoleToBendDistMM < minH2B-1e-6 {
			add("DFM-004", "SHEET_METAL", SeverityHardBlock, in.HoleToBendDistMM, minH2B, "mm",
				"Hole too close to bend tangent (distortion risk)", "Shift hole away from bend line")
		}
	}
	// DFM-005: Fastener edge distance (>= 2.0D metal / >= 3.0D composite).
	if !allFinite(in.FastenerDiaMM, in.FastenerEdgeDistMM) {
		addNonFinite("DFM-005", "FASTENERS", "FastenerDiaMM/FastenerEdgeDistMM")
	} else {
		edgeMult := 2.0
		if in.IsCompositeFastener {
			edgeMult = 3.0
		}
		minEdge := edgeMult * in.FastenerDiaMM
		if in.FastenerEdgeDistMM < minEdge-1e-6 {
			add("DFM-005", "FASTENERS", SeverityHardBlock, in.FastenerEdgeDistMM, minEdge, "mm",
				fmt.Sprintf("Fastener edge distance %.2fmm < %.1fD (%.2fmm)", in.FastenerEdgeDistMM, edgeMult, minEdge),
				"Increase flange width or reduce fastener diameter")
		}
	}
	// DFM-006: Fastener pitch in [4.0D, 8.0D].
	if !allFinite(in.FastenerDiaMM, in.FastenerPitchMM) {
		addNonFinite("DFM-006", "FASTENERS", "FastenerPitchMM")
	} else if in.FastenerPitchMM < 4.0*in.FastenerDiaMM-1e-6 || in.FastenerPitchMM > 8.0*in.FastenerDiaMM+1e-6 {
		add("DFM-006", "FASTENERS", SeverityHardBlock, in.FastenerPitchMM, 4.0*in.FastenerDiaMM, "mm",
			"Fastener pitch outside [4.0D, 8.0D] envelope", "Adjust fastener spacing")
	}
	// DFM-007: Tool-access clearance.
	if !in.ToolAccessClear {
		add("DFM-007", "FASTENERS", SeverityHardBlock, 0, 1, "bool",
			"Wrench / bucking-bar tool-access clash detected", "Relocate fastener or switch to blind fastener")
	}
	// DFM-008: Countersink depth <= 0.70*t_skin.
	if !allFinite(in.CountersinkDepthMM, in.SkinThicknessMM) {
		addNonFinite("DFM-008", "FASTENERS", "CountersinkDepthMM/SkinThicknessMM")
	} else {
		maxCSK := 0.70 * in.SkinThicknessMM
		if in.CountersinkDepthMM > maxCSK+1e-6 {
			add("DFM-008", "FASTENERS", SeverityHardBlock, in.CountersinkDepthMM, maxCSK, "mm",
				"Countersink knife-edge exceeds 70% of skin gauge", "Thicken skin, dimple, or use reduced-head flush fastener")
		}
	}
	// DFM-009: CNC pocket corner radius & aspect ratio.
	if !allFinite(in.PocketCornerRadiusMM, in.MinCutterRadiusMM, in.PocketDepthRatio) {
		addNonFinite("DFM-009", "CNC", "PocketCornerRadiusMM/MinCutterRadiusMM/PocketDepthRatio")
	} else if in.PocketCornerRadiusMM < in.MinCutterRadiusMM-1e-6 || in.PocketDepthRatio > 6.0+1e-6 {
		add("DFM-009", "CNC", SeverityHardBlock, in.PocketCornerRadiusMM, in.MinCutterRadiusMM, "mm",
			"Pocket corner radius < cutter radius or depth/diameter > 6.0", "Increase internal fillet or reduce pocket depth")
	}
	// DFM-010: Minimum machined wall thickness (>= 0.8mm Al / 1.0mm Ti/Steel).
	if !isFinite(in.MinWallThicknessMM) {
		addNonFinite("DFM-010", "CNC", "MinWallThicknessMM")
	} else {
		minWall := 0.80
		if alloy.DensityKgM3 > 4000 {
			minWall = 1.00
		}
		if in.MinWallThicknessMM < minWall-1e-6 {
			add("DFM-010", "CNC", SeverityHardBlock, in.MinWallThicknessMM, minWall, "mm",
				"Machined web/wall below chatter-free minimum thickness", "Increase web gauge")
		}
	}
	// DFM-011: Impossible undercut.
	if in.HasImpossibleUndercut {
		add("DFM-011", "CNC", SeverityHardBlock, 1, 0, "bool",
			"Impossible CNC undercut / 5-axis shank collision", "Split part or remove undercut")
	}
	// DFM-012: Composite ply drop-off ratio <= 1:20 (0.05).
	if !isFinite(in.PlyDropOffRatio) {
		addNonFinite("DFM-012", "COMPOSITE", "PlyDropOffRatio")
	} else if in.PlyDropOffRatio > 0.05+1e-6 {
		add("DFM-012", "COMPOSITE", SeverityHardBlock, in.PlyDropOffRatio, 0.05, "ratio",
			"Composite ply drop-off steeper than 1:20 delamination limit", "Stagger ply terminations")
	}
	// DFM-013: Minimum ply area & draping shear.
	if !allFinite(in.MinPlyAreaMM2, in.DrapingShearDeg) {
		addNonFinite("DFM-013", "COMPOSITE", "MinPlyAreaMM2/DrapingShearDeg")
	} else if in.MinPlyAreaMM2 < 400.0 || in.DrapingShearDeg > 15.0 {
		add("DFM-013", "COMPOSITE", SeverityWarning, in.DrapingShearDeg, 15.0, "deg",
			"Small ply patch (<400mm2) or draping shear > 15 deg", "Insert ply dart or merge ply boundary")
	}
	// DFM-014: Core chamfer angle <= 30 deg.
	if !isFinite(in.CoreChamferDeg) {
		addNonFinite("DFM-014", "COMPOSITE", "CoreChamferDeg")
	} else if in.CoreChamferDeg > 30.0+1e-6 {
		add("DFM-014", "COMPOSITE", SeverityHardBlock, in.CoreChamferDeg, 30.0, "deg",
			"Sandwich core chamfer angle > 30 deg (crushing/bridging risk)", "Reduce core ramp angle to 20-30 deg")
	}
	// DFM-015: Machinable edge thickness.
	if !isFinite(in.TrailingEdgeThickMM) {
		addNonFinite("DFM-015", "OML", "TrailingEdgeThickMM")
	} else {
		minTE := 0.80
		if in.IsCompositeTE {
			minTE = 0.50
		}
		if in.TrailingEdgeThickMM < minTE-1e-6 {
			add("DFM-015", "OML", SeverityHardBlock, in.TrailingEdgeThickMM, minTE, "mm",
				"Edge thickness below machinable/molded minimum", "Blunt edge to >= 0.50mm (CFRP) or 0.80mm (Al)")
		}
	}
	// DFM-016: B-Rep watertight edge gap <= 1e-5 m.
	if !isFinite(in.MaxBRepGapM) {
		addNonFinite("DFM-016", "OML", "MaxBRepGapM")
	} else if in.MaxBRepGapM > 1e-5 {
		add("DFM-016", "OML", SeverityHardBlock, in.MaxBRepGapM, 1e-5, "m",
			"B-Rep surface seam gap exceeds 0.01mm watertight tolerance", "Re-stitch trimmed NURBS edges")
	}
	// DFM-017: Static 3D solid-solid clash (> 0.05mm).
	if !isFinite(in.StaticClashMM) {
		addNonFinite("DFM-017", "CLASH", "StaticClashMM")
	} else if in.StaticClashMM > 0.05 {
		add("DFM-017", "CLASH", SeverityHardBlock, in.StaticClashMM, 0.05, "mm",
			"Unresolved static 3D interference/clash between internal parts", "Trim conflicting geometry")
	}
	// DFM-018: Dynamic kinematic swept clash (> 0.05mm).
	if !isFinite(in.KinematicClashMM) {
		addNonFinite("DFM-018", "KINEMATICS", "KinematicClashMM")
	} else if in.KinematicClashMM > 0.05 {
		add("DFM-018", "KINEMATICS", SeverityHardBlock, in.KinematicClashMM, 0.05, "mm",
			"Articulated mechanism clash across swept motion envelope", "Increase cove/travel clearance")
	}
	// DFM-019: Structural Margin of Safety >= 0.0.
	if !isFinite(in.MinStructuralMoS) {
		addNonFinite("DFM-019", "STRUCTURES", "MinStructuralMoS")
	} else if in.MinStructuralMoS < 0.0 {
		add("DFM-019", "STRUCTURES", SeverityHardBlock, in.MinStructuralMoS, 0.0, "MoS",
			fmt.Sprintf("Negative structural Margin of Safety (MoS = %.3f < 0)", in.MinStructuralMoS),
			"Increase structural section gauge or upgrade alloy")
	}
	// DFM-020: Systems routing bend radius >= 3D & fluid/elec separation >= 50mm.
	if !allFinite(in.TubeBendRatioRD, in.FuelElecSepMM) {
		addNonFinite("DFM-020", "SYSTEMS", "TubeBendRatioRD/FuelElecSepMM")
	} else if in.TubeBendRatioRD < 3.0-1e-6 || in.FuelElecSepMM < 50.0-1e-6 {
		add("DFM-020", "SYSTEMS", SeverityHardBlock, in.FuelElecSepMM, 50.0, "mm",
			"Plumbing bend radius < 3D or fluid-to-power separation < 50mm", "Reroute harness/tubing")
	}
	// DFM-021: Sensor flush zone >= 150mm.
	if !isFinite(in.PitotCleanRadiusMM) {
		addNonFinite("DFM-021", "SYSTEMS", "PitotCleanRadiusMM")
	} else if in.PitotCleanRadiusMM < 150.0 {
		add("DFM-021", "SYSTEMS", SeverityWarning, in.PitotCleanRadiusMM, 150.0, "mm",
			"Fastener or step within 150mm of static sensor port", "Clear sensor port flush zone")
	}
	// DFM-022: 3-2-1 datum tooling pin bores.
	if !in.Has321ToolingHoles {
		add("DFM-022", "TOOLING", SeverityWarning, 0, 1, "bool",
			"Missing 3-2-1 jig alignment tooling pin bores", "Add datum tooling pin bores to fabricated parts")
	}
	// DFM-023: Zero overlapping text/dimensions on sheets.
	if in.SheetTextOverlaps > 0 {
		add("DFM-023", "DRAWINGS", SeverityHardBlock, float64(in.SheetTextOverlaps), 0, "count",
			"Overlapping text/dimension bounding boxes detected on sheet", "Re-run collision-free layout pagination")
	}
	// DFM-024: Excessive buy-to-fly ratio (> 15.0).
	if !isFinite(in.MaxBuyToFlyRatio) {
		addNonFinite("DFM-024", "COST", "MaxBuyToFlyRatio")
	} else if in.MaxBuyToFlyRatio > 15.0 {
		add("DFM-024", "COST", SeverityWarning, in.MaxBuyToFlyRatio, 15.0, "ratio",
			"Buy-to-fly ratio exceeds 15:1 hog-out threshold", "Consider near-net forging or built-up assembly")
	}

	hardBlocks, warnings := 0, 0
	for _, f := range findings {
		if f.Severity == SeverityHardBlock {
			hardBlocks++
		} else {
			warnings++
		}
	}

	status := standards.ReleaseProduction
	passed := true
	if hardBlocks > 0 {
		passed = false
		if allowPrototypeWaiver {
			status = standards.ReleasePrototypeWaiver
		} else {
			status = standards.ReleasePreliminary
		}
	}
	return Report{
		Passed:        passed,
		ReleaseStatus: status,
		HardBlocks:    hardBlocks,
		Warnings:      warnings,
		RulesChecked:  24,
		Findings:      findings,
	}
}

// SummaryLine returns a compact string suitable for the drawing title block.
func (r Report) SummaryLine() string {
	if r.HardBlocks == 0 {
		return fmt.Sprintf("PASS (0 BLOCKS, %d WARN)", r.Warnings)
	}
	return fmt.Sprintf("BLOCKED (%d BLOCKS, %d WARN)", r.HardBlocks, r.Warnings)
}
