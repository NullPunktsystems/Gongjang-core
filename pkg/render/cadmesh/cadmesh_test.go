package cadmesh

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func assertValidMeshBuffer(t *testing.T, label string, mb *scene.MeshBuffer) {
	t.Helper()
	if mb == nil {
		t.Fatalf("%s: nil MeshBuffer", label)
	}
	if mb.TriangleCount() == 0 {
		t.Fatalf("%s: zero triangles", label)
	}
	if mb.BBox.IsEmpty() {
		t.Fatalf("%s: empty BBox", label)
	}
	for i, v := range mb.Positions {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("%s: non-finite vertex coordinate at %d: %v", label, i, v)
		}
	}
	if len(mb.SmoothNormals) != len(mb.Indices) {
		t.Errorf("%s: SmoothNormals len = %d, want %d", label, len(mb.SmoothNormals), len(mb.Indices))
	}
}

func TestBuildOpenPartMesh_AllCatalogParts(t *testing.T) {
	t.Parallel()

	all := mechatronics.ListOpenParts()
	if len(all) == 0 {
		t.Fatal("mechatronics.ListOpenParts returned empty catalog")
	}

	for i, spec := range all {
		mb := BuildOpenPartMesh(spec, math3d.Vec3{X: 1.0, Y: 0.2, Z: 0.0}, 0, 0, 0, uint32(100+i))
		assertValidMeshBuffer(t, spec.ID, mb)
		if col := OpenPartColor(spec); col.A != 255 {
			t.Errorf("%s: OpenPartColor alpha = %d, want 255", spec.ID, col.A)
		}
		if role := OpenPartRole(spec); role == "" {
			t.Errorf("%s: empty OpenPartRole", spec.ID)
		}
	}
}

func TestBuildEngineParts_AllNozzleStyles(t *testing.T) {
	t.Parallel()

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

	for i, style := range styles {
		if !ValidNozzleStyle(style) {
			t.Errorf("ValidNozzleStyle(%q) = false, want true", style)
		}
		spec := EngineSpec{
			ID:          string(style),
			Style:       style,
			PositionCAD: math3d.Vec3{X: 8.0, Y: 0.8, Z: 0.0},
			RotationDeg: math3d.Vec3{X: 0, Y: 2.0, Z: 0},
			LengthM:     3.2,
			WidthM:      0.9,
			HeightM:     0.9,
			Symmetric:   i%2 == 0,
			PropBlades:  4,
			PropDiamM:   2.4,
		}
		parts := BuildEngineParts(spec, uint32(200+i))
		if len(parts) == 0 {
			t.Fatalf("style %q returned 0 parts", style)
		}
		for _, p := range parts {
			assertValidMeshBuffer(t, string(style)+"/"+p.Role, p.Mesh)
		}
		combined := BuildEngineMesh(spec, uint32(200+i))
		assertValidMeshBuffer(t, string(style)+"/combined", combined)
	}
}

func TestBuildHardwareParts_ProceduralCatalogAndClash(t *testing.T) {
	t.Parallel()

	items := []HardwareSpec{
		{ID: "eng_1", CatalogID: "f119", Category: "engine", NozzleStyle: NozzleStealth2D, PositionCAD: math3d.Vec3{X: 9, Y: 0.6, Z: 0}, LengthM: 3.5, WidthM: 0.9, HeightM: 0.9, Symmetric: true},
		{ID: "pump_1", CatalogID: "pump_fuel_centrifugal_28v", Category: "fuel", PositionCAD: math3d.Vec3{X: 5, Y: 0, Z: -0.2}},
		{ID: "radar_1", CatalogID: "apg81_aesa", Category: "avionics", PositionCAD: math3d.Vec3{X: 1.2, Y: 0, Z: 0}, LengthM: 0.7, WidthM: 0.6, HeightM: 0.6},
		{ID: "seat_1", CatalogID: "martin_baker_us16e", Category: "cockpit", PositionCAD: math3d.Vec3{X: 3.2, Y: 0, Z: 0.2}, LengthM: 0.8, WidthM: 0.6, HeightM: 1.1},
		{ID: "gear_1", CatalogID: "nose_gear", Category: "gear", PositionCAD: math3d.Vec3{X: 2.5, Y: 0, Z: -0.9}, LengthM: 0.6, WidthM: 0.5, HeightM: 1.0},
		{ID: "duct_1", CatalogID: "s_duct_dsi_inlet", Category: "inlet_nozzle", PositionCAD: math3d.Vec3{X: 6.0, Y: 0.7, Z: -0.1}, LengthM: 2.2, WidthM: 0.6, HeightM: 0.5},
		{ID: "pylon_1", CatalogID: "wing_pylon_launcher", Category: "weapons", PositionCAD: math3d.Vec3{X: 6.5, Y: 2.4, Z: -0.3}, LengthM: 2.0, WidthM: 0.22, HeightM: 0.45, External: true},
		{ID: "mod_1", CatalogID: "generic_battery_pack", Category: "power", PositionCAD: math3d.Vec3{X: 4.0, Y: 0, Z: 0}, LengthM: 0.8, WidthM: 0.5, HeightM: 0.3},
	}

	clashes := map[string]bool{"radar_1": true}
	parts := BuildHardwareParts(items, clashes)
	if len(parts) < len(items) {
		t.Fatalf("BuildHardwareParts returned %d parts, want >= %d", len(parts), len(items))
	}

	foundClash := false
	for _, p := range parts {
		assertValidMeshBuffer(t, p.Role, p.Mesh)
		if p.Role == "hw_clash" {
			foundClash = true
		}
	}
	if !foundClash {
		t.Error("expected hw_clash role for clashing item radar_1")
	}

	// Verify standalone plumbing & curved tunnel helpers.
	mb := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	pid := uint32(1)
	AppendPipePolyline(mb, []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 0.5, Z: 0.2}}, 0.02, 99, &pid)
	AppendCurvedAirTunnel(mb, math3d.Vec3{X: 0, Y: 0.5, Z: 0}, math3d.Vec3{X: 2, Y: 0.2, Z: 0.1}, 0.25, 0.20, 0.22, 99, &pid)
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(defaultSmoothCreaseAngleDeg)
	assertValidMeshBuffer(t, "pipe_and_tunnel", mb)
}
