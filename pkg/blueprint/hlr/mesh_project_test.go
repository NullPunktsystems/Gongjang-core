package hlr_test

import (
	"math"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/hlr"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func makeBoxTris(cx, cy, cz, lx, ly, lz float64) []hlr.Tri3D {
	hx, hy, hz := 0.5*lx, 0.5*ly, 0.5*lz
	v := [8]math3d.Vec3{
		{X: cx - hx, Y: cy - hy, Z: cz - hz}, // 0
		{X: cx + hx, Y: cy - hy, Z: cz - hz}, // 1
		{X: cx + hx, Y: cy + hy, Z: cz - hz}, // 2
		{X: cx - hx, Y: cy + hy, Z: cz - hz}, // 3
		{X: cx - hx, Y: cy - hy, Z: cz + hz}, // 4
		{X: cx + hx, Y: cy - hy, Z: cz + hz}, // 5
		{X: cx + hx, Y: cy + hy, Z: cz + hz}, // 6
		{X: cx - hx, Y: cy + hy, Z: cz + hz}, // 7
	}
	// Outward CCW winding
	quads := [6][4]int{
		{0, 3, 2, 1}, // -Z
		{4, 5, 6, 7}, // +Z
		{0, 1, 5, 4}, // -Y
		{3, 7, 6, 2}, // +Y
		{0, 4, 7, 3}, // -X
		{1, 2, 6, 5}, // +X
	}
	tris := make([]hlr.Tri3D, 0, 12)
	for _, q := range quads {
		tris = append(tris,
			hlr.Tri3D{A: v[q[0]], B: v[q[1]], C: v[q[2]]},
			hlr.Tri3D{A: v[q[0]], B: v[q[2]], C: v[q[3]]},
		)
	}
	return tris
}

func makeCylinderTris(x0, x1, r float64, segs int) []hlr.Tri3D {
	tris := make([]hlr.Tri3D, 0, segs*4)
	c0 := math3d.Vec3{X: x0, Y: 0, Z: 0}
	c1 := math3d.Vec3{X: x1, Y: 0, Z: 0}
	for i := 0; i < segs; i++ {
		a0 := float64(i) * 2 * math.Pi / float64(segs)
		a1 := float64(i+1) * 2 * math.Pi / float64(segs)
		p0 := math3d.Vec3{X: x0, Y: r * math.Cos(a0), Z: r * math.Sin(a0)}
		p1 := math3d.Vec3{X: x0, Y: r * math.Cos(a1), Z: r * math.Sin(a1)}
		q0 := math3d.Vec3{X: x1, Y: r * math.Cos(a0), Z: r * math.Sin(a0)}
		q1 := math3d.Vec3{X: x1, Y: r * math.Cos(a1), Z: r * math.Sin(a1)}
		// Barrel outward CCW
		tris = append(tris,
			hlr.Tri3D{A: p0, B: q0, C: q1},
			hlr.Tri3D{A: p0, B: q1, C: p1},
		)
		// End caps
		tris = append(tris,
			hlr.Tri3D{A: c0, B: p1, C: p0},
			hlr.Tri3D{A: c1, B: q0, C: q1},
		)
	}
	return tris
}

func TestExtractFeatureEdges_CubeAndSmoothCylinder(t *testing.T) {
	t.Parallel()

	cam := hlr.StandardCamera(hlr.ViewIso)
	box := makeBoxTris(0, 0, 0, 1, 1, 1)
	edges := hlr.ExtractFeatureEdges(box, cam, 24.0)
	// A cube has 12 sharp 90-degree edges and 6 coplanar face diagonals that must be skipped.
	if len(edges) != 12 {
		t.Fatalf("cube ExtractFeatureEdges = %d, want 12", len(edges))
	}
	for _, e := range edges {
		if e.Layer != standards.LayerOMLVisible {
			t.Errorf("expected 90-deg cube edge on LayerOMLVisible, got %s", e.Layer)
		}
	}

	// 36-segment cylinder has 10-degree dihedral between barrel facets (< 24 deg):
	// smooth interior barrel edges must be excluded, keeping only silhouettes + 90-deg end-cap rims.
	cyl := makeCylinderTris(-1, 1, 0.4, 36)
	cylEdges := hlr.ExtractFeatureEdges(cyl, hlr.StandardCamera(hlr.ViewSide), 24.0)
	// 36 front cap rim + 36 rear cap rim + 2 silhouette lines = 74 edges (far fewer than 36*5 = 180 total edges).
	if len(cylEdges) < 70 || len(cylEdges) > 80 {
		t.Fatalf("smooth 36-seg cylinder feature edges = %d, want ~74", len(cylEdges))
	}
}

func TestProjectMeshHLR_HiddenAndVisibleAndDeterministic(t *testing.T) {
	t.Parallel()

	box := makeBoxTris(0, 0, 0, 1.0, 0.8, 0.6)
	cam := hlr.StandardCamera(hlr.ViewIso)

	withHidden := hlr.ProjectMeshHLR(box, cam, hlr.MeshHLROptions{
		CreaseDeg:     24.0,
		IncludeHidden: true,
		PaperScale:    100.0,
	})
	visOnly := hlr.ProjectMeshHLR(box, cam, hlr.MeshHLROptions{
		CreaseDeg:     24.0,
		IncludeHidden: false,
		PaperScale:    100.0,
	})
	visOnly2 := hlr.ProjectMeshHLR(box, cam, hlr.MeshHLROptions{
		CreaseDeg:     24.0,
		IncludeHidden: false,
		PaperScale:    100.0,
	})

	if len(visOnly) != 9 {
		t.Fatalf("iso cube visible-only segments = %d, want 9", len(visOnly))
	}
	hiddenCount := 0
	for _, s := range withHidden {
		if s.Hidden {
			hiddenCount++
			if s.Layer != standards.LayerHidden {
				t.Errorf("hidden segment has layer %s, want LayerHidden", s.Layer)
			}
		}
	}
	if hiddenCount != 3 {
		t.Fatalf("iso cube hidden segments = %d, want 3", hiddenCount)
	}
	if len(visOnly) != len(visOnly2) {
		t.Fatalf("ProjectMeshHLR not deterministic: len %d vs %d", len(visOnly), len(visOnly2))
	}
	for i := range visOnly {
		if visOnly[i] != visOnly2[i] {
			t.Fatalf("ProjectMeshHLR mismatch at %d: %+v vs %+v", i, visOnly[i], visOnly2[i])
		}
	}
}

func TestSliceMeshPlaneX_BoxAndHollowTube(t *testing.T) {
	t.Parallel()

	box := makeBoxTris(0, 0, 0, 2.0, 1.0, 0.6)
	loops := hlr.SliceMeshPlaneX(box, 0.0)
	if len(loops) != 1 {
		t.Fatalf("box slice loops = %d, want 1", len(loops))
	}
	if len(loops[0]) < 4 {
		t.Fatalf("box slice loop vertices = %d, want >= 4", len(loops[0]))
	}
	minY, maxY := math.Inf(1), math.Inf(-1)
	minZ, maxZ := math.Inf(1), math.Inf(-1)
	for _, p := range loops[0] {
		minY = math.Min(minY, p.X)
		maxY = math.Max(maxY, p.X)
		minZ = math.Min(minZ, p.Y)
		maxZ = math.Max(maxZ, p.Y)
	}
	if math.Abs((maxY-minY)-1.0) > 1e-3 || math.Abs((maxZ-minZ)-0.6) > 1e-3 {
		t.Fatalf("box slice dims = (%.4f x %.4f), want (1.0 x 0.6)", maxY-minY, maxZ-minZ)
	}

	// Concentric outer + inner cylinders should produce 2 clean loops.
	tube := append(makeCylinderTris(-1, 1, 0.5, 32), makeCylinderTris(-1, 1, 0.3, 32)...)
	tubeLoops := hlr.SliceMeshPlaneX(tube, 0.0)
	if len(tubeLoops) != 2 {
		t.Fatalf("hollow tube slice loops = %d, want 2", len(tubeLoops))
	}
}

func TestProjectMeshHLR_SpatialGridPerformance(t *testing.T) {
	// Build ~4,800 triangles (multiple cylinders + boxes).
	var tris []hlr.Tri3D
	for i := 0; i < 20; i++ {
		x0 := float64(i) * 0.12
		tris = append(tris, makeCylinderTris(x0, x0+0.10, 0.35, 60)...)
	}
	start := time.Now()
	segs := hlr.ProjectMeshHLR(tris, hlr.StandardCamera(hlr.ViewSide), hlr.MeshHLROptions{
		CreaseDeg:     24.0,
		IncludeHidden: true,
		PaperScale:    100.0,
	})
	elapsed := time.Since(start)
	if len(segs) == 0 {
		t.Fatalf("expected projected segments on 4800-tri mesh")
	}
	// Under -race detector Go is ~5-8x slower, so allow a generous 500ms ceiling in CI;
	// non-race execution is typically < 15ms.
	if elapsed > 500*time.Millisecond {
		t.Errorf("ProjectMeshHLR took %v on %d tris (expected < 500ms even with -race)", elapsed, len(tris))
	}
	t.Logf("ProjectMeshHLR: %d tris -> %d segments in %v", len(tris), len(segs), elapsed)
}

func TestHLR_NaNAndInfGeometryFilteredSafely(t *testing.T) {
	t.Parallel()

	nan := math.NaN()
	inf := math.Inf(1)
	tris := append(makeBoxTris(0, 0, 0, 1.0, 1.0, 1.0),
		hlr.Tri3D{
			A: math3d.Vec3{X: -1, Y: nan, Z: 0},
			B: math3d.Vec3{X: 1, Y: 0, Z: 1},
			C: math3d.Vec3{X: 0, Y: 1, Z: 0},
		},
		hlr.Tri3D{
			A: math3d.Vec3{X: -1, Y: 0, Z: inf},
			B: math3d.Vec3{X: 1, Y: 0, Z: 1},
			C: math3d.Vec3{X: 0, Y: 1, Z: 0},
		},
	)
	segs := hlr.ProjectMeshHLR(tris, hlr.StandardCamera(hlr.ViewIso), hlr.MeshHLROptions{PaperScale: 100.0})
	for _, s := range segs {
		if math.IsNaN(s.A.X) || math.IsNaN(s.A.Y) || math.IsNaN(s.B.X) || math.IsNaN(s.B.Y) {
			t.Fatalf("ProjectMeshHLR emitted NaN segment: %+v", s)
		}
	}

	loops := hlr.SliceMeshPlaneX(tris, 0.0)
	if len(loops) == 0 {
		t.Fatal("expected valid box loop even with NaN/Inf triangles present")
	}
	for _, lp := range loops {
		for _, p := range lp {
			if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
				t.Fatalf("SliceMeshPlaneX emitted non-finite point: %+v", p)
			}
		}
	}

	sc := hlr.Scene3D{
		Edges: []hlr.Edge3D{{A: math3d.Vec3{X: nan}, B: math3d.Vec3{X: 1}}},
	}
	if out := hlr.ProjectWithHLR(sc, hlr.StandardCamera(hlr.ViewSide), 4); len(out) != 0 {
		t.Fatalf("expected NaN edge to be skipped in ProjectWithHLR, got %d segments", len(out))
	}
}

func TestProjectViewsParity(t *testing.T) {
	t.Parallel()

	tris := makeBoxTris(0, 0, 0, 2.0, 1.2, 0.8)
	tris = append(tris, makeBoxTris(1.2, 0.2, 0.1, 0.9, 0.5, 0.4)...)
	cams := []hlr.Camera{
		hlr.StandardCamera(hlr.ViewSide),
		hlr.StandardCamera(hlr.ViewTop),
		hlr.StandardCamera(hlr.ViewFront),
		hlr.StandardCamera(hlr.ViewIso),
	}
	opts := hlr.MeshHLROptions{IncludeHidden: true, SubSamples: 4}
	mp := hlr.NewMeshProjector(tris)

	gotViews := mp.ProjectViews(cams, opts)
	if len(gotViews) != len(cams) {
		t.Fatalf("ProjectViews returned %d views, want %d", len(gotViews), len(cams))
	}
	for i, cam := range cams {
		want := mp.Project(cam, opts)
		got := gotViews[i]
		if len(got) != len(want) {
			t.Fatalf("view %s: len=%d, want %d", cam.Type, len(got), len(want))
		}
		for j := range want {
			if got[j] != want[j] {
				t.Fatalf("view %s seg[%d]: got=%+v want=%+v", cam.Type, j, got[j], want[j])
			}
		}
	}
}
