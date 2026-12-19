// Package cert implements domain-agnostic engineering compliance governance:
// 3D electrical/fluid zonal separation auditing (EWIS / AMC 20-21 style),
// multi-parameter calibration-domain extrapolation blocking (NASA-STD-7009B CbA),
// compliance checklist/evidence matrices, and deterministic RTCA DO-330 TQL-5
// Tool Qualification Support Packs with SHA-256 provenance digests.
package cert

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Route represents a 3D electrical wire harness or fluid/thermal routing zone.
type Route struct {
	ID        string      `json:"id"`
	Kind      string      `json:"kind"` // e.g. "primary_bus", "redundant_bus", "high_voltage", "fluid_line", "hot_duct"
	CenterCAD math3d.Vec3 `json:"center_cad"`
	Shielded  bool        `json:"shielded"`
}

// SeparationRule defines the minimum required clearance (mm) between two route kinds.
type SeparationRule struct {
	KindA         string  `json:"kind_a"`
	KindB         string  `json:"kind_b"`
	MinRequiredMM float64 `json:"min_required_mm"`
	ShieldedMinMM float64 `json:"shielded_min_mm,omitempty"`
}

// SeparationViolation flags a zonal separation clearance failure between two routes.
type SeparationViolation struct {
	RouteA        string  `json:"route_a"`
	RouteB        string  `json:"route_b"`
	ClearanceMM   float64 `json:"clearance_mm"`
	MinRequiredMM float64 `json:"min_required_mm"`
	Reason        string  `json:"reason"`
}

// DefaultSeparationRules returns standard industrial zonal separation rules.
func DefaultSeparationRules() []SeparationRule {
	return []SeparationRule{
		{KindA: "primary_bus", KindB: "redundant_bus", MinRequiredMM: 50.0, ShieldedMinMM: 15.0},
		{KindA: "high_voltage", KindB: "fluid_line", MinRequiredMM: 75.0, ShieldedMinMM: 15.0},
		{KindA: "high_voltage", KindB: "hot_duct", MinRequiredMM: 75.0, ShieldedMinMM: 15.0},
		{KindA: "primary_bus", KindB: "hot_duct", MinRequiredMM: 50.0, ShieldedMinMM: 15.0},
	}
}

// AuditZonalSeparation checks 3D physical separation between routes against rules
// (or DefaultSeparationRules when rules is empty).
func AuditZonalSeparation(routes []Route, rules []SeparationRule) []SeparationViolation {
	if len(rules) == 0 {
		rules = DefaultSeparationRules()
	}
	var out []SeparationViolation
	for i := 0; i < len(routes); i++ {
		for j := i + 1; j < len(routes); j++ {
			a, b := routes[i], routes[j]
			minMM := matchSeparationMM(a, b, rules)
			if minMM <= 0 {
				continue
			}
			distMM := a.CenterCAD.Sub(b.CenterCAD).Norm() * 1e3
			if math.IsNaN(distMM) || math.IsInf(distMM, 0) || distMM < minMM {
				out = append(out, SeparationViolation{
					RouteA:        a.ID,
					RouteB:        b.ID,
					ClearanceMM:   distMM,
					MinRequiredMM: minMM,
					Reason:        fmt.Sprintf("zonal separation < %.0f mm between %s and %s", minMM, a.Kind, b.Kind),
				})
			}
		}
	}
	return out
}

func matchSeparationMM(a, b Route, rules []SeparationRule) float64 {
	best := 0.0
	for _, r := range rules {
		matched := (a.Kind == r.KindA && b.Kind == r.KindB) || (a.Kind == r.KindB && b.Kind == r.KindA)
		if !matched {
			continue
		}
		req := r.MinRequiredMM
		if a.Shielded && b.Shielded && r.ShieldedMinMM > 0 {
			req = r.ShieldedMinMM
		}
		if req > best {
			best = req
		}
	}
	return best
}

// ParamBound defines a validated calibration interval [Min, Max] for one named parameter.
type ParamBound struct {
	Name string  `json:"name"`
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
}

// CalibrationDomain defines validated test-envelope bounds for Certification by Analysis (CbA).
type CalibrationDomain struct {
	Bounds               []ParamBound `json:"bounds"`
	MaxCorrelationErrPct float64      `json:"max_correlation_err_pct"`
}

// CbAQuery is a proposed certification analysis point.
type CbAQuery struct {
	Values            map[string]float64 `json:"values"`
	CorrelationErrPct float64            `json:"correlation_err_pct"`
}

// CbAVerdict reports whether Certification by Analysis credit is authorized.
type CbAVerdict struct {
	CreditAuthorized bool     `json:"credit_authorized"`
	Extrapolated     bool     `json:"extrapolated"`
	Reasons          []string `json:"reasons,omitempty"`
}

// EvaluateCbACredit enforces calibration-domain boundaries and blocks
// certification credit whenever a query extrapolates out of domain or has non-finite/invalid bounds.
func EvaluateCbACredit(dom CalibrationDomain, q CbAQuery) CbAVerdict {
	var reasons []string
	extrap := false
	for _, b := range dom.Bounds {
		if math.IsNaN(b.Min) || math.IsInf(b.Min, 0) || math.IsNaN(b.Max) || math.IsInf(b.Max, 0) || b.Min > b.Max {
			extrap = true
			reasons = append(reasons, fmt.Sprintf("invalid calibrated domain for %q: [%.3g, %.3g]", b.Name, b.Min, b.Max))
			continue
		}
		v, ok := q.Values[b.Name]
		if !ok {
			extrap = true
			reasons = append(reasons, fmt.Sprintf("missing parameter %q for calibrated domain [%.3g, %.3g]", b.Name, b.Min, b.Max))
			continue
		}
		if math.IsNaN(v) || math.IsInf(v, 0) || v < b.Min || v > b.Max {
			extrap = true
			reasons = append(reasons, fmt.Sprintf("%s %.3g outside calibrated domain [%.3g, %.3g]", b.Name, v, b.Min, b.Max))
		}
	}
	if math.IsNaN(dom.MaxCorrelationErrPct) || math.IsInf(dom.MaxCorrelationErrPct, 0) || dom.MaxCorrelationErrPct < 0 {
		reasons = append(reasons, fmt.Sprintf("invalid VVUQ correlation error limit %.2f%%", dom.MaxCorrelationErrPct))
	} else if math.IsNaN(q.CorrelationErrPct) || math.IsInf(q.CorrelationErrPct, 0) || q.CorrelationErrPct < 0 || q.CorrelationErrPct > dom.MaxCorrelationErrPct {
		reasons = append(reasons, fmt.Sprintf("VVUQ correlation error %.2f%% outside [0, %.2f%%]", q.CorrelationErrPct, dom.MaxCorrelationErrPct))
	}
	return CbAVerdict{
		CreditAuthorized: !extrap && len(reasons) == 0,
		Extrapolated:     extrap,
		Reasons:          reasons,
	}
}

// CheckStatus represents the verification state of one compliance requirement.
type CheckStatus string

const (
	StatusPass    CheckStatus = "PASS"
	StatusFail    CheckStatus = "FAIL"
	StatusPending CheckStatus = "PENDING"
	StatusNA      CheckStatus = "N/A"
)

// ChecklistItem represents one traceable requirement and its verification evidence.
type ChecklistItem struct {
	ID          string      `json:"id"`
	Standard    string      `json:"standard"`
	Description string      `json:"description"`
	Status      CheckStatus `json:"status"`
	EvidenceRef string      `json:"evidence_ref,omitempty"`
}

// EvidenceMatrix summarizes a compliance checklist with a deterministic SHA-256 digest.
type EvidenceMatrix struct {
	Name           string          `json:"name"`
	Revision       string          `json:"revision"`
	Items          []ChecklistItem `json:"items"`
	Passed         int             `json:"passed"`
	Failed         int             `json:"failed"`
	Pending        int             `json:"pending"`
	AllPassed      bool            `json:"all_passed"`
	EvidenceSHA256 string          `json:"evidence_sha256"`
}

// BuildEvidenceMatrix computes summary counts and a deterministic SHA-256 digest over items.
func BuildEvidenceMatrix(name, revision string, items []ChecklistItem) (EvidenceMatrix, error) {
	if name == "" {
		return EvidenceMatrix{}, errors.New("cert: matrix name is required")
	}
	sorted := make([]ChecklistItem, len(items))
	copy(sorted, items)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	m := EvidenceMatrix{
		Name:     name,
		Revision: revision,
		Items:    sorted,
	}
	for _, it := range sorted {
		switch it.Status {
		case StatusPass:
			m.Passed++
		case StatusFail:
			m.Failed++
		case StatusPending:
			m.Pending++
		}
	}
	m.AllPassed = m.Failed == 0 && m.Pending == 0 && m.Passed > 0
	raw, _ := json.Marshal(m)
	sum := sha256.Sum256(raw)
	m.EvidenceSHA256 = hex.EncodeToString(sum[:])
	return m, nil
}

// ToolQualKit captures a deterministic DO-330 / TQL-5 Tool Qualification Support Pack
// with a reproducible SHA-256 evidence digest.
type ToolQualKit struct {
	ToolName       string            `json:"tool_name"`
	ToolVersion    string            `json:"tool_version"`
	TQL            string            `json:"tql"`
	Requirements   []string          `json:"tool_operational_requirements"`
	TestResults    map[string]string `json:"verification_results"`
	EvidenceSHA256 string            `json:"evidence_sha256"`
}

// GenerateToolQualKit builds a deterministic TQL-5 tool qualification pack.
func GenerateToolQualKit(toolName, toolVersion string, results map[string]string) ToolQualKit {
	kit := ToolQualKit{
		ToolName:    toolName,
		ToolVersion: toolVersion,
		TQL:         "TQL-5",
		Requirements: []string{
			"TOR-001: Deterministic SI-unit solver execution with zero NaN/Inf propagation",
			"TOR-002: Bit-exact C99 firmware wire-protocol parity with hardware codecs",
			"TOR-003: Calibration-domain extrapolation guard blocks unverified CbA credit",
			"TOR-004: Content-addressed RevisionID and SHA-256 provenance digest",
		},
		TestResults: results,
	}
	raw, _ := json.Marshal(kit)
	sum := sha256.Sum256(raw)
	kit.EvidenceSHA256 = hex.EncodeToString(sum[:])
	return kit
}
