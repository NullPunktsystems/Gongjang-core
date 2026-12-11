package plm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDefaultRequirementsForClasses(t *testing.T) {
	for _, cls := range []string{"fighter", "airliner", "ga", "uav"} {
		reqs := DefaultRequirementsForClass(cls)
		if len(reqs) < 5 {
			t.Errorf("class %q: expected >= 5 default requirements, got %d", cls, len(reqs))
		}
		seen := make(map[string]bool)
		for _, r := range reqs {
			if r.ID == "" || r.Title == "" || r.MetricKey == "" || r.Op == "" {
				t.Errorf("class %q: incomplete requirement %+v", cls, r)
			}
			if seen[r.ID] {
				t.Errorf("class %q: duplicate requirement ID %q", cls, r.ID)
			}
			seen[r.ID] = true
		}
	}
}

func TestVerifyRequirementsAndSuspectLinks(t *testing.T) {
	reqs := DefaultRequirementsForClass("fighter")
	actuals := map[string]float64{
		"mach_cruise":       1.4,
		"frontal_rcs_dbsm":  -28.5,
		"bvr_first_look_km": 42.0,
		"wingbox_min_mos":   0.35,
		"static_margin_pct": -1.5,
		"wing_loading_pa":   4100.0,
		"dfm_hard_blocks":   0.0,
	}

	rep := VerifyRequirements(reqs, actuals)
	if !rep.AllPassed || rep.CompliancePct != 100.0 {
		t.Fatalf("expected 100%% PASS, got %d/%d (%.1f%%)", rep.PassedCount, rep.TotalCount, rep.CompliancePct)
	}
	if rep.SuspectCount != 0 {
		t.Fatalf("expected 0 suspect links without revision change, got %d", rep.SuspectCount)
	}

	// Now fail stealth RCS & DFM blocks, and bump RevisionID -> suspect links must fire.
	actuals["frontal_rcs_dbsm"] = 2.0
	actuals["dfm_hard_blocks"] = 1.0
	rep2 := VerifyRequirementsAtRevision(reqs, actuals, "rev-0002", "rev-0001")
	if rep2.AllPassed {
		t.Fatal("expected failure when RCS and DFM exceed targets")
	}
	if rep2.FailedCount != 2 {
		t.Fatalf("expected 2 failures, got %d", rep2.FailedCount)
	}
	if rep2.SuspectCount != len(reqs) {
		t.Fatalf("expected all %d requirements flagged suspect on revision bump, got %d", len(reqs), rep2.SuspectCount)
	}
	for _, r := range rep2.Results {
		if !r.SuspectLink || !strings.Contains(r.SuspectReason, "rev-0001") {
			t.Errorf("expected suspect link reason citing rev-0001, got %+v", r)
		}
	}
}

func TestECNWorkflowAndJSONExport(t *testing.T) {
	store := NewECNStore()
	ecn, err := store.Create(CreateECNInput{
		Title:         "Increase main spar web thickness by 1.2 mm",
		Description:   "Resolves negative A-Basis MoS at root rib under +9g pull-up",
		Rationale:     "REQ-STRC-001 compliance",
		FromRevision:  "rev-0001",
		ToRevision:    "rev-0002",
		AffectedParts: []string{"wing_main_spar", "root_rib_01"},
		Author:        "structures-lead",
	})
	if err != nil {
		t.Fatalf("Create ECN failed: %v", err)
	}
	if ecn.ID != "ECN-0001" || ecn.Status != ECNDraft {
		t.Fatalf("unexpected initial ECN: %+v", ecn)
	}

	// Direct Draft -> Released must fail.
	if _, err := store.Transition(ecn.ID, ECNReleased, "boss", "skip"); err == nil {
		t.Fatal("expected error on invalid Draft -> Released transition")
	}

	// Valid full lifecycle: Draft -> InReview -> Approved -> Released.
	ecn, err = store.Transition(ecn.ID, ECNInReview, "structures-lead", "Ready for CCB")
	if err != nil || ecn.Status != ECNInReview {
		t.Fatalf("Draft -> InReview failed: %v %+v", err, ecn)
	}
	ecn, err = store.Transition(ecn.ID, ECNApproved, "chief-engineer", "Approved per FEA")
	if err != nil || ecn.Status != ECNApproved || ecn.Approver != "chief-engineer" {
		t.Fatalf("InReview -> Approved failed: %v %+v", err, ecn)
	}
	ecn, err = store.Transition(ecn.ID, ECNReleased, "plm-release", "Released to manufacturing")
	if err != nil || ecn.Status != ECNReleased || len(ecn.History) != 4 {
		t.Fatalf("Approved -> Released failed: %v %+v", err, ecn)
	}

	// Cannot transition out of Released.
	if _, err := store.Transition(ecn.ID, ECNDraft, "ops", "reopen"); err == nil {
		t.Fatal("expected error transitioning out of Released")
	}

	// Verify JSON export.
	raw, err := store.ExportJSON()
	if err != nil {
		t.Fatalf("ExportJSON failed: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid exported JSON: %v", err)
	}
	if int(parsed["count"].(float64)) != 1 {
		t.Fatalf("expected count=1 in exported JSON, got %v", parsed["count"])
	}
}
