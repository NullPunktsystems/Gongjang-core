package neural

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

func TestResNetEnsembleCheckpointGZParityAndPretrainedLoader(t *testing.T) {
	ens := NewResNetEnsemble(ResNetConfig{
		Name:         "AirfoilSurrogate-v1",
		Version:      "1.0.0",
		InputNames:   []string{"x0", "x1", "x2"},
		OutputNames:  []string{"y0", "y1"},
		HiddenDim:    24,
		NumBlocks:    2,
		EnsembleSize: 5,
		Seed:         77,
	})

	rng := rand.New(rand.NewSource(99))
	const n = 100
	xs := make([][]float64, n)
	ys := make([][]float64, n)
	for i := 0; i < n; i++ {
		x := []float64{rng.Float64()*2 - 1, rng.Float64()*2 - 1, rng.Float64()*2 - 1}
		xs[i] = x
		ys[i] = []float64{
			2.0*x[0] - 1.2*x[1] + 0.5*x[2] + 0.3*x[0]*x[1],
			-0.8*x[0] + 1.5*x[2] + 0.25*x[1]*x[1],
		}
	}

	valR2, valMAE, cov95, err := ens.FineTune(xs, ys, 80, 0.02)
	if err != nil {
		t.Fatalf("FineTune failed: %v", err)
	}
	t.Logf("Pre-Norm ResNet-MLP Ensemble: ValR2=%.4f ValMAE=%.4f Coverage95=%.2f%%",
		valR2, valMAE, cov95*100.0)
	if valR2 < 0.85 {
		t.Fatalf("expected ValR2 >= 0.85 after fine-tuning, got %.4f", valR2)
	}

	// Verify SaveResNetCheckpointGZ / LoadResNetCheckpointGZ exact numerical parity (<1e-12)
	gzRaw, err := ens.SaveResNetCheckpointGZ()
	if err != nil {
		t.Fatalf("SaveResNetCheckpointGZ failed: %v", err)
	}
	loaded, err := LoadResNetCheckpointGZ(gzRaw)
	if err != nil {
		t.Fatalf("LoadResNetCheckpointGZ failed: %v", err)
	}

	probe := []float64{0.35, -0.42, 0.18}
	p1 := ens.Predict(probe)
	p2 := loaded.Predict(probe)
	for d := range p1.Mean {
		if math.Abs(p1.Mean[d]-p2.Mean[d]) > 1e-12 || math.Abs(p1.TotalStd[d]-p2.TotalStd[d]) > 1e-12 {
			t.Fatalf("gzip checkpoint prediction mismatch at dim %d: %+v vs %+v", d, p1, p2)
		}
	}

	t0 := time.Now()
	const nBench = 200
	for i := 0; i < nBench; i++ {
		_ = loaded.Predict(probe)
	}
	t.Logf("Pre-Norm ResNet-MLP 5-member inference: %v / candidate (under -race)", time.Since(t0)/nBench)
}

func TestResNetAndEnsembleValidationGuards(t *testing.T) {
	t.Parallel()

	ens := NewResNetEnsemble(ResNetConfig{
		InputNames:   []string{"x0", "x1"},
		OutputNames:  []string{"y0"},
		HiddenDim:    8,
		NumBlocks:    1,
		EnsembleSize: 2,
	})
	// FineTune with mismatched sample dimensions must return an error, not panic.
	if _, _, _, err := ens.FineTune([][]float64{{1.0}}, [][]float64{{2.0}}, 2, 0.01); err == nil {
		t.Fatal("expected error on input dimension mismatch in FineTune")
	}
	if _, _, _, err := ens.FineTune([][]float64{{1.0, 2.0}}, [][]float64{{}}, 2, 0.01); err == nil {
		t.Fatal("expected error on output dimension mismatch in FineTune")
	}

	// Malformed checkpoint with truncated weights must be rejected on load.
	badJSON := []byte(`{"input_names":["x0"],"output_names":["y0"],"hidden_dim":4,"x_mean":[0],"x_std":[1],"y_mean":[0],"y_std":[1],"members":[{"input_proj":{"in_dim":1,"out_dim":4,"w":[1],"b":[0,0,0,0]},"head":{"in_dim":4,"out_dim":2,"w":[1],"b":[0,0]}}]}`)
	if _, err := LoadResNetCheckpoint(badJSON); err == nil {
		t.Fatal("expected LoadResNetCheckpoint to reject truncated weights")
	}

	// Empty / nil ensembles must not panic on Predict.
	var emptyResNet ResNetEnsemble
	if pred := emptyResNet.Predict([]float64{1, 2}); len(pred.Mean) != 0 {
		t.Fatalf("expected empty prediction on uninitialized ResNetEnsemble, got %+v", pred)
	}

	// LoadJSON with null model entry must return error, not panic.
	if _, err := LoadJSON([]byte(`{"models":[null]}`)); err == nil {
		t.Fatal("expected LoadJSON to reject null model entry")
	}
}

func TestLinearIntoFastMatchesGeneric(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(12345))
	dims := [][2]int{
		{1, 1}, {3, 3}, {4, 4}, {5, 7}, {7, 5}, {8, 8},
		{12, 64}, {64, 64}, {65, 67}, {128, 128}, {131, 16}, {256, 256},
	}
	for _, d := range dims {
		inDim, outDim := d[0], d[1]
		dp := initDense(inDim, outDim, rng, 1.0)
		for i := range dp.B {
			dp.B[i] = rng.NormFloat64() * 0.5
		}
		in := make([]float64, inDim)
		for i := range in {
			in[i] = rng.NormFloat64()
		}
		got := make([]float64, outDim)
		want := make([]float64, outDim)
		linearIntoFast(&dp, in, got)
		linearIntoGeneric(&dp, in, want)
		for o := 0; o < outDim; o++ {
			if diff := math.Abs(got[o] - want[o]); diff > 1e-12 {
				t.Fatalf("dim (%d,%d) out[%d]: got %.16g want %.16g (diff=%g)", inDim, outDim, o, got[o], want[o], diff)
			}
		}
	}
}

func TestResNetPredictIntoMatchesPredict(t *testing.T) {
	t.Parallel()
	ens := NewResNetEnsemble(ResNetConfig{
		InputNames:   []string{"x0", "x1", "x2", "x3"},
		OutputNames:  []string{"y0", "y1", "y2"},
		HiddenDim:    64,
		NumBlocks:    2,
		EnsembleSize: 5,
		Seed:         7,
	})
	x := []float64{0.2, -0.5, 1.1, 0.3}
	want := ens.Predict(x)
	var dst ResNetPrediction
	ens.PredictInto(x, &dst)
	// Second call reuses existing slice capacity (zero alloc).
	ens.PredictInto(x, &dst)
	for i := range want.Mean {
		if math.Abs(dst.Mean[i]-want.Mean[i]) > 1e-12 || math.Abs(dst.TotalStd[i]-want.TotalStd[i]) > 1e-12 {
			t.Fatalf("PredictInto mismatch at %d: %+v vs %+v", i, dst, want)
		}
	}
}

