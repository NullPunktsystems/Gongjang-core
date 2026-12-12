package lidar

import (
	"fmt"
	"math"
	"testing"
)

func benchUVSphereMesh(radius float64, latBands, lonBands int, coatingID string) *Mesh {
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
					ID:        fmt.Sprintf("B_%d", idx),
					V0:        p00,
					V1:        p10,
					V2:        p01,
					CoatingID: coatingID,
				})
				idx++
			}
			if lat < latBands-1 {
				facets = append(facets, Facet{
					ID:        fmt.Sprintf("B_%d", idx),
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
		Name:             "BenchSphere",
		DefaultCoatingID: coatingID,
		Facets:           facets,
	}
}

func BenchmarkEvaluateBRDF(b *testing.B) {
	cat, err := DefaultCatalog()
	if err != nil {
		b.Fatalf("DefaultCatalog: %v", err)
	}
	mat, ok := cat.Get("specular_canopy_glass")
	if !ok {
		b.Fatal("missing specular_canopy_glass coating")
	}
	n := Vec3{1, 0, 0}
	wi := DirectionFromAzEl(15, 5)
	wo := DirectionFromAzEl(14, 5)

	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for b.Loop() {
		d, s, r := EvaluateBRDF(n, wi, wo, mat, 1550.0)
		sink += d + s + r
	}
	if sink == 0 {
		b.Fatal("expected non-zero BRDF sum")
	}
}

func BenchmarkAtmosphereExtinction(b *testing.B) {
	presets := []AtmosphereSpec{
		AtmospherePreset(WeatherClear),
		AtmospherePreset(WeatherMaritime),
		AtmospherePreset(WeatherHaze),
		AtmospherePreset(WeatherRain),
		AtmospherePreset(WeatherFog),
	}

	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for b.Loop() {
		for _, atmo := range presets {
			sink += atmo.OneWayTransmittance(905.0, 1500.0)
			sink += atmo.OneWayTransmittance(1550.0, 1500.0)
		}
	}
	if sink == 0 {
		b.Fatal("expected non-zero transmittance sum")
	}
}

func BenchmarkComputeLinkBudget(b *testing.B) {
	sensor := PresetEyeSafe1550()
	atmo := AtmospherePreset(WeatherHaze)

	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for b.Loop() {
		lb, err := ComputeLinkBudget(sensor, atmo, 0.25, 2500.0)
		if err != nil {
			b.Fatalf("ComputeLinkBudget: %v", err)
		}
		sink += lb.IntegratedSNR
	}
	if sink == 0 {
		b.Fatal("expected non-zero SNR sum")
	}
}

func BenchmarkLidarAnalyzeMesh(b *testing.B) {
	cat, err := DefaultCatalog()
	if err != nil {
		b.Fatalf("DefaultCatalog: %v", err)
	}
	dir := DirectionFromAzEl(25, 10)

	b.Run("Standard", func(b *testing.B) {
		mesh := benchUVSphereMesh(1.0, 24, 48, "lo_dark_matte")
		opts := LCSOptions{
			WavelengthNM: 1550.0,
			Catalog:      cat,
			TopHotspots:  10,
		}
		b.ReportAllocs()
		b.ResetTimer()
		var sink float64
		for b.Loop() {
			res, err := ComputeLCS(mesh, dir, dir, opts)
			if err != nil {
				b.Fatalf("ComputeLCS: %v", err)
			}
			sink += res.TotalLCS_M2
		}
		if sink == 0 {
			b.Fatal("expected non-zero LCS sum")
		}
	})

	b.Run("SelfShadow", func(b *testing.B) {
		mesh := benchUVSphereMesh(1.0, 8, 16, "lo_dark_matte")
		opts := LCSOptions{
			WavelengthNM:        1550.0,
			Catalog:             cat,
			EnableSelfShadowing: true,
			TopHotspots:         10,
		}
		b.ReportAllocs()
		b.ResetTimer()
		var sink float64
		for b.Loop() {
			res, err := ComputeLCS(mesh, dir, dir, opts)
			if err != nil {
				b.Fatalf("ComputeLCS self-shadow: %v", err)
			}
			sink += res.TotalLCS_M2
		}
		if sink == 0 {
			b.Fatal("expected non-zero LCS sum")
		}
	})

	b.Run("EvaluateStealth", func(b *testing.B) {
		mesh := benchUVSphereMesh(0.8, 12, 24, "lo_dark_matte")
		cfg := DetectionConfig{
			Sensor:         PresetEyeSafe1550(),
			Atmosphere:     AtmospherePreset(WeatherClear),
			FalseAlarmRate: 1e-6,
			AzimuthStepDeg: 30.0,
			ElevationDeg:   0.0,
		}
		b.ReportAllocs()
		b.ResetTimer()
		var sink float64
		for b.Loop() {
			summary, err := EvaluateStealth(mesh, cfg)
			if err != nil {
				b.Fatalf("EvaluateStealth: %v", err)
			}
			sink += summary.MaxRange90M
		}
		if sink == 0 {
			b.Fatal("expected non-zero range sum")
		}
	})
}
