package diff

import (
	"strings"
	"testing"
)

func TestDiffEntitiesAddedRemovedMovedModifiedAndTolerance(t *testing.T) {
	before := []Entity{
		{ID: "U1", Kind: "component", Layer: "F.Cu", Pos: [3]float64{10, 20, 0}, Props: map[string]string{"val": "STM32", "rev": "1"}},
		{ID: "R1", Kind: "component", Layer: "F.Cu", Pos: [3]float64{30, 20, 0}, Props: map[string]string{"val": "10k"}},
		{ID: "C1", Kind: "component", Layer: "F.Cu", Pos: [3]float64{40, 20, 0}, Props: map[string]string{"val": "100nF"}},
		{ID: "V1", Kind: "via", Layer: "all", Pos: [3]float64{50, 10, 0}},
	}
	after := []Entity{
		// U1: only ignored prop "rev" changed + sub-tolerance jitter -> unchanged!
		{ID: "U1", Kind: "component", Layer: "F.Cu", Pos: [3]float64{10.0001, 20, 0}, Props: map[string]string{"val": "STM32", "rev": "2"}},
		// R1: moved beyond tolerance
		{ID: "R1", Kind: "component", Layer: "F.Cu", Pos: [3]float64{35, 20, 0}, Props: map[string]string{"val": "10k"}},
		// C1: property modified
		{ID: "C1", Kind: "component", Layer: "F.Cu", Pos: [3]float64{40, 20, 0}, Props: map[string]string{"val": "1uF"}},
		// V1 removed; D1 added
		{ID: "D1", Kind: "component", Layer: "B.Cu", Pos: [3]float64{60, 15, 0}},
	}

	rep := DiffEntities(before, after, Options{PosTol: 1e-3, IgnoreProps: []string{"rev"}})
	if rep.Added != 1 || rep.Removed != 1 || rep.Moved != 1 || rep.Modified != 1 || rep.Unchanged != 1 {
		t.Fatalf("unexpected counts: %+v", rep)
	}
	if len(rep.FilterByKind("via")) != 1 {
		t.Fatalf("expected 1 via change, got %d", len(rep.FilterByKind("via")))
	}
	if !strings.Contains(rep.SummaryText(), "+1 added, -1 removed, ~1 modified, >1 moved") {
		t.Fatalf("unexpected summary: %s", rep.SummaryText())
	}

	markers := BuildMarkers(rep)
	if len(markers) != 4 {
		t.Fatalf("expected 4 diff markers, got %d", len(markers))
	}

	svg := RenderDiffSummarySVG(rep, "Rev A vs Rev B", 640, 400)
	if !strings.Contains(svg, "<svg") || !strings.Contains(svg, "Rev A vs Rev B") || !strings.Contains(svg, "R1") {
		t.Fatalf("SVG missing expected content")
	}

	raw, err := ExportReportJSON(rep)
	if err != nil || !strings.Contains(string(raw), `"added": 1`) {
		t.Fatalf("ExportReportJSON failed: err=%v raw=%s", err, string(raw))
	}
}
