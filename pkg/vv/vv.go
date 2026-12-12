package vv

import (
	"context"
	"time"
)

// SchemaVVReport is the canonical schema ID for serialized V&V certification dossiers.
const SchemaVVReport = "gongjang.vv.report.v1"

// CASLevel represents the NASA-STD-7009B Credibility Assessment Scale (0..4).
type CASLevel int

const (
	CASLevel0 CASLevel = 0 // Insufficient evidence
	CASLevel1 CASLevel = 1 // Conceptual / qualitative
	CASLevel2 CASLevel = 2 // Preliminary engineering
	CASLevel3 CASLevel = 3 // Validated engineering design
	CASLevel4 CASLevel = 4 // Certification-grade / exact analytical
)

// Category classifies a V&V test case per AIAA G-077-1998.
type Category string

const (
	CategoryCodeVerification     Category = "code_verification"
	CategorySolutionVerification Category = "solution_verification"
	CategorySolutionValidation   Category = "solution_validation"
	CategoryVisualRegression     Category = "visual_regression"
	CategoryMCPCompliance        Category = "mcp_compliance"
	CategoryBlueprintDFM         Category = "blueprint_dfm"
	CategoryPerformanceBudget    Category = "performance_budget"
)

// Case defines a single executable V&V benchmark or truth test.
type Case struct {
	ID           string
	Name         string
	Subsystem    string
	Category     Category
	TargetCAS    CASLevel
	ReferenceDOI string
	Run          func(ctx context.Context) ([]CheckResult, *SolverDiagnostics, error)
}

// CaseReport captures the execution results of one Case.
type CaseReport struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Subsystem    string             `json:"subsystem"`
	Category     Category           `json:"category"`
	TargetCAS    CASLevel           `json:"target_cas"`
	ReferenceDOI string             `json:"reference_doi,omitempty"`
	Verdict      Verdict            `json:"verdict"`
	DurationMs   float64            `json:"duration_ms"`
	Checks       []CheckResult      `json:"checks"`
	Diagnostics  *SolverDiagnostics `json:"diagnostics,omitempty"`
	Error        string             `json:"error,omitempty"`
}

// SuiteReport aggregates all executed CaseReports into a certification scorecard.
type SuiteReport struct {
	Schema       string       `json:"schema"`
	SuiteName    string       `json:"suite_name"`
	GeneratedUTC string       `json:"generated_utc"`
	TotalCases   int          `json:"total_cases"`
	Passed       int          `json:"passed"`
	Warned       int          `json:"warned"`
	Failed       int          `json:"failed"`
	Verdict      Verdict      `json:"verdict"`
	Cases        []CaseReport `json:"cases"`
}

// Suite is an ordered collection of V&V Cases.
type Suite struct {
	Name  string
	Cases []Case
}

// Run executes every Case in the Suite deterministically and builds a SuiteReport.
func (s *Suite) Run(ctx context.Context) SuiteReport {
	rep := SuiteReport{
		Schema:       SchemaVVReport,
		SuiteName:    s.Name,
		GeneratedUTC: time.Now().UTC().Format(time.RFC3339),
		TotalCases:   len(s.Cases),
		Verdict:      VerdictPass,
		Cases:        make([]CaseReport, 0, len(s.Cases)),
	}

	for _, c := range s.Cases {
		start := time.Now()
		cr := CaseReport{
			ID:           c.ID,
			Name:         c.Name,
			Subsystem:    c.Subsystem,
			Category:     c.Category,
			TargetCAS:    c.TargetCAS,
			ReferenceDOI: c.ReferenceDOI,
			Verdict:      VerdictPass,
		}
		if err := ctx.Err(); err != nil {
			cr.Verdict = VerdictFail
			cr.Error = err.Error()
		} else {
			checks, diag, err := c.Run(ctx)
			cr.Checks = checks
			cr.Diagnostics = diag
			if err != nil {
				cr.Verdict = VerdictFail
				cr.Error = err.Error()
			} else {
				for _, ch := range checks {
					if ch.Verdict == VerdictFail {
						cr.Verdict = VerdictFail
						break
					}
					if ch.Verdict == VerdictWarn && cr.Verdict == VerdictPass {
						cr.Verdict = VerdictWarn
					}
				}
			}
		}
		cr.DurationMs = float64(time.Since(start).Nanoseconds()) / 1e6
		switch cr.Verdict {
		case VerdictPass:
			rep.Passed++
		case VerdictWarn:
			rep.Warned++
			if rep.Verdict == VerdictPass {
				rep.Verdict = VerdictWarn
			}
		case VerdictFail:
			rep.Failed++
			rep.Verdict = VerdictFail
		}
		rep.Cases = append(rep.Cases, cr)
	}
	return rep
}
