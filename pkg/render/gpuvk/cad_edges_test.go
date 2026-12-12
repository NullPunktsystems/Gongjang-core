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
	for _, mode := range []ViewportShadingMode{ShadingPBR, ShadingPBRWithEdges, ShadingWireframe} {
		r.SetViewportShadingMode(mode)
		if _, err := r.Render(dst, sc, swrast.Options{Camera: cam, DarkTheme: true}, 1); err != nil {
			t.Fatalf("Vulkan render mode %v failed: %v", mode, err)
		}
	}
}
