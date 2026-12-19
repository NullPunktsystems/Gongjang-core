package components

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/santokki/gpu/headless"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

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

func TestRenderIntentBarVisualProof(t *testing.T) {
	outDir := os.Getenv("INTENT_BAR_PNG_DIR")
	if outDir == "" {
		outDir = t.TempDir()
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	viewports := []struct {
		w, h int
	}{
		{1440, 900},
		{1024, 700},
	}
	modes := []struct {
		name string
		dark bool
	}{
		{"dark", true},
		{"daylight", false},
	}

	for _, vp := range viewports {
		for _, mode := range modes {
			win, err := headless.NewWindow(vp.w, vp.h)
			if err != nil {
				t.Skipf("headless GPU window unavailable: %v", err)
			}

			th := theme.New()
			if !mode.dark {
				th.ToggleTheme()
			}

			state := &IntentBarState{
				Card: &aero.EngineeringDiffCard{
					Prompt:     "Optimize cruise at Mach 1.8 keeping hotspot < 65 C and clearance >= 0.2 mm",
					IntentID:   "demo:intent_encoder",
					PolicyID:   "demo:tool_policy",
					Confidence: 0.97,
					TotalUS:    385,
					Bounds: []aero.BoundTarget{
						{GoalName: "cruise_mach", Op: "=", TargetValue: 1.8, Unit: "Mach", Satisfied: true},
						{GoalName: "peak_temp_c", Op: "<", TargetValue: 65, Unit: "C", Satisfied: true},
						{GoalName: "clearance_mm", Op: ">=", TargetValue: 0.2, Unit: "mm", Satisfied: false},
					},
					ToolsRun: []aero.DiffToolStep{
						{Step: 1, ToolName: "cad.tune_profile", ArgsJSON: json.RawMessage(`{"sweep_deg":42.5,"thickness_pct":6.2}`), Confidence: 0.95, DecisionUS: 26.4},
						{Step: 2, ToolName: "thermal.rebalance", ArgsJSON: json.RawMessage(`{"flow_scale":1.18}`), Confidence: 0.92, DecisionUS: 24.8},
					},
					Telemetry: []aero.TelemetryDelta{
						{Key: "mach", Label: "Cruise Mach", Unit: "Mach", Before: 1.55, After: 1.80, Delta: 0.25, TargetText: "= 1.8 Mach", Improved: true, WithinTarget: true},
						{Key: "temp", Label: "Peak Temp", Unit: "C", Before: 74.2, After: 61.8, Delta: -12.4, Sigma: 0.8, TargetText: "< 65 C", Improved: true, WithinTarget: true},
						{Key: "clearance", Label: "Min Clearance", Unit: "mm", Before: 0.16, After: 0.19, Delta: 0.03, TargetText: ">= 0.2 mm", Improved: true, WithinTarget: false},
						{Key: "margin", Label: "Safety Factor", Unit: "x", Before: 1.52, After: 1.54, Delta: 0.02, Sigma: 0.03, TargetText: ">= 1.5 x", Improved: true, WithinTarget: true},
					},
					UndoFn: func(context.Context) error { return nil },
				},
			}
			state.Editor.SetText(state.Card.Prompt)
			state.DiffActions.ExpandedTools = true

			var ops op.Ops
			var router input.Router
			gtx := layout.Context{
				Ops:         &ops,
				Source:      router.Source(),
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(vp.w, vp.h)),
			}

			paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect{Max: image.Pt(vp.w, vp.h)}.Op())
			layout.Inset{Left: unit.Dp(32), Right: unit.Dp(32), Top: unit.Dp(32), Bottom: unit.Dp(32)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := min(gtx.Constraints.Max.X, 780)
				igtx := gtx
				igtx.Constraints.Min = image.Pt(maxW, 0)
				igtx.Constraints.Max.X = maxW
				dims, _ := LayoutIntentBar(igtx, th, state)
				return dims
			})

			if err := win.Frame(&ops); err != nil {
				win.Release()
				t.Fatalf("win.Frame(%dx%d %s): %v", vp.w, vp.h, mode.name, err)
			}
			img := image.NewRGBA(image.Rect(0, 0, vp.w, vp.h))
			if err := win.Screenshot(img); err != nil {
				win.Release()
				t.Fatalf("win.Screenshot(%dx%d %s): %v", vp.w, vp.h, mode.name, err)
			}
			win.Release()

			outPath := filepath.Join(outDir, fmt.Sprintf("intent_bar_%dx%d_%s.png", vp.w, vp.h, mode.name))
			f, err := os.Create(outPath)
			if err != nil {
				t.Fatalf("os.Create(%s): %v", outPath, err)
			}
			if err := png.Encode(f, img); err != nil {
				f.Close()
				t.Fatalf("png.Encode(%s): %v", outPath, err)
			}
			f.Close()
			t.Logf("rendered %s", outPath)
		}
	}
}

func TestIntentBarHistoryRingBufferAndGuardrailWarn(t *testing.T) {
	var st IntentBarState
	// Push 20 entries (with one consecutive duplicate) -> ring buffer caps at 16.
	for i := 1; i <= 20; i++ {
		p := fmt.Sprintf("prompt-%02d", i)
		st.RecordHistory(p)
		if i == 10 {
			st.RecordHistory(p) // duplicate consecutive entry ignored
		}
	}
	hist := st.History()
	if len(hist) != 16 {
		t.Fatalf("History len = %d, want 16", len(hist))
	}
	if hist[0] != "prompt-05" || hist[15] != "prompt-20" {
		t.Fatalf("unexpected ring window: first=%q last=%q", hist[0], hist[15])
	}

	// Live draft preserved across Up/Down cycling.
	st.Editor.SetText("draft-in-progress")
	if !st.HistoryPrev() || st.Prompt() != "prompt-20" {
		t.Fatalf("first Up = %q, want prompt-20", st.Prompt())
	}
	if !st.HistoryPrev() || st.Prompt() != "prompt-19" {
		t.Fatalf("second Up = %q, want prompt-19", st.Prompt())
	}
	if !st.HistoryNext() || st.Prompt() != "prompt-20" {
		t.Fatalf("first Down = %q, want prompt-20", st.Prompt())
	}
	if !st.HistoryNext() || st.Prompt() != "draft-in-progress" {
		t.Fatalf("second Down = %q, want draft-in-progress", st.Prompt())
	}

	// GuardrailViolated card renders cleanly without panic.
	th := theme.New()
	st.Card = &aero.EngineeringDiffCard{
		Prompt:            "boost Mach 1.8 without breaking margin",
		GuardrailViolated: true,
		Confidence:        0.91,
		TotalUS:           210,
		Telemetry: []aero.TelemetryDelta{
			{Key: "margin", Label: "Margin", Unit: "x", Before: 1.5, After: 1.2, Delta: -0.3, TargetText: ">= 1.5 x", Guardrail: true, WithinTarget: false},
		},
	}
	gtx := newIntentTestGtx(800, 400)
	dims, _ := LayoutIntentBar(gtx, th, &st)
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		t.Fatalf("expected non-zero dims for GuardrailViolated card, got %+v", dims.Size)
	}
}
