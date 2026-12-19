package optim

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/compute"
)

// SurrogateModel is a differentiable uncertainty-aware surrogate predicting
// [ScalarScore, BehaviorX, BehaviorY] and its analytical input gradient.
type SurrogateModel interface {
	Fit(x, y [][]float64, epochs int) (r2 float64, err error)
	Predict(x []float64) (mean, std []float64)
	ScalarGrad(x, weights []float64) (mean, std, gradX []float64)
}

// HybridMAPElitesConfig configures surrogate-assisted, gradient-guided
// Quality-Diversity MAP-Elites with epistemic uncertainty active learning.
type HybridMAPElitesConfig struct {
	MAPElitesConfig
	SurrogateBatchSize int     `json:"surrogate_batch_size"`
	GradSteps          int     `json:"grad_steps"`
	GradStepSize       float64 `json:"grad_step_size"`
	ExactVerifyPerIter int     `json:"exact_verify_per_iter"`
	UncertaintyWeight  float64 `json:"uncertainty_weight"`
	FitEpochs          int     `json:"fit_epochs"`
}

// Normalized fills zero or out-of-range fields with deterministic defaults.
func (c HybridMAPElitesConfig) Normalized() HybridMAPElitesConfig {
	c.MAPElitesConfig = c.MAPElitesConfig.Normalized()
	if c.SurrogateBatchSize < 16 {
		c.SurrogateBatchSize = 256
	}
	if c.GradSteps < 0 {
		c.GradSteps = 0
	} else if c.GradSteps == 0 {
		c.GradSteps = 6
	}
	if !isFiniteOptim(c.GradStepSize) || c.GradStepSize <= 0 || c.GradStepSize > 1.0 {
		c.GradStepSize = 0.06
	}
	if c.ExactVerifyPerIter < 2 {
		c.ExactVerifyPerIter = 6
	}
	if !isFiniteOptim(c.UncertaintyWeight) || c.UncertaintyWeight < 0 {
		c.UncertaintyWeight = 0.35
	}
	if c.FitEpochs < 1 {
		c.FitEpochs = 24
	}
	return c
}

// HybridMAPElitesIterEvent summarizes one active-learning iteration.
type HybridMAPElitesIterEvent[T any] struct {
	Iteration      int
	TotalIters     int
	FilledCells    int
	Best           Candidate[T]
	SurrogateR2    float64
	SurrogateEvals int
	ExactEvals     int
}

// HybridMAPElitesResult holds the exact-verified QD archive and surrogate stats.
type HybridMAPElitesResult[T any] struct {
	Archive         *Archive[T]
	Baseline        Candidate[T]
	Best            Candidate[T]
	ParetoFront     []Candidate[T]
	SurrogateEvals  int
	ExactEvals      int
	GradRefinements int
	SurrogateR2     float64
}

func isFiniteOptim(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func allFiniteSlice(xs []float64) bool {
	for _, v := range xs {
		if !isFiniteOptim(v) {
			return false
		}
	}
	return true
}

// RunHybridMAPElites executes differentiable surrogate-assisted MAP-Elites
// with epistemic uncertainty active learning. Every candidate inserted into
// the returned Archive is verified by exact eval so zero surrogate
// hallucinations survive. If surrogate is nil, it falls back cleanly to exact
// evolutionary proposals.
func RunHybridMAPElites[T any](
	ctx context.Context,
	lo, hi, baseline []float64,
	cfg HybridMAPElitesConfig,
	eval EvalFunc[T],
	surrogate SurrogateModel,
	onIter func(HybridMAPElitesIterEvent[T]),
) (*HybridMAPElitesResult[T], error) {
	if len(lo) == 0 || len(lo) != len(hi) {
		return nil, errors.New("optim: invalid genome bounds")
	}
	for i := range lo {
		if !isFiniteOptim(lo[i]) || !isFiniteOptim(hi[i]) || hi[i] < lo[i] {
			return nil, fmt.Errorf("optim: invalid bound at dim %d: [%g, %g]", i, lo[i], hi[i])
		}
	}
	if eval == nil {
		return nil, errors.New("optim: nil EvalFunc")
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	cfg = cfg.Normalized()
	rng := rand.New(rand.NewPCG(cfg.Seed+2026, cfg.Seed^0x6c62272e07bb0142))
	nVars := len(lo)

	type sample struct {
		cand   Candidate[T]
		bx, by float64
		err    error
	}
	initSamples := make([]sample, 0, cfg.InitialSamples)
	var baseCand Candidate[T]
	hasBaseline := false

	if len(baseline) == nVars && allFiniteSlice(baseline) {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c, bx, by, err := eval(ctx, append([]float64(nil), baseline...), "map-baseline", 0)
		if err != nil {
			return nil, err
		}
		baseCand = c
		hasBaseline = true
		initSamples = append(initSamples, sample{cand: c, bx: bx, by: by})
	}

	nLHS := cfg.InitialSamples - len(initSamples)
	if nLHS > 0 {
		lhs := LatinHypercube(nLHS, lo, hi, rng)
		lhsOut := make([]sample, nLHS)
		evalLHS := func(i int) {
			if ctx != nil && ctx.Err() != nil {
				lhsOut[i].err = ctx.Err()
				return
			}
			c, bx, by, err := eval(ctx, lhs[i], fmt.Sprintf("map-init-%d", i+1), 0)
			lhsOut[i] = sample{cand: c, bx: bx, by: by, err: err}
		}
		if compute.ResolveWorkerCount(nLHS, cfg.Workers) > 1 {
			compute.RunIndexedParallel(nLHS, cfg.Workers, evalLHS)
		} else {
			for i := 0; i < nLHS; i++ {
				evalLHS(i)
				if lhsOut[i].err != nil {
					return nil, lhsOut[i].err
				}
			}
		}
		for i := 0; i < nLHS; i++ {
			if lhsOut[i].err != nil {
				return nil, lhsOut[i].err
			}
			initSamples = append(initSamples, lhsOut[i])
		}
	}
	if !hasBaseline && len(initSamples) > 0 {
		baseCand = initSamples[0].cand
	}

	// Dynamic bounds expansion: preserve explicit bounds if set, expand to cover initial samples.
	bxMin, bxMax := cfg.AxisXMin, cfg.AxisXMax
	byMin, byMax := cfg.AxisYMin, cfg.AxisYMax
	if cfg.AutoBounds || bxMax <= bxMin {
		bxMin, bxMax = math.Inf(1), math.Inf(-1)
	}
	if cfg.AutoBounds || byMax <= byMin {
		byMin, byMax = math.Inf(1), math.Inf(-1)
	}
	for _, s := range initSamples {
		if isFiniteOptim(s.bx) {
			bxMin = math.Min(bxMin, s.bx)
			bxMax = math.Max(bxMax, s.bx)
		}
		if isFiniteOptim(s.by) {
			byMin = math.Min(byMin, s.by)
			byMax = math.Max(byMax, s.by)
		}
	}
	if !isFiniteOptim(bxMin) || !isFiniteOptim(bxMax) || bxMin > bxMax {
		bxMin, bxMax = 0, 1
	} else if bxMax-bxMin < 1e-6 {
		bxMax = bxMin + 1
	}
	if !isFiniteOptim(byMin) || !isFiniteOptim(byMax) || byMin > byMax {
		byMin, byMax = 0, 1
	} else if byMax-byMin < 1e-6 {
		byMax = byMin + 1
	}
	cfg.AxisXMin, cfg.AxisXMax = bxMin, bxMax
	cfg.AxisYMin, cfg.AxisYMax = byMin, byMax

	arch := NewArchive[T](cfg.MAPElitesConfig)
	trainX := make([][]float64, 0, len(initSamples)+cfg.Iterations*cfg.ExactVerifyPerIter)
	trainY := make([][]float64, 0, len(initSamples)+cfg.Iterations*cfg.ExactVerifyPerIter)

	appendTrain := func(c Candidate[T], bx, by float64) {
		if !isFiniteOptim(c.ConstraintViol) || c.ConstraintViol > 1e5 || !isFiniteOptim(c.ScalarScore) {
			return
		}
		if len(c.Genome) != nVars || !allFiniteSlice(c.Genome) || !isFiniteOptim(bx) || !isFiniteOptim(by) {
			return
		}
		trainX = append(trainX, append([]float64(nil), c.Genome...))
		trainY = append(trainY, []float64{c.ScalarScore, bx, by})
	}
	for _, s := range initSamples {
		arch.Insert(s.cand, s.bx, s.by, 0, false)
		appendTrain(s.cand, s.bx, s.by)
	}
	exactEvals := len(initSamples)
	surrEvals := 0
	gradRefinements := 0
	surrR2 := 0.0

	mutProb := 1.0 / float64(nVars)
	dScoreOnly := []float64{1.0, 0.0, 0.0}

	for iter := 1; iter <= cfg.Iterations; iter++ {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}

		if surrogate != nil && len(trainX) >= 6 {
			if r2, ferr := surrogate.Fit(trainX, trainY, cfg.FitEpochs); ferr == nil && isFiniteOptim(r2) {
				surrR2 = r2
			}
		}

		elites := arch.Elites()
		if len(elites) == 0 {
			elites = []Candidate[T]{baseCand}
		}

		type proposal struct {
			genome      []float64
			predScore   float64
			sigma       float64
			acq         float64
			gradRefined bool
		}

		batchN := cfg.SurrogateBatchSize
		if surrogate == nil {
			batchN = cfg.ExactVerifyPerIter
		}
		proposals := make([]proposal, 0, batchN)
		for i := 0; i < batchN; i++ {
			p1 := elites[rng.IntN(len(elites))]
			p2 := elites[rng.IntN(len(elites))]
			c1, _ := SBXCrossover(rng, p1.Genome, p2.Genome, lo, hi, cfg.CrossoverProb, cfg.EtaC)
			PolyMutate(rng, c1, lo, hi, mutProb, cfg.EtaM, cfg.MutationSigma)

			var predScore, sigma float64
			if surrogate != nil {
				mean, std := surrogate.Predict(c1)
				surrEvals++
				if len(mean) >= 1 && isFiniteOptim(mean[0]) {
					predScore = mean[0]
				} else {
					predScore = -1e18
				}
				if len(std) >= 1 && isFiniteOptim(std[0]) && std[0] >= 0 {
					sigma = std[0]
				}
			}
			acq := predScore + cfg.UncertaintyWeight*sigma
			if !isFiniteOptim(acq) {
				acq = -1e18
			}
			proposals = append(proposals, proposal{
				genome:    c1,
				predScore: predScore,
				sigma:     sigma,
				acq:       acq,
			})
		}

		if surrogate != nil {
			sort.Slice(proposals, func(i, j int) bool { return proposals[i].acq > proposals[j].acq })
			nRefine := cfg.ExactVerifyPerIter
			if nRefine > len(proposals) {
				nRefine = len(proposals)
			}
			for i := 0; i < nRefine && cfg.GradSteps > 0; i++ {
				g := append([]float64(nil), proposals[i].genome...)
				for step := 0; step < cfg.GradSteps; step++ {
					mean, std, gradX := surrogate.ScalarGrad(g, dScoreOnly)
					surrEvals++
					if len(gradX) < nVars || len(mean) < 1 || len(std) < 1 {
						break
					}
					gradNorm := 0.0
					validGrad := true
					for d := 0; d < nVars; d++ {
						if !isFiniteOptim(gradX[d]) {
							validGrad = false
							break
						}
						span := hi[d] - lo[d]
						scaled := gradX[d] * span
						gradNorm += scaled * scaled
					}
					if !validGrad {
						break
					}
					gradNorm = math.Sqrt(gradNorm)
					if gradNorm < 1e-12 || !isFiniteOptim(gradNorm) {
						break
					}
					lr := cfg.GradStepSize / (1.0 + 0.25*float64(step))
					for d := 0; d < nVars; d++ {
						span := hi[d] - lo[d]
						dir := (gradX[d] * span) / gradNorm
						g[d] = clampRange(g[d]+lr*dir*span, lo[d], hi[d])
					}
					if isFiniteOptim(mean[0]) {
						proposals[i].predScore = mean[0]
					}
					if isFiniteOptim(std[0]) && std[0] >= 0 {
						proposals[i].sigma = std[0]
					}
				}
				proposals[i].genome = g
				proposals[i].gradRefined = true
				gradRefinements++
			}
		}

		// Active-learning selection: half highest-refined-score, half highest-epistemic-sigma.
		nTop := cfg.ExactVerifyPerIter / 2
		if nTop < 1 {
			nTop = 1
		}
		nUnc := cfg.ExactVerifyPerIter - nTop

		selected := make([]proposal, 0, cfg.ExactVerifyPerIter)
		for i := 0; i < nTop && i < len(proposals); i++ {
			selected = append(selected, proposals[i])
		}
		if nUnc > 0 && len(proposals) > nTop {
			rem := append([]proposal(nil), proposals[nTop:]...)
			sort.Slice(rem, func(i, j int) bool { return rem[i].sigma > rem[j].sigma })
			for i := 0; i < nUnc && i < len(rem); i++ {
				selected = append(selected, rem[i])
			}
		}

		if len(selected) > 0 {
			verOut := make([]sample, len(selected))
			evalSel := func(si int) {
				if ctx != nil && ctx.Err() != nil {
					verOut[si].err = ctx.Err()
					return
				}
				c, bx, by, err := eval(ctx, selected[si].genome, fmt.Sprintf("map-i%d-c%d", iter, si), iter)
				verOut[si] = sample{cand: c, bx: bx, by: by, err: err}
			}
			if compute.ResolveWorkerCount(len(selected), cfg.Workers) > 1 {
				compute.RunIndexedParallel(len(selected), cfg.Workers, evalSel)
			} else {
				for si := range selected {
					evalSel(si)
					if verOut[si].err != nil {
						return nil, verOut[si].err
					}
				}
			}
			for si, prop := range selected {
				if verOut[si].err != nil {
					return nil, verOut[si].err
				}
				exactEvals++
				appendTrain(verOut[si].cand, verOut[si].bx, verOut[si].by)
				arch.Insert(verOut[si].cand, verOut[si].bx, verOut[si].by, prop.sigma, prop.gradRefined)
			}
		}

		if onIter != nil {
			curElites := arch.Elites()
			best := baseCand
			if len(curElites) > 0 {
				best = BestCandidate(curElites)
			}
			onIter(HybridMAPElitesIterEvent[T]{
				Iteration:      iter,
				TotalIters:     cfg.Iterations,
				FilledCells:    len(curElites),
				Best:           best,
				SurrogateR2:    surrR2,
				SurrogateEvals: surrEvals,
				ExactEvals:     exactEvals,
			})
		}
	}

	arch.ExactEvals = exactEvals
	arch.RebuildSummary()

	allElites := arch.Elites()
	if len(allElites) == 0 {
		allElites = []Candidate[T]{baseCand}
	}
	AssignNSGA2Ranks(allElites)
	pareto := ParetoFront(allElites)
	if len(pareto) == 0 {
		pareto = []Candidate[T]{BestCandidate(allElites)}
	}

	return &HybridMAPElitesResult[T]{
		Archive:         arch,
		Baseline:        baseCand,
		Best:            BestCandidate(allElites),
		ParetoFront:     pareto,
		SurrogateEvals:  surrEvals,
		ExactEvals:      exactEvals,
		GradRefinements: gradRefinements,
		SurrogateR2:     surrR2,
	}, nil
}
