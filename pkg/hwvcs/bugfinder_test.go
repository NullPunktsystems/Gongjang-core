package hwvcs

import (
	"testing"
)

type sampleDesign struct {
	Name   string  `json:"name"`
	SpanM  float64 `json:"span_m"`
	MassKg float64 `json:"mass_kg"`
}

func TestBugRegistryScanGroupAndAutoFix(t *testing.T) {
	t.Parallel()

	reg := NewBugRegistry[sampleDesign]()
	err := reg.Register(BugRule[sampleDesign]{
		ID:       "MIN_SPAN",
		Source:   "AERO",
		Category: "GEOMETRY",
		Check: func(d sampleDesign) []BugFinding {
			if d.SpanM < 5.0 {
				return []BugFinding{{
					ID:           "AERO:MIN_SPAN:wing",
					Severity:     SeverityBug,
					TargetRef:    "wing",
					Title:        "Wing span below 5m",
					Fixable:      true,
					AutoFixLabel: "Set span to 6m",
					ImpactScore:  85,
				}}
			}
			return nil
		},
		Fix: func(d *sampleDesign, bug BugFinding) (AutoFixResult, error) {
			d.SpanM = 6.0
			return AutoFixResult{BugID: bug.ID, Applied: true, ActionDesc: "Increased span to 6.0m"}, nil
		},
	})
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	cmts := NewCommentStore()
	_, err = cmts.Add(Comment{
		Target:   Target{Kind: TargetPart, Ref: "wing"},
		Author:   "lead",
		Title:    "Spar root check",
		Body:     "Needs FEA sign-off",
		Severity: SeverityBlocker,
	})
	if err != nil {
		t.Fatalf("Add comment failed: %v", err)
	}

	d := sampleDesign{Name: "test", SpanM: 3.5, MassKg: 100}
	rep := reg.Scan("demo-1", d, cmts)
	if rep.Pass || rep.TotalBugs != 2 || rep.BlockerCount != 1 || rep.BugCount != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.Findings[0].Severity != SeverityBlocker {
		t.Fatalf("expected BLOCKER ranked first, got %s", rep.Findings[0].Severity)
	}
	if len(rep.GroupByCategory()["GEOMETRY"]) != 1 || len(rep.GroupByTarget()["wing"]) != 2 {
		t.Fatalf("unexpected grouping: byCat=%v byTarget=%v", rep.GroupByCategory(), rep.GroupByTarget())
	}
	if threads := cmts.ThreadsByRef(); len(threads["wing"]) != 1 {
		t.Fatalf("expected 1 thread on wing, got %v", threads)
	}

	res, err := reg.ApplyFix(&d, rep.Findings[1])
	if err != nil || !res.Applied || d.SpanM != 6.0 {
		t.Fatalf("ApplyFix failed: res=%+v err=%v span=%v", res, err, d.SpanM)
	}
}

func TestDiffCommitSnapshots(t *testing.T) {
	t.Parallel()

	repo, err := Init(sampleDesign{Name: "v1", SpanM: 10.0, MassKg: 420}, "eng", "init", Options[sampleDesign]{})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	c1 := repo.Head().CommitID
	c2, err := repo.Commit(sampleDesign{Name: "v2", SpanM: 12.5, MassKg: 420}, "eng", "widen wing")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}

	diff, err := DiffCommitSnapshots(repo, c1, c2.ID)
	if err != nil {
		t.Fatalf("DiffCommitSnapshots: %v", err)
	}
	if diff.Modified != 2 || diff.Added != 0 || diff.Removed != 0 {
		t.Fatalf("expected 2 modified fields, got %+v", diff)
	}
	if len(diff.Changes) != 2 || diff.Changes[0].Path != "name" || diff.Changes[1].Path != "span_m" {
		t.Fatalf("unexpected diff changes: %+v", diff.Changes)
	}
}
