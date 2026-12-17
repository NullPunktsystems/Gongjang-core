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

func TestIntentQ8CompressionAndDrift(t *testing.T) {
	rng := rand.New(rand.NewSource(777))
	const (
		numMembers = 5
		buckets    = 4096
		embedDim   = 64
		hiddenDim  = 128
		goalDim    = 6
	)
	intentIDs := []string{"app_a:intent_encoder", "app_b:intent_encoder"}
	makeLN := func(d int) LayerNormParams {
		g := make([]float64, d)
		for i := range g {
			g[i] = 1.0
		}
		return LayerNormParams{Gamma: g, Beta: make([]float64, d)}
	}

	specs := make(map[string]AeroIntentSpec, len(intentIDs))
	for _, id := range intentIDs {
		specs[id] = AeroIntentSpec{
			ID:            id,
			PolicyID:      id + ":policy",
			GoalNames:     []string{"g0", "g1", "g2", "g3", "g4", "g5"},
			GoalDefaults:  []float64{1, 2, 3, 4, 5, 6},
			GoalMin:       []float64{-100, -100, -100, -100, -100, -100},
			GoalMax:       []float64{100, 100, 100, 100, 100, 100},
			YMean:         []float64{1, 2, 3, 4, 5, 6},
			YStd:          []float64{1, 1, 1, 1, 1, 1},
			CalibScale:    1.0,
			VocabBuckets:  buckets,
			EmbedDim:      embedDim,
			HiddenDim:     hiddenDim,
			MinCharN:      3,
			MaxCharN:      5,
			MaxWordN:      2,
			OODThreshold:  0.5,
			IDDisagreeRef: 0.05,
		}
	}

	membersQ8 := make([]AeroMember, numMembers)
	membersFP64 := make([]AeroMember, numMembers)
	for mi := 0; mi < numMembers; mi++ {
		iQ8 := make(map[string]AeroIntentAdapter, len(intentIDs))
		iFP64 := make(map[string]AeroIntentAdapter, len(intentIDs))
		for _, id := range intentIDs {
			round5 := func(d DenseParams) DenseParams {
				for i, v := range d.W {
					d.W[i] = math.Round(v*1e4) / 1e4
				}
				for i, v := range d.B {
					d.B[i] = math.Round(v*1e4) / 1e4
				}
				return d
			}
			base := AeroIntentAdapter{
				EmbedLN:  makeLN(embedDim),
				FC1:      round5(initDense(embedDim, hiddenDim, rng, 0.15)),
				BlockLN:  makeLN(hiddenDim),
				BlockFC1: round5(initDense(hiddenDim, hiddenDim, rng, 0.1)),
				BlockFC2: round5(initDense(hiddenDim, hiddenDim, rng, 0.1)),
				FinalLN:  makeLN(hiddenDim),
				GoalHead: round5(initDense(hiddenDim, 2*goalDim, rng, 0.15)),
				MaskHead: round5(initDense(hiddenDim, goalDim+1, rng, 0.1)),
			}
			base.MaskHead.B[goalDim] = 3.0

			// Realistic trained subword hash table: ~20% active vocabulary buckets, rest zeroed by sparse grads/L2.
			wFP64 := make([]float64, buckets*embedDim)
			q8b := make([]byte, buckets*embedDim)
			scales := make([]float64, buckets)
			for b := 0; b < buckets; b++ {
				off := b * embedDim
				if b%5 != 0 {
					continue
				}
				maxAbs := 0.0
				for j := 0; j < embedDim; j++ {
					v := rng.NormFloat64() * 0.08
					wFP64[off+j] = v
					if av := math.Abs(v); av > maxAbs {
						maxAbs = av
					}
				}
				sc := math.Round((maxAbs/127.0)*1e6) / 1e6
				if sc < 1e-6 {
					sc = 1e-6
				}
				scales[b] = sc
				for j := 0; j < embedDim; j++ {
					q := int(math.Round(wFP64[off+j] / sc))
					if q > 127 {
						q = 127
					} else if q < -127 {
						q = -127
					}
					q8b[off+j] = byte(int8(q))
				}
			}

			adQ8 := base
			adQ8.EmbedQ8B = q8b
			adQ8.EmbedScale = scales
			iQ8[id] = adQ8

			adFP64 := base
			adFP64.EmbedW = wFP64
			iFP64[id] = adFP64
		}
		membersQ8[mi] = AeroMember{FinalLN: makeLN(16), Intents: iQ8}
		membersFP64[mi] = AeroMember{FinalLN: makeLN(16), Intents: iFP64}
	}

	ckQ8 := AeroCheckpoint{
		Name: "Aero-Q8-Footprint", Version: "0.2-b", Architecture: "aero_film_resnet_ensemble_v1",
		HiddenDim: 16, NumBlocks: 0, Activation: "silu", LayerNormEps: 1e-5,
		Intents: specs, Members: membersQ8,
	}
	ckFP64 := ckQ8
	ckFP64.Members = membersFP64

	rawQ8, err := json.Marshal(ckQ8)
	if err != nil {
		t.Fatalf("marshal Q8: %v", err)
	}
	var gzBuf bytes.Buffer
	gw, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		t.Fatalf("gzip writer: %v", err)
	}
	if _, err := gw.Write(rawQ8); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}

	gzMiB := float64(gzBuf.Len()) / (1024.0 * 1024.0)
	t.Logf("2-app M=5 V=4096 E=64 EmbedQ8B gzipped size = %.2f MiB (%d bytes)", gzMiB, gzBuf.Len())
	if gzMiB > 1.3 {
		t.Fatalf("2-app EmbedQ8B gzipped size %.2f MiB exceeds 1.3 MiB budget", gzMiB)
	}

	modelQ8, err := LoadAeroCheckpointGZ(gzBuf.Bytes())
	if err != nil {
		t.Fatalf("load Q8: %v", err)
	}
	rawFP64, _ := json.Marshal(ckFP64)
	modelFP64, err := LoadAeroCheckpoint(rawFP64)
	if err != nil {
		t.Fatalf("load FP64: %v", err)
	}

	prompts := []string{
		"Optimize efficiency at high speed while keeping temperature <= 65 C",
		"Reduce peak thermal load below 70 C without breaking margin >= 1.5x",
		"Tune impedance to 50 ohm with clearance >= 0.2 mm",
	}
	var dQ8, dFP64 AeroIntentDecision
	for _, id := range intentIDs {
		for _, p := range prompts {
			if err := modelQ8.EncodeIntentInto(id, p, &dQ8); err != nil {
				t.Fatalf("encode Q8: %v", err)
			}
			if err := modelFP64.EncodeIntentInto(id, p, &dFP64); err != nil {
				t.Fatalf("encode FP64: %v", err)
			}
			dot, nA, nB := 0.0, 0.0, 0.0
			for g := range dQ8.GoalMean {
				dot += dQ8.GoalMean[g] * dFP64.GoalMean[g]
				nA += dQ8.GoalMean[g] * dQ8.GoalMean[g]
				nB += dFP64.GoalMean[g] * dFP64.GoalMean[g]
			}
			cosSim := dot / (math.Sqrt(nA)*math.Sqrt(nB) + 1e-12)
			drift := 1.0 - cosSim
			if drift > 1e-3 {
				t.Fatalf("Q8 vs FP64 goal cosine drift on %s (%q) = %.6f > 1e-3", id, p, drift)
			}
		}
	}
}
