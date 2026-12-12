package hwvcs

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

var (
	// ErrInvalidBugRule is returned when registering a rule without ID or Check.
	ErrInvalidBugRule = errors.New("hwvcs: invalid bug rule")
	// ErrBugNotFixable is returned when ApplyFix is invoked for a bug without a fix handler.
	ErrBugNotFixable = errors.New("hwvcs: bug is not auto-fixable")
)

// BugFinding is a unified, domain-agnostic hardware defect card with spatial
// camera focus coordinates, severity ranking, and optional 1-click auto-fix.
type BugFinding struct {
	ID             string   `json:"id"`
	Source         string   `json:"source"`
	Category       string   `json:"category"`
	RuleCode       string   `json:"rule_code"`
	Severity       Severity `json:"severity"`
	TargetRef      string   `json:"target_ref"`
	Anchor         Vec3     `json:"anchor"`
	Title          string   `json:"title"`
	Summary        string   `json:"summary"`
	Recommendation string   `json:"recommendation,omitempty"`
	MeasuredValue  string   `json:"measured_value,omitempty"`
	TargetRange    string   `json:"target_range,omitempty"`
	Fixable        bool     `json:"fixable"`
	AutoFixLabel   string   `json:"auto_fix_label,omitempty"`
	ImpactScore    float64  `json:"impact_score,omitempty"`
	CommentID      string   `json:"comment_id,omitempty"`
}

// Focus returns a camera focus target framing the finding's anchor.
func (b BugFinding) Focus(defaultRadius float64) FocusTarget {
	label := b.Title
	if label == "" {
		label = b.TargetRef
	}
	return FocusTarget{
		Kind:   TargetPart,
		Ref:    b.TargetRef,
		Anchor: b.Anchor,
		Radius: defaultRadius,
		Label:  label,
	}
}

// BugReport aggregates, deduplicates, and ranks findings from all registered
// hardware verification rules plus unresolved BLOCKER review comments.
type BugReport struct {
	SubjectID        string         `json:"subject_id,omitempty"`
	Pass             bool           `json:"pass"`
	TotalBugs        int            `json:"total_bugs"`
	BlockerCount     int            `json:"blocker_count"`
	BugCount         int            `json:"bug_count"`
	WarnCount        int            `json:"warn_count"`
	InfoCount        int            `json:"info_count"`
	AutoFixableCount int            `json:"auto_fixable_count"`
	ByCategory       map[string]int `json:"by_category"`
	BySource         map[string]int `json:"by_source"`
	Findings         []BugFinding   `json:"findings"`
}

// GroupBySeverity groups findings by Severity.
func (r *BugReport) GroupBySeverity() map[Severity][]BugFinding {
	out := make(map[Severity][]BugFinding)
	if r == nil {
		return out
	}
	for _, f := range r.Findings {
		out[f.Severity] = append(out[f.Severity], f)
	}
	return out
}

// GroupByCategory groups findings by Category.
func (r *BugReport) GroupByCategory() map[string][]BugFinding {
	out := make(map[string][]BugFinding)
	if r == nil {
		return out
	}
	for _, f := range r.Findings {
		cat := f.Category
		if cat == "" {
			cat = "UNCATEGORIZED"
		}
		out[cat] = append(out[cat], f)
	}
	return out
}

// GroupByTarget groups findings by TargetRef (part or component reference).
func (r *BugReport) GroupByTarget() map[string][]BugFinding {
	out := make(map[string][]BugFinding)
	if r == nil {
		return out
	}
	for _, f := range r.Findings {
		ref := f.TargetRef
		if ref == "" {
			ref = "GLOBAL"
		}
		out[ref] = append(out[ref], f)
	}
	return out
}

// AutoFixResult reports the outcome of a deterministic 1-click auto-fix.
type AutoFixResult struct {
	BugID      string `json:"bug_id"`
	Applied    bool   `json:"applied"`
	ActionDesc string `json:"action_desc"`
}

// BugRule plugs a domain-specific verification check and optional auto-fix
// handler into a generic BugRegistry[T].
type BugRule[T any] struct {
	ID       string
	Source   string
	Category string
	Check    func(design T) []BugFinding
	Fix      func(design *T, bug BugFinding) (AutoFixResult, error)
}

// BugRegistry is a concurrency-safe registry of hardware BugRules for design type T.
type BugRegistry[T any] struct {
	mu    sync.RWMutex
	order []string
	rules map[string]BugRule[T]
}

// NewBugRegistry constructs an empty BugRegistry[T].
func NewBugRegistry[T any]() *BugRegistry[T] {
	return &BugRegistry[T]{
		rules: make(map[string]BugRule[T]),
	}
}

// Register adds or replaces a BugRule in the registry.
func (reg *BugRegistry[T]) Register(rule BugRule[T]) error {
	id := strings.TrimSpace(rule.ID)
	if id == "" || rule.Check == nil {
		return fmt.Errorf("%w: rule requires non-empty ID and Check func", ErrInvalidBugRule)
	}
	rule.ID = id
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if _, exists := reg.rules[id]; !exists {
		reg.order = append(reg.order, id)
	}
	reg.rules[id] = rule
	return nil
}

// Scan executes every registered rule against design, ingests any unresolved
// BLOCKER comments from comments (if non-nil), deduplicates by ID keeping the
// highest severity, and returns a deterministically ranked BugReport.
func (reg *BugRegistry[T]) Scan(subjectID string, design T, comments *CommentStore) *BugReport {
	reg.mu.RLock()
	rules := make([]BugRule[T], 0, len(reg.order))
	for _, id := range reg.order {
		rules = append(rules, reg.rules[id])
	}
	reg.mu.RUnlock()

	var raw []BugFinding
	for _, rule := range rules {
		hits := rule.Check(design)
		for _, h := range hits {
			if h.Source == "" {
				h.Source = rule.Source
			}
			if h.Category == "" {
				h.Category = rule.Category
			}
			if h.RuleCode == "" {
				h.RuleCode = rule.ID
			}
			if !h.Severity.Valid() {
				h.Severity = SeverityWarn
			}
			if h.ID == "" {
				h.ID = fmt.Sprintf("%s:%s:%s", h.Source, h.RuleCode, h.TargetRef)
			}
			if rule.Fix != nil && h.Fixable {
				h.Fixable = true
			}
			raw = append(raw, h)
		}
	}

	if comments != nil {
		for _, c := range comments.OpenBlockers() {
			title := c.Title
			if title == "" {
				title = fmt.Sprintf("Unresolved blocker on %s", c.Target.Ref)
			}
			raw = append(raw, BugFinding{
				ID:             "COMMENT:BLOCKER:" + c.ID,
				Source:         "COMMENT",
				Category:       "BLOCKER_COMMENT",
				RuleCode:       "BLOCKER_COMMENT",
				Severity:       SeverityBlocker,
				TargetRef:      c.Target.Ref,
				Anchor:         c.Anchor,
				Title:          title,
				Summary:        fmt.Sprintf("[%s] %s", c.Author, c.Body),
				Recommendation: "Inspect the pinned location and resolve the blocker thread.",
				ImpactScore:    98.0,
				CommentID:      c.ID,
			})
		}
	}

	deduped := dedupeAndRankFindings(raw)
	rep := &BugReport{
		SubjectID:  subjectID,
		Pass:       true,
		ByCategory: make(map[string]int),
		BySource:   make(map[string]int),
		Findings:   deduped,
	}
	for _, f := range deduped {
		rep.TotalBugs++
		if f.Category != "" {
			rep.ByCategory[f.Category]++
		}
		if f.Source != "" {
			rep.BySource[f.Source]++
		}
		if f.Fixable {
			rep.AutoFixableCount++
		}
		switch f.Severity {
		case SeverityBlocker:
			rep.BlockerCount++
			rep.Pass = false
		case SeverityBug:
			rep.BugCount++
			rep.Pass = false
		case SeverityWarn:
			rep.WarnCount++
		default:
			rep.InfoCount++
		}
	}
	return rep
}

// ApplyFix invokes the Fix handler registered on bug.RuleCode.
func (reg *BugRegistry[T]) ApplyFix(design *T, bug BugFinding) (AutoFixResult, error) {
	if design == nil || !bug.Fixable {
		return AutoFixResult{BugID: bug.ID}, fmt.Errorf("%w: %s", ErrBugNotFixable, bug.ID)
	}
	reg.mu.RLock()
	rule, ok := reg.rules[bug.RuleCode]
	reg.mu.RUnlock()
	if !ok || rule.Fix == nil {
		return AutoFixResult{BugID: bug.ID}, fmt.Errorf("%w: no fix handler for rule %q", ErrBugNotFixable, bug.RuleCode)
	}
	return rule.Fix(design, bug)
}

// ThreadsByRef groups all comments in the store by their pinned Target.Ref
// (sorted per-part by open-first, severity, newest-first).
func (s *CommentStore) ThreadsByRef() map[string][]Comment {
	out := make(map[string][]Comment)
	if s == nil {
		return out
	}
	for _, c := range s.List() {
		ref := c.Target.Ref
		if ref == "" {
			ref = string(c.Target.Kind)
		}
		out[ref] = append(out[ref], c)
	}
	return out
}

func dedupeAndRankFindings(in []BugFinding) []BugFinding {
	byID := make(map[string]BugFinding, len(in))
	for _, f := range in {
		prev, exists := byID[f.ID]
		if !exists || f.Severity.Rank() > prev.Severity.Rank() || (f.Severity.Rank() == prev.Severity.Rank() && f.ImpactScore > prev.ImpactScore) {
			byID[f.ID] = f
		}
	}
	out := make([]BugFinding, 0, len(byID))
	for _, f := range byID {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b BugFinding) int {
		if ra, rb := a.Severity.Rank(), b.Severity.Rank(); ra != rb {
			return rb - ra
		}
		if a.ImpactScore != b.ImpactScore {
			if a.ImpactScore > b.ImpactScore {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}
