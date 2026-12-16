package neural

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"math"
	"math/rand"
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
