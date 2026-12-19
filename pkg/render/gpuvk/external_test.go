package gpuvk

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func TestExportedImageValid(t *testing.T) {
	var zero ExportedImage
	if zero.Valid() {
		t.Fatalf("zero ExportedImage must not be Valid")
	}
	img := ExportedImage{VkImage: 1, VkView: 2, VkFormat: 37, VkLayout: 5, Width: 640, Height: 480, Generation: 3}
	if !img.Valid() {
		t.Fatalf("expected ExportedImage to be Valid")
	}
	if img.Size() != image.Pt(640, 480) {
		t.Fatalf("Size() = %v, want (640, 480)", img.Size())
	}
}

func TestRendererNilExportAndRenderGPU(t *testing.T) {
	var r *Renderer
	if exp, ok := r.ExportResolveImage(); ok || exp.Valid() {
		t.Fatalf("nil Renderer.ExportResolveImage = (%+v, %v), want (zero, false)", exp, ok)
	}
	if _, err := r.RenderGPU(nil, swrast.Options{Width: 64, Height: 64}, 1); err != ErrUnavailable {
		t.Fatalf("nil Renderer.RenderGPU err = %v, want ErrUnavailable", err)
	}
}

func TestRendererRenderGPUIfAvailable(t *testing.T) {
	r, err := New()
	if err != nil {
		t.Skipf("Vulkan unavailable in test environment: %v", err)
	}
	defer r.Close()

	// Before first render, ExportResolveImage must report false.
	if _, ok := r.ExportResolveImage(); ok {
		t.Fatalf("expected ExportResolveImage false before first render")
	}

	opts := swrast.Options{Width: 128, Height: 96, DarkTheme: true}
	exp1, err := r.RenderGPU(&scene.Scene{}, opts, 1)
	if err != nil {
		t.Fatalf("RenderGPU frame 1 failed: %v", err)
	}
	if !exp1.Valid() || exp1.Width != 128 || exp1.Height != 96 || exp1.Generation != 1 {
		t.Fatalf("unexpected frame 1 export: %+v", exp1)
	}

	exp2, err := r.RenderGPU(&scene.Scene{}, opts, 1)
	if err != nil {
		t.Fatalf("RenderGPU frame 2 failed: %v", err)
	}
	if exp2.Generation <= exp1.Generation {
		t.Fatalf("expected monotonic generation: frame1=%d frame2=%d", exp1.Generation, exp2.Generation)
	}

	exp3, ok := r.ExportResolveImage()
	if !ok || exp3 != exp2 {
		t.Fatalf("ExportResolveImage = (%+v, %v), want (%+v, true)", exp3, ok, exp2)
	}

	if dm, ok := r.ExportDMABUF(); ok {
		if !dm.Valid() || dm.Width != 128 || dm.Height != 96 || dm.Stride < 128*4 {
			t.Fatalf("invalid ExportDMABUF: %+v", dm)
		}
		if dm2, ok2 := r.ExportDMABUF(); !ok2 || dm2.FD != dm.FD || dm2.ResizeGen != dm.ResizeGen {
			t.Fatalf("expected stable DMABUF FD/ResizeGen without resize: %+v vs %+v", dm, dm2)
		}
	}
}
