package ide

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestBottomDrawerFilteringAndTabs(t *testing.T) {
	t.Parallel()

	d := NewBottomDrawer()
	if d.Open {
		t.Fatalf("drawer should start collapsed")
	}
	if d.CurrentHeightDp() != drawerCollapsedDp {
		t.Fatalf("expected collapsed height %d, got %d", drawerCollapsedDp, d.CurrentHeightDp())
	}

	problems := []ProblemItem{
		{ID: "1", Source: "DRC", Severity: "CRITICAL", Target: "U1", Message: "Short circuit"},
		{ID: "2", Source: "DFM", Severity: "WARN", Target: "R4", Message: "Silk over pad"},
		{ID: "3", Source: "SIM", Severity: "INFO", Target: "BUS", Message: "Nominal"},
	}

	if got := d.FilteredProblems(problems); len(got) != 3 {
		t.Fatalf("expected 3 problems unfiltered, got %d", len(got))
	}
	d.SeverityFilter = "ERROR"
	if got := d.FilteredProblems(problems); len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("expected 1 ERROR problem, got %+v", got)
	}
	d.SeverityFilter = "WARN"
	if got := d.FilteredProblems(problems); len(got) != 1 || got[0].ID != "2" {
		t.Fatalf("expected 1 WARN problem, got %+v", got)
	}

	d.SelectTab(1)
	if !d.Open || d.ActiveTab != 1 {
		t.Fatalf("SelectTab(1) should open drawer on tab 1")
	}
	d.SelectTab(1)
	if d.Open {
		t.Fatalf("SelectTab(1) on active open tab should collapse drawer")
	}
}

func TestBottomDrawerHeadlessLayout(t *testing.T) {
	t.Parallel()

	th := theme.New()
	d := NewBottomDrawer()
	data := DrawerData{
		Problems: []ProblemItem{
			{ID: "p1", Source: "DFM", Severity: "BLOCKER", Target: "wing_root", Message: "Spar stress exceeds allowable", Location: "(1.2, 0.0, 0.3)", Fixable: true},
		},
		Telemetry: []TelemetryItem{
			{Category: "AERO", Label: "Static Margin", Value: "11.4% MAC", Hint: "Nominal"},
		},
		Logs: []LogEntry{
			{Timestamp: "12:00:01", Source: "SOLVER", Level: "OK", Message: "Converged in 14 ms"},
		},
	}

	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(1200, 500)},
	}

	// Collapsed layout
	dims := d.Layout(gtx, th, data)
	if dims.Size.Y != drawerCollapsedDp {
		t.Fatalf("expected collapsed height %d, got %d", drawerCollapsedDp, dims.Size.Y)
	}

	// Expanded across all 3 tabs
	d.Open = true
	for tab := 0; tab < 3; tab++ {
		ops.Reset()
		d.ActiveTab = tab
		dims = d.Layout(gtx, th, data)
		if dims.Size.Y <= drawerCollapsedDp {
			t.Fatalf("tab %d: expected expanded height > %d, got %d", tab, drawerCollapsedDp, dims.Size.Y)
		}
	}
}
