package neural

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"sync"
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
//   r = LayerNorm(h) -> FC1 -> SiLU -> FC2
//   h = h + r
type ResNetBlock struct {
	LN  LayerNormParams `json:"ln"`
	FC1 DenseParams     `json:"fc1"`
	FC2 DenseParams     `json:"fc2"`
}

// ResNetMember is one member of a 5-member Pre-Norm ResNet-MLP Deep Ensemble:
//   h_0 = InputProj(x_norm)
//   h_{k+1} = h_k + Block_k(h_k)
//   [mu_norm, logvar_norm] = Head(FinalLN(h_K))
type ResNetMember struct {
	InputProj DenseParams     `json:"input_proj"`
	Blocks    []ResNetBlock   `json:"blocks"`
	FinalLN   LayerNormParams `json:"final_ln"`
	Head      DenseParams     `json:"head"` // OutDim == 2 * len(OutputNames): [mu..., logvar...]
}

// ResNetCheckpoint is the versioned JSON / JSON.GZ schema exchanged between
// scripts/train_surrogates_colab.py (PyTorch on Colab L4 GPU) and Aperture's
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
	return json.Marshal(e.Checkpoint)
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
	if err := json.Unmarshal(data, &ckpt); err != nil {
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
	zr, err := gzip.NewReader(bytes.NewReader(gzData))
	if err != nil {
		return nil, fmt.Errorf("neural: gzip open: %w", err)
	}
	defer zr.Close()

	// Pre-size output buffer from the gzip ISIZE trailer (capped at 64 MiB) to avoid
	// repeated slice reallocations during decompression.
	capHint := len(gzData) * 3
	if len(gzData) >= 4 {
		isize := int(binary.LittleEndian.Uint32(gzData[len(gzData)-4:]))
		if isize > capHint && isize <= 64<<20 {
			capHint = isize
		}
	}
	const maxDecompressedBytes = 64 << 20
	if capHint > maxDecompressedBytes {
		capHint = maxDecompressedBytes
	}
	var buf bytes.Buffer
	buf.Grow(capHint)
	if _, err := io.Copy(&buf, io.LimitReader(zr, maxDecompressedBytes+1)); err != nil {
		return nil, fmt.Errorf("neural: gzip read: %w", err)
	}
	if buf.Len() > maxDecompressedBytes {
		return nil, fmt.Errorf("neural: gzip checkpoint exceeds %d bytes", maxDecompressedBytes)
	}
	return LoadResNetCheckpoint(buf.Bytes())
}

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
	for i := range dIn {
		dIn[i] = 0
	}
	for o := 0; o < d.OutDim; o++ {
		g := dOut[o]
		if g == 0 {
			continue
		}
		row := d.W[o*d.InDim : (o+1)*d.InDim]
		for i := 0; i < d.InDim; i++ {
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

func (m *ResNetMember) forwardFeaturesWithCache(xNorm []float64, eps float64, act string) resnetForwardCache {
	hDim := m.InputProj.OutDim
	h := make([]float64, hDim)
	linearInto(&m.InputProj, xNorm, h)

	nBlk := len(m.Blocks)
	bCaches := make([]resnetBlockCache, nBlk)
	u := make([]float64, hDim)
	a := make([]float64, hDim)
	r := make([]float64, hDim)

	for bi := range m.Blocks {
		blk := &m.Blocks[bi]
		xHat := make([]float64, hDim)
		z1 := make([]float64, blk.FC1.OutDim)
		invStd := layerNormForwardCache(&blk.LN, h, xHat, u, eps)
		linearInto(&blk.FC1, u, z1)
		for i := range z1 {
			a[i] = resnetActForward(z1[i], act)
		}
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

	finalXHat := make([]float64, hDim)
	feat := make([]float64, hDim)
	finalInvStd := layerNormForwardCache(&m.FinalLN, h, finalXHat, feat, eps)

	return resnetForwardCache{
		blocks:        bCaches,
		finalLNXHat:   finalXHat,
		finalLNInvStd: finalInvStd,
		feat:          feat,
	}
}

// backwardToInputNorm propagates an upstream gradient dHeadMu (len == outDim)
// w.r.t. the member's normalized mean head output back to dXNorm (len == inDim).
func (m *ResNetMember) backwardToInputNorm(cache *resnetForwardCache, dHeadMu []float64, act string, dXNorm []float64) {
	hDim := m.InputProj.OutDim
	outDim := len(dHeadMu)

	dFeat := make([]float64, hDim)
	for d := 0; d < outDim; d++ {
		g := dHeadMu[d]
		if g == 0 {
			continue
		}
		row := m.Head.W[d*hDim : (d+1)*hDim]
		for j := 0; j < hDim; j++ {
			dFeat[j] += row[j] * g
		}
	}

	dH := make([]float64, hDim)
	layerNormBackwardInto(&m.FinalLN, cache.finalLNXHat, cache.finalLNInvStd, dFeat, dH)

	dA := make([]float64, hDim)
	dU := make([]float64, hDim)
	dBranch := make([]float64, hDim)

	for bi := len(m.Blocks) - 1; bi >= 0; bi-- {
		blk := &m.Blocks[bi]
		bc := &cache.blocks[bi]
		linearBackwardInto(&blk.FC2, dH, dA)
		for i := range dA {
			dA[i] *= resnetActDeriv(bc.z1[i], act)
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
//   h = InputProj(x_norm)
//   for blk in Blocks: h = h + FC2(Act(FC1(LayerNorm(h))))
//   out = FinalLN(h)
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

// Predict executes pure-Go Pre-Norm ResNet-MLP deep ensemble forward inference
// with exact Lakshminarayanan mixture variance decomposition:
//   mu_ens = mean(mu_k)
//   var_total = mean(exp(logvar_k) + mu_k^2) - mu_ens^2
// and denormalizes back to physical SI/dBsm units via YMean, YStd.
func (e *ResNetEnsemble) Predict(x []float64) ResNetPrediction {
	if e == nil || len(e.Checkpoint.Members) == 0 || len(e.Checkpoint.InputNames) == 0 || len(e.Checkpoint.OutputNames) == 0 || e.Checkpoint.HiddenDim <= 0 {
		return ResNetPrediction{}
	}
	ck := &e.Checkpoint
	inDim := len(ck.InputNames)
	outDim := len(ck.OutputNames)
	hDim := ck.HiddenDim
	mCount := len(ck.Members)

	parallel := hDim >= 96 && mCount >= 2
	// Pad each member's scratch stride to a multiple of 8 float64s (64-byte cache line)
	// when running members concurrently to prevent false sharing across CPU cores.
	memberStride := 4*hDim + 2*outDim
	if parallel {
		memberStride = (memberStride + 7) &^ 7
	}
	memberArea := memberStride
	if parallel {
		memberArea = mCount * memberStride
	}
	need := inDim + 3*outDim + memberArea

	sc := predictScratchPool.Get().(*predictScratch)
	if cap(sc.buf) < need {
		sc.buf = make([]float64, need)
	}
	buf := sc.buf[:need]

	off := 0
	xNorm := buf[off : off+inDim]
	off += inDim
	muNormMean := buf[off : off+outDim]
	off += outDim
	muNormSqMean := buf[off : off+outDim]
	off += outDim
	aleaNormVar := buf[off : off+outDim]
	off += outDim
	work := buf[off : off+memberArea]

	clear(xNorm)
	clear(muNormMean)
	clear(muNormSqMean)
	clear(aleaNormVar)

	for i := 0; i < inDim && i < len(x); i++ {
		std := ck.XStd[i]
		if std < 1e-8 {
			std = 1.0
		}
		xNorm[i] = (x[i] - ck.XMean[i]) / std
	}

	if parallel {
		sc.wg.Add(mCount - 1)
		for mi := 1; mi < mCount; mi++ {
			go evalMemberForward(&sc.wg, &ck.Members[mi], xNorm, ck.LayerNormEps, ck.Activation,
				work[mi*memberStride:(mi+1)*memberStride], hDim, outDim)
		}
		// Calling goroutine evaluates member 0 directly.
		mem0 := &ck.Members[0]
		mw0 := work[0:memberStride]
		mem0.forwardFeatures(xNorm, ck.LayerNormEps, ck.Activation,
			mw0[0:hDim], mw0[hDim:2*hDim], mw0[2*hDim:3*hDim], mw0[3*hDim:4*hDim])
		linearInto(&mem0.Head, mw0[3*hDim:4*hDim], mw0[4*hDim:4*hDim+2*outDim])
		sc.wg.Wait()

		for mi := 0; mi < mCount; mi++ {
			headOut := work[mi*memberStride+4*hDim : mi*memberStride+4*hDim+2*outDim]
			for d := 0; d < outDim; d++ {
				mu := headOut[d]
				lv := headOut[outDim+d]
				if lv < -10.0 {
					lv = -10.0
				} else if lv > 4.0 {
					lv = 4.0
				}
				muNormMean[d] += mu
				muNormSqMean[d] += mu * mu
				aleaNormVar[d] += math.Exp(lv)
			}
		}
	} else {
		h := work[0:hDim]
		tmp1 := work[hDim : 2*hDim]
		tmp2 := work[2*hDim : 3*hDim]
		feat := work[3*hDim : 4*hDim]
		headOut := work[4*hDim : 4*hDim+2*outDim]

		for mi := range ck.Members {
			mem := &ck.Members[mi]
			mem.forwardFeatures(xNorm, ck.LayerNormEps, ck.Activation, h, tmp1, tmp2, feat)
			linearInto(&mem.Head, feat, headOut)

			for d := 0; d < outDim; d++ {
				mu := headOut[d]
				lv := headOut[outDim+d]
				if lv < -10.0 {
					lv = -10.0
				} else if lv > 4.0 {
					lv = 4.0
				}
				muNormMean[d] += mu
				muNormSqMean[d] += mu * mu
				aleaNormVar[d] += math.Exp(lv)
			}
		}
	}

	invM := 1.0 / float64(mCount)
	outSlab := make([]float64, 4*outDim)
	mean := outSlab[0:outDim:outDim]
	epiStd := outSlab[outDim : 2*outDim : 2*outDim]
	aleaStd := outSlab[2*outDim : 3*outDim : 3*outDim]
	totStd := outSlab[3*outDim : 4*outDim : 4*outDim]

	for d := 0; d < outDim; d++ {
		muEns := muNormMean[d] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[d] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

		ys := ck.YStd[d]
		if ys < 1e-8 {
			ys = 1.0
		}
		mean[d] = muEns*ys + ck.YMean[d]
		epiStd[d] = math.Sqrt(eVarNorm) * ys
		aleaStd[d] = math.Sqrt(aVarNorm) * ys
		totStd[d] = math.Sqrt(totVarNorm) * ys
	}

	predictScratchPool.Put(sc)

	return ResNetPrediction{
		Mean:         mean,
		EpistemicStd: epiStd,
		AleatoricStd: aleaStd,
		TotalStd:     totStd,
	}
}

// ForwardWithGrad runs exact ensemble inference together with analytical
// backpropagation through every ResNet block (LayerNorm, activation, residual
// skip connections, and input/output normalization).
//
// It returns:
//   - pred: denormalized ensemble prediction and uncertainty
//   - jacobian: [OutDim][InDim] matrix where jacobian[d][i] = d(Mean[d])/d(x[i])
//   - gradX: [InDim] scalar objective gradient dL/dx = J^T * dLossDOut when
//     len(dLossDOut) == OutDim (nil if dLossDOut is empty).
func (e *ResNetEnsemble) ForwardWithGrad(x []float64, dLossDOut []float64) (pred ResNetPrediction, jacobian [][]float64, gradX []float64) {
	if e == nil || len(e.Checkpoint.Members) == 0 || len(e.Checkpoint.InputNames) == 0 || len(e.Checkpoint.OutputNames) == 0 || e.Checkpoint.HiddenDim <= 0 {
		return ResNetPrediction{}, nil, nil
	}
	ck := &e.Checkpoint
	inDim := len(ck.InputNames)
	outDim := len(ck.OutputNames)
	mCount := len(ck.Members)

	xNorm := make([]float64, inDim)
	invXStd := make([]float64, inDim)
	for i := 0; i < inDim; i++ {
		std := ck.XStd[i]
		if std < 1e-8 {
			std = 1.0
		}
		invXStd[i] = 1.0 / std
		if i < len(x) {
			xNorm[i] = (x[i] - ck.XMean[i]) * invXStd[i]
		}
	}

	headOut := make([]float64, 2*outDim)
	muNormMean := make([]float64, outDim)
	muNormSqMean := make([]float64, outDim)
	aleaNormVar := make([]float64, outDim)

	jacobian = make([][]float64, outDim)
	for d := 0; d < outDim; d++ {
		jacobian[d] = make([]float64, inDim)
	}

	invM := 1.0 / float64(mCount)
	yStd := make([]float64, outDim)
	for d := 0; d < outDim; d++ {
		ys := ck.YStd[d]
		if ys < 1e-8 {
			ys = 1.0
		}
		yStd[d] = ys
	}

	dHeadMu := make([]float64, outDim)
	dXNorm := make([]float64, inDim)

	for mi := range ck.Members {
		mem := &ck.Members[mi]
		cache := mem.forwardFeaturesWithCache(xNorm, ck.LayerNormEps, ck.Activation)
		linearInto(&mem.Head, cache.feat, headOut)

		for d := 0; d < outDim; d++ {
			mu := headOut[d]
			lv := headOut[outDim+d]
			if lv < -10.0 {
				lv = -10.0
			} else if lv > 4.0 {
				lv = 4.0
			}
			muNormMean[d] += mu
			muNormSqMean[d] += mu * mu
			aleaNormVar[d] += math.Exp(lv)
		}

		for d := 0; d < outDim; d++ {
			for k := range dHeadMu {
				dHeadMu[k] = 0
			}
			dHeadMu[d] = yStd[d] * invM
			mem.backwardToInputNorm(&cache, dHeadMu, ck.Activation, dXNorm)
			for i := 0; i < inDim; i++ {
				jacobian[d][i] += dXNorm[i] * invXStd[i]
			}
		}
	}

	mean := make([]float64, outDim)
	epiStd := make([]float64, outDim)
	aleaStd := make([]float64, outDim)
	totStd := make([]float64, outDim)
	for d := 0; d < outDim; d++ {
		muEns := muNormMean[d] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[d] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

		mean[d] = muEns*yStd[d] + ck.YMean[d]
		epiStd[d] = math.Sqrt(eVarNorm) * yStd[d]
		aleaStd[d] = math.Sqrt(aVarNorm) * yStd[d]
		totStd[d] = math.Sqrt(totVarNorm) * yStd[d]
	}

	pred = ResNetPrediction{
		Mean:         mean,
		EpistemicStd: epiStd,
		AleatoricStd: aleaStd,
		TotalStd:     totStd,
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

	return pred, jacobian, gradX
}

// ScalarGrad computes the ensemble prediction and exact scalar objective gradient
// dL/dx = sum_d dLossDOut[d] * d(Mean[d])/dx in a single backward pass per member.
func (e *ResNetEnsemble) ScalarGrad(x []float64, dLossDOut []float64) (pred ResNetPrediction, gradX []float64) {
	if e == nil || len(e.Checkpoint.Members) == 0 || len(e.Checkpoint.InputNames) == 0 || len(e.Checkpoint.OutputNames) == 0 || e.Checkpoint.HiddenDim <= 0 {
		return ResNetPrediction{}, nil
	}
	ck := &e.Checkpoint
	inDim := len(ck.InputNames)
	outDim := len(ck.OutputNames)
	mCount := len(ck.Members)

	xNorm := make([]float64, inDim)
	invXStd := make([]float64, inDim)
	for i := 0; i < inDim; i++ {
		std := ck.XStd[i]
		if std < 1e-8 {
			std = 1.0
		}
		invXStd[i] = 1.0 / std
		if i < len(x) {
			xNorm[i] = (x[i] - ck.XMean[i]) * invXStd[i]
		}
	}

	headOut := make([]float64, 2*outDim)
	muNormMean := make([]float64, outDim)
	muNormSqMean := make([]float64, outDim)
	aleaNormVar := make([]float64, outDim)

	invM := 1.0 / float64(mCount)
	yStd := make([]float64, outDim)
	dHeadMu := make([]float64, outDim)
	for d := 0; d < outDim; d++ {
		ys := ck.YStd[d]
		if ys < 1e-8 {
			ys = 1.0
		}
		yStd[d] = ys
		if d < len(dLossDOut) {
			dHeadMu[d] = dLossDOut[d] * ys * invM
		}
	}

	gradX = make([]float64, inDim)
	dXNorm := make([]float64, inDim)

	for mi := range ck.Members {
		mem := &ck.Members[mi]
		cache := mem.forwardFeaturesWithCache(xNorm, ck.LayerNormEps, ck.Activation)
		linearInto(&mem.Head, cache.feat, headOut)

		for d := 0; d < outDim; d++ {
			mu := headOut[d]
			lv := headOut[outDim+d]
			if lv < -10.0 {
				lv = -10.0
			} else if lv > 4.0 {
				lv = 4.0
			}
			muNormMean[d] += mu
			muNormSqMean[d] += mu * mu
			aleaNormVar[d] += math.Exp(lv)
		}

		mem.backwardToInputNorm(&cache, dHeadMu, ck.Activation, dXNorm)
		for i := 0; i < inDim; i++ {
			gradX[i] += dXNorm[i] * invXStd[i]
		}
	}

	mean := make([]float64, outDim)
	epiStd := make([]float64, outDim)
	aleaStd := make([]float64, outDim)
	totStd := make([]float64, outDim)
	for d := 0; d < outDim; d++ {
		muEns := muNormMean[d] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[d] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

		mean[d] = muEns*yStd[d] + ck.YMean[d]
		epiStd[d] = math.Sqrt(eVarNorm) * yStd[d]
		aleaStd[d] = math.Sqrt(aVarNorm) * yStd[d]
		totStd[d] = math.Sqrt(totVarNorm) * yStd[d]
	}

	return ResNetPrediction{
		Mean:         mean,
		EpistemicStd: epiStd,
		AleatoricStd: aleaStd,
		TotalStd:     totStd,
	}, gradX
}

// FineTune performs fast online Adam adaptation of the heteroscedastic output heads
// (Gaussian NLL loss) on newly collected exact physics evaluations.
func (e *ResNetEnsemble) FineTune(xs, ys [][]float64, epochs int, lr float64) (valR2, valMAE, cov95 float64, err error) {
	if e == nil || len(e.Checkpoint.Members) == 0 {
		return 0, 0, 0, errors.New("neural: uninitialized ResNetEnsemble")
	}
	n := len(xs)
	if n == 0 || len(ys) != n {
		return 0, 0, 0, errors.New("neural: empty or mismatched fine-tune dataset")
	}
	ck := &e.Checkpoint
	inDim := len(ck.InputNames)
	outDim := len(ck.OutputNames)
	hDim := ck.HiddenDim
	if inDim <= 0 || outDim <= 0 || hDim <= 0 {
		return 0, 0, 0, errors.New("neural: invalid checkpoint dimensions")
	}
	for i := 0; i < n; i++ {
		if len(xs[i]) != inDim || len(ys[i]) != outDim {
			return 0, 0, 0, fmt.Errorf("neural: sample %d dimension mismatch (got %d/%d, want %d/%d)", i, len(xs[i]), len(ys[i]), inDim, outDim)
		}
	}
	if epochs < 1 {
		epochs = 25
	}
	if lr <= 0 {
		lr = 0.015
	}
	if len(e.headMW) != len(e.Checkpoint.Members) {
		e.initAdamState()
	}

	if ck.NumSamples == 0 {
		ck.XMean = make([]float64, inDim)
		ck.XStd = make([]float64, inDim)
		ck.YMean = make([]float64, outDim)
		ck.YStd = make([]float64, outDim)
		for i := 0; i < n; i++ {
			for d := 0; d < inDim; d++ {
				ck.XMean[d] += xs[i][d]
			}
			for d := 0; d < outDim; d++ {
				ck.YMean[d] += ys[i][d]
			}
		}
		invN := 1.0 / float64(n)
		for d := range ck.XMean {
			ck.XMean[d] *= invN
		}
		for d := range ck.YMean {
			ck.YMean[d] *= invN
		}
		for i := 0; i < n; i++ {
			for d := 0; d < inDim; d++ {
				diff := xs[i][d] - ck.XMean[d]
				ck.XStd[d] += diff * diff
			}
			for d := 0; d < outDim; d++ {
				diff := ys[i][d] - ck.YMean[d]
				ck.YStd[d] += diff * diff
			}
		}
		for d := range ck.XStd {
			ck.XStd[d] = math.Sqrt(ck.XStd[d] * invN)
			if ck.XStd[d] < 1e-6 {
				ck.XStd[d] = 1.0
			}
		}
		for d := range ck.YStd {
			ck.YStd[d] = math.Sqrt(ck.YStd[d] * invN)
			if ck.YStd[d] < 1e-6 {
				ck.YStd[d] = 1.0
			}
		}
	}

	xNorm := make([][]float64, n)
	yNorm := make([][]float64, n)
	for i := 0; i < n; i++ {
		xn := make([]float64, inDim)
		for d := 0; d < inDim; d++ {
			std := ck.XStd[d]
			if std < 1e-8 {
				std = 1.0
			}
			xn[d] = (xs[i][d] - ck.XMean[d]) / std
		}
		yn := make([]float64, outDim)
		for d := 0; d < outDim; d++ {
			std := ck.YStd[d]
			if std < 1e-8 {
				std = 1.0
			}
			yn[d] = (ys[i][d] - ck.YMean[d]) / std
		}
		xNorm[i] = xn
		yNorm[i] = yn
	}

	const (
		beta1 = 0.9
		beta2 = 0.999
		eps   = 1e-8
	)
	invN := 1.0 / float64(n)
	hBuf := make([]float64, hDim)
	tmp1 := make([]float64, hDim)
	tmp2 := make([]float64, hDim)

	for mi := range ck.Members {
		mem := &ck.Members[mi]
		feats := make([][]float64, n)
		for i := 0; i < n; i++ {
			fOut := make([]float64, hDim)
			mem.forwardFeatures(xNorm[i], ck.LayerNormEps, ck.Activation, hBuf, tmp1, tmp2, fOut)
			feats[i] = fOut
		}

		headOut := make([]float64, 2*outDim)
		gW := make([]float64, len(mem.Head.W))
		gB := make([]float64, len(mem.Head.B))

		for ep := 0; ep < epochs; ep++ {
			for k := range gW {
				gW[k] = 0
			}
			for k := range gB {
				gB[k] = 0
			}
			for i := 0; i < n; i++ {
				fVec := feats[i]
				linearInto(&mem.Head, fVec, headOut)
				for d := 0; d < outDim; d++ {
					mu := headOut[d]
					lv := headOut[outDim+d]
					if lv < -10.0 {
						lv = -10.0
					} else if lv > 4.0 {
						lv = 4.0
					}
					invVar := math.Exp(-lv)
					diff := mu - yNorm[i][d]
					dMu := invN * invVar * diff
					dLv := invN * 0.5 * (1.0 - invVar*diff*diff)

					gB[d] += dMu
					gB[outDim+d] += dLv
					offMu := d * hDim
					offLv := (outDim + d) * hDim
					for j := 0; j < hDim; j++ {
						gW[offMu+j] += dMu * fVec[j]
						gW[offLv+j] += dLv * fVec[j]
					}
				}
			}

			step := e.step + ep + 1
			bc1 := 1.0 - math.Pow(beta1, float64(step))
			bc2 := 1.0 - math.Pow(beta2, float64(step))
			for k := range mem.Head.W {
				g := gW[k] + 1e-4*mem.Head.W[k]
				e.headMW[mi][k] = beta1*e.headMW[mi][k] + (1.0-beta1)*g
				e.headVW[mi][k] = beta2*e.headVW[mi][k] + (1.0-beta2)*g*g
				mem.Head.W[k] -= lr * (e.headMW[mi][k] / bc1) / (math.Sqrt(e.headVW[mi][k]/bc2) + eps)
			}
			for k := range mem.Head.B {
				g := gB[k]
				e.headMB[mi][k] = beta1*e.headMB[mi][k] + (1.0-beta1)*g
				e.headVB[mi][k] = beta2*e.headVB[mi][k] + (1.0-beta2)*g*g
				mem.Head.B[k] -= lr * (e.headMB[mi][k] / bc1) / (math.Sqrt(e.headVB[mi][k]/bc2) + eps)
			}
		}
	}
	e.step += epochs

	ssRes, ssTot, absErr := 0.0, 0.0, 0.0
	perRes := make([]float64, outDim)
	perTot := make([]float64, outDim)
	perMAE := make([]float64, outDim)
	covered := 0
	for i := 0; i < n; i++ {
		pred := e.Predict(xs[i])
		for d := 0; d < outDim; d++ {
			diff := ys[i][d] - pred.Mean[d]
			ssRes += diff * diff
			absErr += math.Abs(diff)
			tot := ys[i][d] - ck.YMean[d]
			ssTot += tot * tot
			perRes[d] += diff * diff
			perTot[d] += tot * tot
			perMAE[d] += math.Abs(diff)
			if math.Abs(diff) <= 1.96*math.Max(1e-6, pred.TotalStd[d]) {
				covered++
			}
		}
	}
	valR2 = 1.0
	if ssTot > 1e-12 {
		valR2 = 1.0 - ssRes/ssTot
	}
	valMAE = absErr / float64(n*outDim)
	cov95 = float64(covered) / float64(n*outDim)

	r2Per := make([]float64, outDim)
	maePer := make([]float64, outDim)
	for d := 0; d < outDim; d++ {
		if perTot[d] > 1e-12 {
			r2Per[d] = 1.0 - perRes[d]/perTot[d]
		} else {
			r2Per[d] = 1.0
		}
		maePer[d] = perMAE[d] / float64(n)
	}
	ck.ValR2 = valR2
	ck.ValMAE = valMAE
	ck.ValR2PerOutput = r2Per
	ck.ValMAEPerOutput = maePer
	ck.Coverage95 = cov95
	ck.NumSamples += n
	return valR2, valMAE, cov95, nil
}
