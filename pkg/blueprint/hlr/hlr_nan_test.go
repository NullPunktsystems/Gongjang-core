package hlr

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestBBoxOfSegmentsSkipsNonFinite(t *testing.T) {
	allBad := BBoxOfSegments([]ProjectedSegment{
		{A: math3d.Vec2{X: math.NaN(), Y: 1}, B: math3d.Vec2{X: math.Inf(1), Y: math.Inf(-1)}},
	})
	if allBad.MinX != 0 || allBad.MaxX != 0 || allBad.MinY != 0 || allBad.MaxY != 0 {
		t.Fatalf("expected zero BBox2D for all-non-finite input, got %+v", allBad)
	}

	mixed := BBoxOfSegments([]ProjectedSegment{
		{A: math3d.Vec2{X: math.NaN(), Y: 0}, B: math3d.Vec2{X: 2, Y: 3}},
		{A: math3d.Vec2{X: -1, Y: 4}, B: math3d.Vec2{X: 5, Y: math.Inf(1)}},
	})
	if mixed.MinX != -1 || mixed.MaxX != 2 || mixed.MinY != 3 || mixed.MaxY != 4 {
		t.Fatalf("unexpected mixed bbox: %+v", mixed)
	}
}

func TestHLROccGridMatchesBruteForceReference(t *testing.T) {
	// Build a multi-layer scene with 64 triangles and 40 edges spanning all 4 views.
	var tris []Tri3D
	for i := 0; i < 8; i++ {
		for j := 0; j < 4; j++ {
			x0, y0 := float64(i)*0.5-2.0, float64(j)*0.5-1.0
			z0 := 0.2 * math.Sin(float64(i+j))
			a := math3d.Vec3{X: x0, Y: y0, Z: z0}
			b := math3d.Vec3{X: x0 + 0.5, Y: y0, Z: z0 + 0.1}
			c := math3d.Vec3{X: x0 + 0.5, Y: y0 + 0.5, Z: z0}
			d := math3d.Vec3{X: x0, Y: y0 + 0.5, Z: z0 - 0.1}
			tris = append(tris, Tri3D{A: a, B: b, C: c}, Tri3D{A: a, B: c, C: d})
		}
	}
	var edges []Edge3D
	for k := 0; k < 40; k++ {
		z := -0.5 + float64(k)*0.03
		edges = append(edges, Edge3D{
			A:     math3d.Vec3{X: -2.2, Y: -1.1 + float64(k%10)*0.22, Z: z},
			B:     math3d.Vec3{X: 2.2, Y: 1.1 - float64(k%7)*0.3, Z: z + 0.15},
			Layer: standards.LayerCenterline,
		})
	}
	for _, vt := range []ViewType{ViewTop, ViewSide, ViewFront, ViewIso} {
		cam := StandardCamera(vt)
		grid := buildHLROccGrid(tris, cam)
		for _, e := range edges {
			for s := 0; s < 6; s++ {
				tMid := (float64(s) + 0.5) / 6.0
				mid := e.A.Lerp(e.B, tMid)
				q, depth := cam.Project(mid)
				got := grid.isOccluded(mid, q.X, q.Y, depth)
				want := isOccluded(mid, cam.N, tris)
				if got != want {
					t.Fatalf("view %s edge mid=%v: grid.isOccluded=%v != brute-force=%v", vt, mid, got, want)
				}
			}
		}
	}
}

func TestProjectMeshHLR_NaNOptionsFallback(t *testing.T) {
	tris := []Tri3D{
		{A: math3d.Vec3{X: 0, Y: 0, Z: 0}, B: math3d.Vec3{X: 1, Y: 0, Z: 0}, C: math3d.Vec3{X: 1, Y: 1, Z: 0}},
		{A: math3d.Vec3{X: 0, Y: 0, Z: 0}, B: math3d.Vec3{X: 1, Y: 1, Z: 0}, C: math3d.Vec3{X: 0, Y: 1, Z: 0}},
	}
	segs := ProjectMeshHLR(tris, StandardCamera(ViewTop), MeshHLROptions{
		CreaseDeg:       math.NaN(),
		StrongCreaseDeg: math.Inf(1),
		MinPaperMM:      math.NaN(),
		PaperScale:      math.NaN(),
		MinEdgeLenM:     math.NaN(),
	})
	if len(segs) == 0 {
		t.Fatalf("expected NaN MeshHLROptions to fall back to defaults and preserve projected segments, got 0")
	}
}
