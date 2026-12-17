package components

import (
	"context"
	"encoding/json"
	"image"
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/aero"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func newIntentTestGtx(w, h int) layout.Context {
	var ops op.Ops
	var router input.Router
	return layout.Context{
		Ops:    &ops,
		Source: router.Source(),
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{
			Min: image.Pt(0, 0),
			Max: image.Pt(w, h),
		},
	}
}

func TestLayoutIntentBarAndDiffCardThemes(t *testing.T) {
	darkTh := theme.New()
	lightTh := theme.New()
	lightTh.ToggleTheme()
	themes := []*theme.Theme{darkTh, lightTh}

	for _, th := range themes {
		state := &IntentBarState{
			Card: &aero.EngineeringDiffCard{
				Prompt:     "Keep temperature < 65 C at Mach 1.8",
				IntentID:   "demo:intent_encoder",
				PolicyID:   "demo:tool_policy",
				Confidence: 0.96,
				TotalUS:    420,
				Bounds: []aero.BoundTarget{
					{GoalName: "peak_temp_c", Op: "<", TargetValue: 65, Unit: "C", Satisfied: true},
					{GoalName: "mach", Op: "=", TargetValue: 1.8, Unit: "Mach", Satisfied: true},
				},
				ToolsRun: []aero.DiffToolStep{
					{Step: 1, ToolName: "demo.tune", ArgsJSON: json.RawMessage(`{"gain":0.8}`), Confidence: 0.94, DecisionUS: 24.5},
				},
				Telemetry: []aero.TelemetryDelta{
					{Key: "temp", Label: "Peak Temp", Unit: "C", Before: 72.4, After: 61.2, Delta: -11.2, Sigma: 0.9, TargetText: "< 65 C", Improved: true, WithinTarget: true},
					{Key: "margin", Label: "Margin", Unit: "x", Before: 1.4, After: 1.35, Delta: -0.05, TargetText: ">= 1.5 x", Improved: false, WithinTarget: false},
				},
				UndoFn: func(context.Context) error { return nil },
			},
		}
		state.Editor.SetText("Keep temperature < 65 C")
		state.DiffActions.ExpandedTools = true

		gtx := newIntentTestGtx(900, 600)
		dims, act := LayoutIntentBar(gtx, th, state)
		if act != IntentBarNone {
			t.Fatalf("unexpected initial action %v", act)
		}
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("expected non-zero IntentBar dimensions, got %+v", dims.Size)
		}
		if dims.Size.X > 900 {
			t.Fatalf("IntentBar exceeded max width: %d > 900", dims.Size.X)
		}
	}
}

func TestLayoutEngineeringDiffCardAbstainedAndNilGuards(t *testing.T) {
	th := theme.New()
	gtx := newIntentTestGtx(640, 480)

	if dims, act := LayoutIntentBar(gtx, th, nil); dims.Size != (image.Point{}) || act != IntentBarNone {
		t.Fatalf("nil state should return zero dims and IntentBarNone")
	}
	if dims, act := LayoutEngineeringDiffCard(gtx, th, nil, nil); dims.Size != (image.Point{}) || act != IntentBarNone {
		t.Fatalf("nil card should return zero dims and IntentBarNone")
	}

	var actions IntentDiffActions
	abstained := &aero.EngineeringDiffCard{
		Prompt:        "what is the weather today?",
		Abstained:     true,
		AbstainReason: "out_of_domain_chat",
		Confidence:    0.04,
		TotalUS:       58,
	}
	dims, act := LayoutEngineeringDiffCard(gtx, th, abstained, &actions)
	if act != IntentBarNone {
		t.Fatalf("unexpected action on abstained card: %v", act)
	}
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		t.Fatalf("expected non-zero abstained card dims, got %+v", dims.Size)
	}
}
