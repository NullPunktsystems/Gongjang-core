package cadexport

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// makeBoxTriangles builds a closed 12-triangle axis-aligned box [0,dx]x[0,dy]x[0,dz].
// When invertWinding is true, every triangle is flipped inward to test automatic
// outward normal / positive signed volume correction.
func makeBoxTriangles(dx, dy, dz float64, invertWinding bool) []Triangle {
	v := [8]math3d.Vec3{
		{X: 0, Y: 0, Z: 0},    // 0
		{X: dx, Y: 0, Z: 0},   // 1
		{X: dx, Y: dy, Z: 0},  // 2
		{X: 0, Y: dy, Z: 0},   // 3
		{X: 0, Y: 0, Z: dz},   // 4
		{X: dx, Y: 0, Z: dz},  // 5
		{X: dx, Y: dy, Z: dz}, // 6
		{X: 0, Y: dy, Z: dz},  // 7
	}
	idx := [][3]int{
		{0, 2, 1}, {0, 3, 2}, // -Z bottom
		{4, 5, 6}, {4, 6, 7}, // +Z top
		{0, 1, 5}, {0, 5, 4}, // -Y front
		{3, 7, 6}, {3, 6, 2}, // +Y back
		{0, 4, 7}, {0, 7, 3}, // -X left
		{1, 2, 6}, {1, 6, 5}, // +X right
	}
	tris := make([]Triangle, 0, len(idx))
	for _, f := range idx {
		a, b, c := v[f[0]], v[f[1]], v[f[2]]
		if invertWinding {
			b, c = c, b
		}
		tris = append(tris, Triangle{A: a, B: b, C: c})
	}
	return tris
}

// assertSTEPNoEdgeCurvePointsToSurface verifies that every EDGE_CURVE's 3rd
// geometry reference points to a 3D curve entity (LINE or B_SPLINE_CURVE_WITH_KNOTS)
// and NEVER to a surface entity (B_SPLINE_SURFACE_WITH_KNOTS or PLANE).
func assertSTEPNoEdgeCurvePointsToSurface(t *testing.T, stp []byte) {
	t.Helper()
	entityKind := make(map[string]string)
	defRe := regexp.MustCompile(`^(#\d+)=([A-Z0-9_]+)\(`)
	edgeRe := regexp.MustCompile(`^#\d+=EDGE_CURVE\([^,]*,#\d+,#\d+,(#\d+),`)

	lines := strings.Split(string(stp), "\n")
	for _, line := range lines {
		if m := defRe.FindStringSubmatch(line); len(m) == 3 {
			entityKind[m[1]] = m[2]
		}
	}
	edgeCount := 0
	for _, line := range lines {
		m := edgeRe.FindStringSubmatch(line)
		if len(m) != 2 {
			continue
		}
		edgeCount++
		ref := m[1]
		kind := entityKind[ref]
		if kind != "LINE" && kind != "B_SPLINE_CURVE_WITH_KNOTS" {
			t.Fatalf("EDGE_CURVE references non-curve entity %s (%q) in line: %s", ref, kind, line)
		}
	}
	if edgeCount == 0 {
		t.Fatalf("expected at least one EDGE_CURVE in STEP output")
	}
}

func TestAllCADExporters(t *testing.T) {
	part := AssemblyPart{
		ID:       "SKIN_01",
		Name:     "Upper Panel",
		HasNURBS: true,
		ControlNet: [2][4]math3d.Vec3{
			{{X: 0, Y: 0, Z: 0}, {X: 100, Y: 0, Z: 20}, {X: 250, Y: 0, Z: 10}, {X: 400, Y: 0, Z: 0}},
			{{X: 50, Y: 500, Z: 0}, {X: 150, Y: 500, Z: 15}, {X: 260, Y: 500, Z: 8}, {X: 380, Y: 500, Z: 0}},
		},
		Triangles: []Triangle{
			{A: math3d.Vec3{X: 0, Y: 0, Z: 0}, B: math3d.Vec3{X: 100, Y: 0, Z: 0}, C: math3d.Vec3{X: 0, Y: 100, Z: 0}},
		},
		Contours2D: [][]math3d.Vec2{
			{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 50}, {X: 0, Y: 50}},
		},
	}
	nurbsOnly := AssemblyPart{
		ID:         "OML_NURBS",
		Name:       "NURBS Skin",
		HasNURBS:   true,
		ControlNet: part.ControlNet,
	}
	assy := Assembly{
		ID:           "GJ-ASSY-01",
		Name:         "Demo Structure",
		Revision:     "A",
		MaterialSpec: "AL 7075-T651",
		ProfileTolMM: 0.20,
		Parts:        []AssemblyPart{part, nurbsOnly},
	}

	stp, err := ExportSTEPAP242(assy, STEPPMIOptions{IncludePMI: true, ProvenanceHash: "sha256:abc"})
	if err != nil || !strings.Contains(string(stp), "B_SPLINE_SURFACE_WITH_KNOTS") || !strings.Contains(string(stp), "SURFACE_PROFILE_TOLERANCE") {
		t.Fatalf("ExportSTEPAP242 failed: err=%v", err)
	}
	assertSTEPNoEdgeCurvePointsToSurface(t, stp)

	igs, err := ExportIGES(assy)
	if err != nil || !strings.Contains(string(igs), "128,1,3,1,3") {
		t.Fatalf("ExportIGES failed: err=%v", err)
	}
	parsed128 := validateIGESEntity128File(t, igs)
	if len(parsed128) != 2 {
		t.Fatalf("expected 2 Entity 128 surfaces, got %d", len(parsed128))
	}

	stl, err := ExportSTL("Demo", part.Triangles)
	if err != nil || len(stl) != 84+50 || binary.LittleEndian.Uint32(stl[80:84]) != 1 {
		t.Fatalf("ExportSTL failed: len=%d err=%v", len(stl), err)
	}

	obj, err := ExportOBJ("SKIN_01", part.Triangles)
	if err != nil || !strings.Contains(string(obj), "f 1 2 3") {
		t.Fatalf("ExportOBJ failed: err=%v", err)
	}

	tmf, err := Export3MF("Demo", part.Triangles, map[string]string{"Material": "AL7075"})
	if err != nil {
		t.Fatalf("Export3MF failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(tmf), int64(len(tmf)))
	if err != nil || len(zr.File) != 3 {
		t.Fatalf("invalid 3MF zip: files=%d err=%v", len(zr.File), err)
	}

	dxf, err := ExportDXF("CUT_PROFILE", part.Contours2D)
	if err != nil || !strings.Contains(string(dxf), "POLYLINE") || !strings.Contains(string(dxf), "EOF") {
		t.Fatalf("ExportDXF failed: err=%v", err)
	}
}

func TestExportSTEPAP242_WatertightSolidAndInvertedWinding(t *testing.T) {
	t.Parallel()

	// Closed 100x50x20 mm box with intentionally inverted winding + 1 degenerate
	// triangle that must be filtered out without breaking watertight topology.
	tris := makeBoxTriangles(100, 50, 20, true)
	tris = append(tris, Triangle{
		A: math3d.Vec3{X: 1, Y: 1, Z: 1},
		B: math3d.Vec3{X: 1, Y: 1, Z: 1},
		C: math3d.Vec3{X: 2, Y: 1, Z: 1},
	})

	assy := Assembly{
		ID:   "WING_BOX",
		Name: "Watertight Wing Box",
		Parts: []AssemblyPart{
			{ID: "SPAR_BOX", Name: "Box Solid", Triangles: tris},
		},
	}

	stp, err := ExportSTEPAP242(assy, STEPPMIOptions{})
	if err != nil {
		t.Fatalf("ExportSTEPAP242 failed: %v", err)
	}
	s := string(stp)

	if !strings.Contains(s, "CLOSED_SHELL('SPAR_BOX_SHELL'") {
		t.Fatalf("expected CLOSED_SHELL for watertight box")
	}
	if !strings.Contains(s, "MANIFOLD_SOLID_BREP('SPAR_BOX_BREP'") {
		t.Fatalf("expected MANIFOLD_SOLID_BREP for watertight box")
	}
	if !strings.Contains(s, "ADVANCED_BREP_SHAPE_REPRESENTATION('WING_BOX_STEP'") {
		t.Fatalf("expected ADVANCED_BREP_SHAPE_REPRESENTATION for solid-only assembly")
	}
	if strings.Contains(s, "OPEN_SHELL") || strings.Contains(s, "SHELL_BASED_SURFACE_MODEL") {
		t.Fatalf("watertight solid must not emit OPEN_SHELL or SHELL_BASED_SURFACE_MODEL")
	}

	// A triangulated cube has 8 vertices, 18 unique undirected edges, 12 faces, 36 oriented edges.
	if got := strings.Count(s, "=VERTEX_POINT("); got != 8 {
		t.Fatalf("expected 8 deduplicated VERTEX_POINTs, got %d", got)
	}
	if got := strings.Count(s, "=EDGE_CURVE("); got != 18 {
		t.Fatalf("expected 18 shared undirected EDGE_CURVEs, got %d", got)
	}
	if got := strings.Count(s, "=ADVANCED_FACE("); got != 12 {
		t.Fatalf("expected 12 ADVANCED_FACEs, got %d", got)
	}
	if got := strings.Count(s, "=ORIENTED_EDGE("); got != 36 {
		t.Fatalf("expected 36 ORIENTED_EDGEs, got %d", got)
	}
	assertSTEPNoEdgeCurvePointsToSurface(t, stp)

	// Determinism check: second call must emit byte-identical STEP.
	stp2, err := ExportSTEPAP242(assy, STEPPMIOptions{})
	if err != nil || !bytes.Equal(stp, stp2) {
		t.Fatalf("ExportSTEPAP242 is not deterministic")
	}
}

func TestExportSTEPAP242_OpenNURBSPatchAndOpenMesh(t *testing.T) {
	t.Parallel()

	nurbsPart := AssemblyPart{
		ID:       "WING_SKIN",
		Name:     "Open NURBS Patch",
		HasNURBS: true,
		ControlNet: [2][4]math3d.Vec3{
			{{X: 0, Y: 0, Z: 0}, {X: 100, Y: 0, Z: 20}, {X: 250, Y: 0, Z: 10}, {X: 400, Y: 0, Z: 0}},
			{{X: 50, Y: 500, Z: 0}, {X: 150, Y: 500, Z: 15}, {X: 260, Y: 500, Z: 8}, {X: 380, Y: 500, Z: 0}},
		},
	}
	openMeshPart := AssemblyPart{
		ID:   "OPEN_PATCH",
		Name: "Open Triangle Patch",
		Triangles: []Triangle{
			{A: math3d.Vec3{X: 0, Y: 0, Z: 0}, B: math3d.Vec3{X: 10, Y: 0, Z: 0}, C: math3d.Vec3{X: 0, Y: 10, Z: 0}},
			{A: math3d.Vec3{X: 10, Y: 0, Z: 0}, B: math3d.Vec3{X: 10, Y: 10, Z: 0}, C: math3d.Vec3{X: 0, Y: 10, Z: 0}},
		},
	}

	stp, err := ExportSTEPAP242(Assembly{
		ID:    "OPEN_SURFACES",
		Parts: []AssemblyPart{nurbsPart, openMeshPart},
	}, STEPPMIOptions{})
	if err != nil {
		t.Fatalf("ExportSTEPAP242 failed: %v", err)
	}
	s := string(stp)

	if strings.Contains(s, "CLOSED_SHELL") || strings.Contains(s, "MANIFOLD_SOLID_BREP") {
		t.Fatalf("open surfaces must never be wrapped in CLOSED_SHELL or MANIFOLD_SOLID_BREP")
	}
	if !strings.Contains(s, "OPEN_SHELL('WING_SKIN_SHELL'") || !strings.Contains(s, "OPEN_SHELL('OPEN_PATCH_SHELL'") {
		t.Fatalf("expected OPEN_SHELL for both open NURBS and open triangle mesh")
	}
	if !strings.Contains(s, "SHELL_BASED_SURFACE_MODEL('WING_SKIN_SURF_MODEL'") {
		t.Fatalf("expected SHELL_BASED_SURFACE_MODEL for open NURBS patch")
	}
	if !strings.Contains(s, "MANIFOLD_SURFACE_SHAPE_REPRESENTATION('OPEN_SURFACES_STEP'") {
		t.Fatalf("expected MANIFOLD_SURFACE_SHAPE_REPRESENTATION for surface-only assembly")
	}
	if got := strings.Count(s, "=B_SPLINE_CURVE_WITH_KNOTS("); got != 2 {
		t.Fatalf("expected 2 B_SPLINE_CURVE_WITH_KNOTS boundary curves for NURBS patch, got %d", got)
	}
	assertSTEPNoEdgeCurvePointsToSurface(t, stp)
}

type parsedIGES128 struct {
	K1, K2, M1, M2 int
	Prop           [5]int
	KnotsU         []float64
	KnotsV         []float64
	Weights        []float64
	CtrlPts        []math3d.Vec3
	Bounds         [4]float64
}

// validateIGESEntity128File parses an IGES 5.3 ASCII buffer, validates 80-col
// framing, section counts, DE/P back-pointers, and every Entity 128 surface's
// knot counts (K1+M1+2, K2+M2+2), weights, (K1+1)*(K2+1) control net, and bounds.
func validateIGESEntity128File(t *testing.T, raw []byte) []parsedIGES128 {
	t.Helper()
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) == 0 {
		t.Fatalf("empty IGES output")
	}

	var sCount, gCount, dCount, pCount int
	type deEntry struct {
		entityType int
		paramStart int
		paramCount int
		deSeq      int
	}
	var dLines []string
	var pLines []string
	var tLine string

	for idx, ln := range lines {
		if len(ln) != 80 {
			t.Fatalf("IGES line %d has length %d, want 80: %q", idx+1, len(ln), ln)
		}
		sec := ln[72]
		switch sec {
		case 'S':
			sCount++
		case 'G':
			gCount++
		case 'D':
			dCount++
			dLines = append(dLines, ln)
		case 'P':
			pCount++
			pLines = append(pLines, ln)
		case 'T':
			tLine = ln
		default:
			t.Fatalf("IGES line %d has unknown section %q", idx+1, sec)
		}
	}
	if tLine == "" {
		t.Fatalf("missing IGES terminate (T) line")
	}
	checkT := func(offset int, want int, label string) {
		got, err := strconv.Atoi(strings.TrimSpace(tLine[offset : offset+7]))
		if err != nil || got != want {
			t.Fatalf("IGES T-line %s count = %q (err=%v), want %d", label, tLine[offset:offset+7], err, want)
		}
	}
	checkT(1, sCount, "S")
	checkT(9, gCount, "G")
	checkT(17, dCount, "D")
	checkT(25, pCount, "P")

	if dCount%2 != 0 {
		t.Fatalf("IGES D-section line count %d is not even", dCount)
	}
	var entries []deEntry
	for i := 0; i < len(dLines); i += 2 {
		l1, l2 := dLines[i], dLines[i+1]
		et1, _ := strconv.Atoi(strings.TrimSpace(l1[0:8]))
		et2, _ := strconv.Atoi(strings.TrimSpace(l2[0:8]))
		if et1 != 128 || et2 != 128 {
			t.Fatalf("DE pair %d has entity types (%d,%d), want (128,128)", i/2, et1, et2)
		}
		pStart, _ := strconv.Atoi(strings.TrimSpace(l1[8:16]))
		pCnt, _ := strconv.Atoi(strings.TrimSpace(l2[24:32]))
		deSeq, _ := strconv.Atoi(strings.TrimSpace(l1[73:80]))
		entries = append(entries, deEntry{
			entityType: et1,
			paramStart: pStart,
			paramCount: pCnt,
			deSeq:      deSeq,
		})
	}

	parseInt := func(tok, name string) int {
		v, err := strconv.Atoi(strings.TrimSpace(tok))
		if err != nil {
			t.Fatalf("invalid int for %s: %q (%v)", name, tok, err)
		}
		return v
	}
	parseFloat := func(tok, name string) float64 {
		v, err := strconv.ParseFloat(strings.TrimSpace(tok), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			t.Fatalf("invalid float for %s: %q (%v)", name, tok, err)
		}
		return v
	}

	results := make([]parsedIGES128, 0, len(entries))
	for ei, ent := range entries {
		if ent.paramStart < 1 || ent.paramStart+ent.paramCount-1 > len(pLines) {
			t.Fatalf("DE[%d] param range [%d..%d] out of bounds (total P lines=%d)", ei, ent.paramStart, ent.paramStart+ent.paramCount-1, len(pLines))
		}
		var joined strings.Builder
		for k := 0; k < ent.paramCount; k++ {
			pl := pLines[ent.paramStart-1+k]
			backPtr, _ := strconv.Atoi(strings.TrimSpace(pl[64:72]))
			if backPtr != ent.deSeq {
				t.Fatalf("DE[%d] P-line %d back-pointer=%d, want %d", ei, ent.paramStart+k, backPtr, ent.deSeq)
			}
			joined.WriteString(strings.TrimRight(pl[0:64], " "))
		}
		rec := strings.TrimSpace(joined.String())
		if !strings.HasSuffix(rec, ";") {
			t.Fatalf("DE[%d] parameter record missing ';' terminator: %q", ei, rec)
		}
		rec = strings.TrimSuffix(rec, ";")
		toks := strings.Split(rec, ",")
		if len(toks) < 14 {
			t.Fatalf("DE[%d] Entity 128 has too few tokens (%d)", ei, len(toks))
		}
		if et := parseInt(toks[0], "entityType"); et != 128 {
			t.Fatalf("DE[%d] param entityType=%d, want 128", ei, et)
		}
		k1 := parseInt(toks[1], "K1")
		k2 := parseInt(toks[2], "K2")
		m1 := parseInt(toks[3], "M1")
		m2 := parseInt(toks[4], "M2")
		if k1 < 1 || k2 < 1 || m1 < 1 || m1 > k1 || m2 < 1 || m2 > k2 {
			t.Fatalf("DE[%d] invalid degrees/indices K1=%d K2=%d M1=%d M2=%d", ei, k1, k2, m1, m2)
		}
		var props [5]int
		for p := range 5 {
			props[p] = parseInt(toks[5+p], "PROP")
			if props[p] != 0 && props[p] != 1 {
				t.Fatalf("DE[%d] PROP%d=%d, want 0 or 1", ei, p+1, props[p])
			}
		}

		nKnotsU := k1 + m1 + 2
		nKnotsV := k2 + m2 + 2
		nCtrl := (k1 + 1) * (k2 + 1)
		wantTokens := 14 + nKnotsU + nKnotsV + 4*nCtrl
		if len(toks) != wantTokens {
			t.Fatalf("DE[%d] Entity 128 token count=%d, want %d (K1=%d K2=%d M1=%d M2=%d)", ei, len(toks), wantTokens, k1, k2, m1, m2)
		}

		off := 10
		knotsU := make([]float64, nKnotsU)
		for i := range nKnotsU {
			knotsU[i] = parseFloat(toks[off+i], "knotU")
			if i > 0 && knotsU[i] < knotsU[i-1]-1e-12 {
				t.Fatalf("DE[%d] decreasing U knot at %d", ei, i)
			}
		}
		off += nKnotsU

		knotsV := make([]float64, nKnotsV)
		for i := range nKnotsV {
			knotsV[i] = parseFloat(toks[off+i], "knotV")
			if i > 0 && knotsV[i] < knotsV[i-1]-1e-12 {
				t.Fatalf("DE[%d] decreasing V knot at %d", ei, i)
			}
		}
		off += nKnotsV

		weights := make([]float64, nCtrl)
		allEqual := true
		for i := range nCtrl {
			weights[i] = parseFloat(toks[off+i], "weight")
			if weights[i] <= 0 {
				t.Fatalf("DE[%d] non-positive weight[%d]=%v", ei, i, weights[i])
			}
			if i > 0 && math.Abs(weights[i]-weights[0]) > 1e-12 {
				allEqual = false
			}
		}
		if props[2] == 1 && !allEqual {
			t.Fatalf("DE[%d] PROP3=1 (polynomial) but weights vary", ei)
		}
		off += nCtrl

		ctrlPts := make([]math3d.Vec3, nCtrl)
		for i := range nCtrl {
			ctrlPts[i] = math3d.Vec3{
				X: parseFloat(toks[off+3*i], "X"),
				Y: parseFloat(toks[off+3*i+1], "Y"),
				Z: parseFloat(toks[off+3*i+2], "Z"),
			}
		}
		off += 3 * nCtrl

		var bounds [4]float64
		for i := range 4 {
			bounds[i] = parseFloat(toks[off+i], "bound")
		}
		if bounds[0] < knotsU[m1]-1e-9 || bounds[1] > knotsU[k1+1]+1e-9 || bounds[1] <= bounds[0] {
			t.Fatalf("DE[%d] invalid U bounds [%v,%v] for knot domain [%v,%v]", ei, bounds[0], bounds[1], knotsU[m1], knotsU[k1+1])
		}
		if bounds[2] < knotsV[m2]-1e-9 || bounds[3] > knotsV[k2+1]+1e-9 || bounds[3] <= bounds[2] {
			t.Fatalf("DE[%d] invalid V bounds [%v,%v] for knot domain [%v,%v]", ei, bounds[2], bounds[3], knotsV[m2], knotsV[k2+1])
		}

		results = append(results, parsedIGES128{
			K1: k1, K2: k2, M1: m1, M2: m2,
			Prop:    props,
			KnotsU:  knotsU,
			KnotsV:  knotsV,
			Weights: weights,
			CtrlPts: ctrlPts,
			Bounds:  bounds,
		})
	}
	return results
}

func TestExportIGES_MultiSurfaceLoftValidator(t *testing.T) {
	t.Parallel()

	// Build a 4x5 bicubic polynomial loft surface (K1=3, K2=4, M1=3, M2=3).
	loftPts := make([][]math3d.Vec3, 4)
	for i := range 4 {
		loftPts[i] = make([]math3d.Vec3, 5)
		for j := range 5 {
			loftPts[i][j] = math3d.Vec3{
				X: float64(i) * 150.0,
				Y: float64(j) * 80.0,
				Z: 25.0 * math.Sin(float64(j)*math.Pi/4.0),
			}
		}
	}

	// Build a 3x4 rational (weighted) NURBS surface (K1=2, K2=3, M1=2, M2=3).
	ratPts := make([][]math3d.Vec3, 3)
	ratW := make([][]float64, 3)
	for i := range 3 {
		ratPts[i] = make([]math3d.Vec3, 4)
		ratW[i] = make([]float64, 4)
		for j := range 4 {
			ratPts[i][j] = math3d.Vec3{
				X: 1000.0 + float64(i)*100.0,
				Y: float64(j) * 50.0,
				Z: float64(i+j) * 10.0,
			}
			w := 1.0
			if i == 1 && (j == 1 || j == 2) {
				w = 0.707107
			}
			ratW[i][j] = w
		}
	}

	legacyNet := [2][4]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 100, Y: 0, Z: 20}, {X: 250, Y: 0, Z: 10}, {X: 400, Y: 0, Z: 0}},
		{{X: 50, Y: 500, Z: 0}, {X: 150, Y: 500, Z: 15}, {X: 260, Y: 500, Z: 8}, {X: 380, Y: 500, Z: 0}},
	}

	assy := Assembly{
		ID: "MULTI_LOFT",
		Parts: []AssemblyPart{
			{
				ID:         "WING_LEGACY",
				HasNURBS:   true,
				ControlNet: legacyNet,
			},
			{
				ID: "FUSE_LOFT",
				NURBSSurfaces: []NURBSSurface{
					{
						Label:         "LOFT_A",
						DegreeU:       3,
						DegreeV:       3,
						ControlPoints: loftPts,
					},
					{
						Label:         "LOFT_B",
						DegreeU:       2,
						DegreeV:       3,
						Weights:       ratW,
						ControlPoints: ratPts,
					},
				},
			},
		},
	}

	igs, err := ExportIGES(assy)
	if err != nil {
		t.Fatalf("ExportIGES failed: %v", err)
	}
	surfs := validateIGESEntity128File(t, igs)
	if len(surfs) != 3 {
		t.Fatalf("expected 3 Entity 128 surfaces, got %d", len(surfs))
	}

	// Surface 0: legacy 2x4 ControlNet -> K1=1, K2=3, M1=1, M2=3, 8 control points.
	s0 := surfs[0]
	if s0.K1 != 1 || s0.K2 != 3 || s0.M1 != 1 || s0.M2 != 3 || s0.Prop[2] != 1 {
		t.Fatalf("surface 0 header mismatch: %+v", s0)
	}
	// Verify IGES 5.3 control-point ordering: i (0..K1) fastest, j (0..K2) slowest.
	for j := range 4 {
		for i := range 2 {
			got := s0.CtrlPts[j*2+i]
			want := legacyNet[i][j]
			if got.Sub(want).Norm() > 1e-5 {
				t.Errorf("surface 0 ctrl[%d][%d] = %+v, want %+v", i, j, got, want)
			}
		}
	}

	// Surface 1: 4x5 bicubic loft -> K1=3, K2=4, M1=3, M2=3, 20 control points, 8 U knots, 9 V knots.
	s1 := surfs[1]
	if s1.K1 != 3 || s1.K2 != 4 || s1.M1 != 3 || s1.M2 != 3 || len(s1.KnotsU) != 8 || len(s1.KnotsV) != 9 || len(s1.CtrlPts) != 20 {
		t.Fatalf("surface 1 structure mismatch: K=(%d,%d) M=(%d,%d) knots=(%d,%d) ctrl=%d",
			s1.K1, s1.K2, s1.M1, s1.M2, len(s1.KnotsU), len(s1.KnotsV), len(s1.CtrlPts))
	}

	// Surface 2: 3x4 rational loft -> PROP3=0 (rational), 12 weights, 12 control points.
	s2 := surfs[2]
	if s2.K1 != 2 || s2.K2 != 3 || s2.M1 != 2 || s2.M2 != 3 || s2.Prop[2] != 0 || len(s2.Weights) != 12 {
		t.Fatalf("surface 2 rational mismatch: K=(%d,%d) M=(%d,%d) prop3=%d weights=%d",
			s2.K1, s2.K2, s2.M1, s2.M2, s2.Prop[2], len(s2.Weights))
	}

	// Determinism check.
	igs2, err := ExportIGES(assy)
	if err != nil || !bytes.Equal(igs, igs2) {
		t.Fatalf("ExportIGES is not deterministic")
	}
}

func TestExportIGES_InvalidNURBSSurfaceErrors(t *testing.T) {
	t.Parallel()

	goodPts := [][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 0}},
		{{X: 0, Y: 10, Z: 0}, {X: 10, Y: 10, Z: 0}},
	}
	cases := []struct {
		name string
		surf NURBSSurface
	}{
		{
			name: "bad_knot_count",
			surf: NURBSSurface{DegreeU: 1, DegreeV: 1, KnotsU: []float64{0, 1}, ControlPoints: goodPts},
		},
		{
			name: "non_positive_weight",
			surf: NURBSSurface{DegreeU: 1, DegreeV: 1, Weights: [][]float64{{1, 0}, {1, 1}}, ControlPoints: goodPts},
		},
		{
			name: "ragged_control_net",
			surf: NURBSSurface{DegreeU: 1, DegreeV: 1, ControlPoints: [][]math3d.Vec3{{{}}, {{}, {}}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExportIGES(Assembly{
				ID:    "ERR_TEST",
				Parts: []AssemblyPart{{ID: "P1", NURBSSurfaces: []NURBSSurface{tc.surf}}},
			})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
