package stepimport

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// ImportSummary is a deterministic JSON-serializable SI-meter inspection
// summary for an imported ISO-10303-21 STEP AP214/AP242 CAD model.
type ImportSummary struct {
	Schema        string         `json:"schema"`
	Units         string         `json:"units"`
	EntityCount   int            `json:"entity_count"`
	PointCount    int            `json:"point_count"`
	SolidCount    int            `json:"solid_count"`
	TriangleCount int            `json:"triangle_count"`
	BoundsMinM    [3]float64     `json:"bounds_min_m"`
	BoundsMaxM    [3]float64     `json:"bounds_max_m"`
	DimensionsM   [3]float64     `json:"dimensions_m"`
	Model         *ImportedModel `json:"-"`
}

func isFiniteSummaryFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isAllowedSTEPExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".stp", ".step", ".p21":
		return true
	default:
		return false
	}
}

// InspectSTEPBytes parses raw ISO-10303-21 STEP AP214/AP242 bytes and returns
// a deterministic SI-meter ImportSummary.
func InspectSTEPBytes(data []byte) (*ImportSummary, error) {
	if len(data) == 0 {
		return nil, errors.New("stepimport: empty STEP payload")
	}
	if len(data) > MaxSTEPBytes {
		return nil, fmt.Errorf("stepimport: STEP payload size %d exceeds %d byte limit", len(data), MaxSTEPBytes)
	}

	m, err := ParseSTEP(data)
	if err != nil {
		return nil, fmt.Errorf("stepimport: parse STEP: %w", err)
	}

	scale := m.UnitScaleToMeters
	if !isFiniteSummaryFloat(scale) || scale <= 0 {
		scale = 0.001
	}

	var minM, maxM, dimsM [3]float64
	if m.HasBounds {
		minM = [3]float64{
			m.BoundsMin.X * scale,
			m.BoundsMin.Y * scale,
			m.BoundsMin.Z * scale,
		}
		maxM = [3]float64{
			m.BoundsMax.X * scale,
			m.BoundsMax.Y * scale,
			m.BoundsMax.Z * scale,
		}
		for i := 0; i < 3; i++ {
			if !isFiniteSummaryFloat(minM[i]) || !isFiniteSummaryFloat(maxM[i]) {
				return nil, errors.New("stepimport: STEP model produced non-finite bounds")
			}
			dimsM[i] = maxM[i] - minM[i]
			if dimsM[i] < 0 {
				dimsM[i] = 0
			}
		}
	}

	triCount := 0
	for _, mb := range m.MeshBuffers {
		if mb != nil {
			triCount += mb.TriangleCount()
		}
	}

	schema := ""
	if len(m.Header.Schemas) > 0 {
		schema = strings.TrimSpace(m.Header.Schemas[0])
	}
	unitsName := strings.TrimSpace(m.UnitName)
	if unitsName == "" {
		unitsName = "mm"
	}

	return &ImportSummary{
		Schema:        schema,
		Units:         unitsName,
		EntityCount:   m.EntityCount,
		PointCount:    len(m.Points),
		SolidCount:    len(m.Solids),
		TriangleCount: triCount,
		BoundsMinM:    minM,
		BoundsMaxM:    maxM,
		DimensionsM:   dimsM,
		Model:         m,
	}, nil
}

// InspectSTEPFile reads and inspects a local .stp/.step/.p21 file with strict
// path traversal, extension, and 16 MiB size caps.
func InspectSTEPFile(path string) (*ImportSummary, error) {
	if err := safeio.ValidateSafePath(path); err != nil {
		return nil, fmt.Errorf("stepimport: invalid STEP path: %w", err)
	}
	clean := filepath.Clean(strings.TrimSpace(path))
	if !isAllowedSTEPExt(clean) {
		return nil, fmt.Errorf("stepimport: unsupported STEP file extension %q (expected .step, .stp, or .p21)", filepath.Ext(clean))
	}

	info, err := os.Stat(clean)
	if err != nil {
		return nil, fmt.Errorf("stepimport: stat STEP file %q: %w", clean, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("stepimport: STEP path %q is a directory", clean)
	}
	if info.Size() <= 0 {
		return nil, fmt.Errorf("stepimport: STEP file %q is empty", clean)
	}
	if info.Size() > MaxSTEPBytes {
		return nil, fmt.Errorf("stepimport: STEP file %q size %d exceeds %d byte limit", clean, info.Size(), MaxSTEPBytes)
	}

	f, err := os.Open(clean)
	if err != nil {
		return nil, fmt.Errorf("stepimport: open STEP file %q: %w", clean, err)
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, MaxSTEPBytes+1))
	if err != nil {
		return nil, fmt.Errorf("stepimport: read STEP file %q: %w", clean, err)
	}
	if len(data) > MaxSTEPBytes {
		return nil, fmt.Errorf("stepimport: STEP file %q exceeds %d byte limit", clean, MaxSTEPBytes)
	}
	return InspectSTEPBytes(data)
}
