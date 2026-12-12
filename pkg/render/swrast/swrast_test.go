package swrast_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func TestRenderMalformedMeshZeroSizeAndNaNCameraSafe(t *testing.T) {
	t.Parallel()

	fb := swrast.NewFramebuffer(0, 0)
	if fb.Width != 1 || fb.Height != 1 {
		t.Fatalf("NewFramebuffer(0,0) = %dx%d, want 1x1", fb.Width, fb.Height)
	}

	mesh := &scene.MeshBuffer{
		Positions: []float32{0, 0, 0, float32(math.NaN()), 1, 0, 1, 0, 0},
		Indices:   []uint32{0, 1, 2, 0, 1, 999},
	}
	sc := &scene.Scene{Primary: mesh}
	cam := camera.DefaultIso()
	cam.PitchRad = math.NaN()

	fb2 := swrast.NewFramebuffer(32, 32)
	swrast.Render(fb2, sc, swrast.Options{Camera: cam, DarkTheme: true})
	// Must complete without panicking.
	if c, p := fb2.PickAt(-1, -1); c != 0 || p != 0 {
		t.Fatalf("out-of-bounds PickAt = (%d,%d), want (0,0)", c, p)
	}
}
