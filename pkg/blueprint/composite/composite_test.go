package composite

import (
	"strings"
	"testing"
)

func TestBuildDefaultWingSkinPlyBook(t *testing.T) {
	pb := BuildDefaultWingSkinPlyBook("GJ-57-101", 5.0, 2.2, 0.9, 12)
	if len(pb.Plies) != 12 {
		t.Fatalf("expected 12 plies, got %d", len(pb.Plies))
	}
	// Symmetric check: ply[i].AngleDeg == ply[n-1-i].AngleDeg
	for i := 0; i < len(pb.Plies)/2; i++ {
		if pb.Plies[i].AngleDeg != pb.Plies[len(pb.Plies)-1-i].AngleDeg {
			t.Fatalf("ply %d not symmetric: %g vs %g", i, pb.Plies[i].AngleDeg, pb.Plies[len(pb.Plies)-1-i].AngleDeg)
		}
	}
	if pb.MaxDropOffRatio > 0.05 {
		t.Fatalf("expected drop-off ratio <= 0.05 (1:20), got %g", pb.MaxDropOffRatio)
	}
	if pb.TotalMassKg <= 0 || pb.TotalThickMM <= 0 {
		t.Fatalf("expected positive mass/thickness, got mass=%g thick=%g", pb.TotalMassKg, pb.TotalThickMM)
	}
	if !strings.Contains(pb.SummaryString(), "GJ-57-101") {
		t.Fatalf("unexpected summary: %s", pb.SummaryString())
	}
}
