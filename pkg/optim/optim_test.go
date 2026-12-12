package optim

import (
	"context"
	"math"
	"math/rand/v2"
	"testing"
)

func TestParetoSortAndEnvironmentalSelect(t *testing.T) {
	pop := []Candidate[string]{
		{ID: "a", Objectives: []float64{1, 5}, ScalarScore: 10},
		{ID: "b", Objectives: []float64{2, 2}, ScalarScore: 12},
		{ID: "c", Objectives: []float64{5, 1}, ScalarScore: 11},
		{ID: "d", Objectives: []float64{3, 4}, ScalarScore: 8},                     // dominated by b
		{ID: "e", Objectives: []float64{0, 0}, ScalarScore: 99, ConstraintViol: 2}, // infeasible
	}
	AssignNSGA2Ranks(pop)
	front := ParetoFront(pop)
	if len(front) != 3 {
		t.Fatalf("expected 3 rank-0 Pareto points, got %d", len(front))
	}
	if pop[3].Rank != 1 {
		t.Fatalf("expected candidate d to be rank 1, got %d", pop[3].Rank)
	}
	if pop[4].Rank < 2 {
		t.Fatalf("expected infeasible candidate e to be rank >= 2, got %d", pop[4].Rank)
	}

	surv := EnvironmentalSelect(pop, 3)
	if len(surv) != 3 {
		t.Fatalf("expected 3 survivors, got %d", len(surv))
	}
	rng := rand.New(rand.NewPCG(1, 2))
	win := TournamentSelect(rng, pop)
	if win < 0 || win >= len(pop) {
		t.Fatalf("invalid tournament index %d", win)
	}
}

func TestMAPElitesDeterministicAndCoverage(t *testing.T) {
	lo := []float64{-2.0, -2.0}
	hi := []float64{2.0, 2.0}
	base := []float64{0.0, 0.0}
	cfg := MAPElitesConfig{
		GridRows:       5,
		GridCols:       5,
		AxisXMin:       -2.0,
		AxisXMax:       2.0,
		AxisYMin:       -2.0,
		AxisYMax:       2.0,
		InitialSamples: 12,
		Iterations:     8,
		BatchSize:      6,
		Seed:           42,
	}
	eval := func(_ context.Context, g []float64, id string, iter int) (Candidate[int], float64, float64, error) {
		score := 10.0 - 0.5*(g[0]*g[0]+g[1]*g[1]) + math.Cos(g[0])*math.Cos(g[1])
		return Candidate[int]{
			ID:          id,
			Generation:  iter,
			Genome:      append([]float64(nil), g...),
			Objectives:  []float64{-score, math.Abs(g[0] - g[1])},
			ScalarScore: score,
			Payload:     iter,
		}, g[0], g[1], nil
	}

	a1, err := RunMAPElites(context.Background(), lo, hi, base, cfg, eval, nil)
	if err != nil {
		t.Fatalf("RunMAPElites r1: %v", err)
	}
	a2, err := RunMAPElites(context.Background(), lo, hi, base, cfg, eval, nil)
	if err != nil {
		t.Fatalf("RunMAPElites r2: %v", err)
	}
	if a1.CoveragePct < 30.0 {
		t.Fatalf("expected >=30%% archive coverage, got %.1f%%", a1.CoveragePct)
	}
	if len(a1.Cells) != len(a2.Cells) || a1.QDScore != a2.QDScore {
		t.Fatalf("non-deterministic MAP-Elites: (%d, %.12g) vs (%d, %.12g)", len(a1.Cells), a1.QDScore, len(a2.Cells), a2.QDScore)
	}
}

func TestMAPElitesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := RunMAPElites[struct{}](ctx, []float64{0}, []float64{1}, []float64{0.5}, MAPElitesConfig{Seed: 1},
		func(_ context.Context, g []float64, id string, iter int) (Candidate[struct{}], float64, float64, error) {
			return Candidate[struct{}]{ID: id, Genome: g}, g[0], g[0], nil
		}, nil)
	if err == nil {
		t.Fatal("expected context.Canceled error")
	}
}
