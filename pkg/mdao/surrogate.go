package mdao

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// RBFKernel selects the radial basis function kernel.
type RBFKernel uint8

const (
	RBFCubic RBFKernel = iota
	RBFThinPlate
	RBFMultiquadric
)

// RBFSurrogate implements an augmented polyharmonic radial basis function
// interpolator with a linear polynomial tail.
type RBFSurrogate struct {
	Kernel  RBFKernel
	Shape   float64 // Shape parameter c for multiquadric
	Centers [][]float64
	Weights []float64 // len(Centers) RBF weights
	Poly    []float64 // 1 + dim linear polynomial coefficients
	Dim     int
}

func validateSurrogateSamples(X [][]float64, Y []float64, minSamples int) (int, error) {
	n := len(X)
	if n < minSamples || len(Y) != n {
		return 0, errors.New("mdao: invalid surrogate training sample count")
	}
	dim := len(X[0])
	if dim == 0 {
		return 0, errors.New("mdao: zero-dimensional surrogate training samples")
	}
	for i := 0; i < n; i++ {
		if len(X[i]) != dim || math.IsNaN(Y[i]) || math.IsInf(Y[i], 0) {
			return 0, errors.New("mdao: inconsistent or non-finite surrogate training data")
		}
		for d := 0; d < dim; d++ {
			if math.IsNaN(X[i][d]) || math.IsInf(X[i][d], 0) {
				return 0, errors.New("mdao: non-finite surrogate feature coordinate")
			}
		}
	}
	return dim, nil
}

// FitRBF fits an RBF surrogate to training samples X (in [0,1]^D) and values Y.
func FitRBF(X [][]float64, Y []float64, kernel RBFKernel, reg float64) (*RBFSurrogate, error) {
	dim, err := validateSurrogateSamples(X, Y, 1)
	if err != nil {
		return nil, err
	}
	n := len(X)
	if reg <= 0 {
		reg = 1e-8
	}
	shape := 0.5
	m := n + 1 + dim
	A := math3d.NewDenseMat(m, m)
	rhs := make([]float64, m)

	for i := 0; i < n; i++ {
		rhs[i] = Y[i]
		for j := 0; j < n; j++ {
			v := evalRBFKernel(distEuclid(X[i], X[j]), kernel, shape)
			if i == j {
				v += reg
			}
			A.Set(i, j, v)
		}
		A.Set(i, n, 1.0)
		A.Set(n, i, 1.0)
		for d := 0; d < dim; d++ {
			A.Set(i, n+1+d, X[i][d])
			A.Set(n+1+d, i, X[i][d])
		}
	}
	// Tiny diagonal regularization on polynomial block for rank-deficient DOE edges.
	for i := n; i < m; i++ {
		A.Set(i, i, 1e-10)
	}

	sol, err := math3d.SolveLU(A, rhs)
	if err != nil {
		return nil, err
	}
	centers := make([][]float64, n)
	for i := range X {
		centers[i] = append([]float64(nil), X[i]...)
	}
	return &RBFSurrogate{
		Kernel:  kernel,
		Shape:   shape,
		Centers: centers,
		Weights: sol[:n],
		Poly:    sol[n:],
		Dim:     dim,
	}, nil
}

// Predict evaluates the RBF surrogate at query point u.
func (r *RBFSurrogate) Predict(u []float64) float64 {
	sum := r.Poly[0]
	for d := 0; d < r.Dim && d < len(u); d++ {
		sum += r.Poly[1+d] * u[d]
	}
	for i, c := range r.Centers {
		sum += r.Weights[i] * evalRBFKernel(distEuclid(u, c), r.Kernel, r.Shape)
	}
	return sum
}

func evalRBFKernel(r float64, k RBFKernel, shape float64) float64 {
	switch k {
	case RBFCubic:
		return r * r * r
	case RBFThinPlate:
		if r < 1e-12 {
			return 0
		}
		return r * r * math.Log(r)
	case RBFMultiquadric:
		return math.Sqrt(r*r + shape*shape)
	default:
		return r * r * r
	}
}

// KrigingKernel selects the Kriging spatial correlation kernel.
type KrigingKernel uint8

const (
	KernelMatern52 KrigingKernel = iota
	KernelGaussian
)

// KrigingSurrogate implements Ordinary Kriging (Gaussian Process regression)
// with anisotropic Matérn-5/2 or Gaussian correlation and Cholesky MLE fitting.
type KrigingSurrogate struct {
	Kernel KrigingKernel
	X      [][]float64
	Y      []float64
	Theta  []float64 // Inverse length-scales per dimension
	Nugget float64
	Mu     float64          // GLS mean estimate
	Sigma2 float64          // Process variance
	L      *math3d.DenseMat // Lower Cholesky factor of R
	Alpha  []float64        // R^{-1} (Y - 1*Mu)
	RInv1  []float64        // R^{-1} 1
	Den1   float64          // 1^T R^{-1} 1
	Dim    int
}

// FitKriging fits an Ordinary Kriging surrogate by maximizing the concentrated
// log-likelihood over anisotropic length-scales Theta.
func FitKriging(X [][]float64, Y []float64, kernel KrigingKernel, seed uint64) (*KrigingSurrogate, error) {
	dim, err := validateSurrogateSamples(X, Y, 2)
	if err != nil {
		return nil, err
	}
	nugget := 1e-6

	// Candidate theta grid + deterministic random search for fast, robust MLE.
	rng := rand.New(rand.NewPCG(seed+19, seed^0xcafebabe12345678))
	bestLL := math.Inf(-1)
	var bestModel *KrigingSurrogate

	tryTheta := func(theta []float64) {
		k, ll, err := buildKriging(X, Y, kernel, theta, nugget)
		if err == nil && !math.IsNaN(ll) && ll > bestLL {
			bestLL = ll
			bestModel = k
		}
	}

	for _, base := range []float64{0.3, 1.0, 2.5, 6.0, 12.0} {
		th := make([]float64, dim)
		for d := range th {
			th[d] = base
		}
		tryTheta(th)
	}
	for trial := 0; trial < 24; trial++ {
		th := make([]float64, dim)
		for d := range th {
			th[d] = math.Pow(10, -0.7+2.0*rng.Float64()) // [0.2, 20]
		}
		tryTheta(th)
	}
	if bestModel == nil {
		return nil, errors.New("mdao: Kriging Cholesky factorization failed for all candidate hyperparameters")
	}
	return bestModel, nil
}

func buildKriging(X [][]float64, Y []float64, kernel KrigingKernel, theta []float64, nugget float64) (*KrigingSurrogate, float64, error) {
	n := len(X)
	dim := len(X[0])
	R := math3d.NewDenseMat(n, n)
	for i := 0; i < n; i++ {
		R.Set(i, i, 1.0+nugget)
		for j := i + 1; j < n; j++ {
			c := krigingCorr(X[i], X[j], theta, kernel)
			R.Set(i, j, c)
			R.Set(j, i, c)
		}
	}
	L, err := math3d.Cholesky(R)
	if err != nil {
		return nil, math.Inf(-1), err
	}
	ones := make([]float64, n)
	for i := range ones {
		ones[i] = 1.0
	}
	rInv1, err := math3d.SolveCholesky(L, ones)
	if err != nil {
		return nil, math.Inf(-1), err
	}
	rInvY, err := math3d.SolveCholesky(L, Y)
	if err != nil {
		return nil, math.Inf(-1), err
	}
	den1 := 0.0
	numMu := 0.0
	for i := 0; i < n; i++ {
		den1 += rInv1[i]
		numMu += rInv1[i] * Y[i]
	}
	if den1 <= 1e-15 {
		return nil, math.Inf(-1), errors.New("singular Kriging GLS denominator")
	}
	mu := numMu / den1

	resid := make([]float64, n)
	for i := 0; i < n; i++ {
		resid[i] = Y[i] - mu
	}
	alpha, err := math3d.SolveCholesky(L, resid)
	if err != nil {
		return nil, math.Inf(-1), err
	}
	quad := 0.0
	for i := 0; i < n; i++ {
		quad += resid[i] * alpha[i]
	}
	sigma2 := math.Max(quad/float64(n), 1e-12)
	logDet := 0.0
	for i := 0; i < n; i++ {
		logDet += 2.0 * math.Log(L.At(i, i))
	}
	_ = rInvY
	ll := -0.5 * (float64(n)*math.Log(sigma2) + logDet)

	xc := make([][]float64, n)
	for i := range X {
		xc[i] = append([]float64(nil), X[i]...)
	}
	yc := append([]float64(nil), Y...)
	th := append([]float64(nil), theta...)

	return &KrigingSurrogate{
		Kernel: kernel,
		X:      xc,
		Y:      yc,
		Theta:  th,
		Nugget: nugget,
		Mu:     mu,
		Sigma2: sigma2,
		L:      L,
		Alpha:  alpha,
		RInv1:  rInv1,
		Den1:   den1,
		Dim:    dim,
	}, ll, nil
}

// Predict returns the Kriging posterior mean and standard deviation at u.
func (k *KrigingSurrogate) Predict(u []float64) (mean, std float64) {
	n := len(k.X)
	r := make([]float64, n)
	mean = k.Mu
	for i := 0; i < n; i++ {
		r[i] = krigingCorr(u, k.X[i], k.Theta, k.Kernel)
		mean += r[i] * k.Alpha[i]
	}
	rInvR, err := math3d.SolveCholesky(k.L, r)
	if err != nil {
		return mean, math.Sqrt(k.Sigma2)
	}
	rTRInvR := 0.0
	oneTRInvR := 0.0
	for i := 0; i < n; i++ {
		rTRInvR += r[i] * rInvR[i]
		oneTRInvR += rInvR[i]
	}
	uTerm := 1.0 - oneTRInvR
	mse := k.Sigma2 * math.Max(0, 1.0-rTRInvR+(uTerm*uTerm)/k.Den1)
	return mean, math.Sqrt(mse)
}

// LeaveOneOutR2 computes the leave-one-out cross-validation R^2 score.
func (k *KrigingSurrogate) LeaveOneOutR2() float64 {
	n := len(k.Y)
	meanY := arithMean(k.Y)
	ssTot := 0.0
	for _, y := range k.Y {
		d := y - meanY
		ssTot += d * d
	}
	if ssTot < 1e-18 {
		return 1.0
	}
	// Exact LOO residual via R^{-1} diagonal: e_i = alpha_i / (R^{-1})_{ii}.
	ssRes := 0.0
	e := make([]float64, n)
	for i := 0; i < n; i++ {
		for j := range e {
			e[j] = 0
		}
		e[i] = 1.0
		col, err := math3d.SolveCholesky(k.L, e)
		if err != nil || math.Abs(col[i]) < 1e-15 {
			continue
		}
		errI := k.Alpha[i] / col[i]
		ssRes += errI * errI
	}
	return 1.0 - ssRes/ssTot
}

func krigingCorr(a, b, theta []float64, kernel KrigingKernel) float64 {
	const sqrt5 = 2.2360679774997896
	prod := 1.0
	n := min(len(a), min(len(b), len(theta)))
	for d := 0; d < n; d++ {
		diff := math.Abs(a[d] - b[d])
		td := theta[d] * diff
		if kernel == KernelGaussian {
			prod *= math.Exp(-td * td)
		} else {
			// Matérn-5/2
			s := sqrt5 * td
			prod *= (1.0 + s + s*s/3.0) * math.Exp(-s)
		}
	}
	return prod
}

func distEuclid(a, b []float64) float64 {
	var sum float64
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		d := a[i] - b[i]
		sum += d * d
	}
	return math.Sqrt(sum)
}

// EGOConfig configures Surrogate-Assisted Efficient Global Optimization (EGO / EIC).
type EGOConfig struct {
	InitSamples int           // Initial DOE samples (default max(8, 4*dim))
	MaxEvals    int           // Total evaluation budget (init + infill)
	Kernel      KrigingKernel // Default KernelMatern52
	Seed        uint64
}

// OptimizeEGO runs Kriging-based Efficient Global Optimization with Constrained
// Expected Improvement (EIC = EI * prod P(g_j <= 0)) for hard constraints.
func OptimizeEGO(ctx context.Context, p *Problem, cfg EGOConfig) (OptResult, error) {
	dim, err := validateProblem(ctx, p)
	if err != nil {
		return OptResult{}, err
	}
	if cfg.InitSamples <= 0 {
		cfg.InitSamples = max(8, 4*dim)
	}
	if cfg.MaxEvals <= cfg.InitSamples {
		cfg.MaxEvals = cfg.InitSamples + 15
	}

	rng := rand.New(rand.NewPCG(cfg.Seed+31, cfg.Seed^0xdeadbeef01234567))
	initU := LatinHypercube(cfg.InitSamples, dim, cfg.Seed, 30)
	samples, err := p.EvaluateBatch(ctx, initU)
	if err != nil {
		return OptResult{}, err
	}
	evals := len(samples)
	feasible := countFeasible(samples)
	best := bestOf(samples)
	var history []float64
	history = append(history, best.ScalarFitness())

	for evals < cfg.MaxEvals {
		if err := ctx.Err(); err != nil {
			return OptResult{}, err
		}
		// Extract valid samples for objective and constraint Kriging models.
		var trainX [][]float64
		var trainY []float64
		nHard := 0
		for _, c := range p.Constraints {
			if c.Hard {
				nHard++
			}
		}
		trainG := make([][]float64, nHard)

		fBestFeas := math.Inf(1)
		for _, s := range samples {
			if s.Failed || len(s.Objectives) == 0 {
				continue
			}
			trainX = append(trainX, s.U)
			trainY = append(trainY, s.Objectives[0]+s.SoftPenalty)
			hIdx := 0
			for j, c := range p.Constraints {
				if c.Hard {
					trainG[hIdx] = append(trainG[hIdx], s.Constraints[j])
					hIdx++
				}
			}
			if s.Feasible && s.Objectives[0]+s.SoftPenalty < fBestFeas {
				fBestFeas = s.Objectives[0] + s.SoftPenalty
			}
		}
		if math.IsInf(fBestFeas, 1) {
			fBestFeas = best.ScalarFitness()
		}

		objModel, err := FitKriging(trainX, trainY, cfg.Kernel, cfg.Seed+uint64(evals))
		if err != nil {
			// Fallback to random exploration point if surrogate ill-conditioned.
			cand := make([]float64, dim)
			for d := range cand {
				cand[d] = rng.Float64()
			}
			res, err := p.Evaluate(ctx, cand)
			if err != nil {
				return OptResult{}, err
			}
			samples = append(samples, res)
			evals++
			if res.Feasible {
				feasible++
			}
			if res.Beats(best) {
				best = res
			}
			history = append(history, best.ScalarFitness())
			continue
		}

		var gModels []*KrigingSurrogate
		for h := 0; h < nHard; h++ {
			if gm, gErr := FitKriging(trainX, trainG[h], cfg.Kernel, cfg.Seed+uint64(evals*17+h)); gErr == nil {
				gModels = append(gModels, gm)
			}
		}

		// Maximize EIC over Sobol + local perturbations around best.
		candPool := SobolSequence(256, dim)
		for k := 0; k < 64; k++ {
			pt := make([]float64, dim)
			for d := range pt {
				pt[d] = clamp01(best.U[d] + 0.12*rng.NormFloat64())
			}
			candPool = append(candPool, pt)
		}

		bestCand := candPool[0]
		bestAcq := -1.0
		for _, u := range candPool {
			// Skip points virtually identical to existing samples.
			if minDistToSet(u, trainX) < 1e-4 {
				continue
			}
			mu, sd := objModel.Predict(u)
			ei := expectedImprovement(fBestFeas, mu, sd)
			pFeas := 1.0
			for _, gm := range gModels {
				gMu, gSd := gm.Predict(u)
				if gSd < 1e-12 {
					if gMu > 0 {
						pFeas = 0
					}
				} else {
					pFeas *= normalCDF(-gMu / gSd)
				}
			}
			acq := ei * pFeas
			if acq > bestAcq {
				bestAcq = acq
				bestCand = u
			}
		}

		res, err := p.Evaluate(ctx, bestCand)
		if err != nil {
			return OptResult{}, err
		}
		samples = append(samples, res)
		evals++
		if res.Feasible {
			feasible++
		}
		if res.Beats(best) {
			best = res
		}
		history = append(history, best.ScalarFitness())
		p.reportProgress("mdao.ego_kriging", "infill", evals, cfg.MaxEvals, best.ScalarFitness())
	}

	return OptResult{
		Algorithm:     "ego_kriging",
		Converged:     best.Feasible,
		Evaluations:   evals,
		FeasibleCount: feasible,
		Best:          best,
		History:       history,
		Seed:          cfg.Seed,
	}, nil
}

func expectedImprovement(fBest, mu, sigma float64) float64 {
	if sigma < 1e-12 {
		return math.Max(0, fBest-mu)
	}
	z := (fBest - mu) / sigma
	return (fBest-mu)*normalCDF(z) + sigma*normalPDF(z)
}

func normalPDF(z float64) float64 {
	return math.Exp(-0.5*z*z) / math.Sqrt(2*math.Pi)
}

func normalCDF(z float64) float64 {
	return 0.5 * math.Erfc(-z/math.Sqrt2)
}

func minDistToSet(u []float64, pts [][]float64) float64 {
	minD := math.Inf(1)
	for _, pt := range pts {
		d := distEuclid(u, pt)
		if d < minD {
			minD = d
		}
	}
	return minD
}
