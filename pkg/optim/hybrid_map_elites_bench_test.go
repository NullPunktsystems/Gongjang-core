package optim

import (
	"context"
	"math"
	"testing"
)

func syntheticHeavyEval(_ context.Context, genome []float64, id string, gen int) (Candidate[struct{}], float64, float64, error) {
	// Deterministic synthetic physics-like compute workload (~15-30 us/eval).
	acc := 0.0
	for k := 0; k < 200; k++ {
		f := float64(k+1) * 0.01
		for _, g := range genome {
			acc += math.Sin(g*f) * math.Cos(g*0.5*f)
		}
	}
	score := -((genome[0]-0.3)*(genome[0]-0.3) + (genome[1]+0.2)*(genome[1]+0.2)) + 1e-4*acc
	bx := genome[0]
	by := genome[1]
	return Candidate[struct{}]{
		ID:          id,
		Generation:  gen,
		Genome:      append([]float64(nil), genome...),
		Objectives:  []float64{score, -math.Abs(genome[2])},
		ScalarScore: score,
	}, bx, by, nil
}

func TestRunHybridMAPElites_SerialVsParallelBitIdentical(t *testing.T) {
	t.Parallel()

	lo := []float64{-1, -1, -1, -1}
	hi := []float64{1, 1, 1, 1}
	base := []float64{0, 0, 0, 0}

	cfg1 := HybridMAPElitesConfig{
		MAPElitesConfig: MAPElitesConfig{
			GridRows:       6,
			GridCols:       6,
			AutoBounds:     true,
			InitialSamples: 12,
			Iterations:     4,
			Seed:           12345,
			Workers:        1,
		},
		ExactVerifyPerIter: 6,
	}
	cfgP := cfg1
	cfgP.Workers = 4

	res1, err := RunHybridMAPElites[struct{}](context.Background(), lo, hi, base, cfg1, syntheticHeavyEval, nil, nil)
	if err != nil {
		t.Fatalf("serial RunHybridMAPElites: %v", err)
	}
	resP, err := RunHybridMAPElites[struct{}](context.Background(), lo, hi, base, cfgP, syntheticHeavyEval, nil, nil)
	if err != nil {
		t.Fatalf("parallel RunHybridMAPElites: %v", err)
	}

	if res1.ExactEvals != resP.ExactEvals {
		t.Fatalf("ExactEvals mismatch: serial=%d parallel=%d", res1.ExactEvals, resP.ExactEvals)
	}
	if res1.Best.ID != resP.Best.ID || res1.Best.ScalarScore != resP.Best.ScalarScore {
		t.Fatalf("Best mismatch: serial=%+v parallel=%+v", res1.Best, resP.Best)
	}
	e1, eP := res1.Archive.Elites(), resP.Archive.Elites()
	if len(e1) != len(eP) {
		t.Fatalf("archive elites count mismatch: serial=%d parallel=%d", len(e1), len(eP))
	}
	for i := range e1 {
		if e1[i].ID != eP[i].ID || e1[i].ScalarScore != eP[i].ScalarScore {
			t.Fatalf("elite[%d] mismatch: serial=%+v parallel=%+v", i, e1[i], eP[i])
		}
	}
}

func benchmarkHybridMAPElites(b *testing.B, workers int) {
	lo := []float64{-1, -1, -1, -1}
	hi := []float64{1, 1, 1, 1}
	base := []float64{0, 0, 0, 0}
	cfg := HybridMAPElitesConfig{
		MAPElitesConfig: MAPElitesConfig{
			GridRows:       6,
			GridCols:       6,
			AutoBounds:     true,
			InitialSamples: 16,
			Iterations:     4,
			Seed:           42,
			Workers:        workers,
		},
		ExactVerifyPerIter: 8,
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := RunHybridMAPElites[struct{}](context.Background(), lo, hi, base, cfg, syntheticHeavyEval, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRunHybridMAPElites_1Core(b *testing.B) {
	benchmarkHybridMAPElites(b, 1)
}

func BenchmarkRunHybridMAPElites_AllCores(b *testing.B) {
	benchmarkHybridMAPElites(b, 0)
}
