// Package fleet provides a shared, thread-safe lazy-loading runtime for
// embedded Pre-Norm ResNet-MLP neural surrogate and copilot fleets.
//
// Applications (Aperture, Trace, Keel, Camber) register their domain ModelSpecs
// and embedded weight filesystems onto Fleet to gain concurrent warming,
// runtime checkpoint overrides, analytical input gradients, status reporting,
// and deterministic fallback execution.
package fleet

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

// ErrNotTrained is returned when a requested model has neither a registered
// ensemble nor a loadable checkpoint.
var ErrNotTrained = errors.New("fleet: model checkpoint not trained or embedded")

// ModelID uniquely identifies a model inside a Fleet.
type ModelID string

// Loader fetches raw gzip-compressed or plain JSON checkpoint bytes by filename.
type Loader func(filename string) ([]byte, error)

// FallbackFunc provides an optional deterministic analytical estimate when a
// model checkpoint is not yet embedded or trained.
type FallbackFunc func(x []float64) neural.ResNetPrediction

// ModelSpec declares one model managed by a Fleet.
type ModelSpec struct {
	ID        ModelID
	Domain    string
	Filename  string
	InputDim  int
	OutputDim int
	Fallback  FallbackFunc
}

// ModelStatus reports the load state and validation metrics of one fleet model.
type ModelStatus struct {
	ID           ModelID `json:"id"`
	Domain       string  `json:"domain,omitempty"`
	Filename     string  `json:"filename"`
	Loaded       bool    `json:"loaded"`
	Name         string  `json:"name,omitempty"`
	Version      string  `json:"version,omitempty"`
	TrainedOnGPU string  `json:"trained_on_gpu,omitempty"`
	NumSamples   int     `json:"num_samples,omitempty"`
	ValR2        float64 `json:"val_r2,omitempty"`
	ValMAE       float64 `json:"val_mae,omitempty"`
	Coverage95   float64 `json:"coverage_95,omitempty"`
	InputDim     int     `json:"input_dim"`
	OutputDim    int     `json:"output_dim"`
}

// BatchRequest requests inference for one model inside EvaluateBatch.
type BatchRequest struct {
	ID    ModelID
	Input []float64
}

// BatchResult holds one model's inference result inside BatchReport.
type BatchResult struct {
	Prediction    neural.ResNetPrediction `json:"prediction"`
	UsedFallback  bool                    `json:"used_fallback"`
	Error         string                  `json:"error,omitempty"`
}

// BatchReport aggregates a multi-model copilot evaluation pass and timing.
type BatchReport struct {
	Results             map[ModelID]BatchResult `json:"results"`
	TrainedModelsLoaded int                     `json:"trained_models_loaded"`
	TotalModels         int                     `json:"total_models"`
	UsingFallback       bool                    `json:"using_fallback"`
	LatencyMicros       float64                 `json:"latency_micros"`
}

type lazySlot struct {
	filename string
	loader   Loader
	fsys     fs.FS
	prefix   string
	once     sync.Once
	ens      *neural.ResNetEnsemble
	err      error
}

func (ls *lazySlot) load() (*neural.ResNetEnsemble, error) {
	ls.once.Do(func() {
		if ls.filename == "" {
			ls.err = ErrNotTrained
			return
		}
		if ls.fsys != nil && strings.HasSuffix(ls.filename, ".gz") {
			p := ls.filename
			if ls.prefix != "" {
				p = path.Join(ls.prefix, ls.filename)
			}
			f, err := ls.fsys.Open(p)
			if err != nil {
				ls.err = err
				return
			}
			defer f.Close()
			sizeHint := 0
			if st, serr := f.Stat(); serr == nil && st.Size() > 0 {
				sizeHint = int(st.Size())
			}
			ls.ens, ls.err = neural.LoadResNetCheckpointGZReader(f, sizeHint)
			return
		}
		if ls.loader == nil {
			ls.err = ErrNotTrained
			return
		}
		raw, err := ls.loader(ls.filename)
		if err != nil {
			ls.err = err
			return
		}
		if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
			ls.ens, ls.err = neural.LoadResNetCheckpointGZ(raw)
		} else {
			ls.ens, ls.err = neural.LoadResNetCheckpoint(raw)
		}
	})
	return ls.ens, ls.err
}

// Fleet manages a thread-safe registry of lazily loaded ResNetEnsemble models.
type Fleet struct {
	mu     sync.RWMutex
	loader Loader
	fsys   fs.FS
	prefix string
	order  []ModelID
	specs  map[ModelID]ModelSpec
	models map[ModelID]*neural.ResNetEnsemble
	slots  map[ModelID]*lazySlot
}

// New constructs a Fleet backed by loader and optional initial specs.
func New(loader Loader, specs ...ModelSpec) *Fleet {
	f := &Fleet{
		loader: loader,
		specs:  make(map[ModelID]ModelSpec, len(specs)),
		models: make(map[ModelID]*neural.ResNetEnsemble, len(specs)),
		slots:  make(map[ModelID]*lazySlot, len(specs)),
	}
	for _, sp := range specs {
		_ = f.AddSpec(sp)
	}
	return f
}

// NewFromFS constructs a Fleet backed by an fs.FS (such as embed.FS) under prefix.
// Gzipped checkpoints stream directly from fsys.Open without copying compressed bytes to heap.
func NewFromFS(fsys fs.FS, prefix string, specs ...ModelSpec) *Fleet {
	var loader Loader
	if fsys != nil {
		loader = func(filename string) ([]byte, error) {
			p := filename
			if prefix != "" {
				p = path.Join(prefix, filename)
			}
			return fs.ReadFile(fsys, p)
		}
	}
	f := &Fleet{
		loader: loader,
		fsys:   fsys,
		prefix: prefix,
		specs:  make(map[ModelID]ModelSpec, len(specs)),
		models: make(map[ModelID]*neural.ResNetEnsemble, len(specs)),
		slots:  make(map[ModelID]*lazySlot, len(specs)),
	}
	for _, sp := range specs {
		_ = f.AddSpec(sp)
	}
	return f
}

// AddSpec registers a ModelSpec into the fleet. If the ID already exists, its
// spec and lazy slot are replaced while preserving registration order.
func (f *Fleet) AddSpec(spec ModelSpec) error {
	if spec.ID == "" {
		return errors.New("fleet: empty model ID")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.specs[spec.ID]; !exists {
		f.order = append(f.order, spec.ID)
	}
	f.specs[spec.ID] = spec
	f.slots[spec.ID] = &lazySlot{
		filename: spec.Filename,
		loader:   f.loader,
		fsys:     f.fsys,
		prefix:   f.prefix,
	}
	return nil
}

// Register installs or overrides a trained ResNetEnsemble for id.
func (f *Fleet) Register(id ModelID, ens *neural.ResNetEnsemble) error {
	if id == "" {
		return errors.New("fleet: empty model ID")
	}
	if ens == nil {
		return fmt.Errorf("fleet: cannot register nil ensemble for %q", id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.specs[id]; !exists {
		f.order = append(f.order, id)
		f.specs[id] = ModelSpec{
			ID:        id,
			InputDim:  len(ens.Checkpoint.InputNames),
			OutputDim: len(ens.Checkpoint.OutputNames),
		}
	}
	f.models[id] = ens
	return nil
}

// Model returns the loaded ResNetEnsemble for id, lazily loading its checkpoint
// if needed, or ErrNotTrained if unavailable.
func (f *Fleet) Model(id ModelID) (*neural.ResNetEnsemble, error) {
	f.mu.RLock()
	ens, ok := f.models[id]
	slot := f.slots[id]
	f.mu.RUnlock()
	if ok && ens != nil {
		return ens, nil
	}
	if slot == nil {
		return nil, fmt.Errorf("%w: %s", ErrNotTrained, id)
	}
	loaded, err := slot.load()
	if err != nil || loaded == nil {
		return nil, fmt.Errorf("%w: %s", ErrNotTrained, id)
	}
	return loaded, nil
}

// Warm concurrently loads all registered model checkpoints that are not overridden.
func (f *Fleet) Warm() {
	f.mu.RLock()
	toLoad := make([]*lazySlot, 0, len(f.order))
	for _, id := range f.order {
		if f.models[id] != nil {
			continue
		}
		if slot := f.slots[id]; slot != nil {
			toLoad = append(toLoad, slot)
		}
	}
	f.mu.RUnlock()

	workers := min(len(toLoad), max(1, runtime.GOMAXPROCS(0)))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, slot := range toLoad {
		wg.Add(1)
		go func(ls *lazySlot) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			_, _ = ls.load()
		}(slot)
	}
	wg.Wait()
}

// Status warms all models and returns deterministic metadata for every spec.
func (f *Fleet) Status() []ModelStatus {
	f.Warm()
	f.mu.RLock()
	defer f.mu.RUnlock()

	out := make([]ModelStatus, 0, len(f.order))
	for _, id := range f.order {
		sp := f.specs[id]
		st := ModelStatus{
			ID:        sp.ID,
			Domain:    sp.Domain,
			Filename:  sp.Filename,
			InputDim:  sp.InputDim,
			OutputDim: sp.OutputDim,
		}
		ens := f.models[id]
		if ens == nil {
			if slot := f.slots[id]; slot != nil {
				ens = slot.ens
			}
		}
		if ens != nil {
			ck := &ens.Checkpoint
			st.Loaded = true
			st.Name = ck.Name
			st.Version = ck.Version
			st.TrainedOnGPU = ck.TrainedOnGPU
			st.NumSamples = ck.NumSamples
			st.ValR2 = ck.ValR2
			st.ValMAE = ck.ValMAE
			st.Coverage95 = ck.Coverage95
			st.InputDim = len(ck.InputNames)
			st.OutputDim = len(ck.OutputNames)
		}
		out = append(out, st)
	}
	return out
}

// Predict runs forward inference for id, falling back to ModelSpec.Fallback if
// the checkpoint is unavailable and a fallback is configured.
func (f *Fleet) Predict(id ModelID, x []float64) (neural.ResNetPrediction, bool, error) {
	ens, err := f.Model(id)
	if err == nil {
		return ens.Predict(x), false, nil
	}
	f.mu.RLock()
	fb := f.specs[id].Fallback
	f.mu.RUnlock()
	if fb != nil {
		return fb(x), true, nil
	}
	return neural.ResNetPrediction{}, false, err
}

// ForwardWithGrad runs inference and exact analytical input backpropagation on id.
func (f *Fleet) ForwardWithGrad(
	id ModelID,
	x []float64,
	dLossDOut []float64,
) (neural.ResNetPrediction, [][]float64, []float64, error) {
	ens, err := f.Model(id)
	if err != nil {
		return neural.ResNetPrediction{}, nil, nil, err
	}
	pred, jac, gradX := ens.ForwardWithGrad(x, dLossDOut)
	return pred, jac, gradX, nil
}

// EvaluateBatch evaluates multiple models in one timed copilot pass.
func (f *Fleet) EvaluateBatch(reqs []BatchRequest) BatchReport {
	start := time.Now()
	rep := BatchReport{
		Results:     make(map[ModelID]BatchResult, len(reqs)),
		TotalModels: len(reqs),
	}
	for _, req := range reqs {
		pred, usedFB, err := f.Predict(req.ID, req.Input)
		if err != nil {
			rep.Results[req.ID] = BatchResult{Error: err.Error()}
			rep.UsingFallback = true
			continue
		}
		rep.Results[req.ID] = BatchResult{
			Prediction:   pred,
			UsedFallback: usedFB,
		}
		if usedFB {
			rep.UsingFallback = true
		} else {
			rep.TrainedModelsLoaded++
		}
	}
	rep.LatencyMicros = float64(time.Since(start).Nanoseconds()) / 1000.0
	return rep
}
