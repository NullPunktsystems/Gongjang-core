package montecarlo

import (
	"context"
	"math"
	"math/rand/v2"
	"sync"
	"testing"
)

func floatPtr(v float64) *float64 { return &v }

func TestMonteCarloDeterminismAcrossWorkers(t *testing.T) {
	t.Parallel()

	evalFn := func(_ context.Context, _ int, p map[string]float64) (TrialOutcome, error) {
		x := 10.0 + 2.0*p["dx"] + 0.5*p["dy"]
		y := -3.0 + 0.3*p["dx"] + 1.5*p["dy"] + 0.2*p["tri"]
		margin := 1.0 - 0.1*math.Hypot(x-10.0, y+3.0)
		return TrialOutcome{
			Metrics: map[string]float64{
				"x_mm":   x,
				"y_mm":   y,
				"margin": margin,
			},
			Point2D: [2]float64{x, y},
		}, nil
	}

	baseCfg := Config{
		Seed:       424242,
		NumSamples: 256,
		Distributions: []ParamDist{
			{Name: "dx", Kind: DistNormalTrunc3Sigma, Mean: 0.0, Sigma: 0.5},
			{Name: "dy", Kind: DistUniform, Min: -1.0, Max: 1.0},
			{Name: "tri", Kind: DistTriangular, Min: -0.6, Mode: 0.0, Max: 0.6},
		},
		Constraints: []ConstraintBound{
			{Name: "margin_pos", Metric: "margin", Min: floatPtr(0.5)},
		},
		DispersionAxisX: "x_mm",
		DispersionAxisY: "y_mm",
	}

	cfg1 := baseCfg
	cfg1.Workers = 1
	rep1, err := Run(context.Background(), cfg1, evalFn)
	if err != nil {
		t.Fatalf("Run(workers=1): %v", err)
	}

	cfg4 := baseCfg
	cfg4.Workers = 4
	rep4, err := Run(context.Background(), cfg4, evalFn)
	if err != nil {
		t.Fatalf("Run(workers=4): %v", err)
	}

	if rep1.Constraints.PassCount != rep4.Constraints.PassCount {
		t.Fatalf("pass count mismatch: w1=%d w4=%d", rep1.Constraints.PassCount, rep4.Constraints.PassCount)
	}
	for k, s1 := range rep1.Metrics {
		s4 := rep4.Metrics[k]
		if s1 != s4 {
			t.Fatalf("metric %q mismatch across workers: w1=%+v w4=%+v", k, s1, s4)
		}
	}
	if rep1.Dispersion2D != rep4.Dispersion2D {
		t.Fatalf("Dispersion2D mismatch: w1=%+v w4=%+v", rep1.Dispersion2D, rep4.Dispersion2D)
	}
	for _, s := range rep1.Samples {
		if s.Params["tri"] < -0.6-1e-12 || s.Params["tri"] > 0.6+1e-12 {
			t.Fatalf("triangular bound violated: %g", s.Params["tri"])
		}
		if s.Params["dy"] < -1.0-1e-12 || s.Params["dy"] > 1.0+1e-12 {
			t.Fatalf("uniform bound violated: %g", s.Params["dy"])
		}
	}
	if rep1.Dispersion2D.CEP95Radius < rep1.Dispersion2D.CEP50Radius {
		t.Fatalf("CEP95 (%g) < CEP50 (%g)", rep1.Dispersion2D.CEP95Radius, rep1.Dispersion2D.CEP50Radius)
	}
}

func TestMonteCarloValidationAndGuards(t *testing.T) {
	t.Parallel()

	evalOK := func(_ context.Context, _ int, _ map[string]float64) (TrialOutcome, error) {
		return TrialOutcome{Metrics: map[string]float64{"m": 1.0}}, nil
	}
	if _, err := Run(context.Background(), Config{NumSamples: 0}, evalOK); err == nil {
		t.Fatal("expected error for NumSamples=0")
	}
	if _, err := Run(context.Background(), Config{
		NumSamples: 10,
		Distributions:     []ParamDist{{Name: "bad", Kind: DistNormalTrunc3Sigma, Mean: math.NaN(), Sigma: 1}},
	}, evalOK); err == nil {
		t.Fatal("expected error for NaN mean")
	}
	if _, err := Run(context.Background(), Config{
		NumSamples: 10,
		Distributions:     []ParamDist{{Name: "bad", Kind: DistUniform, Min: 2, Max: 1}},
	}, evalOK); err == nil {
		t.Fatal("expected error for inverted uniform bounds")
	}
	if _, err := Run(context.Background(), Config{
		NumSamples: 4,
		Distributions:     []ParamDist{{Name: "x", Kind: DistUniform, Min: 0, Max: 1}},
	}, func(_ context.Context, _ int, _ map[string]float64) (TrialOutcome, error) {
		return TrialOutcome{Metrics: map[string]float64{"bad": math.Inf(1)}}, nil
	}); err == nil {
		t.Fatal("expected error for non-finite metric")
	}
}

func TestMonteCarloConcurrentRuns(t *testing.T) {
	t.Parallel()
	evalFn := func(_ context.Context, _ int, p map[string]float64) (TrialOutcome, error) {
		v := p["a"] + 2*p["b"]
		return TrialOutcome{Metrics: map[string]float64{"y": v}, Point2D: [2]float64{p["a"], v}}, nil
	}
	cfg := Config{
		Seed:       7,
		NumSamples: 64,
		Workers:    2,
		Distributions: []ParamDist{
			{Name: "a", Kind: DistNormalTrunc3Sigma, Mean: 1, Sigma: 0.2},
			{Name: "b", Kind: DistUniform, Min: -1, Max: 1},
		},
	}
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Run(context.Background(), cfg, evalFn); err != nil {
				t.Errorf("Run: %v", err)
			}
		}()
	}
	wg.Wait()
}

func BenchmarkParamDistSample(b *testing.B) {
	d := ParamDist{Name: "x", Kind: DistNormalTrunc3Sigma, Mean: 0, Sigma: 1}
	rng := rand.New(rand.NewPCG(1, 2))
	var sink float64
	b.ReportAllocs()
	for b.Loop() {
		sink += d.Sample(rng)
	}
	_ = sink
}

func BenchmarkRunMonteCarlo_2000Samples(b *testing.B) {
	evalFn := func(_ context.Context, _ int, p map[string]float64) (TrialOutcome, error) {
		x := p["x"] + 0.5*p["y"]
		y := p["y"] - 0.25*p["z"]
		return TrialOutcome{
			Metrics: map[string]float64{"x": x, "y": y},
			Point2D: [2]float64{x, y},
		}, nil
	}
	cfg := Config{
		Seed:       99,
		NumSamples: 2000,
		Workers:    4,
		Distributions: []ParamDist{
			{Name: "x", Kind: DistNormalTrunc3Sigma, Mean: 0, Sigma: 1},
			{Name: "y", Kind: DistUniform, Min: -1, Max: 1},
			{Name: "z", Kind: DistTriangular, Min: -2, Mode: 0, Max: 2},
		},
		DispersionAxisX: "x",
		DispersionAxisY: "y",
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Run(context.Background(), cfg, evalFn); err != nil {
			b.Fatal(err)
		}
	}
}
