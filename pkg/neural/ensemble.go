// Package neural implements a compact, deterministic 5-MLP deep ensemble
// surrogate in pure Go (forward pass + Adam backpropagation, SiLU/Tanh
// activations, z-score normalization, and JSON weight checkpoints) for
// online surrogate-assisted evolutionary optimization.
//
// It outputs both multi-objective mean predictions mu(x) and epistemic
// ensemble standard deviation sigma(x), enabling 10x candidate oversampling
// with Upper/Lower Confidence Bound (UCB/LCB) screening before exact physics
// solver evaluation.
package neural

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"math"
	"math/rand"
)

// Config configures a deep ensemble of MLPs.
type Config struct {
	InputDim     int     `json:"input_dim"`
	OutputDim    int     `json:"output_dim"`
	HiddenDims   []int   `json:"hidden_dims"`   // Default [24, 24]
	EnsembleSize int     `json:"ensemble_size"` // Default 5
	Activation   string  `json:"activation"`    // "silu" or "tanh" (default "silu")
	LearningRate float64 `json:"learning_rate"` // Default 0.01
	WeightDecay  float64 `json:"weight_decay"`  // L2 regularization (default 1e-4)
	Seed         int64   `json:"seed"`
}

// Normalized fills zero fields with sensible defaults.
func (c Config) Normalized() Config {
	if c.InputDim < 1 {
		c.InputDim = 1
	}
	if c.OutputDim < 1 {
		c.OutputDim = 1
	}
	if len(c.HiddenDims) == 0 {
		c.HiddenDims = []int{24, 24}
	}
	if c.EnsembleSize < 1 {
		c.EnsembleSize = 5
	}
	if c.Activation == "" {
		c.Activation = "silu"
	}
	if c.LearningRate <= 0 {
		c.LearningRate = 0.01
	}
	if c.WeightDecay < 0 {
		c.WeightDecay = 0
	}
	if c.Seed == 0 {
		c.Seed = 42
	}
	return c
}

// TrainMetrics reports ensemble fit quality after online training.
type TrainMetrics struct {
	R2      float64 `json:"r2"`
	MAE     float64 `json:"mae"`
	RMSE    float64 `json:"rmse"`
	Samples int     `json:"samples"`
	Epochs  int     `json:"epochs"`
}

// Layer is one dense affine layer with Adam optimizer state.
type Layer struct {
	InDim  int       `json:"in_dim"`
	OutDim int       `json:"out_dim"`
	W      []float64 `json:"w"` // Row-major [out * in]
	B      []float64 `json:"b"` // [out]

	// Adam moments (omitted from checkpoint JSON to keep checkpoints compact)
	mW []float64
	vW []float64
	mB []float64
	vB []float64
}

func newLayer(inDim, outDim int, rng *rand.Rand) Layer {
	// He/Xavier scaled initialization
	scale := math.Sqrt(2.0 / float64(inDim+outDim))
	w := make([]float64, outDim*inDim)
	for i := range w {
		w[i] = rng.NormFloat64() * scale
	}
	b := make([]float64, outDim)
	return Layer{
		InDim:  inDim,
		OutDim: outDim,
		W:      w,
		B:      b,
		mW:     make([]float64, len(w)),
		vW:     make([]float64, len(w)),
		mB:     make([]float64, len(b)),
		vB:     make([]float64, len(b)),
	}
}

func (l *Layer) ensureAdamState() {
	if len(l.mW) != len(l.W) {
		l.mW = make([]float64, len(l.W))
		l.vW = make([]float64, len(l.W))
	}
	if len(l.mB) != len(l.B) {
		l.mB = make([]float64, len(l.B))
		l.vB = make([]float64, len(l.B))
	}
}

// MLP is a single feed-forward neural network in the ensemble.
type MLP struct {
	Layers     []Layer `json:"layers"`
	Activation string  `json:"activation"`
	Step       int     `json:"step"`
}

func newMLP(dims []int, activation string, seed int64) *MLP {
	rng := rand.New(rand.NewSource(seed))
	layers := make([]Layer, len(dims)-1)
	for i := 0; i < len(dims)-1; i++ {
		layers[i] = newLayer(dims[i], dims[i+1], rng)
	}
	return &MLP{
		Layers:     layers,
		Activation: activation,
	}
}

func actForward(z float64, act string) float64 {
	switch act {
	case "tanh":
		return math.Tanh(z)
	case "gelu":
		return 0.5 * z * (1.0 + math.Erf(z/math.Sqrt2))
	case "relu":
		if z > 0 {
			return z
		}
		return 0
	default:
		// SiLU: z * sigmoid(z)
		if z < -30 {
			return 0
		}
		if z > 30 {
			return z
		}
		sig := 1.0 / (1.0 + math.Exp(-z))
		return z * sig
	}
}

func actDeriv(z float64, act string) float64 {
	switch act {
	case "tanh":
		t := math.Tanh(z)
		return 1.0 - t*t
	case "gelu":
		cdf := 0.5 * (1.0 + math.Erf(z/math.Sqrt2))
		pdf := math.Exp(-0.5*z*z) / math.Sqrt(2.0*math.Pi)
		return cdf + z*pdf
	case "relu":
		if z > 0 {
			return 1.0
		}
		return 0.0
	default:
		// d/dz [z * sig(z)] = sig(z) * (1 + z * (1 - sig(z)))
		if z < -30 {
			return 0
		}
		if z > 30 {
			return 1
		}
		sig := 1.0 / (1.0 + math.Exp(-z))
		return sig * (1.0 + z*(1.0-sig))
	}
}

func (m *MLP) forward(x []float64) (preActs [][]float64, acts [][]float64) {
	nL := len(m.Layers)
	preActs = make([][]float64, nL)
	acts = make([][]float64, nL+1)
	acts[0] = x

	cur := x
	for li := 0; li < nL; li++ {
		l := &m.Layers[li]
		z := make([]float64, l.OutDim)
		a := make([]float64, l.OutDim)
		isLast := li == nL-1
		for o := 0; o < l.OutDim; o++ {
			sum := l.B[o]
			row := l.W[o*l.InDim : (o+1)*l.InDim]
			for i := 0; i < l.InDim; i++ {
				sum += row[i] * cur[i]
			}
			z[o] = sum
			if isLast {
				a[o] = sum
			} else {
				a[o] = actForward(sum, m.Activation)
			}
		}
		preActs[li] = z
		acts[li+1] = a
		cur = a
	}
	return preActs, acts
}

func (m *MLP) predictNorm(x []float64) []float64 {
	_, acts := m.forward(x)
	return acts[len(acts)-1]
}

// backwardInput propagates an upstream gradient dOutNorm (len == outputDim)
// back to the normalized input dXNorm (len == inputDim).
func (m *MLP) backwardInput(preActs [][]float64, dOutNorm []float64) []float64 {
	nL := len(m.Layers)
	delta := append([]float64(nil), dOutNorm...)
	for li := nL - 1; li >= 0; li-- {
		l := &m.Layers[li]
		prevDelta := make([]float64, l.InDim)
		for o := 0; o < l.OutDim; o++ {
			d := delta[o]
			if d == 0 {
				continue
			}
			rowOff := o * l.InDim
			for i := 0; i < l.InDim; i++ {
				prevDelta[i] += l.W[rowOff+i] * d
			}
		}
		if li > 0 {
			prevZ := preActs[li-1]
			for i := range prevDelta {
				prevDelta[i] *= actDeriv(prevZ[i], m.Activation)
			}
		}
		delta = prevDelta
	}
	return delta
}

// trainBatch performs one Adam update step on a batch of normalized (x, y) pairs.
func (m *MLP) trainBatch(xs, ys [][]float64, lr, weightDecay float64) {
	if len(xs) == 0 {
		return
	}
	nL := len(m.Layers)
	gW := make([][]float64, nL)
	gB := make([][]float64, nL)
	for li := 0; li < nL; li++ {
		m.Layers[li].ensureAdamState()
		gW[li] = make([]float64, len(m.Layers[li].W))
		gB[li] = make([]float64, len(m.Layers[li].B))
	}

	invN := 1.0 / float64(len(xs))
	for s := range xs {
		preActs, acts := m.forward(xs[s])
		yPred := acts[nL]
		yTrue := ys[s]

		// dL/dz for MSE loss: 2/N * (yPred - yTrue)
		delta := make([]float64, len(yPred))
		for o := range yPred {
			delta[o] = 2.0 * invN * (yPred[o] - yTrue[o])
		}

		for li := nL - 1; li >= 0; li-- {
			l := &m.Layers[li]
			inAct := acts[li]
			for o := 0; o < l.OutDim; o++ {
				d := delta[o]
				gB[li][o] += d
				rowOff := o * l.InDim
				for i := 0; i < l.InDim; i++ {
					gW[li][rowOff+i] += d * inAct[i]
				}
			}
			if li > 0 {
				prevDelta := make([]float64, l.InDim)
				for o := 0; o < l.OutDim; o++ {
					d := delta[o]
					rowOff := o * l.InDim
					for i := 0; i < l.InDim; i++ {
						prevDelta[i] += l.W[rowOff+i] * d
					}
				}
				prevZ := preActs[li-1]
				for i := range prevDelta {
					prevDelta[i] *= actDeriv(prevZ[i], m.Activation)
				}
				delta = prevDelta
			}
		}
	}

	// Adam parameter update
	const (
		beta1 = 0.9
		beta2 = 0.999
		eps   = 1e-8
	)
	m.Step++
	bc1 := 1.0 - math.Pow(beta1, float64(m.Step))
	bc2 := 1.0 - math.Pow(beta2, float64(m.Step))

	for li := 0; li < nL; li++ {
		l := &m.Layers[li]
		for k := range l.W {
			g := gW[li][k] + weightDecay*l.W[k]
			l.mW[k] = beta1*l.mW[k] + (1.0-beta1)*g
			l.vW[k] = beta2*l.vW[k] + (1.0-beta2)*g*g
			mHat := l.mW[k] / bc1
			vHat := l.vW[k] / bc2
			l.W[k] -= lr * mHat / (math.Sqrt(vHat) + eps)
		}
		for k := range l.B {
			g := gB[li][k]
			l.mB[k] = beta1*l.mB[k] + (1.0-beta1)*g
			l.vB[k] = beta2*l.vB[k] + (1.0-beta2)*g*g
			mHat := l.mB[k] / bc1
			vHat := l.vB[k] / bc2
			l.B[k] -= lr * mHat / (math.Sqrt(vHat) + eps)
		}
	}
}

// Ensemble is a deep ensemble of M independent MLPs providing mean and epistemic std.
type Ensemble struct {
	Cfg            Config    `json:"cfg"`
	Models         []*MLP    `json:"models"`
	InMean         []float64 `json:"in_mean"`
	InStd          []float64 `json:"in_std"`
	OutMean        []float64 `json:"out_mean"`
	OutStd         []float64 `json:"out_std"`
	TrainedSamples int       `json:"trained_samples"`
	LastR2         float64   `json:"last_r2"`
	LastMAE        float64   `json:"last_mae"`
}

// NewEnsemble initializes a fresh deterministic deep ensemble.
func NewEnsemble(cfg Config) *Ensemble {
	cfg = cfg.Normalized()
	dims := make([]int, 0, len(cfg.HiddenDims)+2)
	dims = append(dims, cfg.InputDim)
	dims = append(dims, cfg.HiddenDims...)
	dims = append(dims, cfg.OutputDim)

	models := make([]*MLP, cfg.EnsembleSize)
	for i := 0; i < cfg.EnsembleSize; i++ {
		models[i] = newMLP(dims, cfg.Activation, cfg.Seed+int64(i+1)*7919)
	}
	inStd := make([]float64, cfg.InputDim)
	for i := range inStd {
		inStd[i] = 1.0
	}
	outStd := make([]float64, cfg.OutputDim)
	for i := range outStd {
		outStd[i] = 1.0
	}
	return &Ensemble{
		Cfg:     cfg,
		Models:  models,
		InMean:  make([]float64, cfg.InputDim),
		InStd:   inStd,
		OutMean: make([]float64, cfg.OutputDim),
		OutStd:  outStd,
	}
}

// ParameterCount returns total trainable weights and biases across all ensemble members.
func (e *Ensemble) ParameterCount() int {
	total := 0
	for _, m := range e.Models {
		for _, l := range m.Layers {
			total += len(l.W) + len(l.B)
		}
	}
	return total
}

// Fit trains all ensemble members on (xs, ys) for the given number of epochs.
func (e *Ensemble) Fit(xs, ys [][]float64, epochs int) (TrainMetrics, error) {
	n := len(xs)
	if n == 0 || len(ys) != n {
		return TrainMetrics{}, errors.New("neural: mismatched or empty training dataset")
	}
	if epochs < 1 {
		epochs = 25
	}

	// Recompute z-score normalization statistics
	e.InMean = make([]float64, e.Cfg.InputDim)
	e.InStd = make([]float64, e.Cfg.InputDim)
	e.OutMean = make([]float64, e.Cfg.OutputDim)
	e.OutStd = make([]float64, e.Cfg.OutputDim)

	for i := 0; i < n; i++ {
		if len(xs[i]) != e.Cfg.InputDim || len(ys[i]) != e.Cfg.OutputDim {
			return TrainMetrics{}, fmt.Errorf("neural: sample %d dimension mismatch", i)
		}
		for d := 0; d < e.Cfg.InputDim; d++ {
			e.InMean[d] += xs[i][d]
		}
		for d := 0; d < e.Cfg.OutputDim; d++ {
			e.OutMean[d] += ys[i][d]
		}
	}
	invN := 1.0 / float64(n)
	for d := range e.InMean {
		e.InMean[d] *= invN
	}
	for d := range e.OutMean {
		e.OutMean[d] *= invN
	}
	for i := 0; i < n; i++ {
		for d := 0; d < e.Cfg.InputDim; d++ {
			diff := xs[i][d] - e.InMean[d]
			e.InStd[d] += diff * diff
		}
		for d := 0; d < e.Cfg.OutputDim; d++ {
			diff := ys[i][d] - e.OutMean[d]
			e.OutStd[d] += diff * diff
		}
	}
	for d := range e.InStd {
		e.InStd[d] = math.Sqrt(e.InStd[d] * invN)
		if e.InStd[d] < 1e-6 {
			e.InStd[d] = 1.0
		}
	}
	for d := range e.OutStd {
		e.OutStd[d] = math.Sqrt(e.OutStd[d] * invN)
		if e.OutStd[d] < 1e-6 {
			e.OutStd[d] = 1.0
		}
	}

	xNorm := make([][]float64, n)
	yNorm := make([][]float64, n)
	for i := 0; i < n; i++ {
		xn := make([]float64, e.Cfg.InputDim)
		for d := 0; d < e.Cfg.InputDim; d++ {
			xn[d] = (xs[i][d] - e.InMean[d]) / e.InStd[d]
		}
		yn := make([]float64, e.Cfg.OutputDim)
		for d := 0; d < e.Cfg.OutputDim; d++ {
			yn[d] = (ys[i][d] - e.OutMean[d]) / e.OutStd[d]
		}
		xNorm[i] = xn
		yNorm[i] = yn
	}

	// Train each member with a deterministic per-member bootstrap/shuffle for calibrated epistemic uncertainty
	batchSize := 32
	if n < batchSize {
		batchSize = n
	}
	for mi, model := range e.Models {
		rng := rand.New(rand.NewSource(e.Cfg.Seed + int64(mi+1)*104729 + int64(n)*31))
		// Bootstrap indices (~85% unique coverage per member) when dataset is large enough
		memberIdx := make([]int, n)
		if n >= 12 {
			for i := 0; i < n; i++ {
				memberIdx[i] = rng.Intn(n)
			}
		} else {
			for i := 0; i < n; i++ {
				memberIdx[i] = i
			}
		}
		for ep := 0; ep < epochs; ep++ {
			rng.Shuffle(len(memberIdx), func(i, j int) { memberIdx[i], memberIdx[j] = memberIdx[j], memberIdx[i] })
			for start := 0; start < n; start += batchSize {
				end := start + batchSize
				if end > n {
					end = n
				}
				bx := make([][]float64, end-start)
				by := make([][]float64, end-start)
				for k := start; k < end; k++ {
					bx[k-start] = xNorm[memberIdx[k]]
					by[k-start] = yNorm[memberIdx[k]]
				}
				model.trainBatch(bx, by, e.Cfg.LearningRate, e.Cfg.WeightDecay)
			}
		}
	}

	// Evaluate ensemble R2, MAE, RMSE on dataset
	ssRes := 0.0
	ssTot := 0.0
	absErr := 0.0
	for i := 0; i < n; i++ {
		pred, _ := e.Predict(xs[i])
		for d := 0; d < e.Cfg.OutputDim; d++ {
			diff := ys[i][d] - pred[d]
			ssRes += diff * diff
			absErr += math.Abs(diff)
			tot := ys[i][d] - e.OutMean[d]
			ssTot += tot * tot
		}
	}
	r2 := 1.0
	if ssTot > 1e-12 {
		r2 = 1.0 - ssRes/ssTot
	}
	mae := absErr / float64(n*e.Cfg.OutputDim)
	rmse := math.Sqrt(ssRes / float64(n*e.Cfg.OutputDim))

	e.TrainedSamples = n
	e.LastR2 = r2
	e.LastMAE = mae

	return TrainMetrics{
		R2:      r2,
		MAE:     mae,
		RMSE:    rmse,
		Samples: n,
		Epochs:  epochs,
	}, nil
}

// Predict returns the ensemble mean mu(x) and epistemic std sigma(x) in original physical units.
func (e *Ensemble) Predict(x []float64) (mean []float64, std []float64) {
	if e == nil || len(e.Models) == 0 || e.Cfg.InputDim <= 0 || e.Cfg.OutputDim <= 0 {
		return nil, nil
	}
	xn := make([]float64, e.Cfg.InputDim)
	for d := 0; d < e.Cfg.InputDim && d < len(x); d++ {
		s := e.InStd[d]
		if s < 1e-8 {
			s = 1.0
		}
		xn[d] = (x[d] - e.InMean[d]) / s
	}

	mCount := len(e.Models)
	preds := make([][]float64, mCount)
	mean = make([]float64, e.Cfg.OutputDim)
	for mi, model := range e.Models {
		yn := model.predictNorm(xn)
		p := make([]float64, e.Cfg.OutputDim)
		for d := 0; d < e.Cfg.OutputDim; d++ {
			v := yn[d]*e.OutStd[d] + e.OutMean[d]
			p[d] = v
			mean[d] += v
		}
		preds[mi] = p
	}
	invM := 1.0 / float64(mCount)
	for d := range mean {
		mean[d] *= invM
	}
	std = make([]float64, e.Cfg.OutputDim)
	if mCount > 1 {
		for _, p := range preds {
			for d := 0; d < e.Cfg.OutputDim; d++ {
				diff := p[d] - mean[d]
				std[d] += diff * diff
			}
		}
		for d := range std {
			std[d] = math.Sqrt(std[d] / float64(mCount))
		}
	}
	return mean, std
}

// ForwardWithGrad computes the ensemble mean, epistemic std, exact analytical
// input Jacobian J[OutDim][InDim] (d(mean[d])/d(x[i])), and—when len(dLossDOut)
// equals OutDim—the exact scalar objective gradient dL/dx = J^T * dLossDOut.
func (e *Ensemble) ForwardWithGrad(x []float64, dLossDOut []float64) (mean []float64, std []float64, jacobian [][]float64, gradX []float64) {
	inDim := e.Cfg.InputDim
	outDim := e.Cfg.OutputDim
	xn := make([]float64, inDim)
	invInStd := make([]float64, inDim)
	for d := 0; d < inDim; d++ {
		s := e.InStd[d]
		if s < 1e-8 {
			s = 1.0
		}
		invInStd[d] = 1.0 / s
		if d < len(x) {
			xn[d] = (x[d] - e.InMean[d]) * invInStd[d]
		}
	}

	mCount := len(e.Models)
	invM := 1.0 / float64(mCount)
	preds := make([][]float64, mCount)
	mean = make([]float64, outDim)
	jacobian = make([][]float64, outDim)
	for d := 0; d < outDim; d++ {
		jacobian[d] = make([]float64, inDim)
	}

	dOutNorm := make([]float64, outDim)
	for mi, model := range e.Models {
		preActs, acts := model.forward(xn)
		yn := acts[len(acts)-1]
		p := make([]float64, outDim)
		for d := 0; d < outDim; d++ {
			v := yn[d]*e.OutStd[d] + e.OutMean[d]
			p[d] = v
			mean[d] += v
		}
		preds[mi] = p

		for d := 0; d < outDim; d++ {
			for k := range dOutNorm {
				dOutNorm[k] = 0
			}
			dOutNorm[d] = e.OutStd[d] * invM
			dxn := model.backwardInput(preActs, dOutNorm)
			for i := 0; i < inDim; i++ {
				jacobian[d][i] += dxn[i] * invInStd[i]
			}
		}
	}
	for d := range mean {
		mean[d] *= invM
	}
	std = make([]float64, outDim)
	if mCount > 1 {
		for _, p := range preds {
			for d := 0; d < outDim; d++ {
				diff := p[d] - mean[d]
				std[d] += diff * diff
			}
		}
		for d := range std {
			std[d] = math.Sqrt(std[d] / float64(mCount))
		}
	}

	if len(dLossDOut) == outDim {
		gradX = make([]float64, inDim)
		for d := 0; d < outDim; d++ {
			w := dLossDOut[d]
			if w == 0 {
				continue
			}
			for i := 0; i < inDim; i++ {
				gradX[i] += w * jacobian[d][i]
			}
		}
	}
	return mean, std, jacobian, gradX
}

// ScalarGrad computes mean, epistemic std, and exact scalar objective gradient
// dL/dx in a single backward pass per ensemble member.
func (e *Ensemble) ScalarGrad(x []float64, dLossDOut []float64) (mean []float64, std []float64, gradX []float64) {
	inDim := e.Cfg.InputDim
	outDim := e.Cfg.OutputDim
	xn := make([]float64, inDim)
	invInStd := make([]float64, inDim)
	for d := 0; d < inDim; d++ {
		s := e.InStd[d]
		if s < 1e-8 {
			s = 1.0
		}
		invInStd[d] = 1.0 / s
		if d < len(x) {
			xn[d] = (x[d] - e.InMean[d]) * invInStd[d]
		}
	}

	mCount := len(e.Models)
	invM := 1.0 / float64(mCount)
	preds := make([][]float64, mCount)
	mean = make([]float64, outDim)
	gradX = make([]float64, inDim)

	dOutNorm := make([]float64, outDim)
	for d := 0; d < outDim && d < len(dLossDOut); d++ {
		dOutNorm[d] = dLossDOut[d] * e.OutStd[d] * invM
	}

	for mi, model := range e.Models {
		preActs, acts := model.forward(xn)
		yn := acts[len(acts)-1]
		p := make([]float64, outDim)
		for d := 0; d < outDim; d++ {
			v := yn[d]*e.OutStd[d] + e.OutMean[d]
			p[d] = v
			mean[d] += v
		}
		preds[mi] = p

		dxn := model.backwardInput(preActs, dOutNorm)
		for i := 0; i < inDim; i++ {
			gradX[i] += dxn[i] * invInStd[i]
		}
	}
	for d := range mean {
		mean[d] *= invM
	}
	std = make([]float64, outDim)
	if mCount > 1 {
		for _, p := range preds {
			for d := 0; d < outDim; d++ {
				diff := p[d] - mean[d]
				std[d] += diff * diff
			}
		}
		for d := range std {
			std[d] = math.Sqrt(std[d] / float64(mCount))
		}
	}
	return mean, std, gradX
}

// AcquisitionLCB returns the Lower Confidence Bound (mu - beta * sigma) summed across
// normalized minimization objectives. Lower values indicate higher-value or higher-uncertainty
// candidates to prioritize for exact physics evaluation.
func (e *Ensemble) AcquisitionLCB(x []float64, beta float64) (lcb float64, mean []float64, std []float64) {
	mean, std = e.Predict(x)
	for d := 0; d < e.Cfg.OutputDim; d++ {
		scale := math.Max(1e-6, e.OutStd[d])
		lcb += (mean[d] - beta*std[d]) / scale
	}
	return lcb, mean, std
}

// SaveJSON serializes the trained ensemble weights and normalization statistics to JSON.
func (e *Ensemble) SaveJSON() ([]byte, error) {
	return fastjson.Marshal(e)
}

// LoadJSON restores a trained ensemble from a JSON weight checkpoint.
func LoadJSON(data []byte) (*Ensemble, error) {
	var e Ensemble
	if err := fastjson.Unmarshal(data, &e); err != nil {
		return nil, err
	}
	if len(e.Models) == 0 {
		return nil, errors.New("neural: checkpoint contains no ensemble models")
	}
	for i, m := range e.Models {
		if m == nil || len(m.Layers) == 0 {
			return nil, fmt.Errorf("neural: checkpoint model %d is empty", i)
		}
		for li := range m.Layers {
			m.Layers[li].ensureAdamState()
		}
	}
	return &e, nil
}
