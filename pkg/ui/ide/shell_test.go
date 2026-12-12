package ide

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestDockPaneClampAndToggle(t *testing.T) {
	t.Parallel()

	d := NewDockPane("Explorer", DockLeft, 240)
	d.WidthDp = 50
	d.ClampWidth()
	if d.WidthDp != d.MinWidthDp {
		t.Fatalf("expected min width %d, got %d", d.MinWidthDp, d.WidthDp)
	}
	d.WidthDp = 999
	d.ClampWidth()
	if d.WidthDp != d.MaxWidthDp {
		t.Fatalf("expected max width %d, got %d", d.MaxWidthDp, d.WidthDp)
	}
	d.Toggle()
	if d.Open {
		t.Fatalf("expected dock to be closed after Toggle")
	}
}

func TestSplitViewportRatioClamp(t *testing.T) {
	t.Parallel()

	sv := NewSplitViewport()
	sv.Ratio = 0.05
	sv.ClampRatio()
	if sv.Ratio != 0.2 {
		t.Fatalf("expected ratio clamped to 0.2, got %v", sv.Ratio)
	}
	sv.Ratio = 0.95
	sv.ClampRatio()
	if sv.Ratio != 0.8 {
		t.Fatalf("expected ratio clamped to 0.8, got %v", sv.Ratio)
	}
}

func TestWorkbenchShellHeadlessLayout(t *testing.T) {
	t.Parallel()

	th := theme.New()
	sh := NewWorkbenchShell("Orbit: RMB drag | Pan: MMB drag | Command Palette: Ctrl+K")

	dummyPane := func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}

	cfg := ShellConfig{
		AppName:       "GONGJANG",
		DocumentTitle: "demo-assembly.gj",
		Tabs: []WorkbenchTab{
			{ID: "design", Label: "Design"},
			{ID: "sim", Label: "Simulate"},
		},
		ActiveTabID: "design",
		PrimaryCTA:  &PrimaryAction{Label: "Export"},
		Tools: []ToolDef{
			{ID: "select", Label: "SEL", Tooltip: "Select Tool", Shortcut: "V"},
			{ID: "measure", Label: "MSR", Tooltip: "Measure Ruler", Shortcut: "M"},
		},
		ExplorerBody:    dummyPane,
		InspectorBody:   dummyPane,
		PrimaryViewport: dummyPane,
		SecondViewport:  dummyPane,
		StatusCells: []StatusCell{
			{Label: "BRANCH", Value: "main"},
			{Label: "FPS", Value: "60.0", Right: true},
		},
	}

	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1440, 900)),
	}

	for _, mode := range []SplitMode{SplitSingle, SplitHorizontal, SplitVertical} {
		ops.Reset()
		sh.Viewport.Mode = mode
		dims := sh.Layout(gtx, th, cfg)
		if dims.Size.X != 1440 || dims.Size.Y != 900 {
			t.Fatalf("mode %d: expected 1440x900, got %v", mode, dims.Size)
		}
	}

	// Test collapsed docks + daylight theme
	th.ToggleTheme()
	sh.Explorer.Open = false
	sh.Inspector.Open = false
	sh.ToolRail.Open = false
	sh.Hint.Dismissed = true
	ops.Reset()
	dims := sh.Layout(gtx, th, cfg)
	if dims.Size.X != 1440 || dims.Size.Y != 900 {
		t.Fatalf("collapsed daylight layout: expected 1440x900, got %v", dims.Size)
	}
}
