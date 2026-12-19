package cadimport

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// ImportSTLReferenceBytes parses binary or ASCII STL bytes into a validated
// Keep-In / Keep-Out ReferenceEnvelope in SI meters.
// When opts.UnitScaleM <= 0, millimeter-to-meter scaling (0.001) is used.
func ImportSTLReferenceBytes(data []byte, opts ImportOptions) (*ReferenceEnvelope, error) {
	if len(data) == 0 {
		return nil, errors.New("cadimport: empty STL payload")
	}
	if len(data) > MaxImportBytes {
		return nil, fmt.Errorf("cadimport: STL payload size %d exceeds %d byte limit", len(data), MaxImportBytes)
	}
	var err error
	opts, err = validateOptions(opts)
	if err != nil {
		return nil, err
	}
	scale := opts.UnitScaleM
	if scale <= 0 {
		scale = 0.001 // CAD STL default: millimeters -> meters
	}

	if isBinarySTL(data) {
		return parseBinarySTL(data, opts, scale)
	}
	return parseASCIISTL(data, opts, scale)
}

func isBinarySTL(data []byte) bool {
	if len(data) < 84 {
		return false
	}
	triCount := binary.LittleEndian.Uint32(data[80:84])
	expected := int64(84) + int64(triCount)*50
	if triCount > 0 && expected == int64(len(data)) {
		return true
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) >= 5 && strings.EqualFold(string(trimmed[:5]), "solid") {
		probeLen := len(trimmed)
		if probeLen > 4096 {
			probeLen = 4096
		}
		lowerHead := bytes.ToLower(trimmed[:probeLen])
		if bytes.Contains(lowerHead, []byte("facet")) && bytes.Contains(lowerHead, []byte("vertex")) {
			return false
		}
	}
	return true
}

func parseBinarySTL(data []byte, opts ImportOptions, scale float64) (*ReferenceEnvelope, error) {
	if len(data) < 84 {
		return nil, errors.New("cadimport: truncated binary STL header")
	}
	triCount := int(binary.LittleEndian.Uint32(data[80:84]))
	if triCount <= 0 {
		return nil, errors.New("cadimport: binary STL declares 0 triangles")
	}
	if triCount > MaxTriangles {
		return nil, fmt.Errorf("cadimport: binary STL triangle count %d exceeds %d limit", triCount, MaxTriangles)
	}
	expected := 84 + triCount*50
	if len(data) != expected {
		return nil, fmt.Errorf("cadimport: binary STL size %d does not match expected %d bytes for %d triangles", len(data), expected, triCount)
	}

	readVec := func(off int) (math3d.Vec3, error) {
		x := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[off : off+4])))
		y := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[off+4 : off+8])))
		z := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[off+8 : off+12])))
		v := math3d.Vec3{X: x, Y: y, Z: z}
		if !v.IsFinite() {
			return math3d.Vec3{}, errors.New("cadimport: binary STL contains NaN/Inf coordinate")
		}
		return v, nil
	}

	tris := make([]Triangle, 0, triCount)
	for i := 0; i < triCount; i++ {
		base := 84 + i*50
		n, err := readVec(base)
		if err != nil {
			return nil, fmt.Errorf("cadimport: triangle %d normal: %w", i, err)
		}
		a, err := readVec(base + 12)
		if err != nil {
			return nil, fmt.Errorf("cadimport: triangle %d vertex A: %w", i, err)
		}
		b, err := readVec(base + 24)
		if err != nil {
			return nil, fmt.Errorf("cadimport: triangle %d vertex B: %w", i, err)
		}
		c, err := readVec(base + 36)
		if err != nil {
			return nil, fmt.Errorf("cadimport: triangle %d vertex C: %w", i, err)
		}
		tris = append(tris, Triangle{
			A:      a.Scale(scale).Add(opts.OffsetCAD),
			B:      b.Scale(scale).Add(opts.OffsetCAD),
			C:      c.Scale(scale).Add(opts.OffsetCAD),
			Normal: n.Normalized(),
		})
	}

	env := &ReferenceEnvelope{
		ID:           opts.ID,
		Name:         opts.Name,
		Kind:         opts.Kind,
		SourceFormat: "stl_binary",
		UnitScaleM:   scale,
		Triangles:    tris,
	}
	if err := finalizeEnvelope(env); err != nil {
		return nil, err
	}
	return env, nil
}

func parseASCIISTL(data []byte, opts ImportOptions, scale float64) (*ReferenceEnvelope, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var tris []Triangle
	var curNorm math3d.Vec3
	var verts [3]math3d.Vec3
	vIdx := 0
	inFacet := false
	sawSolid := false
	sawEndSolid := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		kw := strings.ToLower(fields[0])
		switch kw {
		case "solid":
			sawSolid = true
			if opts.Name == "" && len(fields) > 1 {
				opts.Name = strings.Join(fields[1:], " ")
			}
		case "endsolid":
			sawEndSolid = true
		case "facet":
			if len(fields) >= 5 && strings.EqualFold(fields[1], "normal") {
				n, err := parseVec3Fields(fields[2:5])
				if err != nil {
					return nil, fmt.Errorf("cadimport: ASCII STL invalid normal: %w", err)
				}
				curNorm = n.Normalized()
			} else {
				curNorm = math3d.Vec3{}
			}
			inFacet = true
			vIdx = 0
		case "vertex":
			if !inFacet {
				return nil, errors.New("cadimport: ASCII STL vertex outside facet")
			}
			if len(fields) < 4 {
				return nil, errors.New("cadimport: ASCII STL malformed vertex line")
			}
			v, err := parseVec3Fields(fields[1:4])
			if err != nil {
				return nil, fmt.Errorf("cadimport: ASCII STL invalid vertex: %w", err)
			}
			if vIdx >= 3 {
				return nil, errors.New("cadimport: ASCII STL facet has > 3 vertices")
			}
			verts[vIdx] = v.Scale(scale).Add(opts.OffsetCAD)
			vIdx++
		case "endfacet":
			if !inFacet || vIdx != 3 {
				return nil, errors.New("cadimport: ASCII STL incomplete facet")
			}
			if len(tris) >= MaxTriangles {
				return nil, fmt.Errorf("cadimport: ASCII STL exceeds %d triangle limit", MaxTriangles)
			}
			tris = append(tris, Triangle{
				A:      verts[0],
				B:      verts[1],
				C:      verts[2],
				Normal: curNorm,
			})
			inFacet = false
			vIdx = 0
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("cadimport: scan ASCII STL: %w", err)
	}
	if !sawSolid || !sawEndSolid {
		return nil, errors.New("cadimport: ASCII STL missing solid/endsolid framing")
	}
	if len(tris) == 0 {
		return nil, errors.New("cadimport: ASCII STL contains 0 facets")
	}

	env := &ReferenceEnvelope{
		ID:           opts.ID,
		Name:         opts.Name,
		Kind:         opts.Kind,
		SourceFormat: "stl_ascii",
		UnitScaleM:   scale,
		Triangles:    tris,
	}
	if err := finalizeEnvelope(env); err != nil {
		return nil, err
	}
	return env, nil
}

func parseVec3Fields(f []string) (math3d.Vec3, error) {
	if len(f) < 3 {
		return math3d.Vec3{}, errors.New("expected 3 float coordinates")
	}
	x, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return math3d.Vec3{}, err
	}
	y, err := strconv.ParseFloat(f[1], 64)
	if err != nil {
		return math3d.Vec3{}, err
	}
	z, err := strconv.ParseFloat(f[2], 64)
	if err != nil {
		return math3d.Vec3{}, err
	}
	v := math3d.Vec3{X: x, Y: y, Z: z}
	if !v.IsFinite() {
		return math3d.Vec3{}, errors.New("non-finite coordinate")
	}
	return v, nil
}
