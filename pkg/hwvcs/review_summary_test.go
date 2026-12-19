package hwvcs

import "testing"

func TestSummarizeReview(t *testing.T) {
	if got := SummarizeReview(nil); !got.ReleaseReady || got.TotalComments != 0 {
		t.Fatalf("nil store summary = %+v, want ReleaseReady=true", got)
	}
	cs := NewCommentStore()
	if _, err := cs.Add(Comment{Author: "alice", Severity: SeverityBlocker, Target: Target{Kind: TargetPart, Ref: "frame_1"}, Body: "bolt clearance"}); err != nil {
		t.Fatalf("add blocker: %v", err)
	}
	c2, err := cs.Add(Comment{Author: "bob", Severity: SeverityWarn, Target: Target{Kind: TargetPart, Ref: "frame_1"}, Body: "finish"})
	if err != nil {
		t.Fatalf("add warn: %v", err)
	}
	if _, err := cs.Add(Comment{Author: "bob", Severity: SeverityBug, Target: Target{Kind: TargetPart, Ref: "motor_2"}, Body: "torque limit"}); err != nil {
		t.Fatalf("add bug: %v", err)
	}
	if err := cs.Resolve(c2.ID, "alice", "fixed"); err != nil {
		t.Fatalf("resolve: %v", err)
	}

	s := SummarizeReview(cs)
	if s.TotalComments != 3 || s.OpenComments != 2 || s.OpenBlockers != 1 || s.OpenBugs != 1 || s.ResolvedCount != 1 {
		t.Fatalf("unexpected summary counts: %+v", s)
	}
	if s.ReleaseReady || s.HotspotTargetID != "frame_1" {
		t.Fatalf("unexpected summary flags/hotspot: %+v", s)
	}
}
