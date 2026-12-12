package scene

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

var (
	customMeshMu        sync.RWMutex
	customMeshOverrides = map[string]string{}
)

// SetCustomHardwareMeshOverride registers or clears a per-item .STL/.OBJ CAD mesh
// path override without mutating the hardware catalog.
func SetCustomHardwareMeshOverride(itemID, path string) {
	id := strings.TrimSpace(itemID)
	if id == "" {
		return
	}
	p := strings.TrimSpace(path)
	customMeshMu.Lock()
	if p == "" {
		delete(customMeshOverrides, id)
	} else {
		customMeshOverrides[id] = p
	}
	customMeshMu.Unlock()
}

// GetCustomHardwareMeshOverride returns any custom .STL/.OBJ path override for itemID.
func GetCustomHardwareMeshOverride(itemID string) string {
	id := strings.TrimSpace(itemID)
	if id == "" {
		return ""
	}
	customMeshMu.RLock()
	p := customMeshOverrides[id]
	customMeshMu.RUnlock()
	return p
}

const (
	maxImportedTriangles = 100_000
	maxImportedVertices  = 300_000
	maxImportedFileBytes = 64 << 20 // 64 MiB
)

var (
	errInvalidMeshPath   = errors.New("scene: invalid custom mesh path")
	errUnsupportedFormat = errors.New("scene: unsupported mesh extension (want .stl or .obj)")
	errTriangleCap       = errors.New("scene: mesh exceeds 100000 triangle limit")
	errVertexCap         = errors.New("scene: mesh exceeds 300000 vertex limit")
	errNonFiniteVertex   = errors.New("scene: mesh contains non-finite vertex coordinate")
	errEmptyMesh         = errors.New("scene: mesh contains no triangles")
)

type rawTriangle [3]math3d.Vec3

// LoadCustomHardwareMesh loads a binary STL, ASCII STL, or Wavefront OBJ mesh
// from path, validates safety bounds (no path traversal, <= 100,000 triangles,
// finite vertices), and auto-normalizes the geometry to targetSize centered at
// center with outward face normals and compID assigned.
func LoadCustomHardwareMesh(path string, targetSize, center math3d.Vec3, compID uint32) (*MeshBuffer, error) {
	ext, err := validateMeshImportPath(path)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open custom mesh %q: %w", path, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat custom mesh %q: %w", path, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%w: path %q is a directory", errInvalidMeshPath, path)
	}

	data, err := io.ReadAll(io.LimitReader(f, maxImportedFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read custom mesh %q: %w", path, err)
	}
	if int64(len(data)) > maxImportedFileBytes {
		return nil, fmt.Errorf("custom mesh %q exceeds max size (%d bytes)", path, maxImportedFileBytes)
	}

	var tris []rawTriangle
	switch ext {
	case ".stl":
		tris, err = parseSTL(data)
	case ".obj":
		tris, err = parseOBJ(data)
	default:
		return nil, fmt.Errorf("%w: %q", errUnsupportedFormat, ext)
	}
	if err != nil {
		return nil, fmt.Errorf("parse %q: %w", path, err)
	}
	if len(tris) == 0 {
		return nil, fmt.Errorf("%w: %q", errEmptyMesh, path)
	}

	return buildNormalizedMesh(tris, targetSize, center, compID)
}

func validateMeshImportPath(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", fmt.Errorf("%w: empty path", errInvalidMeshPath)
	}
	if strings.ContainsRune(trimmed, 0) {
		return "", fmt.Errorf("%w: null byte in path", errInvalidMeshPath)
	}
	parts := strings.Split(filepath.ToSlash(trimmed), "/")
	if slices.Contains(parts, "..") {
		return "", fmt.Errorf("%w: path traversal rejected in %q", errInvalidMeshPath, path)
	}
	ext := strings.ToLower(filepath.Ext(trimmed))
	if ext != ".stl" && ext != ".obj" {
		return "", fmt.Errorf("%w: %q", errUnsupportedFormat, ext)
	}
	return ext, nil
}

func isFiniteVec3(v math3d.Vec3) bool {
	return !math.IsNaN(v.X) && !math.IsInf(v.X, 0) &&
		!math.IsNaN(v.Y) && !math.IsInf(v.Y, 0) &&
		!math.IsNaN(v.Z) && !math.IsInf(v.Z, 0)
}

func parseSTL(data []byte) ([]rawTriangle, error) {
	if len(data) >= 84 {
		triCount := binary.LittleEndian.Uint32(data[80:84])
		expectedSize := int64(84) + int64(triCount)*50
		if expectedSize == int64(len(data)) {
			return parseBinarySTL(data, triCount)
		}
	}
	return parseASCIISTL(data)
}

func parseBinarySTL(data []byte, triCount uint32) ([]rawTriangle, error) {
	if int(triCount) > maxImportedTriangles {
		return nil, fmt.Errorf("%w: got %d", errTriangleCap, triCount)
	}
	tris := make([]rawTriangle, 0, triCount)
	offset := 84
	for i := uint32(0); i < triCount; i++ {
		// Skip 12-byte facet normal; read 3 vertices (3 * 12 bytes) + 2-byte attribute count.
		vOff := offset + 12
		var tri rawTriangle
		for v := 0; v < 3; v++ {
			base := vOff + v*12
			x := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[base : base+4])))
			y := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[base+4 : base+8])))
			z := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[base+8 : base+12])))
			p := math3d.Vec3{X: x, Y: y, Z: z}
			if !isFiniteVec3(p) {
				return nil, fmt.Errorf("%w at triangle %d", errNonFiniteVertex, i)
			}
			tri[v] = p
		}
		tris = append(tris, tri)
		offset += 50
	}
	return tris, nil
}

func parseASCIISTL(data []byte) ([]rawTriangle, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	tris := make([]rawTriangle, 0, 256)
	var cur rawTriangle
	vIdx := 0

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if len(line) < 6 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 4 && strings.EqualFold(fields[0], "vertex") {
			x, errX := strconv.ParseFloat(fields[1], 64)
			y, errY := strconv.ParseFloat(fields[2], 64)
			z, errZ := strconv.ParseFloat(fields[3], 64)
			if errX != nil || errY != nil || errZ != nil {
				return nil, fmt.Errorf("invalid ASCII STL vertex line %q", line)
			}
			p := math3d.Vec3{X: x, Y: y, Z: z}
			if !isFiniteVec3(p) {
				return nil, errNonFiniteVertex
			}
			cur[vIdx] = p
			vIdx++
			if vIdx == 3 {
				if len(tris) >= maxImportedTriangles {
					return nil, errTriangleCap
				}
				tris = append(tris, cur)
				vIdx = 0
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan ASCII STL: %w", err)
	}
	return tris, nil
}

func parseOBJ(data []byte) ([]rawTriangle, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	verts := make([]math3d.Vec3, 0, 256)
	tris := make([]rawTriangle, 0, 256)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		switch fields[0] {
		case "v":
			x, errX := strconv.ParseFloat(fields[1], 64)
			y, errY := strconv.ParseFloat(fields[2], 64)
			z, errZ := strconv.ParseFloat(fields[3], 64)
			if errX != nil || errY != nil || errZ != nil {
				return nil, fmt.Errorf("invalid OBJ vertex %q", line)
			}
			p := math3d.Vec3{X: x, Y: y, Z: z}
			if !isFiniteVec3(p) {
				return nil, errNonFiniteVertex
			}
			if len(verts) >= maxImportedVertices {
				return nil, errVertexCap
			}
			verts = append(verts, p)

		case "f":
			poly := make([]math3d.Vec3, 0, len(fields)-1)
			for _, tok := range fields[1:] {
				idxStr := tok
				if slash := strings.IndexByte(tok, '/'); slash >= 0 {
					idxStr = tok[:slash]
				}
				rawIdx, err := strconv.Atoi(idxStr)
				if err != nil || rawIdx == 0 {
					return nil, fmt.Errorf("invalid OBJ face index %q", tok)
				}
				var idx int
				if rawIdx > 0 {
					idx = rawIdx - 1
				} else {
					idx = len(verts) + rawIdx
				}
				if idx < 0 || idx >= len(verts) {
					return nil, fmt.Errorf("OBJ face index %d out of range [1..%d]", rawIdx, len(verts))
				}
				poly = append(poly, verts[idx])
			}
			// Fan-triangulate triangles, quads, and convex n-gons.
			for i := 1; i+1 < len(poly); i++ {
				if len(tris) >= maxImportedTriangles {
					return nil, errTriangleCap
				}
				tris = append(tris, rawTriangle{poly[0], poly[i], poly[i+1]})
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan OBJ: %w", err)
	}
	return tris, nil
}

func buildNormalizedMesh(tris []rawTriangle, targetSize, center math3d.Vec3, compID uint32) (*MeshBuffer, error) {
	rawBB := math3d.EmptyBBox3()
	for _, tri := range tris {
		for _, p := range tri {
			if !isFiniteVec3(p) {
				return nil, errNonFiniteVertex
			}
			rawBB.Expand(p)
		}
	}
	if rawBB.IsEmpty() {
		return nil, errEmptyMesh
	}

	rawCenter := math3d.Vec3{
		X: 0.5 * (rawBB.Min.X + rawBB.Max.X),
		Y: 0.5 * (rawBB.Min.Y + rawBB.Max.Y),
		Z: 0.5 * (rawBB.Min.Z + rawBB.Max.Z),
	}
	rawSpan := math3d.Vec3{
		X: rawBB.Max.X - rawBB.Min.X,
		Y: rawBB.Max.Y - rawBB.Min.Y,
		Z: rawBB.Max.Z - rawBB.Min.Z,
	}

	scaleAxis := func(target, span float64) float64 {
		if target > 0 && span > 1e-9 {
			return target / span
		}
		return 1.0
	}
	sx := scaleAxis(targetSize.X, rawSpan.X)
	sy := scaleAxis(targetSize.Y, rawSpan.Y)
	sz := scaleAxis(targetSize.Z, rawSpan.Z)

	mb := &MeshBuffer{
		Positions:   make([]float32, 0, len(tris)*9),
		Normals:     make([]float32, 0, len(tris)*9),
		Indices:     make([]uint32, 0, len(tris)*3),
		ComponentID: make([]uint32, 0, len(tris)),
		PanelID:     make([]uint32, 0, len(tris)),
		BBox:        math3d.EmptyBBox3(),
	}

	transform := func(p math3d.Vec3) math3d.Vec3 {
		return math3d.Vec3{
			X: center.X + (p.X-rawCenter.X)*sx,
			Y: center.Y + (p.Y-rawCenter.Y)*sy,
			Z: center.Z + (p.Z-rawCenter.Z)*sz,
		}
	}
	for i, tri := range tris {
		p0 := transform(tri[0])
		p1 := transform(tri[1])
		p2 := transform(tri[2])
		appendTri(mb, p0, p1, p2, compID, uint32(i+1))
	}
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(defaultSmoothCreaseAngleDeg)
	return mb, nil
}
