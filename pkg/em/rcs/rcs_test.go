package rcs

import (
	"context"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/em/ram"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func buildSquarePlateYZ(a float64) *SurfaceMesh {
	h := 0.5 * a
	return &SurfaceMesh{
		Vertices: []math3d.Vec3{
			{X: 0, Y: -h, Z: -h},
			{X: 0, Y: -h, Z: h},
			{X: 0, Y: h, Z: h},
			{X: 0, Y: h, Z: -h},
		},
		Faces:       [][4]uint32{{0, 1, 2, 3}},
		FaceIsTri:   []bool{false},
		Normals:     []math3d.Vec3{{X: -1, Y: 0, Z: 0}},
		ComponentID: []uint32{1},
		SurfaceID:   []uint32{1},
	}
}

func buildDihedral90(a float64) *SurfaceMesh {
	d := a / math.Sqrt2
	hz := 0.5 * a
	n1 := math3d.Vec3{X: -1 / math.Sqrt2, Y: -1 / math.Sqrt2, Z: 0}
	n2 := math3d.Vec3{X: -1 / math.Sqrt2, Y: 1 / math.Sqrt2, Z: 0}
	return &SurfaceMesh{
		Vertices: []math3d.Vec3{
			{X: 0, Y: 0, Z: -hz},
			{X: 0, Y: 0, Z: hz},
			{X: -d, Y: d, Z: hz},
			{X: -d, Y: d, Z: -hz},
			{X: -d, Y: -d, Z: hz},
			{X: -d, Y: -d, Z: -hz},
		},
		Faces: [][4]uint32{
			{0, 1, 2, 3},
			{0, 5, 4, 1},
		},
		FaceIsTri:   []bool{false, false},
		Normals:     []math3d.Vec3{n1, n2},
		ComponentID: []uint32{1, 1},
		SurfaceID:   []uint32{1, 2},
	}
}

func TestPECFlatSquarePlateBroadsideExact(t *testing.T) {
	a := 1.0
	freqHz := 10e9
	lam := ram.Wavelength(freqHz)
	exact := 4.0 * math.Pi * (a * a) * (a * a) / (lam * lam)

	pm := buildSquarePlateYZ(a)
	cfg := DefaultConfig()
	cfg.FreqHz = freqHz
	cfg.EnableSBR = false
	cfg.EnablePTD = false
	cfg.EnableShadowing = false

	solver := NewSolver(pm, cfg)
	res := solver.SolveAspect(0, 0, nil)
	relErr := math.Abs(res.TotalM2-exact) / exact
	if relErr > 0.01 {
		t.Fatalf("PEC square plate PO error %.4f%% exceeds 1%% tolerance (got %.4f, exact %.4f)", relErr*100, res.TotalM2, exact)
	}

	// Verify Salisbury Screen RAM reduces plate RCS by > 30 dB at 10 GHz.
	cfgRAM := cfg
	cfgRAM.DefaultRAM = ram.SalisburyScreen(freqHz, 1.0)
	resRAM := NewSolver(pm, cfgRAM).SolveAspect(0, 0, nil)
	if reductionDB := res.TotalDBSM - resRAM.TotalDBSM; reductionDB < 30.0 {
		t.Fatalf("Salisbury Screen RAM reduction %.2f dB, want > 30 dB", reductionDB)
	}
}

func TestPECSpherePOExact(t *testing.T) {
	r := 0.5
	freqHz := 3e9
	exact := math.Pi * r * r

	pm := BuildSphereMesh(r, 64, 96)
	cfg := DefaultConfig()
	cfg.FreqHz = freqHz
	cfg.EnableSBR = false
	cfg.EnablePTD = false
	cfg.EnableShadowing = false

	res := NewSolver(pm, cfg).SolveAspect(37.0*math.Pi/180.0, 23.0*math.Pi/180.0, nil)
	relErr := math.Abs(res.TotalM2-exact) / exact
	if relErr > 0.05 {
		t.Fatalf("PEC sphere PO error %.2f%% exceeds 5%% tolerance (got %.5f, exact %.5f)", relErr*100, res.TotalM2, exact)
	}
}

func TestDihedral90SBRMultiBounceEnhancement(t *testing.T) {
	a := 0.5
	freqHz := 10e9
	lam := ram.Wavelength(freqHz)
	exactDihedral := 8.0 * math.Pi * math.Pow(a, 4) / (lam * lam)

	pm := buildDihedral90(a)
	cfgPO := DefaultConfig()
	cfgPO.FreqHz = freqHz
	cfgPO.EnableSBR = false
	cfgPO.EnablePTD = false

	cfgSBR := DefaultConfig()
	cfgSBR.FreqHz = freqHz
	cfgSBR.EnableSBR = true
	cfgSBR.SBRMaxBounces = 3
	cfgSBR.SBRGridN = 64
	cfgSBR.EnablePTD = false

	resPO := NewSolver(pm, cfgPO).SolveAspect(0, 0, nil)
	resSBR := NewSolver(pm, cfgSBR).SolveAspect(0, 0, nil)
	if resSBR.MultiHits == 0 {
		t.Fatal("SBR recorded 0 multi-bounce hits on 90-deg dihedral")
	}
	if enhanceDB := resSBR.TotalDBSM - resPO.TotalDBSM; enhanceDB < 20.0 {
		t.Fatalf("90-deg dihedral SBR enhancement +%.2f dB, want > +20 dB", enhanceDB)
	}
	if math.Abs(resSBR.TotalDBSM-M2ToDBSM(exactDihedral)) > 2.0 {
		t.Fatalf("90-deg dihedral SBR = %.2f dBsm, analytical = %.2f dBsm (>2 dB mismatch)",
			resSBR.TotalDBSM, M2ToDBSM(exactDihedral))
	}
}

func TestSweep360BistaticAndFromTriangles(t *testing.T) {
	pm := FromTriangles(
		[]math3d.Vec3{
			{X: 0, Y: -0.25, Z: -0.25},
			{X: 0, Y: -0.25, Z: 0.25},
			{X: 0, Y: 0.25, Z: 0.25},
			{X: 0, Y: 0.25, Z: -0.25},
		},
		[][3]uint32{{0, 1, 2}, {0, 2, 3}},
	)
	cfg := DefaultConfig()
	cfg.SBRGridN = 16
	solver := NewSolver(pm, cfg)

	sw, err := solver.Sweep360(context.Background(), 0, 15.0)
	if err != nil {
		t.Fatalf("Sweep360 failed: %v", err)
	}
	if len(sw.Samples) != 24 {
		t.Fatalf("expected 24 samples at 15-deg step, got %d", len(sw.Samples))
	}
	if len(sw.FacetHotspotDBSM) != len(pm.Faces) {
		t.Fatalf("expected %d facet hotspots, got %d", len(pm.Faces), len(sw.FacetHotspotDBSM))
	}
	if sw.Frontal.PeakDBSM <= sw.Rear.PeakDBSM {
		t.Fatalf("expected frontal peak (%.2f dBsm) > rear peak (%.2f dBsm)", sw.Frontal.PeakDBSM, sw.Rear.PeakDBSM)
	}

	mono30 := solver.SolveAspect(30*math.Pi/180, 0, nil)
	bistaticSpec := solver.SolveBistatic(30*math.Pi/180, 0, -30*math.Pi/180, 0)
	if bistaticSpec.TotalDBSM <= mono30.TotalDBSM+10.0 {
		t.Fatalf("expected specular bistatic (%.2f dBsm) >> monostatic at 30 deg (%.2f dBsm)",
			bistaticSpec.TotalDBSM, mono30.TotalDBSM)
	}
}

func TestBVHOutOfBoundsIndicesAndNilContextSweepNoPanic(t *testing.T) {
	t.Parallel()

	// Out-of-bounds face vertex indices and omitted FaceIsTri must be safely skipped rather than panicking.
	pm := &SurfaceMesh{
		Vertices: []math3d.Vec3{
			{X: 0, Y: -0.5, Z: -0.5},
			{X: 0, Y: -0.5, Z: 0.5},
			{X: 0, Y: 0.5, Z: 0.5},
		},
		Faces: [][4]uint32{
			{0, 1, 2, 2},     // valid triangle encoded via repeated index without FaceIsTri
			{0, 1, 99, 99},   // OOB triangle index
			{0, 1, 2, 12345}, // OOB quad index
		},
	}
	cfg := DefaultConfig()
	cfg.DefaultRAM = ram.BroadbandStealthRAM()
	cfg.SBRGridN = 12
	solver := NewSolver(pm, cfg)
	if len(solver.BVH.Tris) != 1 {
		t.Fatalf("expected 1 valid triangle in BVH, got %d", len(solver.BVH.Tris))
	}
	sw, err := solver.Sweep360(nil, 0, 90.0)
	if err != nil || len(sw.Samples) != 4 {
		t.Fatalf("Sweep360(nil ctx) failed: err=%v samples=%d", err, len(sw.Samples))
	}
}
