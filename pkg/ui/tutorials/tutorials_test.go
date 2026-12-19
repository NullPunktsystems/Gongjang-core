package tutorials

import (
	"image"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

type demoState struct {
	Ready  bool
	Export bool
}

func TestTutorialsJSONAndProgressionAndPersistence(t *testing.T) {
	rawJSON := []byte(`[
		{
			"id": "quickstart",
			"title": "Quick Start",
			"summary": "Two-step onboarding",
			"steps": [
				{"id": "s1", "title": "Init Workspace", "instruction": "Create initial part", "spotlight_target": "viewport"},
				{"id": "s2", "title": "Export CAD", "instruction": "Export STEP file"}
			]
		}
	]`)
	defs, err := LoadScenariosJSON(rawJSON)
	if err != nil {
		t.Fatalf("LoadScenariosJSON: %v", err)
	}

	state := demoState{}
	scenarios := BindJSONScenarios[demoState](
		defs,
		map[string]func(demoState) bool{
			"s1": func(s demoState) bool { return s.Ready },
			"s2": func(s demoState) bool { return s.Export },
		},
		map[string]func() error{
			"s1": func() error { state.Ready = true; return nil },
			"s2": func() error { state.Export = true; return nil },
		},
	)

	prefsPath := filepath.Join(t.TempDir(), "tutorials_prefs.json")
	panel := NewPanel(scenarios, PanelConfig[demoState]{
		Snapshot:  func() demoState { return state },
		PrefsPath: prefsPath,
	})

	if panel.ID() != "tutorials" {
		t.Fatalf("ID = %q", panel.ID())
	}
	if err := panel.ApplyCurrentStep(); err != nil {
		t.Fatalf("ApplyCurrentStep 1: %v", err)
	}
	if panel.StepIndex != 1 {
		t.Fatalf("StepIndex = %d, want 1", panel.StepIndex)
	}
	if err := panel.ApplyCurrentStep(); err != nil {
		t.Fatalf("ApplyCurrentStep 2: %v", err)
	}
	if !panel.IsScenarioCompleted("quickstart") {
		t.Fatal("expected quickstart to be completed")
	}

	// Reload preferences into a fresh panel.
	panel2 := NewPanel(scenarios, PanelConfig[demoState]{
		Snapshot: func() demoState { return state },
	})
	if err := panel2.LoadPreferences(prefsPath); err != nil {
		t.Fatalf("LoadPreferences: %v", err)
	}
	if !panel2.IsScenarioCompleted("quickstart") {
		t.Fatal("expected persisted completion after LoadPreferences")
	}

	// Dismissed layout invariant: returns 0x0 immediately.
	panel2.Dismiss()
	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(1024, 600)),
	}
	dims := panel2.Layout(gtx, th)
	if dims.Size != (image.Point{}) {
		t.Fatalf("dismissed Layout size = %v, want 0x0", dims.Size)
	}

	// Active layout & spotlight overlay render cleanly.
	panel2.Reopen()
	dims = panel2.Layout(gtx, th)
	if dims.Size.Y <= 0 {
		t.Fatalf("active Layout height = %d, want > 0", dims.Size.Y)
	}
	spDims := LayoutSpotlightOverlay(gtx, th, image.Rect(100, 100, 300, 200), "Click here")
	if spDims.Size != gtx.Constraints.Max {
		t.Fatalf("spotlight dims = %v, want %v", spDims.Size, gtx.Constraints.Max)
	}
}

func BenchmarkDismissedLayoutZeroAlloc(b *testing.B) {
	panel := NewPanel([]Scenario[demoState]{{ID: "s", Title: "S"}}, PanelConfig[demoState]{})
	panel.Dismiss()
	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(1024, 600)),
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = panel.Layout(gtx, th)
	}
}
