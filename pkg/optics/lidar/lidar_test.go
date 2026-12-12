package lidar

import (
	"fmt"
	"math"
	"testing"
)

func buildUVSphereMesh(radius float64, latBands, lonBands int, coatingID string) *Mesh {
	facets := make([]Facet, 0, latBands*lonBands*2)
	pt := func(latIdx, lonIdx int) Vec3 {
		theta := math.Pi * float64(latIdx) / float64(latBands)
		phi := 2.0 * math.Pi * float64(lonIdx) / float64(lonBands)
		return Vec3{
			X: radius * math.Sin(theta) * math.Cos(phi),
			Y: radius * math.Sin(theta) * math.Sin(phi),
			Z: radius * math.Cos(theta),
		}
	}
	idx := 0
	for lat := range latBands {
		for lon := range lonBands {
			p00 := pt(lat, lon)
			p10 := pt(lat+1, lon)
			p11 := pt(lat+1, lon+1)
			p01 := pt(lat, lon+1)
			if lat > 0 {
				facets = append(facets, Facet{
					ID:        fmt.Sprintf("S_%d", idx),
					V0:        p00,
					V1:        p10,
					V2:        p01,
					CoatingID: coatingID,
				})
				idx++
			}
			if lat < latBands-1 {
				facets = append(facets, Facet{
					ID:        fmt.Sprintf("S_%d", idx),
					V0:        p10,
					V1:        p11,
					V2:        p01,
					CoatingID: coatingID,
				})
				idx++
			}
		}
	}
	return &Mesh{
		Name:             "TestSphere",
		DefaultCoatingID: coatingID,
		Facets:           facets,
	}
}

func buildFlatPlateMesh(sideM float64, coatingID string) *Mesh {
	h := 0.5 * sideM
	// Plate in YZ plane facing +X.
	return &Mesh{
		Name:             "FlatPlate",
		DefaultCoatingID: coatingID,
		Facets: []Facet{
			{ID: "P0", V0: Vec3{0, -h, -h}, V1: Vec3{0, h, -h}, V2: Vec3{0, h, h}, CoatingID: coatingID},
			{ID: "P1", V0: Vec3{0, -h, -h}, V1: Vec3{0, h, h}, V2: Vec3{0, -h, h}, CoatingID: coatingID},
		},
	}
}

func TestDefaultCoatingCatalogValidity(t *testing.T) {
	t.Parallel()

	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatalf("DefaultCatalog: %v", err)
	}
	list := cat.List()
	if len(list) < 9 {
		t.Fatalf("expected >= 9 coatings in catalog, got %d", len(list))
	}

	required := []string{
		"bare_aluminum",
		"ti_6al_4v",
		"matte_primer",
		"carbon_composite",
		"lo_dark_matte",
		"cnt_vantablack_absorber",
		"ir_absorptive_ram",
		"specular_canopy_glass",
		"marine_antifouling_matte",
	}
	for _, id := range required {
		m, ok := cat.Get(id)
		if !ok {
			t.Errorf("missing required coating %q", id)
			continue
		}
		if err := m.Validate(); err != nil {
			t.Errorf("coating %q failed validation: %v", id, err)
		}
		// Interpolation check at midpoint between 905 and 1064 nm.
		rMid := m.ReflectanceAt(984.5)
		lo := math.Min(m.Reflectance905NM, m.Reflectance1064NM)
		hi := math.Max(m.Reflectance905NM, m.Reflectance1064NM)
		if rMid < lo-1e-9 || rMid > hi+1e-9 {
			t.Errorf("coating %q interpolated reflectance %.4f outside [%.4f, %.4f]", id, rMid, lo, hi)
		}
	}
}

func TestAnalyticalLambertianSphereAndPlateLCS(t *testing.T) {
	t.Parallel()

	pureDiffuse := CoatingMaterial{
		ID:                "pure_lambertian",
		Name:              "Pure Lambertian",
		Reflectance905NM:  0.50,
		Reflectance1064NM: 0.50,
		Reflectance1550NM: 0.50,
		DiffuseFraction:   1.0,
		SpecularFraction:  0.0,
		Roughness:         1.0,
		FresnelF0:         0.0,
	}

	// 1. Flat plate of area A = 2m x 2m = 4 m^2 at normal incidence:
	// Exact LCS_Lambertian = 4 * rho * A = 4 * 0.5 * 4 = 8.0 m^2.
	plate := buildFlatPlateMesh(2.0, "pure_lambertian")
	resPlate, err := ComputeLCS(plate, Vec3{1, 0, 0}, Vec3{1, 0, 0}, LCSOptions{
		WavelengthNM:    905.0,
		OverrideCoating: &pureDiffuse,
	})
	if err != nil {
		t.Fatalf("ComputeLCS plate: %v", err)
	}
	wantPlate := 4.0 * 0.50 * 4.0
	if math.Abs(resPlate.TotalLCS_M2-wantPlate) > 1e-6 {
		t.Errorf("plate LCS = %.6f m^2, want %.6f m^2", resPlate.TotalLCS_M2, wantPlate)
	}

	// 2. Sphere of radius r = 1.0 m:
	// Exact LCS_Lambertian = (8/3) * rho * pi * r^2.
	const radius = 1.0
	sphere := buildUVSphereMesh(radius, 36, 72, "pure_lambertian")
	resSphere, err := ComputeLCS(sphere, Vec3{1, 0, 0}, Vec3{1, 0, 0}, LCSOptions{
		WavelengthNM:    905.0,
		OverrideCoating: &pureDiffuse,
	})
	if err != nil {
		t.Fatalf("ComputeLCS sphere: %v", err)
	}
	wantSphere := (8.0 / 3.0) * 0.50 * math.Pi * radius * radius
	relErr := math.Abs(resSphere.TotalLCS_M2-wantSphere) / wantSphere
	if relErr > 0.015 {
		t.Errorf("sphere LCS = %.4f m^2, want %.4f m^2 (relErr %.2f%% > 1.5%%)",
			resSphere.TotalLCS_M2, wantSphere, relErr*100)
	}
}

func TestCoatingStealthOrdering(t *testing.T) {
	t.Parallel()

	dir := DirectionFromAzEl(0, 0)
	coatings := []string{
		"cnt_vantablack_absorber",
		"ir_absorptive_ram",
		"lo_dark_matte",
		"matte_primer",
		"bare_aluminum",
	}

	prevLCS := -1.0
	for _, cid := range coatings {
		mesh := buildUVSphereMesh(1.0, 36, 72, cid)
		res, err := ComputeLCS(mesh, dir, dir, LCSOptions{WavelengthNM: 1550.0})
		if err != nil {
			t.Fatalf("ComputeLCS(%s): %v", cid, err)
		}
		if res.TotalLCS_M2 <= prevLCS {
			t.Errorf("expected strictly increasing sphere LCS for %s: %.6f <= prev %.6f", cid, res.TotalLCS_M2, prevLCS)
		}
		prevLCS = res.TotalLCS_M2
	}

	// Normal-incidence flat plate ordering must also hold strictly.
	prevPlateLCS := -1.0
	for _, cid := range coatings {
		plate := buildFlatPlateMesh(1.0, cid)
		res, err := ComputeLCS(plate, dir, dir, LCSOptions{WavelengthNM: 1550.0})
		if err != nil {
			t.Fatalf("ComputeLCS plate(%s): %v", cid, err)
		}
		if res.TotalLCS_M2 <= prevPlateLCS {
			t.Errorf("expected strictly increasing plate LCS for %s: %.6f <= prev %.6f", cid, res.TotalLCS_M2, prevPlateLCS)
		}
		prevPlateLCS = res.TotalLCS_M2
	}
}

func TestAtmosphereMonotonicAttenuationAndWavelength(t *testing.T) {
	t.Parallel()

	order := []WeatherCondition{
		WeatherClear,
		WeatherMaritime,
		WeatherHaze,
		WeatherRain,
		WeatherFog,
	}

	prevTau := 2.0
	for _, cond := range order {
		atmo := AtmospherePreset(cond)
		tau := atmo.OneWayTransmittance(905.0, 1000.0)
		if tau >= prevTau || tau <= 0 || tau > 1 {
			t.Errorf("expected strictly decreasing transmittance for %s: %.6f >= prev %.6f", cond, tau, prevTau)
		}
		prevTau = tau
	}

	// In haze, 1550 nm penetrates better than 905 nm (Kruse/Kim Mie scaling).
	haze := AtmospherePreset(WeatherHaze)
	tau905 := haze.OneWayTransmittance(905.0, 2000.0)
	tau1550 := haze.OneWayTransmittance(1550.0, 2000.0)
	if !(tau1550 > tau905) {
		t.Errorf("expected 1550nm haze transmittance (%.4f) > 905nm (%.4f)", tau1550, tau905)
	}
}

func TestDetectionProbabilityAndSensorPresets(t *testing.T) {
	t.Parallel()

	// Monotonicity of P_d in SNR.
	pdLow := DetectionProbability(1.0, 1e-6, 1)
	pdMid := DetectionProbability(15.0, 1e-6, 1)
	pdHigh := DetectionProbability(50.0, 1e-6, 1)
	if !(pdLow < pdMid && pdMid < pdHigh && pdHigh > 0.99) {
		t.Errorf("non-monotonic Pd: low=%.4f mid=%.4f high=%.4f", pdLow, pdMid, pdHigh)
	}

	// N-pulse integration must improve Pd at marginal SNR.
	pd1 := DetectionProbability(6.0, 1e-6, 1)
	pd8 := DetectionProbability(6.0, 1e-6, 8)
	if !(pd8 > pd1) {
		t.Errorf("expected 8-pulse integration Pd (%.4f) > 1-pulse (%.4f)", pd8, pd1)
	}

	// Compare 905nm automotive vs 1550nm eye-safe fiber vs 1064nm tactical sensor.
	clear := AtmospherePreset(WeatherClear)
	s905 := PresetAutomotive905()
	s1550 := PresetEyeSafe1550()
	s1064 := PresetTactical1064()

	r905_90, err := MaxDetectionRangeM(s905, clear, 1.0, 1e-6, 0.90, 50000)
	if err != nil {
		t.Fatalf("MaxDetectionRangeM 905: %v", err)
	}
	r905_50, err := MaxDetectionRangeM(s905, clear, 1.0, 1e-6, 0.50, 50000)
	if err != nil {
		t.Fatalf("MaxDetectionRangeM 905 Pd=0.50: %v", err)
	}
	if !(r905_50 > r905_90 && r905_90 > 0) {
		t.Errorf("expected R50 (%.1fm) > R90 (%.1fm) > 0", r905_50, r905_90)
	}

	r1550_90, err := MaxDetectionRangeM(s1550, clear, 1.0, 1e-6, 0.90, 50000)
	if err != nil {
		t.Fatalf("MaxDetectionRangeM 1550: %v", err)
	}
	r1064_90, err := MaxDetectionRangeM(s1064, clear, 1.0, 1e-6, 0.90, 50000)
	if err != nil {
		t.Fatalf("MaxDetectionRangeM 1064: %v", err)
	}
	if !(r1064_90 > r1550_90 && r1550_90 > r905_90) {
		t.Errorf("expected Rmax(1064)=%.1fm > Rmax(1550)=%.1fm > Rmax(905)=%.1fm", r1064_90, r1550_90, r905_90)
	}
}

func TestEvaluateStealthPolarEnvelopeAndHotspots(t *testing.T) {
	t.Parallel()

	// Build a faceted stealth hull with one specular canopy facet to verify hotspot ranking.
	mesh := buildUVSphereMesh(0.8, 12, 24, "lo_dark_matte")
	mesh.Name = "LO-UAV-Test"
	mesh.Facets = append(mesh.Facets, Facet{
		ID:        "CANOPY_GLINT",
		V0:        Vec3{0.85, -0.25, -0.25},
		V1:        Vec3{0.85, 0.25, -0.25},
		V2:        Vec3{0.85, 0.0, 0.25},
		CoatingID: "specular_canopy_glass",
	})

	summary, err := EvaluateStealth(mesh, DetectionConfig{
		Sensor:         PresetEyeSafe1550(),
		Atmosphere:     AtmospherePreset(WeatherClear),
		FalseAlarmRate: 1e-6,
		AzimuthStepDeg: 30.0,
		ElevationDeg:   0.0,
	})
	if err != nil {
		t.Fatalf("EvaluateStealth: %v", err)
	}
	if len(summary.PolarEnvelope) != 12 {
		t.Fatalf("expected 12 polar samples, got %d", len(summary.PolarEnvelope))
	}
	if len(summary.PeakViewHotspots) == 0 {
		t.Fatal("expected non-empty PeakViewHotspots")
	}
	if summary.PeakViewHotspots[0].FacetID != "CANOPY_GLINT" {
		t.Errorf("expected CANOPY_GLINT as #1 hotspot, got %q (LCS=%.4f m^2)",
			summary.PeakViewHotspots[0].FacetID, summary.PeakViewHotspots[0].LCS_M2)
	}
	if summary.MaxRange50M <= summary.MaxRange90M {
		t.Errorf("expected MaxRange50M (%.1f) > MaxRange90M (%.1f)", summary.MaxRange50M, summary.MaxRange90M)
	}
}
