package cadmesh

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
)

func BenchmarkBuildEngineParts_AllNozzles(b *testing.B) {
	styles := []NozzleStyle{
		NozzleTurkeyFeather,
		NozzleStealthSawtooth,
		NozzleStealth2D,
		NozzleTVC3D,
		NozzleHighBPRCowl,
		NozzleVTOL4Nozzle,
		NozzleTurboprop,
		NozzlePistonProp,
	}
	specs := make([]EngineSpec, len(styles))
	for i, style := range styles {
		specs[i] = EngineSpec{
			ID:          string(style),
			Style:       style,
			PositionCAD: math3d.Vec3{X: 8.0, Y: 0.8, Z: 0.0},
			RotationDeg: math3d.Vec3{X: 1.5, Y: 2.0, Z: -1.0},
			LengthM:     3.2,
			WidthM:      0.9,
			HeightM:     0.9,
			Symmetric:   i%2 == 0,
			PropBlades:  4,
			PropDiamM:   2.4,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		for j := range specs {
			parts := BuildEngineParts(specs[j], uint32(200+j))
			for _, p := range parts {
				sink += p.Mesh.TriangleCount()
			}
		}
	}
	if sink == 0 {
		b.Fatal("expected non-empty engine meshes")
	}
}

func BenchmarkBuildOpenPartMesh_Catalog(b *testing.B) {
	all := mechatronics.ListOpenParts()
	pos := math3d.Vec3{X: 1.0, Y: 0.2, Z: 0.0}
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		for j, spec := range all {
			mb := BuildOpenPartMesh(spec, pos, 15, -10, 5, uint32(100+j))
			sink += mb.TriangleCount()
		}
	}
	if sink == 0 {
		b.Fatal("expected non-empty catalog meshes")
	}
}

func BenchmarkBuildHardwareParts(b *testing.B) {
	items := []HardwareSpec{
		{ID: "eng_1", CatalogID: "f119", Category: "engine", NozzleStyle: NozzleStealth2D, PositionCAD: math3d.Vec3{X: 9, Y: 0.6, Z: 0}, RotationDeg: math3d.Vec3{Y: 2.0}, LengthM: 3.5, WidthM: 0.9, HeightM: 0.9, Symmetric: true},
		{ID: "pump_1", CatalogID: "pump_fuel_centrifugal_28v", Category: "fuel", PositionCAD: math3d.Vec3{X: 5, Y: 0, Z: -0.2}},
		{ID: "sensor_1", CatalogID: "sensor_array_1", Category: "sensor", PositionCAD: math3d.Vec3{X: 1.2, Y: 0, Z: 0}, LengthM: 0.7, WidthM: 0.6, HeightM: 0.6},
		{ID: "seat_1", CatalogID: "seat_module_1", Category: "enclosure", PositionCAD: math3d.Vec3{X: 3.2, Y: 0, Z: 0.2}, LengthM: 0.8, WidthM: 0.6, HeightM: 1.1},
		{ID: "gear_1", CatalogID: "retract_strut_1", Category: "gear", PositionCAD: math3d.Vec3{X: 2.5, Y: 0, Z: -0.9}, LengthM: 0.6, WidthM: 0.5, HeightM: 1.0},
		{ID: "duct_1", CatalogID: "intake_duct_1", Category: "inlet_nozzle", PositionCAD: math3d.Vec3{X: 6.0, Y: 0.7, Z: -0.1}, LengthM: 2.2, WidthM: 0.6, HeightM: 0.5},
		{ID: "mount_1", CatalogID: "external_mount_rack", Category: "mount", PositionCAD: math3d.Vec3{X: 6.5, Y: 2.4, Z: -0.3}, LengthM: 2.0, WidthM: 0.22, HeightM: 0.45, External: true},
		{ID: "mod_1", CatalogID: "generic_battery_pack", Category: "power", PositionCAD: math3d.Vec3{X: 4.0, Y: 0, Z: 0}, LengthM: 0.8, WidthM: 0.5, HeightM: 0.3},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink int
	for i := 0; i < b.N; i++ {
		parts := BuildHardwareParts(items, nil)
		for _, p := range parts {
			sink += p.Mesh.TriangleCount()
		}
	}
	if sink == 0 {
		b.Fatal("expected non-empty hardware parts")
	}
}
