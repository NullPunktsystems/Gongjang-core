package mesh

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/geom/nurbs"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestBuildSphereMesh_WatertightVolumeAndArea(t *testing.T) {
	t.Parallel()

	const radius = 2.0
	m := BuildSphereMesh(radius, 24, 48)
	if !m.IsWatertight() {
		t.Fatal("sphere mesh is not watertight")
	}
	if chi := m.EulerCharacteristic(); chi != 2 {
		t.Errorf("EulerCharacteristic = %d, want 2", chi)
	}

	wantVol := (4.0 / 3.0) * math.Pi * radius * radius * radius
	if got := m.Volume(); math.Abs(got-wantVol)/wantVol > 0.02 {
		t.Errorf("Volume = %.4f, want ~%.4f", got, wantVol)
	}

	wantArea := 4.0 * math.Pi * radius * radius
	if got := m.WetArea(); math.Abs(got-wantArea)/wantArea > 0.02 {
		t.Errorf("WetArea = %.4f, want ~%.4f", got, wantArea)
	}
}

func TestSearsHaackMesh_WatertightAndAreaDistribution(t *testing.T) {
	t.Parallel()

	const length = 10.0
	const rMax = 0.8
	m := SearsHaackMesh(length, rMax, 48, 36)
	if !m.IsWatertight() {
		t.Fatal("Sears-Haack mesh is not watertight")
	}
	if chi := m.EulerCharacteristic(); chi != 2 {
		t.Errorf("EulerCharacteristic = %d, want 2", chi)
	}

	// Analytical Sears-Haack volume: (3 * pi^2 / 16) * rMax^2 * L
	wantVol := (3.0 * math.Pi * math.Pi / 16.0) * rMax * rMax * length
	if got := m.Volume(); math.Abs(got-wantVol)/wantVol > 0.03 {
		t.Errorf("Sears-Haack volume = %.4f, want ~%.4f", got, wantVol)
	}

	ad := ComputeAreaDistribution(m, 1.4, []float64{0, math.Pi / 2}, nil)
	if len(ad.Areas) != 2 || len(ad.XStations) == 0 {
		t.Fatalf("unexpected AreaDistribution shape: rolls=%d stations=%d", len(ad.Areas), len(ad.XStations))
	}
	wantMaxArea := math.Pi * rMax * rMax
	if ad.MaxArea < wantMaxArea*0.85 || ad.MaxArea > wantMaxArea*1.15 {
		t.Errorf("MaxArea = %.4f, want ~%.4f", ad.MaxArea, wantMaxArea)
	}
	if math.Abs(ad.Length-length) > 1e-4 {
		t.Errorf("Length = %.4f, want %.4f", ad.Length, length)
	}
}

func TestBuildMirroredLoftMeshes_SymmetricAndTEEdges(t *testing.T) {
	t.Parallel()

	makeAirfoilRing := func(y, chord, thick float64) []math3d.Vec3 {
		return []math3d.Vec3{
			{X: chord, Y: y, Z: 0},
			{X: 0.5 * chord, Y: y, Z: thick},
			{X: 0, Y: y, Z: 0},
			{X: 0.5 * chord, Y: y, Z: -thick},
			{X: chord, Y: y, Z: 0}, // duplicate closing vertex should be stripped
		}
	}

	stations := [][]math3d.Vec3{
		makeAirfoilRing(0.5, 2.0, 0.15),
		makeAirfoilRing(2.5, 1.4, 0.10),
		makeAirfoilRing(4.5, 0.8, 0.06),
	}

	shells := BuildMirroredLoftMeshes(stations, true, 7, 1)
	if len(shells) != 2 {
		t.Fatalf("expected 2 mirrored shells, got %d", len(shells))
	}
	for i, s := range shells {
		if !s.IsWatertight() {
			t.Errorf("shell %d not watertight", i)
		}
		if chi := s.EulerCharacteristic(); chi != 2 {
			t.Errorf("shell %d EulerCharacteristic = %d, want 2", i, chi)
		}
		if s.Volume() <= 0 {
			t.Errorf("shell %d volume = %.6f, want > 0", i, s.Volume())
		}
		if len(s.TEEdges) != 2 {
			t.Errorf("shell %d TEEdges = %d, want 2", i, len(s.TEEdges))
		}
	}
}

func TestToRenderBuffers_CreaseSplitting(t *testing.T) {
	t.Parallel()

	box := BuildBoxMesh(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 2, Y: 3, Z: 4}, 3, 1)
	if !box.IsWatertight() {
		t.Fatal("box mesh not watertight")
	}
	if math.Abs(box.Volume()-24.0) > 1e-6 {
		t.Errorf("box volume = %.6f, want 24.0", box.Volume())
	}

	rb := box.ToRenderBuffers()
	if len(rb.Indices) != 36 {
		t.Errorf("box triangle indices = %d, want 36", len(rb.Indices))
	}
	// Each of 8 box corners meets 3 orthogonal faces (>42 deg crease) -> 24 emitted vertices.
	if gotVerts := len(rb.Positions) / 3; gotVerts != 24 {
		t.Errorf("box emitted vertices = %d, want 24 (split across 90-deg creases)", gotVerts)
	}
}

func TestBuildSuperellipseBodyMesh_AndTubeMesh(t *testing.T) {
	t.Parallel()

	sections := []CrossSectionSpec{
		{StationX: 0.0, HalfWidth: 0.15, HalfHeight: 0.12, SuperellipseExp: 2.0},
		{StationX: 2.0, HalfWidth: 0.70, HalfHeight: 0.55, SuperellipseExp: 2.6, TopExp: 2.0, BottomExp: 3.2},
		{StationX: 6.0, HalfWidth: 0.65, HalfHeight: 0.50, SuperellipseExp: 2.4},
		{StationX: 8.0, HalfWidth: 0.25, HalfHeight: 0.20, SuperellipseExp: 2.0},
	}
	body := BuildSuperellipseBodyMesh(sections, 24, 1, 0)
	if !body.IsWatertight() {
		t.Fatal("superellipse body is not watertight")
	}
	if chi := body.EulerCharacteristic(); chi != 2 {
		t.Errorf("superellipse body EulerCharacteristic = %d, want 2", chi)
	}
	if body.Volume() <= 0 {
		t.Errorf("superellipse body volume = %.6f, want > 0", body.Volume())
	}

	spine := []math3d.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 1, Y: 0.2, Z: 0.1},
		{X: 2, Y: 0.3, Z: 0.4},
		{X: 3, Y: 0.1, Z: 0.8},
	}
	radii := []float64{0.2, 0.25, 0.22, 0.18}
	tube := BuildTubeMesh(spine, radii, 16, 2, 0)
	if !tube.IsWatertight() {
		t.Fatal("tube mesh is not watertight")
	}
	if chi := tube.EulerCharacteristic(); chi != 2 {
		t.Errorf("tube EulerCharacteristic = %d, want 2", chi)
	}
	if tube.Volume() <= 0 {
		t.Errorf("tube volume = %.6f, want > 0", tube.Volume())
	}
	bb := tube.ComputeBBox()
	if bb.IsEmpty() {
		t.Error("tube bbox should not be empty")
	}
}

func TestDetectClashes(t *testing.T) {
	t.Parallel()

	solids := []nurbs.BRepSolid{
		{
			PartNumber: "PART_B",
			BBox: math3d.BBox3{
				Min: math3d.Vec3{X: 0, Y: 0, Z: 0},
				Max: math3d.Vec3{X: 2, Y: 2, Z: 2},
			},
		},
		{
			PartNumber: "PART_A",
			BBox: math3d.BBox3{
				Min: math3d.Vec3{X: 1.5, Y: 0.5, Z: 0.5},
				Max: math3d.Vec3{X: 3.5, Y: 2.5, Z: 2.5},
			},
		},
		{
			PartNumber: "PART_C",
			BBox: math3d.BBox3{
				Min: math3d.Vec3{X: 10, Y: 10, Z: 10},
				Max: math3d.Vec3{X: 11, Y: 11, Z: 11},
			},
		},
	}

	clashes := DetectClashes(solids)
	if len(clashes) != 1 {
		t.Fatalf("expected 1 clash, got %d: %+v", len(clashes), clashes)
	}
	if math.Abs(clashes[0].PenetrationM-0.5) > 1e-6 {
		t.Errorf("PenetrationM = %.6f, want 0.5", clashes[0].PenetrationM)
	}
}
