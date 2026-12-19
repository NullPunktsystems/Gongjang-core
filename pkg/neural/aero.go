package neural

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
)

// ErrAeroUnknownTask is returned when a requested task ID is absent from an AeroModel.
var ErrAeroUnknownTask = errors.New("neural: unknown aero task id")

// AeroTaskSpec defines one domain task inside a unified multi-task Aero checkpoint.
// InputAsinhScale and OutputAsinhScale apply smooth invertible asinh(z/s) transforms
// on heavy-tailed channels when s > 0 (s == 0 is the exact identity transform).
// ActiveBlocks optionally stops execution after the first K shared blocks (0 = all blocks).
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
	ActiveBlocks     int       `json:"active_blocks,omitempty"`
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

// AeroBlockAdapter holds an optional per-task nonlinear low-rank bottleneck adapter
// executed in parallel inside a shared block: r += Up(Act(Down(u))).
type AeroBlockAdapter struct {
	Down DenseParams `json:"down"` // HiddenDim -> Rank
	Up   DenseParams `json:"up"`   // Rank -> HiddenDim
}

// AeroTaskAdapter holds task-specific input projection, FiLM conditioning,
// optional per-block nonlinear LoRA adapters, output head ([mu_norm, logvar_norm]),
// and direct linear residual skip.
type AeroTaskAdapter struct {
	InputProj     DenseParams        `json:"input_proj"`
	TaskBias      []float64          `json:"task_bias"`
	BlockFiLM     []AeroFiLM         `json:"block_film"`
	BlockAdapters []AeroBlockAdapter `json:"block_adapters,omitempty"`
	Head          DenseParams        `json:"head"`
	Skip          DenseParams        `json:"skip"`
}

// AeroMember is one member of a unified multi-task FiLM-ResNet deep ensemble.
// Blocks and FinalLN are shared across all tasks; Tasks maps task ID -> adapter.
type AeroMember struct {
	Blocks   []ResNetBlock                `json:"blocks"`
	FinalLN  LayerNormParams              `json:"final_ln"`
	Tasks    map[string]AeroTaskAdapter   `json:"tasks"`
	Policies map[string]AeroPolicyAdapter `json:"policies,omitempty"`
	Intents  map[string]AeroIntentAdapter `json:"intents,omitempty"`
}

// AeroCheckpoint is the versioned JSON / JSON.GZ schema for unified multi-task
// Aero checkpoints ("aero_film_resnet_ensemble_v1").
type AeroCheckpoint struct {
	Name         string                    `json:"name"`
	Version      string                    `json:"version"`
	Architecture string                    `json:"architecture"`
	TrainedOnGPU string                    `json:"trained_on_gpu,omitempty"`
	TotalSamples int                       `json:"total_samples,omitempty"`
	HiddenDim    int                       `json:"hidden_dim"`
	NumBlocks    int                       `json:"num_blocks"`
	Activation   string                    `json:"activation,omitempty"`
	LayerNormEps float64                   `json:"layer_norm_eps"`
	Tasks        map[string]AeroTaskSpec   `json:"tasks"`
	Policies     map[string]AeroPolicySpec `json:"policies,omitempty"`
	Intents      map[string]AeroIntentSpec `json:"intents,omitempty"`
	Members      []AeroMember              `json:"members"`
}

type aeroFusedBlock struct {
	fc1 denseF32W
	fc2 denseF32W
}

type aeroFusedMember struct {
	blocks  []aeroFusedBlock
	finalLN LayerNormParams
}

type aeroFusedAdapter struct {
	inputProj  denseF32W         // TaskBias pre-fused into B
	fusedLN    []LayerNormParams // Block LN pre-fused with Task FiLM
	hasLoRA    bool
	loraRank   int
	loraDown   []denseF32W
	loraUp     []denseF32W
	head       denseF32W
	skip       denseF32W
}

type aeroPreparedTask struct {
	spec         AeroTaskSpec
	inDim        int
	outDim       int
	activeBlocks int
	maxLoRARank  int
	invXStd      []float64
	yStdSafe     []float64
	calibScale   float64
	adapters     []aeroFusedAdapter
}

// AeroModel executes zero-allocation pure-Go inference and exact analytical input
// gradients across all tasks fused into one unified AeroCheckpoint.
type AeroModel struct {
	Checkpoint AeroCheckpoint
	members    []aeroFusedMember
	tasks      map[string]*aeroPreparedTask
	taskIDs    []string
	policies   map[string]*aeroPreparedPolicy
	policyIDs  []string
	intents    map[string]*aeroPreparedIntent
	intentIDs  []string
}

type aeroScratch struct {
	buf []float64
}

var aeroScratchPool = sync.Pool{
	New: func() any { return &aeroScratch{} },
}

const aeroAsinhClamp = 20.0

// LoadAeroCheckpoint decodes, validates, and pre-fuses a JSON AeroCheckpoint
// (converting weights to float32 for 2x cache bandwidth while preserving float64
// arithmetic, and fusing LayerNorm+FiLM and InputProj.B+TaskBias at load time).
func LoadAeroCheckpoint(data []byte) (*AeroModel, error) {
	var ck AeroCheckpoint
	if err := fastjson.Unmarshal(data, &ck); err != nil {
		return nil, fmt.Errorf("neural: decode aero checkpoint: %w", err)
	}
	if ck.HiddenDim <= 0 || ck.NumBlocks < 0 || len(ck.Members) == 0 || (len(ck.Tasks) == 0 && len(ck.Policies) == 0 && len(ck.Intents) == 0) {
		return nil, errors.New("neural: invalid aero checkpoint dimensions")
	}
	if ck.LayerNormEps <= 0 {
		ck.LayerNormEps = 1e-5
	}
	if ck.Activation == "" {
		ck.Activation = "silu"
	}

	mCount := len(ck.Members)
	fusedMembers := make([]aeroFusedMember, mCount)
	for mi := range ck.Members {
		mem := &ck.Members[mi]
		if len(mem.Blocks) != ck.NumBlocks {
			return nil, fmt.Errorf("neural: aero member %d block count %d != %d", mi, len(mem.Blocks), ck.NumBlocks)
		}
		if len(mem.FinalLN.Gamma) != ck.HiddenDim || len(mem.FinalLN.Beta) != ck.HiddenDim {
			return nil, fmt.Errorf("neural: aero member %d final_ln dim mismatch", mi)
		}
		fBlocks := make([]aeroFusedBlock, ck.NumBlocks)
		for bi := range mem.Blocks {
			b := &mem.Blocks[bi]
			if len(b.LN.Gamma) != ck.HiddenDim || len(b.LN.Beta) != ck.HiddenDim ||
				b.FC1.InDim != ck.HiddenDim || b.FC1.OutDim != ck.HiddenDim ||
				b.FC2.InDim != ck.HiddenDim || b.FC2.OutDim != ck.HiddenDim ||
				len(b.FC1.W) != ck.HiddenDim*ck.HiddenDim || len(b.FC1.B) != ck.HiddenDim ||
				len(b.FC2.W) != ck.HiddenDim*ck.HiddenDim || len(b.FC2.B) != ck.HiddenDim {
				return nil, fmt.Errorf("neural: aero member %d block %d weight shape mismatch", mi, bi)
			}
			fBlocks[bi] = aeroFusedBlock{
				fc1: makeDenseF32W(&b.FC1),
				fc2: makeDenseF32W(&b.FC2),
			}
		}
		fusedMembers[mi] = aeroFusedMember{
			blocks:  fBlocks,
			finalLN: mem.FinalLN,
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

		activeBlocks := ck.NumBlocks
		if spec.ActiveBlocks > 0 && spec.ActiveBlocks <= ck.NumBlocks {
			activeBlocks = spec.ActiveBlocks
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

		maxRank := 0
		adapters := make([]aeroFusedAdapter, mCount)
		for mi := 0; mi < mCount; mi++ {
			mem := &ck.Members[mi]
			ad, ok := mem.Tasks[id]
			if !ok {
				return nil, fmt.Errorf("neural: aero member %d missing adapter for task %q", mi, id)
			}
			if ad.InputProj.InDim != inDim || ad.InputProj.OutDim != ck.HiddenDim ||
				len(ad.InputProj.W) != inDim*ck.HiddenDim || len(ad.InputProj.B) != ck.HiddenDim ||
				len(ad.TaskBias) != ck.HiddenDim || len(ad.BlockFiLM) < activeBlocks ||
				ad.Head.InDim != ck.HiddenDim || ad.Head.OutDim != 2*outDim ||
				len(ad.Head.W) != ck.HiddenDim*2*outDim || len(ad.Head.B) != 2*outDim ||
				ad.Skip.InDim != inDim || ad.Skip.OutDim != outDim ||
				len(ad.Skip.W) != inDim*outDim || len(ad.Skip.B) != outDim {
				return nil, fmt.Errorf("neural: aero member %d task %q adapter shape mismatch", mi, id)
			}

			// Pre-fuse InputProj.B + TaskBias
			inProj := makeDenseF32W(&ad.InputProj)
			for j := 0; j < ck.HiddenDim; j++ {
				inProj.B[j] += ad.TaskBias[j]
			}

			// Pre-fuse Block LayerNorm + Task FiLM:
			// (1 + f.Gamma) * (ln.Gamma * xHat + ln.Beta) + f.Beta
			fusedLN := make([]LayerNormParams, activeBlocks)
			for bi := 0; bi < activeBlocks; bi++ {
				f := &ad.BlockFiLM[bi]
				if len(f.Gamma) != ck.HiddenDim || len(f.Beta) != ck.HiddenDim {
					return nil, fmt.Errorf("neural: aero member %d task %q block %d FiLM mismatch", mi, id, bi)
				}
				ln := &mem.Blocks[bi].LN
				fg := make([]float64, ck.HiddenDim)
				fb := make([]float64, ck.HiddenDim)
				for j := 0; j < ck.HiddenDim; j++ {
					scale := 1.0 + f.Gamma[j]
					fg[j] = scale * ln.Gamma[j]
					fb[j] = scale*ln.Beta[j] + f.Beta[j]
				}
				fusedLN[bi] = LayerNormParams{Gamma: fg, Beta: fb}
			}

			fa := aeroFusedAdapter{
				inputProj: inProj,
				fusedLN:   fusedLN,
				head:      makeDenseF32W(&ad.Head),
				skip:      makeDenseF32W(&ad.Skip),
			}

			if len(ad.BlockAdapters) > 0 {
				if len(ad.BlockAdapters) < activeBlocks {
					return nil, fmt.Errorf("neural: aero member %d task %q block_adapters count %d < %d", mi, id, len(ad.BlockAdapters), activeBlocks)
				}
				rank := ad.BlockAdapters[0].Down.OutDim
				if rank <= 0 {
					return nil, fmt.Errorf("neural: aero member %d task %q invalid adapter rank %d", mi, id, rank)
				}
				fa.hasLoRA = true
				fa.loraRank = rank
				if rank > maxRank {
					maxRank = rank
				}
				fa.loraDown = make([]denseF32W, activeBlocks)
				fa.loraUp = make([]denseF32W, activeBlocks)
				for bi := 0; bi < activeBlocks; bi++ {
					ba := &ad.BlockAdapters[bi]
					if ba.Down.InDim != ck.HiddenDim || ba.Down.OutDim != rank ||
						len(ba.Down.W) != ck.HiddenDim*rank || len(ba.Down.B) != rank ||
						ba.Up.InDim != rank || ba.Up.OutDim != ck.HiddenDim ||
						len(ba.Up.W) != rank*ck.HiddenDim || len(ba.Up.B) != ck.HiddenDim {
						return nil, fmt.Errorf("neural: aero member %d task %q block %d adapter shape mismatch", mi, id, bi)
					}
					fa.loraDown[bi] = makeDenseF32W(&ba.Down)
					fa.loraUp[bi] = makeDenseF32W(&ba.Up)
				}
			}

			adapters[mi] = fa
		}

		prepared[id] = &aeroPreparedTask{
			spec:         spec,
			inDim:        inDim,
			outDim:       outDim,
			activeBlocks: activeBlocks,
			maxLoRARank:  maxRank,
			invXStd:      invX,
			yStdSafe:     ySafe,
			calibScale:   cal,
			adapters:     adapters,
		}
	}

	preparedPolicies, policyIDs, err := prepareAeroPolicies(&ck)
	if err != nil {
		return nil, err
	}
	preparedIntents, intentIDs, err := prepareAeroIntents(&ck)
	if err != nil {
		return nil, err
	}

	return &AeroModel{
		Checkpoint: ck,
		members:    fusedMembers,
		tasks:      prepared,
		taskIDs:    taskIDs,
		policies:   preparedPolicies,
		policyIDs:  policyIDs,
		intents:    preparedIntents,
		intentIDs:  intentIDs,
	}, nil
}

// LoadAeroCheckpointGZ decompresses and loads a gzip-compressed AeroCheckpoint.
func LoadAeroCheckpointGZ(gzData []byte) (*AeroModel, error) {
	gr, err := borrowNeuralGzipReader(bytes.NewReader(gzData))
	if err != nil {
		return nil, fmt.Errorf("neural: gzip aero checkpoint: %w", err)
	}
	defer releaseNeuralGzipReader(gr)

	capHint := gzipCapHint(gzData, maxAeroDecompressedBytes)
	buf := getNeuralDecompBuf(capHint, maxAeroDecompressedBytes)
	defer putNeuralDecompBuf(buf)

	if _, err := buf.ReadFrom(io.LimitReader(gr, maxAeroDecompressedBytes+1)); err != nil {
		return nil, fmt.Errorf("neural: read gzip aero checkpoint: %w", err)
	}
	if buf.Len() > maxAeroDecompressedBytes {
		return nil, fmt.Errorf("neural: gzip aero checkpoint exceeds %d bytes", maxAeroDecompressedBytes)
	}
	return LoadAeroCheckpoint(buf.Bytes())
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
			for _, ba := range ad.BlockAdapters {
				total += len(ba.Down.W) + len(ba.Down.B) + len(ba.Up.W) + len(ba.Up.B)
			}
			total += len(ad.Head.W) + len(ad.Head.B) + len(ad.Skip.W) + len(ad.Skip.B)
		}
		for _, pad := range mem.Policies {
			total += len(pad.InputProj.W) + len(pad.InputProj.B) + len(pad.PolicyBias)
			for _, f := range pad.BlockFiLM {
				total += len(f.Gamma) + len(f.Beta)
			}
			for _, ba := range pad.BlockAdapters {
				total += len(ba.Down.W) + len(ba.Down.B) + len(ba.Up.W) + len(ba.Up.B)
			}
			total += len(pad.RouterHead.W) + len(pad.RouterHead.B) + len(pad.RouterSkip.W) + len(pad.RouterSkip.B)
			for _, ah := range pad.ArgHeads {
				total += len(ah.FilmGamma) + len(ah.FilmBeta) + len(ah.Head.W) + len(ah.Head.B) + len(ah.Skip.W) + len(ah.Skip.B)
			}
		}
		for _, iad := range mem.Intents {
			total += len(iad.EmbedQ8B) + len(iad.EmbedQ8) + len(iad.EmbedW) + len(iad.EmbedScale)
			total += len(iad.EmbedLN.Gamma) + len(iad.EmbedLN.Beta)
			total += len(iad.FC1.W) + len(iad.FC1.B)
			total += len(iad.BlockLN.Gamma) + len(iad.BlockLN.Beta)
			total += len(iad.BlockFC1.W) + len(iad.BlockFC1.B) + len(iad.BlockFC2.W) + len(iad.BlockFC2.B)
			total += len(iad.FinalLN.Gamma) + len(iad.FinalLN.Beta)
			total += len(iad.GoalHead.W) + len(iad.GoalHead.B) + len(iad.MaskHead.W) + len(iad.MaskHead.B)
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

// applyAeroActInPlace applies the activation in-place. For the default SiLU
// activation it uses an inline range-reduced degree-9 polynomial exp accurate
// to < 2e-11 across [-30, 30] to avoid per-element math.Exp call overhead.
func applyAeroActInPlace(v []float64, act string) {
	if act != "" && act != "silu" {
		applyActivationInPlace(v, act)
		return
	}
	if applySiLUFastInPlace(v) {
		return
	}
	applySiLUScalarInPlace(v)
}

func applySiLUScalarInPlace(v []float64) {
	const (
		log2e = 1.4426950408889634074
		ln2Hi = 0.69314718036912381649
		ln2Lo = 1.90821492927058770002e-10
	)
	for i, z := range v {
		if z < -30.0 {
			v[i] = 0
			continue
		}
		if z > 30.0 {
			continue
		}
		x := -z
		kf := math.RoundToEven(x * log2e)
		r := (x - kf*ln2Hi) - kf*ln2Lo
		// Degree-9 Taylor polynomial on |r| <= 0.347 (max rel error < 2e-11).
		p := 1.0 + r*(1.0+r*(0.5+r*(1.0/6.0+r*(1.0/24.0+r*(1.0/120.0+r*(1.0/720.0+r*(1.0/5040.0+r*(1.0/40320.0+r*(1.0/362880.0)))))))))
		pow2 := math.Float64frombits(uint64(int64(kf)+1023) << 52)
		v[i] = z / (1.0 + pow2*p)
	}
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
	mCount := len(m.members)
	activeBlocks := pt.activeBlocks

	need := inDim + 3*outDim + 4*hDim + 2*outDim + pt.maxLoRARank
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
	loraBuf := buf[off : off+pt.maxLoRARank]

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
		mem := &m.members[mi]
		ad := &pt.adapters[mi]

		linearF32WInto(&ad.inputProj, xNorm, h)
		for bi := 0; bi < activeBlocks; bi++ {
			blk := &mem.blocks[bi]
			// Fused LayerNorm + FiLM in one pass
			layerNormFastInto(&ad.fusedLN[bi], h, tmp1, ck.LayerNormEps)
			linearF32WInto(&blk.fc1, tmp1, tmp2)
			applyAeroActInPlace(tmp2, ck.Activation)
			linearF32WAddInto(&blk.fc2, tmp2, h)
			if ad.hasLoRA {
				lb := loraBuf[:ad.loraRank]
				linearF32WInto(&ad.loraDown[bi], tmp1, lb)
				applyAeroActInPlace(lb, ck.Activation)
				linearF32WAddInto(&ad.loraUp[bi], lb, h)
			}
		}
		layerNormFastInto(&mem.finalLN, h, feat, ck.LayerNormEps)
		linearF32WInto(&ad.head, feat, headOut)
		linearF32WAddInto(&ad.skip, xNorm, headOut[:outDim])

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
