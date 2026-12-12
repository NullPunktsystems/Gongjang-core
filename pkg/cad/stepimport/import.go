// Package stepimport implements a deterministic, pure-Go ISO-10303-21 STEP
// AP214/AP242 entity parser that extracts header metadata, geometric entities
// (CARTESIAN_POINT, DIRECTION, AXIS2_PLACEMENT_3D), BRep face/loop topology
// (POLY_LOOP, EDGE_LOOP, FACE_OUTER_BOUND, ADVANCED_FACE, CLOSED_SHELL,
// MANIFOLD_SOLID_BREP), bounding boxes, and scene.MeshBuffer triangle meshes.
package stepimport

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

const (
	// MaxSTEPBytes caps raw STEP payload size to prevent memory exhaustion.
	MaxSTEPBytes = 16 << 20 // 16 MiB
	// MaxSTEPEntities caps the number of DATA section entity records.
	MaxSTEPEntities = 100_000
	// MaxParenDepth caps nested parameter list depth against hostile inputs.
	MaxParenDepth = 64
)

// HeaderMetadata holds parsed ISO-10303-21 HEADER section metadata.
type HeaderMetadata struct {
	Descriptions        []string
	ImplementationLevel string
	FileName            string
	Timestamp           string
	Authors             []string
	Organizations       []string
	Preprocessor        string
	OriginatingSystem   string
	Schemas             []string
}

// CartesianPoint represents a parsed STEP CARTESIAN_POINT entity.
type CartesianPoint struct {
	ID    int
	Name  string
	Point math3d.Vec3
}

// Direction represents a parsed STEP DIRECTION entity.
type Direction struct {
	ID     int
	Name   string
	Vector math3d.Vec3
}

// Axis2Placement3D represents a parsed STEP AXIS2_PLACEMENT_3D coordinate frame.
type Axis2Placement3D struct {
	ID           int
	Name         string
	Origin       math3d.Vec3
	Axis         math3d.Vec3
	RefDirection math3d.Vec3
}

// FaceLoop represents a parsed polygon loop extracted from a STEP face.
type FaceLoop struct {
	FaceID   int
	Name     string
	SameSense bool
	Points   []math3d.Vec3
}

// SolidSummary describes one parsed solid or shell in the STEP model.
type SolidSummary struct {
	ID            int
	Name          string
	FaceCount     int
	TriangleCount int
}

// ImportedModel is the structured output of ParseSTEP.
type ImportedModel struct {
	Header            HeaderMetadata
	UnitName          string
	UnitScaleToMeters float64
	EntityCount       int
	Points            []CartesianPoint
	Directions        []Direction
	Placements        []Axis2Placement3D
	Faces             []FaceLoop
	Solids            []SolidSummary
	BoundsMin         math3d.Vec3
	BoundsMax         math3d.Vec3
	HasBounds         bool
	MeshBuffers       []*scene.MeshBuffer
}

type rawEntity struct {
	id   int
	kind string
	args string
}

// ParseSTEP parses an ISO-10303-21 STEP AP214/AP242 payload into an
// ImportedModel containing header metadata, geometric entities, finite bounds,
// and triangulated scene.MeshBuffer instances.
func ParseSTEP(data []byte) (*ImportedModel, error) {
	if len(data) == 0 {
		return nil, errors.New("stepimport: empty STEP input")
	}
	if len(data) > MaxSTEPBytes {
		return nil, fmt.Errorf("stepimport: input size %d exceeds %d byte limit", len(data), MaxSTEPBytes)
	}

	cleaned, err := stripSTEPComments(data)
	if err != nil {
		return nil, err
	}
	if indexTokenFoldOutsideQuotes(cleaned, "ISO-10303-21") < 0 {
		return nil, errors.New("stepimport: missing ISO-10303-21 header marker")
	}

	headerSec := extractSection(cleaned, "HEADER;")
	dataSec := extractSection(cleaned, "DATA;")
	if len(dataSec) == 0 {
		return nil, errors.New("stepimport: missing DATA section")
	}

	model := &ImportedModel{
		Header:            parseHeaderSection(headerSec),
		UnitName:          "mm",
		UnitScaleToMeters: 0.001,
	}

	entities, orderedIDs, err := parseDataEntities(dataSec)
	if err != nil {
		return nil, err
	}
	model.EntityCount = len(orderedIDs)

	detectUnits(entities, orderedIDs, model)

	pointsByID := make(map[int]math3d.Vec3)
	dirsByID := make(map[int]math3d.Vec3)
	vertexToPoint := make(map[int]int)
	edgeCurves := make(map[int][2]int)
	orientedEdges := make(map[int]struct {
		curveID int
		sense   bool
	})
	polyLoops := make(map[int][]int)
	edgeLoops := make(map[int][]int)
	faceBounds := make(map[int]struct {
		loopID int
		sense  bool
	})
	advFaces := make(map[int]struct {
		name     string
		boundIDs []int
		sense    bool
	})
	shells := make(map[int]struct {
		name    string
		faceIDs []int
	})
	solids := make(map[int]struct {
		name    string
		shellID int
	})

	for _, id := range orderedIDs {
		ent := entities[id]
		switch ent.kind {
		case "CARTESIAN_POINT":
			name, vec, err := parseNamedVec3(ent.args)
			if err != nil {
				return nil, fmt.Errorf("stepimport: #%d CARTESIAN_POINT: %w", id, err)
			}
			pointsByID[id] = vec
			model.Points = append(model.Points, CartesianPoint{ID: id, Name: name, Point: vec})

		case "DIRECTION":
			name, vec, err := parseNamedVec3(ent.args)
			if err != nil {
				return nil, fmt.Errorf("stepimport: #%d DIRECTION: %w", id, err)
			}
			dirsByID[id] = vec
			model.Directions = append(model.Directions, Direction{ID: id, Name: name, Vector: vec})

		case "VERTEX_POINT":
			refs := parseEntityRefs(ent.args)
			if len(refs) >= 1 {
				vertexToPoint[id] = refs[0]
			}

		case "EDGE_CURVE":
			refs := parseEntityRefs(ent.args)
			if len(refs) >= 2 {
				edgeCurves[id] = [2]int{refs[0], refs[1]}
			}

		case "ORIENTED_EDGE":
			refs := parseEntityRefs(ent.args)
			if len(refs) >= 1 {
				orientedEdges[id] = struct {
					curveID int
					sense   bool
				}{
					curveID: refs[len(refs)-1],
					sense:   parseTrailingBool(ent.args, true),
				}
			}

		case "POLY_LOOP":
			refs := parseEntityRefs(ent.args)
			if len(refs) >= 3 {
				polyLoops[id] = refs
			}

		case "EDGE_LOOP":
			refs := parseEntityRefs(ent.args)
			if len(refs) >= 3 {
				edgeLoops[id] = refs
			}

		case "FACE_OUTER_BOUND", "FACE_BOUND":
			refs := parseEntityRefs(ent.args)
			if len(refs) >= 1 {
				faceBounds[id] = struct {
					loopID int
					sense  bool
				}{
					loopID: refs[0],
					sense:  parseTrailingBool(ent.args, true),
				}
			}

		case "ADVANCED_FACE", "FACE_SURFACE":
			parts := splitTopLevel(ent.args)
			name := ""
			if len(parts) > 0 {
				name = unquoteSTEP(parts[0])
			}
			var bRefs []int
			if len(parts) > 1 {
				bRefs = parseEntityRefs(parts[1])
			}
			advFaces[id] = struct {
				name     string
				boundIDs []int
				sense    bool
			}{
				name:     name,
				boundIDs: bRefs,
				sense:    parseTrailingBool(ent.args, true),
			}

		case "CLOSED_SHELL", "OPEN_SHELL":
			parts := splitTopLevel(ent.args)
			name := ""
			if len(parts) > 0 {
				name = unquoteSTEP(parts[0])
			}
			var fRefs []int
			if len(parts) > 1 {
				fRefs = parseEntityRefs(parts[1])
			}
			shells[id] = struct {
				name    string
				faceIDs []int
			}{name: name, faceIDs: fRefs}

		case "MANIFOLD_SOLID_BREP", "FACETED_BREP":
			parts := splitTopLevel(ent.args)
			name := ""
			if len(parts) > 0 {
				name = unquoteSTEP(parts[0])
			}
			refs := parseEntityRefs(ent.args)
			if len(refs) >= 1 {
				solids[id] = struct {
					name    string
					shellID int
				}{name: name, shellID: refs[0]}
			}
		}
	}

	// Second pass for AXIS2_PLACEMENT_3D once all points & directions are loaded.
	for _, id := range orderedIDs {
		ent := entities[id]
		if ent.kind != "AXIS2_PLACEMENT_3D" {
			continue
		}
		parts := splitTopLevel(ent.args)
		pl := Axis2Placement3D{
			ID:           id,
			Axis:         math3d.Vec3{Z: 1},
			RefDirection: math3d.Vec3{X: 1},
		}
		if len(parts) > 0 {
			pl.Name = unquoteSTEP(parts[0])
		}
		if len(parts) > 1 {
			if ref, ok := parseSingleRef(parts[1]); ok {
				if pt, found := pointsByID[ref]; found {
					pl.Origin = pt
				}
			}
		}
		if len(parts) > 2 {
			if ref, ok := parseSingleRef(parts[2]); ok {
				if dir, found := dirsByID[ref]; found {
					pl.Axis = dir
				}
			}
		}
		if len(parts) > 3 {
			if ref, ok := parseSingleRef(parts[3]); ok {
				if dir, found := dirsByID[ref]; found {
					pl.RefDirection = dir
				}
			}
		}
		model.Placements = append(model.Placements, pl)
	}

	resolveLoop := func(loopID int) []math3d.Vec3 {
		if ptRefs, ok := polyLoops[loopID]; ok {
			pts := make([]math3d.Vec3, 0, len(ptRefs))
			for _, ref := range ptRefs {
				if p, exists := pointsByID[ref]; exists {
					pts = append(pts, p)
				}
			}
			return pts
		}
		if oeRefs, ok := edgeLoops[loopID]; ok {
			pts := make([]math3d.Vec3, 0, len(oeRefs))
			for _, oeID := range oeRefs {
				oe, exists := orientedEdges[oeID]
				if !exists {
					continue
				}
				ec, ok := edgeCurves[oe.curveID]
				if !ok {
					continue
				}
				vID := ec[0]
				if !oe.sense {
					vID = ec[1]
				}
				pID, ok := vertexToPoint[vID]
				if !ok {
					continue
				}
				if p, found := pointsByID[pID]; found {
					pts = append(pts, p)
				}
			}
			return pts
		}
		return nil
	}

	resolveFace := func(faceID int) (FaceLoop, bool) {
		af, ok := advFaces[faceID]
		if !ok {
			return FaceLoop{}, false
		}
		for _, bID := range af.boundIDs {
			fb, exists := faceBounds[bID]
			if !exists {
				continue
			}
			pts := resolveLoop(fb.loopID)
			if len(pts) < 3 {
				continue
			}
			if !fb.sense {
				for l, r := 0, len(pts)-1; l < r; l, r = l+1, r-1 {
					pts[l], pts[r] = pts[r], pts[l]
				}
			}
			return FaceLoop{
				FaceID:    faceID,
				Name:      af.name,
				SameSense: af.sense,
				Points:    pts,
			}, true
		}
		return FaceLoop{}, false
	}

	// Build solids & MeshBuffers deterministically.
	usedFaces := make(map[int]bool)
	solidIDs := make([]int, 0, len(solids))
	for id := range solids {
		solidIDs = append(solidIDs, id)
	}
	sort.Ints(solidIDs)

	compIdx := uint32(1)
	for _, sID := range solidIDs {
		sol := solids[sID]
		sh, ok := shells[sol.shellID]
		if !ok {
			continue
		}
		var solidFaces []FaceLoop
		for _, fID := range sh.faceIDs {
			if fl, ok := resolveFace(fID); ok {
				solidFaces = append(solidFaces, fl)
				model.Faces = append(model.Faces, fl)
				usedFaces[fID] = true
			}
		}
		if len(solidFaces) == 0 {
			continue
		}
		mb := triangulateFaces(solidFaces, compIdx, sol.name)
		compIdx++
		model.MeshBuffers = append(model.MeshBuffers, mb)
		model.Solids = append(model.Solids, SolidSummary{
			ID:            sID,
			Name:          sol.name,
			FaceCount:     len(solidFaces),
			TriangleCount: mb.TriangleCount(),
		})
	}

	// Collect any orphan ADVANCED_FACE entities not referenced by a solid.
	var orphanFaces []FaceLoop
	for _, id := range orderedIDs {
		if _, isFace := advFaces[id]; !isFace || usedFaces[id] {
			continue
		}
		if fl, ok := resolveFace(id); ok {
			orphanFaces = append(orphanFaces, fl)
			model.Faces = append(model.Faces, fl)
		}
	}
	if len(orphanFaces) > 0 {
		mb := triangulateFaces(orphanFaces, compIdx, "loose_faces")
		model.MeshBuffers = append(model.MeshBuffers, mb)
	}

	// Compute overall finite bounding box from all points and mesh vertices.
	bbox := math3d.EmptyBBox3()
	for _, pt := range model.Points {
		bbox.Expand(pt.Point)
	}
	if !bbox.IsEmpty() {
		model.BoundsMin = bbox.Min
		model.BoundsMax = bbox.Max
		model.HasBounds = true
	}

	if len(model.Points) == 0 && len(model.MeshBuffers) == 0 {
		return nil, errors.New("stepimport: no valid geometric entities found in STEP data")
	}

	return model, nil
}

func triangulateFaces(faces []FaceLoop, compID uint32, revLabel string) *scene.MeshBuffer {
	mb := &scene.MeshBuffer{RevisionID: revLabel}
	var panelID uint32
	for _, fl := range faces {
		n := len(fl.Points)
		if n < 3 {
			continue
		}
		panelID++
		p0 := fl.Points[0]
		for i := 1; i < n-1; i++ {
			p1 := fl.Points[i]
			p2 := fl.Points[i+1]
			if !fl.SameSense {
				p1, p2 = p2, p1
			}
			e1 := p1.Sub(p0)
			e2 := p2.Sub(p0)
			norm := e1.Cross(e2)
			if norm.Norm() > 1e-12 {
				norm = norm.Normalized()
			} else {
				norm = math3d.Vec3{Z: 1}
			}
			base := uint32(len(mb.Positions) / 3)
			mb.Positions = append(mb.Positions,
				float32(p0.X), float32(p0.Y), float32(p0.Z),
				float32(p1.X), float32(p1.Y), float32(p1.Z),
				float32(p2.X), float32(p2.Y), float32(p2.Z),
			)
			nx, ny, nz := float32(norm.X), float32(norm.Y), float32(norm.Z)
			mb.Normals = append(mb.Normals,
				nx, ny, nz,
				nx, ny, nz,
				nx, ny, nz,
			)
			mb.Indices = append(mb.Indices, base, base+1, base+2)
			mb.ComponentID = append(mb.ComponentID, compID)
			mb.PanelID = append(mb.PanelID, panelID)
		}
	}
	mb.ComputeBBox()
	return mb
}

func stripSTEPComments(data []byte) ([]byte, error) {
	out := make([]byte, 0, len(data))
	inQuote := false
	for i := 0; i < len(data); i++ {
		b := data[i]
		if inQuote {
			out = append(out, b)
			if b == '\'' {
				if i+1 < len(data) && data[i+1] == '\'' {
					i++
					out = append(out, data[i])
				} else {
					inQuote = false
				}
			}
			continue
		}
		if b == '\'' {
			inQuote = true
			out = append(out, b)
			continue
		}
		if b == '/' && i+1 < len(data) && data[i+1] == '*' {
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return nil, errors.New("stepimport: unterminated /* comment")
			}
			i += 2 + end + 1
			out = append(out, ' ')
			continue
		}
		out = append(out, b)
	}
	if inQuote {
		return nil, errors.New("stepimport: unterminated string literal")
	}
	return out, nil
}

func isSTEPIdentChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
}

func asciiEqualFoldBytes(a []byte, upper string) bool {
	if len(a) != len(upper) {
		return false
	}
	for i := 0; i < len(upper); i++ {
		c := a[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c != upper[i] {
			return false
		}
	}
	return true
}

func indexTokenFoldOutsideQuotes(data []byte, upperToken string) int {
	n := len(upperToken)
	inQuote := false
	for i := 0; i < len(data); i++ {
		b := data[i]
		if inQuote {
			if b == '\'' {
				if i+1 < len(data) && data[i+1] == '\'' {
					i++
				} else {
					inQuote = false
				}
			}
			continue
		}
		if b == '\'' {
			inQuote = true
			continue
		}
		if i+n <= len(data) && (i == 0 || !isSTEPIdentChar(data[i-1])) && asciiEqualFoldBytes(data[i:i+n], upperToken) {
			return i
		}
	}
	return -1
}

func extractSection(data []byte, marker string) []byte {
	idx := indexTokenFoldOutsideQuotes(data, marker)
	if idx < 0 {
		return nil
	}
	rest := data[idx+len(marker):]
	end := indexTokenFoldOutsideQuotes(rest, "ENDSEC;")
	if end < 0 {
		return rest
	}
	return rest[:end]
}

func parseHeaderSection(sec []byte) HeaderMetadata {
	var hdr HeaderMetadata
	if len(sec) == 0 {
		return hdr
	}
	for _, stmt := range splitStatements(string(sec)) {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		open := strings.IndexByte(stmt, '(')
		closeIdx := strings.LastIndexByte(stmt, ')')
		if open <= 0 || closeIdx <= open {
			continue
		}
		kind := strings.ToUpper(strings.TrimSpace(stmt[:open]))
		args := stmt[open+1 : closeIdx]
		parts := splitTopLevel(args)
		switch kind {
		case "FILE_DESCRIPTION":
			if len(parts) > 0 {
				hdr.Descriptions = parseStringList(parts[0])
			}
			if len(parts) > 1 {
				hdr.ImplementationLevel = unquoteSTEP(parts[1])
			}
		case "FILE_NAME":
			if len(parts) > 0 {
				hdr.FileName = unquoteSTEP(parts[0])
			}
			if len(parts) > 1 {
				hdr.Timestamp = unquoteSTEP(parts[1])
			}
			if len(parts) > 2 {
				hdr.Authors = parseStringList(parts[2])
			}
			if len(parts) > 3 {
				hdr.Organizations = parseStringList(parts[3])
			}
			if len(parts) > 4 {
				hdr.Preprocessor = unquoteSTEP(parts[4])
			}
			if len(parts) > 5 {
				hdr.OriginatingSystem = unquoteSTEP(parts[5])
			}
		case "FILE_SCHEMA":
			if len(parts) > 0 {
				hdr.Schemas = parseStringList(parts[0])
			}
		}
	}
	return hdr
}

func parseDataEntities(sec []byte) (map[int]rawEntity, []int, error) {
	stmts := splitStatements(string(sec))
	if len(stmts) > MaxSTEPEntities {
		return nil, nil, fmt.Errorf("stepimport: entity count %d exceeds %d limit", len(stmts), MaxSTEPEntities)
	}
	entities := make(map[int]rawEntity, len(stmts))
	ordered := make([]int, 0, len(stmts))
	for _, stmt := range stmts {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" || stmt[0] != '#' {
			continue
		}
		if err := checkParenDepth(stmt); err != nil {
			return nil, nil, err
		}
		eq := strings.IndexByte(stmt, '=')
		if eq <= 1 {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSpace(stmt[1:eq]))
		if err != nil || id <= 0 {
			continue
		}
		rhs := strings.TrimSpace(stmt[eq+1:])
		if rhs == "" {
			continue
		}
		kind := ""
		args := rhs
		if rhs[0] == '(' {
			kind = "COMPLEX"
			args = rhs
		} else {
			open := strings.IndexByte(rhs, '(')
			closeIdx := strings.LastIndexByte(rhs, ')')
			if open <= 0 || closeIdx <= open {
				continue
			}
			kind = strings.ToUpper(strings.TrimSpace(rhs[:open]))
			args = rhs[open+1 : closeIdx]
		}
		if _, dup := entities[id]; !dup {
			ordered = append(ordered, id)
		}
		entities[id] = rawEntity{id: id, kind: kind, args: args}
	}
	sort.Ints(ordered)
	return entities, ordered, nil
}

func checkParenDepth(s string) error {
	depth := 0
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
				} else {
					inQuote = false
				}
			}
			continue
		}
		switch c {
		case '\'':
			inQuote = true
		case '(':
			depth++
			if depth > MaxParenDepth {
				return fmt.Errorf("stepimport: parenthesis nesting exceeds %d", MaxParenDepth)
			}
		case ')':
			depth--
			if depth < 0 {
				return errors.New("stepimport: unmatched ')' in STEP entity")
			}
		}
	}
	if inQuote {
		return errors.New("stepimport: unterminated string literal in STEP entity")
	}
	if depth != 0 {
		return errors.New("stepimport: unmatched '(' in STEP entity")
	}
	return nil
}

func detectUnits(entities map[int]rawEntity, ordered []int, model *ImportedModel) {
	for _, id := range ordered {
		ent := entities[id]
		if ent.kind != "SI_UNIT" && ent.kind != "COMPLEX" {
			continue
		}
		up := strings.ToUpper(ent.args)
		if !strings.Contains(up, "SI_UNIT") && ent.kind != "SI_UNIT" {
			continue
		}
		if !strings.Contains(up, ".METRE.") {
			continue
		}
		if strings.Contains(up, ".MILLI.") {
			model.UnitName = "mm"
			model.UnitScaleToMeters = 0.001
			return
		}
		if strings.Contains(up, ".CENTI.") {
			model.UnitName = "cm"
			model.UnitScaleToMeters = 0.01
			return
		}
		model.UnitName = "m"
		model.UnitScaleToMeters = 1.0
		return
	}
}

func splitStatements(s string) []string {
	var out []string
	start := 0
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
				} else {
					inQuote = false
				}
			}
			continue
		}
		if c == '\'' {
			inQuote = true
		} else if c == ';' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		if tail := strings.TrimSpace(s[start:]); tail != "" {
			out = append(out, tail)
		}
	}
	return out
}

func splitTopLevel(s string) []string {
	var out []string
	depth := 0
	inQuote := false
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
				} else {
					inQuote = false
				}
			}
			continue
		}
		switch c {
		case '\'':
			inQuote = true
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	out = append(out, strings.TrimSpace(s[start:]))
	return out
}

func unquoteSTEP(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

func parseStringList(s string) []string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '(' && s[len(s)-1] == ')' {
		s = s[1 : len(s)-1]
	}
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := splitTopLevel(s)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if u := unquoteSTEP(p); u != "" {
			out = append(out, u)
		}
	}
	return out
}

func parseNamedVec3(args string) (string, math3d.Vec3, error) {
	parts := splitTopLevel(args)
	if len(parts) < 2 {
		return "", math3d.Vec3{}, errors.New("expected name and coordinate tuple")
	}
	name := unquoteSTEP(parts[0])
	tuple := strings.TrimSpace(parts[1])
	if len(tuple) < 2 || tuple[0] != '(' || tuple[len(tuple)-1] != ')' {
		return "", math3d.Vec3{}, fmt.Errorf("malformed tuple %q", tuple)
	}
	nums := splitTopLevel(tuple[1 : len(tuple)-1])
	if len(nums) < 2 || len(nums) > 3 {
		return "", math3d.Vec3{}, fmt.Errorf("expected 2 or 3 coordinates, got %d", len(nums))
	}
	var vals [3]float64
	for i, raw := range nums {
		v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return "", math3d.Vec3{}, fmt.Errorf("non-finite coordinate %q", raw)
		}
		vals[i] = v
	}
	return name, math3d.Vec3{X: vals[0], Y: vals[1], Z: vals[2]}, nil
}

func parseSingleRef(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '#' {
		return 0, false
	}
	id, err := strconv.Atoi(s[1:])
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func parseEntityRefs(s string) []int {
	var refs []int
	inQuote := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
				} else {
					inQuote = false
				}
			}
			continue
		}
		if c == '\'' {
			inQuote = true
			continue
		}
		if c == '#' {
			j := i + 1
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			if j > i+1 {
				if id, err := strconv.Atoi(s[i+1 : j]); err == nil && id > 0 {
					refs = append(refs, id)
				}
				i = j - 1
			}
		}
	}
	return refs
}

func parseTrailingBool(args string, def bool) bool {
	parts := splitTopLevel(args)
	if len(parts) == 0 {
		return def
	}
	last := strings.ToUpper(strings.TrimSpace(parts[len(parts)-1]))
	if last == ".F." {
		return false
	}
	if last == ".T." {
		return true
	}
	return def
}
