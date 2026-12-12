package palette

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestFuzzyMatchScore(t *testing.T) {
	t.Parallel()

	prefixScore, ok := FuzzyMatchScore("therm", "Thermal Solver")
	if !ok {
		t.Fatalf("expected prefix match")
	}
	subScore, ok := FuzzyMatchScore("therm", "Run Thermal Solver")
	if !ok {
		t.Fatalf("expected substring match")
	}
	fuzzyScore, ok := FuzzyMatchScore("tslv", "Thermal Solver")
	if !ok {
		t.Fatalf("expected subsequence match")
	}
	if prefixScore <= subScore {
		t.Fatalf("expected prefix score (%d) > mid-string substring score (%d)", prefixScore, subScore)
	}
	if subScore <= fuzzyScore {
		t.Fatalf("expected contiguous substring score (%d) > sparse subsequence score (%d)", subScore, fuzzyScore)
	}
	if _, ok := FuzzyMatchScore("zzz", "Thermal Solver"); ok {
		t.Fatalf("expected non-matching query to return ok=false")
	}
}

func TestFilterAndMRURanking(t *testing.T) {
	t.Parallel()

	p := New()
	items := []CommandItem{
		{ID: "view.fit", Category: "VIEW", Title: "Fit Viewport", Shortcut: "F"},
		{ID: "solve.drc", Category: "SOLVE", Title: "Run DRC Audit", Shortcut: "Ctrl+D"},
		{ID: "export.step", Category: "EXPORT", Title: "Export STEP AP242", Keywords: []string{"cad", "3d"}},
	}

	// Empty query preserves registration order before any MRU usage.
	got := p.Filter(items, "")
	if len(got) != 3 || got[0].ID != "view.fit" {
		t.Fatalf("unexpected initial order: %+v", got)
	}

	// Recording usage promotes MRU items to top on empty query.
	p.RecordUsage("export.step")
	p.RecordUsage("solve.drc")
	got = p.Filter(items, "")
	if got[0].ID != "solve.drc" || got[1].ID != "export.step" || got[2].ID != "view.fit" {
		t.Fatalf("expected MRU order [solve.drc export.step view.fit], got [%s %s %s]", got[0].ID, got[1].ID, got[2].ID)
	}

	// Keyword fuzzy search matches export.step.
	got = p.Filter(items, "ap242")
	if len(got) != 1 || got[0].ID != "export.step" {
		t.Fatalf("expected export.step for query ap242, got %+v", got)
	}
}

func TestPaletteLifecycleAndHeadlessLayout(t *testing.T) {
	t.Parallel()

	th := theme.New()
	p := New()
	if p.IsOpen() {
		t.Fatalf("palette should start closed")
	}
	p.Toggle()
	if !p.IsOpen() {
		t.Fatalf("Toggle should open palette")
	}

	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1280, 800)),
	}
	items := []CommandItem{
		{ID: "a", Category: "FILE", Title: "Save Project", Shortcut: "Ctrl+S"},
		{ID: "b", Category: "VIEW", Title: "Toggle Theme", Shortcut: "Ctrl+T"},
	}

	dims := p.Layout(gtx, th, items)
	if dims.Size.X != 1280 || dims.Size.Y != 800 {
		t.Fatalf("expected full overlay dims 1280x800, got %v", dims.Size)
	}

	p.Close()
	if p.IsOpen() {
		t.Fatalf("Close should close palette")
	}
	ops.Reset()
	dims = p.Layout(gtx, th, items)
	if dims.Size != (image.Point{}) {
		t.Fatalf("closed palette should return zero dims, got %v", dims.Size)
	}
}
