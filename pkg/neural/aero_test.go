package neural

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"sync"
	"testing"
)

func buildSyntheticAeroCheckpoint(t *testing.T) AeroCheckpoint {
	t.Helper()
	rng := rand.New(rand.NewSource(1337))
	hDim := 32
	nBlocks := 2
	mCount := 3

	tasks := map[string]AeroTaskSpec{
		"domain_a:task1": {
			ID:               "domain_a:task1",
			App:              "domain_a",
			Suite:            "surrogates",
			InputNames:       []string{"x0", "x1", "x2", "x3"},
			OutputNames:      []string{"y0", "y1", "y2"},
			XMean:            []float64{0.5, -1.0, 2.0, 0.1},
			XStd:             []float64{1.2, 0.8, 1.5, 0.4},
			YMean:            []float64{10.0, 0.5, -2.0},
			YStd:             []float64{3.0, 0.25, 1.1},
			InputAsinhScale:  []float64{0, 0.5, 0, 0.1},
			OutputAsinhScale: []float64{0, 0.05, 0},
			CalibScale:       0.92,
		},
		"domain_b:task2": {
			ID:           "domain_b:task2",
			App:          "domain_b",
			Suite:        "copilots",
			InputNames:   []string{"a0", "a1", "a2"},
			OutputNames:  []string{"b0", "b1"},
			XMean:        []float64{0.0, 1.0, 2.0},
			XStd:         []float64{1.0, 2.0, 0.5},
			YMean:        []float64{5.0, -3.0},
			YStd:         []float64{1.5, 2.0},
			CalibScale:   1.0,
			ActiveBlocks: 1,
		},
	}

	randVec := func(n int, scale float64) []float64 {
		v := make([]float64, n)
		for i := range v {
			v[i] = rng.NormFloat64() * scale
		}
		return v
	}

	members := make([]AeroMember, mCount)
	for mi := 0; mi < mCount; mi++ {
		blocks := make([]ResNetBlock, nBlocks)
		for bi := 0; bi < nBlocks; bi++ {
			gamma := make([]float64, hDim)
			for j := range gamma {
				gamma[j] = 1.0 + rng.NormFloat64()*0.05
			}
			blocks[bi] = ResNetBlock{
				LN:  LayerNormParams{Gamma: gamma, Beta: randVec(hDim, 0.05)},
				FC1: initDense(hDim, hDim, rng, 0.5),
				FC2: initDense(hDim, hDim, rng, 0.2),
			}
		}
		fGamma := make([]float64, hDim)
		for j := range fGamma {
			fGamma[j] = 1.0 + rng.NormFloat64()*0.05
		}
		adapters := make(map[string]AeroTaskAdapter, len(tasks))
		for id, spec := range tasks {
			films := make([]AeroFiLM, nBlocks)
			for bi := 0; bi < nBlocks; bi++ {
				films[bi] = AeroFiLM{
					Gamma: randVec(hDim, 0.1),
					Beta:  randVec(hDim, 0.1),
				}
			}
			blockAdapters := make([]AeroBlockAdapter, nBlocks)
			for bi := 0; bi < nBlocks; bi++ {
				blockAdapters[bi] = AeroBlockAdapter{
					Down: initDense(hDim, 8, rng, 0.4),
					Up:   initDense(8, hDim, rng, 0.2),
				}
			}
			adapters[id] = AeroTaskAdapter{
				InputProj:     initDense(len(spec.InputNames), hDim, rng, 0.5),
				TaskBias:      randVec(hDim, 0.1),
				BlockFiLM:     films,
				BlockAdapters: blockAdapters,
				Head:          initDense(hDim, 2*len(spec.OutputNames), rng, 0.3),
				Skip:          initDense(len(spec.InputNames), len(spec.OutputNames), rng, 0.2),
			}
		}
		members[mi] = AeroMember{
			Blocks:  blocks,
			FinalLN: LayerNormParams{Gamma: fGamma, Beta: randVec(hDim, 0.05)},
			Tasks:   adapters,
		}
	}

	return AeroCheckpoint{
		Name:         "Aero-0.1-Test",
		Version:      "0.1.0",
		Architecture: "aero_film_resnet_ensemble_v1",
		HiddenDim:    hDim,
		NumBlocks:    nBlocks,
		Activation:   "silu",
		LayerNormEps: 1e-5,
		Tasks:        tasks,
		Members:      members,
	}
}

func TestAeroRoundTripAndZeroAllocPredictInto(t *testing.T) {
	ck := buildSyntheticAeroCheckpoint(t)
	raw, err := json.Marshal(ck)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}

	model, err := LoadAeroCheckpointGZ(gzBuf.Bytes())
	if err != nil {
		t.Fatalf("LoadAeroCheckpointGZ: %v", err)
	}
	if got := len(model.TaskIDs()); got != 2 {
		t.Fatalf("TaskIDs len = %d, want 2", got)
	}
	if model.ParamCount() <= 0 {
		t.Fatalf("ParamCount = %d, want > 0", model.ParamCount())
	}

	x := []float64{0.4, -0.3, 1.8, 0.2}
	var pred ResNetPrediction
	if err := model.PredictInto("domain_a:task1", x, &pred); err != nil {
		t.Fatalf("PredictInto: %v", err)
	}
	if len(pred.Mean) != 3 {
		t.Fatalf("Mean len = %d, want 3", len(pred.Mean))
	}
	for i := range pred.Mean {
		if math.IsNaN(pred.Mean[i]) || math.IsInf(pred.Mean[i], 0) || pred.TotalStd[i] <= 0 {
			t.Fatalf("invalid pred[%d]: mean=%v std=%v", i, pred.Mean[i], pred.TotalStd[i])
		}
	}

	// Verify 0 heap allocations in PredictInto steady state
	allocs := testing.AllocsPerRun(50, func() {
		_ = model.PredictInto("domain_a:task1", x, &pred)
	})
	if allocs > 0 {
		t.Fatalf("PredictInto allocated %.1f allocs/run, want 0", allocs)
	}

	// Unknown task fails closed cleanly
	if _, err := model.Predict("missing:task", x); err == nil {
		t.Fatal("expected error for unknown task")
	}

	// Extreme adversarial inputs stay 100% finite
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1e9, -1e9, 0} {
		p, err := model.Predict("domain_a:task1", []float64{v, v, v, v})
		if err != nil {
			t.Fatalf("Predict extreme %v: %v", v, err)
		}
		for d := range p.Mean {
			if math.IsNaN(p.Mean[d]) || math.IsInf(p.Mean[d], 0) || math.IsNaN(p.TotalStd[d]) || math.IsInf(p.TotalStd[d], 0) {
				t.Fatalf("non-finite output on extreme input %v: %+v", v, p)
			}
		}
	}
}

func TestAeroScalarGradMatchesFiniteDifferences(t *testing.T) {
	ck := buildSyntheticAeroCheckpoint(t)
	raw, _ := json.Marshal(ck)
	model, err := LoadAeroCheckpoint(raw)
	if err != nil {
		t.Fatalf("LoadAeroCheckpoint: %v", err)
	}

	for _, taskID := range []string{"domain_a:task1", "domain_b:task2"} {
		spec, _ := model.TaskSpec(taskID)
		x := make([]float64, len(spec.InputNames))
		for i := range x {
			x[i] = spec.XMean[i] + 0.25*spec.XStd[i]*float64(i+1)
		}
		w := make([]float64, len(spec.OutputNames))
		for d := range w {
			w[d] = 0.3*float64(d+1) - 0.2
		}

		pred, grad, err := model.ScalarGrad(taskID, x, w)
		if err != nil {
			t.Fatalf("ScalarGrad(%s): %v", taskID, err)
		}
		pRef, _ := model.Predict(taskID, x)
		for d := range pred.Mean {
			if math.Abs(pred.Mean[d]-pRef.Mean[d]) > 1e-12 {
				t.Fatalf("ScalarGrad mean mismatch on %s[%d]: %v vs %v", taskID, d, pred.Mean[d], pRef.Mean[d])
			}
		}

		const eps = 1e-6
		xWork := make([]float64, len(x))
		copy(xWork, x)
		for i := range x {
			orig := xWork[i]
			xWork[i] = orig + eps
			pPlus, _ := model.Predict(taskID, xWork)
			xWork[i] = orig - eps
			pMinus, _ := model.Predict(taskID, xWork)
			xWork[i] = orig

			lPlus, lMinus := 0.0, 0.0
			for d := range w {
				lPlus += w[d] * pPlus.Mean[d]
				lMinus += w[d] * pMinus.Mean[d]
			}
			fd := (lPlus - lMinus) / (2 * eps)
			if diff := math.Abs(grad[i] - fd); diff > 1e-6*(1.0+math.Abs(fd)) {
				t.Fatalf("grad mismatch %s[%d]: analytic=%.10f fd=%.10f diff=%.3e", taskID, i, grad[i], fd, diff)
			}
		}
	}
}

func TestAeroConcurrentPredictRaceSafe(t *testing.T) {
	ck := buildSyntheticAeroCheckpoint(t)
	raw, _ := json.Marshal(ck)
	model, err := LoadAeroCheckpoint(raw)
	if err != nil {
		t.Fatalf("LoadAeroCheckpoint: %v", err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var pred ResNetPrediction
			for i := 0; i < 40; i++ {
				if id%2 == 0 {
					_ = model.PredictInto("domain_a:task1", []float64{0.1, 0.2, 0.3, 0.4}, &pred)
				} else {
					_ = model.PredictInto("domain_b:task2", []float64{0.5, 1.0, 1.5}, &pred)
				}
			}
		}(g)
	}
	wg.Wait()
}

func buildBenchAeroModel(b *testing.B, hDim, activeBlocks, loraRank, mCount int) *AeroModel {
	b.Helper()
	rng := rand.New(rand.NewSource(42))
	inDim, outDim := 12, 8
	inNames := make([]string, inDim)
	xMean := make([]float64, inDim)
	xStd := make([]float64, inDim)
	for i := range inNames {
		inNames[i] = "x"
		xStd[i] = 1.0
	}
	outNames := make([]string, outDim)
	yMean := make([]float64, outDim)
	yStd := make([]float64, outDim)
	for i := range outNames {
		outNames[i] = "y"
		yStd[i] = 1.0
	}
	randVec := func(n int, scale float64) []float64 {
		v := make([]float64, n)
		for i := range v {
			v[i] = rng.NormFloat64() * scale
		}
		return v
	}
	members := make([]AeroMember, mCount)
	for mi := 0; mi < mCount; mi++ {
		blocks := make([]ResNetBlock, activeBlocks)
		films := make([]AeroFiLM, activeBlocks)
		var adapters []AeroBlockAdapter
		if loraRank > 0 {
			adapters = make([]AeroBlockAdapter, activeBlocks)
		}
		for bi := 0; bi < activeBlocks; bi++ {
			gamma := make([]float64, hDim)
			for j := range gamma {
				gamma[j] = 1.0
			}
			blocks[bi] = ResNetBlock{
				LN:  LayerNormParams{Gamma: gamma, Beta: randVec(hDim, 0.05)},
				FC1: initDense(hDim, hDim, rng, 0.2),
				FC2: initDense(hDim, hDim, rng, 0.2),
			}
			films[bi] = AeroFiLM{Gamma: randVec(hDim, 0.1), Beta: randVec(hDim, 0.1)}
			if loraRank > 0 {
				adapters[bi] = AeroBlockAdapter{
					Down: initDense(hDim, loraRank, rng, 0.2),
					Up:   initDense(loraRank, hDim, rng, 0.2),
				}
			}
		}
		fGamma := make([]float64, hDim)
		for j := range fGamma {
			fGamma[j] = 1.0
		}
		members[mi] = AeroMember{
			Blocks:  blocks,
			FinalLN: LayerNormParams{Gamma: fGamma, Beta: randVec(hDim, 0.05)},
			Tasks: map[string]AeroTaskAdapter{
				"bench:task": {
					InputProj:     initDense(inDim, hDim, rng, 0.2),
					TaskBias:      randVec(hDim, 0.1),
					BlockFiLM:     films,
					BlockAdapters: adapters,
					Head:          initDense(hDim, 2*outDim, rng, 0.2),
					Skip:          initDense(inDim, outDim, rng, 0.1),
				},
			},
		}
	}
	ck := AeroCheckpoint{
		Name:         "Aero-Bench",
		Version:      "0.2-b",
		Architecture: "aero_film_resnet_ensemble_v1",
		HiddenDim:    hDim,
		NumBlocks:    activeBlocks,
		Activation:   "silu",
		LayerNormEps: 1e-5,
		Tasks: map[string]AeroTaskSpec{
			"bench:task": {
				ID:           "bench:task",
				InputNames:   inNames,
				OutputNames:  outNames,
				XMean:        xMean,
				XStd:         xStd,
				YMean:        yMean,
				YStd:         yStd,
				ActiveBlocks: activeBlocks,
				CalibScale:   1.0,
			},
		},
		Members: members,
	}
	raw, err := json.Marshal(ck)
	if err != nil {
		b.Fatalf("marshal: %v", err)
	}
	m, err := LoadAeroCheckpoint(raw)
	if err != nil {
		b.Fatalf("load: %v", err)
	}
	return m
}

func BenchmarkAeroPredictH128B2R16E5(b *testing.B) {
	m := buildBenchAeroModel(b, 128, 2, 16, 5)
	x := []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1.0, 1.1, 1.2}
	var pred ResNetPrediction
	_ = m.PredictInto("bench:task", x, &pred)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.PredictInto("bench:task", x, &pred)
	}
}

func BenchmarkAeroPredictH128B3R32E5(b *testing.B) {
	m := buildBenchAeroModel(b, 128, 3, 32, 5)
	x := []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1.0, 1.1, 1.2}
	var pred ResNetPrediction
	_ = m.PredictInto("bench:task", x, &pred)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.PredictInto("bench:task", x, &pred)
	}
}

func TestAeroSIMDKernelsParity(t *testing.T) {
	rng := rand.New(rand.NewSource(99))
	// Test siluAVX2 parity vs scalar SiLU across full range including saturation & odd lengths
	for _, n := range []int{1, 3, 4, 7, 16, 128, 131} {
		a := make([]float64, n)
		b := make([]float64, n)
		for i := 0; i < n; i++ {
			v := (rng.Float64() - 0.5) * 80.0
			if i == 0 {
				v = -35.0
			} else if i == 1 && n > 1 {
				v = 35.0
			}
			a[i] = v
			b[i] = v
		}
		applyAeroActInPlace(a, "silu")
		applySiLUScalarInPlace(b)
		for i := 0; i < n; i++ {
			if diff := math.Abs(a[i] - b[i]); diff > 1e-12*(1.0+math.Abs(b[i])) {
				t.Fatalf("silu parity mismatch n=%d idx=%d: fast=%.15g scalar=%.15g diff=%.3e", n, i, a[i], b[i], diff)
			}
		}
	}

	// Test linearF32WInto and linearF32WAddInto parity vs generic across odd/aligned dims
	for _, dims := range [][2]int{{1, 1}, {3, 5}, {4, 4}, {7, 9}, {12, 128}, {16, 128}, {128, 128}, {131, 67}} {
		inD, outD := dims[0], dims[1]
		dp := initDense(inD, outD, rng, 0.3)
		f32 := makeDenseF32W(&dp)
		in := make([]float64, inD)
		for i := range in {
			in[i] = rng.NormFloat64()
		}
		got := make([]float64, outD)
		want := make([]float64, outD)
		linearF32WInto(&f32, in, got)
		for o := 0; o < outD; o++ {
			sum := f32.B[o]
			for i := 0; i < inD; i++ {
				sum += float64(f32.W[o*inD+i]) * in[i]
			}
			want[o] = sum
			if diff := math.Abs(got[o] - want[o]); diff > 1e-12*(1.0+math.Abs(want[o])) {
				t.Fatalf("linearF32WInto(%d,%d)[%d]: got=%.15g want=%.15g diff=%.3e", inD, outD, o, got[o], want[o], diff)
			}
		}

		// Test fused AddInto
		gotAdd := make([]float64, outD)
		wantAdd := make([]float64, outD)
		for o := 0; o < outD; o++ {
			base := rng.NormFloat64()
			gotAdd[o] = base
			wantAdd[o] = base + want[o]
		}
		linearF32WAddInto(&f32, in, gotAdd)
		for o := 0; o < outD; o++ {
			if diff := math.Abs(gotAdd[o] - wantAdd[o]); diff > 1e-12*(1.0+math.Abs(wantAdd[o])) {
				t.Fatalf("linearF32WAddInto(%d,%d)[%d]: got=%.15g want=%.15g diff=%.3e", inD, outD, o, gotAdd[o], wantAdd[o], diff)
			}
		}
	}

	// Test layerNormFastInto (AVX2) parity vs scalar layerNormInto
	for _, n := range []int{1, 4, 7, 8, 15, 16, 64, 67, 128, 131} {
		in := make([]float64, n)
		gamma := make([]float64, n)
		beta := make([]float64, n)
		for i := 0; i < n; i++ {
			in[i] = rng.NormFloat64() * 3.0
			gamma[i] = 1.0 + rng.NormFloat64()*0.2
			beta[i] = rng.NormFloat64() * 0.2
		}
		ln := LayerNormParams{Gamma: gamma, Beta: beta}
		got := make([]float64, n)
		want := make([]float64, n)
		layerNormFastInto(&ln, in, got, 1e-5)
		layerNormInto(&ln, in, want, 1e-5)
		for i := 0; i < n; i++ {
			if diff := math.Abs(got[i] - want[i]); diff > 1e-12*(1.0+math.Abs(want[i])) {
				t.Fatalf("layerNormFastInto(%d)[%d]: got=%.15g want=%.15g diff=%.3e", n, i, got[i], want[i], diff)
			}
		}
	}

	// Test embedBagInto (AVX2) parity vs scalar accumulation
	for _, eDim := range []int{1, 3, 4, 7, 32, 37, 64, 67, 96} {
		buckets := 128
		table := make([]float32, buckets*eDim)
		for i := range table {
			table[i] = float32(rng.NormFloat64() * 0.2)
		}
		nFeat := 55
		idx := make([]int32, nFeat)
		sign := make([]float32, nFeat)
		for k := 0; k < nFeat; k++ {
			idx[k] = int32(rng.Intn(buckets))
			if rng.Intn(2) == 0 {
				sign[k] = 1.0
			} else {
				sign[k] = -1.0
			}
		}
		got := make([]float64, eDim)
		want := make([]float64, eDim)
		embedBagInto(table, idx, sign, got, nFeat, eDim)
		for k := 0; k < nFeat; k++ {
			base := int(idx[k]) * eDim
			s := float64(sign[k])
			for j := 0; j < eDim; j++ {
				want[j] += s * float64(table[base+j])
			}
		}
		for j := 0; j < eDim; j++ {
			if diff := math.Abs(got[j] - want[j]); diff > 1e-12*(1.0+math.Abs(want[j])) {
				t.Fatalf("embedBagInto(%d)[%d]: got=%.15g want=%.15g diff=%.3e", eDim, j, got[j], want[j], diff)
			}
		}
	}
}

func BenchmarkAeroRealCheckpoint(b *testing.B) {
	ckptPath := os.Getenv("AERO_BENCH_CKPT")
	if ckptPath == "" {
		b.Skip("set AERO_BENCH_CKPT=/path/to/aero_v0.2-a.json.gz to benchmark real checkpoint")
	}
	raw, err := os.ReadFile(ckptPath)
	if err != nil {
		b.Fatalf("read checkpoint: %v", err)
	}
	m, err := LoadAeroCheckpointGZ(raw)
	if err != nil {
		b.Fatalf("load checkpoint: %v", err)
	}
	for _, tid := range m.TaskIDs() {
		spec, _ := m.TaskSpec(tid)
		x := make([]float64, len(spec.InputNames))
		copy(x, spec.XMean)
		b.Run("task/"+tid, func(b *testing.B) {
			var pred ResNetPrediction
			_ = m.PredictInto(tid, x, &pred)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = m.PredictInto(tid, x, &pred)
			}
		})
	}
	for _, pid := range m.PolicyIDs() {
		spec, _ := m.PolicySpec(pid)
		st := make([]float64, len(spec.StateNames))
		gl := make([]float64, len(spec.GoalNames))
		b.Run("policy/"+pid, func(b *testing.B) {
			var dec AeroToolDecision
			_ = m.SelectToolInto(pid, st, gl, nil, &dec)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = m.SelectToolInto(pid, st, gl, nil, &dec)
			}
		})
	}
}
