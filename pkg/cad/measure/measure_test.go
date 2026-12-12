package measure

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func TestComputeDeltaAndNonFiniteRejection(t *testing.T) {
	t.Parallel()

	d, err := ComputeDelta([3]float64{1, 2, 3}, [3]float64{4, 6, 3})
	if err != nil {
		t.Fatalf("ComputeDelta: %v", err)
	}
	if math.Abs(d.DX-3) > 1e-9 || math.Abs(d.DY-4) > 1e-9 || math.Abs(d.DZ) > 1e-9 {
		t.Fatalf("unexpected components: %+v", d)
	}
	if math.Abs(d.Euclidean-5.0) > 1e-9 || math.Abs(d.PlanarXY-5.0) > 1e-9 {
		t.Fatalf("expected Euclidean=5, PlanarXY=5, got %+v", d)
	}

	if _, err := ComputeDelta([3]float64{math.NaN(), 0, 0}, [3]float64{1, 1, 1}); err == nil {
		t.Fatalf("expected error for NaN point A")
	}
	if _, err := ComputeDelta([3]float64{0, 0, 0}, [3]float64{0, math.Inf(1), 0}); err == nil {
		t.Fatalf("expected error for Inf point B")
	}
}

func TestPointToTriangleDistAndMeshNearestSnap(t *testing.T) {
	t.Parallel()

	a := [3]float64{0, 0, 0}
	b := [3]float64{2, 0, 0}
	c := [3]float64{0, 2, 0}

	// Interior projection directly above triangle face.
	dFace, cpFace := PointToTriangleDist([3]float64{0.5, 0.5, 3.0}, a, b, c)
	if math.Abs(dFace-3.0) > 1e-9 || math.Abs(cpFace[0]-0.5) > 1e-9 || math.Abs(cpFace[1]-0.5) > 1e-9 || math.Abs(cpFace[2]) > 1e-9 {
		t.Fatalf("interior face snap failed: d=%g cp=%v", dFace, cpFace)
	}

	// Vertex snap nearest to origin (0,0,0).
	mb := &scene.MeshBuffer{
		Positions:   []float32{0, 0, 0, 2, 0, 0, 0, 2, 0},
		Indices:     []uint32{0, 1, 2},
		ComponentID: []uint32{42},
	}
	hit, ok := PointToMeshNearest([3]float64{-1, -1, 0}, []*scene.MeshBuffer{mb})
	if !ok {
		t.Fatalf("expected snap hit")
	}
	if !hit.IsVertex || hit.ComponentID != 42 || math.Abs(hit.Distance-math.Sqrt2) > 1e-6 {
		t.Fatalf("unexpected vertex snap hit: %+v", hit)
	}

	// Surface snap (not a vertex).
	surfHit, ok := PointToMeshNearest([3]float64{0.5, 0.5, 1.5}, []*scene.MeshBuffer{mb})
	if !ok || surfHit.IsVertex || math.Abs(surfHit.Distance-1.5) > 1e-6 {
		t.Fatalf("unexpected surface snap hit: %+v", surfHit)
	}

	// Non-finite query or empty meshes returns false.
	if _, ok := PointToMeshNearest([3]float64{math.NaN(), 0, 0}, []*scene.MeshBuffer{mb}); ok {
		t.Fatalf("expected false for NaN query point")
	}
	if _, ok := PointToMeshNearest([3]float64{0, 0, 0}, nil); ok {
		t.Fatalf("expected false for empty meshes")
	}
}

func TestFormatLength(t *testing.T) {
	t.Parallel()

	cases := []struct {
		meters float64
		unit   UnitSystem
		want   string
	}{
		{2.5, UnitSI, "2.500 m"},
		{0.0254, UnitSI, "25.40 mm"},
		{0.0, UnitSI, "0.000 m"},
		{1.25, UnitMetricMM, "1250.00 mm"},
		{0.3048 * 3.0, UnitAviation, "3.000 ft"},
		{0.0254 * 6.0, UnitAviation, "6.00 in"},
		{math.NaN(), UnitSI, "—"},
		{math.Inf(-1), UnitMetricMM, "—"},
	}
	for _, tc := range cases {
		if got := FormatLength(tc.meters, tc.unit); got != tc.want {
			t.Errorf("FormatLength(%g, %q) = %q, want %q", tc.meters, tc.unit, got, tc.want)
		}
	}
}
