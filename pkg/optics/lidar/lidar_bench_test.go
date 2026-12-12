package lidar

import "testing"

func BenchmarkComputeLCS(b *testing.B) {
	mesh := buildUVSphereMesh(1.0, 24, 48, "lo_dark_matte")
	dir := DirectionFromAzEl(30, 10)
	opts := LCSOptions{WavelengthNM: 1550.0}

	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for i := 0; i < b.N; i++ {
		res, err := ComputeLCS(mesh, dir, dir, opts)
		if err != nil {
			b.Fatal(err)
		}
		sink += res.TotalLCS_M2
	}
	if sink <= 0 {
		b.Fatal("expected positive LCS")
	}
}

func BenchmarkStealthEnvelope(b *testing.B) {
	mesh := buildUVSphereMesh(1.0, 24, 48, "lo_dark_matte")
	cfg := DetectionConfig{
		Sensor:         PresetEyeSafe1550(),
		Atmosphere:     AtmospherePreset(WeatherClear),
		FalseAlarmRate: 1e-6,
		AzimuthStepDeg: 10.0,
		ElevationDeg:   0.0,
	}

	b.ReportAllocs()
	b.ResetTimer()
	var sink float64
	for i := 0; i < b.N; i++ {
		sum, err := EvaluateStealth(mesh, cfg)
		if err != nil {
			b.Fatal(err)
		}
		sink += sum.PeakLCS_M2
	}
	if sink <= 0 {
		b.Fatal("expected positive PeakLCS_M2")
	}
}
