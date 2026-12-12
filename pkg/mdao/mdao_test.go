package mdao

import (
	"context"
	"math"
	"testing"
)

func makeSphereProblem(dim int) *Problem {
	vars := make([]Variable, dim)
	for i := 0; i < dim; i++ {
		vars[i] = Variable{Name: "x" + string(rune('0'+i)), Min: -4, Max: 4, Nominal: 2.5}
	}
	space, _ := NewDesignSpace(vars)
	return &Problem{
		Space:      space,
		Objectives: []Objective{{Name: "f", Direction: Minimize}},
		EvalFn: func(ctx context.Context, x []float64) (map[string]float64, error) {
			sum := 0.0
			for i, v := range x {
				target := 0.5 * float64(i+1)
				d := v - target
				sum += d * d
			}
			return map[string]float64{"f": sum}, nil
		},
		Workers: 2,
	}
}

type mapEval struct{}

func (mapEval) Evaluate(_ context.Context, _ []float64, params map[string]float64) (map[string]float64, error) {
	a := params["a"]
	b := params["b"]
	return map[string]float64{
		"obj": (a-1.5)*(a-1.5) + (b-0.5)*(b-0.5),
		"g":   a + b,
	}, nil
}

func TestDesignSpaceMapsAndEvaluator(t *testing.T) {
	space, err := NewDesignSpace([]DesignVar{
		{Name: "a", Min: 0, Max: 3, Nominal: 1},
		{Name: "b", Min: 0, Max: 2, Nominal: 1},
	})
	if err != nil {
		t.Fatalf("NewDesignSpace: %v", err)
	}
	x := []float64{1.5, 0.5}
	m := space.ToMap(x)
	if m["a"] != 1.5 || m["b"] != 0.5 {
		t.Fatalf("unexpected map: %v", m)
	}
	x2 := space.FromMap(m)
	if x2[0] != 1.5 || x2[1] != 0.5 {
		t.Fatalf("roundtrip mismatch: %v", x2)
	}

	p := &Problem{
		Space:      space,
		Objectives: []Objective{{Name: "obj", Direction: Minimize}},
		Constraints: []Constraint{
			{Name: "g", Op: OpLE, Limit: 2.5, Hard: true},
		},
		Evaluator: mapEval{},
		Workers:   1,
	}
	res, err := p.Evaluate(context.Background(), space.Normalize(x))
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if !res.Feasible || res.RawObj[0] > 1e-12 {
		t.Fatalf("expected feasible zero optimum, got %+v", res)
	}
}

func TestNelderMeadAndPowell(t *testing.T) {
	ctx := context.Background()

	p1 := makeSphereProblem(3)
	resNM, err := OptimizeNelderMead(ctx, p1, []float64{0.1, 0.9, 0.2}, NelderMeadConfig{MaxEvals: 400, Seed: 42})
	if err != nil {
		t.Fatalf("NelderMead error: %v", err)
	}
	if resNM.Best.RawObj[0] > 1e-3 {
		t.Fatalf("NelderMead did not converge: best=%g, x=%v", resNM.Best.RawObj[0], resNM.Best.X)
	}

	p2 := makeSphereProblem(3)
	resPW, err := OptimizePowell(ctx, p2, []float64{0.1, 0.9, 0.2}, PowellConfig{MaxEvals: 400, Seed: 42})
	if err != nil {
		t.Fatalf("Powell error: %v", err)
	}
	if resPW.Best.RawObj[0] > 1e-3 {
		t.Fatalf("Powell did not converge: best=%g, x=%v", resPW.Best.RawObj[0], resPW.Best.X)
	}
}

func TestDEAndJADE(t *testing.T) {
	ctx := context.Background()
	for _, jade := range []bool{false, true} {
		p := makeSphereProblem(3)
		res, err := OptimizeDE(ctx, p, DEConfig{PopSize: 20, MaxEvals: 800, JADE: jade, Seed: 77})
		if err != nil {
			t.Fatalf("DE(jade=%v) error: %v", jade, err)
		}
		if res.Best.RawObj[0] > 1e-2 {
			t.Fatalf("DE(jade=%v) poor optimum: best=%g, x=%v", jade, res.Best.RawObj[0], res.Best.X)
		}
	}
}

func TestNSGA2BiObjectivePareto(t *testing.T) {
	ctx := context.Background()
	space, _ := NewDesignSpace([]Variable{
		{Name: "x", Min: 0, Max: 2},
		{Name: "y", Min: 0, Max: 1},
	})
	p := &Problem{
		Space: space,
		Objectives: []Objective{
			{Name: "f1", Direction: Minimize},
			{Name: "f2", Direction: Minimize},
		},
		EvalFn: func(ctx context.Context, x []float64) (map[string]float64, error) {
			return map[string]float64{
				"f1": x[0]*x[0] + x[1]*x[1],
				"f2": (x[0]-2)*(x[0]-2) + x[1]*x[1],
			}, nil
		},
		Workers: 2,
	}
	res, err := OptimizeNSGA2(ctx, p, NSGA2Config{PopSize: 24, MaxEvals: 360, Seed: 123})
	if err != nil {
		t.Fatalf("NSGA2 error: %v", err)
	}
	if len(res.Pareto) < 5 {
		t.Fatalf("expected >=5 Pareto points, got %d", len(res.Pareto))
	}
	knee := KneePoint(res.Pareto, nil)
	if math.Abs(knee.X[0]-1.0) > 0.35 || knee.X[1] > 0.25 {
		t.Fatalf("unexpected Pareto knee point: x=%v (expected near [1.0, 0.0])", knee.X)
	}
}

func TestDOEAndSensitivity(t *testing.T) {
	ctx := context.Background()
	lhs := LatinHypercube(16, 4, 42, 30)
	if len(lhs) != 16 || len(lhs[0]) != 4 {
		t.Fatalf("unexpected LHS shape")
	}
	sob := SobolSequence(16, 4)
	if len(sob) != 16 || len(sob[0]) != 4 {
		t.Fatalf("unexpected Sobol shape")
	}

	space, _ := NewDesignSpace([]Variable{
		{Name: "x0", Min: 0, Max: 1},
		{Name: "x1", Min: 0, Max: 1},
	})
	p := &Problem{
		Space:      space,
		Objectives: []Objective{{Name: "f", Direction: Minimize}},
		EvalFn: func(ctx context.Context, x []float64) (map[string]float64, error) {
			return map[string]float64{"f": 4.0*x[0] + 0.5*x[1]}, nil
		},
		Workers: 2,
	}
	loc, err := LocalSensitivity(ctx, p, []float64{0.5, 0.5}, "f", 1e-3)
	if err != nil {
		t.Fatalf("LocalSensitivity error: %v", err)
	}
	if loc[0].Variable != "x0" || math.Abs(loc[0].Gradient-4.0) > 1e-4 {
		t.Fatalf("expected x0 gradient ~4.0, got %+v", loc[0])
	}

	glob, err := SobolSensitivity(ctx, p, 64, "f")
	if err != nil {
		t.Fatalf("SobolSensitivity error: %v", err)
	}
	if glob[0].Variable != "x0" || glob[0].SobolST < 0.90 {
		t.Fatalf("expected x0 dominant Sobol ST > 0.90, got %+v", glob[0])
	}
}

func TestRBFAndKrigingSurrogates(t *testing.T) {
	X := SobolSequence(24, 2)
	Y := make([]float64, len(X))
	fn := func(u []float64) float64 {
		return math.Sin(math.Pi*u[0]) + 0.5*u[1]*u[1]
	}
	for i, u := range X {
		Y[i] = fn(u)
	}
	rbf, err := FitRBF(X, Y, RBFCubic, 1e-8)
	if err != nil {
		t.Fatalf("FitRBF error: %v", err)
	}
	testPt := []float64{0.37, 0.62}
	if diff := math.Abs(rbf.Predict(testPt) - fn(testPt)); diff > 0.05 {
		t.Fatalf("RBF prediction error too high: %g", diff)
	}

	krig, err := FitKriging(X, Y, KernelMatern52, 42)
	if err != nil {
		t.Fatalf("FitKriging error: %v", err)
	}
	mu, sd := krig.Predict(testPt)
	if diff := math.Abs(mu - fn(testPt)); diff > 0.05 {
		t.Fatalf("Kriging prediction error too high: %g (sd=%g)", diff, sd)
	}
	if r2 := krig.LeaveOneOutR2(); r2 < 0.95 {
		t.Fatalf("expected Kriging LOO R2 >= 0.95, got %g", r2)
	}
}

func TestConstrainedEGODeterministic(t *testing.T) {
	ctx := context.Background()
	makeProb := func() *Problem {
		space, _ := NewDesignSpace([]Variable{
			{Name: "x0", Min: 0, Max: 2},
			{Name: "x1", Min: 0, Max: 2},
		})
		return &Problem{
			Space:      space,
			Objectives: []Objective{{Name: "f", Direction: Maximize}},
			Constraints: []Constraint{
				{Name: "budget", Op: OpLE, Limit: 2.2, Hard: true},
			},
			EvalFn: func(ctx context.Context, x []float64) (map[string]float64, error) {
				return map[string]float64{
					"f":      2.0*x[0] + 1.5*x[1] - 0.3*(x[0]-1.2)*(x[0]-1.2),
					"budget": x[0] + x[1],
				}, nil
			},
			Workers: 2,
		}
	}
	r1, err := OptimizeEGO(ctx, makeProb(), EGOConfig{InitSamples: 8, MaxEvals: 22, Seed: 1337})
	if err != nil {
		t.Fatalf("OptimizeEGO r1: %v", err)
	}
	r2, err := OptimizeEGO(ctx, makeProb(), EGOConfig{InitSamples: 8, MaxEvals: 22, Seed: 1337})
	if err != nil {
		t.Fatalf("OptimizeEGO r2: %v", err)
	}
	if !r1.Best.Feasible {
		t.Fatalf("expected feasible EGO optimum, got %+v", r1.Best)
	}
	if r1.Best.RawObj[0] < 3.5 {
		t.Fatalf("expected EGO objective >= 3.5, got %.4f", r1.Best.RawObj[0])
	}
	if r1.Best.X[0] != r2.Best.X[0] || r1.Best.X[1] != r2.Best.X[1] {
		t.Fatalf("EGO not deterministic: %v vs %v", r1.Best.X, r2.Best.X)
	}
}

func TestCancellationPropagation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := makeSphereProblem(2)
	_, err := OptimizeDE(ctx, p, DEConfig{PopSize: 10, MaxEvals: 100, Seed: 1})
	if err == nil {
		t.Fatal("expected context.Canceled error")
	}
}

func TestNelderMead1DNoPrematureCollapseAndSmallPopDE(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 1D problem whose step-change barrier triggers a Nelder-Mead shrink step.
	// Previously sigma = 1 - 1/dim = 0 for dim=1 collapsed the simplex immediately to diameter 0.
	space, err := NewDesignSpace([]Variable{{Name: "x", Min: 0, Max: 10, Nominal: 1}})
	if err != nil {
		t.Fatalf("NewDesignSpace: %v", err)
	}
	p1D := &Problem{
		Space:      space,
		Objectives: []Objective{{Name: "f", Direction: Minimize}},
		EvalFn: func(_ context.Context, x []float64) (map[string]float64, error) {
			v := x[0]
			// Narrow valley around v = 0.63 with steep walls forcing contraction failure + shrink.
			f := math.Abs(v-0.63) + 50.0*math.Max(0, math.Abs(v-0.63)-0.08)
			return map[string]float64{"f": f}, nil
		},
		Workers: 1,
	}
	res, err := OptimizeNelderMead(ctx, p1D, []float64{0.05}, NelderMeadConfig{
		MaxEvals: 120,
		InitStep: 0.40,
		TolX:     1e-6,
		TolF:     1e-7,
	})
	if err != nil {
		t.Fatalf("OptimizeNelderMead 1D: %v", err)
	}
	if math.Abs(res.Best.X[0]-0.63) > 1e-2 {
		t.Fatalf("1D Nelder-Mead collapsed prematurely at x=%.5f (f=%.5f), want ~0.63", res.Best.X[0], res.Best.RawObj[0])
	}

	// DE with PopSize < 4 must clamp to >= 4 distinct individuals and converge cleanly.
	resDE, err := OptimizeDE(ctx, p1D, DEConfig{PopSize: 2, MaxEvals: 80, Seed: 9})
	if err != nil {
		t.Fatalf("OptimizeDE small PopSize: %v", err)
	}
	if math.Abs(resDE.Best.X[0]-0.63) > 0.15 {
		t.Fatalf("1D DE small PopSize poor optimum x=%.4f", resDE.Best.X[0])
	}

	// LocalSensitivity with nil u0 must use normalized nominal baseline rather than panicking OOB.
	loc, err := LocalSensitivity(ctx, p1D, nil, "f", 1e-3)
	if err != nil || len(loc) != 1 || math.IsNaN(loc[0].Gradient) {
		t.Fatalf("LocalSensitivity(nil u0) failed: err=%v loc=%+v", err, loc)
	}

	// Empty/nil problem must return a clean error rather than panicking or dividing by zero.
	if _, err := OptimizeNelderMead(ctx, &Problem{}, nil, NelderMeadConfig{}); err == nil {
		t.Fatal("expected error for nil DesignSpace")
	}
}

func TestConstrainedEGOMissingConstraintMetricAndEmptyObjectivesBeats(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Feasibility-only EvalResult.Beats with zero objectives must not panic with slice OOB.
	a := EvalResult{Feasible: true, SoftPenalty: 0.1}
	b := EvalResult{Feasible: true, SoftPenalty: 0.5}
	if !a.Beats(b) || b.Beats(a) {
		t.Fatal("unexpected Beats result for empty-objective feasible results")
	}

	// Missing constraint metric must produce finite SignedValue (+1e6) so OptimizeEGO
	// still fits the hard constraint surrogate instead of silently dropping it via NaN.
	space, _ := NewDesignSpace([]Variable{{Name: "x", Min: 0, Max: 2}})
	prob := &Problem{
		Space:       space,
		Objectives:  []Objective{{Name: "f", Direction: Minimize}},
		Constraints: []Constraint{{Name: "g", Op: OpLE, Limit: 1.0, Hard: true}},
		EvalFn: func(_ context.Context, x []float64) (map[string]float64, error) {
			if x[0] > 1.8 {
				// Simulate failed secondary solver omitting constraint metric "g".
				return map[string]float64{"f": -10.0}, nil
			}
			return map[string]float64{
				"f": -x[0],
				"g": x[0], // feasible iff x <= 1.0
			}, nil
		},
		Workers: 1,
	}
	res, err := OptimizeEGO(ctx, prob, EGOConfig{InitSamples: 8, MaxEvals: 18, Seed: 77})
	if err != nil {
		t.Fatalf("OptimizeEGO with partial missing constraint metric: %v", err)
	}
	if !res.Best.Feasible || res.Best.X[0] > 1.0+1e-9 {
		t.Fatalf("expected feasible optimum x <= 1.0, got %+v", res.Best)
	}
	for _, cVal := range res.Best.Constraints {
		if math.IsNaN(cVal) || math.IsInf(cVal, 0) {
			t.Fatalf("non-finite SignedValue leaked into Constraints: %v", res.Best.Constraints)
		}
	}

	// Surrogates must reject ragged or NaN training matrices cleanly instead of panicking.
	if _, err := FitRBF([][]float64{{0.1, 0.2}, {0.3}}, []float64{1, 2}, RBFCubic, 1e-8); err == nil {
		t.Fatal("expected FitRBF to reject ragged X rows")
	}
	if _, err := FitKriging([][]float64{{0.1}, {0.2}}, []float64{1, math.NaN()}, KernelMatern52, 1); err == nil {
		t.Fatal("expected FitKriging to reject NaN Y")
	}
}
