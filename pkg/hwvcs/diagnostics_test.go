package hwvcs

import (
	"errors"
	"math"
	"testing"
)

func TestCommentStoreByTargetAndJumpTo(t *testing.T) {
	store := NewCommentStore()
	c, err := store.Add(Comment{
		Target:   Target{Kind: TargetPart, Ref: "bracket_01"},
		Anchor:   Vec3{X: 1.5, Y: 0.2, Z: -0.4},
		Author:   "alice",
		Title:    "Clearance check",
		Body:     "Tighten fastener clearance by 2mm",
		Severity: SeverityBlocker,
	})
	if err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	got := store.ByTarget(TargetPart, "bracket_01")
	if len(got) != 1 || got[0].ID != c.ID {
		t.Fatalf("ByTarget mismatch: got %d items", len(got))
	}
	if empty := store.ByTarget(TargetPart, "   "); len(empty) != 0 {
		t.Fatalf("expected empty slice for blank ref, got %d", len(empty))
	}

	ft, err := store.JumpTo(c.ID, math.NaN())
	if err != nil {
		t.Fatalf("JumpTo failed: %v", err)
	}
	if ft.Ref != "bracket_01" || ft.Radius != 2.2 {
		t.Fatalf("unexpected FocusTarget: %+v", ft)
	}

	if _, err := store.JumpTo("missing", 1.0); !errors.Is(err, ErrCommentNotFound) {
		t.Fatalf("expected ErrCommentNotFound, got %v", err)
	}
}

func TestFormatDiagnosticCardsRankingAndLimit(t *testing.T) {
	raw := []BugFinding{
		{ID: "w1", Severity: SeverityWarn, TargetRef: "p1", Title: "Minor warn", ImpactScore: 10},
		{ID: "b1", Severity: SeverityBlocker, TargetRef: "p2", Title: "Critical clash", ImpactScore: 95, Fixable: true},
		{ID: "w1", Severity: SeverityBug, TargetRef: "p1", Title: "Upgraded bug", ImpactScore: 60},
		{ID: "i1", Severity: SeverityInfo, TargetRef: "p3", Title: "Info note", ImpactScore: math.NaN()},
	}
	cards := FormatDiagnosticCards(raw, 2)
	if len(cards) != 2 {
		t.Fatalf("expected 2 cards, got %d", len(cards))
	}
	if cards[0].ID != "b1" || cards[0].Badge != "[BLOCKER]" {
		t.Fatalf("expected blocker first, got %+v", cards[0])
	}
	if cards[1].ID != "w1" || cards[1].Severity != SeverityBug {
		t.Fatalf("expected deduplicated upgraded bug second, got %+v", cards[1])
	}

	all := FormatDiagnosticCards(raw, 0)
	if len(all) != 3 {
		t.Fatalf("expected 3 deduped cards, got %d", len(all))
	}
	if math.IsNaN(all[2].ImpactScore) {
		t.Fatalf("NaN ImpactScore should be sanitized to 0")
	}
}
