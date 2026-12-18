package gpuvk

import (
	"image"
	"image/color"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func TestVulkanVRAMResizeThemeNoLeak(t *testing.T) {
	if !Available() {
		t.Skip("Vulkan unavailable")
	}
	r, err := New()
	if err != nil {
		t.Fatalf("gpuvk.New: %v", err)
	}
	defer r.Close()

	sc := buildBenchScene32k()
	cam := camera.DefaultIso()

	resolutions := [][2]int{
		{1920, 1080},
		{2560, 1440},
		{3840, 2160},
	}

	// Measure steady-state VRAM footprint at each target resolution.
	for _, res := range resolutions {
		w, h := res[0], res[1]
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		opts := swrast.Options{
			Width:       w,
			Height:      h,
			Camera:      cam,
			Shading:     swrast.ShadingMatte,
			DarkTheme:   true,
			ShowTriad:   true,
			ShowMarkers: true,
		}
		if _, err := r.Render(dst, sc, opts, 1); err != nil {
			t.Fatalf("Render %dx%d: %v", w, h, err)
		}
		st := r.MemoryStats()
		if st.DeviceLocalBytes == 0 || st.RenderTargetBytes == 0 || st.VBOBytes == 0 {
			t.Fatalf("expected non-zero Vulkan memory stats at %dx%d, got %+v", w, h, st)
		}
		t.Logf("%dx%d: vram=%.2f MB total=%.2f MB rt=%.2f MB vbo=%.2f MB readback=%.2f MB allocs=%d",
			w, h,
			float64(st.DeviceLocalBytes)/(1024*1024),
			float64(st.TotalAllocatedBytes)/(1024*1024),
			float64(st.RenderTargetBytes)/(1024*1024),
			float64(st.VBOBytes)/(1024*1024),
			float64(st.ReadbackBytes)/(1024*1024),
			st.ActiveAllocations,
		)
	}

	// Establish baseline at 4K after peak readback buffer is allocated.
	dst4K := image.NewRGBA(image.Rect(0, 0, 3840, 2160))
	dst1080 := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	dst1440 := image.NewRGBA(image.Rect(0, 0, 2560, 1440))
	opts := swrast.Options{
		Width:       3840,
		Height:      2160,
		Camera:      cam,
		Shading:     swrast.ShadingMatte,
		DarkTheme:   true,
		ShowTriad:   true,
		ShowMarkers: true,
	}
	if _, err := r.Render(dst4K, sc, opts, 1); err != nil {
		t.Fatalf("baseline 4K Render: %v", err)
	}
	baseline := r.MemoryStats()

	// Run 50x resize + theme toggle cycles and verify zero VRAM or allocation leaks.
	cycleRes := []struct {
		w, h int
		dst  *image.RGBA
	}{
		{1920, 1080, dst1080},
		{2560, 1440, dst1440},
		{3840, 2160, dst4K},
	}
	for i := 0; i < 50; i++ {
		c := cycleRes[i%len(cycleRes)]
		opts.Width = c.w
		opts.Height = c.h
		opts.DarkTheme = (i % 2) == 0
		opts.Camera.YawRad = cam.YawRad + float64(i)*0.02
		if _, err := r.Render(c.dst, sc, opts, 1); err != nil {
			t.Fatalf("cycle %d (%dx%d dark=%v): %v", i, c.w, c.h, opts.DarkTheme, err)
		}
	}

	// Return to 4K Dark and compare exact Vulkan allocations against baseline.
	opts.Width = 3840
	opts.Height = 2160
	opts.DarkTheme = true
	if _, err := r.Render(dst4K, sc, opts, 1); err != nil {
		t.Fatalf("post-cycle 4K Render: %v", err)
	}
	after := r.MemoryStats()
	if after.DeviceLocalBytes != baseline.DeviceLocalBytes ||
		after.TotalAllocatedBytes != baseline.TotalAllocatedBytes ||
		after.ActiveAllocations != baseline.ActiveAllocations {
		t.Fatalf("Vulkan VRAM leak detected across 50 resize/theme cycles:\n  before=%+v\n  after =%+v", baseline, after)
	}

	// Verify lazy pick targets also have zero leaks across resize cycles.
	_, _ = r.PickAt(1920, 1080)
	afterPick := r.MemoryStats()
	if afterPick.DeviceLocalBytes <= after.DeviceLocalBytes {
		t.Fatalf("expected PickAt to lazily allocate pick targets: before=%d after=%d", after.DeviceLocalBytes, afterPick.DeviceLocalBytes)
	}
	opts.Width = 1920
	opts.Height = 1080
	if _, err := r.Render(dst1080, sc, opts, 1); err != nil {
		t.Fatalf("post-pick resize Render: %v", err)
	}
	opts.Width = 3840
	opts.Height = 2160
	if _, err := r.Render(dst4K, sc, opts, 1); err != nil {
		t.Fatalf("post-pick 4K Render: %v", err)
	}
	afterPickResize := r.MemoryStats()
	if afterPickResize.DeviceLocalBytes != baseline.DeviceLocalBytes ||
		afterPickResize.RenderTargetBytes != baseline.RenderTargetBytes {
		t.Fatalf("pick target VRAM leak across resize:\n  baseline=%+v\n  after   =%+v", baseline, afterPickResize)
	}
	// Repeating PickAt + resize must reuse the 4KB pickReadbackBuf without growing allocations.
	for i := 0; i < 5; i++ {
		_, _ = r.PickAt(1920, 1080)
		opts.Width, opts.Height = 1920, 1080
		if _, err := r.Render(dst1080, sc, opts, 1); err != nil {
			t.Fatalf("repeat pick resize %d: %v", i, err)
		}
		opts.Width, opts.Height = 3840, 2160
		if _, err := r.Render(dst4K, sc, opts, 1); err != nil {
			t.Fatalf("repeat pick 4K %d: %v", i, err)
		}
	}
	afterRepeat := r.MemoryStats()
	if afterRepeat.TotalAllocatedBytes != afterPickResize.TotalAllocatedBytes ||
		afterRepeat.ActiveAllocations != afterPickResize.ActiveAllocations {
		t.Fatalf("pick cycle allocation growth:\n  first =%+v\n  repeat=%+v", afterPickResize, afterRepeat)
	}

	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	closed := r.MemoryStats()
	if closed.TotalAllocatedBytes != 0 || closed.ActiveAllocations != 0 {
		t.Fatalf("expected 0 allocations after Close, got %+v", closed)
	}
}

func benchVulkanVRAMAtResolution(b *testing.B, w, h, scale int) {
	if !Available() {
		b.Skip("Vulkan unavailable")
	}
	sc := buildBenchScene32k()
	cam := camera.DefaultIso()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	specs := benchOrbitSpecsScaled(w, h, scale)
	frostedRects := make([]image.Rectangle, 0, 2)
	reqs := make([]swrast.LiquidLensRequest, len(specs))
	regularTint := color.NRGBA{R: 18, G: 20, B: 27, A: 173}
	clearTint := color.NRGBA{R: 22, G: 24, B: 30, A: 118}
	fullSz := image.Pt(w, h)
	for i, sp := range specs {
		tint := regularTint
		if sp.clear {
			tint = clearTint
		} else {
			frostedRects = append(frostedRects, image.Rectangle{Min: sp.origin, Max: sp.origin.Add(sp.size)})
		}
		reqs[i] = swrast.LiquidLensRequest{
			FullSize: fullSz,
			Origin:   sp.origin,
			Size:     sp.size,
			Params:   swrast.DefaultLiquidLensParams(true, sp.clear, tint, sp.radius),
			Clear:    sp.clear,
		}
	}

	r, err := New()
	if err != nil {
		b.Fatalf("gpuvk.New: %v", err)
	}
	defer r.Close()

	opts := swrast.Options{
		Width:       w,
		Height:      h,
		Camera:      cam,
		Shading:     swrast.ShadingMatte,
		DarkTheme:   true,
		ShowTriad:   true,
		ShowMarkers: true,
	}
	var blurCache swrast.BackdropBlurCache
	var lensCache swrast.LiquidLensCache
	if _, err := r.Render(dst, sc, opts, 1); err != nil {
		b.Fatalf("Render: %v", err)
	}
	frosted := blurCache.GetLightFrostedForRects(dst, 1, frostedRects)
	for j, sp := range specs {
		if sp.clear {
			reqs[j].Backdrop = dst
		} else {
			reqs[j].Backdrop = frosted
		}
	}
	lensCache.GetBatch(1, reqs)

	st := r.MemoryStats()
	vramMB := float64(st.DeviceLocalBytes) / (1024 * 1024)
	totalMB := float64(st.TotalAllocatedBytes) / (1024 * 1024)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.MemoryStats()
	}
	b.StopTimer()
	b.ReportMetric(vramMB, "vram_mb")
	b.ReportMetric(totalMB, "vk_total_mb")
	if rss := readProcessRSSMB(); rss > 0 {
		b.ReportMetric(rss, "rss_mb")
	}
}

func BenchmarkVulkanVRAMFootprint(b *testing.B) {
	b.Run("1080p", func(b *testing.B) { benchVulkanVRAMAtResolution(b, 1920, 1080, 1) })
	b.Run("1440p", func(b *testing.B) { benchVulkanVRAMAtResolution(b, 2560, 1440, 1) })
	b.Run("4K", func(b *testing.B) { benchVulkanVRAMAtResolution(b, 3840, 2160, 2) })
}
