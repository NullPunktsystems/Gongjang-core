package gpuvk

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func TestDefaultEmptyStudioGrid80mMajorMinor(t *testing.T) {
	t.Parallel()

	bb := defaultEmptyGridBBox()
	if bb.Min.X != -40 || bb.Max.X != 40 || bb.Min.Y != -40 || bb.Max.Y != 40 || bb.Min.Z != 0 || bb.Max.Z != 0 {
		t.Fatalf("defaultEmptyGridBBox() = %+v, want [-40..40, -40..40, 0]", bb)
	}

	lines, center := buildGroundGridLines(bb, true)
	if len(lines) < 320 {
		t.Fatalf("expected >= 320 vertices for 80m x 80m 1m/5m grid, got %d", len(lines))
	}
	if center[0] != 0 || center[1] != 0 {
		t.Fatalf("grid center = %v, want [0, 0, z]", center)
	}

	var sawMinor, sawMajor, sawAxis bool
	for i := 0; i < len(lines); i += 2 {
		v := lines[i]
		if math.Abs(float64(v.fadeRadius)-45.0*1.05) > 0.05 && math.Abs(float64(v.fadeRadius)-40.0*1.05) > 0.05 {
			t.Fatalf("unexpected fadeRadius=%v (expected halfExt*1.05)", v.fadeRadius)
		}
		switch {
		case v.a > 0.55:
			sawAxis = true
		case v.a > 0.25:
			sawMajor = true
		case v.a > 0.10:
			sawMinor = true
		}
	}
	if !sawMinor || !sawMajor || !sawAxis {
		t.Fatalf("grid missing contrast tiers: minor=%v major=%v axis=%v", sawMinor, sawMajor, sawAxis)
	}
}

func TestSampleCrispSurfaceMaterialCADPrimerAndOverrides(t *testing.T) {
	t.Parallel()

	bbox := math3d.BBox3{
		Min: math3d.Vec3{X: 0, Y: -2, Z: -1},
		Max: math3d.Vec3{X: 10, Y: 2, Z: 1},
	}
	pos := math3d.Vec3{X: 5, Y: 0, Z: 0.5}
	nrm := math3d.Vec3{X: 0, Y: 0, Z: 1}

	const (
		wantR     = float32(184.0 / 255.0)
		wantG     = float32(192.0 / 255.0)
		wantB     = float32(202.0 / 255.0)
		wantMet   = float32(0.05)
		wantRough = float32(0.62)
	)

	cases := []struct {
		name string
		liv  *livery.LiverySpec
		comp string
	}{
		{name: "nil_fuselage", liv: nil, comp: "fuselage"},
		{name: "nil_nose", liv: nil, comp: "fuselage"},
		{name: "base_scheme_cad_primer", liv: &livery.LiverySpec{ID: "custom", BaseScheme: "cad_primer"}, comp: "fuselage"},
		{name: "base_scheme_blank", liv: &livery.LiverySpec{ID: "custom", BaseScheme: "blank"}, comp: "main_wing"},
		{
			name: "explicit_cad_primer_gray",
			liv: &livery.LiverySpec{
				ID:                 "studio",
				ComponentMaterials: map[string]string{"fuselage": "cad_primer_gray"},
			},
			comp: "fuselage",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := pos
			if tc.name == "nil_nose" {
				p = math3d.Vec3{X: 0.5, Y: 0, Z: 0.2}
			}
			r, g, b, met, rough := sampleCrispSurfaceMaterial(tc.liv, tc.comp, p, nrm, bbox, false)
			if math.Abs(float64(r-wantR)) > 1e-4 || math.Abs(float64(g-wantG)) > 1e-4 || math.Abs(float64(b-wantB)) > 1e-4 {
				t.Errorf("albedo = (%v, %v, %v), want (%v, %v, %v)", r, g, b, wantR, wantG, wantB)
			}
			if met != wantMet || rough != wantRough {
				t.Errorf("PBR = (met=%v, rough=%v), want (%v, %v)", met, rough, wantMet, wantRough)
			}
		})
	}

	// Explicit metallic override on a cad_primer base scheme must be respected.
	metalLiv := &livery.LiverySpec{
		ID:                 "cad_primer",
		BaseScheme:         "cad_primer",
		ComponentMaterials: map[string]string{"fuselage": "al_2024_polished"},
	}
	if isBlankLivery(metalLiv) {
		t.Fatalf("isBlankLivery returned true when explicit ComponentMaterials override is present")
	}
	_, _, _, met, rough := sampleCrispSurfaceMaterial(metalLiv, "fuselage", pos, nrm, bbox, false)
	if met < 0.85 || rough > 0.25 {
		t.Errorf("explicit metallic override got met=%v rough=%v, want polished aluminum (~0.92, ~0.18)", met, rough)
	}
}

func TestCADModePureUniformColorZeroDecalsEvenWithLiveryOverrides(t *testing.T) {
	t.Parallel()

	// Build a fuselage spanning X=[0..10] with triangles at nose (<0.13), mid (0.50), and tail (>0.88).
	mb := &scene.MeshBuffer{
		Positions: []float32{
			0.2, 0.0, 0.0, 0.8, 1.0, 0.0, 0.5, 0.5, 1.0, // nose
			4.5, 0.0, 0.0, 5.5, 1.0, 0.0, 5.0, 0.5, 1.0, // mid
			9.2, 0.0, 0.0, 9.8, 1.0, 0.0, 9.5, 0.5, 1.0, // tail
		},
		Indices:     []uint32{0, 1, 2, 3, 4, 5, 6, 7, 8},
		ComponentID: []uint32{1, 1, 1},
		PanelID:     []uint32{1, 2, 3},
	}
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(42.0)

	liv := &livery.LiverySpec{
		ID:         "nasa_flight_test",
		BaseScheme: "custom",
		ComponentMaterials: map[string]string{
			"fuselage": "cad_primer_gray",
			"radome":   "quartz_radome",
			"aft_deck": "ti_6al_4v_raw",
		},
		Decals: []livery.DecalSpec{
			{
				ID:        "stripe",
				Kind:      livery.DecalAirlineStripe,
				Surface:   livery.SurfaceFuselageSide,
				AnchorCAD: math3d.Vec3{X: 5, Y: 0, Z: 0},
				SizeM:     [2]float64{6, 0.5},
				Tint:      color.RGBA{R: 20, G: 80, B: 200, A: 255},
				Opacity:   1.0,
			},
		},
	}
	sc := &scene.Scene{
		Primary:   mb,
		CompNames: map[uint32]string{1: "fuselage"},
		Livery:    liv,
	}

	wantR, wantG, wantB := cadSolidPartColor(1, "fuselage")
	for _, mode := range []ViewportShadingMode{ShadingCADWithEdges, ShadingCAD} {
		geom := buildSceneGeometryWithMode(sc, swrast.Options{Shading: swrast.ShadingMatte}, mode)
		if geom.decalUBO.count != 0 || len(geom.decalAtlasRGBA) != 0 {
			t.Fatalf("mode %v: CAD mode must never build/upload GPU decals (count=%d, atlas=%d)", mode, geom.decalUBO.count, len(geom.decalAtlasRGBA))
		}
		if len(geom.opaqueVerts) != 9 {
			t.Fatalf("mode %v: expected 9 opaque verts, got %d", mode, len(geom.opaqueVerts))
		}
		for i, v := range geom.opaqueVerts {
			if math.Abs(float64(v.r-wantR)) > 1e-5 || math.Abs(float64(v.g-wantG)) > 1e-5 || math.Abs(float64(v.b-wantB)) > 1e-5 {
				t.Fatalf("mode %v vert %d (x=%.2f): got RGB=(%.4f,%.4f,%.4f), want uniform CAD solid (%.4f,%.4f,%.4f)",
					mode, i, v.px, v.r, v.g, v.b, wantR, wantG, wantB)
			}
		}
	}
}

func TestCADSolidPartColorDistinctAcrossSameRoleInstances(t *testing.T) {
	t.Parallel()

	f1r, f1g, f1b := cadSolidPartColor(1, "fuselage")
	f2r, f2g, f2b := cadSolidPartColor(2, "fuselage_2")
	f3r, f3g, f3b := cadSolidPartColor(3, "fuselage_3")
	if [3]float32{f1r, f1g, f1b} == [3]float32{f2r, f2g, f2b} ||
		[3]float32{f2r, f2g, f2b} == [3]float32{f3r, f3g, f3b} ||
		[3]float32{f1r, f1g, f1b} == [3]float32{f3r, f3g, f3b} {
		t.Fatalf("fuselage instances must have distinct CATIA colors: f1=(%.2f,%.2f,%.2f) f2=(%.2f,%.2f,%.2f) f3=(%.2f,%.2f,%.2f)",
			f1r, f1g, f1b, f2r, f2g, f2b, f3r, f3g, f3b)
	}

	w1r, w1g, w1b := cadSolidPartColor(2, "main_wing")
	w2r, w2g, w2b := cadSolidPartColor(3, "wing_2")
	if [3]float32{w1r, w1g, w1b} == [3]float32{w2r, w2g, w2b} {
		t.Fatalf("wing instances must have distinct CATIA colors: w1=(%.2f,%.2f,%.2f) w2=(%.2f,%.2f,%.2f)",
			w1r, w1g, w1b, w2r, w2g, w2b)
	}
}

func TestMultiPartSelectionHighlightsPrimaryAndHardwareSimultaneously(t *testing.T) {
	t.Parallel()

	primary := &scene.MeshBuffer{}
	primary.AppendBox(math3d.Vec3{X: 0, Y: 0, Z: 0}, 1, 1, 1, 1)
	primary.AppendBox(math3d.Vec3{X: 3, Y: 0, Z: 0}, 1, 1, 1, 2)
	primary.AppendBox(math3d.Vec3{X: 6, Y: 0, Z: 0}, 1, 1, 1, 3)
	primary.ComputeBBox()
	primary.ComputeSmoothNormals(42.0)

	hwMesh := &scene.MeshBuffer{}
	hwMesh.AppendBox(math3d.Vec3{X: 0, Y: 2, Z: 0}, 0.5, 0.5, 0.5, 1001)
	hwMesh.ComputeBBox()
	hwMesh.ComputeSmoothNormals(42.0)

	sc := &scene.Scene{
		Primary: primary,
		HardwareParts: []scene.MovingPartMesh{
			{Mesh: hwMesh, Role: "hw_pod", External: true},
		},
		CompNames:     map[uint32]string{1: "fuselage", 2: "main_wing", 3: "hstab"},
		SelectedComp:  1,
		SelectedComps: map[uint32]bool{1: true, 3: true, 1001: true},
	}

	geom := buildSceneGeometryWithMode(sc, swrast.Options{Shading: swrast.ShadingMatte}, ShadingCADWithEdges)

	highlighted := make(map[uint32]bool)
	unhighlighted := make(map[uint32]bool)
	for _, v := range geom.opaqueVerts {
		compID := v.pickID >> 16
		if v.rStr > 1.0 && v.rr > 0.9 && v.rg > 0.4 && v.rg < 0.55 && v.rb < 0.15 {
			highlighted[compID] = true
		} else {
			unhighlighted[compID] = true
		}
	}
	for _, wantSel := range []uint32{1, 3, 1001} {
		if !highlighted[wantSel] {
			t.Fatalf("expected compID %d to have theme-accent orange (#F97316) selection highlight", wantSel)
		}
	}
	if highlighted[2] || !unhighlighted[2] {
		t.Fatalf("unselected compID 2 must not be highlighted (highlighted=%v, unhighlighted=%v)", highlighted[2], unhighlighted[2])
	}
	if geom.selLineStart >= len(geom.overlayLines) {
		t.Fatalf("expected wide selection crease lines in overlayLines[selLineStart:] (selLineStart=%d, total=%d)", geom.selLineStart, len(geom.overlayLines))
	}
}

func TestMeshFragSelectionRimZeroAmberWashoutAndSPIRVUpToDate(t *testing.T) {
	t.Parallel()

	srcPath := filepath.Join("shaders", "mesh.frag")
	spvPath := filepath.Join("shaders", "mesh.frag.spv")

	srcBytes, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatalf("read %s: %v", srcPath, err)
	}
	src := string(srcBytes)

	// Zero amber/yellow selection tint constants anywhere in mesh.frag.
	for _, forbidden := range []string{
		"vec3(0.961, 0.620, 0.043)",
		"vec3(0.980, 0.800, 0.082)",
		"mix(col, gold",
		"abs(V.z) > 0.98",
	} {
		if strings.Contains(src, forbidden) {
			t.Fatalf("%s must not contain forbidden pattern %q", srcPath, forbidden)
		}
	}

	// Ensure applySelectionRim applies crisp grazing silhouette/crease highlight without
	// interior washout, and applyCADSilhouetteContour gates on fwidth(ndotv) so concave
	// interiors never flood-fill pitch-black.
	for _, required := range []string{
		"vec3 applySelectionRim(",
		"if (!isSelAccent && vRim.a > 0.001)",
		"vec3 applyCADSilhouetteContour(",
		"float silGate = smoothstep(",
		"vec3 rawRight = vec3(pc.mvp[0][0], pc.mvp[1][0], pc.mvp[2][0]);",
		"float iKey  = 0.5 + 0.5 * dot(N, lKey);",
	} {
		if !strings.Contains(src, required) {
			t.Fatalf("%s missing required guard %q", srcPath, required)
		}
	}

	spvBytes, err := os.ReadFile(spvPath)
	if err != nil {
		t.Fatalf("read %s: %v", spvPath, err)
	}
	if len(spvBytes) < 20 || len(spvBytes)%4 != 0 {
		t.Fatalf("%s invalid SPIR-V length: %d", spvPath, len(spvBytes))
	}
	wantMagic := []byte{0x03, 0x02, 0x23, 0x07}
	if !bytes.Equal(spvBytes[:4], wantMagic) {
		t.Fatalf("%s invalid SPIR-V magic %x, want %x", spvPath, spvBytes[:4], wantMagic)
	}

	if glslang, err := exec.LookPath("glslangValidator"); err == nil {
		outPath := filepath.Join(t.TempDir(), "mesh.frag.spv")
		cmd := exec.Command(glslang, "-V", srcPath, "-o", outPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("glslangValidator failed: %v\n%s", err, string(out))
		}
		compiled, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatalf("read compiled SPIR-V: %v", err)
		}
		if !bytes.Equal(compiled, spvBytes) {
			t.Fatalf("%s is out of date with %s (compiled %d bytes != checked-in %d bytes)", spvPath, srcPath, len(compiled), len(spvBytes))
		}
	}
}

func TestBgFragSPIRVUpToDateAndBlurredBackdropAlias(t *testing.T) {
	t.Parallel()

	srcPath := filepath.Join("shaders", "bg.frag")
	spvPath := filepath.Join("shaders", "bg.frag.spv")
	spvBytes, err := os.ReadFile(spvPath)
	if err != nil {
		t.Fatalf("read %s: %v", spvPath, err)
	}
	wantMagic := []byte{0x03, 0x02, 0x23, 0x07}
	if len(spvBytes) < 20 || len(spvBytes)%4 != 0 || !bytes.Equal(spvBytes[:4], wantMagic) {
		t.Fatalf("%s invalid SPIR-V header/length (%d bytes)", spvPath, len(spvBytes))
	}
	if glslang, err := exec.LookPath("glslangValidator"); err == nil {
		outPath := filepath.Join(t.TempDir(), "bg.frag.spv")
		cmd := exec.Command(glslang, "-V", srcPath, "-o", outPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("glslangValidator failed: %v\n%s", err, string(out))
		}
		compiled, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatalf("read compiled SPIR-V: %v", err)
		}
		if !bytes.Equal(compiled, spvBytes) {
			t.Fatalf("%s is out of date with %s (compiled %d bytes != checked-in %d bytes)", spvPath, srcPath, len(compiled), len(spvBytes))
		}
	}

	src := image.NewRGBA(image.Rect(0, 0, 64, 32))
	blur := BlurredBackdropImage(src)
	if blur == nil || blur.Bounds().Dx() != 16 || blur.Bounds().Dy() != 8 {
		t.Fatalf("gpuvk.BlurredBackdropImage bounds = %v, want 16x8", blur)
	}
}

func TestRenderThemeToggleMatchesFreshRebuild(t *testing.T) {
	if !Available() {
		t.Skip("Vulkan unavailable")
	}
	rFast, err := New()
	if err != nil {
		t.Fatalf("New rFast: %v", err)
	}
	defer rFast.Close()

	rFresh, err := New()
	if err != nil {
		t.Fatalf("New rFresh: %v", err)
	}
	defer rFresh.Close()

	sc := buildBenchScene32k()
	opts := swrast.Options{
		Width:     320,
		Height:    200,
		Camera:    camera.DefaultIso(),
		Shading:   swrast.ShadingMatte,
		DarkTheme: true,
	}
	if _, err := rFast.Render(nil, sc, opts, 1); err != nil {
		t.Fatalf("rFast warmup dark: %v", err)
	}

	// Fast theme toggle to TechnicalDaylight must match a fresh full build pixel-for-pixel.
	opts.DarkTheme = false
	fastLight, err := rFast.Render(nil, sc, opts, 1)
	if err != nil {
		t.Fatalf("rFast toggle light: %v", err)
	}
	freshLight, err := rFresh.Render(nil, sc, opts, 1)
	if err != nil {
		t.Fatalf("rFresh light: %v", err)
	}
	if !bytes.Equal(fastLight.Pix, freshLight.Pix) {
		t.Fatalf("fast theme toggle to Daylight diverged from fresh rebuild")
	}

	// Toggle back to PrecisionDark and verify byte-exact parity.
	opts.DarkTheme = true
	fastDark, err := rFast.Render(nil, sc, opts, 1)
	if err != nil {
		t.Fatalf("rFast toggle dark: %v", err)
	}
	freshDark, err := rFresh.Render(nil, sc, opts, 2)
	if err != nil {
		t.Fatalf("rFresh dark: %v", err)
	}
	if !bytes.Equal(fastDark.Pix, freshDark.Pix) {
		t.Fatalf("fast theme toggle back to Dark diverged from fresh rebuild")
	}
}
