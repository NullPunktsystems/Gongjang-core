// Package plm implements Unified Requirements Traceability, Verification,
// suspect-link tracking across model revisions, and Engineering Change Notice
// (ECN) governance workflows for aerospace vehicle design.
package plm

import (
	"math"
	"strings"
)

// Requirement categories.
const (
	CatPerformance   = "Performance"
	CatStealth       = "Stealth"
	CatStructures    = "Structures"
	CatStability     = "Stability"
	CatManufacturing = "Manufacturing"
)

// Verification statuses.
const (
	StatusPass = "PASS"
	StatusFail = "FAIL"
)

// Requirement defines a traceable, machine-verifiable aerospace design requirement.
type Requirement struct {
	ID               string  `json:"id"`
	Title            string  `json:"title"`
	Category         string  `json:"category"` // Performance|Stealth|Structures|Stability|Manufacturing
	MetricKey        string  `json:"metric_key"`
	Op               string  `json:"op"` // >= | <= | ==
	Target           float64 `json:"target"`
	Unit             string  `json:"unit"`
	Rationale        string  `json:"rationale"`
	BaselineRevision string  `json:"baseline_revision,omitempty"`
}

// RequirementResult holds the verification outcome for a single requirement.
type RequirementResult struct {
	Requirement   Requirement `json:"requirement"`
	Status        string      `json:"status"` // PASS | FAIL
	Actual        float64     `json:"actual"`
	HasActual     bool        `json:"has_actual"`
	Margin        float64     `json:"margin"` // Positive means passing margin; negative means shortfall
	SuspectLink   bool        `json:"suspect_link"`
	SuspectReason string      `json:"suspect_reason,omitempty"`
}

// VerificationReport summarizes compliance across a requirements baseline.
type VerificationReport struct {
	RevisionID         string              `json:"revision_id,omitempty"`
	BaselineRevisionID string              `json:"baseline_revision_id,omitempty"`
	TotalCount         int                 `json:"total_count"`
	PassedCount        int                 `json:"passed_count"`
	FailedCount        int                 `json:"failed_count"`
	SuspectCount       int                 `json:"suspect_count"`
	CompliancePct      float64             `json:"compliance_pct"`
	AllPassed          bool                `json:"all_passed"`
	Results            []RequirementResult `json:"results"`
}

// DefaultRequirementsForClass returns realistic certification and mission
// requirements for fighter, airliner, ga, or uav aircraft classes.
func DefaultRequirementsForClass(class string) []Requirement {
	c := strings.ToLower(strings.TrimSpace(class))
	switch c {
	case "fighter", "5thgen", "5th_gen", "stealth_fighter", "tactical":
		return []Requirement{
			{
				ID:        "REQ-PERF-001",
				Title:     "Supersonic Cruise Capability",
				Category:  CatPerformance,
				MetricKey: "mach_cruise",
				Op:        ">=",
				Target:    0.85,
				Unit:      "Mach",
				Rationale: "MIL-STD-3013 tactical transit and supercruise/dash envelope.",
			},
			{
				ID:        "REQ-STLH-001",
				Title:     "Frontal X-Band RCS Threshold",
				Category:  CatStealth,
				MetricKey: "frontal_rcs_dbsm",
				Op:        "<=",
				Target:    -10.0,
				Unit:      "dBsm",
				Rationale: "Low-observable nose-aspect signature reduction against fire-control radar.",
			},
			{
				ID:        "REQ-STLH-002",
				Title:     "BVR First-Look Advantage",
				Category:  CatStealth,
				MetricKey: "bvr_first_look_km",
				Op:        ">=",
				Target:    15.0,
				Unit:      "km",
				Rationale: "Positive beyond-visual-range detection advantage over peer adversary.",
			},
			{
				ID:        "REQ-STRC-001",
				Title:     "Primary Wingbox Ultimate Margin of Safety",
				Category:  CatStructures,
				MetricKey: "wingbox_min_mos",
				Op:        ">=",
				Target:    0.0,
				Unit:      "MoS",
				Rationale: "JSSG-2006 / 1.5x ultimate load factor positive A-Basis margin.",
			},
			{
				ID:        "REQ-STAB-001",
				Title:     "Relaxed Static Stability Controllability Floor",
				Category:  CatStability,
				MetricKey: "static_margin_pct",
				Op:        ">=",
				Target:    -5.0,
				Unit:      "%MAC",
				Rationale: "MIL-STD-1797 FBW pitch control authority limit.",
			},
			{
				ID:        "REQ-PERF-002",
				Title:     "Combat Wing Loading Ceiling",
				Category:  CatPerformance,
				MetricKey: "wing_loading_pa",
				Op:        "<=",
				Target:    5500.0,
				Unit:      "Pa",
				Rationale: "Sustained turn-rate and approach speed envelope.",
			},
			{
				ID:        "REQ-MFG-001",
				Title:     "Zero DFM Hard Manufacturability Blocks",
				Category:  CatManufacturing,
				MetricKey: "dfm_hard_blocks",
				Op:        "==",
				Target:    0.0,
				Unit:      "count",
				Rationale: "AS9100 production readiness gate — no unmachinable or colliding parts.",
			},
		}

	case "airliner", "transport", "commercial", "jetliner":
		return []Requirement{
			{
				ID:        "REQ-PERF-001",
				Title:     "High-Subsonic Transonic Cruise Mach",
				Category:  CatPerformance,
				MetricKey: "mach_cruise",
				Op:        ">=",
				Target:    0.78,
				Unit:      "Mach",
				Rationale: "FAR Part 25 commercial block-speed competitiveness.",
			},
			{
				ID:        "REQ-STRC-001",
				Title:     "Wingbox Primary Structure Positive MoS",
				Category:  CatStructures,
				MetricKey: "wingbox_min_mos",
				Op:        ">=",
				Target:    0.05,
				Unit:      "MoS",
				Rationale: "FAR 25.303 / 25.613 1.5x ultimate factor with 5% growth reserve.",
			},
			{
				ID:        "REQ-STAB-001",
				Title:     "Positive Longitudinal Static Margin",
				Category:  CatStability,
				MetricKey: "static_margin_pct",
				Op:        ">=",
				Target:    5.0,
				Unit:      "%MAC",
				Rationale: "FAR 25.173 static longitudinal stability across CG envelope.",
			},
			{
				ID:        "REQ-PERF-002",
				Title:     "Wing Loading Approach-Speed Ceiling",
				Category:  CatPerformance,
				MetricKey: "wing_loading_pa",
				Op:        "<=",
				Target:    7800.0,
				Unit:      "Pa",
				Rationale: "CAT III landing field length & Vref certification limit.",
			},
			{
				ID:        "REQ-MFG-001",
				Title:     "Zero DFM Hard Blocks",
				Category:  CatManufacturing,
				MetricKey: "dfm_hard_blocks",
				Op:        "==",
				Target:    0.0,
				Unit:      "count",
				Rationale: "Production tooling & assembly clearance sign-off.",
			},
		}

	case "uav", "hale", "drone", "uas":
		return []Requirement{
			{
				ID:        "REQ-PERF-001",
				Title:     "Minimum Loiter/Cruise Mach",
				Category:  CatPerformance,
				MetricKey: "mach_cruise",
				Op:        ">=",
				Target:    0.15,
				Unit:      "Mach",
				Rationale: "Headwind penetration at high-altitude endurance station.",
			},
			{
				ID:        "REQ-STRC-001",
				Title:     "High-Aspect Wingbox Positive MoS",
				Category:  CatStructures,
				MetricKey: "wingbox_min_mos",
				Op:        ">=",
				Target:    0.0,
				Unit:      "MoS",
				Rationale: "STANAG 4671 gust & maneuver load integrity.",
			},
			{
				ID:        "REQ-STAB-001",
				Title:     "Positive Autonomous Static Margin",
				Category:  CatStability,
				MetricKey: "static_margin_pct",
				Op:        ">=",
				Target:    4.0,
				Unit:      "%MAC",
				Rationale: "Safe degraded-mode autonomous stability margin.",
			},
			{
				ID:        "REQ-PERF-002",
				Title:     "Low Wing Loading for Endurance",
				Category:  CatPerformance,
				MetricKey: "wing_loading_pa",
				Op:        "<=",
				Target:    1800.0,
				Unit:      "Pa",
				Rationale: "High-altitude low-power loiter efficiency.",
			},
			{
				ID:        "REQ-MFG-001",
				Title:     "Zero DFM Hard Blocks",
				Category:  CatManufacturing,
				MetricKey: "dfm_hard_blocks",
				Op:        "==",
				Target:    0.0,
				Unit:      "count",
				Rationale: "Composite layup & tooling manufacturability gate.",
			},
		}

	default: // "ga", "general_aviation", etc.
		return []Requirement{
			{
				ID:        "REQ-PERF-001",
				Title:     "Minimum Cruise Speed",
				Category:  CatPerformance,
				MetricKey: "mach_cruise",
				Op:        ">=",
				Target:    0.14,
				Unit:      "Mach",
				Rationale: "FAR Part 23 cross-country cruise performance (~95+ KTAS).",
			},
			{
				ID:        "REQ-STRC-001",
				Title:     "Wingbox Positive Ultimate MoS",
				Category:  CatStructures,
				MetricKey: "wingbox_min_mos",
				Op:        ">=",
				Target:    0.0,
				Unit:      "MoS",
				Rationale: "FAR 23.303 1.5x ultimate safety factor (+3.8g / -1.52g).",
			},
			{
				ID:        "REQ-STAB-001",
				Title:     "Positive Static Longitudinal Stability",
				Category:  CatStability,
				MetricKey: "static_margin_pct",
				Op:        ">=",
				Target:    5.0,
				Unit:      "%MAC",
				Rationale: "FAR 23.173 benign hand-flown handling qualities.",
			},
			{
				ID:        "REQ-PERF-002",
				Title:     "Stall-Speed Wing Loading Limit",
				Category:  CatPerformance,
				MetricKey: "wing_loading_pa",
				Op:        "<=",
				Target:    1200.0,
				Unit:      "Pa",
				Rationale: "FAR 23.49 61 KCAS single-engine stall speed ceiling.",
			},
			{
				ID:        "REQ-MFG-001",
				Title:     "Zero DFM Hard Blocks",
				Category:  CatManufacturing,
				MetricKey: "dfm_hard_blocks",
				Op:        "==",
				Target:    0.0,
				Unit:      "count",
				Rationale: "Sheet-metal & rib manufacturability verification.",
			},
		}
	}
}

// VerifyRequirements evaluates all requirements against the supplied actual
// metrics map and returns a structured compliance report.
func VerifyRequirements(reqs []Requirement, actuals map[string]float64) VerificationReport {
	return VerifyRequirementsAtRevision(reqs, actuals, "", "")
}

// VerifyRequirementsAtRevision evaluates requirements and flags suspect links
// whenever the current model RevisionID differs from the verified baseline revision.
func VerifyRequirementsAtRevision(reqs []Requirement, actuals map[string]float64, currentRevision, baselineRevision string) VerificationReport {
	report := VerificationReport{
		RevisionID:         currentRevision,
		BaselineRevisionID: baselineRevision,
		TotalCount:         len(reqs),
		Results:            make([]RequirementResult, 0, len(reqs)),
	}

	const eqTol = 1e-6

	for _, req := range reqs {
		val, ok := actuals[req.MetricKey]
		res := RequirementResult{
			Requirement: req,
			Actual:      val,
			HasActual:   ok,
			Status:      StatusFail,
		}

		// Suspect-link detection: if the model revision changed since the
		// requirement or baseline was last signed off, flag it for re-review.
		reqBase := req.BaselineRevision
		if reqBase == "" {
			reqBase = baselineRevision
		}
		if currentRevision != "" && reqBase != "" && currentRevision != reqBase {
			res.SuspectLink = true
			res.SuspectReason = "model revision changed from " + reqBase + " to " + currentRevision
			report.SuspectCount++
		}

		if ok && !math.IsNaN(val) && !math.IsInf(val, 0) {
			passed := false
			switch strings.TrimSpace(req.Op) {
			case ">=":
				res.Margin = val - req.Target
				passed = val >= req.Target-eqTol
			case "<=":
				res.Margin = req.Target - val
				passed = val <= req.Target+eqTol
			case "==":
				diff := math.Abs(val - req.Target)
				res.Margin = -diff
				passed = diff <= eqTol
			default:
				res.Margin = val - req.Target
				passed = val >= req.Target-eqTol
			}
			if passed {
				res.Status = StatusPass
				report.PassedCount++
			} else {
				report.FailedCount++
			}
		} else {
			res.Margin = math.NaN()
			report.FailedCount++
		}

		report.Results = append(report.Results, res)
	}

	if report.TotalCount > 0 {
		report.CompliancePct = math.Round((float64(report.PassedCount)/float64(report.TotalCount))*10000) / 100
		report.AllPassed = report.PassedCount == report.TotalCount
	} else {
		report.CompliancePct = 100.0
		report.AllPassed = true
	}

	return report
}
