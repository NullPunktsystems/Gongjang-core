package mesh

import (
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestComputeLoftMetrics_BoxExact(t *testing.T) {
	t.Parallel()

	// Translated box [1, 3] x [2, 6] x [-1, 5]: dims 2 x 4 x 6.
	box := BuildBoxMesh(
		math3d.Vec3{X: 1, Y: 2, Z: -1},
		math3d.Vec3{X: 3, Y: 6, Z: 5},
		1, 0,
	)

	wantArea := 2.0 * (2.0*4.0 + 4.0*6.0 + 6.0*2.0) // 88.0
	if got := ComputeLoftWettedArea(box); math.Abs(got-wantArea) > 1e-9 {
		t.Errorf("ComputeLoftWettedArea = %.9f, want %.9f", got, wantArea)
	}

	wantVol := 2.0 * 4.0 * 6.0 // 48.0
	if got := ComputeLoftEnclosedVolume(box); math.Abs(got-wantVol) > 1e-9 {
		t.Errorf("ComputeLoftEnclosedVolume = %.9f, want %.9f", got, wantVol)
	}

	wantCentroid := math3d.Vec3{X: 2, Y: 4, Z: 2}
	gotC := ComputeLoftCentroid(box)
	if gotC.Dist(wantCentroid) > 1e-9 {
		t.Errorf("ComputeLoftCentroid = %+v, want %+v", gotC, wantCentroid)
	}
}

func TestComputeLoftMetrics_SphereAndSuperellipseLoft(t *testing.T) {
	t.Parallel()

	const radius = 1.5
	sphere := BuildSphereMesh(radius, 24, 48)
	wantArea := 4.0 * math.Pi * radius * radius
	if got := ComputeLoftWettedArea(sphere); math.Abs(got-wantArea)/wantArea > 0.02 {
		t.Errorf("sphere wetted area = %.4f, want ~%.4f", got, wantArea)
	}
	wantVol := (4.0 / 3.0) * math.Pi * radius * radius * radius
	if got := ComputeLoftEnclosedVolume(sphere); math.Abs(got-wantVol)/wantVol > 0.02 {
		t.Errorf("sphere enclosed volume = %.4f, want ~%.4f", got, wantVol)
	}
	if c := ComputeLoftCentroid(sphere); c.Norm() > 1e-6 {
		t.Errorf("sphere centroid = %+v, want ~(0,0,0)", c)
	}

	// Symmetric superellipse loft along X in [0, 8], centered at Y=0, Z=0.5.
	sections := []CrossSectionSpec{
		{StationX: 0.0, CenterZ: 0.5, HalfWidth: 0.2, HalfHeight: 0.2, SuperellipseExp: 2.0},
		{StationX: 4.0, CenterZ: 0.5, HalfWidth: 0.8, HalfHeight: 0.6, SuperellipseExp: 2.5},
		{StationX: 8.0, CenterZ: 0.5, HalfWidth: 0.2, HalfHeight: 0.2, SuperellipseExp: 2.0},
	}
	body := BuildSuperellipseBodyMesh(sections, 24, 1, 0)
	if ComputeLoftWettedArea(body) <= 0 {
		t.Errorf("body wetted area must be positive")
	}
	if ComputeLoftEnclosedVolume(body) <= 0 {
		t.Errorf("body enclosed volume must be positive")
	}
	c := ComputeLoftCentroid(body)
	if math.Abs(c.X-4.0) > 1e-3 || math.Abs(c.Y) > 1e-6 || math.Abs(c.Z-0.5) > 1e-3 {
		t.Errorf("symmetric body centroid = %+v, want ~(4, 0, 0.5)", c)
	}
}

func TestComputeLoftMetrics_NilEmptyAndNonFinite(t *testing.T) {
	t.Parallel()

	for _, m := range []*PanelMesh{nil, {}} {
		if got := ComputeLoftWettedArea(m); got != 0 {
			t.Errorf("ComputeLoftWettedArea(%v) = %v, want 0", m, got)
		}
		if got := ComputeLoftEnclosedVolume(m); got != 0 {
			t.Errorf("ComputeLoftEnclosedVolume(%v) = %v, want 0", m, got)
		}
		if got := ComputeLoftCentroid(m); got != (math3d.Vec3{}) {
			t.Errorf("ComputeLoftCentroid(%v) = %+v, want zero", m, got)
		}
		if got := ExportPanelMeshOBJ(m); got != "" {
			t.Errorf("ExportPanelMeshOBJ(%v) = %q, want empty", m, got)
		}
	}

	// Mesh containing a valid triangle plus a NaN/Inf face and an out-of-bounds face.
	bad := &PanelMesh{
		Vertices: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 2, Y: 0, Z: 0},
			{X: 0, Y: 3, Z: 0},
			{X: math.NaN(), Y: math.Inf(1), Z: math.Inf(-1)},
		},
		Faces: [][4]uint32{
			{0, 1, 2, 2},    // valid triangle, area = 3.0
			{0, 1, 3, 3},    // non-finite vertex
			{0, 1, 99, 99},  // out-of-bounds vertex
		},
		FaceIsTri: []bool{true, true, true},
	}

	if got := ComputeLoftWettedArea(bad); math.Abs(got-3.0) > 1e-9 {
		t.Errorf("ComputeLoftWettedArea(bad) = %v, want 3.0", got)
	}
	if got := ComputeLoftEnclosedVolume(bad); math.IsNaN(got) || math.IsInf(got, 0) {
		t.Errorf("ComputeLoftEnclosedVolume(bad) = %v, want finite", got)
	}
	c := ComputeLoftCentroid(bad)
	wantTriCentroid := math3d.Vec3{X: 2.0 / 3.0, Y: 1.0, Z: 0}
	if c.Dist(wantTriCentroid) > 1e-9 {
		t.Errorf("ComputeLoftCentroid(bad) = %+v, want %+v", c, wantTriCentroid)
	}
}

func TestExportPanelMeshOBJ_DeterministicAndNaNSafe(t *testing.T) {
	t.Parallel()

	m := &PanelMesh{
		Vertices: []math3d.Vec3{
			{X: 0, Y: math.Copysign(0, -1), Z: -1e-9},
			{X: 1.25, Y: 2.5, Z: -3.125},
			{X: math.NaN(), Y: math.Inf(1), Z: math.Inf(-1)},
			{X: 0, Y: 1, Z: 0},
		},
		Faces: [][4]uint32{
			{0, 1, 3, 3},
			{0, 1, 2, 3},
			{0, 1, 42, 42}, // out-of-bounds, omitted
		},
		FaceIsTri: []bool{true, false, true},
	}

	out1 := ExportPanelMeshOBJ(m)
	out2 := ExportPanelMeshOBJ(m)
	if out1 != out2 {
		t.Fatal("ExportPanelMeshOBJ output is not deterministic")
	}
	if strings.Contains(out1, "NaN") || strings.Contains(out1, "Inf") || strings.Contains(out1, "-0.000000") {
		t.Errorf("OBJ contains unsafe tokens:\n%s", out1)
	}

	want := strings.Join([]string{
		"v 0.000000 0.000000 0.000000",
		"v 1.250000 2.500000 -3.125000",
		"v 0.000000 0.000000 0.000000",
		"v 0.000000 1.000000 0.000000",
		"f 1 2 4",
		"f 1 2 3 4",
		"",
	}, "\n")
	if out1 != want {
		t.Errorf("ExportPanelMeshOBJ mismatch:\ngot:\n%s\nwant:\n%s", out1, want)
	}
}
