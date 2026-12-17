package aero_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/aero"
	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

func buildTestIntentAeroModel(t testing.TB, inDomainBias float64) *neural.AeroModel {
	t.Helper()
	hDim := 16
	embDim := 16
	vocab := 128
	nBlocks := 1
	inDim := 4 // 2 state + 2 goal
	numTools := 3

	makeDense := func(inD, outD int, bias []float64, scale float64) neural.DenseParams {
		w := make([]float64, inD*outD)
		b := make([]float64, outD)
		for o := 0; o < outD; o++ {
			if o < len(bias) {
				b[o] = bias[o]
			}
			for i := 0; i < inD; i++ {
				w[o*inD+i] = scale * math.Cos(float64(o*5+i*3+1))
			}
		}
		return neural.DenseParams{InDim: inD, OutDim: outD, W: w, B: b}
	}
	makeLN := func(d int) neural.LayerNormParams {
		g := make([]float64, d)
		for i := range g {
			g[i] = 1
		}
		return neural.LayerNormParams{Gamma: g, Beta: make([]float64, d)}
	}

	taskSpec := neural.AeroTaskSpec{
		ID:          "demo:surrogate",
		InputNames:  []string{"temp_c", "mach"},
		OutputNames: []string{"temp_pred", "margin_pred"},
		XMean:       []float64{60, 1.0},
		XStd:        []float64{20, 0.5},
		YMean:       []float64{60, 1.5},
		YStd:        []float64{10, 0.5},
	}

	policySpec := neural.AeroPolicySpec{
		ID:         "demo:tool_policy",
		StateNames: []string{"temp_c", "mach"},
		GoalNames:  []string{"target_temp_c", "target_mach"},
		XMean:      []float64{60, 1.0, 60, 1.0},
		XStd:       []float64{20, 0.5, 20, 0.5},
		Tools: []neural.AeroPolicyToolSpec{
			{ToolName: "env.inspect", ReadOnly: true},
			{
				ToolName: "env.set_params",
				ReadOnly: false,
				ArgNames: []string{"temp_delta", "mach_target"},
				ArgMin:   []float64{-30, 0.5},
				ArgMax:   []float64{30, 3.0},
				YMean:    []float64{-12.0, 1.8},
				YStd:     []float64{1.0, 0.1},
			},
			{ToolName: "abstain", ReadOnly: true},
		},
		AbstainIndex:  2,
		ActiveBlocks:  1,
		RouterTemp:    1.0,
		IDDisagreeRef: 0.25,
	}

	intentSpec := neural.AeroIntentSpec{
		ID:            "demo:intent_encoder",
		App:           "demo",
		PolicyID:      "demo:tool_policy",
		GoalNames:     []string{"target_temp_c", "target_mach"},
		GoalDefaults:  []float64{65.0, 1.2},
		GoalMin:       []float64{20.0, 0.3},
		GoalMax:       []float64{120.0, 3.0},
		YMean:         []float64{60.0, 1.5},
		YStd:          []float64{15.0, 0.5},
		CalibScale:    1.0,
		VocabBuckets:  vocab,
		EmbedDim:      embDim,
		HiddenDim:     hDim,
		MinCharN:      3,
		MaxCharN:      5,
		MaxWordN:      2,
		OODThreshold:  4.0,
		IDDisagreeRef: 0.25,
		UnitBindings: []neural.AeroIntentUnitBinding{
			{
				GoalIndex:       0,
				GoalName:        "target_temp_c",
				Dimension:       "temperature_c",
				ContextKeywords: []string{"temp", "temperature", "hotspot", "thermal"},
				MinVal:          20.0,
				MaxVal:          120.0,
				DefaultOp:       "<=",
			},
			{
				GoalIndex:       1,
				GoalName:        "target_mach",
				Dimension:       "mach",
				ContextKeywords: []string{"mach", "cruise", "speed"},
				MinVal:          0.3,
				MaxVal:          3.0,
				DefaultOp:       "=",
			},
		},
	}

	members := make([]neural.AeroMember, 3)
	for m := range members {
		// Policy router strongly selects tool 1 (env.set_params).
		routerBias := []float64{-3.0, 4.0, -4.0}
		// Intent mask head: [active0, active1, in_domain_logit].
		maskBias := []float64{2.0, -2.0, inDomainBias}
		// Intent goal head: [mu0, mu1, logvar0, logvar1].
		goalBias := []float64{0.0, 0.0, -2.0, -2.0}

		embQ8 := make([]int8, vocab*embDim)
		for i := range embQ8 {
			embQ8[i] = int8((i + m) % 7)
		}
		embScale := make([]float64, vocab)
		for i := range embScale {
			embScale[i] = 0.01
		}

		members[m] = neural.AeroMember{
			Blocks: []neural.ResNetBlock{
				{
					LN:  makeLN(hDim),
					FC1: makeDense(hDim, hDim, nil, 0.01),
					FC2: makeDense(hDim, hDim, nil, 0.01),
				},
			},
			FinalLN: makeLN(hDim),
			Tasks: map[string]neural.AeroTaskAdapter{
				taskSpec.ID: {
					InputProj: makeDense(2, hDim, nil, 0.02),
					TaskBias:  make([]float64, hDim),
					BlockFiLM: []neural.AeroFiLM{{Gamma: make([]float64, hDim), Beta: make([]float64, hDim)}},
					Head:      makeDense(hDim, 4, []float64{0, 0, -1.5, -1.5}, 0.01),
					Skip:      makeDense(2, 2, nil, 0.01),
				},
			},
			Policies: map[string]neural.AeroPolicyAdapter{
				policySpec.ID: {
					InputProj:  makeDense(inDim, hDim, nil, 0.01),
					PolicyBias: make([]float64, hDim),
					BlockFiLM:  []neural.AeroFiLM{{Gamma: make([]float64, hDim), Beta: make([]float64, hDim)}},
					RouterHead: makeDense(hDim, numTools, routerBias, 0.005),
					ArgHeads: []neural.AeroToolArgHead{
						{},
						{
							Head: makeDense(hDim, 4, []float64{0, 0, -2.0, -2.0}, 0.005),
							Skip: makeDense(inDim, 2, nil, 0.005),
						},
						{},
					},
				},
			},
			Intents: map[string]neural.AeroIntentAdapter{
				intentSpec.ID: {
					EmbedQ8:    embQ8,
					EmbedScale: embScale,
					EmbedLN:    makeLN(embDim),
					FC1:        makeDense(embDim, hDim, nil, 0.01),
					BlockLN:    makeLN(hDim),
					BlockFC1:   makeDense(hDim, hDim, nil, 0.01),
					BlockFC2:   makeDense(hDim, hDim, nil, 0.01),
					FinalLN:    makeLN(hDim),
					GoalHead:   makeDense(hDim, 4, goalBias, 0.005),
					MaskHead:   makeDense(hDim, 3, maskBias, 0.005),
				},
			},
		}
	}

	ck := neural.AeroCheckpoint{
		Name:         "aero-test-intent",
		Version:      "0.2-b-test",
		Architecture: "aero_film_resnet_ensemble_v1",
		HiddenDim:    hDim,
		NumBlocks:    nBlocks,
		Activation:   "silu",
		LayerNormEps: 1e-5,
		Tasks:        map[string]neural.AeroTaskSpec{taskSpec.ID: taskSpec},
		Policies:     map[string]neural.AeroPolicySpec{policySpec.ID: policySpec},
		Intents:      map[string]neural.AeroIntentSpec{intentSpec.ID: intentSpec},
		Members:      members,
	}
	raw, err := json.Marshal(ck)
	if err != nil {
		t.Fatalf("marshal ck: %v", err)
	}
	model, err := neural.LoadAeroCheckpoint(raw)
	if err != nil {
		t.Fatalf("LoadAeroCheckpoint: %v", err)
	}
	return model
}

func TestApplyUnitBindingsContextAndClamp(t *testing.T) {
	spec := neural.AeroIntentSpec{
		ID:        "demo:lengths",
		GoalNames: []string{"clearance_mm", "width_mm", "peak_temp_c"},
		GoalMin:   []float64{0.05, 0.1, 20.0},
		GoalMax:   []float64{5.0, 20.0, 100.0},
		UnitBindings: []neural.AeroIntentUnitBinding{
			{GoalIndex: 0, GoalName: "clearance_mm", Dimension: "length_mm", ContextKeywords: []string{"clearance", "gap", "spacing"}, MinVal: 0.05, MaxVal: 5.0, DefaultOp: ">="},
			{GoalIndex: 1, GoalName: "width_mm", Dimension: "length_mm", ContextKeywords: []string{"width", "thickness"}, MinVal: 0.1, MaxVal: 20.0, DefaultOp: "="},
			{GoalIndex: 2, GoalName: "peak_temp_c", Dimension: "temperature_c", ContextKeywords: []string{"temp", "thermal"}, MinVal: 20.0, MaxVal: 100.0, DefaultOp: "<="},
		},
	}
	dec := &neural.AeroIntentDecision{
		GoalMean:   []float64{1.0, 1.0, 80.0},
		GoalStd:    []float64{0.4, 0.5, 5.0},
		ActiveProb: []float64{0.1, 0.1, 0.2},
	}

	prompt := "keep clearance >= 200 um, set width 1.5 mm, cap thermal < 150 C"
	parsed := aero.ParseConstraints(prompt)
	bounds := aero.ApplyUnitBindingsWithPrompt(prompt, spec, dec, parsed)
	if len(bounds) != 3 {
		t.Fatalf("got %d bounds %+v, want 3", len(bounds), bounds)
	}
	if math.Abs(dec.GoalMean[0]-0.2) > 1e-6 {
		t.Fatalf("clearance_mm = %g, want 0.2", dec.GoalMean[0])
	}
	if math.Abs(dec.GoalMean[1]-1.5) > 1e-6 {
		t.Fatalf("width_mm = %g, want 1.5", dec.GoalMean[1])
	}
	// 150 C must clamp to GoalMax = 100 C.
	if math.Abs(dec.GoalMean[2]-100.0) > 1e-6 {
		t.Fatalf("peak_temp_c = %g, want clamped 100.0", dec.GoalMean[2])
	}
	for i := 0; i < 3; i++ {
		if dec.GoalStd[i] != 0 || dec.ActiveProb[i] != 1.0 {
			t.Fatalf("goal[%d] expected std=0 active=1, got std=%g active=%g", i, dec.GoalStd[i], dec.ActiveProb[i])
		}
	}
}

type testEnvState struct {
	tempC float64
	mach  float64
}

type testSnapshotter struct {
	env       *testEnvState
	committed bool
}

func (s *testSnapshotter) Capture(context.Context) (any, error) {
	return *s.env, nil
}

func (s *testSnapshotter) Restore(_ context.Context, snap any) error {
	*s.env = snap.(testEnvState)
	return nil
}

func (s *testSnapshotter) Commit(context.Context, any) error {
	s.committed = true
	return nil
}

func TestIntentRunnerEndToEndApplyAndUndo(t *testing.T) {
	model := buildTestIntentAeroModel(t, 4.0)
	reg := codemode.NewRegistry()

	env := &testEnvState{tempC: 74.0, mach: 1.1}
	snapper := &testSnapshotter{env: env}

	type setParamsIn struct {
		TempDelta  float64 `json:"temp_delta"`
		MachTarget float64 `json:"mach_target"`
	}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "env.set_params",
		Category:    "env",
		Summary:     "Adjust operating parameters",
		Description: "Adjust temperature and Mach number",
		ReadOnly:    false,
	}, func(_ context.Context, in setParamsIn) (map[string]float64, error) {
		env.tempC += in.TempDelta
		env.mach = in.MachTarget
		return map[string]float64{"temp_c": env.tempC, "mach": env.mach}, nil
	}); err != nil {
		t.Fatalf("RegisterTyped: %v", err)
	}

	runner, err := aero.NewIntentRunner(aero.IntentRunnerConfig{
		Model:    model,
		Registry: reg,
		IntentID: "demo:intent_encoder",
		Observer: func(context.Context, *codemode.Registry, codemode.CallOptions) ([]float64, error) {
			return []float64{env.tempC, env.mach}, nil
		},
		Guard: aero.GuardConfig{
			MaxSteps: 1,
		},
		Telemetry: aero.TelemetrySpec{
			SurrogateTaskID: "demo:surrogate",
			Fields: []aero.TelemetryField{
				{Key: "temp_c", Label: "Peak Temp", Unit: "C", StateIndex: 0, GoalIndex: 0, LowerBetter: true, SurrogateOut: 0},
				{Key: "mach", Label: "Cruise Mach", Unit: "Mach", StateIndex: 1, GoalIndex: 1, HigherBetter: true, SurrogateOut: 1},
			},
		},
		Snapshotter: snapper,
	})
	if err != nil {
		t.Fatalf("NewIntentRunner: %v", err)
	}

	card, err := runner.RunIntent(context.Background(), "Keep temperature < 65 C at Mach 1.8", codemode.CallOptions{})
	if err != nil {
		t.Fatalf("RunIntent: %v", err)
	}
	if card.Abstained {
		t.Fatalf("unexpected abstain: %s", card.AbstainReason)
	}
	if len(card.Bounds) != 2 {
		t.Fatalf("expected 2 bounds, got %d", len(card.Bounds))
	}
	if len(card.ToolsRun) != 1 || card.ToolsRun[0].ToolName != "env.set_params" {
		t.Fatalf("unexpected ToolsRun: %+v", card.ToolsRun)
	}
	if len(card.Telemetry) != 2 {
		t.Fatalf("expected 2 telemetry rows, got %d", len(card.Telemetry))
	}
	if !card.Telemetry[0].WithinTarget || !card.Telemetry[0].Improved {
		t.Fatalf("expected temp telemetry within target and improved, got %+v", card.Telemetry[0])
	}
	if card.Telemetry[0].Sigma <= 0 {
		t.Fatalf("expected positive surrogate sigma, got %g", card.Telemetry[0].Sigma)
	}

	if err := card.Apply(context.Background()); err != nil {
		t.Fatalf("card.Apply: %v", err)
	}
	if !card.Applied || !snapper.committed {
		t.Fatalf("expected Applied=true and snapper.committed=true")
	}

	if err := card.Undo(context.Background()); err != nil {
		t.Fatalf("card.Undo: %v", err)
	}
	if !card.Undone || env.tempC != 74.0 || env.mach != 1.1 {
		t.Fatalf("Undo failed to restore pre-run state: undone=%v env=%+v", card.Undone, *env)
	}
}

func TestIntentRunnerAbstainsOnOODPrompt(t *testing.T) {
	model := buildTestIntentAeroModel(t, -5.0) // strongly out-of-domain
	reg := codemode.NewRegistry()

	called := false
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name: "env.set_params",
	}, func(context.Context, map[string]any) (map[string]any, error) {
		called = true
		return nil, nil
	}); err != nil {
		t.Fatalf("RegisterTyped: %v", err)
	}

	runner, err := aero.NewIntentRunner(aero.IntentRunnerConfig{
		Model:    model,
		Registry: reg,
		IntentID: "demo:intent_encoder",
		Observer: func(context.Context, *codemode.Registry, codemode.CallOptions) ([]float64, error) {
			return []float64{74.0, 1.1}, nil
		},
		Guard: aero.GuardConfig{MaxSteps: 2},
	})
	if err != nil {
		t.Fatalf("NewIntentRunner: %v", err)
	}

	card, err := runner.RunIntent(context.Background(), "tell me a joke about airplanes", codemode.CallOptions{})
	if err != nil {
		t.Fatalf("RunIntent: %v", err)
	}
	if !card.Abstained {
		t.Fatalf("expected OOD abstain, got Abstained=false")
	}
	if called || len(card.ToolsRun) != 0 {
		t.Fatalf("expected zero tool calls on abstained prompt")
	}
}

func TestRegisterAeroIntentTool(t *testing.T) {
	model := buildTestIntentAeroModel(t, 4.0)
	reg := codemode.NewRegistry()
	if err := aero.RegisterAeroTools(reg, model); err != nil {
		t.Fatalf("RegisterAeroTools: %v", err)
	}

	statusRaw, err := reg.Call(context.Background(), codemode.CallOptions{ReadOnly: true}, "aero.status", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("aero.status: %v", err)
	}
	statusBytes, _ := json.Marshal(statusRaw)
	var status struct {
		Intents []string `json:"intents"`
	}
	if err := json.Unmarshal(statusBytes, &status); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if len(status.Intents) != 1 || status.Intents[0] != "demo:intent_encoder" {
		t.Fatalf("unexpected intents in aero.status: %+v", status.Intents)
	}

	intentRaw, err := reg.Call(context.Background(), codemode.CallOptions{ReadOnly: true}, "aero.intent", json.RawMessage(`{"intent_id":"demo:intent_encoder","prompt":"Keep temp < 65 C at Mach 1.8"}`))
	if err != nil {
		t.Fatalf("aero.intent: %v", err)
	}
	intentBytes, _ := json.Marshal(intentRaw)
	var out struct {
		Abstained bool               `json:"abstained"`
		GoalMean  []float64          `json:"goal_mean"`
		Bounds    []aero.BoundTarget `json:"bounds"`
	}
	if err := json.Unmarshal(intentBytes, &out); err != nil {
		t.Fatalf("unmarshal aero.intent: %v", err)
	}
	if out.Abstained || len(out.Bounds) != 2 {
		t.Fatalf("unexpected aero.intent output: %+v", out)
	}
	if math.Abs(out.GoalMean[0]-65.0) > 1e-6 || math.Abs(out.GoalMean[1]-1.8) > 1e-6 {
		t.Fatalf("unexpected bound GoalMean: %+v", out.GoalMean)
	}
}

func BenchmarkEncodeParseBind(b *testing.B) {
	model := buildTestIntentAeroModel(b, 4.0)
	spec, _ := model.IntentSpec("demo:intent_encoder")
	prompt := "Keep temperature < 65 C at Mach 1.8"
	var dec neural.AeroIntentDecision
	if err := model.EncodeIntentInto(spec.ID, prompt, &dec); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := model.EncodeIntentInto(spec.ID, prompt, &dec); err != nil {
			b.Fatal(err)
		}
		parsed := aero.ParseConstraints(prompt)
		_ = aero.ApplyUnitBindingsWithPrompt(prompt, spec, &dec, parsed)
	}
}

func TestParseGuardrailClausesAndEnforcement(t *testing.T) {
	prompts := []struct {
		prompt     string
		wantCount  int
		wantPhrase string
		wantTarget string
	}{
		{
			prompt:     "boost L/D at Mach 1.8 without breaking spar margin",
			wantCount:  1,
			wantPhrase: "without breaking",
			wantTarget: "spar margin",
		},
		{
			prompt:     "fix the thermal hotspot on the power rail < 65 C without breaking clearance",
			wantCount:  1,
			wantPhrase: "without breaking",
			wantTarget: "clearance",
		},
		{
			prompt:     "reduce drag while preserving structural margin and do not exceed peak temp",
			wantCount:  1,
			wantPhrase: "do not exceed",
			wantTarget: "peak temp",
		},
		{
			prompt:     "maintain stability margin and without violating clearance",
			wantCount:  2,
			wantPhrase: "maintain",
			wantTarget: "stability margin",
		},
	}

	for _, tc := range prompts {
		got := aero.ParseGuardrailClauses(tc.prompt)
		if len(got) != tc.wantCount {
			t.Fatalf("ParseGuardrailClauses(%q) = %+v (len %d), want %d", tc.prompt, got, len(got), tc.wantCount)
		}
		if got[0].Phrase != tc.wantPhrase || got[0].Target != tc.wantTarget {
			t.Errorf("ParseGuardrailClauses(%q)[0] = %+v, want phrase=%q target=%q", tc.prompt, got[0], tc.wantPhrase, tc.wantTarget)
		}
	}

	// End-to-end guardrail violation detection: tool degrades guarded metric.
	model := buildTestIntentAeroModel(t, 4.0)
	reg := codemode.NewRegistry()

	// Here env.tempC starts at 60 C and tool raises temp by +20 C (violating "without exceeding temp").
	env := &testEnvState{tempC: 60.0, mach: 1.5}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name: "env.set_params",
	}, func(_ context.Context, _ map[string]any) (map[string]float64, error) {
		env.tempC = 82.0 // violates guarded temp ceiling of 60 C!
		env.mach = 1.8
		return map[string]float64{"temp_c": env.tempC, "mach": env.mach}, nil
	}); err != nil {
		t.Fatalf("RegisterTyped: %v", err)
	}

	runner, err := aero.NewIntentRunner(aero.IntentRunnerConfig{
		Model:    model,
		Registry: reg,
		IntentID: "demo:intent_encoder",
		Observer: func(context.Context, *codemode.Registry, codemode.CallOptions) ([]float64, error) {
			return []float64{env.tempC, env.mach}, nil
		},
		Guard: aero.GuardConfig{MaxSteps: 1},
		Telemetry: aero.TelemetrySpec{
			Fields: []aero.TelemetryField{
				{Key: "temp_c", Label: "Peak Temp", Unit: "C", StateIndex: 0, GoalIndex: 0, LowerBetter: true},
				{Key: "mach", Label: "Cruise Mach", Unit: "Mach", StateIndex: 1, GoalIndex: 1, HigherBetter: true},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewIntentRunner: %v", err)
	}

	card, err := runner.RunIntent(context.Background(), "boost cruise to Mach 1.8 without exceeding temp", codemode.CallOptions{})
	if err != nil {
		t.Fatalf("RunIntent: %v", err)
	}
	if !card.GuardrailViolated {
		t.Fatalf("expected GuardrailViolated=true when temp degraded 60 -> 82 C, card=%+v", card)
	}
	if len(card.Telemetry) < 1 || !card.Telemetry[0].Guardrail || card.Telemetry[0].WithinTarget {
		t.Fatalf("expected telemetry[0] Guardrail=true WithinTarget=false, got %+v", card.Telemetry)
	}
}

func TestIntentRunnerRollbackOnAfterObserverError(t *testing.T) {
	model := buildTestIntentAeroModel(t, 4.0)
	reg := codemode.NewRegistry()

	env := &testEnvState{tempC: 74.0, mach: 1.1}
	snapper := &testSnapshotter{env: env}

	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name: "env.set_params",
	}, func(_ context.Context, _ map[string]any) (map[string]float64, error) {
		env.tempC = 61.0
		env.mach = 1.8
		return map[string]float64{"temp_c": env.tempC, "mach": env.mach}, nil
	}); err != nil {
		t.Fatalf("RegisterTyped: %v", err)
	}

	obsCalls := 0
	runner, err := aero.NewIntentRunner(aero.IntentRunnerConfig{
		Model:    model,
		Registry: reg,
		IntentID: "demo:intent_encoder",
		Observer: func(context.Context, *codemode.Registry, codemode.CallOptions) ([]float64, error) {
			obsCalls++
			// Call 1 = BeforeState, Call 2 = Agent.Step, Call 3 = AfterState (fail!)
			if obsCalls >= 3 {
				return nil, errors.New("injected after-observer failure")
			}
			return []float64{env.tempC, env.mach}, nil
		},
		Guard:       aero.GuardConfig{MaxSteps: 1},
		Snapshotter: snapper,
	})
	if err != nil {
		t.Fatalf("NewIntentRunner: %v", err)
	}

	card, err := runner.RunIntent(context.Background(), "Keep temperature < 65 C at Mach 1.8", codemode.CallOptions{})
	if err == nil {
		t.Fatalf("expected error on after-observer failure, got nil")
	}
	if env.tempC != 74.0 || env.mach != 1.1 {
		t.Fatalf("expected automatic rollback to (74.0, 1.1), got %+v", *env)
	}
	if card == nil || card.UndoFn == nil || !card.Undone {
		t.Fatalf("expected UndoFn wired and card.Undone=true after rollback, got %+v", card)
	}
}

func TestApplyUnitBindingsPriorityGoalPreservesPhysicalTarget(t *testing.T) {
	spec := neural.AeroIntentSpec{
		ID:        "demo:priority_goals",
		GoalNames: []string{"g_stealth_rcs", "g_thermal_pdn"},
		GoalMin:   []float64{0.0, 0.0},
		GoalMax:   []float64{1.0, 1.0},
		UnitBindings: []neural.AeroIntentUnitBinding{
			{
				GoalIndex:       0,
				GoalName:        "g_stealth_rcs",
				Dimension:       "rcs_dbsm",
				ContextKeywords: []string{"rcs", "frontal", "signature", "stealth"},
				MinVal:          -40.0,
				MaxVal:          10.0,
				DefaultOp:       "<=",
			},
			{
				GoalIndex:       1,
				GoalName:        "g_thermal_pdn",
				Dimension:       "temperature_c",
				ContextKeywords: []string{"temp", "hotspot", "thermal"},
				MinVal:          20.0,
				MaxVal:          120.0,
				DefaultOp:       "<=",
			},
		},
	}
	dec := &neural.AeroIntentDecision{
		GoalMean:   []float64{0.2, 0.92},
		GoalStd:    []float64{0.15, 0.10},
		ActiveProb: []float64{0.1, 0.4},
	}

	prompt := "reduce frontal RCS below -20 dBsm and keep hotspot < 65 C"
	parsed := aero.ParseConstraints(prompt)
	bounds := aero.ApplyUnitBindingsWithPrompt(prompt, spec, dec, parsed)
	if len(bounds) != 2 {
		t.Fatalf("got %d bounds %+v, want 2", len(bounds), bounds)
	}
	// Physical target values must be preserved in BoundTarget (not clamped to [0,1]).
	if math.Abs(bounds[0].TargetValue-(-20.0)) > 1e-6 {
		t.Fatalf("bounds[0].TargetValue = %g, want -20.0", bounds[0].TargetValue)
	}
	if math.Abs(bounds[1].TargetValue-65.0) > 1e-6 {
		t.Fatalf("bounds[1].TargetValue = %g, want 65.0", bounds[1].TargetValue)
	}
	// Priority goal weights stay in [0.85, 1.0] (never overwritten with -20 or 65, never zeroed).
	if math.Abs(dec.GoalMean[0]-0.85) > 1e-6 {
		t.Fatalf("dec.GoalMean[0] = %g, want 0.85", dec.GoalMean[0])
	}
	if math.Abs(dec.GoalMean[1]-0.92) > 1e-6 {
		t.Fatalf("dec.GoalMean[1] = %g, want preserved 0.92", dec.GoalMean[1])
	}
	for i := 0; i < 2; i++ {
		if dec.GoalStd[i] != 0 || dec.ActiveProb[i] != 1.0 {
			t.Fatalf("goal[%d] expected std=0 active=1, got std=%g active=%g", i, dec.GoalStd[i], dec.ActiveProb[i])
		}
	}
}
