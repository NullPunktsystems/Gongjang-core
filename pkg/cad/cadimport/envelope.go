// Package cadimport imports external STEP AP214/AP242 and binary/ASCII STL
// reference geometry as Keep-In / Keep-Out envelopes (for example KiCad PCBs,
// camera gimbals, and payload bays) with strict size, path, and finite-value guards.
package cadimport

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

const (
	// MaxImportBytes caps raw STEP/STL payload size to prevent memory exhaustion.
	MaxImportBytes = 16 << 20 // 16 MiB
	// MaxTriangles caps triangulated mesh complexity per imported envelope.
	MaxTriangles = 500_000
	// MaxCoordinateM rejects corrupt or unscaled coordinates beyond +/-10 km.
	MaxCoordinateM = 1e4
)

// EnvelopeKind classifies whether an imported reference volume is a Keep-In
// packaging bay or a Keep-Out collision obstacle.
type EnvelopeKind string

const (
	EnvelopeKeepIn  EnvelopeKind = "keep_in"
	EnvelopeKeepOut EnvelopeKind = "keep_out"
)

// Triangle is a single oriented 3D facet in SI meters (CAD frame).
type Triangle struct {
	A, B, C math3d.Vec3
	Normal  math3d.Vec3
}

// Bounds3 is an axis-aligned 3D bounding box in SI meters.
type Bounds3 struct {
	Min math3d.Vec3 `json:"min"`
	Max math3d.Vec3 `json:"max"`
}

// Dimensions returns the (dX, dY, dZ) extent of the bounding box in meters.
func (b Bounds3) Dimensions() math3d.Vec3 {
	return math3d.Vec3{
		X: math.Max(0, b.Max.X-b.Min.X),
		Y: math.Max(0, b.Max.Y-b.Min.Y),
		Z: math.Max(0, b.Max.Z-b.Min.Z),
	}
}

// Center returns the midpoint of the bounding box in meters.
func (b Bounds3) Center() math3d.Vec3 {
	return b.Min.Lerp(b.Max, 0.5)
}

// Intersects reports whether two axis-aligned bounding boxes overlap.
func (b Bounds3) Intersects(other Bounds3) bool {
	return b.Min.X <= other.Max.X && b.Max.X >= other.Min.X &&
		b.Min.Y <= other.Max.Y && b.Max.Y >= other.Min.Y &&
		b.Min.Z <= other.Max.Z && b.Max.Z >= other.Min.Z
}

// ContainsPoint reports whether p lies within [Min, Max] inclusive.
func (b Bounds3) ContainsPoint(p math3d.Vec3) bool {
	return p.X >= b.Min.X && p.X <= b.Max.X &&
		p.Y >= b.Min.Y && p.Y <= b.Max.Y &&
		p.Z >= b.Min.Z && p.Z <= b.Max.Z
}

// IsFinite reports whether both Min and Max are finite and ordered.
func (b Bounds3) IsFinite() bool {
	return b.Min.IsFinite() && b.Max.IsFinite() &&
		b.Min.X <= b.Max.X && b.Min.Y <= b.Max.Y && b.Min.Z <= b.Max.Z
}

// ReferenceEnvelope is an imported STEP/STL Keep-In or Keep-Out volume in SI meters.
type ReferenceEnvelope struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Kind         EnvelopeKind `json:"kind"`
	SourceFormat string       `json:"source_format"`
	SourcePath   string       `json:"source_path,omitempty"`
	UnitScaleM   float64      `json:"unit_scale_m"`
	Bounds       Bounds3      `json:"bounds"`
	Triangles    []Triangle   `json:"-"`
	TriangleCnt  int          `json:"triangle_count"`
	VolumeM3     float64      `json:"volume_m3"`
}

// ImportOptions configures reference geometry import scaling, placement, and role.
type ImportOptions struct {
	ID         string
	Name       string
	Kind       EnvelopeKind // Defaults to EnvelopeKeepOut when empty.
	UnitScaleM float64      // For STL: defaults to 0.001 (mm -> m) when <= 0. For STEP: auto-detected when <= 0.
	OffsetCAD  math3d.Vec3  // Optional translation offset in SI meters.
}

func validateOptions(opts ImportOptions) (ImportOptions, error) {
	if opts.Kind == "" {
		opts.Kind = EnvelopeKeepOut
	}
	if opts.Kind != EnvelopeKeepIn && opts.Kind != EnvelopeKeepOut {
		return opts, fmt.Errorf("cadimport: invalid envelope kind %q (expected %q or %q)", opts.Kind, EnvelopeKeepIn, EnvelopeKeepOut)
	}
	if math.IsNaN(opts.UnitScaleM) || math.IsInf(opts.UnitScaleM, 0) || opts.UnitScaleM < 0 {
		return opts, fmt.Errorf("cadimport: invalid UnitScaleM %v", opts.UnitScaleM)
	}
	if !opts.OffsetCAD.IsFinite() {
		return opts, errors.New("cadimport: non-finite OffsetCAD")
	}
	return opts, nil
}

func validatePointM(p math3d.Vec3) error {
	if !p.IsFinite() {
		return errors.New("cadimport: non-finite vertex coordinate")
	}
	if math.Abs(p.X) > MaxCoordinateM || math.Abs(p.Y) > MaxCoordinateM || math.Abs(p.Z) > MaxCoordinateM {
		return fmt.Errorf("cadimport: coordinate exceeds +/-%.0fm limit: (%.3g, %.3g, %.3g)", MaxCoordinateM, p.X, p.Y, p.Z)
	}
	return nil
}

func finalizeEnvelope(env *ReferenceEnvelope) error {
	if len(env.Triangles) == 0 {
		return errors.New("cadimport: imported geometry contains zero triangles")
	}
	if len(env.Triangles) > MaxTriangles {
		return fmt.Errorf("cadimport: triangle count %d exceeds %d limit", len(env.Triangles), MaxTriangles)
	}
	minV := env.Triangles[0].A
	maxV := env.Triangles[0].A
	var signedVol6 float64
	for i := range env.Triangles {
		t := &env.Triangles[i]
		for _, v := range [3]math3d.Vec3{t.A, t.B, t.C} {
			if err := validatePointM(v); err != nil {
				return err
			}
			minV.X = math.Min(minV.X, v.X)
			minV.Y = math.Min(minV.Y, v.Y)
			minV.Z = math.Min(minV.Z, v.Z)
			maxV.X = math.Max(maxV.X, v.X)
			maxV.Y = math.Max(maxV.Y, v.Y)
			maxV.Z = math.Max(maxV.Z, v.Z)
		}
		if !t.Normal.IsFinite() || t.Normal.NormSq() < 1e-18 {
			n := t.B.Sub(t.A).Cross(t.C.Sub(t.A)).Normalized()
			if !n.IsFinite() {
				n = math3d.Vec3{Z: 1}
			}
			t.Normal = n
		}
		signedVol6 += t.A.Dot(t.B.Cross(t.C))
	}
	env.Bounds = Bounds3{Min: minV, Max: maxV}
	env.TriangleCnt = len(env.Triangles)
	vol := math.Abs(signedVol6) / 6.0
	if math.IsNaN(vol) || math.IsInf(vol, 0) || vol <= 1e-12 {
		d := env.Bounds.Dimensions()
		vol = d.X * d.Y * d.Z
	}
	env.VolumeM3 = vol
	if strings.TrimSpace(env.Name) == "" {
		env.Name = "Reference Envelope"
	}
	if strings.TrimSpace(env.ID) == "" {
		env.ID = sanitizeEnvelopeID(env.Name)
	}
	return nil
}

func sanitizeEnvelopeID(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		} else if c == ' ' || c == '.' {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_-")
	if out == "" {
		return "ref_envelope"
	}
	return strings.ToLower(out)
}

// ImportReferenceFile safely reads a local .step/.stp/.p21/.stl file (enforcing
// path traversal, symlink, extension, and 16 MiB caps) and returns a validated
// Keep-In or Keep-Out ReferenceEnvelope in SI meters.
func ImportReferenceFile(path string, opts ImportOptions) (*ReferenceEnvelope, error) {
	if err := safeio.ValidateSafePath(path); err != nil {
		return nil, fmt.Errorf("cadimport: invalid path: %w", err)
	}
	clean := filepath.Clean(strings.TrimSpace(path))
	ext := strings.ToLower(filepath.Ext(clean))
	switch ext {
	case ".stl", ".step", ".stp", ".p21":
	default:
		return nil, fmt.Errorf("cadimport: unsupported extension %q (expected .stl, .step, .stp, or .p21)", ext)
	}
	if err := safeio.RejectSymlinkAncestors(clean); err != nil {
		return nil, fmt.Errorf("cadimport: symlink ancestor rejected: %w", err)
	}
	data, err := safeio.ReadFileBounded(clean, MaxImportBytes)
	if err != nil {
		return nil, fmt.Errorf("cadimport: read %q: %w", clean, err)
	}
	if strings.TrimSpace(opts.Name) == "" {
		opts.Name = strings.TrimSuffix(filepath.Base(clean), filepath.Ext(clean))
	}
	var env *ReferenceEnvelope
	if ext == ".stl" {
		env, err = ImportSTLReferenceBytes(data, opts)
	} else {
		env, err = ImportSTEPReferenceBytes(data, opts)
	}
	if err != nil {
		return nil, err
	}
	env.SourcePath = clean
	return env, nil
}
