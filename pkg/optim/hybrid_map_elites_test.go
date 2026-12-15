package optim

import (
	"context"
	"math"
	"testing"
)

type quadraticSurrogate struct{}

func (quadraticSurrogate) Fit(x, y [][]float64, epochs int) (float64, error) {
	return 0.92, nil
}

func (quadraticSurrogate) Predict(x []float64) ([]float64, []float64) {
	dx := x[0] - 0.5
	dy := x[1] - 0.5
	score := 1.0 - (dx*dx + dy*dy)
	return []float64{score, x[0], x[1]}, []float64{math.Abs(dx) + 0.05, 0.01, 0.01}
}

func (quadraticSurrogate) ScalarGrad(x, weights []float64) ([]float64, []float64, []float64) {
	mean, std := quadraticSurrogate{}.Predict(x)
	gx := []float64{-2 * (x[0] - 0.5), -2 * (x[1] - 0.5)}
	return mean, std, gx
}

func TestRunHybridMAPElitesWithSurrogateAndGuards(t *testing.T) {
	lo := []float64{0, 0}
	hi := []float64{1, 1}
	eval := func(_ context.Context, g []float64, id string, iter int) (Candidate[struct{}], float64, float64, error) {
		dx := g[0] - 0.5
		dy := g[1] - 0.5
		score := 1.0 - (dx*dx + dy*dy)
		return Candidate[struct{}]{
			ID:          id,
			Generation:  iter,
			Genome:      append([]float64(nil), g...),
			Objectives:  []float64{-score},
			ScalarScore: score,
		}, g[0], g[1], nil
	}

	cfg := HybridMAPElitesConfig{
		MAPElitesConfig: MAPElitesConfig{
			GridRows:       4,
			GridCols:       4,
			AutoBounds:     true,
			InitialSamples: 8,
			Iterations:     4,
			Seed:           42,
		},
		SurrogateBatchSize: 32,
		GradSteps:          4,
		ExactVerifyPerIter: 4,
	}

	res, err := RunHybridMAPElites(context.Background(), lo, hi, []float64{0.1, 0.1}, cfg, eval, quadraticSurrogate{}, nil)
	if err != nil {
		t.Fatalf("RunHybridMAPElites failed: %v", err)
	}
	if res.Archive == nil || len(res.Archive.Cells) < 4 {
		t.Fatalf("expected populated archive, got %+v", res.Archive)
	}
	if res.Best.ScalarScore < 0.95 {
		t.Fatalf("expected gradient-guided optimum near 1.0, got %g", res.Best.ScalarScore)
	}
	if res.SurrogateEvals == 0 || res.GradRefinements == 0 {
		t.Fatalf("expected surrogate evals and grad refinements > 0, got %d / %d", res.SurrogateEvals, res.GradRefinements)
	}

	// Non-finite bounds must be rejected
	if _, err := RunHybridMAPElites(context.Background(), []float64{math.NaN()}, []float64{1}, nil, cfg, eval, nil, nil); err == nil {
		t.Fatalf("expected error for NaN bounds")
	}
}
