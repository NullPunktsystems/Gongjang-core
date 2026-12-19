package cadexport

import (
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func makeCylinderAnnularStations(rOut, rIn, length float64, stations, segs int, reverseRing bool) []AnnularStation {
	out := make([]AnnularStation, stations)
	for s := 0; s < stations; s++ {
		x := length * float64(s) / float64(stations-1)
		outer := make([]math3d.Vec3, segs)
		inner := make([]math3d.Vec3, segs)
		for j := 0; j < segs; j++ {
			angle := 2.0 * math.Pi * float64(j) / float64(segs)
			if reverseRing {
				angle = -angle
			}
			cy, cz := math.Cos(angle), math.Sin(angle)
			outer[j] = math3d.Vec3{X: x, Y: rOut * cy, Z: rOut * cz}
			inner[j] = math3d.Vec3{X: x, Y: rIn * cy, Z: rIn * cz}
		}
		out[s] = AnnularStation{Outer: outer, Inner: inner}
	}
	return out
}

func assertWatertight2Manifold(t *testing.T, tris []Triangle) float64 {
	t.Helper()
	if len(tris) < 4 {
		t.Fatalf("expected >= 4 triangles, got %d", len(tris))
	}
	vertIndex := make(map[quantVertexKey]int, len(tris))
	verts := make([]math3d.Vec3, 0, len(tris))
	addV := func(p math3d.Vec3) int {
		k := makeQuantVertexKey(p)
		if idx, ok := vertIndex[k]; ok {
			return idx
		}
		idx := len(verts)
		verts = append(verts, p)
		vertIndex[k] = idx
		return idx
	}

	edges := make(map[undirectedEdgeKey]edgeHalfCounts, len(tris)*3/2)
	var vol6 float64
	for i, tri := range tris {
		if !tri.A.IsFinite() || !tri.B.IsFinite() || !tri.C.IsFinite() || !tri.N.IsFinite() {
			t.Fatalf("triangle %d has non-finite vertex or normal", i)
		}
		area := 0.5 * tri.B.Sub(tri.A).Cross(tri.C.Sub(tri.A)).Norm()
		if area < stepMinTriAreaMM2 {
			t.Fatalf("triangle %d is degenerate (area=%.3e)", i, area)
		}
		ia, ib, ic := addV(tri.A), addV(tri.B), addV(tri.C)
		if ia == ib || ib == ic || ic == ia {
			t.Fatalf("triangle %d collapsed under vertex welding", i)
		}
		vol6 += verts[ia].Dot(verts[ib].Cross(verts[ic]))
		for _, pair := range [3][2]int{{ia, ib}, {ib, ic}, {ic, ia}} {
			u, v := pair[0], pair[1]
			k := makeUndirectedEdgeKey(u, v)
			c := edges[k]
			if u < v {
				c.fwd++
			} else {
				c.rev++
			}
			edges[k] = c
		}
	}
	for k, c := range edges {
		if c.fwd != 1 || c.rev != 1 {
			t.Fatalf("non-manifold or boundary edge %v: fwd=%d rev=%d (want 1, 1)", k, c.fwd, c.rev)
		}
	}
	vol := vol6 / 6.0
	if vol <= 0 {
		t.Fatalf("expected strictly positive enclosed volume, got %.6f", vol)
	}
	return vol
}

func TestSTEPExportMode_SolidBRepDFMVsNURBSPatches(t *testing.T) {
	t.Parallel()

	nurbsNet := [2][4]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 100, Y: 0, Z: 20}, {X: 250, Y: 0, Z: 10}, {X: 400, Y: 0, Z: 0}},
		{{X: 50, Y: 500, Z: 0}, {X: 150, Y: 500, Z: 15}, {X: 260, Y: 500, Z: 8}, {X: 380, Y: 500, Z: 0}},
	}
	generalSurf := NURBSSurface{
		Label:   "GENERAL_PATCH",
		DegreeU: 2,
		DegreeV: 3,
		ControlPoints: [][]math3d.Vec3{
			{{X: 0, Y: 0, Z: 0}, {X: 100, Y: 0, Z: 15}, {X: 200, Y: 0, Z: 12}, {X: 300, Y: 0, Z: 0}},
			{{X: 10, Y: 200, Z: 5}, {X: 110, Y: 200, Z: 22}, {X: 210, Y: 200, Z: 18}, {X: 310, Y: 200, Z: 5}},
			{{X: 20, Y: 400, Z: 0}, {X: 120, Y: 400, Z: 10}, {X: 220, Y: 400, Z: 8}, {X: 320, Y: 400, Z: 0}},
		},
	}

	assy := Assembly{
		ID:   "DUAL_MODE",
		Name: "Dual Representation Assembly",
		Parts: []AssemblyPart{
			{
				ID:            "DUAL_PANEL",
				Name:          "Dual Panel",
				Triangles:     makeBoxTriangles(80, 40, 15, false),
				HasNURBS:      true,
				ControlNet:    nurbsNet,
				NURBSSurfaces: []NURBSSurface{generalSurf},
			},
		},
	}

	// Default zero-value mode must be SolidBRepDFM and emit closed MANIFOLD_SOLID_BREP.
	if SolidBRepDFM != 0 || SolidBRepDFM.String() != "SolidBRepDFM" || NURBSPatches.String() != "NURBSPatches" {
		t.Fatalf("unexpected STEPExportMode constants/strings")
	}
	solidOut, err := ExportSTEPAP242(assy, STEPPMIOptions{})
	if err != nil {
		t.Fatalf("SolidBRepDFM export failed: %v", err)
	}
	solidStr := string(solidOut)
	if !strings.Contains(solidStr, "MANIFOLD_SOLID_BREP('DUAL_PANEL_BREP'") {
		t.Fatalf("SolidBRepDFM must emit MANIFOLD_SOLID_BREP even when NURBS patches are present")
	}
	if !strings.Contains(solidStr, "ADVANCED_BREP_SHAPE_REPRESENTATION('DUAL_MODE_STEP'") {
		t.Fatalf("SolidBRepDFM must emit ADVANCED_BREP_SHAPE_REPRESENTATION")
	}
	if strings.Contains(solidStr, "B_SPLINE_SURFACE_WITH_KNOTS") {
		t.Fatalf("SolidBRepDFM must not emit B_SPLINE_SURFACE_WITH_KNOTS when closed triangles exist")
	}
	assertSTEPNoEdgeCurvePointsToSurface(t, solidOut)

	// NURBSPatches mode must emit B_SPLINE_SURFACE_WITH_KNOTS.
	nurbsOut, err := ExportSTEPAP242(assy, STEPPMIOptions{Mode: NURBSPatches})
	if err != nil {
		t.Fatalf("NURBSPatches export failed: %v", err)
	}
	nurbsStr := string(nurbsOut)
	if !strings.Contains(nurbsStr, "B_SPLINE_SURFACE_WITH_KNOTS('DUAL_PANEL_SURF',2,3,") {
		t.Fatalf("NURBSPatches mode must emit general degree-(2,3) B_SPLINE_SURFACE_WITH_KNOTS")
	}
	if !strings.Contains(nurbsStr, "MANIFOLD_SURFACE_SHAPE_REPRESENTATION('DUAL_MODE_STEP'") {
		t.Fatalf("NURBSPatches mode must emit MANIFOLD_SURFACE_SHAPE_REPRESENTATION")
	}
	if strings.Contains(nurbsStr, "MANIFOLD_SOLID_BREP") {
		t.Fatalf("NURBSPatches mode must prefer NURBS patches over triangle B-Rep when patches exist")
	}
	assertSTEPNoEdgeCurvePointsToSurface(t, nurbsOut)
}

func TestSTEPAP242_PerPartColorsAndMaterials(t *testing.T) {
	t.Parallel()

	assy := Assembly{
		ID:   "COLOR_ASSY",
		Name: "Colored Assembly",
		Parts: []AssemblyPart{
			{
				ID:        "HOUSING",
				Name:      "Machined Housing",
				Triangles: makeBoxTriangles(50, 30, 20, false),
				HasColor:  true,
				ColorRGB:  [3]float64{-0.2, 0.45, 1.75}, // tests clamping to [0, 1]
				Material:  "AL 7075-T651",
			},
			{
				ID:           "SHROUD",
				Name:         "Shroud",
				Triangles:    makeBoxTriangles(20, 20, 10, false),
				HasColor:     true,
				ColorRGB:     [3]float64{math.NaN(), 0.25, 0.8},
				MaterialSpec: "TI-6AL-4V",
			},
		},
	}

	stp, err := ExportSTEPAP242(assy, STEPPMIOptions{Mode: SolidBRepDFM})
	if err != nil {
		t.Fatalf("ExportSTEPAP242 failed: %v", err)
	}
	s := string(stp)

	for _, want := range []string{
		"COLOUR_RGB('',0.000000,0.450000,1.000000);",
		"COLOUR_RGB('',0.000000,0.250000,0.800000);",
		"FILL_AREA_STYLE_COLOUR(",
		"FILL_AREA_STYLE(",
		"SURFACE_STYLE_FILL_AREA(",
		"SURFACE_SIDE_STYLE(",
		"SURFACE_STYLE_USAGE(.BOTH.,",
		"PRESENTATION_STYLE_ASSIGNMENT(",
		"STYLED_ITEM(",
		"MECHANICAL_DESIGN_GEOMETRIC_PRESENTATION_REPRESENTATION(",
		"MATERIAL_DESIGNATION('AL 7075-T651'",
		"PROPERTY_DEFINITION('material','AL 7075-T651'",
		"MATERIAL_DESIGNATION('TI-6AL-4V'",
		"PROPERTY_DEFINITION('material','TI-6AL-4V'",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("expected STEP output to contain %q", want)
		}
	}
	if got := strings.Count(s, "=STYLED_ITEM("); got != 2 {
		t.Fatalf("expected 2 STYLED_ITEM entities, got %d", got)
	}
	assertSTEPNoEdgeCurvePointsToSurface(t, stp)
}

func TestLoftAnnularDuct_WatertightTopologyAndSTEP(t *testing.T) {
	t.Parallel()

	const (
		rOut   = 50.0
		rIn    = 40.0
		length = 120.0
		segs   = 32
		numSt  = 5
	)

	// Analytical volume of N-gon annular prism: 0.5 * N * sin(2*pi/N) * (rOut^2 - rIn^2) * L.
	wantVol := 0.5 * float64(segs) * math.Sin(2.0*math.Pi/float64(segs)) * (rOut*rOut - rIn*rIn) * length

	for _, reverse := range []bool{false, true} {
		stations := makeCylinderAnnularStations(rOut, rIn, length, numSt, segs, reverse)
		part, err := LoftAnnularDuctPart("DUCT_01", "Annular Duct", stations)
		if err != nil {
			t.Fatalf("LoftAnnularDuctPart(reverse=%v) failed: %v", reverse, err)
		}
		if len(part.Triangles) != 4*numSt*segs {
			t.Fatalf("expected %d triangles, got %d", 4*numSt*segs, len(part.Triangles))
		}
		vol := assertWatertight2Manifold(t, part.Triangles)
		relErr := math.Abs(vol-wantVol) / wantVol
		if relErr > 1e-6 {
			t.Fatalf("reverse=%v volume = %.4f, want %.4f (relErr=%.3e)", reverse, vol, wantVol, relErr)
		}

		part.HasColor = true
		part.ColorRGB = [3]float64{0.62, 0.65, 0.70}
		part.Material = "INCONEL 718"
		stp, err := ExportSTEPAP242(Assembly{
			ID:    "DUCT_ASSY",
			Name:  "Annular Duct Assembly",
			Parts: []AssemblyPart{part},
		}, STEPPMIOptions{Mode: SolidBRepDFM})
		if err != nil {
			t.Fatalf("ExportSTEPAP242 annular duct failed: %v", err)
		}
		s := string(stp)
		if !strings.Contains(s, "CLOSED_SHELL('DUCT_01_SHELL'") || !strings.Contains(s, "MANIFOLD_SOLID_BREP('DUCT_01_BREP'") {
			t.Fatalf("annular duct must export as CLOSED_SHELL + MANIFOLD_SOLID_BREP")
		}
		if strings.Contains(s, "OPEN_SHELL") {
			t.Fatalf("annular duct must not emit OPEN_SHELL")
		}
		assertSTEPNoEdgeCurvePointsToSurface(t, stp)
	}
}

func TestLoftAnnularDuct_ValidationErrors(t *testing.T) {
	t.Parallel()

	valid := makeCylinderAnnularStations(20, 10, 50, 2, 8, false)

	// Too few stations.
	if _, err := LoftAnnularDuctTriangles(valid[:1]); err == nil {
		t.Fatalf("expected error for <2 stations")
	}
	// Too few vertices per ring.
	if _, err := LoftAnnularDuctTriangles(makeCylinderAnnularStations(20, 10, 50, 2, 2, false)); err == nil {
		t.Fatalf("expected error for <3 ring vertices")
	}
	// Mismatched inner/outer lengths.
	badLen := makeCylinderAnnularStations(20, 10, 50, 2, 8, false)
	badLen[1].Inner = badLen[1].Inner[:7]
	if _, err := LoftAnnularDuctTriangles(badLen); err == nil {
		t.Fatalf("expected error for mismatched inner/outer counts")
	}
	// Outer == Inner (zero thickness).
	zeroWall := makeCylinderAnnularStations(20, 20, 50, 2, 8, false)
	if _, err := LoftAnnularDuctTriangles(zeroWall); err == nil {
		t.Fatalf("expected error for outer == inner")
	}
	// Non-finite coordinate.
	nanSt := makeCylinderAnnularStations(20, 10, 50, 2, 8, false)
	nanSt[0].Outer[2].Z = math.NaN()
	if _, err := LoftAnnularDuctTriangles(nanSt); err == nil {
		t.Fatalf("expected error for NaN vertex")
	}
}

func TestSTEPAP242_GeneralNURBSNonSymmetricKnotsForwardEdges(t *testing.T) {
	t.Parallel()

	// 4x5 degree-(2,2) surface with intentionally non-symmetric knot vectors:
	// KnotsU = [0,0,0,0.2,1,1,1] (7 = 4+2+1), KnotsV = [0,0,0,0.25,0.85,1,1,1] (8 = 5+2+1).
	ctrl := make([][]math3d.Vec3, 4)
	for u := 0; u < 4; u++ {
		ctrl[u] = make([]math3d.Vec3, 5)
		for v := 0; v < 5; v++ {
			ctrl[u][v] = math3d.Vec3{
				X: float64(u) * 100.0,
				Y: float64(v) * 60.0,
				Z: 10.0 * math.Sin(float64(u+v)),
			}
		}
	}
	assy := Assembly{
		ID:   "NONSYM_NURBS",
		Name: "Non-Symmetric Knots",
		Parts: []AssemblyPart{
			{
				ID:   "PATCH_NS",
				Name: "Non-Symmetric Patch",
				NURBSSurfaces: []NURBSSurface{
					{
						Label:         "NS",
						DegreeU:       2,
						DegreeV:       2,
						KnotsU:        []float64{0, 0, 0, 0.2, 1, 1, 1},
						KnotsV:        []float64{0, 0, 0, 0.25, 0.85, 1, 1, 1},
						ControlPoints: ctrl,
					},
				},
			},
		},
	}

	stp, err := ExportSTEPAP242(assy, STEPPMIOptions{Mode: NURBSPatches})
	if err != nil {
		t.Fatalf("ExportSTEPAP242 failed: %v", err)
	}
	s := string(stp)
	if !strings.Contains(s, "(3,1,3),(3,1,1,3),(0.0000000000,0.2000000000,1.0000000000),(0.0000000000,0.2500000000,0.8500000000,1.0000000000)") {
		t.Fatalf("expected non-symmetric knot multiplicities and values in B_SPLINE_SURFACE_WITH_KNOTS")
	}
	if got := strings.Count(s, ",.F.);\n"); got < 2 {
		t.Fatalf("expected >= 2 reverse-oriented boundary ORIENTED_EDGE (.F.) entries, got %d", got)
	}
	if got := strings.Count(s, "=B_SPLINE_CURVE_WITH_KNOTS("); got != 4 {
		t.Fatalf("expected 4 boundary B_SPLINE_CURVE_WITH_KNOTS, got %d", got)
	}
	assertSTEPNoEdgeCurvePointsToSurface(t, stp)
}
