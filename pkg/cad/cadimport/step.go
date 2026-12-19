package cadimport

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/cad/stepimport"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// ImportSTEPReferenceBytes parses ISO-10303-21 STEP AP214/AP242 bytes via
// Gongjang-core/pkg/cad/stepimport and builds a validated SI-meter Keep-In or
// Keep-Out ReferenceEnvelope.
func ImportSTEPReferenceBytes(data []byte, opts ImportOptions) (*ReferenceEnvelope, error) {
	if len(data) == 0 {
		return nil, errors.New("cadimport: empty STEP payload")
	}
	if len(data) > MaxImportBytes {
		return nil, fmt.Errorf("cadimport: STEP payload size %d exceeds %d byte limit", len(data), MaxImportBytes)
	}
	var err error
	opts, err = validateOptions(opts)
	if err != nil {
		return nil, err
	}

	summary, err := stepimport.InspectSTEPBytes(data)
	if err != nil {
		return nil, fmt.Errorf("cadimport: parse STEP: %w", err)
	}
	if summary == nil || summary.Model == nil {
		return nil, errors.New("cadimport: STEP parser returned empty model")
	}

	scale := opts.UnitScaleM
	if scale <= 0 {
		scale = summary.Model.UnitScaleToMeters
		if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
			scale = 0.001
		}
	}

	tris := extractSTEPTriangles(summary.Model, scale, opts.OffsetCAD)
	if len(tris) == 0 {
		// Fall back to bounding box prism if STEP contained valid CARTESIAN_POINT
		// entities without triangulated B-Rep faces.
		if !summary.Model.HasBounds {
			return nil, errors.New("cadimport: STEP model contains neither triangulated faces nor finite bounds")
		}
		minM := summary.Model.BoundsMin.Scale(scale).Add(opts.OffsetCAD)
		maxM := summary.Model.BoundsMax.Scale(scale).Add(opts.OffsetCAD)
		if !minM.IsFinite() || !maxM.IsFinite() {
			return nil, errors.New("cadimport: STEP bounds are non-finite")
		}
		tris = boxTrianglesM(minM, maxM)
	}

	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = strings.TrimSpace(summary.Model.Header.FileName)
	}

	env := &ReferenceEnvelope{
		ID:           opts.ID,
		Name:         name,
		Kind:         opts.Kind,
		SourceFormat: "step",
		UnitScaleM:   scale,
		Triangles:    tris,
	}
	if err := finalizeEnvelope(env); err != nil {
		return nil, err
	}
	return env, nil
}

func extractSTEPTriangles(m *stepimport.ImportedModel, scale float64, offset math3d.Vec3) []Triangle {
	if m == nil {
		return nil
	}
	var tris []Triangle
	for _, mb := range m.MeshBuffers {
		if mb == nil || len(mb.Indices) < 3 || len(mb.Positions) < 9 {
			continue
		}
		nVerts := len(mb.Positions) / 3
		for i := 0; i+2 < len(mb.Indices); i += 3 {
			i0 := int(mb.Indices[i])
			i1 := int(mb.Indices[i+1])
			i2 := int(mb.Indices[i+2])
			if i0 < 0 || i1 < 0 || i2 < 0 || i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
				continue
			}
			a := math3d.Vec3{
				X: float64(mb.Positions[i0*3]),
				Y: float64(mb.Positions[i0*3+1]),
				Z: float64(mb.Positions[i0*3+2]),
			}.Scale(scale).Add(offset)
			b := math3d.Vec3{
				X: float64(mb.Positions[i1*3]),
				Y: float64(mb.Positions[i1*3+1]),
				Z: float64(mb.Positions[i1*3+2]),
			}.Scale(scale).Add(offset)
			c := math3d.Vec3{
				X: float64(mb.Positions[i2*3]),
				Y: float64(mb.Positions[i2*3+1]),
				Z: float64(mb.Positions[i2*3+2]),
			}.Scale(scale).Add(offset)
			n := b.Sub(a).Cross(c.Sub(a)).Normalized()
			tris = append(tris, Triangle{A: a, B: b, C: c, Normal: n})
			if len(tris) >= MaxTriangles {
				return tris
			}
		}
	}
	return tris
}

func boxTrianglesM(minV, maxV math3d.Vec3) []Triangle {
	// Ensure non-zero thickness on degenerate planar point clouds.
	const eps = 1e-4
	if maxV.X-minV.X < eps {
		maxV.X = minV.X + eps
	}
	if maxV.Y-minV.Y < eps {
		maxV.Y = minV.Y + eps
	}
	if maxV.Z-minV.Z < eps {
		maxV.Z = minV.Z + eps
	}
	c := [8]math3d.Vec3{
		{X: minV.X, Y: minV.Y, Z: minV.Z},
		{X: maxV.X, Y: minV.Y, Z: minV.Z},
		{X: maxV.X, Y: maxV.Y, Z: minV.Z},
		{X: minV.X, Y: maxV.Y, Z: minV.Z},
		{X: minV.X, Y: minV.Y, Z: maxV.Z},
		{X: maxV.X, Y: minV.Y, Z: maxV.Z},
		{X: maxV.X, Y: maxV.Y, Z: maxV.Z},
		{X: minV.X, Y: maxV.Y, Z: maxV.Z},
	}
	quads := [6][4]int{
		{0, 3, 2, 1}, // -Z
		{4, 5, 6, 7}, // +Z
		{0, 1, 5, 4}, // -Y
		{2, 3, 7, 6}, // +Y
		{0, 4, 7, 3}, // -X
		{1, 2, 6, 5}, // +X
	}
	tris := make([]Triangle, 0, 12)
	for _, q := range quads {
		a, b, d, e := c[q[0]], c[q[1]], c[q[2]], c[q[3]]
		n := b.Sub(a).Cross(d.Sub(a)).Normalized()
		tris = append(tris,
			Triangle{A: a, B: b, C: d, Normal: n},
			Triangle{A: a, B: d, C: e, Normal: n},
		)
	}
	return tris
}
