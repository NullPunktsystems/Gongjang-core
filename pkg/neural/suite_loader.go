package neural

import (
	"bytes"
	"github.com/klauspost/compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
)

const maxEmbeddedModelBytes = 64 << 20 // 64 MiB decompressed cap

// EmbeddedModelSpec describes one gzipped ResNetEnsemble weight file embedded
// inside an application's fs.FS.
type EmbeddedModelSpec[K comparable] struct {
	ID             K
	Domain         string
	Filename       string
	ExpectedSHA256 string // Optional lowercase hex SHA-256 of the compressed file
	InputDim       int
	OutputDim      int
}

// SuiteModelStatus reports the load state and validation metrics of one model
// inside an EmbeddedSuite.
type SuiteModelStatus[K comparable] struct {
	ID           K       `json:"id"`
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

// EmbeddedSuiteConfig configures an EmbeddedSuite loader.
type EmbeddedSuiteConfig[K comparable] struct {
	FS        fs.FS
	Dir       string
	Specs     []EmbeddedModelSpec[K]
	GateCheck func() error // Optional license/feature gate checked fail-closed before inference/load
}

// EmbeddedSuite lazily loads, SHA-256-verifies, and caches embedded gzipped
// ResNetEnsemble models from an fs.FS with full concurrency safety and
// optional fail-closed feature gating.
type EmbeddedSuite[K comparable] struct {
	mu      sync.RWMutex
	fsys    fs.FS
	dir     string
	specs   []EmbeddedModelSpec[K]
	byID    map[K]EmbeddedModelSpec[K]
	cache   map[K]*ResNetEnsemble
	gateChk func() error
}

// NewEmbeddedSuite constructs an EmbeddedSuite from cfg.
func NewEmbeddedSuite[K comparable](cfg EmbeddedSuiteConfig[K]) *EmbeddedSuite[K] {
	specs := make([]EmbeddedModelSpec[K], len(cfg.Specs))
	copy(specs, cfg.Specs)
	byID := make(map[K]EmbeddedModelSpec[K], len(specs))
	for _, sp := range specs {
		byID[sp.ID] = sp
	}
	return &EmbeddedSuite[K]{
		fsys:    cfg.FS,
		dir:     strings.Trim(strings.TrimSpace(cfg.Dir), "/"),
		specs:   specs,
		byID:    byID,
		cache:   make(map[K]*ResNetEnsemble, len(specs)),
		gateChk: cfg.GateCheck,
	}
}

// Get returns the cached ResNetEnsemble for id, loading and verifying it lazily
// on first use. When GateCheck is configured, it is enforced fail-closed on
// every call.
func (s *EmbeddedSuite[K]) Get(id K) (*ResNetEnsemble, error) {
	if s == nil {
		return nil, errors.New("neural: nil EmbeddedSuite")
	}
	if s.gateChk != nil {
		if err := s.gateChk(); err != nil {
			return nil, err
		}
	}

	s.mu.RLock()
	if ens, ok := s.cache[id]; ok {
		s.mu.RUnlock()
		return ens, nil
	}
	spec, known := s.byID[id]
	s.mu.RUnlock()

	if !known {
		return nil, fmt.Errorf("neural: unknown model id %v", id)
	}
	if s.fsys == nil {
		return nil, fmt.Errorf("neural: nil fs.FS for model %v", id)
	}

	ens, err := loadEmbeddedEnsemble(s.fsys, s.dir, spec)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	if existing, ok := s.cache[id]; ok {
		s.mu.Unlock()
		return existing, nil
	}
	s.cache[id] = ens
	s.mu.Unlock()
	return ens, nil
}

// PreloadAll loads and verifies every model declared in the suite.
func (s *EmbeddedSuite[K]) PreloadAll() error {
	if s == nil {
		return errors.New("neural: nil EmbeddedSuite")
	}
	for _, sp := range s.specs {
		if _, err := s.Get(sp.ID); err != nil {
			return err
		}
	}
	return nil
}

// Status returns deterministic status metadata for every model in the suite.
func (s *EmbeddedSuite[K]) Status() []SuiteModelStatus[K] {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]SuiteModelStatus[K], 0, len(s.specs))
	for _, sp := range s.specs {
		st := SuiteModelStatus[K]{
			ID:        sp.ID,
			Domain:    sp.Domain,
			Filename:  sp.Filename,
			InputDim:  sp.InputDim,
			OutputDim: sp.OutputDim,
		}
		if ens, ok := s.cache[sp.ID]; ok && ens != nil {
			ck := &ens.Checkpoint
			st.Loaded = true
			st.Name = ck.Name
			st.Version = ck.Version
			st.TrainedOnGPU = ck.TrainedOnGPU
			st.NumSamples = ck.NumSamples
			st.ValR2 = ck.ValR2
			st.ValMAE = ck.ValMAE
			st.Coverage95 = ck.Coverage95
			if st.InputDim == 0 {
				st.InputDim = len(ck.InputNames)
			}
			if st.OutputDim == 0 {
				st.OutputDim = len(ck.OutputNames)
			}
		}
		out = append(out, st)
	}
	return out
}

func loadEmbeddedEnsemble[K comparable](fsys fs.FS, dir string, spec EmbeddedModelSpec[K]) (*ResNetEnsemble, error) {
	filePath := spec.Filename
	if dir != "" {
		filePath = path.Join(dir, spec.Filename)
	}
	rawGZ, err := fs.ReadFile(fsys, filePath)
	if err != nil {
		return nil, fmt.Errorf("neural: read embedded model %q: %w", filePath, err)
	}
	if expected := strings.TrimSpace(spec.ExpectedSHA256); expected != "" {
		sum := sha256.Sum256(rawGZ)
		got := hex.EncodeToString(sum[:])
		if !strings.EqualFold(got, expected) {
			return nil, fmt.Errorf("neural: sha256 mismatch for %q: got %s, want %s", filePath, got, expected)
		}
	}

	jsonBytes := rawGZ
	if len(rawGZ) >= 2 && rawGZ[0] == 0x1f && rawGZ[1] == 0x8b {
		gr, err := gzip.NewReader(bytes.NewReader(rawGZ))
		if err != nil {
			return nil, fmt.Errorf("neural: open gzip %q: %w", filePath, err)
		}
		dec, rErr := io.ReadAll(io.LimitReader(gr, maxEmbeddedModelBytes+1))
		_ = gr.Close()
		if rErr != nil {
			return nil, fmt.Errorf("neural: decompress %q: %w", filePath, rErr)
		}
		if len(dec) > maxEmbeddedModelBytes {
			return nil, fmt.Errorf("neural: model %q exceeds %d byte limit", filePath, maxEmbeddedModelBytes)
		}
		jsonBytes = dec
	}

	ens, err := LoadResNetCheckpoint(jsonBytes)
	if err != nil {
		return nil, fmt.Errorf("neural: load %q: %w", filePath, err)
	}
	if spec.InputDim > 0 && len(ens.Checkpoint.InputNames) != spec.InputDim {
		return nil, fmt.Errorf("neural: model %q input_dim=%d want %d", filePath, len(ens.Checkpoint.InputNames), spec.InputDim)
	}
	if spec.OutputDim > 0 && len(ens.Checkpoint.OutputNames) != spec.OutputDim {
		return nil, fmt.Errorf("neural: model %q output_dim=%d want %d", filePath, len(ens.Checkpoint.OutputNames), spec.OutputDim)
	}
	return ens, nil
}
