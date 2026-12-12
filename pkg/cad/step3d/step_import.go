// Package step3d provides a pure-Go ISO 10303-21 STEP AP214/AP242 geometry
// importer and a generic 3D mechanical clash and enclosure clearance engine.
package step3d

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// MaxSTEPBytes caps STEP input size to 16 MiB to guard against hostile files.
	MaxSTEPBytes = 16 << 20
	// MaxSTEPEntities caps parsed entity count to 100,000 entities.
	MaxSTEPEntities = 100000
	// maxParseDepth caps nested parenthesis recursion inside STEP arguments.
	maxParseDepth = 64
)

// SolidMesh identifies a single MANIFOLD_SOLID_BREP or shell within a Mesh3D.
type SolidMesh struct {
	Name          string     `json:"name"`
	TriangleStart int        `json:"triangle_start"`
	TriangleCount int        `json:"triangle_count"`
	BBoxMin       [3]float64 `json:"bbox_min"`
	BBoxMax       [3]float64 `json:"bbox_max"`
}

// Mesh3D holds triangulated 3D geometry in millimeters with its axis-aligned bounding box.
type Mesh3D struct {
	Name      string       `json:"name,omitempty"`
	Vertices  [][3]float64 `json:"vertices"`
	Triangles [][3]int     `json:"triangles"`
	BBoxMin   [3]float64   `json:"bbox_min"`
	BBoxMax   [3]float64   `json:"bbox_max"`
	Solids    []SolidMesh  `json:"solids,omitempty"`
}

type stepEntity struct {
	id   int
	kind string
	args string
}

type edgeCurve struct {
	startVert int
	endVert   int
	sameSense bool
}

type orientedEdge struct {
	edgeRef     int
	orientation bool
}

type faceBound struct {
	loopRef     int
	orientation bool
	isOuter     bool
}

type advancedFace struct {
	boundRefs []int
	sameSense bool
}

type manifoldSolid struct {
	name     string
	shellRef int
}

// ParseSTEP parses an ISO 10303-21 STEP AP214/AP242 file (bounded to <= 16 MiB
// and <= 100,000 entities, with zero panics on malformed input) into a
// triangulated Mesh3D in millimeters. It parses CARTESIAN_POINT, VERTEX_POINT,
// EDGE_CURVE, ORIENTED_EDGE, EDGE_LOOP, POLY_LOOP, FACE_OUTER_BOUND /
// FACE_BOUND, ADVANCED_FACE, CLOSED_SHELL / OPEN_SHELL, and
// MANIFOLD_SOLID_BREP / FACETED_BREP.
func ParseSTEP(data []byte) (Mesh3D, error) {
	if len(data) == 0 {
		return Mesh3D{}, errors.New("step3d: empty STEP data")
	}
	if len(data) > MaxSTEPBytes {
		return Mesh3D{}, fmt.Errorf("step3d: STEP input %d bytes exceeds limit %d", len(data), MaxSTEPBytes)
	}
	if !bytes.Contains(data, []byte("ISO-10303-21")) {
		return Mesh3D{}, errors.New("step3d: missing ISO-10303-21 header")
	}

	cleaned := stripSTEPComments(data)
	dataSection, err := extractDataSection(cleaned)
	if err != nil {
		return Mesh3D{}, err
	}

	entities, unitScaleMM, err := parseSTEPEntities(dataSection)
	if err != nil {
		return Mesh3D{}, err
	}

	return buildMeshFromEntities(entities, unitScaleMM)
}

func stripSTEPComments(data []byte) string {
	var sb strings.Builder
	sb.Grow(len(data))
	inString := false
	n := len(data)
	for i := 0; i < n; i++ {
		c := data[i]
		if inString {
			sb.WriteByte(c)
			if c == '\'' {
				if i+1 < n && data[i+1] == '\'' {
					sb.WriteByte(data[i+1])
					i++
				} else {
					inString = false
				}
			}
			continue
		}
		if c == '\'' {
			inString = true
			sb.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < n && data[i+1] == '*' {
			i += 2
			for i+1 < n && !(data[i] == '*' && data[i+1] == '/') {
				i++
			}
			i++
			sb.WriteByte(' ')
			continue
		}
		sb.WriteByte(c)
	}
	return sb.String()
}

func extractDataSection(text string) (string, error) {
	upper := strings.ToUpper(text)
	start := strings.Index(upper, "DATA;")
	if start < 0 {
		return "", errors.New("step3d: missing DATA; section")
	}
	body := text[start+len("DATA;"):]
	upperBody := upper[start+len("DATA;"):]
	end := strings.Index(upperBody, "ENDSEC;")
	if end >= 0 {
		body = body[:end]
	}
	return body, nil
}

func parseSTEPEntities(section string) (map[int]stepEntity, float64, error) {
	entities := make(map[int]stepEntity)
	unitScaleMM := 1.0

	stmts := splitSTEPStatements(section)
	if len(stmts) > MaxSTEPEntities {
		return nil, 1.0, fmt.Errorf("step3d: entity count %d exceeds limit %d", len(stmts), MaxSTEPEntities)
	}

	for _, raw := range stmts {
		stmt := strings.TrimSpace(raw)
		if stmt == "" || stmt[0] != '#' {
			continue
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

		upperRHS := strings.ToUpper(rhs)
		if strings.Contains(upperRHS, "LENGTH_UNIT") && strings.Contains(upperRHS, "SI_UNIT") {
			unitScaleMM = detectLengthScaleMM(upperRHS)
		}

		if rhs[0] == '(' {
			entities[id] = stepEntity{id: id, kind: "COMPLEX", args: rhs}
			continue
		}

		openParen := strings.IndexByte(rhs, '(')
		closeParen := strings.LastIndexByte(rhs, ')')
		if openParen <= 0 || closeParen <= openParen {
			continue
		}
		kind := strings.ToUpper(strings.TrimSpace(rhs[:openParen]))
		args := rhs[openParen+1 : closeParen]
		entities[id] = stepEntity{id: id, kind: kind, args: args}
	}

	if len(entities) == 0 {
		return nil, 1.0, errors.New("step3d: no valid entities in DATA section")
	}
	return entities, unitScaleMM, nil
}

func detectLengthScaleMM(upperRHS string) float64 {
	switch {
	case strings.Contains(upperRHS, ".MILLI.") && strings.Contains(upperRHS, ".METRE."):
		return 1.0
	case strings.Contains(upperRHS, ".CENTI.") && strings.Contains(upperRHS, ".METRE."):
		return 10.0
	case strings.Contains(upperRHS, ".MICRO.") && strings.Contains(upperRHS, ".METRE."):
		return 0.001
	case strings.Contains(upperRHS, "$.") && strings.Contains(upperRHS, ".METRE."),
		strings.Contains(upperRHS, "$,.METRE."):
		return 1000.0
	default:
		return 1.0
	}
}

func splitSTEPStatements(section string) []string {
	stmts := []string{}
	var cur strings.Builder
	inString := false
	n := len(section)
	for i := 0; i < n; i++ {
		c := section[i]
		if inString {
			cur.WriteByte(c)
			if c == '\'' {
				if i+1 < n && section[i+1] == '\'' {
					cur.WriteByte(section[i+1])
					i++
				} else {
					inString = false
				}
			}
			continue
		}
		if c == '\'' {
			inString = true
			cur.WriteByte(c)
			continue
		}
		if c == ';' {
			if cur.Len() > 0 {
				stmts = append(stmts, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		stmts = append(stmts, cur.String())
	}
	return stmts
}

func buildMeshFromEntities(entities map[int]stepEntity, scaleMM float64) (Mesh3D, error) {
	points := make(map[int][3]float64)
	vertices := make(map[int]int)
	edgeCurves := make(map[int]edgeCurve)
	orientedEdges := make(map[int]orientedEdge)
	edgeLoops := make(map[int][]int)
	polyLoops := make(map[int][]int)
	faceBounds := make(map[int]faceBound)
	faces := make(map[int]advancedFace)
	shells := make(map[int][]int)
	solids := make([]manifoldSolid, 0)

	for id, ent := range entities {
		switch ent.kind {
		case "CARTESIAN_POINT":
			if pt, ok := parseCartesianPoint(ent.args, scaleMM); ok {
				points[id] = pt
			}
		case "VERTEX_POINT":
			args := splitTopLevelArgs(ent.args)
			if len(args) >= 2 {
				if ref, ok := parseEntityRef(args[1]); ok {
					vertices[id] = ref
				}
			}
		case "EDGE_CURVE":
			args := splitTopLevelArgs(ent.args)
			if len(args) >= 5 {
				v1, ok1 := parseEntityRef(args[1])
				v2, ok2 := parseEntityRef(args[2])
				if ok1 && ok2 {
					edgeCurves[id] = edgeCurve{
						startVert: v1,
						endVert:   v2,
						sameSense: parseSTEPBool(args[4], true),
					}
				}
			}
		case "ORIENTED_EDGE":
			args := splitTopLevelArgs(ent.args)
			if len(args) >= 5 {
				if ref, ok := parseEntityRef(args[3]); ok {
					orientedEdges[id] = orientedEdge{
						edgeRef:     ref,
						orientation: parseSTEPBool(args[4], true),
					}
				}
			}
		case "EDGE_LOOP":
			args := splitTopLevelArgs(ent.args)
			if len(args) >= 2 {
				edgeLoops[id] = parseRefList(args[1])
			}
		case "POLY_LOOP":
			args := splitTopLevelArgs(ent.args)
			if len(args) >= 2 {
				polyLoops[id] = parseRefList(args[1])
			}
		case "FACE_OUTER_BOUND", "FACE_BOUND":
			args := splitTopLevelArgs(ent.args)
			if len(args) >= 3 {
				if ref, ok := parseEntityRef(args[1]); ok {
					faceBounds[id] = faceBound{
						loopRef:     ref,
						orientation: parseSTEPBool(args[2], true),
						isOuter:     ent.kind == "FACE_OUTER_BOUND",
					}
				}
			}
		case "ADVANCED_FACE", "FACE_SURFACE":
			args := splitTopLevelArgs(ent.args)
			if len(args) >= 4 {
				faces[id] = advancedFace{
					boundRefs: parseRefList(args[1]),
					sameSense: parseSTEPBool(args[3], true),
				}
			}
		case "CLOSED_SHELL", "OPEN_SHELL":
			args := splitTopLevelArgs(ent.args)
			if len(args) >= 2 {
				shells[id] = parseRefList(args[1])
			}
		case "MANIFOLD_SOLID_BREP", "FACETED_BREP":
			args := splitTopLevelArgs(ent.args)
			if len(args) >= 2 {
				if ref, ok := parseEntityRef(args[1]); ok {
					solids = append(solids, manifoldSolid{
						name:     unquoteSTEPStr(args[0]),
						shellRef: ref,
					})
				}
			}
		}
	}

	mesh := Mesh3D{
		Vertices:  [][3]float64{},
		Triangles: [][3]int{},
		Solids:    []SolidMesh{},
	}

	ptToVertIdx := make(map[int]int)
	addPoint := func(ptID int) (int, bool) {
		if idx, exists := ptToVertIdx[ptID]; exists {
			return idx, true
		}
		pt, ok := points[ptID]
		if !ok {
			return -1, false
		}
		idx := len(mesh.Vertices)
		mesh.Vertices = append(mesh.Vertices, pt)
		ptToVertIdx[ptID] = idx
		return idx, true
	}

	triangulateFace := func(faceID int) [][3]int {
		af, ok := faces[faceID]
		if !ok {
			return nil
		}
		chosenBounds := make([]faceBound, 0, len(af.boundRefs))
		for _, bRef := range af.boundRefs {
			fb, exists := faceBounds[bRef]
			if !exists {
				continue
			}
			if fb.isOuter {
				chosenBounds = append([]faceBound{fb}, chosenBounds...)
				break
			}
			chosenBounds = append(chosenBounds, fb)
		}
		if len(chosenBounds) == 0 {
			return nil
		}
		fb := chosenBounds[0]

		var ptIDs []int
		if oeRefs, isEdgeLoop := edgeLoops[fb.loopRef]; isEdgeLoop {
			ptIDs = collectEdgeLoopPoints(oeRefs, orientedEdges, edgeCurves, vertices)
		} else if plRefs, isPolyLoop := polyLoops[fb.loopRef]; isPolyLoop {
			ptIDs = plRefs
		}
		if len(ptIDs) < 3 {
			return nil
		}

		polyIdx := make([]int, 0, len(ptIDs))
		for _, pid := range ptIDs {
			vIdx, ok := addPoint(pid)
			if !ok {
				continue
			}
			if len(polyIdx) > 0 && polyIdx[len(polyIdx)-1] == vIdx {
				continue
			}
			polyIdx = append(polyIdx, vIdx)
		}
		if len(polyIdx) > 1 && polyIdx[0] == polyIdx[len(polyIdx)-1] {
			polyIdx = polyIdx[:len(polyIdx)-1]
		}
		if len(polyIdx) < 3 {
			return nil
		}

		reverse := !fb.orientation
		if !af.sameSense {
			reverse = !reverse
		}
		if reverse {
			for i, j := 0, len(polyIdx)-1; i < j; i, j = i+1, j-1 {
				polyIdx[i], polyIdx[j] = polyIdx[j], polyIdx[i]
			}
		}

		return triangulatePolygon(polyIdx, mesh.Vertices)
	}

	if len(solids) > 0 {
		for _, sol := range solids {
			faceRefs, ok := shells[sol.shellRef]
			if !ok {
				continue
			}
			triStart := len(mesh.Triangles)
			for _, fRef := range faceRefs {
				tris := triangulateFace(fRef)
				mesh.Triangles = append(mesh.Triangles, tris...)
			}
			triCount := len(mesh.Triangles) - triStart
			if triCount > 0 {
				sMin, sMax := computeTriangleRangeBBox(mesh.Vertices, mesh.Triangles[triStart:])
				mesh.Solids = append(mesh.Solids, SolidMesh{
					Name:          sol.name,
					TriangleStart: triStart,
					TriangleCount: triCount,
					BBoxMin:       sMin,
					BBoxMax:       sMax,
				})
			}
		}
	} else if len(shells) > 0 {
		for sID, faceRefs := range shells {
			triStart := len(mesh.Triangles)
			for _, fRef := range faceRefs {
				mesh.Triangles = append(mesh.Triangles, triangulateFace(fRef)...)
			}
			triCount := len(mesh.Triangles) - triStart
			if triCount > 0 {
				sMin, sMax := computeTriangleRangeBBox(mesh.Vertices, mesh.Triangles[triStart:])
				mesh.Solids = append(mesh.Solids, SolidMesh{
					Name:          fmt.Sprintf("SHELL_%d", sID),
					TriangleStart: triStart,
					TriangleCount: triCount,
					BBoxMin:       sMin,
					BBoxMax:       sMax,
				})
			}
		}
	} else {
		for fID := range faces {
			mesh.Triangles = append(mesh.Triangles, triangulateFace(fID)...)
		}
	}

	if len(mesh.Vertices) == 0 || len(mesh.Triangles) == 0 {
		return Mesh3D{}, errors.New("step3d: no triangulatable B-rep geometry found")
	}

	mesh.BBoxMin, mesh.BBoxMax = computeMeshBBox(mesh.Vertices)
	return mesh, nil
}

func collectEdgeLoopPoints(
	oeRefs []int,
	orientedEdges map[int]orientedEdge,
	edgeCurves map[int]edgeCurve,
	vertices map[int]int,
) []int {
	ptIDs := make([]int, 0, len(oeRefs))
	for _, oeRef := range oeRefs {
		oe, ok := orientedEdges[oeRef]
		if !ok {
			continue
		}
		ec, ok := edgeCurves[oe.edgeRef]
		if !ok {
			continue
		}
		vStart := ec.startVert
		if !oe.orientation {
			vStart = ec.endVert
		}
		if ptRef, ok := vertices[vStart]; ok {
			ptIDs = append(ptIDs, ptRef)
		}
	}
	return ptIDs
}

func triangulatePolygon(poly []int, verts [][3]float64) [][3]int {
	n := len(poly)
	if n < 3 {
		return nil
	}
	tris := make([][3]int, 0, n-2)
	v0 := poly[0]
	for i := 1; i+1 < n; i++ {
		v1 := poly[i]
		v2 := poly[i+1]
		if triangleAreaSq(verts[v0], verts[v1], verts[v2]) > 1e-12 {
			tris = append(tris, [3]int{v0, v1, v2})
		}
	}
	return tris
}

func triangleAreaSq(a, b, c [3]float64) float64 {
	ux, uy, uz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
	vx, vy, vz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
	cx := uy*vz - uz*vy
	cy := uz*vx - ux*vz
	cz := ux*vy - uy*vx
	return cx*cx + cy*cy + cz*cz
}

func parseCartesianPoint(args string, scaleMM float64) ([3]float64, bool) {
	parts := splitTopLevelArgs(args)
	if len(parts) < 2 {
		return [3]float64{}, false
	}
	coordStr := strings.TrimSpace(parts[1])
	if len(coordStr) < 2 || coordStr[0] != '(' || coordStr[len(coordStr)-1] != ')' {
		return [3]float64{}, false
	}
	coords := splitTopLevelArgs(coordStr[1 : len(coordStr)-1])
	if len(coords) < 3 {
		return [3]float64{}, false
	}
	var pt [3]float64
	for i := range 3 {
		v, err := strconv.ParseFloat(strings.TrimSpace(coords[i]), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return [3]float64{}, false
		}
		pt[i] = v * scaleMM
	}
	return pt, true
}

func splitTopLevelArgs(s string) []string {
	out := []string{}
	depth := 0
	inString := false
	start := 0
	n := len(s)
	for i := 0; i < n; i++ {
		c := s[i]
		if inString {
			if c == '\'' {
				if i+1 < n && s[i+1] == '\'' {
					i++
				} else {
					inString = false
				}
			}
			continue
		}
		switch c {
		case '\'':
			inString = true
		case '(':
			depth++
			if depth > maxParseDepth {
				return out
			}
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if start <= n {
		out = append(out, strings.TrimSpace(s[start:]))
	}
	return out
}

func parseEntityRef(tok string) (int, bool) {
	t := strings.TrimSpace(tok)
	if len(t) < 2 || t[0] != '#' {
		return 0, false
	}
	id, err := strconv.Atoi(t[1:])
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func parseRefList(tok string) []int {
	t := strings.TrimSpace(tok)
	if len(t) < 2 || t[0] != '(' || t[len(t)-1] != ')' {
		return nil
	}
	parts := splitTopLevelArgs(t[1 : len(t)-1])
	refs := make([]int, 0, len(parts))
	for _, p := range parts {
		if id, ok := parseEntityRef(p); ok {
			refs = append(refs, id)
		}
	}
	return refs
}

func parseSTEPBool(tok string, fallback bool) bool {
	switch strings.ToUpper(strings.TrimSpace(tok)) {
	case ".T.":
		return true
	case ".F.":
		return false
	default:
		return fallback
	}
}

func unquoteSTEPStr(tok string) string {
	t := strings.TrimSpace(tok)
	if len(t) >= 2 && t[0] == '\'' && t[len(t)-1] == '\'' {
		return strings.ReplaceAll(t[1:len(t)-1], "''", "'")
	}
	return t
}

func computeMeshBBox(verts [][3]float64) ([3]float64, [3]float64) {
	bmin := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	bmax := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, v := range verts {
		for i := range 3 {
			if v[i] < bmin[i] {
				bmin[i] = v[i]
			}
			if v[i] > bmax[i] {
				bmax[i] = v[i]
			}
		}
	}
	return bmin, bmax
}

func computeTriangleRangeBBox(verts [][3]float64, tris [][3]int) ([3]float64, [3]float64) {
	bmin := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	bmax := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, tri := range tris {
		for _, vi := range tri {
			if vi < 0 || vi >= len(verts) {
				continue
			}
			v := verts[vi]
			for i := range 3 {
				if v[i] < bmin[i] {
					bmin[i] = v[i]
				}
				if v[i] > bmax[i] {
					bmax[i] = v[i]
				}
			}
		}
	}
	return bmin, bmax
}
