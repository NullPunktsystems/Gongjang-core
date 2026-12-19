package neural

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"github.com/klauspost/compress/gzip"
)

// LayerNormParams holds affine LayerNorm parameters matching PyTorch nn.LayerNorm(H, eps=1e-5).
type LayerNormParams struct {
	Gamma []float64 `json:"gamma"`
	Beta  []float64 `json:"beta"`
}

// DenseParams holds row-major weights W[out*in] and bias B[out] matching PyTorch nn.Linear(in, out).
type DenseParams struct {
	InDim  int       `json:"in_dim"`
	OutDim int       `json:"out_dim"`
	W      []float64 `json:"w"`
	B      []float64 `json:"b"`
}

// ResNetBlock is one pre-norm residual block matching PyTorch bit-for-bit:
//
//	r = LayerNorm(h) -> FC1 -> SiLU -> FC2
//	h = h + r
type ResNetBlock struct {
	LN  LayerNormParams `json:"ln"`
	FC1 DenseParams     `json:"fc1"`
	FC2 DenseParams     `json:"fc2"`
}

// ResNetMember is one member of a 5-member Pre-Norm ResNet-MLP Deep Ensemble:
//
//	h_0 = InputProj(x_norm)
//	h_{k+1} = h_k + Block_k(h_k)
//	[mu_norm, logvar_norm] = Head(FinalLN(h_K))
type ResNetMember struct {
	InputProj DenseParams     `json:"input_proj"`
	Blocks    []ResNetBlock   `json:"blocks"`
	FinalLN   LayerNormParams `json:"final_ln"`
	Head      DenseParams     `json:"head"` // OutDim == 2 * len(OutputNames): [mu..., logvar...]
}

// ResNetCheckpoint is the versioned JSON / JSON.GZ schema exchanged between
// NullPunktsystems/Docs/ai/training/ (PyTorch on Colab GPU) and the
// pure-Go forward inference & online fine-tuning engine.
type ResNetCheckpoint struct {
	Name            string         `json:"name"`
	Version         string         `json:"version"`
	Architecture    string         `json:"architecture"` // "prenorm_resnet_mlp_ensemble_v1"
	TrainedOnGPU    string         `json:"trained_on_gpu,omitempty"`
	NumSamples      int            `json:"num_samples,omitempty"`
	InputNames      []string       `json:"input_names"`
	OutputNames     []string       `json:"output_names"`
	HiddenDim       int            `json:"hidden_dim"`
	NumBlocks       int            `json:"num_blocks"`
	Activation      string         `json:"activation,omitempty"` // "silu" (default), "gelu", "relu", "tanh"
	LayerNormEps    float64        `json:"layer_norm_eps"`
	XMean           []float64      `json:"x_mean"`
	XStd            []float64      `json:"x_std"`
	YMean           []float64      `json:"y_mean"`
	YStd            []float64      `json:"y_std"`
	ValR2PerOutput  []float64      `json:"val_r2_per_output,omitempty"`
	ValMAEPerOutput []float64      `json:"val_mae_per_output,omitempty"`
	ValR2           float64        `json:"val_r2"`
	ValMAE          float64        `json:"val_mae"`
	Coverage95      float64        `json:"coverage_95"`
	Members         []ResNetMember `json:"members"`
}

// SurrogateCheckpoint aliases ResNetCheckpoint for backwards compatibility.
type SurrogateCheckpoint = ResNetCheckpoint

// ResNetPrediction holds denormalized ensemble predictions and decomposed uncertainty.
type ResNetPrediction struct {
	Mean         []float64 `json:"mean"`
	EpistemicStd []float64 `json:"epistemic_std"`
	AleatoricStd []float64 `json:"aleatoric_std"`
	TotalStd     []float64 `json:"total_std"`
}

// ResNetConfig configures a new Pre-Norm ResNet-MLP Deep Ensemble.
type ResNetConfig struct {
	Name         string
	Version      string
	InputNames   []string
	OutputNames  []string
	HiddenDim    int
	NumBlocks    int
	Activation   string
	EnsembleSize int
	LayerNormEps float64
	Seed         int64
}

// ResNetEnsemble runs fast pure-Go Pre-Norm ResNet-MLP deep ensemble forward
// inference and supports online Adam fine-tuning on new exact physics evaluations.
type ResNetEnsemble struct {
	Checkpoint ResNetCheckpoint

	// Online Adam state for head fine-tuning
	headMW [][]float64
	headVW [][]float64
	headMB [][]float64
	headVB [][]float64
	step   int
}

// NewResNetEnsemble creates a deterministically initialized Pre-Norm ResNet-MLP ensemble.
func NewResNetEnsemble(cfg ResNetConfig) *ResNetEnsemble {
	inDim := len(cfg.InputNames)
	if inDim < 1 {
		inDim = 1
		cfg.InputNames = []string{"x0"}
	}
	outDim := len(cfg.OutputNames)
	if outDim < 1 {
		outDim = 1
		cfg.OutputNames = []string{"y0"}
	}
	if cfg.HiddenDim < 4 {
		cfg.HiddenDim = 64
	}
	if cfg.NumBlocks < 1 {
		cfg.NumBlocks = 2
	}
	if cfg.EnsembleSize < 1 {
		cfg.EnsembleSize = 5
	}
	if cfg.LayerNormEps <= 0 {
		cfg.LayerNormEps = 1e-5
	}
	if cfg.Activation == "" {
		cfg.Activation = "silu"
	}
	if cfg.Name == "" {
		cfg.Name = "ApertureSurrogate"
	}
	if cfg.Version == "" {
		cfg.Version = "1.0.0"
	}
	if cfg.Seed == 0 {
		cfg.Seed = 42
	}

	ones := func(n int) []float64 {
		v := make([]float64, n)
		for i := range v {
			v[i] = 1.0
		}
		return v
	}

	members := make([]ResNetMember, cfg.EnsembleSize)
	for m := 0; m < cfg.EnsembleSize; m++ {
		rng := rand.New(rand.NewSource(cfg.Seed + int64(m+1)*9973))
		blocks := make([]ResNetBlock, cfg.NumBlocks)
		for b := 0; b < cfg.NumBlocks; b++ {
			blocks[b] = ResNetBlock{
				LN:  LayerNormParams{Gamma: ones(cfg.HiddenDim), Beta: make([]float64, cfg.HiddenDim)},
				FC1: initDense(cfg.HiddenDim, cfg.HiddenDim, rng, 1.0),
				FC2: initDense(cfg.HiddenDim, cfg.HiddenDim, rng, 0.5/math.Sqrt(float64(cfg.NumBlocks))),
			}
		}
		head := initDense(cfg.HiddenDim, 2*outDim, rng, 0.25)
		for d := outDim; d < 2*outDim; d++ {
			head.B[d] = -1.5
		}
		members[m] = ResNetMember{
			InputProj: initDense(inDim, cfg.HiddenDim, rng, 1.0),
			Blocks:    blocks,
			FinalLN:   LayerNormParams{Gamma: ones(cfg.HiddenDim), Beta: make([]float64, cfg.HiddenDim)},
			Head:      head,
		}
	}

	ens := &ResNetEnsemble{
		Checkpoint: ResNetCheckpoint{
			Name:         cfg.Name,
			Version:      cfg.Version,
			Architecture: "prenorm_resnet_mlp_ensemble_v1",
			InputNames:   append([]string(nil), cfg.InputNames...),
			OutputNames:  append([]string(nil), cfg.OutputNames...),
			HiddenDim:    cfg.HiddenDim,
			NumBlocks:    cfg.NumBlocks,
			Activation:   cfg.Activation,
			LayerNormEps: cfg.LayerNormEps,
			XMean:        make([]float64, inDim),
			XStd:         ones(inDim),
			YMean:        make([]float64, outDim),
			YStd:         ones(outDim),
			Members:      members,
		},
	}
	ens.initAdamState()
	return ens
}

func initDense(inDim, outDim int, rng *rand.Rand, gain float64) DenseParams {
	scale := gain * math.Sqrt(2.0/float64(inDim+outDim))
	w := make([]float64, outDim*inDim)
	for i := range w {
		w[i] = rng.NormFloat64() * scale
	}
	return DenseParams{
		InDim:  inDim,
		OutDim: outDim,
		W:      w,
		B:      make([]float64, outDim),
	}
}

func (e *ResNetEnsemble) initAdamState() {
	mCount := len(e.Checkpoint.Members)
	e.headMW = make([][]float64, mCount)
	e.headVW = make([][]float64, mCount)
	e.headMB = make([][]float64, mCount)
	e.headVB = make([][]float64, mCount)
	for i, m := range e.Checkpoint.Members {
		e.headMW[i] = make([]float64, len(m.Head.W))
		e.headVW[i] = make([]float64, len(m.Head.W))
		e.headMB[i] = make([]float64, len(m.Head.B))
		e.headVB[i] = make([]float64, len(m.Head.B))
	}
}

// SaveResNetCheckpoint serializes the ResNet-MLP ensemble to JSON.
func (e *ResNetEnsemble) SaveResNetCheckpoint() ([]byte, error) {
	return fastjson.Marshal(e.Checkpoint)
}

// SaveCheckpoint aliases SaveResNetCheckpoint.
func (e *ResNetEnsemble) SaveCheckpoint() ([]byte, error) {
	return e.SaveResNetCheckpoint()
}

// SaveResNetCheckpointGZ serializes the ResNet-MLP ensemble to gzip-compressed JSON.
func (e *ResNetEnsemble) SaveResNetCheckpointGZ() ([]byte, error) {
	raw, err := e.SaveResNetCheckpoint()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := gz.Write(raw); err != nil {
		_ = gz.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// LoadResNetCheckpoint loads and validates a JSON ResNetCheckpoint.
func LoadResNetCheckpoint(data []byte) (*ResNetEnsemble, error) {
	var ckpt ResNetCheckpoint
	preallocateResNetSlab(data, &ckpt)
	if err := fastjson.Unmarshal(data, &ckpt); err != nil {
		return nil, fmt.Errorf("neural: parse ResNetCheckpoint: %w", err)
	}
	if len(ckpt.Members) == 0 {
		return nil, errors.New("neural: checkpoint has no ensemble members")
	}
	if len(ckpt.InputNames) == 0 || len(ckpt.OutputNames) == 0 {
		return nil, errors.New("neural: checkpoint missing input_names or output_names")
	}
	if len(ckpt.XMean) != len(ckpt.InputNames) || len(ckpt.XStd) != len(ckpt.InputNames) {
		return nil, errors.New("neural: checkpoint x_mean/x_std length mismatch")
	}
	if len(ckpt.YMean) != len(ckpt.OutputNames) || len(ckpt.YStd) != len(ckpt.OutputNames) {
		return nil, errors.New("neural: checkpoint y_mean/y_std length mismatch")
	}
	if ckpt.HiddenDim <= 0 {
		return nil, fmt.Errorf("neural: invalid hidden_dim %d", ckpt.HiddenDim)
	}
	if ckpt.LayerNormEps <= 0 {
		ckpt.LayerNormEps = 1e-5
	}
	inDim := len(ckpt.InputNames)
	outDim := len(ckpt.OutputNames)
	hDim := ckpt.HiddenDim
	checkDense := func(label string, d DenseParams, wantIn, wantOut int) error {
		if d.InDim != wantIn || d.OutDim != wantOut {
			return fmt.Errorf("neural: %s dims (%d,%d) want (%d,%d)", label, d.InDim, d.OutDim, wantIn, wantOut)
		}
		if len(d.W) < wantOut*wantIn || len(d.B) < wantOut {
			return fmt.Errorf("neural: %s weights/bias truncated", label)
		}
		return nil
	}
	for mi := range ckpt.Members {
		mem := &ckpt.Members[mi]
		if err := checkDense(fmt.Sprintf("member %d input_proj", mi), mem.InputProj, inDim, hDim); err != nil {
			return nil, err
		}
		for bi := range mem.Blocks {
			blk := &mem.Blocks[bi]
			if len(blk.LN.Gamma) != hDim || len(blk.LN.Beta) != hDim {
				return nil, fmt.Errorf("neural: member %d block %d ln length mismatch", mi, bi)
			}
			if err := checkDense(fmt.Sprintf("member %d block %d fc1", mi, bi), blk.FC1, hDim, hDim); err != nil {
				return nil, err
			}
			if err := checkDense(fmt.Sprintf("member %d block %d fc2", mi, bi), blk.FC2, hDim, hDim); err != nil {
				return nil, err
			}
		}
		if err := checkDense(fmt.Sprintf("member %d head", mi), mem.Head, hDim, 2*outDim); err != nil {
			return nil, err
		}
		if len(mem.FinalLN.Gamma) == 0 {
			mem.FinalLN.Gamma = make([]float64, hDim)
			mem.FinalLN.Beta = make([]float64, hDim)
			for i := range mem.FinalLN.Gamma {
				mem.FinalLN.Gamma[i] = 1.0
			}
		} else if len(mem.FinalLN.Gamma) != hDim || len(mem.FinalLN.Beta) != hDim {
			return nil, fmt.Errorf("neural: member %d final_ln length mismatch", mi)
		}
	}
	ens := &ResNetEnsemble{Checkpoint: ckpt}
	return ens, nil
}

// LoadCheckpoint aliases LoadResNetCheckpoint.
func LoadCheckpoint(data []byte) (*ResNetEnsemble, error) {
	return LoadResNetCheckpoint(data)
}

// LoadResNetCheckpointGZ loads a gzip-compressed `.json.gz` ResNetCheckpoint.
func LoadResNetCheckpointGZ(gzData []byte) (*ResNetEnsemble, error) {
	zr, err := borrowNeuralGzipReader(bytes.NewReader(gzData))
	if err != nil {
		return nil, fmt.Errorf("neural: gzip open: %w", err)
	}
	defer releaseNeuralGzipReader(zr)

	capHint := gzipCapHint(gzData, maxResNetDecompressedBytes)
	buf := getNeuralDecompBuf(capHint, maxResNetDecompressedBytes)
	defer putNeuralDecompBuf(buf)

	if _, err := buf.ReadFrom(io.LimitReader(zr, maxResNetDecompressedBytes+1)); err != nil {
		return nil, fmt.Errorf("neural: gzip read: %w", err)
	}
	if buf.Len() > maxResNetDecompressedBytes {
		return nil, fmt.Errorf("neural: gzip checkpoint exceeds %d bytes", maxResNetDecompressedBytes)
	}
	return LoadResNetCheckpoint(buf.Bytes())
}

//syubil:requires finite(z) && z >= -1e6 && z <= 1e6
//syubil:ensures finite(result)
//syubil:no_nan
//syubil:no_div_zero
func silu(z float64) float64 {
	if z < -30 {
		return 0
	}
	if z > 30 {
		return z
	}
	return z / (1.0 + math.Exp(-z))
}

func resnetActForward(z float64, act string) float64 {
	switch act {
	case "gelu":
		return 0.5 * z * (1.0 + math.Erf(z/math.Sqrt2))
	case "relu":
		if z > 0 {
			return z
		}
		return 0
	case "tanh":
		return math.Tanh(z)
	default:
		return silu(z)
	}
}

//syubil:requires finite(lv)
//syubil:ensures finite(result) && result >= -10.0 && result <= 4.0
//syubil:no_nan
func clampLogVar(lv float64) float64 {
	if math.IsNaN(lv) {
		return 0.0
	}
	if lv < -10.0 {
		return -10.0
	}
	if lv > 4.0 {
		return 4.0
	}
	return lv
}

func resnetActDeriv(z float64, act string) float64 {
	switch act {
	case "gelu":
		cdf := 0.5 * (1.0 + math.Erf(z/math.Sqrt2))
		pdf := math.Exp(-0.5*z*z) / math.Sqrt(2.0*math.Pi)
		return cdf + z*pdf
	case "relu":
		if z > 0 {
			return 1.0
		}
		return 0.0
	case "tanh":
		t := math.Tanh(z)
		return 1.0 - t*t
	default:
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

func linearInto(d *DenseParams, in, out []float64) {
	linearIntoFast(d, in, out)
}

func linearIntoGeneric(d *DenseParams, in, out []float64) {
	inDim := d.InDim
	outDim := d.OutDim
	if inDim <= 0 || outDim <= 0 {
		return
	}
	in = in[:inDim:inDim]
	out = out[:outDim:outDim]
	w := d.W[:outDim*inDim]
	b := d.B[:outDim:outDim]

	n := len(in)
	o := 0
	// Process 4 output rows x 4-way inner unroll to reuse loaded input elements
	// across 4 independent FP64 pipelines while keeping register pressure low.
	for ; o+3 < outDim; o += 4 {
		off0 := o * n
		off1 := off0 + n
		off2 := off1 + n
		off3 := off2 + n
		r0 := w[off0 : off0+n : off0+n]
		r1 := w[off1 : off1+n : off1+n]
		r2 := w[off2 : off2+n : off2+n]
		r3 := w[off3 : off3+n : off3+n]

		s0 := b[o]
		s1 := b[o+1]
		s2 := b[o+2]
		s3 := b[o+3]

		i := 0
		for ; i+3 < n; i += 4 {
			x0, x1, x2, x3 := in[i], in[i+1], in[i+2], in[i+3]
			s0 += r0[i]*x0 + r0[i+1]*x1 + r0[i+2]*x2 + r0[i+3]*x3
			s1 += r1[i]*x0 + r1[i+1]*x1 + r1[i+2]*x2 + r1[i+3]*x3
			s2 += r2[i]*x0 + r2[i+1]*x1 + r2[i+2]*x2 + r2[i+3]*x3
			s3 += r3[i]*x0 + r3[i+1]*x1 + r3[i+2]*x2 + r3[i+3]*x3
		}
		for ; i < n; i++ {
			x := in[i]
			s0 += r0[i] * x
			s1 += r1[i] * x
			s2 += r2[i] * x
			s3 += r3[i] * x
		}
		out[o] = s0
		out[o+1] = s1
		out[o+2] = s2
		out[o+3] = s3
	}
	for ; o < outDim; o++ {
		off := o * n
		r := w[off : off+n : off+n]
		s0, s1, s2, s3 := b[o], 0.0, 0.0, 0.0
		i := 0
		for ; i+3 < n; i += 4 {
			s0 += r[i] * in[i]
			s1 += r[i+1] * in[i+1]
			s2 += r[i+2] * in[i+2]
			s3 += r[i+3] * in[i+3]
		}
		sum := (s0 + s1) + (s2 + s3)
		for ; i < n; i++ {
			sum += r[i] * in[i]
		}
		out[o] = sum
	}
}

func linearBackwardInto(d *DenseParams, dOut, dIn []float64) {
	inDim := d.InDim
	outDim := d.OutDim
	if inDim <= 0 || outDim <= 0 {
		return
	}
	dIn = dIn[:inDim:inDim]
	clear(dIn)
	dOut = dOut[:outDim:outDim]
	w := d.W[:outDim*inDim]

	o := 0
	for ; o+3 < outDim; o += 4 {
		g0, g1, g2, g3 := dOut[o], dOut[o+1], dOut[o+2], dOut[o+3]
		if g0 == 0 && g1 == 0 && g2 == 0 && g3 == 0 {
			continue
		}
		off0 := o * inDim
		off1 := off0 + inDim
		off2 := off1 + inDim
		off3 := off2 + inDim
		r0 := w[off0 : off0+inDim : off0+inDim]
		r1 := w[off1 : off1+inDim : off1+inDim]
		r2 := w[off2 : off2+inDim : off2+inDim]
		r3 := w[off3 : off3+inDim : off3+inDim]
		i := 0
		for ; i+3 < inDim; i += 4 {
			dIn[i] += r0[i]*g0 + r1[i]*g1 + r2[i]*g2 + r3[i]*g3
			dIn[i+1] += r0[i+1]*g0 + r1[i+1]*g1 + r2[i+1]*g2 + r3[i+1]*g3
			dIn[i+2] += r0[i+2]*g0 + r1[i+2]*g1 + r2[i+2]*g2 + r3[i+2]*g3
			dIn[i+3] += r0[i+3]*g0 + r1[i+3]*g1 + r2[i+3]*g2 + r3[i+3]*g3
		}
		for ; i < inDim; i++ {
			dIn[i] += r0[i]*g0 + r1[i]*g1 + r2[i]*g2 + r3[i]*g3
		}
	}
	for ; o < outDim; o++ {
		g := dOut[o]
		if g == 0 {
			continue
		}
		off := o * inDim
		row := w[off : off+inDim : off+inDim]
		i := 0
		for ; i+3 < inDim; i += 4 {
			dIn[i] += row[i] * g
			dIn[i+1] += row[i+1] * g
			dIn[i+2] += row[i+2] * g
			dIn[i+3] += row[i+3] * g
		}
		for ; i < inDim; i++ {
			dIn[i] += row[i] * g
		}
	}
}

func layerNormInto(ln *LayerNormParams, in, out []float64, eps float64) {
	n := len(in)
	if n == 0 {
		return
	}
	gamma := ln.Gamma
	beta := ln.Beta
	_ = in[n-1]
	_ = out[n-1]
	_ = gamma[n-1]
	_ = beta[n-1]

	m0, m1, m2, m3 := 0.0, 0.0, 0.0, 0.0
	i := 0
	for ; i+3 < n; i += 4 {
		m0 += in[i]
		m1 += in[i+1]
		m2 += in[i+2]
		m3 += in[i+3]
	}
	mean := (m0 + m1) + (m2 + m3)
	for ; i < n; i++ {
		mean += in[i]
	}
	mean /= float64(n)

	v0, v1, v2, v3 := 0.0, 0.0, 0.0, 0.0
	i = 0
	for ; i+3 < n; i += 4 {
		d0 := in[i] - mean
		d1 := in[i+1] - mean
		d2 := in[i+2] - mean
		d3 := in[i+3] - mean
		v0 += d0 * d0
		v1 += d1 * d1
		v2 += d2 * d2
		v3 += d3 * d3
	}
	varSum := (v0 + v1) + (v2 + v3)
	for ; i < n; i++ {
		diff := in[i] - mean
		varSum += diff * diff
	}
	invStd := 1.0 / math.Sqrt(varSum/float64(n)+eps)
	for i := 0; i < n; i++ {
		out[i] = ((in[i]-mean)*invStd)*gamma[i] + beta[i]
	}
}

func layerNormForwardCache(ln *LayerNormParams, in, xHat, out []float64, eps float64) float64 {
	n := len(in)
	mean := 0.0
	for i := 0; i < n; i++ {
		mean += in[i]
	}
	mean /= float64(n)
	varSum := 0.0
	for i := 0; i < n; i++ {
		diff := in[i] - mean
		varSum += diff * diff
	}
	invStd := 1.0 / math.Sqrt(varSum/float64(n)+eps)
	for i := 0; i < n; i++ {
		xh := (in[i] - mean) * invStd
		xHat[i] = xh
		out[i] = xh*ln.Gamma[i] + ln.Beta[i]
	}
	return invStd
}

func layerNormBackwardInto(ln *LayerNormParams, xHat []float64, invStd float64, dOut, dIn []float64) {
	n := len(xHat)
	sumG := 0.0
	sumGXHat := 0.0
	for i := 0; i < n; i++ {
		g := dOut[i] * ln.Gamma[i]
		sumG += g
		sumGXHat += g * xHat[i]
	}
	scale := invStd / float64(n)
	nf := float64(n)
	for i := 0; i < n; i++ {
		g := dOut[i] * ln.Gamma[i]
		dIn[i] = scale * (nf*g - sumG - xHat[i]*sumGXHat)
	}
}

type resnetBlockCache struct {
	lnXHat   []float64
	lnInvStd float64
	z1       []float64
}

type resnetForwardCache struct {
	blocks        []resnetBlockCache
	finalLNXHat   []float64
	finalLNInvStd float64
	feat          []float64
}

type gradScratch struct {
	buf    []float64
	blocks []resnetBlockCache
}

var gradScratchPool = sync.Pool{
	New: func() any {
		return &gradScratch{buf: make([]float64, 0, 4096)}
	},
}

func (m *ResNetMember) forwardFeaturesWithCacheInto(xNorm []float64, eps float64, act string, sc *gradScratch, slab []float64) resnetForwardCache {
	hDim := m.InputProj.OutDim
	nBlk := len(m.Blocks)
	if cap(sc.blocks) < nBlk {
		sc.blocks = make([]resnetBlockCache, nBlk)
	}
	bCaches := sc.blocks[:nBlk]

	off := 0
	h := slab[off : off+hDim]
	off += hDim
	u := slab[off : off+hDim]
	off += hDim
	a := slab[off : off+hDim]
	off += hDim
	r := slab[off : off+hDim]
	off += hDim

	linearInto(&m.InputProj, xNorm, h)

	for bi := range m.Blocks {
		blk := &m.Blocks[bi]
		xHat := slab[off : off+hDim]
		off += hDim
		z1Len := blk.FC1.OutDim
		z1 := slab[off : off+z1Len]
		off += z1Len
		invStd := layerNormForwardCache(&blk.LN, h, xHat, u, eps)
		linearInto(&blk.FC1, u, z1)
		copy(a, z1)
		applyActivationInPlace(a, act)
		linearInto(&blk.FC2, a, r)
		for i := range h {
			h[i] += r[i]
		}
		bCaches[bi] = resnetBlockCache{
			lnXHat:   xHat,
			lnInvStd: invStd,
			z1:       z1,
		}
	}

	finalXHat := slab[off : off+hDim]
	off += hDim
	feat := slab[off : off+hDim]
	finalInvStd := layerNormForwardCache(&m.FinalLN, h, finalXHat, feat, eps)

	return resnetForwardCache{
		blocks:        bCaches,
		finalLNXHat:   finalXHat,
		finalLNInvStd: finalInvStd,
		feat:          feat,
	}
}

// backwardToInputNormInto propagates an upstream gradient dHeadMu (len == outDim)
// w.r.t. the member's normalized mean head output back to dXNorm (len == inDim)
// using caller-provided scratch of length 5*hDim (zero heap allocations).
func (m *ResNetMember) backwardToInputNormInto(cache *resnetForwardCache, dHeadMu []float64, act string, dXNorm, bwdScratch []float64) {
	hDim := m.InputProj.OutDim
	outDim := len(dHeadMu)

	dFeat := bwdScratch[0:hDim]
	dH := bwdScratch[hDim : 2*hDim]
	dA := bwdScratch[2*hDim : 3*hDim]
	dU := bwdScratch[3*hDim : 4*hDim]
	dBranch := bwdScratch[4*hDim : 5*hDim]

	clear(dFeat)
	for d := 0; d < outDim; d++ {
		g := dHeadMu[d]
		if g == 0 {
			continue
		}
		row := m.Head.W[d*hDim : (d+1)*hDim]
		i := 0
		for ; i+3 < hDim; i += 4 {
			dFeat[i] += row[i] * g
			dFeat[i+1] += row[i+1] * g
			dFeat[i+2] += row[i+2] * g
			dFeat[i+3] += row[i+3] * g
		}
		for ; i < hDim; i++ {
			dFeat[i] += row[i] * g
		}
	}

	layerNormBackwardInto(&m.FinalLN, cache.finalLNXHat, cache.finalLNInvStd, dFeat, dH)

	for bi := len(m.Blocks) - 1; bi >= 0; bi-- {
		blk := &m.Blocks[bi]
		bc := &cache.blocks[bi]
		linearBackwardInto(&blk.FC2, dH, dA)
		z1 := bc.z1
		for i := range dA {
			dA[i] *= resnetActDeriv(z1[i], act)
		}
		linearBackwardInto(&blk.FC1, dA, dU)
		layerNormBackwardInto(&blk.LN, bc.lnXHat, bc.lnInvStd, dU, dBranch)
		for i := range dH {
			dH[i] += dBranch[i]
		}
	}

	linearBackwardInto(&m.InputProj, dH, dXNorm)
}

func applyActivationInPlace(v []float64, act string) {
	switch act {
	case "gelu":
		for i, z := range v {
			v[i] = 0.5 * z * (1.0 + math.Erf(z/math.Sqrt2))
		}
	case "relu":
		for i, z := range v {
			if z < 0 {
				v[i] = 0
			}
		}
	case "tanh":
		for i, z := range v {
			v[i] = math.Tanh(z)
		}
	default:
		for i, z := range v {
			if z < -30 {
				v[i] = 0
			} else if z <= 30 {
				v[i] = z / (1.0 + math.Exp(-z))
			}
		}
	}
}

type predictScratch struct {
	wg  sync.WaitGroup
	buf []float64
}

func evalMemberForward(wg *sync.WaitGroup, mem *ResNetMember, xNorm []float64, eps float64, act string, mw []float64, hDim, outDim int) {
	defer wg.Done()
	h := mw[0:hDim]
	tmp1 := mw[hDim : 2*hDim]
	tmp2 := mw[2*hDim : 3*hDim]
	feat := mw[3*hDim : 4*hDim]
	headOut := mw[4*hDim : 4*hDim+2*outDim]
	mem.forwardFeatures(xNorm, eps, act, h, tmp1, tmp2, feat)
	linearInto(&mem.Head, feat, headOut)
}

var predictScratchPool = sync.Pool{
	New: func() any {
		return &predictScratch{buf: make([]float64, 0, 1024)}
	},
}

// forwardFeatures matches PyTorch bit-for-bit:
//
//	h = InputProj(x_norm)
//	for blk in Blocks: h = h + FC2(Act(FC1(LayerNorm(h))))
//	out = FinalLN(h)
func (m *ResNetMember) forwardFeatures(xNorm []float64, eps float64, act string, h, tmp1, tmp2, out []float64) {
	linearInto(&m.InputProj, xNorm, h)
	for bi := range m.Blocks {
		blk := &m.Blocks[bi]
		layerNormInto(&blk.LN, h, tmp1, eps)
		linearInto(&blk.FC1, tmp1, tmp2)
		applyActivationInPlace(tmp2, act)
		linearInto(&blk.FC2, tmp2, tmp1)
		for i := range h {
			h[i] += tmp1[i]
		}
	}
	layerNormInto(&m.FinalLN, h, out, eps)
}
