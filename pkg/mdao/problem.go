package mdao

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strconv"
	"sync"
	"time"
)

// Direction indicates whether an objective is minimized or maximized.
type Direction uint8

const (
	Minimize Direction = iota
	Maximize
)

// Objective defines one scalar objective extracted from an evaluation's metrics map.
type Objective struct {
	Name      string    `json:"name"`
	Direction Direction `json:"direction"`
	Weight    float64   `json:"weight,omitempty"`
}

// ConstraintOp defines the inequality/equality sense of a constraint.
type ConstraintOp string

const (
	OpLE ConstraintOp = "<="
	OpGE ConstraintOp = ">="
	OpEQ ConstraintOp = "=="
)

// Constraint defines an engineering constraint on a named metric.
type Constraint struct {
	Name  string       `json:"name"`
	Op    ConstraintOp `json:"op"`
	Limit float64      `json:"limit"`
	Scale float64      `json:"scale,omitempty"` // Normalization scale (>0); defaults to max(1, |Limit|)
	Hard  bool         `json:"hard"`
}

// Violation computes the normalized constraint violation (>= 0; 0 means satisfied).
func (c Constraint) Violation(val float64) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 1e6
	}
	scale := c.Scale
	if scale <= 0 {
		scale = math.Max(1.0, math.Abs(c.Limit))
	}
	switch c.Op {
	case OpLE:
		if val <= c.Limit {
			return 0
		}
		return (val - c.Limit) / scale
	case OpGE:
		if val >= c.Limit {
			return 0
		}
		return (c.Limit - val) / scale
	case OpEQ:
		return math.Abs(val-c.Limit) / scale
	default:
		return 0
	}
}

// SignedValue returns g(x) <= 0 for satisfied constraints (used by Kriging EIC).
func (c Constraint) SignedValue(val float64) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 1e6
	}
	scale := c.Scale
	if scale <= 0 {
		scale = math.Max(1.0, math.Abs(c.Limit))
	}
	switch c.Op {
	case OpLE:
		return (val - c.Limit) / scale
	case OpGE:
		return (c.Limit - val) / scale
	case OpEQ:
		return math.Abs(val-c.Limit) / scale
	default:
		return 0
	}
}

// ProgressEvent reports solver progress to callers without coupling to app-specific types.
type ProgressEvent struct {
	SolverID     string        `json:"solver_id"`
	Stage        string        `json:"stage"`
	Completed    int           `json:"completed"`
	Total        int           `json:"total"`
	ResidualNorm float64       `json:"residual_norm"`
	Elapsed      time.Duration `json:"elapsed"`
}

// EvalResult holds the complete outcome of evaluating one candidate design vector.
type EvalResult struct {
	U           []float64          `json:"u"`
	X           []float64          `json:"x"`
	Objectives  []float64          `json:"objectives"`  // Always converted to minimization sense
	RawObj      []float64          `json:"raw_obj"`     // Original sense
	Constraints []float64          `json:"constraints"` // Signed g_j(x) <= 0
	Metrics     map[string]float64 `json:"metrics"`
	Violation   float64            `json:"violation"` // Sum of hard constraint violations
	SoftPenalty float64            `json:"soft_penalty"`
	Feasible    bool               `json:"feasible"`
	Failed      bool               `json:"failed,omitempty"`
	ErrMsg      string             `json:"err_msg,omitempty"`
}

// ScalarFitness returns a penalized single-objective scalar for local optimizers.
func (r EvalResult) ScalarFitness() float64 {
	if r.Failed || len(r.Objectives) == 0 {
		return 1e12 + r.Violation*1e6
	}
	return r.Objectives[0] + 1e4*r.Violation + 1e2*r.SoftPenalty
}

// Beats implements Deb's feasibility-first comparison for single-objective problems.
func (r EvalResult) Beats(other EvalResult) bool {
	if r.Failed && !other.Failed {
		return false
	}
	if !r.Failed && other.Failed {
		return true
	}
	if r.Feasible && !other.Feasible {
		return true
	}
	if !r.Feasible && other.Feasible {
		return false
	}
	if !r.Feasible && !other.Feasible {
		return r.Violation < other.Violation
	}
	if len(r.Objectives) == 0 || len(other.Objectives) == 0 {
		if len(r.Objectives) != len(other.Objectives) {
			return len(r.Objectives) > len(other.Objectives)
		}
		return r.SoftPenalty < other.SoftPenalty
	}
	return r.Objectives[0]+r.SoftPenalty < other.Objectives[0]+other.SoftPenalty
}

// Dominates implements constrained Pareto dominance (Deb's rules) for multi-objective problems.
func (r EvalResult) Dominates(other EvalResult) bool {
	if r.Failed {
		return false
	}
	if other.Failed {
		return true
	}
	if r.Feasible && !other.Feasible {
		return true
	}
	if !r.Feasible && other.Feasible {
		return false
	}
	if !r.Feasible && !other.Feasible {
		return r.Violation < other.Violation
	}
	strictlyBetter := false
	for i := range r.Objectives {
		if r.Objectives[i] > other.Objectives[i] {
			return false
		}
		if r.Objectives[i] < other.Objectives[i] {
			strictlyBetter = true
		}
	}
	return strictlyBetter
}

// Evaluator is the domain-agnostic evaluation interface for MDAO problems.
type Evaluator interface {
	Evaluate(ctx context.Context, x []float64, params map[string]float64) (map[string]float64, error)
}

// EvalFunc evaluates a physical design vector x and returns named scalar engineering metrics.
type EvalFunc func(ctx context.Context, x []float64) (map[string]float64, error)

// Problem bundles the DesignSpace, objectives, constraints, and evaluator with
// thread-safe deterministic memoization and parallel batch execution.
type Problem struct {
	Space       *DesignSpace
	Objectives  []Objective
	Constraints []Constraint
	Evaluator   Evaluator // Optional; takes precedence over EvalFn if set
	EvalFn      EvalFunc  // Convenience callback when Evaluator is nil
	Workers     int
	ProgressFn  func(ProgressEvent)

	mu        sync.Mutex
	cache     map[string]EvalResult
	evalCount int
	startTime time.Time
}

func validateProblem(ctx context.Context, p *Problem) (int, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if p == nil || p.Space == nil || p.Space.Dim() <= 0 {
		return 0, errors.New("mdao: problem requires non-empty DesignSpace")
	}
	return p.Space.Dim(), nil
}

// Evaluate computes one candidate u in [0,1]^D with deterministic memoization.
func (p *Problem) Evaluate(ctx context.Context, u []float64) (EvalResult, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return EvalResult{}, err
		}
	}
	if p == nil || p.Space == nil {
		return EvalResult{}, errors.New("mdao: nil DesignSpace")
	}
	if p.Evaluator == nil && p.EvalFn == nil {
		return EvalResult{}, errors.New("mdao: neither Evaluator nor EvalFn configured")
	}
	x := p.Space.Denormalize(u)
	uNorm := p.Space.Normalize(x)
	key := quantizeKey(x)

	p.mu.Lock()
	if p.cache == nil {
		p.cache = make(map[string]EvalResult)
		p.startTime = time.Now()
	}
	if cached, ok := p.cache[key]; ok {
		p.mu.Unlock()
		return cached, nil
	}
	p.mu.Unlock()

	var (
		metrics map[string]float64
		err     error
	)
	if p.Evaluator != nil {
		metrics, err = p.Evaluator.Evaluate(ctx, x, p.Space.ToMap(x))
	} else {
		metrics, err = p.EvalFn(ctx, x)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return EvalResult{}, err
		}
		res := EvalResult{U: uNorm, X: x, Failed: true, Violation: 1e6, ErrMsg: err.Error()}
		return res, nil
	}

	res := p.score(uNorm, x, metrics)

	p.mu.Lock()
	p.cache[key] = res
	p.evalCount++
	p.mu.Unlock()
	return res, nil
}

// EvaluateBatch evaluates a slice of candidates in parallel while preserving exact
// input ordering and deterministic caching.
func (p *Problem) EvaluateBatch(ctx context.Context, us [][]float64) ([]EvalResult, error) {
	n := len(us)
	if n == 0 {
		return nil, nil
	}
	workers := p.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	if workers > n {
		workers = n
	}

	results := make([]EvalResult, n)
	if workers == 1 {
		for i, u := range us {
			r, err := p.Evaluate(ctx, u)
			if err != nil {
				return nil, err
			}
			results[i] = r
		}
		return results, nil
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan int, n)
	for i := 0; i < n; i++ {
		jobs <- i
	}
	close(jobs)

	var (
		wg       sync.WaitGroup
		firstErr error
		errOnce  sync.Once
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				r, err := p.Evaluate(ctx, us[idx])
				if err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
				results[idx] = r
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return results, nil
}

// EvalCount returns the number of uncached evaluations performed so far.
func (p *Problem) EvalCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.evalCount
}

func (p *Problem) reportProgress(solverID, stage string, done, total int, best float64) {
	if p.ProgressFn == nil {
		return
	}
	p.mu.Lock()
	elapsed := time.Since(p.startTime)
	p.mu.Unlock()
	p.ProgressFn(ProgressEvent{
		SolverID:     solverID,
		Stage:        stage,
		Completed:    done,
		Total:        total,
		ResidualNorm: best,
		Elapsed:      elapsed,
	})
}

func (p *Problem) score(u, x []float64, metrics map[string]float64) EvalResult {
	res := EvalResult{
		U:           u,
		X:           x,
		Objectives:  make([]float64, len(p.Objectives)),
		RawObj:      make([]float64, len(p.Objectives)),
		Constraints: make([]float64, len(p.Constraints)),
		Metrics:     metrics,
		Feasible:    true,
	}
	for i, obj := range p.Objectives {
		val, ok := metrics[obj.Name]
		if !ok || math.IsNaN(val) || math.IsInf(val, 0) {
			res.Failed = true
			res.Feasible = false
			res.Violation += 1e6
			res.ErrMsg = fmt.Sprintf("missing/non-finite objective %q", obj.Name)
			continue
		}
		res.RawObj[i] = val
		if obj.Direction == Maximize {
			res.Objectives[i] = -val
		} else {
			res.Objectives[i] = val
		}
	}
	for j, c := range p.Constraints {
		val, ok := metrics[c.Name]
		if !ok {
			val = math.NaN()
		}
		res.Constraints[j] = c.SignedValue(val)
		viol := c.Violation(val)
		if viol > 0 {
			if c.Hard {
				res.Violation += viol
				res.Feasible = false
			} else {
				res.SoftPenalty += viol * viol
			}
		}
	}
	return res
}

func quantizeKey(x []float64) string {
	buf := make([]byte, 0, len(x)*20)
	for i, v := range x {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = strconv.AppendFloat(buf, v, 'g', 12, 64)
	}
	return string(buf)
}

// OptResult is the standardized output returned by all MDAO optimizers.
type OptResult struct {
	Algorithm     string       `json:"algorithm"`
	Converged     bool         `json:"converged"`
	Evaluations   int          `json:"evaluations"`
	FeasibleCount int          `json:"feasible_count"`
	Best          EvalResult   `json:"best"`
	Pareto        []EvalResult `json:"pareto,omitempty"`
	History       []float64    `json:"history,omitempty"`
	Seed          uint64       `json:"seed"`
}
