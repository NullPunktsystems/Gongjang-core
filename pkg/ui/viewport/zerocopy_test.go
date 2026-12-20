package viewport

import (
	"image"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/NullPunktsystems/santokki/gpu"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/paint"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

type stubExternalBackend struct {
	handle paint.ExternalImageHandle
	valid  bool
}

func (s *stubExternalBackend) DeviceName() string                             { return "stub-gpu" }
func (s *stubExternalBackend) DriverInfo() string                             { return "1.0" }
func (s *stubExternalBackend) StatusLabel() string                            { return "Stub GPU" }
func (s *stubExternalBackend) PathTraceSampleCount() int                      { return 0 }
func (s *stubExternalBackend) ResetPathTraceAccum()                           {}
func (s *stubExternalBackend) SetViewportShadingMode(gpuvk.ViewportShadingMode) {}
func (s *stubExternalBackend) ViewportShadingMode() gpuvk.ViewportShadingMode { return gpuvk.ShadingCADWithEdges }
func (s *stubExternalBackend) Render(dst *image.RGBA, _ *scene.Scene, _ swrast.Options, _ uint64) (*image.RGBA, error) {
	return dst, nil
}
func (s *stubExternalBackend) PickAt(int, int) (uint32, uint32)              { return 0, 0 }
func (s *stubExternalBackend) PickRect(int, int, int, int) ([]uint32, int, int) { return nil, 0, 0 }
func (s *stubExternalBackend) Close() error                                  { return nil }
func (s *stubExternalBackend) ExportExternalHandle() (paint.ExternalImageHandle, bool) {
	return s.handle, s.valid
}

func TestZeroCopyBridgeAllNativeHandleKinds(t *testing.T) {
	size := image.Pt(1280, 720)
	cases := []struct {
		name    string
		handle  paint.ExternalImageHandle
		backend paint.ExternalImageBackend
	}{
		{
			name: "VkImage",
			handle: ExternalHandleFromVulkan(gpuvk.ExportedImage{
				VkImage: 0xdeadbeef01, VkView: 0xdeadbeef02, VkFormat: 37, VkLayout: 5,
				Width: size.X, Height: size.Y, Generation: 1,
			}),
			backend: paint.ExternalBackendVulkan,
		},
		{
			name:    "GLuint",
			handle:  ExternalHandleFromGL(42, size, 2),
			backend: paint.ExternalBackendOpenGL,
		},
		{
			name:    "MTLTexture",
			handle:  ExternalHandleFromMetal(0xfeedface, size, 3),
			backend: paint.ExternalBackendMetal,
		},
		{
			name:    "ID3D11Texture2D",
			handle:  ExternalHandleFromD3D11(0xcafebabe, size, 4),
			backend: paint.ExternalBackendD3D11,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.handle.Valid() {
				t.Fatalf("expected valid handle for %s", tc.name)
			}
			if tc.handle.Backend != tc.backend {
				t.Fatalf("got backend %v, want %v", tc.handle.Backend, tc.backend)
			}

			var released atomic.Int32
			bridge := NewZeroCopyBridge(nil, 7, func(id gpu.ExternalTextureID, _ paint.ExternalImageHandle) {
				if id == 7 {
					released.Add(1)
				}
			})
			defer bridge.Close()

			gen, err := bridge.UpdateExternal(tc.handle, nil)
			if err != nil {
				t.Fatalf("UpdateExternal failed: %v", err)
			}
			if gen == 0 {
				t.Fatalf("expected non-zero generation")
			}
			if !bridge.HasExternal() {
				t.Fatalf("expected HasExternal() == true")
			}
			extH := bridge.ExternalHandle()
			if extH == nil || !extH.Valid() || extH.Backend != tc.backend || extH.Size != size {
				t.Fatalf("ExternalHandle() = %+v, want valid backend=%v size=%v", extH, tc.backend, size)
			}

			var ops op.Ops
			bridge.BeginFrame(1)
			usedExt, ok := bridge.Present(&ops)
			if !ok || !usedExt {
				t.Fatalf("Present = (%v, %v), want (true, true)", usedExt, ok)
			}
			bridge.Close()
			if released.Load() != 1 {
				t.Fatalf("expected onRelease to fire once on Close, got %d", released.Load())
			}
		})
	}
}

func TestZeroCopyBridgeFallbackToImageOp(t *testing.T) {
	bridge := NewZeroCopyBridge(nil, 1, nil)
	defer bridge.Close()

	fb := image.NewRGBA(image.Rect(0, 0, 64, 64))
	// Backend without valid GPU handle must cleanly fall back to paint.ImageOp.
	stub := &stubExternalBackend{valid: false}
	usedZC, _, err := bridge.UpdateFromBackend(stub, fb)
	if err != nil {
		t.Fatalf("UpdateFromBackend fallback error: %v", err)
	}
	if usedZC {
		t.Fatalf("expected usedZeroCopy == false when handle absent")
	}

	var ops op.Ops
	usedExt, ok := bridge.Present(&ops)
	if !ok || usedExt {
		t.Fatalf("Present = (%v, %v), want (false, true)", usedExt, ok)
	}

	// Upgrade to a valid VkImage handle -> switches to zero-copy ExternalImageOp.
	stub.handle = ExternalHandleFromVulkan(gpuvk.ExportedImage{
		VkImage: 0x1001, VkView: 0x1002, VkFormat: 37, VkLayout: 5,
		Width: 64, Height: 64, Generation: 1,
	})
	stub.valid = true
	usedZC, gen, err := bridge.UpdateFromBackend(stub, fb)
	if err != nil || !usedZC || gen == 0 {
		t.Fatalf("UpdateFromBackend zero-copy = (%v, %d, %v), want (true, >0, nil)", usedZC, gen, err)
	}
	ops.Reset()
	usedExt, ok = bridge.PresentScaled(&ops, image.Pt(128, 128))
	if !ok || !usedExt {
		t.Fatalf("PresentScaled = (%v, %v), want (true, true)", usedExt, ok)
	}

	// Drop handle again -> cleanly falls back to paint.ImageOp.
	stub.valid = false
	usedZC, _, err = bridge.UpdateFromBackend(stub, fb)
	if err != nil || usedZC {
		t.Fatalf("UpdateFromBackend drop = (%v, %v), want (false, nil)", usedZC, err)
	}
	ops.Reset()
	usedExt, ok = bridge.Present(&ops)
	if !ok || usedExt {
		t.Fatalf("Present after fallback = (%v, %v), want (false, true)", usedExt, ok)
	}
}

func TestZeroCopyBridgeConcurrentRaceAndClose(t *testing.T) {
	bridge := NewZeroCopyBridge(nil, 3, nil)
	fb := image.NewRGBA(image.Rect(0, 0, 32, 32))
	if err := bridge.UpdateFallback(fb); err != nil {
		t.Fatalf("UpdateFallback: %v", err)
	}

	var wg sync.WaitGroup
	// Render goroutine updating Vulkan handle + signaling fences.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := uint64(1); i <= 200; i++ {
			h := ExternalHandleFromVulkan(gpuvk.ExportedImage{
				VkImage: 0x2000 + i, VkView: 0x3000 + i, VkFormat: 37, VkLayout: 5,
				Width: 1920, Height: 1080, Generation: i,
			})
			_, _ = bridge.UpdateExternal(h, nil)
			bridge.SignalFence(i)
		}
	}()

	// UI goroutine presenting frames concurrently.
	wg.Add(1)
	go func() {
		defer wg.Done()
		var ops op.Ops
		for i := uint64(1); i <= 200; i++ {
			ops.Reset()
			bridge.BeginFrame(i)
			_, _ = bridge.Present(&ops)
		}
	}()

	// Closer goroutine exercising concurrent Close safety.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			_ = bridge.HasExternal()
			_ = bridge.ExternalHandle()
		}
		bridge.Close()
	}()

	wg.Wait()

	// After Close, Present returns (false, false), ExternalHandle is nil, and mutators return ErrBridgeClosed.
	if extH := bridge.ExternalHandle(); extH != nil {
		t.Fatalf("ExternalHandle after Close = %+v, want nil", extH)
	}
	var ops op.Ops
	if usedExt, ok := bridge.Present(&ops); usedExt || ok {
		t.Fatalf("Present after Close = (%v, %v), want (false, false)", usedExt, ok)
	}
	if _, err := bridge.UpdateExternal(ExternalHandleFromGL(1, image.Pt(16, 16), 1), nil); err != ErrBridgeClosed {
		t.Fatalf("UpdateExternal after Close = %v, want ErrBridgeClosed", err)
	}
}

func TestZeroCopyBridgePresentZeroAllocs(t *testing.T) {
	bridge := NewZeroCopyBridge(nil, 1, nil)
	defer bridge.Close()

	h := ExternalHandleFromVulkan(gpuvk.ExportedImage{
		VkImage: 0xabc1, VkView: 0xabc2, VkFormat: 37, VkLayout: 5,
		Width: 1920, Height: 1080, Generation: 1,
	})
	if _, err := bridge.UpdateExternal(h, nil); err != nil {
		t.Fatalf("UpdateExternal: %v", err)
	}

	var ops op.Ops
	// Warm up ops internal buffer once.
	bridge.BeginFrame(1)
	if usedExt, ok := bridge.Present(&ops); !usedExt || !ok {
		t.Fatalf("warm Present = (%v, %v), want (true, true)", usedExt, ok)
	}

	allocs := testing.AllocsPerRun(100, func() {
		ops.Reset()
		bridge.Present(&ops)
	})
	if allocs != 0 {
		t.Fatalf("Present allocated %.2f allocs/frame, want 0", allocs)
	}
}

func TestZeroCopyBridgeDMABUFSRGB(t *testing.T) {
	exp := gpuvk.ExportedDMABUF{
		FD:        42,
		Width:     1920,
		Height:    1080,
		Stride:    1920 * 4,
		Offset:    0,
		FourCC:    0x34324241, // DRM_FORMAT_ABGR8888
		Modifier:  0,
		ResizeGen: 1,
	}
	if h := ExternalHandleFromDMABUF(exp); h.Format != paint.ExternalFormatSRGBA {
		t.Fatalf("ExternalHandleFromDMABUF Format = %v, want ExternalFormatSRGBA", h.Format)
	}

	bridge := NewZeroCopyBridge(nil, 9, nil)
	defer bridge.Close()
	if _, err := bridge.UpdateFromDMABUF(exp, nil); err != nil {
		t.Fatalf("UpdateFromDMABUF: %v", err)
	}
	h := bridge.ExternalHandle()
	if h == nil || h.Format != paint.ExternalFormatSRGBA {
		t.Fatalf("UpdateFromDMABUF handle = %+v, want Format ExternalFormatSRGBA", h)
	}
}

func BenchmarkViewportPresentZeroCopy(b *testing.B) {
	bridge := NewZeroCopyBridge(nil, 1, nil)
	defer bridge.Close()

	h := ExternalHandleFromVulkan(gpuvk.ExportedImage{
		VkImage: 0xdead0001, VkView: 0xdead0002, VkFormat: 37, VkLayout: 5,
		Width: 3840, Height: 2160, Generation: 1,
	})
	if _, err := bridge.UpdateExternal(h, nil); err != nil {
		b.Fatalf("UpdateExternal: %v", err)
	}

	var ops op.Ops
	// Warm up ops buffer before timed loop.
	bridge.BeginFrame(1)
	bridge.Present(&ops)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ops.Reset()
		bridge.Present(&ops)
	}
}
