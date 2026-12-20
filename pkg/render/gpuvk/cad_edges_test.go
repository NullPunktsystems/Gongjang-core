package gpuvk

import (
	"image"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func TestExtractCADHardEdges_FlatQuadSuppressesDiagonal(t *testing.T) {
	tris := []CADTriangle{
		{V0: [3]float32{0, 0, 0}, V1: [3]float32{1, 0, 0}, V2: [3]float32{1, 1, 0}},
		{V0: [3]float32{0, 0, 0}, V1: [3]float32{1, 1, 0}, V2: [3]float32{0, 1, 0}},
	}
	edges := ExtractCADHardEdges(tris, DefaultCADCreaseAngleDeg)
	if len(edges) != 4 {
		t.Fatalf("expected 4 boundary edges on flat quad, got %d", len(edges))
	}
	for _, e := range edges {
		if !e.IsBoundary {
			t.Fatalf("expected boundary edge on flat quad, got %+v", e)
		}
	}
}

func TestExtractCADHardEdges_CubeEmits12CreasesZeroDiagonals(t *testing.T) {
	mb := &scene.MeshBuffer{}
	mb.AppendBox(math3d.Vec3{}, 1, 1, 1, 1)
	edges := ExtractMeshCADHardEdges(mb, DefaultCADCreaseAngleDeg)
	if len(edges) != 12 {
		t.Fatalf("expected 12 crease edges on unit cube, got %d", len(edges))
	}
}

func TestExtractCADHardEdges_EllipticalFlareNoPartialCrease(t *testing.T) {
	// Elliptical loft transitioning from a 35-deg horizontal flare (10-deg vertical)
	// into a level cylinder must NOT emit broken partial crease edges partway around the ring.
	const nSeg = 32
	ring := func(x, ry, rz float64) [][3]float32 {
		pts := make([][3]float32, nSeg)
		for k := 0; k < nSeg; k++ {
			a := 2.0 * math.Pi * float64(k) / nSeg
			pts[k] = [3]float32{float32(x), float32(ry * math.Cos(a)), float32(rz * math.Sin(a))}
		}
		return pts
	}
	r0 := ring(0.0, 1.30, 0.78) // flared aft ring (~35 deg on ±Y, ~10 deg on ±Z)
	r1 := ring(1.0, 0.60, 0.60) // junction ring
	r2 := ring(2.0, 0.60, 0.60) // level forward bay
	var tris []CADTriangle
	addBay := func(a, b [][3]float32) {
		for k := 0; k < nSeg; k++ {
			kn := (k + 1) % nSeg
			tris = append(tris,
				CADTriangle{V0: a[k], V1: a[kn], V2: b[kn], ComponentID: 1},
				CADTriangle{V0: a[k], V1: b[kn], V2: b[k], ComponentID: 1},
			)
		}
	}
	addBay(r0, r1)
	addBay(r1, r2)
	edges := ExtractCADHardEdges(tris, DefaultCADCreaseAngleDeg)
	for _, e := range edges {
		if e.IsCrease {
			t.Fatalf("unexpected partial crease edge on 35-deg elliptical flare: A=%v B=%v", e.A, e.B)
		}
	}
}

func TestExtractCADHardEdges_IndustrialAssemblyAndVulkanRender(t *testing.T) {
	mesh := scene.BuildSampleIndustrialAssembly(0.62, 0.36, 0.14)
	edges := ExtractMeshCADHardEdges(mesh, DefaultCADCreaseAngleDeg)
	if len(edges) == 0 {
		t.Fatal("expected non-zero CAD hard edges on sample industrial assembly")
	}
	for _, e := range edges {
		for _, v := range append(e.A[:], e.B[:]...) {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("non-finite CAD hard edge endpoint: %+v", e)
			}
		}
	}

	r, err := New()
	if err != nil {
		t.Skipf("Vulkan unavailable in test environment: %v", err)
	}
	defer r.Close()

	liv := livery.DefaultLivery()
	sc := &scene.Scene{
		Primary:   mesh,
		CompNames: map[uint32]string{1: "base_plate", 2: "housing", 3: "flange", 4: "shaft", 5: "gusset"},
		Livery:    &liv,
	}
	cam := camera.DefaultIso()
	cam.Distance = 1.4
	dst := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for _, mode := range []ViewportShadingMode{ShadingCADWithEdges, ShadingCAD, ShadingWireframe, ShadingStudioPBR} {
		r.SetViewportShadingMode(mode)
		if _, err := r.Render(dst, sc, swrast.Options{Camera: cam, DarkTheme: true}, 1); err != nil {
			t.Fatalf("Vulkan render mode %v failed: %v", mode, err)
		}
	}
}

func TestCockpitInteriorFlagAndConcaveFuselageNoBlackStreaks(t *testing.T) {
	// Build a fuselage mesh with two triangles:
	// - Tri 0: concave exterior V-notch (pos.Y * normal.Y < -0.04) WITHOUT PanelFlagCockpitInterior.
	// - Tri 1: explicit cockpit interior wall WITH PanelFlagCockpitInterior.
	mb := &scene.MeshBuffer{
		Positions: []float32{
			0.0, 0.5, 0.2, 1.0, 0.5, 0.2, 0.5, 0.4, 0.8,
			0.0, 0.5, 0.2, 1.0, 0.5, 0.2, 0.5, 0.4, 0.8,
		},
		Indices:     []uint32{0, 1, 2, 3, 4, 5},
		ComponentID: []uint32{1, 1},
		PanelID:     []uint32{1, 2 | scene.PanelFlagCockpitInterior},
	}
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(42.0)

	sc := &scene.Scene{
		Primary:   mb,
		CompNames: map[uint32]string{1: "fuselage"},
	}

	for _, mode := range []ViewportShadingMode{ShadingCADWithEdges, ShadingStudioPBR} {
		geom := buildSceneGeometryWithMode(sc, swrast.Options{Shading: swrast.ShadingMatte}, mode)
		if len(geom.opaqueVerts) != 6 {
			t.Fatalf("mode %v: expected 6 opaque verts, got %d", mode, len(geom.opaqueVerts))
		}
		// Tri 0 (unflagged concave notch) must NOT be dark cockpit charcoal (r,g,b < 0.30).
		v0 := geom.opaqueVerts[0]
		if v0.r < 0.60 || v0.g < 0.60 || v0.b < 0.60 {
			t.Fatalf("mode %v: unflagged concave fuselage vertex got dark streak RGB=(%.3f,%.3f,%.3f)", mode, v0.r, v0.g, v0.b)
		}
		// Tri 1 (explicit PanelFlagCockpitInterior) MUST be dark cockpit charcoal.
		v3 := geom.opaqueVerts[3]
		if v3.r > 0.30 || v3.g > 0.30 || v3.b > 0.35 {
			t.Fatalf("mode %v: flagged cockpit interior vertex expected dark charcoal, got RGB=(%.3f,%.3f,%.3f)", mode, v3.r, v3.g, v3.b)
		}
	}
}

func TestCADSolidPartColorsDistinctByRole(t *testing.T) {
	roles := []string{"fuselage", "main_wing", "hstab", "vstab", "canard", "nacelle", "lerx", "radome"}
	seen := make(map[[3]float32]string, len(roles))
	for i, role := range roles {
		r, g, b := cadSolidPartColor(uint32(i+1), role)
		key := [3]float32{r, g, b}
		if prev, dup := seen[key]; dup {
			t.Fatalf("CAD solid color collision between %q and %q: %v", prev, role, key)
		}
		seen[key] = role
	}
}

func TestSubSurfaceCADTintsSelectionAndHingeGroove(t *testing.T) {
	// Build 7 triangles on the same component with distinct sub-surface flags:
	// 0: plain parent panel
	// 1..4: PanelFlagControlSurface with subCode 1..4
	// 5: PanelFlagControlSurface + subCode 2 + PanelFlagSubSelected
	// 6: PanelFlagHingeGroove
	panelIDs := []uint32{
		1,
		2 | scene.PanelFlagControlSurface | (1 << scene.PanelSubSurfaceShift),
		3 | scene.PanelFlagControlSurface | (2 << scene.PanelSubSurfaceShift),
		4 | scene.PanelFlagControlSurface | (3 << scene.PanelSubSurfaceShift),
		5 | scene.PanelFlagControlSurface | (4 << scene.PanelSubSurfaceShift),
		6 | scene.PanelFlagControlSurface | (2 << scene.PanelSubSurfaceShift) | scene.PanelFlagSubSelected,
		7 | scene.PanelFlagHingeGroove,
	}
	positions := make([]float32, 0, len(panelIDs)*9)
	indices := make([]uint32, 0, len(panelIDs)*3)
	compIDs := make([]uint32, len(panelIDs))
	for i := range panelIDs {
		x := float32(i) * 2.0
		positions = append(positions, x, 0, 0, x+1, 0, 0, x+0.5, 1, 0)
		base := uint32(i * 3)
		indices = append(indices, base, base+1, base+2)
		compIDs[i] = 10
	}
	mb := &scene.MeshBuffer{
		Positions:   positions,
		Indices:     indices,
		ComponentID: compIDs,
		PanelID:     panelIDs,
	}
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(42.0)

	sc := &scene.Scene{
		Primary:   mb,
		CompNames: map[uint32]string{10: "assembly_a"},
	}

	geom := buildSceneGeometryWithMode(sc, swrast.Options{Shading: swrast.ShadingMatte}, ShadingCADWithEdges)
	if len(geom.opaqueVerts) != len(panelIDs)*3 {
		t.Fatalf("expected %d opaque verts, got %d", len(panelIDs)*3, len(geom.opaqueVerts))
	}

	// Sub-codes 1..4 must produce 4 distinct vertex colors in CAD mode.
	seen := make(map[[3]int]int, 4)
	for code := 1; code <= 4; code++ {
		v := geom.opaqueVerts[code*3]
		key := [3]int{int(v.r * 1000), int(v.g * 1000), int(v.b * 1000)}
		if prev, dup := seen[key]; dup {
			t.Fatalf("subCode %d collided with subCode %d: RGB=(%.3f,%.3f,%.3f)", code, prev, v.r, v.g, v.b)
		}
		seen[key] = code
	}

	// PanelFlagSubSelected (tri 5) must shift strongly toward Signal Orange (#E86F3A) and apply orange rim.
	vBaseSub2 := geom.opaqueVerts[2*3]
	vSel := geom.opaqueVerts[5*3]
	if !(vSel.r > vBaseSub2.r+0.20 && vSel.r > vSel.g && vSel.g > vSel.b) {
		t.Fatalf("PanelFlagSubSelected expected Signal Orange shift over subCode 2, base=(%.3f,%.3f,%.3f) sel=(%.3f,%.3f,%.3f)",
			vBaseSub2.r, vBaseSub2.g, vBaseSub2.b, vSel.r, vSel.g, vSel.b)
	}
	if vSel.rStr <= 0.5 || vSel.rr < 0.85 || vSel.rg > 0.50 {
		t.Fatalf("PanelFlagSubSelected expected Signal Orange rim, got rim=(%.3f,%.3f,%.3f,%.3f)", vSel.rr, vSel.rg, vSel.rb, vSel.rStr)
	}

	// PanelFlagHingeGroove (tri 6) must produce dark charcoal groove contrast (#262B33).
	vGroove := geom.opaqueVerts[6*3]
	if vGroove.r > 0.22 || vGroove.g > 0.24 || vGroove.b > 0.26 {
		t.Fatalf("PanelFlagHingeGroove expected dark charcoal, got RGB=(%.3f,%.3f,%.3f)", vGroove.r, vGroove.g, vGroove.b)
	}
}
