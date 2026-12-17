package neural

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"math"
	"math/rand"
	"sync"
	"testing"
)

func buildSyntheticIntentCheckpoint(t testing.TB, numMembers, buckets, embedDim, hiddenDim int, useQ8 bool, inDomBias float64) AeroCheckpoint {
	t.Helper()
	rng := rand.New(rand.NewSource(2026))
	goalDim := 6

	makeLN := func(d int) LayerNormParams {
		g := make([]float64, d)
		b := make([]float64, d)
		for i := range g {
			g[i] = 1.0
		}
		return LayerNormParams{Gamma: g, Beta: b}
	}

	spec := AeroIntentSpec{
		ID:            "test:intent_encoder",
		App:           "test",
		PolicyID:      "test:tool_policy",
		GoalNames:     []string{"g0", "g1", "g2", "g3", "g4", "g5"},
		GoalDefaults:  []float64{1.0, 2.0, 3.0, 4.0, 5.0, 6.0},
		GoalMin:       []float64{0.0, 0.0, 0.0, 0.0, 0.0, 0.0},
		GoalMax:       []float64{10.0, 10.0, 10.0, 10.0, 10.0, 10.0},
		YMean:         []float64{2.0, 3.0, 4.0, 5.0, 6.0, 7.0},
		YStd:          []float64{1.0, 1.0, 1.0, 1.0, 1.0, 1.0},
		CalibScale:    1.0,
		VocabBuckets:  buckets,
		EmbedDim:      embedDim,
		HiddenDim:     hiddenDim,
		MinCharN:      3,
		MaxCharN:      5,
		MaxWordN:      2,
		OODThreshold:  0.5,
		IDDisagreeRef: 0.05,
		UnitBindings: []AeroIntentUnitBinding{
			{
				GoalIndex:       0,
				GoalName:        "g0",
				Dimension:       "temperature_c",
				ContextKeywords: []string{"peak", "max"},
				MinVal:          0.0,
				MaxVal:          10.0,
				DefaultOp:       "<=",
			},
		},
	}

	members := make([]AeroMember, numMembers)
	for mi := 0; mi < numMembers; mi++ {
		ad := AeroIntentAdapter{
			EmbedLN:  makeLN(embedDim),
			FC1:      initDense(embedDim, hiddenDim, rng, 0.15),
			BlockLN:  makeLN(hiddenDim),
			BlockFC1: initDense(hiddenDim, hiddenDim, rng, 0.1),
			BlockFC2: initDense(hiddenDim, hiddenDim, rng, 0.1),
			FinalLN:  makeLN(hiddenDim),
			GoalHead: initDense(hiddenDim, 2*goalDim, rng, 0.1),
			MaskHead: initDense(hiddenDim, goalDim+1, rng, 0.1),
		}
		ad.MaskHead.B[goalDim] = inDomBias

		if useQ8 {
			q8 := make([]int8, buckets*embedDim)
			scales := make([]float64, buckets)
			for b := 0; b < buckets; b++ {
				scales[b] = 0.01 * (1.0 + 0.1*float64(b%5))
				base := b * embedDim
				for j := 0; j < embedDim; j++ {
					q8[base+j] = int8(rng.Intn(201) - 100)
				}
			}
			ad.EmbedQ8 = q8
			ad.EmbedScale = scales
		} else {
			w := make([]float64, buckets*embedDim)
			for i := range w {
				w[i] = rng.NormFloat64() * 0.1
			}
			ad.EmbedW = w
		}

		members[mi] = AeroMember{
			Blocks:  nil,
			FinalLN: makeLN(16),
			Intents: map[string]AeroIntentAdapter{
				"test:intent_encoder": ad,
			},
		}
	}

	return AeroCheckpoint{
		Name:         "Aero-Intent-Test",
		Version:      "0.2-b-test",
		Architecture: "aero_film_resnet_ensemble_v1",
		HiddenDim:    16,
		NumBlocks:    0,
		Activation:   "silu",
		LayerNormEps: 1e-5,
		Intents:      map[string]AeroIntentSpec{"test:intent_encoder": spec},
		Members:      members,
	}
}

func TestTokenizeSubwordHashDeterministicAndZeroAlloc(t *testing.T) {
	var idxA, idxB [512]int32
	var signA, signB [512]float32

	nA := TokenizeSubwordHashInto("Optimize L/D >= 18.5 under 65°C with -20 dBsm", 3, 5, 2, 4096, idxA[:], signA[:])
	nB := TokenizeSubwordHashInto("optimize l_per_d ≥ 18.5 under 65 deg c with -20 dbsm", 3, 5, 2, 4096, idxB[:], signB[:])
	if nA <= 0 || nA != nB {
		t.Fatalf("normalized token feature count mismatch: nA=%d nB=%d", nA, nB)
	}
	for i := 0; i < nA; i++ {
		if idxA[i] != idxB[i] || signA[i] != signB[i] {
			t.Fatalf("feature[%d] mismatch: (%d,%v) vs (%d,%v)", i, idxA[i], signA[i], idxB[i], signB[i])
		}
		if idxA[i] < 0 || idxA[i] >= 4096 {
			t.Fatalf("bucket out of range: %d", idxA[i])
		}
		if signA[i] != 1.0 && signA[i] != -1.0 {
			t.Fatalf("invalid sign: %v", signA[i])
		}
	}

	if nEmpty := TokenizeSubwordHashInto("   \t\n  ", 3, 5, 2, 4096, idxA[:], signA[:]); nEmpty != 0 {
		t.Fatalf("whitespace prompt returned %d features, want 0", nEmpty)
	}

	allocs := testing.AllocsPerRun(100, func() {
		_ = TokenizeSubwordHashInto("Keep temperature <= 65 C and margin >= 1.5x", 3, 5, 2, 4096, idxA[:], signA[:])
	})
	if allocs != 0 {
		t.Fatalf("TokenizeSubwordHashInto allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestAeroIntentRoundTripQ8ParityAndAbstain(t *testing.T) {
	ckQ8 := buildSyntheticIntentCheckpoint(t, 3, 256, 32, 64, true, 4.0)
	// Build exact float64-equivalent checkpoint from Q8 weights to verify dequant parity.
	ckF64 := ckQ8
	ckF64.Members = make([]AeroMember, len(ckQ8.Members))
	for mi := range ckQ8.Members {
		mCopy := ckQ8.Members[mi]
		ad := mCopy.Intents["test:intent_encoder"]
		w := make([]float64, len(ad.EmbedQ8))
		for b := 0; b < 256; b++ {
			sc := ad.EmbedScale[b]
			for j := 0; j < 32; j++ {
				w[b*32+j] = float64(ad.EmbedQ8[b*32+j]) * sc
			}
		}
		ad.EmbedW = w
		ad.EmbedQ8 = nil
		ad.EmbedScale = nil
		mCopy.Intents = map[string]AeroIntentAdapter{"test:intent_encoder": ad}
		ckF64.Members[mi] = mCopy
	}

	rawQ8, err := json.Marshal(ckQ8)
	if err != nil {
		t.Fatalf("marshal Q8: %v", err)
	}
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write(rawQ8)
	_ = gw.Close()

	modelQ8, err := LoadAeroCheckpointGZ(gzBuf.Bytes())
	if err != nil {
		t.Fatalf("LoadAeroCheckpointGZ Q8: %v", err)
	}
	rawF64, _ := json.Marshal(ckF64)
	modelF64, err := LoadAeroCheckpoint(rawF64)
	if err != nil {
		t.Fatalf("LoadAeroCheckpoint F64: %v", err)
	}

	if ids := modelQ8.IntentIDs(); len(ids) != 1 || ids[0] != "test:intent_encoder" {
		t.Fatalf("IntentIDs = %v, want [test:intent_encoder]", ids)
	}
	if _, ok := modelQ8.IntentSpec("test:intent_encoder"); !ok {
		t.Fatal("IntentSpec missing test:intent_encoder")
	}
	if modelQ8.ParamCount() <= 0 {
		t.Fatalf("ParamCount = %d, want > 0", modelQ8.ParamCount())
	}

	var decQ8, decF64 AeroIntentDecision
	prompt := "Keep peak thermal <= 65 C while improving efficiency"
	if err := modelQ8.EncodeIntentInto("test:intent_encoder", prompt, &decQ8); err != nil {
		t.Fatalf("EncodeIntentInto Q8: %v", err)
	}
	if err := modelF64.EncodeIntentInto("test:intent_encoder", prompt, &decF64); err != nil {
		t.Fatalf("EncodeIntentInto F64: %v", err)
	}
	if decQ8.Abstained {
		t.Fatalf("expected Abstained=false for high in-domain bias, got true (conf=%v)", decQ8.Confidence)
	}
	if math.Abs(decQ8.Confidence-decF64.Confidence) > 1e-12 {
		t.Fatalf("Q8 vs F64 confidence mismatch: %v vs %v", decQ8.Confidence, decF64.Confidence)
	}
	for g := range decQ8.GoalMean {
		if math.Abs(decQ8.GoalMean[g]-decF64.GoalMean[g]) > 1e-12 {
			t.Fatalf("Q8 vs F64 GoalMean[%d] mismatch: %v vs %v", g, decQ8.GoalMean[g], decF64.GoalMean[g])
		}
		if decQ8.GoalMean[g] < 0.0 || decQ8.GoalMean[g] > 10.0 {
			t.Fatalf("GoalMean[%d] out of bounds: %v", g, decQ8.GoalMean[g])
		}
		if decQ8.ActiveProb[g] < 0.0 || decQ8.ActiveProb[g] > 1.0 {
			t.Fatalf("ActiveProb[%d] out of [0,1]: %v", g, decQ8.ActiveProb[g])
		}
	}

	// Empty prompt must abstain cleanly with GoalDefaults
	if err := modelQ8.EncodeIntentInto("test:intent_encoder", "   ", &decQ8); err != nil {
		t.Fatalf("empty prompt err: %v", err)
	}
	if !decQ8.Abstained || decQ8.Confidence != 0 {
		t.Fatalf("empty prompt expected Abstained=true conf=0, got %+v", decQ8)
	}

	// OOD negative logit checkpoint must abstain
	ckOOD := buildSyntheticIntentCheckpoint(t, 3, 256, 32, 64, true, -5.0)
	rawOOD, _ := json.Marshal(ckOOD)
	modelOOD, err := LoadAeroCheckpoint(rawOOD)
	if err != nil {
		t.Fatalf("load OOD: %v", err)
	}
	if err := modelOOD.EncodeIntentInto("test:intent_encoder", "what is the weather today", &decQ8); err != nil {
		t.Fatalf("EncodeIntentInto OOD: %v", err)
	}
	if !decQ8.Abstained {
		t.Fatalf("expected Abstained=true for OOD prompt, got false (conf=%v)", decQ8.Confidence)
	}

	// Unknown intent returns ErrAeroUnknownIntent
	if err := modelQ8.EncodeIntentInto("missing:intent", prompt, &decQ8); !errors.Is(err, ErrAeroUnknownIntent) {
		t.Fatalf("unknown intent err = %v, want ErrAeroUnknownIntent", err)
	}
}

func TestAeroIntentZeroAllocsAndRaceSafe(t *testing.T) {
	ck := buildSyntheticIntentCheckpoint(t, 5, 4096, 64, 128, true, 3.0)
	raw, _ := json.Marshal(ck)
	model, err := LoadAeroCheckpoint(raw)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	prompt := "Maximize L/D at Mach 1.8 while keeping margin >= 1.5x and thermal <= 65 C"
	var dec AeroIntentDecision
	if err := model.EncodeIntentInto("test:intent_encoder", prompt, &dec); err != nil {
		t.Fatalf("warmup: %v", err)
	}

	allocs := testing.AllocsPerRun(100, func() {
		if err := model.EncodeIntentInto("test:intent_encoder", prompt, &dec); err != nil {
			t.Fatalf("EncodeIntentInto: %v", err)
		}
	})
	if allocs != 0 {
		t.Fatalf("EncodeIntentInto allocated %.1f allocs/run, want 0", allocs)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local AeroIntentDecision
			for i := 0; i < 30; i++ {
				_ = model.EncodeIntentInto("test:intent_encoder", prompt, &local)
			}
		}()
	}
	wg.Wait()
}

func BenchmarkAeroEncodeIntentV4096E64H128E5(b *testing.B) {
	ck := buildSyntheticIntentCheckpoint(b, 5, 4096, 64, 128, true, 3.0)
	raw, err := json.Marshal(ck)
	if err != nil {
		b.Fatalf("marshal: %v", err)
	}
	model, err := LoadAeroCheckpoint(raw)
	if err != nil {
		b.Fatalf("load: %v", err)
	}
	prompt := "Maximize L/D at Mach 1.8 while keeping margin >= 1.5x and thermal <= 65 C"
	var dec AeroIntentDecision
	_ = model.EncodeIntentInto("test:intent_encoder", prompt, &dec)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = model.EncodeIntentInto("test:intent_encoder", prompt, &dec)
	}
}
