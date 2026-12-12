package dfm

import (
	"fmt"
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// BuildabilityStatus summarizes physical buildability & structural feasibility.
type BuildabilityStatus string

const (
	StatusBuildable   BuildabilityStatus = "BUILDABLE"
	StatusWarnings    BuildabilityStatus = "WARNINGS"
	StatusUnbuildable BuildabilityStatus = "UNBUILDABLE"
)

// BuildPart describes one physical 3D component inside a BuildAssembly.
type BuildPart struct {
	ID              string       `json:"id"`
	Name            string       `json:"name"`
	Category        string       `json:"category"` // e.g. "structure", "payload", "power", "fluid"
	IsPrimary       bool         `json:"is_primary"`
	BoundsM         math3d.BBox3 `json:"bounds_m"`
	WallThicknessMM float64      `json:"wall_thickness_mm,omitempty"`
	AllowOverlap    bool         `json:"allow_overlap,omitempty"`
	ToolReachMM     float64      `json:"tool_reach_mm,omitempty"`
	MaxToolReachMM  float64      `json:"max_tool_reach_mm,omitempty"`
}

// PlumbingRun describes a fluid, hydraulic, pneumatic, or electrical routing run.
type PlumbingRun struct {
	ID                  string        `json:"id"`
	Kind                string        `json:"kind"` // "fuel", "coolant", "hydraulic", "electrical"
	OuterDiameterMM     float64       `json:"outer_diameter_mm"`
	MinBendRadiusMM     float64       `json:"min_bend_radius_mm"`
	WaypointsM          []math3d.Vec3 `json:"waypoints_m,omitempty"`
	NearestElectricalMM float64       `json:"nearest_electrical_mm,omitempty"`
}

// BuildAssembly is the domain-agnostic physical assembly evaluated by EvaluateBuildability.
type BuildAssembly struct {
	AssemblyID    string        `json:"assembly_id"`
	OuterEnvelope *math3d.BBox3 `json:"outer_envelope,omitempty"`
	AttachTolM    float64       `json:"attach_tol_m,omitempty"` // default 0.05m
	ClashTolMM    float64       `json:"clash_tol_mm,omitempty"` // default 0.05mm
	Parts         []BuildPart   `json:"parts"`
	Plumbing      []PlumbingRun `json:"plumbing,omitempty"`
}

// BuildabilityReport summarizes the physical buildability & assembly feasibility gate.
type BuildabilityReport struct {
	Buildable           bool               `json:"buildable"`
	Status              BuildabilityStatus `json:"status"`
	BlockerCount        int                `json:"blocker_count"`
	WarningCount        int                `json:"warning_count"`
	FailingComponentIDs []string           `json:"failing_component_ids,omitempty"`
	Findings            []Finding          `json:"findings,omitempty"`
}

// EvaluateBuildability runs domain-agnostic physical buildability checks:
// finite geometry, wall thickness, structural attachment, solid-solid clashes,
// outer envelope containment, tool reach, and plumbing/electrical separation.
func EvaluateBuildability(assy BuildAssembly) BuildabilityReport {
	var findings []Finding
	failingSet := make(map[string]struct{})

	add := func(ruleID, category string, sev Severity, compID string, meas, lim float64, unit, msg, hint string) {
		if !isFinite(meas) {
			meas = 0
		}
		if !isFinite(lim) {
			lim = 0
		}
		findings = append(findings, Finding{
			RuleID:          ruleID,
			Category:        category,
			Severity:        sev,
			PartNumber:      compID,
			MeasuredValue:   meas,
			LimitValue:      lim,
			Units:           unit,
			Message:         msg,
			RemediationHint: hint,
		})
		if sev == SeverityBlock && compID != "" {
			failingSet[compID] = struct{}{}
		}
	}

	if len(assy.Parts) == 0 {
		add("BUILD-GEOM-001", "GEOMETRY", SeverityBlock, assy.AssemblyID, 0, 1, "parts",
			"Assembly contains zero physical parts", "Add at least one structural part")
		return finalizeBuildability(findings, failingSet)
	}

	attachTol := assy.AttachTolM
	if attachTol <= 0 {
		attachTol = 0.05
	}
	clashTolM := assy.ClashTolMM * 1e-3
	if clashTolM <= 0 {
		clashTolM = 0.05e-3
	}

	var primaries []BuildPart
	for i, p := range assy.Parts {
		pid := p.ID
		if pid == "" {
			pid = fmt.Sprintf("part_%d", i)
		}
		if !bboxFinite(p.BoundsM) || p.BoundsM.Min.X > p.BoundsM.Max.X || p.BoundsM.Min.Y > p.BoundsM.Max.Y || p.BoundsM.Min.Z > p.BoundsM.Max.Z {
			add("BUILD-GEOM-001", "GEOMETRY", SeverityBlock, pid, 0, 1, "m",
				fmt.Sprintf("Part %s has invalid or non-finite 3D bounding box", pid),
				"Fix degenerate or NaN part dimensions")
			continue
		}
		if p.IsPrimary {
			primaries = append(primaries, p)
		}
		if p.WallThicknessMM > 0 {
			if p.WallThicknessMM < 0.8 {
				add("BUILD-STRUCT-001", "STRUCTURES", SeverityBlock, pid, p.WallThicknessMM, 0.8, "mm",
					fmt.Sprintf("Part %s wall thickness %.2f mm below 0.80 mm minimum gauge", pid, p.WallThicknessMM),
					"Increase wall thickness to >= 0.80 mm")
			} else if p.WallThicknessMM > 120.0 {
				add("BUILD-STRUCT-002", "STRUCTURES", SeverityWarning, pid, p.WallThicknessMM, 120.0, "mm",
					fmt.Sprintf("Part %s wall thickness %.1f mm exceeds 120 mm weight threshold", pid, p.WallThicknessMM),
					"Reduce wall thickness or pocket out excess mass")
			}
		}
		if p.ToolReachMM > 0 && p.MaxToolReachMM > 0 && p.ToolReachMM > p.MaxToolReachMM {
			add("BUILD-TOOL-001", "MACHINING", SeverityBlock, pid, p.ToolReachMM, p.MaxToolReachMM, "mm",
				fmt.Sprintf("Part %s requires %.1f mm tool reach > %.1f mm limit", pid, p.ToolReachMM, p.MaxToolReachMM),
				"Reduce pocket depth or split into bolted sub-parts")
		}
		if assy.OuterEnvelope != nil && !p.IsPrimary {
			protrusionM := envelopeProtrusionM(p.BoundsM, *assy.OuterEnvelope)
			if protrusionM > attachTol {
				add("BUILD-PACK-001", "PACKAGING", SeverityBlock, pid, protrusionM*1000.0, attachTol*1000.0, "mm",
					fmt.Sprintf("Part %s protrudes %.1f mm outside assembly outer envelope", pid, protrusionM*1000.0),
					"Shift part inward or enlarge housing envelope")
			}
		}
	}

	// Structural attachment check: non-primary parts must lie within attachTol of a primary structure.
	if len(primaries) > 0 {
		for _, p := range assy.Parts {
			if p.IsPrimary || !bboxFinite(p.BoundsM) {
				continue
			}
			minGap := math.Inf(1)
			for _, prim := range primaries {
				if g := bboxGapM(p.BoundsM, prim.BoundsM); g < minGap {
					minGap = g
				}
			}
			if minGap > attachTol {
				add("BUILD-ATTACH-001", "CONNECTIVITY", SeverityBlock, p.ID, minGap*1000.0, attachTol*1000.0, "mm",
					fmt.Sprintf("Part %s is floating %.1f mm away from primary structure", p.ID, minGap*1000.0),
					"Attach part to primary structure or add mounting bracket")
			}
		}
	}

	// Pairwise solid-solid clash check between non-primary parts.
	for i := 0; i < len(assy.Parts); i++ {
		a := assy.Parts[i]
		if a.IsPrimary || a.AllowOverlap || !bboxFinite(a.BoundsM) {
			continue
		}
		for j := i + 1; j < len(assy.Parts); j++ {
			b := assy.Parts[j]
			if b.IsPrimary || b.AllowOverlap || !bboxFinite(b.BoundsM) {
				continue
			}
			penM := bboxPenetrationM(a.BoundsM, b.BoundsM)
			if penM > clashTolM {
				add("BUILD-CLASH-001", "CLASH", SeverityBlock, a.ID, penM*1000.0, clashTolM*1000.0, "mm",
					fmt.Sprintf("Static 3D clash (%.2f mm) between %s and %s", penM*1000.0, a.ID, b.ID),
					"Relocate or resize interfering components")
			}
		}
	}

	// Plumbing / routing bend radius and fluid-to-electrical separation checks.
	for _, run := range assy.Plumbing {
		if run.OuterDiameterMM > 0 && run.MinBendRadiusMM > 0 {
			rd := run.MinBendRadiusMM / run.OuterDiameterMM
			if rd < 3.0-1e-6 {
				add("BUILD-PIPE-001", "SYSTEMS", SeverityBlock, run.ID, rd, 3.0, "R/D",
					fmt.Sprintf("Routing run %s bend ratio %.2fD < 3.0D minimum", run.ID, rd),
					"Increase bend radius to >= 3.0 * OD")
			}
		}
		if (run.Kind == "fuel" || run.Kind == "hydraulic") && run.NearestElectricalMM > 0 && run.NearestElectricalMM < 50.0 {
			add("BUILD-PIPE-002", "SYSTEMS", SeverityBlock, run.ID, run.NearestElectricalMM, 50.0, "mm",
				fmt.Sprintf("Fluid run %s within %.1f mm of electrical harness (< 50 mm)", run.ID, run.NearestElectricalMM),
				"Reroute fluid line or add fire-rated barrier")
		}
	}

	return finalizeBuildability(findings, failingSet)
}

func finalizeBuildability(findings []Finding, failingSet map[string]struct{}) BuildabilityReport {
	blockers, warns := 0, 0
	for _, f := range findings {
		if f.Severity == SeverityBlock {
			blockers++
		} else {
			warns++
		}
	}
	failingIDs := make([]string, 0, len(failingSet))
	for id := range failingSet {
		failingIDs = append(failingIDs, id)
	}
	sort.Strings(failingIDs)

	status := StatusBuildable
	if blockers > 0 {
		status = StatusUnbuildable
	} else if warns > 0 {
		status = StatusWarnings
	}
	return BuildabilityReport{
		Buildable:           blockers == 0,
		Status:              status,
		BlockerCount:        blockers,
		WarningCount:        warns,
		FailingComponentIDs: failingIDs,
		Findings:            findings,
	}
}

func bboxFinite(b math3d.BBox3) bool {
	return allFinite(b.Min.X, b.Min.Y, b.Min.Z, b.Max.X, b.Max.Y, b.Max.Z)
}

func bboxGapM(a, b math3d.BBox3) float64 {
	dx := math.Max(0, math.Max(a.Min.X-b.Max.X, b.Min.X-a.Max.X))
	dy := math.Max(0, math.Max(a.Min.Y-b.Max.Y, b.Min.Y-a.Max.Y))
	dz := math.Max(0, math.Max(a.Min.Z-b.Max.Z, b.Min.Z-a.Max.Z))
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

func bboxPenetrationM(a, b math3d.BBox3) float64 {
	ox := math.Min(a.Max.X, b.Max.X) - math.Max(a.Min.X, b.Min.X)
	oy := math.Min(a.Max.Y, b.Max.Y) - math.Max(a.Min.Y, b.Min.Y)
	oz := math.Min(a.Max.Z, b.Max.Z) - math.Max(a.Min.Z, b.Min.Z)
	if ox <= 0 || oy <= 0 || oz <= 0 {
		return 0
	}
	return math.Min(ox, math.Min(oy, oz))
}

func envelopeProtrusionM(part, env math3d.BBox3) float64 {
	p := 0.0
	p = math.Max(p, env.Min.X-part.Min.X)
	p = math.Max(p, part.Max.X-env.Max.X)
	p = math.Max(p, env.Min.Y-part.Min.Y)
	p = math.Max(p, part.Max.Y-env.Max.Y)
	p = math.Max(p, env.Min.Z-part.Min.Z)
	p = math.Max(p, part.Max.Z-env.Max.Z)
	return p
}
