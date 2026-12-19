package ide

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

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

func TestBottomDrawerWideAndNarrowResponsiveHeader(t *testing.T) {
	t.Parallel()

	data := DrawerData{
		Problems: []ProblemItem{
			{ID: "p1", Source: "DRC", Severity: "ERROR", Target: "U1", Message: "Clearance"},
		},
		Telemetry: []TelemetryItem{
			{Category: "PWR", Label: "Rail 3V3", Value: "3.30 V"},
		},
		Logs: []LogEntry{
			{Timestamp: "12:00:00", Source: "DRC", Level: "INFO", Message: "Scan complete"},
		},
		ExtraTabs: []DrawerCustomTab{
			{
				Title:        "Copilot (74)",
				CompactTitle: "Copilot",
				Layout: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
					return layout.Dimensions{Size: gtx.Constraints.Max}
				},
			},
			{
				Title:        "Git [main]",
				CompactTitle: "Git",
				Layout: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
					return layout.Dimensions{Size: gtx.Constraints.Max}
				},
			},
		},
	}

	fullTabs := drawerTabLabels(data, false)
	if len(fullTabs) != 5 || fullTabs[0] != "Problems (1)" || fullTabs[3] != "Copilot (74)" || fullTabs[4] != "Git [main]" {
		t.Fatalf("unexpected full tab labels: %v", fullTabs)
	}
	compactTabs := drawerTabLabels(data, true)
	if len(compactTabs) != 5 || compactTabs[0] != "Prob (1)" || compactTabs[1] != "Telem (1)" || compactTabs[2] != "Logs (1)" || compactTabs[3] != "Copilot" || compactTabs[4] != "Git" {
		t.Fatalf("unexpected compact tab labels: %v", compactTabs)
	}

	widths := []int{1440, 460}
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.Dark = false
			th.Pal = theme.TechnicalDaylight()
		}
		for _, w := range widths {
			d := NewBottomDrawer()
			var ops op.Ops
			gtx := layout.Context{
				Ops:         &ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Constraints{Max: image.Pt(w, 400)},
			}
			// Collapsed
			dims := d.Layout(gtx, th, data)
			if dims.Size.X != w || dims.Size.Y != drawerCollapsedDp {
				t.Fatalf("dark=%v width=%d collapsed: got %+v, want (%d, %d)", dark, w, dims.Size, w, drawerCollapsedDp)
			}
			// Expanded
			d.Open = true
			d.ActiveTab = 3
			ops.Reset()
			dims = d.Layout(gtx, th, data)
			if dims.Size.X != w || dims.Size.Y <= drawerCollapsedDp {
				t.Fatalf("dark=%v width=%d expanded: got %+v", dark, w, dims.Size)
			}
		}
	}
}
