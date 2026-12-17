package neural

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
)

func buildSyntheticPolicyCheckpoint(numMembers, hDim, nBlocks int) AeroCheckpoint {
	inDim := 5 // 3 state + 2 goal
	numTools := 3

	makeDense := func(inD, outD int, biasVal, weightScale float64) DenseParams {
		w := make([]float64, inD*outD)
		b := make([]float64, outD)
		for o := 0; o < outD; o++ {
			b[o] = biasVal + 0.05*float64(o)
			for i := 0; i < inD; i++ {
				w[o*inD+i] = weightScale * math.Sin(float64(o*7+i*3+1))
			}
		}
		return DenseParams{InDim: inD, OutDim: outD, W: w, B: b}
	}

	makeLN := func(d int) LayerNormParams {
		g := make([]float64, d)
		b := make([]float64, d)
		for i := range g {
			g[i] = 1.0
		}
		return LayerNormParams{Gamma: g, Beta: b}
	}

	policySpec := AeroPolicySpec{
		ID:         "test:tool_policy",
		App:        "test",
		StateNames: []string{"s0", "s1", "s2"},
		GoalNames:  []string{"g0", "g1"},
		XMean:      []float64{0, 0, 0, 0, 0},
		XStd:       []float64{1, 1, 1, 1, 1},
		Tools: []AeroPolicyToolSpec{
			{
				ToolName: "sys.inspect",
				ReadOnly: true,
			},
			{
				ToolName:      "sys.tune",
				ReadOnly:      false,
				ArgNames:      []string{"gain", "steps"},
				ArgMin:        []float64{0.1, 1},
				ArgMax:        []float64{10.0, 20},
				ArgIsInt:      []bool{false, true},
				YMean:         []float64{2.0, 5.0},
				YStd:          []float64{1.0, 2.0},
				CalibScale:    1.1,
			},
			{
				ToolName: "abstain",
				ReadOnly: true,
			},
		},
		AbstainIndex:  2,
		ActiveBlocks:  nBlocks,
		RouterTemp:    1.0,
		IDDisagreeRef: 0.05,
	}

	members := make([]AeroMember, numMembers)
	for mi := 0; mi < numMembers; mi++ {
		blocks := make([]ResNetBlock, nBlocks)
		films := make([]AeroFiLM, nBlocks)
		for bi := 0; bi < nBlocks; bi++ {
			blocks[bi] = ResNetBlock{
				LN:  makeLN(hDim),
				FC1: makeDense(hDim, hDim, 0.0, 0.05),
				FC2: makeDense(hDim, hDim, 0.0, 0.05),
			}
			films[bi] = AeroFiLM{
				Gamma: make([]float64, hDim),
				Beta:  make([]float64, hDim),
			}
		}

		// Router strongly favors tool 1 ("sys.tune") unless masked out; then tool 0 ("sys.inspect").
		routerHead := makeDense(hDim, numTools, 0.0, 0.02*(1.0+float64(mi)))
		routerHead.B = []float64{1.5, 4.0, -1.0}
		routerSkip := makeDense(inDim, numTools, 0.0, 0.05)

		argHead1 := AeroToolArgHead{
			FilmGamma: make([]float64, hDim),
			FilmBeta:  make([]float64, hDim),
			Head:      makeDense(hDim, 4, 0.1, 0.05*(1.0+0.2*float64(mi))),
			Skip:      makeDense(inDim, 2, 0.0, 0.1),
		}

		members[mi] = AeroMember{
			Blocks:  blocks,
			FinalLN: makeLN(hDim),
			Policies: map[string]AeroPolicyAdapter{
				"test:tool_policy": {
					InputProj:  makeDense(inDim, hDim, 0.0, 0.1),
					PolicyBias: make([]float64, hDim),
					BlockFiLM:  films,
					RouterHead: routerHead,
					RouterSkip: routerSkip,
					ArgHeads:   []AeroToolArgHead{{}, argHead1, {}},
				},
			},
		}
	}

	return AeroCheckpoint{
		Name:         "Aero",
		Version:      "0.2-a-test",
		Architecture: "aero_film_resnet_ensemble_v1",
		HiddenDim:    hDim,
		NumBlocks:    nBlocks,
		Activation:   "silu",
		LayerNormEps: 1e-5,
		Policies:     map[string]AeroPolicySpec{"test:tool_policy": policySpec},
		Members:      members,
	}
}

func TestAeroPolicySelectToolAndMasking(t *testing.T) {
	ck := buildSyntheticPolicyCheckpoint(3, 16, 2)
	raw, err := json.Marshal(ck)
	if err != nil {
		t.Fatalf("marshal checkpoint: %v", err)
	}
	model, err := LoadAeroCheckpoint(raw)
	if err != nil {
		t.Fatalf("LoadAeroCheckpoint: %v", err)
	}

	ids := model.PolicyIDs()
	if len(ids) != 1 || ids[0] != "test:tool_policy" {
		t.Fatalf("PolicyIDs() = %v, want [test:tool_policy]", ids)
	}
	if _, ok := model.PolicySpec("test:tool_policy"); !ok {
		t.Fatalf("PolicySpec missing test:tool_policy")
	}

	var dec AeroToolDecision
	state := []float64{0.5, -0.3, 1.2}
	goal := []float64{0.0, 1.0}

	// Unmasked: should select tool 1 ("sys.tune") with 2 clamped args.
	if err := model.SelectToolInto("test:tool_policy", state, goal, nil, &dec); err != nil {
		t.Fatalf("SelectToolInto unmasked: %v", err)
	}
	if dec.ToolIndex != 1 || dec.ToolName != "sys.tune" {
		t.Fatalf("unmasked selected %d (%q), want 1 (sys.tune)", dec.ToolIndex, dec.ToolName)
	}
	if dec.Abstained {
		t.Fatalf("expected Abstained=false")
	}
	if len(dec.Probs) != 3 || len(dec.ArgMean) != 2 || len(dec.ArgStd) != 2 {
		t.Fatalf("unexpected slice lengths: probs=%d args=%d std=%d", len(dec.Probs), len(dec.ArgMean), len(dec.ArgStd))
	}
	if dec.ArgMean[0] < 0.1 || dec.ArgMean[0] > 10.0 || dec.ArgMean[1] < 1.0 || dec.ArgMean[1] > 20.0 {
		t.Fatalf("args out of bounds: %v", dec.ArgMean)
	}

	// Masked: block tool 1 ("sys.tune"), allow only read-only tools [0, 2].
	mask := []bool{true, false, true}
	if err := model.SelectToolInto("test:tool_policy", state, goal, mask, &dec); err != nil {
		t.Fatalf("SelectToolInto masked: %v", err)
	}
	if dec.ToolIndex != 0 || dec.ToolName != "sys.inspect" {
		t.Fatalf("masked selected %d (%q), want 0 (sys.inspect)", dec.ToolIndex, dec.ToolName)
	}
	if dec.Probs[1] != 0.0 {
		t.Fatalf("masked tool prob = %g, want exact 0.0", dec.Probs[1])
	}
	if len(dec.ArgMean) != 0 || len(dec.ArgStd) != 0 {
		t.Fatalf("expected 0 args for sys.inspect, got %d/%d", len(dec.ArgMean), len(dec.ArgStd))
	}

	// Only abstain allowed.
	if err := model.SelectToolInto("test:tool_policy", state, goal, []bool{false, false, true}, &dec); err != nil {
		t.Fatalf("SelectToolInto abstain-only: %v", err)
	}
	if dec.ToolIndex != 2 || !dec.Abstained || dec.Probs[2] != 1.0 || dec.Entropy != 0.0 {
		t.Fatalf("unexpected abstain decision: %+v", dec)
	}

	// All tools masked -> ErrAeroAllToolsMasked.
	if err := model.SelectToolInto("test:tool_policy", state, goal, []bool{false, false, false}, &dec); !errors.Is(err, ErrAeroAllToolsMasked) {
		t.Fatalf("all masked err = %v, want ErrAeroAllToolsMasked", err)
	}

	// Unknown policy -> ErrAeroUnknownPolicy.
	if err := model.SelectToolInto("missing:policy", state, goal, nil, &dec); !errors.Is(err, ErrAeroUnknownPolicy) {
		t.Fatalf("unknown policy err = %v, want ErrAeroUnknownPolicy", err)
	}
}

func TestAeroPolicyFiniteSafety(t *testing.T) {
	ck := buildSyntheticPolicyCheckpoint(3, 16, 2)
	raw, err := json.Marshal(ck)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	model, err := LoadAeroCheckpoint(raw)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	hostileStates := [][]float64{
		{math.NaN(), math.Inf(1), math.Inf(-1)},
		{1e12, -1e12, 1e300},
		{-1e308, 0, math.NaN()},
	}
	var dec AeroToolDecision
	for _, st := range hostileStates {
		if err := model.SelectToolInto("test:tool_policy", st, []float64{math.NaN(), 1e12}, nil, &dec); err != nil {
			t.Fatalf("hostile input error: %v", err)
		}
		if math.IsNaN(dec.Confidence) || math.IsInf(dec.Confidence, 0) ||
			math.IsNaN(dec.Entropy) || math.IsInf(dec.Entropy, 0) ||
			math.IsNaN(dec.Disagreement) || math.IsInf(dec.Disagreement, 0) ||
			math.IsNaN(dec.OODRatio) || math.IsInf(dec.OODRatio, 0) {
			t.Fatalf("non-finite scalar in decision: %+v", dec)
		}
		for i, p := range dec.Probs {
			if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1.000001 {
				t.Fatalf("invalid prob[%d] = %v", i, p)
			}
		}
		for i, a := range dec.ArgMean {
			if math.IsNaN(a) || math.IsInf(a, 0) {
				t.Fatalf("non-finite ArgMean[%d] = %v", i, a)
			}
		}
		for i, s := range dec.ArgStd {
			if math.IsNaN(s) || math.IsInf(s, 0) || s < 0 {
				t.Fatalf("invalid ArgStd[%d] = %v", i, s)
			}
		}
	}
}

func TestAeroPolicyZeroAllocs(t *testing.T) {
	ck := buildSyntheticPolicyCheckpoint(3, 16, 2)
	raw, err := json.Marshal(ck)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	model, err := LoadAeroCheckpoint(raw)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	state := []float64{0.2, 0.5, -0.1}
	goal := []float64{0.0, 1.0}
	mask := []bool{true, true, true}
	var dec AeroToolDecision
	// Warm up pool and output slices.
	if err := model.SelectToolInto("test:tool_policy", state, goal, mask, &dec); err != nil {
		t.Fatalf("warmup: %v", err)
	}

	allocs := testing.AllocsPerRun(200, func() {
		if err := model.SelectToolInto("test:tool_policy", state, goal, mask, &dec); err != nil {
			t.Fatalf("SelectToolInto: %v", err)
		}
	})
	if allocs != 0 {
		t.Fatalf("SelectToolInto allocs/run = %v, want 0", allocs)
	}
}

func BenchmarkAeroSelectToolH128B2R40E5(b *testing.B) {
	ck := buildSyntheticPolicyCheckpoint(5, 128, 2)
	// Add LoRA rank 40 to match aero_v0.2-a tool_policy
	for mi := range ck.Members {
		ad := ck.Members[mi].Policies["test:tool_policy"]
		ad.BlockAdapters = make([]AeroBlockAdapter, 2)
		for bi := 0; bi < 2; bi++ {
			ad.BlockAdapters[bi] = AeroBlockAdapter{
				Down: DenseParams{InDim: 128, OutDim: 40, W: make([]float64, 128*40), B: make([]float64, 40)},
				Up:   DenseParams{InDim: 40, OutDim: 128, W: make([]float64, 40*128), B: make([]float64, 128)},
			}
		}
		ck.Members[mi].Policies["test:tool_policy"] = ad
	}
	raw, err := json.Marshal(ck)
	if err != nil {
		b.Fatalf("marshal: %v", err)
	}
	model, err := LoadAeroCheckpoint(raw)
	if err != nil {
		b.Fatalf("load: %v", err)
	}
	state := []float64{0.2, 0.5, -0.1}
	goal := []float64{0.0, 1.0}
	mask := []bool{true, true, true}
	var dec AeroToolDecision
	_ = model.SelectToolInto("test:tool_policy", state, goal, mask, &dec)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = model.SelectToolInto("test:tool_policy", state, goal, mask, &dec)
	}
}
