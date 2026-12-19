package clash

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/cad/stepimport"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func makeBoxMesh(x0, y0, z0, x1, y1, z1 float32) *scene.MeshBuffer {
	pos := []float32{
		x0, y0, z0, x1, y0, z0, x1, y1, z0, x0, y1, z0,
		x0, y0, z1, x1, y0, z1, x1, y1, z1, x0, y1, z1,
	}
	idx := []uint32{
		0, 3, 2, 0, 2, 1, // bottom
		4, 5, 6, 4, 6, 7, // top
		0, 1, 5, 0, 5, 4, // front
		2, 3, 7, 2, 7, 6, // back
		0, 4, 7, 0, 7, 3, // left
		1, 2, 6, 1, 6, 5, // right
	}
	mb := &scene.MeshBuffer{Positions: pos, Indices: idx}
	mb.ComputeBBox()
	return mb
}

func TestCheckAssemblyClash_IntersectionClearanceAndClean(t *testing.T) {
	t.Parallel()

	items := []AssemblyItem{
		{ID: "A_BASE", Meshes: []*scene.MeshBuffer{makeBoxMesh(0, 0, 0, 0.10, 0.10, 0.05)}},
		// Intersects A_BASE
		{ID: "B_INTERSECT", Meshes: []*scene.MeshBuffer{makeBoxMesh(0.08, 0.02, 0.01, 0.18, 0.08, 0.06)}},
		// 2 mm gap from A_BASE (< 5 mm minClearanceMM)
		{ID: "C_TIGHT", Meshes: []*scene.MeshBuffer{makeBoxMesh(0, 0, 0.052, 0.05, 0.05, 0.09)}},
		// 50 mm away: completely clean
		{ID: "D_FAR", Meshes: []*scene.MeshBuffer{makeBoxMesh(0.50, 0, 0, 0.60, 0.10, 0.05)}},
	}

	rep, err := CheckAssemblyClash(items, 5.0)
	if err != nil {
		t.Fatalf("CheckAssemblyClash: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected clash report to fail")
	}
	if rep.IntersectionCount != 1 || rep.ClearanceCount != 1 || len(rep.Findings) != 2 {
		t.Fatalf("expected 1 intersection + 1 clearance, got %+v", rep)
	}
	// Deterministic sorting: INTERSECTION first, then CLEARANCE.
	if rep.Findings[0].Severity != SeverityIntersection || rep.Findings[0].ItemA != "A_BASE" || rep.Findings[0].ItemB != "B_INTERSECT" {
		t.Fatalf("unexpected first finding: %+v", rep.Findings[0])
	}
	if rep.Findings[1].Severity != SeverityClearance || rep.Findings[1].ItemA != "A_BASE" || rep.Findings[1].ItemB != "C_TIGHT" {
		t.Fatalf("unexpected second finding: %+v", rep.Findings[1])
	}
	if math.Abs(rep.Findings[1].GapM-0.002) > 1e-4 {
		t.Fatalf("expected ~0.002m gap, got %g", rep.Findings[1].GapM)
	}
}

func TestCheckAssemblyClash_NonConvexLShapeNoFalsePositive(t *testing.T) {
	t.Parallel()

	// L-shaped assembly composed of 2 arms: [0..0.10, 0..0.02] and [0..0.02, 0..0.10].
	// Its overall AABB is [0..0.10, 0..0.10], which overlaps the pocket box [0.04..0.09, 0.04..0.09],
	// yet the actual triangles are 20 mm apart!
	lShape := AssemblyItem{
		ID: "L_BRACKET",
		Meshes: []*scene.MeshBuffer{
			makeBoxMesh(0, 0, 0, 0.10, 0.02, 0.02),
			makeBoxMesh(0, 0, 0, 0.02, 0.10, 0.02),
		},
	}
	pocketPart := AssemblyItem{
		ID:     "POCKET_MODULE",
		Meshes: []*scene.MeshBuffer{makeBoxMesh(0.04, 0.04, 0, 0.09, 0.09, 0.02)},
	}

	rep, err := CheckAssemblyClash([]AssemblyItem{lShape, pocketPart}, 5.0)
	if err != nil {
		t.Fatalf("CheckAssemblyClash: %v", err)
	}
	if rep.BroadPhaseHits != 1 {
		t.Fatalf("expected broad-phase AABB overlap hit, got %d", rep.BroadPhaseHits)
	}
	if !rep.Passed || len(rep.Findings) != 0 {
		t.Fatalf("expected narrow-phase to clear non-convex L-shape pocket, got %+v", rep.Findings)
	}
}

func TestFromImportedModel_StepImportIntegration(t *testing.T) {
	t.Parallel()

	buildBox := func(base int, name string, x0, y0, z0, x1, y1, z1 float64) string {
		var sb strings.Builder
		pts := [8][3]float64{
			{x0, y0, z0}, {x1, y0, z0}, {x1, y1, z0}, {x0, y1, z0},
			{x0, y0, z1}, {x1, y0, z1}, {x1, y1, z1}, {x0, y1, z1},
		}
		for i, p := range pts {
			fmt.Fprintf(&sb, "#%d=CARTESIAN_POINT('',(%.2f,%.2f,%.2f));\n", base+i, p[0], p[1], p[2])
		}
		faces := [6][4]int{{0, 3, 2, 1}, {4, 5, 6, 7}, {0, 1, 5, 4}, {2, 3, 7, 6}, {0, 4, 7, 3}, {1, 2, 6, 5}}
		fids := make([]string, 6)
		for f, q := range faces {
			pl := base + 10 + f*3
			fmt.Fprintf(&sb, "#%d=POLY_LOOP('',(#%d,#%d,#%d,#%d));\n#%d=FACE_OUTER_BOUND('',#%d,.T.);\n#%d=ADVANCED_FACE('',(#%d),#999,.T.);\n",
				pl, base+q[0], base+q[1], base+q[2], base+q[3], pl+1, pl, pl+2, pl+1)
			fids[f] = fmt.Sprintf("#%d", pl+2)
		}
		fmt.Fprintf(&sb, "#%d=CLOSED_SHELL('',(%s));\n#%d=MANIFOLD_SOLID_BREP('%s',#%d);\n", base+30, strings.Join(fids, ","), base+31, name, base+30)
		return sb.String()
	}

	stepA := "ISO-10303-21;\nHEADER;\nENDSEC;\nDATA;\n#1=(LENGTH_UNIT()NAMED_UNIT(*)SI_UNIT(.MILLI.,.METRE.));\n" +
		buildBox(100, "PART_A", 0, 0, 0, 20, 20, 10) + "ENDSEC;\nEND-ISO-10303-21;\n"
	stepB := "ISO-10303-21;\nHEADER;\nENDSEC;\nDATA;\n#1=(LENGTH_UNIT()NAMED_UNIT(*)SI_UNIT(.MILLI.,.METRE.));\n" +
		buildBox(100, "PART_B", 15, 0, 0, 35, 20, 10) + "ENDSEC;\nEND-ISO-10303-21;\n"

	mA, err := stepimport.ParseSTEP([]byte(stepA))
	if err != nil {
		t.Fatalf("ParseSTEP A: %v", err)
	}
	mB, err := stepimport.ParseSTEP([]byte(stepB))
	if err != nil {
		t.Fatalf("ParseSTEP B: %v", err)
	}

	itemA := FromImportedModel("PART_A", "Part A", mA)
	itemB := FromImportedModel("PART_B", "Part B", mB)

	rep, err := CheckAssemblyClash([]AssemblyItem{itemA, itemB}, 1.0)
	if err != nil {
		t.Fatalf("CheckAssemblyClash: %v", err)
	}
	if rep.Passed || rep.IntersectionCount != 1 {
		t.Fatalf("expected 1 intersection between overlapping STEP boxes, got %+v", rep)
	}
}

func TestCheckAssemblyClash_InvalidInputsRejected(t *testing.T) {
	t.Parallel()

	if _, err := CheckAssemblyClash(nil, -1.0); err == nil {
		t.Fatalf("expected negative minClearanceMM error")
	}
	if _, err := CheckAssemblyClash(nil, math.NaN()); err == nil {
		t.Fatalf("expected NaN minClearanceMM error")
	}
	badItem := AssemblyItem{ID: "NAN_BOX", BoundsMin: [3]float64{math.NaN(), 0, 0}, BoundsMax: [3]float64{1, 1, 1}}
	if _, err := CheckAssemblyClash([]AssemblyItem{badItem}, 1.0); err == nil {
		t.Fatalf("expected NaN bounds error")
	}
	invItem := AssemblyItem{ID: "INV_BOX", BoundsMin: [3]float64{2, 0, 0}, BoundsMax: [3]float64{1, 1, 1}}
	if _, err := CheckAssemblyClash([]AssemblyItem{invItem}, 1.0); err == nil {
		t.Fatalf("expected inverted bounds error")
	}
}

func TestCheckAssemblyClash_DegenerateSliverTrianglesNoNaN(t *testing.T) {
	t.Parallel()

	// Collapsed-edge (a == b) and collinear triangles previously caused 0/0 = NaN in pointTriDist.
	d, cp := pointTriDist([3]float64{0.5, 1.0, 0.0}, [3]float64{0, 0, 0}, [3]float64{0, 0, 0}, [3]float64{1, 0, 0})
	if math.IsNaN(d) || math.Abs(d-1.0) > 1e-12 || !finiteVec(cp) {
		t.Fatalf("collapsed-edge pointTriDist = (%v, %v), want (1.0, [0.5 0 0])", d, cp)
	}
	dCol, cpCol := pointTriDist([3]float64{1.2, 2.0, 0.0}, [3]float64{1, 0, 0}, [3]float64{0, 0, 0}, [3]float64{2, 0, 0})
	if math.IsNaN(dCol) || math.Abs(dCol-2.0) > 1e-12 || !finiteVec(cpCol) {
		t.Fatalf("collinear pointTriDist = (%v, %v), want (2.0, [1.2 0 0])", dCol, cpCol)
	}

	// Build an item containing a collapsed-pole triangle lying coplanar inside a plate face.
	degenMesh := &scene.MeshBuffer{
		Positions: []float32{
			0.02, 0.02, 0.05,
			0.02, 0.02, 0.05, // duplicate pole vertex a == b
			0.04, 0.02, 0.05,
		},
		Indices: []uint32{0, 1, 2},
	}
	degenMesh.ComputeBBox()

	plate := AssemblyItem{ID: "PLATE", Meshes: []*scene.MeshBuffer{makeBoxMesh(0, 0, 0, 0.10, 0.10, 0.05)}}
	degenTouch := AssemblyItem{ID: "DEGEN_POLE", Meshes: []*scene.MeshBuffer{degenMesh}}

	rep, err := CheckAssemblyClash([]AssemblyItem{plate, degenTouch}, 5.0)
	if err != nil {
		t.Fatalf("CheckAssemblyClash with degenerate triangle: %v", err)
	}
	if rep.Passed || rep.IntersectionCount != 1 {
		t.Fatalf("expected coplanar degenerate triangle to register intersection, got %+v", rep)
	}
	if _, err := json.Marshal(rep); err != nil {
		t.Fatalf("json.Marshal(ClashReport) failed (NaN leak): %v", err)
	}
}

func TestCoplanarStarOfDavidEdgeCrossingIntersection(t *testing.T) {
	// Two coplanar equilateral triangles in z=0 forming a Star of David:
	// no vertex of either triangle lies inside the other, only edges cross.
	meshA := &scene.MeshBuffer{
		Positions: []float32{
			0, 1, 0,
			-0.8660254, -0.5, 0,
			0.8660254, -0.5, 0,
		},
		Indices: []uint32{0, 1, 2},
	}
	meshA.ComputeBBox()
	meshB := &scene.MeshBuffer{
		Positions: []float32{
			0, -1, 0,
			0.8660254, 0.5, 0,
			-0.8660254, 0.5, 0,
		},
		Indices: []uint32{0, 1, 2},
	}
	meshB.ComputeBBox()

	rep, err := CheckAssemblyClash([]AssemblyItem{
		{ID: "STAR_A", Meshes: []*scene.MeshBuffer{meshA}},
		{ID: "STAR_B", Meshes: []*scene.MeshBuffer{meshB}},
	}, 5.0)
	if err != nil {
		t.Fatalf("CheckAssemblyClash: %v", err)
	}
	if rep.Passed || rep.IntersectionCount != 1 {
		t.Fatalf("expected coplanar edge-crossing Star of David to report INTERSECTION, got %+v", rep)
	}
}
