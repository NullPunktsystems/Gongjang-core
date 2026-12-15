package hwvcs

import (
	"fmt"
	"math"
	"strings"
)

// ByTarget returns all comments pinned to the specified target kind and ref
// (ordered by open-first, severity descending, then newest first).
func (s *CommentStore) ByTarget(kind TargetKind, ref string) []Comment {
	ref = strings.TrimSpace(ref)
	if s == nil || ref == "" {
		return []Comment{}
	}
	return s.Filter(Filter{
		Kind: kind,
		Ref:  ref,
	})
}

// JumpTo returns the 3D FocusTarget for a stored comment ID with defaultRadius
// (falling back to 2.2 when defaultRadius <= 0 or non-finite).
func (s *CommentStore) JumpTo(commentID string, defaultRadius float64) (FocusTarget, error) {
	if s == nil {
		return FocusTarget{}, fmt.Errorf("%w: %q", ErrCommentNotFound, commentID)
	}
	c, ok := s.Get(commentID)
	if !ok {
		return FocusTarget{}, fmt.Errorf("%w: %q", ErrCommentNotFound, commentID)
	}
	if math.IsNaN(defaultRadius) || math.IsInf(defaultRadius, 0) || defaultRadius <= 0 {
		defaultRadius = 2.2
	}
	return c.Focus(defaultRadius), nil
}

// RankFindings deduplicates findings by ID (keeping highest severity, then
// highest ImpactScore) and returns them deterministically ranked.
func RankFindings(in []BugFinding) []BugFinding {
	return dedupeAndRankFindings(in)
}

// DiagnosticCard is a compact, ranked UI/CLI/MCP diagnostic card formatted
// from a BugFinding with spatial jump-to-target metadata.
type DiagnosticCard struct {
	ID             string      `json:"id"`
	Severity       Severity    `json:"severity"`
	Badge          string      `json:"badge"`
	Category       string      `json:"category"`
	TargetRef      string      `json:"target_ref"`
	Headline       string      `json:"headline"`
	Detail         string      `json:"detail"`
	Recommendation string      `json:"recommendation,omitempty"`
	MeasuredValue  string      `json:"measured_value,omitempty"`
	TargetRange    string      `json:"target_range,omitempty"`
	Fixable        bool        `json:"fixable"`
	AutoFixLabel   string      `json:"auto_fix_label,omitempty"`
	ImpactScore    float64     `json:"impact_score"`
	Focus          FocusTarget `json:"focus"`
}

// FormatDiagnosticCards ranks raw findings and formats up to maxCards
// deterministic DiagnosticCard entries (maxCards <= 0 returns all cards).
func FormatDiagnosticCards(findings []BugFinding, maxCards int) []DiagnosticCard {
	ranked := RankFindings(findings)
	if maxCards > 0 && len(ranked) > maxCards {
		ranked = ranked[:maxCards]
	}
	cards := make([]DiagnosticCard, 0, len(ranked))
	for _, f := range ranked {
		sev := f.Severity
		if !sev.Valid() {
			sev = SeverityWarn
		}
		headline := strings.TrimSpace(f.Title)
		if headline == "" {
			headline = strings.TrimSpace(f.RuleCode)
		}
		if headline == "" {
			headline = f.ID
		}
		score := f.ImpactScore
		if math.IsNaN(score) || math.IsInf(score, 0) {
			score = 0
		}
		cards = append(cards, DiagnosticCard{
			ID:             f.ID,
			Severity:       sev,
			Badge:          fmt.Sprintf("[%s]", sev),
			Category:       f.Category,
			TargetRef:      f.TargetRef,
			Headline:       headline,
			Detail:         strings.TrimSpace(f.Summary),
			Recommendation: strings.TrimSpace(f.Recommendation),
			MeasuredValue:  strings.TrimSpace(f.MeasuredValue),
			TargetRange:    strings.TrimSpace(f.TargetRange),
			Fixable:        f.Fixable,
			AutoFixLabel:   strings.TrimSpace(f.AutoFixLabel),
			ImpactScore:    score,
			Focus:          f.Focus(2.2),
		})
	}
	return cards
}
