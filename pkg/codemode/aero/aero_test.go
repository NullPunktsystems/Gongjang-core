package aero_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/aero"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/plan"
	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

func buildTestAeroModel(t *testing.T) *neural.AeroModel {
	t.Helper()
	hDim := 8
	nBlocks := 1
	inDim := 4 // 2 state + 2 goal
	numTools := 3

	makeDense := func(inD, outD int, biasVal, scale float64) neural.DenseParams {
		w := make([]float64, inD*outD)
		b := make([]float64, outD)
		for o := 0; o < outD; o++ {
			b[o] = biasVal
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
		ID:          "test:surrogate",
		InputNames:  []string{"x0", "x1"},
		OutputNames: []string{"y0"},
		XMean:       []float64{0, 0},
		XStd:        []float64{1, 1},
		YMean:       []float64{0},
		YStd:        []float64{1},
	}

	policySpec := neural.AeroPolicySpec{
		ID:         "test:policy",
		StateNames: []string{"err_val", "margin"},
		GoalNames:  []string{"g_inspect", "g_fix"},
		XMean:      []float64{0, 0, 0, 0},
		XStd:       []float64{1, 1, 1, 1},
		Tools: []neural.AeroPolicyToolSpec{
			{ToolName: "env.inspect", ReadOnly: true},
			{
				ToolName:      "env.adjust",
				ReadOnly:      false,
				GateFeature:   "pro.adjust",
				ArgNames:      []string{"delta", "count", "strict", "mode"},
				ArgMin:        []float64{-2.0, 1, 0, 0},
				ArgMax:        []float64{2.0, 10, 1, 2},
				ArgIsInt:      []bool{false, true, false, false},
				ArgIsBool:     []bool{false, false, true, false},
				ArgEnumValues: [][]string{nil, nil, nil, {"low", "mid", "high"}},
				YMean:         []float64{0.5, 4.0, 0.8, 1.0},
				YStd:          []float64{0.2, 1.0, 0.1, 0.2},
			},
			{ToolName: "abstain", ReadOnly: true},
		},
		AbstainIndex:  2,
		ActiveBlocks:  1,
		RouterTemp:    1.0,
		IDDisagreeRef: 0.05,
	}

	members := make([]neural.AeroMember, 2)
	for mi := range members {
		// Task skip has strong positive slope on x0 and negative on x1 so gradient ascent moves x0 up, x1 down.
		taskSkip := neural.DenseParams{InDim: 2, OutDim: 1, W: []float64{2.0, -1.5}, B: []float64{0}}
		routerHead := makeDense(hDim, numTools, 0, 0.01)
		routerHead.B = []float64{1.0, 4.0, -2.0}

		argHead := neural.AeroToolArgHead{
			Head: makeDense(hDim, 8, 0.0, 0.02),
			Skip: makeDense(inDim, 4, 0.0, 0.05),
		}

		members[mi] = neural.AeroMember{
			Blocks: []neural.ResNetBlock{{
				LN:  makeLN(hDim),
				FC1: makeDense(hDim, hDim, 0, 0.02),
				FC2: makeDense(hDim, hDim, 0, 0.02),
			}},
			FinalLN: makeLN(hDim),
			Tasks: map[string]neural.AeroTaskAdapter{
				"test:surrogate": {
					InputProj: makeDense(2, hDim, 0, 0.05),
					TaskBias:  make([]float64, hDim),
					BlockFiLM: []neural.AeroFiLM{{Gamma: make([]float64, hDim), Beta: make([]float64, hDim)}},
					Head:      makeDense(hDim, 2, 0, 0.01),
					Skip:      taskSkip,
				},
			},
			Policies: map[string]neural.AeroPolicyAdapter{
				"test:policy": {
					InputProj:  makeDense(inDim, hDim, 0, 0.05),
					PolicyBias: make([]float64, hDim),
					BlockFiLM:  []neural.AeroFiLM{{Gamma: make([]float64, hDim), Beta: make([]float64, hDim)}},
					RouterHead: routerHead,
					ArgHeads:   []neural.AeroToolArgHead{{}, argHead, {}},
				},
			},
		}
	}

	ck := neural.AeroCheckpoint{
		Name:         "Aero",
		Version:      "0.2-a-test",
		Architecture: "aero_film_resnet_ensemble_v1",
		HiddenDim:    hDim,
		NumBlocks:    nBlocks,
		Activation:   "silu",
		LayerNormEps: 1e-5,
		Tasks:        map[string]neural.AeroTaskSpec{"test:surrogate": taskSpec},
		Policies:     map[string]neural.AeroPolicySpec{"test:policy": policySpec},
		Members:      members,
	}
	raw, err := json.Marshal(ck)
	if err != nil {
		t.Fatalf("marshal ck: %v", err)
	}
	model, err := neural.LoadAeroCheckpoint(raw)
	if err != nil {
		t.Fatalf("load ck: %v", err)
	}
	return model
}

func TestToolCodecEncodeArgs(t *testing.T) {
	spec := neural.AeroPolicyToolSpec{
		ToolName:      "env.adjust",
		ArgNames:      []string{"delta", "count", "strict", "mode"},
		ArgMin:        []float64{-2.0, 1, 0, 0},
		ArgMax:        []float64{2.0, 10, 1, 2},
		ArgIsInt:      []bool{false, true, false, false},
		ArgIsBool:     []bool{false, false, true, false},
		ArgEnumValues: [][]string{nil, nil, nil, {"low", "mid", "high"}},
	}
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"delta", "count", "strict", "mode"},
		"properties": map[string]any{
			"delta":  map[string]any{"type": "number", "minimum": -1.5, "maximum": 1.5},
			"count":  map[string]any{"type": "integer", "minimum": 2, "maximum": 8},
			"strict": map[string]any{"type": "boolean"},
			"mode":   map[string]any{"type": "string", "enum": []string{"low", "mid", "high"}},
		},
	}

	raw, err := aero.EncodeArgs(spec, schema, []float64{9.9, 0.2, 0.7, 2.4})
	if err != nil {
		t.Fatalf("EncodeArgs: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["delta"].(float64) != 1.5 {
		t.Fatalf("delta = %v, want 1.5", got["delta"])
	}
	if int(got["count"].(float64)) != 2 {
		t.Fatalf("count = %v, want 2", got["count"])
	}
	if got["strict"].(bool) != true {
		t.Fatalf("strict = %v, want true", got["strict"])
	}
	if got["mode"].(string) != "high" {
		t.Fatalf("mode = %v, want high", got["mode"])
	}

	// Non-finite arg rejected.
	if _, err := aero.EncodeArgs(spec, schema, []float64{math.NaN(), 3, 0.2, 1}); !errors.Is(err, aero.ErrInvalidArgs) {
		t.Fatalf("NaN err = %v, want ErrInvalidArgs", err)
	}
}

func TestAgentClosedLoopMaskingAndFallback(t *testing.T) {
	model := buildTestAeroModel(t)
	reg := codemode.NewRegistry()

	errVal := 1.0
	if err := reg.Register(codemode.ToolDef{
		Name:     "env.inspect",
		ReadOnly: true,
		Handler: func(_ context.Context, _ json.RawMessage) (any, error) {
			return map[string]any{"err_val": errVal}, nil
		},
	}); err != nil {
		t.Fatalf("register env.inspect: %v", err)
	}
	if err := reg.Register(codemode.ToolDef{
		Name:        "env.adjust",
		ReadOnly:    false,
		GateFeature: "pro.adjust",
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"delta", "count", "strict", "mode"},
			"properties": map[string]any{
				"delta":  map[string]any{"type": "number", "minimum": -2.0, "maximum": 2.0},
				"count":  map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
				"strict": map[string]any{"type": "boolean"},
				"mode":   map[string]any{"type": "string", "enum": []string{"low", "mid", "high"}},
			},
		},
		Handler: func(_ context.Context, raw json.RawMessage) (any, error) {
			var in map[string]any
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			errVal -= math.Abs(in["delta"].(float64))
			if errVal < 0 {
				errVal = 0
			}
			return map[string]any{"err_val": errVal}, nil
		},
	}); err != nil {
		t.Fatalf("register env.adjust: %v", err)
	}

	obs := func(_ context.Context, _ *codemode.Registry, _ codemode.CallOptions) ([]float64, error) {
		return []float64{errVal, 0.5}, nil
	}

	agent, err := aero.NewAgent(reg, model, "test:policy", obs, aero.GuardConfig{
		MinConfidence:       0.4,
		MaxOODRatio:         10.0,
		FallbackInspectTool: "env.inspect",
		MaxSteps:            4,
	})
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}

	// ReadOnly mode masks env.adjust -> selects env.inspect.
	roMask := agent.BuildAllowMask(context.Background(), codemode.CallOptions{ReadOnly: true}, nil)
	if !roMask[0] || roMask[1] || !roMask[2] {
		t.Fatalf("unexpected ReadOnly mask: %v", roMask)
	}

	// Gate denial masks env.adjust.
	gateMask := agent.BuildAllowMask(context.Background(), codemode.CallOptions{
		GateChecker: func(_ context.Context, feat string) error {
			if feat == "pro.adjust" {
				return errors.New("locked")
			}
			return nil
		},
	}, nil)
	if gateMask[1] {
		t.Fatalf("expected gated tool to be masked out: %v", gateMask)
	}

	// Closed-loop run converges errVal -> 0 within 3 steps.
	traces, err := agent.RunLoop(context.Background(), codemode.CallOptions{}, []float64{0, 1}, func(state []float64, _ *aero.StepTrace) bool {
		return state[0] <= 0.01
	})
	if err != nil {
		t.Fatalf("RunLoop: %v", err)
	}
	if len(traces) == 0 || len(traces) > 3 {
		t.Fatalf("expected convergence in 1..3 steps, got %d", len(traces))
	}
	if errVal > 0.01 {
		t.Fatalf("expected errVal <= 0.01, got %v", errVal)
	}

	// High MinConfidence triggers abstention + fallback inspect tool.
	strictAgent, err := aero.NewAgent(reg, model, "test:policy", obs, aero.GuardConfig{
		MinConfidence:       0.9999,
		FallbackInspectTool: "env.inspect",
	})
	if err != nil {
		t.Fatalf("NewAgent strict: %v", err)
	}
	tr, err := strictAgent.Step(context.Background(), codemode.CallOptions{}, []float64{0, 1}, nil)
	if err != nil {
		t.Fatalf("strict Step: %v", err)
	}
	if !tr.Abstained || tr.AbstainReason != "low_confidence" || !tr.UsedFallback || !tr.Executed {
		t.Fatalf("unexpected strict trace: %+v", tr)
	}
}

func TestOptimizeArgsWithGradAndRegisterAeroTools(t *testing.T) {
	model := buildTestAeroModel(t)
	reg := codemode.NewRegistry()

	if err := reg.Register(codemode.ToolDef{
		Name:     "sim.eval",
		ReadOnly: true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"x0": map[string]any{"type": "number", "minimum": -1.0, "maximum": 1.0},
				"x1": map[string]any{"type": "number", "minimum": -1.0, "maximum": 1.0},
			},
			"required": []string{"x0", "x1"},
		},
		Handler: func(_ context.Context, raw json.RawMessage) (any, error) {
			var m map[string]float64
			_ = json.Unmarshal(raw, &m)
			return map[string]any{"verified_score": 2.0*m["x0"] - 1.5*m["x1"]}, nil
		},
	}); err != nil {
		t.Fatalf("register sim.eval: %v", err)
	}

	res, err := aero.OptimizeArgsWithGrad(context.Background(), reg, model, aero.GradOptConfig{
		TaskID:     "test:surrogate",
		InitX:      []float64{0.0, 0.0},
		ObjWeights: []float64{1.0},
		Maximize:   true,
		Steps:      25,
		StepSize:   0.1,
		VerifyTool: "sim.eval",
		ArgNames:   []string{"x0", "x1"},
	})
	if err != nil {
		t.Fatalf("OptimizeArgsWithGrad: %v", err)
	}
	if res.FinalObj <= res.InitialObj {
		t.Fatalf("expected objective improvement: init=%v final=%v", res.InitialObj, res.FinalObj)
	}
	if res.BestX[0] < -1.0 || res.BestX[0] > 1.0 || res.BestX[1] < -1.0 || res.BestX[1] > 1.0 {
		t.Fatalf("BestX out of schema bounds: %v", res.BestX)
	}
	if !res.Verified || res.VerifyOut == nil {
		t.Fatalf("expected Verified=true with VerifyOut, got %+v", res)
	}

	// RegisterAeroTools and execute via JS-free plan.Execute.
	if err := aero.RegisterAeroTools(reg, model); err != nil {
		t.Fatalf("RegisterAeroTools: %v", err)
	}
	planRes, err := plan.Execute(context.Background(), reg, codemode.CallOptions{ReadOnly: true}, plan.Plan{
		StopOnError: true,
		Steps: []plan.Step{
			{ID: "st", Tool: "aero.status"},
			{ID: "pr", Tool: "aero.predict", Args: map[string]any{"task_id": "test:surrogate", "x": []float64{0.5, -0.5}}},
			{ID: "gr", Tool: "aero.grad", Args: map[string]any{"task_id": "test:surrogate", "x": []float64{0.5, -0.5}, "d_loss_d_out": []float64{1.0}}},
			{ID: "dc", Tool: "aero.decide", Args: map[string]any{"policy_id": "test:policy", "state": []float64{0.5, 0.2}, "goal": []float64{0, 1}, "allow_mask": []bool{true, false, true}}},
		},
	})
	if err != nil {
		t.Fatalf("plan.Execute aero.* tools: %v", err)
	}
	if planRes.CallCount != 4 {
		t.Fatalf("CallCount = %d, want 4", planRes.CallCount)
	}
}
