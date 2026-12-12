package mdao

import (
	"context"
	"testing"
)

var benchMDAOSink float64

// BenchmarkMDAOConverge measures deterministic Nelder-Mead convergence latency
// and allocations on a 3D sphere optimization problem.
func BenchmarkMDAOConverge(b *testing.B) {
	ctx := context.Background()
	prob := makeSphereProblem(3)
	initX := []float64{0.1, 0.9, 0.2}
	start := make([]float64, len(initX))
	cfg := NelderMeadConfig{MaxEvals: 400, Seed: 42}

	// Warm up and verify convergence before timing.
	copy(start, initX)
	warmup, err := OptimizeNelderMead(ctx, prob, start, cfg)
	if err != nil {
		b.Fatalf("warmup OptimizeNelderMead: %v", err)
	}
	if warmup.Best.RawObj[0] > 1e-3 {
		b.Fatalf("warmup did not converge: best=%g", warmup.Best.RawObj[0])
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(start, initX)
		res, err := OptimizeNelderMead(ctx, prob, start, cfg)
		if err != nil {
			b.Fatalf("OptimizeNelderMead: %v", err)
		}
		if res.Best.RawObj[0] > 1e-3 {
			b.Fatalf("did not converge: best=%g", res.Best.RawObj[0])
		}
		benchMDAOSink = res.Best.RawObj[0]
	}
}
