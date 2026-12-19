package mdao

import (
	"context"
	"math"
	"math/rand/v2"
	"sort"
)

// NelderMeadConfig configures the Gao-Han adaptive Nelder-Mead simplex optimizer.
type NelderMeadConfig struct {
	MaxEvals int
	TolX     float64
	TolF     float64
	InitStep float64
	Seed     uint64
}

// OptimizeNelderMead runs Gao-Han (2012) dimension-adaptive Nelder-Mead simplex
// optimization starting from u0 in [0,1]^D.
func OptimizeNelderMead(ctx context.Context, p *Problem, u0 []float64, cfg NelderMeadConfig) (OptResult, error) {
	dim, err := validateProblem(ctx, p)
	if err != nil {
		return OptResult{}, err
	}
	if cfg.MaxEvals <= 0 {
		cfg.MaxEvals = 100 * dim
	}
	if cfg.TolX <= 0 {
		cfg.TolX = 1e-5
	}
	if cfg.TolF <= 0 {
		cfg.TolF = 1e-6
	}
	if cfg.InitStep <= 0 {
		cfg.InitStep = 0.15
	}
	if len(u0) != dim {
		u0 = make([]float64, dim)
		for i := range u0 {
			u0[i] = 0.5
		}
	}

	// Gao-Han (2012) adaptive parameters for dim >= 2; standard Nelder-Mead for dim == 1
	// (where 1 - 1/dim would otherwise be 0 and collapse the simplex on first shrink).
	dF := float64(dim)
	alpha := 1.0
	gamma, rho, sigma := 2.0, 0.5, 0.5
	if dim >= 2 {
		gamma = 1.0 + 2.0/dF
		rho = 0.75 - 1.0/(2.0*dF)
		sigma = 1.0 - 1.0/dF
	}

	initPts := make([][]float64, dim+1)
	initPts[0] = clampUnit(u0)
	for i := 0; i < dim; i++ {
		pt := append([]float64(nil), initPts[0]...)
		if pt[i]+cfg.InitStep <= 1.0 {
			pt[i] += cfg.InitStep
		} else {
			pt[i] = math.Max(0, pt[i]-cfg.InitStep)
		}
		initPts[i+1] = pt
	}

	simplex, err := p.EvaluateBatch(ctx, initPts)
	if err != nil {
		return OptResult{}, err
	}
	evals := len(simplex)
	feasibleCount := countFeasible(simplex)
	history := make([]float64, 0, min(cfg.MaxEvals, 128))

	sortSimplex := func() {
		for i := 1; i < len(simplex); i++ {
			cur := simplex[i]
			curF := cur.ScalarFitness()
			j := i - 1
			for j >= 0 && simplex[j].ScalarFitness() > curF {
				simplex[j+1] = simplex[j]
				j--
			}
			simplex[j+1] = cur
		}
	}
	sortSimplex()
	history = append(history, simplex[0].ScalarFitness())

	clampInPlace := func(v []float64) {
		for k, x := range v {
			if math.IsNaN(x) || x < 0 {
				v[k] = 0
			} else if x > 1 {
				v[k] = 1
			}
		}
	}

	centroid := make([]float64, dim)
	uRefl := make([]float64, dim)
	uTrial := make([]float64, dim)
	uClamped := make([]float64, dim)

	converged := false
	for evals < cfg.MaxEvals {
		if err := ctx.Err(); err != nil {
			return OptResult{}, err
		}
		sortSimplex()
		fBest := simplex[0].ScalarFitness()
		fWorst := simplex[dim].ScalarFitness()
		history = append(history, fBest)
		p.reportProgress("mdao.nelder_mead", "simplex", evals, cfg.MaxEvals, fBest)

		if math.Abs(fWorst-fBest) < cfg.TolF && simplexDiameter(simplex) < cfg.TolX {
			converged = true
			break
		}

		// Centroid of best dim vertices.
		clear(centroid)
		for i := 0; i < dim; i++ {
			u := simplex[i].U
			for k := 0; k < dim; k++ {
				centroid[k] += u[k]
			}
		}
		for k := 0; k < dim; k++ {
			centroid[k] /= dF
		}

		// Reflection.
		worstU := simplex[dim].U
		for k := 0; k < dim; k++ {
			uRefl[k] = centroid[k] + alpha*(centroid[k]-worstU[k])
		}
		copy(uClamped, uRefl)
		clampInPlace(uClamped)
		refl, err := p.Evaluate(ctx, uClamped)
		if err != nil {
			return OptResult{}, err
		}
		evals++
		if refl.Feasible {
			feasibleCount++
		}

		fRefl := refl.ScalarFitness()
		if fRefl < simplex[0].ScalarFitness() {
			// Expansion.
			for k := 0; k < dim; k++ {
				uTrial[k] = centroid[k] + gamma*(uRefl[k]-centroid[k])
			}
			clampInPlace(uTrial)
			expRes, err := p.Evaluate(ctx, uTrial)
			if err != nil {
				return OptResult{}, err
			}
			evals++
			if expRes.Feasible {
				feasibleCount++
			}
			if expRes.ScalarFitness() < fRefl {
				simplex[dim] = expRes
			} else {
				simplex[dim] = refl
			}
		} else if fRefl < simplex[dim-1].ScalarFitness() {
			simplex[dim] = refl
		} else {
			// Contraction (outside or inside).
			if fRefl < fWorst {
				for k := 0; k < dim; k++ {
					uTrial[k] = centroid[k] + rho*(uRefl[k]-centroid[k])
				}
			} else {
				for k := 0; k < dim; k++ {
					uTrial[k] = centroid[k] - rho*(centroid[k]-worstU[k])
				}
			}
			clampInPlace(uTrial)
			contRes, err := p.Evaluate(ctx, uTrial)
			if err != nil {
				return OptResult{}, err
			}
			evals++
			if contRes.Feasible {
				feasibleCount++
			}
			if contRes.ScalarFitness() < math.Min(fRefl, fWorst) {
				simplex[dim] = contRes
			} else {
				// Shrink toward best vertex.
				shrinkPts := make([][]float64, dim)
				for i := 1; i <= dim; i++ {
					pt := make([]float64, dim)
					for k := 0; k < dim; k++ {
						pt[k] = simplex[0].U[k] + sigma*(simplex[i].U[k]-simplex[0].U[k])
					}
					clampInPlace(pt)
					shrinkPts[i-1] = pt
				}
				shrunk, err := p.EvaluateBatch(ctx, shrinkPts)
				if err != nil {
					return OptResult{}, err
				}
				evals += len(shrunk)
				feasibleCount += countFeasible(shrunk)
				for i := 1; i <= dim; i++ {
					simplex[i] = shrunk[i-1]
				}
			}
		}
	}
	sortSimplex()
	return OptResult{
		Algorithm:     "nelder_mead",
		Converged:     converged,
		Evaluations:   evals,
		FeasibleCount: feasibleCount,
		Best:          simplex[0],
		History:       history,
		Seed:          cfg.Seed,
	}, nil
}

// PowellConfig configures Powell's conjugate direction method with Brent 1D line search.
type PowellConfig struct {
	MaxEvals int
	TolF     float64
	Seed     uint64
}

// OptimizePowell minimizes using Powell's direction-set method with bounded Brent
// 1D line searches inside [0,1]^D.
func OptimizePowell(ctx context.Context, p *Problem, u0 []float64, cfg PowellConfig) (OptResult, error) {
	dim, err := validateProblem(ctx, p)
	if err != nil {
		return OptResult{}, err
	}
	if cfg.MaxEvals <= 0 {
		cfg.MaxEvals = 120 * dim
	}
	if cfg.TolF <= 0 {
		cfg.TolF = 1e-6
	}
	if len(u0) != dim {
		u0 = make([]float64, dim)
		for i := range u0 {
			u0[i] = 0.5
		}
	}

	cur, err := p.Evaluate(ctx, clampUnit(u0))
	if err != nil {
		return OptResult{}, err
	}
	evals := 1
	feasible := 0
	if cur.Feasible {
		feasible = 1
	}

	dirs := make([][]float64, dim)
	for i := 0; i < dim; i++ {
		dirs[i] = make([]float64, dim)
		dirs[i][i] = 1.0
	}

	var history []float64
	converged := false

	for evals < cfg.MaxEvals {
		if err := ctx.Err(); err != nil {
			return OptResult{}, err
		}
		startU := append([]float64(nil), cur.U...)
		startF := cur.ScalarFitness()
		history = append(history, startF)
		p.reportProgress("mdao.powell", "conjugate_dirs", evals, cfg.MaxEvals, startF)

		bestDec := 0.0
		bestDirIdx := 0

		for i := 0; i < dim && evals < cfg.MaxEvals; i++ {
			prevF := cur.ScalarFitness()
			next, nEvals, nFeas, err := brentLineSearch(ctx, p, cur, dirs[i], cfg.MaxEvals-evals)
			if err != nil {
				return OptResult{}, err
			}
			evals += nEvals
			feasible += nFeas
			if next.ScalarFitness() < prevF {
				dec := prevF - next.ScalarFitness()
				if dec > bestDec {
					bestDec = dec
					bestDirIdx = i
				}
				cur = next
			}
		}

		if math.Abs(startF-cur.ScalarFitness()) < cfg.TolF {
			converged = true
			break
		}

		// Extrapolated direction.
		newDir := make([]float64, dim)
		normSq := 0.0
		for k := 0; k < dim; k++ {
			newDir[k] = cur.U[k] - startU[k]
			normSq += newDir[k] * newDir[k]
		}
		if normSq > 1e-14 && evals < cfg.MaxEvals {
			invNorm := 1.0 / math.Sqrt(normSq)
			for k := 0; k < dim; k++ {
				newDir[k] *= invNorm
			}
			next, nEvals, nFeas, err := brentLineSearch(ctx, p, cur, newDir, cfg.MaxEvals-evals)
			if err != nil {
				return OptResult{}, err
			}
			evals += nEvals
			feasible += nFeas
			if next.ScalarFitness() < cur.ScalarFitness() {
				cur = next
				dirs[bestDirIdx] = newDir
			}
		}
	}

	return OptResult{
		Algorithm:     "powell",
		Converged:     converged,
		Evaluations:   evals,
		FeasibleCount: feasible,
		Best:          cur,
		History:       history,
		Seed:          cfg.Seed,
	}, nil
}

// brentLineSearch performs golden-section/Brent 1D minimization along ray cur.U + t*dir
// clamped to [0,1]^D.
func brentLineSearch(ctx context.Context, p *Problem, cur EvalResult, dir []float64, budget int) (EvalResult, int, int, error) {
	tMin, tMax := boxRayInterval(cur.U, dir)
	if tMax-tMin < 1e-9 || budget <= 0 {
		return cur, 0, 0, nil
	}
	const phi = 0.3819660112501051 // (3 - sqrt(5))/2
	a, b := tMin, tMax
	x := 0.0
	fx := cur.ScalarFitness()
	best := cur
	evals, feas := 0, 0

	evalAt := func(t float64) (EvalResult, error) {
		u := make([]float64, len(cur.U))
		for k := range u {
			u[k] = cur.U[k] + t*dir[k]
		}
		r, err := p.Evaluate(ctx, clampUnit(u))
		if err != nil {
			return EvalResult{}, err
		}
		evals++
		if r.Feasible {
			feas++
		}
		if r.ScalarFitness() < best.ScalarFitness() {
			best = r
		}
		return r, nil
	}

	maxSteps := min(18, budget)
	for step := 0; step < maxSteps && (b-a) > 1e-4; step++ {
		var t float64
		if (b - x) > (x - a) {
			t = x + phi*(b-x)
		} else {
			t = x - phi*(x-a)
		}
		r, err := evalAt(t)
		if err != nil {
			return best, evals, feas, err
		}
		ft := r.ScalarFitness()
		if ft < fx {
			if t >= x {
				a = x
			} else {
				b = x
			}
			x, fx = t, ft
		} else {
			if t < x {
				a = t
			} else {
				b = t
			}
		}
	}
	return best, evals, feas, nil
}

func boxRayInterval(u, dir []float64) (float64, float64) {
	tMin, tMax := -1e9, 1e9
	for k := range u {
		d := dir[k]
		if math.Abs(d) < 1e-12 {
			continue
		}
		t0 := (0.0 - u[k]) / d
		t1 := (1.0 - u[k]) / d
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		if t0 > tMin {
			tMin = t0
		}
		if t1 < tMax {
			tMax = t1
		}
	}
	return tMin, tMax
}

// DEConfig configures Differential Evolution (DE/rand/1/bin or JADE adaptive).
type DEConfig struct {
	PopSize  int
	MaxEvals int
	F        float64 // Mutation scale (default 0.7)
	CR       float64 // Crossover rate (default 0.9)
	JADE     bool    // Enable JADE adaptive F/CR + current-to-pbest/1
	Seed     uint64
}

// OptimizeDE runs Differential Evolution (DE/rand/1/bin or JADE) with Deb's
// feasibility-first selection and parallel generation evaluation.
func OptimizeDE(ctx context.Context, p *Problem, cfg DEConfig) (OptResult, error) {
	dim, err := validateProblem(ctx, p)
	if err != nil {
		return OptResult{}, err
	}
	if cfg.PopSize <= 0 {
		cfg.PopSize = max(12, 8*dim)
	} else if cfg.PopSize < 4 {
		cfg.PopSize = 4
	}
	if cfg.MaxEvals <= 0 {
		cfg.MaxEvals = 10 * cfg.PopSize
	}
	if cfg.F <= 0 {
		cfg.F = 0.7
	}
	if cfg.CR <= 0 {
		cfg.CR = 0.9
	}

	rng := rand.New(rand.NewPCG(cfg.Seed+1, cfg.Seed^0xa5a5a5a55a5a5a5a))
	initU := LatinHypercube(cfg.PopSize, dim, cfg.Seed, 20)
	pop, err := p.EvaluateBatch(ctx, initU)
	if err != nil {
		return OptResult{}, err
	}
	evals := len(pop)
	feasible := countFeasible(pop)

	best := bestOf(pop)
	var history []float64
	history = append(history, best.ScalarFitness())

	muF, muCR := cfg.F, cfg.CR
	for evals < cfg.MaxEvals {
		if err := ctx.Err(); err != nil {
			return OptResult{}, err
		}
		// Sort indices for JADE pbest selection.
		order := make([]int, len(pop))
		for i := range order {
			order[i] = i
		}
		sort.Slice(order, func(i, j int) bool {
			return pop[order[i]].Beats(pop[order[j]])
		})
		pTop := max(2, len(pop)/5)

		trialsU := make([][]float64, len(pop))
		fVals := make([]float64, len(pop))
		crVals := make([]float64, len(pop))

		for i := range pop {
			r1 := pickDistinct(rng, len(pop), i, -1, -1)
			r2 := pickDistinct(rng, len(pop), i, r1, -1)
			r3 := pickDistinct(rng, len(pop), i, r1, r2)

			fi, cri := cfg.F, cfg.CR
			if cfg.JADE {
				fi = math.Min(1.0, math.Max(0.1, muF+0.1*rng.NormFloat64()))
				cri = math.Min(1.0, math.Max(0.05, muCR+0.1*rng.NormFloat64()))
			}
			fVals[i], crVals[i] = fi, cri

			jRand := rng.IntN(dim)
			trial := make([]float64, dim)
			pbestIdx := order[rng.IntN(pTop)]
			for d := 0; d < dim; d++ {
				if d == jRand || rng.Float64() < cri {
					var v float64
					if cfg.JADE {
						v = pop[i].U[d] + fi*(pop[pbestIdx].U[d]-pop[i].U[d]) + fi*(pop[r1].U[d]-pop[r2].U[d])
					} else {
						v = pop[r1].U[d] + fi*(pop[r2].U[d]-pop[r3].U[d])
					}
					trial[d] = reflectUnit(v)
				} else {
					trial[d] = pop[i].U[d]
				}
			}
			trialsU[i] = trial
		}

		// Trim final generation to exact MaxEvals budget.
		if rem := cfg.MaxEvals - evals; rem < len(trialsU) {
			trialsU = trialsU[:rem]
		}
		trials, err := p.EvaluateBatch(ctx, trialsU)
		if err != nil {
			return OptResult{}, err
		}
		evals += len(trials)
		feasible += countFeasible(trials)

		var succF, succCR []float64
		for i, tr := range trials {
			if tr.Beats(pop[i]) {
				pop[i] = tr
				succF = append(succF, fVals[i])
				succCR = append(succCR, crVals[i])
				if tr.Beats(best) {
					best = tr
				}
			}
		}
		if cfg.JADE && len(succF) > 0 {
			muF = 0.9*muF + 0.1*lehmerMean(succF)
			muCR = 0.9*muCR + 0.1*arithMean(succCR)
		}
		history = append(history, best.ScalarFitness())
		alg := "de"
		if cfg.JADE {
			alg = "jade"
		}
		p.reportProgress("mdao."+alg, "generation", evals, cfg.MaxEvals, best.ScalarFitness())
	}

	alg := "de"
	if cfg.JADE {
		alg = "jade"
	}
	return OptResult{
		Algorithm:     alg,
		Converged:     best.Feasible,
		Evaluations:   evals,
		FeasibleCount: feasible,
		Best:          best,
		History:       history,
		Seed:          cfg.Seed,
	}, nil
}

// NSGA2Config configures the NSGA-II multi-objective evolutionary optimizer.
type NSGA2Config struct {
	PopSize  int
	MaxEvals int
	EtaC     float64 // SBX distribution index (default 15)
	EtaM     float64 // Polynomial mutation index (default 20)
	Seed     uint64
}

// OptimizeNSGA2 runs NSGA-II (fast non-dominated sorting, crowding distance, SBX,
// polynomial mutation, constrained dominance) and returns the non-dominated Pareto front.
func OptimizeNSGA2(ctx context.Context, p *Problem, cfg NSGA2Config) (OptResult, error) {
	dim, err := validateProblem(ctx, p)
	if err != nil {
		return OptResult{}, err
	}
	if cfg.PopSize <= 0 {
		cfg.PopSize = max(20, 8*dim)
	}
	if cfg.PopSize%2 != 0 {
		cfg.PopSize++
	}
	if cfg.MaxEvals <= 0 {
		cfg.MaxEvals = 10 * cfg.PopSize
	}
	if cfg.EtaC <= 0 {
		cfg.EtaC = 15.0
	}
	if cfg.EtaM <= 0 {
		cfg.EtaM = 20.0
	}

	rng := rand.New(rand.NewPCG(cfg.Seed+7, cfg.Seed^0x517cc1b727220a95))
	initU := LatinHypercube(cfg.PopSize, dim, cfg.Seed, 20)
	pop, err := p.EvaluateBatch(ctx, initU)
	if err != nil {
		return OptResult{}, err
	}
	evals := len(pop)
	feasible := countFeasible(pop)

	for evals < cfg.MaxEvals {
		if err := ctx.Err(); err != nil {
			return OptResult{}, err
		}
		ranks, crowd := nsga2RankAndCrowd(pop)
		offU := make([][]float64, 0, cfg.PopSize)
		for len(offU) < cfg.PopSize {
			p1 := tournamentSelect(rng, len(pop), ranks, crowd)
			p2 := tournamentSelect(rng, len(pop), ranks, crowd)
			c1, c2 := sbxCrossover(rng, pop[p1].U, pop[p2].U, cfg.EtaC)
			polyMutate(rng, c1, cfg.EtaM, 1.0/float64(dim))
			polyMutate(rng, c2, cfg.EtaM, 1.0/float64(dim))
			offU = append(offU, c1, c2)
		}
		if rem := cfg.MaxEvals - evals; rem < len(offU) {
			offU = offU[:rem]
		}
		off, err := p.EvaluateBatch(ctx, offU)
		if err != nil {
			return OptResult{}, err
		}
		evals += len(off)
		feasible += countFeasible(off)

		combined := append(append([]EvalResult(nil), pop...), off...)
		pop = nsga2EnvironmentalSelect(combined, cfg.PopSize)
		p.reportProgress("mdao.nsga2", "generation", evals, cfg.MaxEvals, bestOf(pop).ScalarFitness())
	}

	fronts := fastNonDominatedSort(pop)
	pareto := make([]EvalResult, 0, len(fronts[0]))
	for _, idx := range fronts[0] {
		pareto = append(pareto, pop[idx])
	}
	best := KneePoint(pareto, nil)
	return OptResult{
		Algorithm:     "nsga2",
		Converged:     len(pareto) > 0 && best.Feasible,
		Evaluations:   evals,
		FeasibleCount: feasible,
		Best:          best,
		Pareto:        pareto,
		Seed:          cfg.Seed,
	}, nil
}

// KneePoint selects the Pareto-optimal design minimizing weighted Euclidean
// distance to the normalized utopia point (TOPSIS knee point).
func KneePoint(pareto []EvalResult, weights []float64) EvalResult {
	if len(pareto) == 0 {
		return EvalResult{}
	}
	if len(pareto) == 1 {
		return pareto[0]
	}
	m := len(pareto[0].Objectives)
	minObj := make([]float64, m)
	maxObj := make([]float64, m)
	for j := 0; j < m; j++ {
		minObj[j] = math.Inf(1)
		maxObj[j] = math.Inf(-1)
	}
	for _, r := range pareto {
		for j := 0; j < m; j++ {
			if r.Objectives[j] < minObj[j] {
				minObj[j] = r.Objectives[j]
			}
			if r.Objectives[j] > maxObj[j] {
				maxObj[j] = r.Objectives[j]
			}
		}
	}
	bestIdx := 0
	bestDist := math.Inf(1)
	for i, r := range pareto {
		dist := 0.0
		for j := 0; j < m; j++ {
			span := maxObj[j] - minObj[j]
			if span < 1e-12 {
				span = 1.0
			}
			w := 1.0
			if j < len(weights) && weights[j] > 0 {
				w = weights[j]
			}
			norm := (r.Objectives[j] - minObj[j]) / span
			dist += w * norm * norm
		}
		if dist < bestDist {
			bestDist = dist
			bestIdx = i
		}
	}
	return pareto[bestIdx]
}

func fastNonDominatedSort(pop []EvalResult) [][]int {
	n := len(pop)
	domSet := make([][]int, n)
	domCount := make([]int, n)
	var fronts [][]int
	var f0 []int

	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if i == j {
				continue
			}
			if pop[i].Dominates(pop[j]) {
				domSet[i] = append(domSet[i], j)
			} else if pop[j].Dominates(pop[i]) {
				domCount[i]++
			}
		}
		if domCount[i] == 0 {
			f0 = append(f0, i)
		}
	}
	if len(f0) == 0 && n > 0 {
		f0 = append(f0, 0)
	}
	fronts = append(fronts, f0)

	for fi := 0; fi < len(fronts); fi++ {
		var next []int
		for _, pIdx := range fronts[fi] {
			for _, qIdx := range domSet[pIdx] {
				domCount[qIdx]--
				if domCount[qIdx] == 0 {
					next = append(next, qIdx)
				}
			}
		}
		if len(next) > 0 {
			fronts = append(fronts, next)
		}
	}
	return fronts
}

func crowdingDistance(pop []EvalResult, front []int) map[int]float64 {
	dist := make(map[int]float64, len(front))
	if len(front) <= 2 {
		for _, idx := range front {
			dist[idx] = math.Inf(1)
		}
		return dist
	}
	m := len(pop[front[0]].Objectives)
	order := append([]int(nil), front...)
	for obj := 0; obj < m; obj++ {
		sort.Slice(order, func(i, j int) bool {
			return pop[order[i]].Objectives[obj] < pop[order[j]].Objectives[obj]
		})
		dist[order[0]] = math.Inf(1)
		dist[order[len(order)-1]] = math.Inf(1)
		span := pop[order[len(order)-1]].Objectives[obj] - pop[order[0]].Objectives[obj]
		if span < 1e-12 {
			continue
		}
		for i := 1; i < len(order)-1; i++ {
			if !math.IsInf(dist[order[i]], 1) {
				dist[order[i]] += (pop[order[i+1]].Objectives[obj] - pop[order[i-1]].Objectives[obj]) / span
			}
		}
	}
	return dist
}

func nsga2RankAndCrowd(pop []EvalResult) ([]int, []float64) {
	fronts := fastNonDominatedSort(pop)
	ranks := make([]int, len(pop))
	crowd := make([]float64, len(pop))
	for r, f := range fronts {
		cd := crowdingDistance(pop, f)
		for _, idx := range f {
			ranks[idx] = r
			crowd[idx] = cd[idx]
		}
	}
	return ranks, crowd
}

func nsga2EnvironmentalSelect(combined []EvalResult, target int) []EvalResult {
	fronts := fastNonDominatedSort(combined)
	next := make([]EvalResult, 0, target)
	for _, f := range fronts {
		if len(next)+len(f) <= target {
			for _, idx := range f {
				next = append(next, combined[idx])
			}
		} else {
			cd := crowdingDistance(combined, f)
			order := append([]int(nil), f...)
			sort.Slice(order, func(i, j int) bool {
				return cd[order[i]] > cd[order[j]]
			})
			for i := 0; len(next) < target && i < len(order); i++ {
				next = append(next, combined[order[i]])
			}
			break
		}
	}
	return next
}

func tournamentSelect(rng *rand.Rand, n int, ranks []int, crowd []float64) int {
	a, b := rng.IntN(n), rng.IntN(n)
	if ranks[a] < ranks[b] {
		return a
	}
	if ranks[b] < ranks[a] {
		return b
	}
	if crowd[a] >= crowd[b] {
		return a
	}
	return b
}

func sbxCrossover(rng *rand.Rand, p1, p2 []float64, eta float64) ([]float64, []float64) {
	dim := len(p1)
	c1 := append([]float64(nil), p1...)
	c2 := append([]float64(nil), p2...)
	if rng.Float64() > 0.9 {
		return c1, c2
	}
	for d := 0; d < dim; d++ {
		if rng.Float64() > 0.5 || math.Abs(p1[d]-p2[d]) < 1e-12 {
			continue
		}
		u := rng.Float64()
		var beta float64
		if u <= 0.5 {
			beta = math.Pow(2.0*u, 1.0/(eta+1.0))
		} else {
			beta = math.Pow(1.0/(2.0*(1.0-u)), 1.0/(eta+1.0))
		}
		c1[d] = clamp01(0.5 * ((1+beta)*p1[d] + (1-beta)*p2[d]))
		c2[d] = clamp01(0.5 * ((1-beta)*p1[d] + (1+beta)*p2[d]))
	}
	return c1, c2
}

func polyMutate(rng *rand.Rand, u []float64, eta, prob float64) {
	for d := range u {
		if rng.Float64() > prob {
			continue
		}
		r := rng.Float64()
		var delta float64
		if r < 0.5 {
			delta = math.Pow(2.0*r, 1.0/(eta+1.0)) - 1.0
		} else {
			delta = 1.0 - math.Pow(2.0*(1.0-r), 1.0/(eta+1.0))
		}
		u[d] = clamp01(u[d] + delta)
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampUnit(u []float64) []float64 {
	out := make([]float64, len(u))
	for i, v := range u {
		out[i] = clamp01(v)
	}
	return out
}

func reflectUnit(v float64) float64 {
	if v < 0 {
		v = -v
	}
	if v > 1 {
		v = 2.0 - v
	}
	return clamp01(v)
}

func pickDistinct(rng *rand.Rand, n, a, b, c int) int {
	if n <= 1 {
		return 0
	}
	for tries := 0; tries < 64; tries++ {
		idx := rng.IntN(n)
		if idx != a && idx != b && idx != c {
			return idx
		}
	}
	for step := 1; step < n; step++ {
		idx := (a + step) % n
		if idx != b && idx != c {
			return idx
		}
	}
	return (a + 1) % n
}

func countFeasible(rs []EvalResult) int {
	c := 0
	for _, r := range rs {
		if r.Feasible {
			c++
		}
	}
	return c
}

func bestOf(rs []EvalResult) EvalResult {
	if len(rs) == 0 {
		return EvalResult{}
	}
	best := rs[0]
	for _, r := range rs[1:] {
		if r.Beats(best) {
			best = r
		}
	}
	return best
}

func simplexDiameter(simplex []EvalResult) float64 {
	maxD := 0.0
	for i := 1; i < len(simplex); i++ {
		var d float64
		for k := range simplex[0].U {
			diff := simplex[i].U[k] - simplex[0].U[k]
			d += diff * diff
		}
		if d > maxD {
			maxD = d
		}
	}
	return math.Sqrt(maxD)
}

func lehmerMean(vals []float64) float64 {
	var num, den float64
	for _, v := range vals {
		num += v * v
		den += v
	}
	if den <= 1e-12 {
		return 0.5
	}
	return num / den
}

func arithMean(vals []float64) float64 {
	var sum float64
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}
