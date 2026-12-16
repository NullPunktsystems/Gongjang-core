package neural

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"sync"
)

// ErrAeroUnknownTask is returned when a requested task ID is absent from an AeroModel.
var ErrAeroUnknownTask = errors.New("neural: unknown aero task id")

// AeroTaskSpec defines one domain task inside a unified multi-task Aero checkpoint.
// InputAsinhScale and OutputAsinhScale apply smooth invertible asinh(z/s) transforms
// on heavy-tailed channels when s > 0 (s == 0 is the exact identity transform).
type AeroTaskSpec struct {
	ID               string    `json:"id"`
	App              string    `json:"app,omitempty"`
	Suite            string    `json:"suite,omitempty"`
	InputNames       []string  `json:"input_names"`
	OutputNames      []string  `json:"output_names"`
	XMean            []float64 `json:"x_mean"`
	XStd             []float64 `json:"x_std"`
	YMean            []float64 `json:"y_mean"`
	YStd             []float64 `json:"y_std"`
	InputAsinhScale  []float64 `json:"input_asinh_scale,omitempty"`
	OutputAsinhScale []float64 `json:"output_asinh_scale,omitempty"`
	CalibScale       float64   `json:"calib_scale,omitempty"`
	NumSamples       int       `json:"num_samples,omitempty"`
	ValR2            float64   `json:"val_r2,omitempty"`
	ValMAE           float64   `json:"val_mae,omitempty"`
	Coverage95       float64   `json:"coverage_95,omitempty"`
}

// AeroFiLM holds per-task Feature-wise Linear Modulation parameters applied after
// each shared block's LayerNorm: u = (1 + Gamma) * u + Beta.
type AeroFiLM struct {
	Gamma []float64 `json:"gamma"`
	Beta  []float64 `json:"beta"`
}

// AeroTaskAdapter holds task-specific input projection, FiLM conditioning,
// output head ([mu_norm, logvar_norm]), and direct linear residual skip.
type AeroTaskAdapter struct {
	InputProj DenseParams `json:"input_proj"`
	TaskBias  []float64   `json:"task_bias"`
	BlockFiLM []AeroFiLM  `json:"block_film"`
	Head      DenseParams `json:"head"`
	Skip      DenseParams `json:"skip"`
}

// AeroMember is one member of a unified multi-task FiLM-ResNet deep ensemble.
// Blocks and FinalLN are shared across all tasks; Tasks maps task ID -> adapter.
type AeroMember struct {
	Blocks  []ResNetBlock              `json:"blocks"`
	FinalLN LayerNormParams            `json:"final_ln"`
	Tasks   map[string]AeroTaskAdapter `json:"tasks"`
}

// AeroCheckpoint is the versioned JSON / JSON.GZ schema for unified multi-task
// Aero checkpoints ("aero_film_resnet_ensemble_v1").
type AeroCheckpoint struct {
	Name         string                  `json:"name"`
	Version      string                  `json:"version"`
	Architecture string                  `json:"architecture"`
	TrainedOnGPU string                  `json:"trained_on_gpu,omitempty"`
	TotalSamples int                     `json:"total_samples,omitempty"`
	HiddenDim    int                     `json:"hidden_dim"`
	NumBlocks    int                     `json:"num_blocks"`
	Activation   string                  `json:"activation,omitempty"`
	LayerNormEps float64                 `json:"layer_norm_eps"`
	Tasks        map[string]AeroTaskSpec `json:"tasks"`
	Members      []AeroMember            `json:"members"`
}

type aeroPreparedTask struct {
	spec       AeroTaskSpec
	inDim      int
	outDim     int
	invXStd    []float64
	yStdSafe   []float64
	calibScale float64
	adapters   []*AeroTaskAdapter
}

// AeroModel executes zero-allocation pure-Go inference and exact analytical input
// gradients across all tasks fused into one unified AeroCheckpoint.
type AeroModel struct {
	Checkpoint AeroCheckpoint
	tasks      map[string]*aeroPreparedTask
	taskIDs    []string
}

type aeroScratch struct {
	buf []float64
}

var aeroScratchPool = sync.Pool{
	New: func() any { return &aeroScratch{} },
}

const aeroAsinhClamp = 20.0

// LoadAeroCheckpoint decodes and validates a JSON AeroCheckpoint.
func LoadAeroCheckpoint(data []byte) (*AeroModel, error) {
	var ck AeroCheckpoint
	if err := json.Unmarshal(data, &ck); err != nil {
		return nil, fmt.Errorf("neural: decode aero checkpoint: %w", err)
	}
	if ck.HiddenDim <= 0 || ck.NumBlocks < 0 || len(ck.Members) == 0 || len(ck.Tasks) == 0 {
		return nil, errors.New("neural: invalid aero checkpoint dimensions")
	}
	if ck.LayerNormEps <= 0 {
		ck.LayerNormEps = 1e-5
	}
	if ck.Activation == "" {
		ck.Activation = "silu"
	}

	mCount := len(ck.Members)
	for mi := range ck.Members {
		mem := &ck.Members[mi]
		if len(mem.Blocks) != ck.NumBlocks {
			return nil, fmt.Errorf("neural: aero member %d block count %d != %d", mi, len(mem.Blocks), ck.NumBlocks)
		}
		if len(mem.FinalLN.Gamma) != ck.HiddenDim || len(mem.FinalLN.Beta) != ck.HiddenDim {
			return nil, fmt.Errorf("neural: aero member %d final_ln dim mismatch", mi)
		}
		for bi := range mem.Blocks {
			b := &mem.Blocks[bi]
			if len(b.LN.Gamma) != ck.HiddenDim || len(b.LN.Beta) != ck.HiddenDim ||
				b.FC1.InDim != ck.HiddenDim || b.FC1.OutDim != ck.HiddenDim ||
				b.FC2.InDim != ck.HiddenDim || b.FC2.OutDim != ck.HiddenDim ||
				len(b.FC1.W) != ck.HiddenDim*ck.HiddenDim || len(b.FC1.B) != ck.HiddenDim ||
				len(b.FC2.W) != ck.HiddenDim*ck.HiddenDim || len(b.FC2.B) != ck.HiddenDim {
				return nil, fmt.Errorf("neural: aero member %d block %d weight shape mismatch", mi, bi)
			}
		}
	}

	taskIDs := make([]string, 0, len(ck.Tasks))
	for id := range ck.Tasks {
		taskIDs = append(taskIDs, id)
	}
	sort.Strings(taskIDs)

	prepared := make(map[string]*aeroPreparedTask, len(ck.Tasks))
	for _, id := range taskIDs {
		spec := ck.Tasks[id]
		if spec.ID == "" {
			spec.ID = id
		}
		inDim := len(spec.InputNames)
		outDim := len(spec.OutputNames)
		if inDim <= 0 || outDim <= 0 || len(spec.XMean) != inDim || len(spec.XStd) != inDim ||
			len(spec.YMean) != outDim || len(spec.YStd) != outDim {
			return nil, fmt.Errorf("neural: aero task %q invalid feature/target stats", id)
		}
		if len(spec.InputAsinhScale) != 0 && len(spec.InputAsinhScale) != inDim {
			return nil, fmt.Errorf("neural: aero task %q input_asinh_scale length mismatch", id)
		}
		if len(spec.OutputAsinhScale) != 0 && len(spec.OutputAsinhScale) != outDim {
			return nil, fmt.Errorf("neural: aero task %q output_asinh_scale length mismatch", id)
		}

		invX := make([]float64, inDim)
		for i := 0; i < inDim; i++ {
			s := spec.XStd[i]
			if s < 1e-8 || math.IsNaN(s) || math.IsInf(s, 0) {
				s = 1.0
			}
			invX[i] = 1.0 / s
		}
		ySafe := make([]float64, outDim)
		for d := 0; d < outDim; d++ {
			s := spec.YStd[d]
			if s < 1e-8 || math.IsNaN(s) || math.IsInf(s, 0) {
				s = 1.0
			}
			ySafe[d] = s
		}
		cal := spec.CalibScale
		if cal <= 0 || math.IsNaN(cal) || math.IsInf(cal, 0) {
			cal = 1.0
		}

		adapters := make([]*AeroTaskAdapter, mCount)
		for mi := 0; mi < mCount; mi++ {
			ad, ok := ck.Members[mi].Tasks[id]
			if !ok {
				return nil, fmt.Errorf("neural: aero member %d missing adapter for task %q", mi, id)
			}
			if ad.InputProj.InDim != inDim || ad.InputProj.OutDim != ck.HiddenDim ||
				len(ad.InputProj.W) != inDim*ck.HiddenDim || len(ad.InputProj.B) != ck.HiddenDim ||
				len(ad.TaskBias) != ck.HiddenDim || len(ad.BlockFiLM) != ck.NumBlocks ||
				ad.Head.InDim != ck.HiddenDim || ad.Head.OutDim != 2*outDim ||
				len(ad.Head.W) != ck.HiddenDim*2*outDim || len(ad.Head.B) != 2*outDim ||
				ad.Skip.InDim != inDim || ad.Skip.OutDim != outDim ||
				len(ad.Skip.W) != inDim*outDim || len(ad.Skip.B) != outDim {
				return nil, fmt.Errorf("neural: aero member %d task %q adapter shape mismatch", mi, id)
			}
			for bi := 0; bi < ck.NumBlocks; bi++ {
				if len(ad.BlockFiLM[bi].Gamma) != ck.HiddenDim || len(ad.BlockFiLM[bi].Beta) != ck.HiddenDim {
					return nil, fmt.Errorf("neural: aero member %d task %q block %d FiLM mismatch", mi, id, bi)
				}
			}
			// Re-store into map entry copy so pointer stays stable for model lifetime.
			adCopy := ad
			adapters[mi] = &adCopy
		}

		prepared[id] = &aeroPreparedTask{
			spec:       spec,
			inDim:      inDim,
			outDim:     outDim,
			invXStd:    invX,
			yStdSafe:   ySafe,
			calibScale: cal,
			adapters:   adapters,
		}
	}

	return &AeroModel{
		Checkpoint: ck,
		tasks:      prepared,
		taskIDs:    taskIDs,
	}, nil
}

// LoadAeroCheckpointGZ decompresses and loads a gzip-compressed AeroCheckpoint.
func LoadAeroCheckpointGZ(gzData []byte) (*AeroModel, error) {
	gr, err := gzip.NewReader(bytes.NewReader(gzData))
	if err != nil {
		return nil, fmt.Errorf("neural: gzip aero checkpoint: %w", err)
	}
	defer gr.Close()
	raw, err := io.ReadAll(gr)
	if err != nil {
		return nil, fmt.Errorf("neural: read gzip aero checkpoint: %w", err)
	}
	return LoadAeroCheckpoint(raw)
}

// TaskIDs returns the sorted list of task IDs supported by this AeroModel.
func (m *AeroModel) TaskIDs() []string {
	if m == nil {
		return nil
	}
	out := make([]string, len(m.taskIDs))
	copy(out, m.taskIDs)
	return out
}

// TaskSpec returns the metadata for one task ID.
func (m *AeroModel) TaskSpec(taskID string) (AeroTaskSpec, bool) {
	if m == nil {
		return AeroTaskSpec{}, false
	}
	pt, ok := m.tasks[taskID]
	if !ok {
		return AeroTaskSpec{}, false
	}
	return pt.spec, true
}

// ParamCount returns the total scalar parameter count across all members and adapters.
func (m *AeroModel) ParamCount() int {
	if m == nil {
		return 0
	}
	total := 0
	for mi := range m.Checkpoint.Members {
		mem := &m.Checkpoint.Members[mi]
		for bi := range mem.Blocks {
			b := &mem.Blocks[bi]
			total += len(b.LN.Gamma) + len(b.LN.Beta) + len(b.FC1.W) + len(b.FC1.B) + len(b.FC2.W) + len(b.FC2.B)
		}
		total += len(mem.FinalLN.Gamma) + len(mem.FinalLN.Beta)
		for _, ad := range mem.Tasks {
			total += len(ad.InputProj.W) + len(ad.InputProj.B) + len(ad.TaskBias)
			for _, f := range ad.BlockFiLM {
				total += len(f.Gamma) + len(f.Beta)
			}
			total += len(ad.Head.W) + len(ad.Head.B) + len(ad.Skip.W) + len(ad.Skip.B)
		}
	}
	return total
}

func aeroAsinhTransform(v, scale float64) float64 {
	if scale <= 0 {
		return v
	}
	return math.Asinh(v / scale)
}

func aeroAsinhDeriv(v, scale float64) float64 {
	if scale <= 0 {
		return 1.0
	}
	return 1.0 / math.Hypot(v, scale)
}

func aeroAsinhInverse(u, scale float64) (val, deriv float64) {
	if scale <= 0 {
		return u, 1.0
	}
	if u > aeroAsinhClamp {
		u = aeroAsinhClamp
	} else if u < -aeroAsinhClamp {
		u = -aeroAsinhClamp
	}
	return scale * math.Sinh(u), scale * math.Cosh(u)
}

// Predict executes pure-Go forward inference for taskID.
func (m *AeroModel) Predict(taskID string, x []float64) (ResNetPrediction, error) {
	var pred ResNetPrediction
	err := m.PredictInto(taskID, x, &pred)
	return pred, err
}

// PredictInto executes zero-allocation pure-Go forward inference for taskID,
// reusing dst slice capacities when already large enough.
func (m *AeroModel) PredictInto(taskID string, x []float64, dst *ResNetPrediction) error {
	if dst == nil {
		return nil
	}
	if m == nil {
		*dst = ResNetPrediction{}
		return ErrAeroUnknownTask
	}
	pt, ok := m.tasks[taskID]
	if !ok {
		*dst = ResNetPrediction{}
		return fmt.Errorf("%w: %s", ErrAeroUnknownTask, taskID)
	}

	ck := &m.Checkpoint
	inDim := pt.inDim
	outDim := pt.outDim
	hDim := ck.HiddenDim
	mCount := len(ck.Members)

	need := inDim + 3*outDim + 4*hDim + 3*outDim
	sc := aeroScratchPool.Get().(*aeroScratch)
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
	h := buf[off : off+hDim]
	off += hDim
	tmp1 := buf[off : off+hDim]
	off += hDim
	tmp2 := buf[off : off+hDim]
	off += hDim
	feat := buf[off : off+hDim]
	off += hDim
	headOut := buf[off : off+2*outDim]
	off += 2 * outDim
	skipOut := buf[off : off+outDim]

	clear(xNorm)
	clear(muNormMean)
	clear(muNormSqMean)
	clear(aleaNormVar)

	inScale := pt.spec.InputAsinhScale
	for i := 0; i < inDim && i < len(x); i++ {
		xv := x[i]
		if math.IsNaN(xv) || math.IsInf(xv, 0) {
			xv = pt.spec.XMean[i]
		}
		if len(inScale) == inDim && inScale[i] > 0 {
			xv = aeroAsinhTransform(xv, inScale[i])
		}
		xNorm[i] = (xv - pt.spec.XMean[i]) * pt.invXStd[i]
	}

	for mi := 0; mi < mCount; mi++ {
		mem := &ck.Members[mi]
		ad := pt.adapters[mi]

		linearInto(&ad.InputProj, xNorm, h)
		for j := 0; j < hDim; j++ {
			h[j] += ad.TaskBias[j]
		}
		for bi := range mem.Blocks {
			blk := &mem.Blocks[bi]
			film := &ad.BlockFiLM[bi]
			layerNormInto(&blk.LN, h, tmp1, ck.LayerNormEps)
			for j := 0; j < hDim; j++ {
				tmp1[j] = (1.0+film.Gamma[j])*tmp1[j] + film.Beta[j]
			}
			linearInto(&blk.FC1, tmp1, tmp2)
			applyActivationInPlace(tmp2, ck.Activation)
			linearInto(&blk.FC2, tmp2, tmp1)
			for j := 0; j < hDim; j++ {
				h[j] += tmp1[j]
			}
		}
		layerNormInto(&mem.FinalLN, h, feat, ck.LayerNormEps)
		linearInto(&ad.Head, feat, headOut)
		linearInto(&ad.Skip, xNorm, skipOut)

		for d := 0; d < outDim; d++ {
			mu := headOut[d] + skipOut[d]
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

	var mean, epiStd, aleaStd, totStd []float64
	if cap(dst.Mean) >= outDim && cap(dst.EpistemicStd) >= outDim && cap(dst.AleatoricStd) >= outDim && cap(dst.TotalStd) >= outDim {
		mean = dst.Mean[:outDim]
		epiStd = dst.EpistemicStd[:outDim]
		aleaStd = dst.AleatoricStd[:outDim]
		totStd = dst.TotalStd[:outDim]
	} else {
		outSlab := make([]float64, 4*outDim)
		mean = outSlab[0:outDim:outDim]
		epiStd = outSlab[outDim : 2*outDim : 2*outDim]
		aleaStd = outSlab[2*outDim : 3*outDim : 3*outDim]
		totStd = outSlab[3*outDim : 4*outDim : 4*outDim]
	}

	invM := 1.0 / float64(mCount)
	outScale := pt.spec.OutputAsinhScale
	cal := pt.calibScale
	for d := 0; d < outDim; d++ {
		muEns := muNormMean[d] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[d] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

		ys := pt.yStdSafe[d]
		uMean := muEns*ys + pt.spec.YMean[d]
		eU := math.Sqrt(eVarNorm) * ys * cal
		aU := math.Sqrt(aVarNorm) * ys * cal
		tU := math.Sqrt(totVarNorm) * ys * cal

		if len(outScale) == outDim && outScale[d] > 0 {
			physMean, jac := aeroAsinhInverse(uMean, outScale[d])
			mean[d] = physMean
			epiStd[d] = eU * jac
			aleaStd[d] = aU * jac
			totStd[d] = tU * jac
		} else {
			mean[d] = uMean
			epiStd[d] = eU
			aleaStd[d] = aU
			totStd[d] = tU
		}
	}

	aeroScratchPool.Put(sc)
	dst.Mean = mean
	dst.EpistemicStd = epiStd
	dst.AleatoricStd = aleaStd
	dst.TotalStd = totStd
	return nil
}

// ScalarGrad computes the ensemble prediction and exact analytical scalar gradient
// dL/dx = sum_d dLossDOut[d] * d(Mean[d])/dx across input transforms, FiLM blocks,
// direct skip connections, and inverse output transforms.
func (m *AeroModel) ScalarGrad(taskID string, x []float64, dLossDOut []float64) (ResNetPrediction, []float64, error) {
	if m == nil {
		return ResNetPrediction{}, nil, ErrAeroUnknownTask
	}
	pt, ok := m.tasks[taskID]
	if !ok {
		return ResNetPrediction{}, nil, fmt.Errorf("%w: %s", ErrAeroUnknownTask, taskID)
	}

	ck := &m.Checkpoint
	inDim := pt.inDim
	outDim := pt.outDim
	hDim := ck.HiddenDim
	nBlocks := ck.NumBlocks
	mCount := len(ck.Members)

	xNorm := make([]float64, inDim)
	dxNormDx := make([]float64, inDim)
	inScale := pt.spec.InputAsinhScale
	for i := 0; i < inDim; i++ {
		xv := pt.spec.XMean[i]
		if i < len(x) && !math.IsNaN(x[i]) && !math.IsInf(x[i], 0) {
			xv = x[i]
		}
		sc := 0.0
		if len(inScale) == inDim {
			sc = inScale[i]
		}
		xNorm[i] = (aeroAsinhTransform(xv, sc) - pt.spec.XMean[i]) * pt.invXStd[i]
		dxNormDx[i] = aeroAsinhDeriv(xv, sc) * pt.invXStd[i]
	}

	// Forward pass across members caching activations for exact backward pass
	type blockCache struct {
		lnXHat   []float64
		lnInvStd float64
		lnOut    []float64
		filmOut  []float64
		preAct   []float64
		actOut   []float64
	}
	type memberCache struct {
		blocks       []blockCache
		finalLNXHat  []float64
		finalLNInvSt float64
		feat         []float64
	}

	caches := make([]memberCache, mCount)
	headOut := make([]float64, 2*outDim)
	skipOut := make([]float64, outDim)
	muNormMean := make([]float64, outDim)
	muNormSqMean := make([]float64, outDim)
	aleaNormVar := make([]float64, outDim)

	for mi := 0; mi < mCount; mi++ {
		mem := &ck.Members[mi]
		ad := pt.adapters[mi]
		h := make([]float64, hDim)
		linearInto(&ad.InputProj, xNorm, h)
		for j := 0; j < hDim; j++ {
			h[j] += ad.TaskBias[j]
		}

		bc := make([]blockCache, nBlocks)
		for bi := 0; bi < nBlocks; bi++ {
			blk := &mem.Blocks[bi]
			film := &ad.BlockFiLM[bi]
			lnXHat := make([]float64, hDim)
			lnOut := make([]float64, hDim)
			invStd := layerNormForwardCache(&blk.LN, h, lnXHat, lnOut, ck.LayerNormEps)

			filmOut := make([]float64, hDim)
			for j := 0; j < hDim; j++ {
				filmOut[j] = (1.0+film.Gamma[j])*lnOut[j] + film.Beta[j]
			}
			preAct := make([]float64, hDim)
			linearInto(&blk.FC1, filmOut, preAct)
			actOut := make([]float64, hDim)
			copy(actOut, preAct)
			applyActivationInPlace(actOut, ck.Activation)
			resOut := make([]float64, hDim)
			linearInto(&blk.FC2, actOut, resOut)
			for j := 0; j < hDim; j++ {
				h[j] += resOut[j]
			}
			bc[bi] = blockCache{
				lnXHat:   lnXHat,
				lnInvStd: invStd,
				lnOut:    lnOut,
				filmOut:  filmOut,
				preAct:   preAct,
				actOut:   actOut,
			}
		}

		finalXHat := make([]float64, hDim)
		feat := make([]float64, hDim)
		finalInvStd := layerNormForwardCache(&mem.FinalLN, h, finalXHat, feat, ck.LayerNormEps)
		caches[mi] = memberCache{
			blocks:       bc,
			finalLNXHat:  finalXHat,
			finalLNInvSt: finalInvStd,
			feat:         feat,
		}

		linearInto(&ad.Head, feat, headOut)
		linearInto(&ad.Skip, xNorm, skipOut)
		for d := 0; d < outDim; d++ {
			mu := headOut[d] + skipOut[d]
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

	invM := 1.0 / float64(mCount)
	outScale := pt.spec.OutputAsinhScale
	cal := pt.calibScale
	mean := make([]float64, outDim)
	epiStd := make([]float64, outDim)
	aleaStd := make([]float64, outDim)
	totStd := make([]float64, outDim)
	dMuNorm := make([]float64, outDim)

	for d := 0; d < outDim; d++ {
		muEns := muNormMean[d] * invM
		eVarNorm := math.Max(0.0, muNormSqMean[d]*invM-muEns*muEns)
		aVarNorm := aleaNormVar[d] * invM
		totVarNorm := math.Max(0.0, eVarNorm+aVarNorm)

		ys := pt.yStdSafe[d]
		uMean := muEns*ys + pt.spec.YMean[d]
		eU := math.Sqrt(eVarNorm) * ys * cal
		aU := math.Sqrt(aVarNorm) * ys * cal
		tU := math.Sqrt(totVarNorm) * ys * cal

		jac := 1.0
		if len(outScale) == outDim && outScale[d] > 0 {
			mean[d], jac = aeroAsinhInverse(uMean, outScale[d])
			epiStd[d] = eU * jac
			aleaStd[d] = aU * jac
			totStd[d] = tU * jac
		} else {
			mean[d] = uMean
			epiStd[d] = eU
			aleaStd[d] = aU
			totStd[d] = tU
		}

		if d < len(dLossDOut) {
			dMuNorm[d] = dLossDOut[d] * jac * ys * invM
		}
	}

	// Exact backward pass across all members
	gradX := make([]float64, inDim)
	dFeat := make([]float64, hDim)
	dH := make([]float64, hDim)
	dAct := make([]float64, hDim)
	dFilm := make([]float64, hDim)
	dLNOut := make([]float64, hDim)
	dResIn := make([]float64, hDim)
	dXNorm := make([]float64, inDim)
	dXSkip := make([]float64, inDim)

	for mi := 0; mi < mCount; mi++ {
		mem := &ck.Members[mi]
		ad := pt.adapters[mi]
		mc := &caches[mi]

		// Head backward (mu is the first outDim rows of Head)
		clear(dFeat)
		for d := 0; d < outDim; d++ {
			g := dMuNorm[d]
			if g == 0 {
				continue
			}
			row := ad.Head.W[d*hDim : (d+1)*hDim]
			for j := 0; j < hDim; j++ {
				dFeat[j] += g * row[j]
			}
		}

		layerNormBackwardInto(&mem.FinalLN, mc.finalLNXHat, mc.finalLNInvSt, dFeat, dH)

		for bi := nBlocks - 1; bi >= 0; bi-- {
			blk := &mem.Blocks[bi]
			film := &ad.BlockFiLM[bi]
			bc := &mc.blocks[bi]

			linearBackwardInto(&blk.FC2, dH, dAct)
			for j := 0; j < hDim; j++ {
				dAct[j] *= resnetActDeriv(bc.preAct[j], ck.Activation)
			}
			linearBackwardInto(&blk.FC1, dAct, dFilm)
			for j := 0; j < hDim; j++ {
				dLNOut[j] = dFilm[j] * (1.0 + film.Gamma[j])
			}
			layerNormBackwardInto(&blk.LN, bc.lnXHat, bc.lnInvStd, dLNOut, dResIn)
			for j := 0; j < hDim; j++ {
				dH[j] += dResIn[j]
			}
		}

		linearBackwardInto(&ad.InputProj, dH, dXNorm)
		linearBackwardInto(&ad.Skip, dMuNorm, dXSkip)
		for i := 0; i < inDim; i++ {
			gradX[i] += (dXNorm[i] + dXSkip[i]) * dxNormDx[i]
		}
	}

	return ResNetPrediction{
		Mean:         mean,
		EpistemicStd: epiStd,
		AleatoricStd: aleaStd,
		TotalStd:     totStd,
	}, gradX, nil
}
