package fov_test

import (
	"errors"
	"math"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/geom/mesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/optics/fov"
)

// buildQuadWall builds a two-triangle rectangular obstacle perpendicular to X_CAD at x = xPlane.
func buildQuadWall(id, category string, xPlane, yMin, yMax, zMin, zMax float64) fov.Occluder {
	v0 := math3d.Vec3{X: xPlane, Y: yMin, Z: zMin}
	v1 := math3d.Vec3{X: xPlane, Y: yMax, Z: zMin}
	v2 := math3d.Vec3{X: xPlane, Y: yMax, Z: zMax}
	v3 := math3d.Vec3{X: xPlane, Y: yMin, Z: zMax}
	occ, err := fov.NewOccluder(id, category, []fov.Triangle{
		{V0: v0, V1: v1, V2: v2},
		{V0: v0, V1: v2, V2: v3},
	})
	if err != nil {
		panic(err)
	}
	return occ
}

func TestSensorFOVUnobstructedAndExactOcclusionAccuracy(t *testing.T) {
	// 1. Unobstructed circular cone (60 deg full apex -> half-angle 30 deg):
	// Exact solid angle = 2 * pi * (1 - cos(30 deg)) = 0.841787 sr, 100% unobstructed.
	circCfg := fov.SensorFOVConfig{
		ID:               "lidar_fwd",
		OriginCAD:        math3d.Vec3{X: 0, Y: 0, Z: 0},
		Shape:            fov.FOVCircular,
		PanDeg:           0,
		TiltDeg:          0,
		HFOVDeg:          60.0,
		MinRangeM:        0.05,
		MaxRangeM:        50.0,
		AzimuthSamples:   80,
		ElevationSamples: 80,
	}
	clearRes, err := fov.ComputeFOVOcclusion(circCfg, nil, nil)
	if err != nil {
		t.Fatalf("ComputeFOVOcclusion unobstructed: %v", err)
	}
	wantOmega := 2.0 * math.Pi * (1.0 - math.Cos(30.0*math.Pi/180.0))
	if math.Abs(clearRes.TotalSolidAngleSr-wantOmega) > 1e-6 {
		t.Fatalf("circular cone solid angle=%.6f, want %.6f", clearRes.TotalSolidAngleSr, wantOmega)
	}
	if clearRes.UnobstructedPct != 100.0 || clearRes.OccludedPct != 0.0 {
		t.Fatalf("expected 100%% unobstructed, got %.3f%%", clearRes.UnobstructedPct)
	}
	if clearRes.FrustumMesh == nil || len(clearRes.FrustumMesh.Faces) == 0 {
		t.Fatal("expected populated 3D FrustumMesh")
	}

	// 2. Concentric spinning propeller disk centered on boresight at distance d = 2.0 m, radius R = 0.60 m:
	// Disk subtends half-angle atan(0.6 / 2.0) = 16.6992 deg (< 30 deg cone half-angle).
	// Exact occluded solid angle = 2 * pi * (1 - cos(atan(0.3))) = 0.265103 sr (31.493% of 0.841787 sr).
	propOpaque := fov.PropDiskOccluder{
		ID:              "tractor_prop",
		CenterCAD:       math3d.Vec3{X: -2.0, Y: 0, Z: 0},
		AxisCAD:         math3d.Vec3{X: -1, Y: 0, Z: 0},
		RadiusM:         0.60,
		HubRadiusM:      0.12,
		OpaqueSweptDisk: true,
	}
	propRes, err := fov.ComputeFOVOcclusion(circCfg, nil, []fov.PropDiskOccluder{propOpaque})
	if err != nil {
		t.Fatalf("ComputeFOVOcclusion prop disk: %v", err)
	}
	wantDiskOmega := 2.0 * math.Pi * (1.0 - math.Cos(math.Atan(0.60/2.0)))
	wantClearPct := 100.0 * (1.0 - wantDiskOmega/wantOmega)
	t.Logf("Prop-occluded cone: Unobstructed=%.2f%% (analytical=%.2f%%), prop_disk share=%.2f%%",
		propRes.UnobstructedPct, wantClearPct, 100.0*propRes.OcclusionByCategory["prop_disk"])
	if math.Abs(propRes.UnobstructedPct-wantClearPct) > 0.6 {
		t.Fatalf("prop disk occlusion accuracy drift: got %.3f%% clear, want %.3f%%", propRes.UnobstructedPct, wantClearPct)
	}

	// Optical solidity mode (OpaqueSweptDisk = false) transmits light between spinning blades,
	// so unobstructed fraction must be strictly higher than full opaque disk mode.
	propOptical := propOpaque
	propOptical.OpaqueSweptDisk = false
	propOptical.NumBlades = 3
	propOptical.MeanBladeChordM = 0.08
	optRes, err := fov.ComputeFOVOcclusion(circCfg, nil, []fov.PropDiskOccluder{propOptical})
	if err != nil {
		t.Fatalf("ComputeFOVOcclusion optical prop: %v", err)
	}
	if optRes.UnobstructedPct <= propRes.UnobstructedPct || optRes.UnobstructedPct >= 100.0 {
		t.Fatalf("expected optical prop unobstructed %.2f%% in (%.2f%%, 100%%)", optRes.UnobstructedPct, propRes.UnobstructedPct)
	}

	// 3. Rectangular gimbal camera occluded by forward housing + lower strut.
	rectCfg := fov.SensorFOVConfig{
		ID:               "gimbal_eo",
		OriginCAD:        math3d.Vec3{X: 1.0, Y: 0, Z: -0.4},
		Shape:            fov.FOVRectangular,
		PanDeg:           0,
		TiltDeg:          -15.0,
		HFOVDeg:          70.0,
		VFOVDeg:          50.0,
		MinRangeM:        0.05,
		MaxRangeM:        100.0,
		AzimuthSamples:   64,
		ElevationSamples: 64,
	}
	// Upper housing blocks upper strip; lower strut sphere blocks center-lower strip.
	housingOcc := buildQuadWall("fwd_housing", "housing", -1.5, -1.2, 1.2, -0.45, 0.80)
	strutSphere := mesh.BuildSphereMesh(0.25, 12, 16)
	strutCenter := math3d.Vec3{X: -0.8, Y: 0.0, Z: -1.05}
	for i := range strutSphere.Vertices {
		strutSphere.Vertices[i] = strutSphere.Vertices[i].Add(strutCenter)
	}
	strutOcc, err := fov.OccluderFromPanelMesh("lower_strut", "strut", strutSphere)
	if err != nil {
		t.Fatalf("OccluderFromPanelMesh: %v", err)
	}

	multiRes, err := fov.ComputeFOVOcclusion(rectCfg, []fov.Occluder{housingOcc, strutOcc}, nil)
	if err != nil {
		t.Fatalf("ComputeFOVOcclusion housing+strut: %v", err)
	}
	t.Logf("Gimbal housing+strut occlusion: Unobstructed=%.2f%%, housing=%.2f%%, strut=%.2f%%",
		multiRes.UnobstructedPct,
		100.0*multiRes.OcclusionByCategory["housing"],
		100.0*multiRes.OcclusionByCategory["strut"],
	)
	if multiRes.OcclusionByCategory["housing"] <= 0.05 {
		t.Fatalf("expected housing occlusion > 5%%, got %.4f", multiRes.OcclusionByCategory["housing"])
	}
	if multiRes.OcclusionByCategory["strut"] <= 0.01 {
		t.Fatalf("expected strut occlusion > 1%%, got %.4f", multiRes.OcclusionByCategory["strut"])
	}
	if multiRes.UnobstructedPct <= 20.0 || multiRes.UnobstructedPct >= 95.0 {
		t.Fatalf("unexpected total unobstructed percentage: %.2f%%", multiRes.UnobstructedPct)
	}
}

func TestCockpitOverNoseVisibilityAndHorizonMask(t *testing.T) {
	// Operator eye point at (0, 0, 1.0) in CAD (+X aft, -X fwd, +Z up).
	// Forward sill lip sits 2.0 m forward (X = -2.0) at Z = 0.30 m:
	// Exact downward depression angle = atan((1.0 - 0.30) / 2.0) = atan(0.35) = 19.290 deg.
	fwdSill := buildQuadWall("fwd_sill", "housing", -2.0, -0.9, 0.9, -1.0, 0.30)
	// Aft cabin bulkhead behind operator (X = +1.5) blocks rearward horizon.
	aftBulkhead := buildQuadWall("cabin_bulkhead", "housing", +1.5, -1.0, 1.0, -0.5, 1.6)

	res, err := fov.EvaluateCockpitVisibility(fov.CockpitConfig{
		DesignEyePointCAD:   math3d.Vec3{X: 0, Y: 0, Z: 1.0},
		ApproachAlphaDeg:    7.0,
		GlidepathDeg:        3.0,
		ThresholdEyeHeightM: 15.0,
		AzimuthStepDeg:      10.0,
	}, []fov.Occluder{fwdSill, aftBulkhead}, nil)
	if err != nil {
		t.Fatalf("EvaluateCockpitVisibility: %v", err)
	}

	wantThetaDown := math.Atan(0.70/2.0) * 180.0 / math.Pi // 19.29 deg
	t.Logf("Operator visibility: theta_down=%.2f deg (want %.2f), approach horizon margin=%.2f deg, intercept=%.1f m, clear horizon=%.1f%%",
		res.OverNoseDownAngleDeg, wantThetaDown, res.ApproachHorizonMarginDeg,
		res.VisibleGroundInterceptM, res.PanoramicHorizonClearPct,
	)

	if math.Abs(res.OverNoseDownAngleDeg-wantThetaDown) > 0.15 {
		t.Fatalf("downward vision=%.3f deg, want %.3f +/- 0.15 deg", res.OverNoseDownAngleDeg, wantThetaDown)
	}
	if !res.RunwayThresholdVisible || !res.MeetsSAEAS580 {
		t.Fatalf("expected compliant SAE AS580B visibility (MeetsSAEAS580=%v, ThresholdVisible=%v)",
			res.MeetsSAEAS580, res.RunwayThresholdVisible)
	}
	if res.NoseBlockingOccluderID != "fwd_sill" {
		t.Fatalf("expected fwd_sill blocker ID, got %q", res.NoseBlockingOccluderID)
	}
	if res.PanoramicHorizonClearPct <= 50.0 || res.PanoramicHorizonClearPct >= 95.0 {
		t.Fatalf("expected partial horizon mask clear pct from aft bulkhead, got %.2f%%", res.PanoramicHorizonClearPct)
	}

	// Raising the forward sill to Z = 0.85 m reduces theta_down to atan(0.15/2.0) = 4.29 deg.
	highSill := buildQuadWall("high_sill", "housing", -2.0, -0.9, 0.9, -1.0, 0.85)
	blockedRes, err := fov.EvaluateCockpitVisibility(fov.CockpitConfig{
		DesignEyePointCAD: math3d.Vec3{X: 0, Y: 0, Z: 1.0},
		ApproachAlphaDeg:  10.0,
		GlidepathDeg:      3.0,
	}, []fov.Occluder{highSill}, nil)
	if err != nil {
		t.Fatalf("EvaluateCockpitVisibility high sill: %v", err)
	}
	if blockedRes.RunwayThresholdVisible || blockedRes.MeetsSAEAS580 {
		t.Fatalf("expected high sill to block approach threshold (margin=%.2f deg)", blockedRes.ApproachHorizonMarginDeg)
	}
}

func TestFOVGuards(t *testing.T) {
	if _, err := fov.ComputeFOVOcclusion(fov.SensorFOVConfig{
		Shape:     fov.FOVCircular,
		HFOVDeg:   185.0,
		MaxRangeM: 10,
	}, nil, nil); !errors.Is(err, fov.ErrInvalidFOV) {
		t.Fatalf("expected ErrInvalidFOV, got %v", err)
	}
	if _, err := fov.ComputeFOVOcclusion(fov.SensorFOVConfig{
		OriginCAD: math3d.Vec3{X: math.NaN()},
		Shape:     fov.FOVCircular,
		HFOVDeg:   45.0,
		MaxRangeM: 10,
	}, nil, nil); !errors.Is(err, fov.ErrNonFiniteInput) {
		t.Fatalf("expected ErrNonFiniteInput, got %v", err)
	}
}

func TestFOVConcurrentRace(t *testing.T) {
	t.Parallel()
	sphere := mesh.BuildSphereMesh(0.4, 16, 24)
	for i := range sphere.Vertices {
		sphere.Vertices[i] = sphere.Vertices[i].Add(math3d.Vec3{X: -2.0, Y: 0, Z: 0})
	}
	occ, err := fov.OccluderFromPanelMesh("sphere", "body", sphere)
	if err != nil {
		t.Fatal(err)
	}
	cfg := fov.SensorFOVConfig{
		ID:               "sensor",
		OriginCAD:        math3d.Vec3{},
		Shape:            fov.FOVRectangular,
		HFOVDeg:          60,
		VFOVDeg:          45,
		MaxRangeM:        50,
		AzimuthSamples:   24,
		ElevationSamples: 24,
	}
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := fov.ComputeFOVOcclusion(cfg, []fov.Occluder{occ}, nil)
			if err != nil {
				t.Errorf("ComputeFOVOcclusion: %v", err)
				return
			}
			if res.UnobstructedPct <= 0 || res.UnobstructedPct >= 100 {
				t.Errorf("unexpected unobstructed pct: %v", res.UnobstructedPct)
			}
		}()
	}
	wg.Wait()
}

func BenchmarkComputeFOVOcclusion_DenseSphere(b *testing.B) {
	sphere := mesh.BuildSphereMesh(0.5, 24, 36) // ~1,728 tris
	for i := range sphere.Vertices {
		sphere.Vertices[i] = sphere.Vertices[i].Add(math3d.Vec3{X: -2.5, Y: 0, Z: 0})
	}
	occ, err := fov.OccluderFromPanelMesh("dense_sphere", "body", sphere)
	if err != nil {
		b.Fatal(err)
	}
	cfg := fov.SensorFOVConfig{
		ID:               "bench_cam",
		OriginCAD:        math3d.Vec3{},
		Shape:            fov.FOVRectangular,
		HFOVDeg:          60,
		VFOVDeg:          45,
		MaxRangeM:        50,
		AzimuthSamples:   48,
		ElevationSamples: 48,
	}
	occs := []fov.Occluder{occ}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := fov.ComputeFOVOcclusion(cfg, occs, nil); err != nil {
			b.Fatal(err)
		}
	}
}
