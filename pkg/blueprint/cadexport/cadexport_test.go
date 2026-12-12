package cadexport

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"regexp"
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
	if err != nil || !strings.Contains(string(igs), "128,1,1,1,1") {
		t.Fatalf("ExportIGES failed: err=%v", err)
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
