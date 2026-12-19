package components

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestLiveHUDTickerClampingAndPause(t *testing.T) {
	tk := NewLiveHUDTicker(math.NaN())
	if tk.Hz() != defaultLiveHUDHz {
		t.Fatalf("NaN Hz = %v, want %v", tk.Hz(), defaultLiveHUDHz)
	}
	tk.SetHz(500)
	if tk.Hz() != maxLiveHUDHz {
		t.Fatalf("high Hz = %v, want %v", tk.Hz(), maxLiveHUDHz)
	}
	tk.SetHz(0.2)
	if tk.Hz() != minLiveHUDHz {
		t.Fatalf("low Hz = %v, want %v", tk.Hz(), minLiveHUDHz)
	}

	tk.SetHz(10) // 100ms
	var ops op.Ops
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	gtx := layout.Context{Ops: &ops, Now: base}

	n1, ok := tk.Schedule(gtx)
	if !ok || !n1.Equal(base.Add(100*time.Millisecond)) {
		t.Fatalf("first schedule = (%v, %v), want %v", n1, ok, base.Add(100*time.Millisecond))
	}
	// Backwards clock jitter must still advance monotonically.
	gtx.Now = base.Add(-50 * time.Millisecond)
	n2, ok := tk.Schedule(gtx)
	if !ok || !n2.After(n1) {
		t.Fatalf("monotonic schedule failed: n1=%v n2=%v ok=%v", n1, n2, ok)
	}

	tk.SetPaused(true)
	if _, ok := tk.Schedule(gtx); ok {
		t.Fatal("paused ticker should not schedule invalidation")
	}
	if tk.Ticks() != 2 {
		t.Fatalf("Ticks() = %d, want 2", tk.Ticks())
	}
}

type mockLiveHUDWindow struct {
	rates []float64
}

func (m *mockLiveHUDWindow) SetLiveHUDRate(hz float64) {
	m.rates = append(m.rates, hz)
}

func TestLiveHUDTickerAttachWindow(t *testing.T) {
	tk := NewLiveHUDTicker(15)
	win := &mockLiveHUDWindow{}
	tk.AttachWindow(win)
	tk.SetHz(30)
	tk.SetPaused(true)
	tk.SetPaused(false)
	want := []float64{15, 30, 0, 30}
	if len(win.rates) != len(want) {
		t.Fatalf("SetLiveHUDRate calls = %v, want %v", win.rates, want)
	}
	for i := range want {
		if win.rates[i] != want[i] {
			t.Fatalf("rate[%d] = %v, want %v", i, win.rates[i], want[i])
		}
	}
}

func TestFrameTimerStatsAndCompactFormat(t *testing.T) {
	var ft FrameTimer
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ft.Record(base)
	for i := 1; i <= 100; i++ {
		ft.Record(base.Add(time.Duration(i) * 16 * time.Millisecond))
	}
	st := ft.Stats()
	if st.Samples != 100 {
		t.Fatalf("Samples = %d, want 100", st.Samples)
	}
	if math.Abs(st.FPS-62.5) > 0.5 || math.Abs(st.P50Ms-16.0) > 0.2 || math.Abs(st.P99Ms-16.0) > 0.2 {
		t.Fatalf("unexpected FrameStats: %+v", st)
	}
	var buf [64]byte
	s := string(ft.AppendCompact(buf[:0]))
	if !strings.Contains(s, "FPS | p50 16.0ms | p99 16.0ms") {
		t.Fatalf("unexpected formatted HUD text: %q", s)
	}
}

func TestTabularFPSOverlayHeadlessLayout(t *testing.T) {
	th := theme.New()
	ov := NewTabularFPSOverlay(10)
	var ops op.Ops
	var router input.Router
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(320, 48)},
	}
	dims := ov.Layout(gtx, th)
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		t.Fatalf("expected non-zero overlay dims, got %+v", dims)
	}
	if ov.Ticker.Ticks() != 1 {
		t.Fatalf("expected 1 scheduled tick, got %d", ov.Ticker.Ticks())
	}
}

func TestCachedOpPanelHitMissAndInvalidation(t *testing.T) {
	th := theme.New()
	var cache CachedOpPanel
	var ops op.Ops
	var router input.Router
	builds := 0
	build := func(gtx layout.Context) layout.Dimensions {
		builds++
		return Label(th, "Static Inspector Row").Layout(gtx, th)
	}

	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(240, 32)),
	}
	k1 := OpCacheKey{Version: 1, Size: image.Pt(240, 32), ThemeID: 1}
	d1 := cache.Layout(gtx, k1, build)
	ops.Reset()
	d2 := cache.Layout(gtx, k1, build)
	if builds != 1 || d1 != d2 {
		t.Fatalf("expected cache hit: builds=%d d1=%+v d2=%+v", builds, d1, d2)
	}
	hits, misses := cache.Stats()
	if hits != 1 || misses != 1 {
		t.Fatalf("Stats() = (%d, %d), want (1, 1)", hits, misses)
	}

	// Version bump triggers rebuild.
	ops.Reset()
	k2 := OpCacheKey{Version: 2, Size: image.Pt(240, 32), ThemeID: 1}
	cache.Layout(gtx, k2, build)
	if builds != 2 {
		t.Fatalf("expected rebuild on version change, builds=%d", builds)
	}

	// Explicit Invalidate triggers rebuild even with same key.
	cache.Invalidate()
	ops.Reset()
	cache.Layout(gtx, k2, build)
	if builds != 3 {
		t.Fatalf("expected rebuild after Invalidate, builds=%d", builds)
	}
}

func TestGlassSurfaceAllSevenStyles(t *testing.T) {
	styles := AllGlassStyles()
	if len(styles) != 7 {
		t.Fatalf("AllGlassStyles() = %d, want 7", len(styles))
	}
	th := theme.New()
	backdrop := image.NewRGBA(image.Rect(0, 0, 128, 64))
	var ops op.Ops
	var router input.Router
	for i, st := range styles {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(120, 40)),
		}
		dims := GlassSurface(gtx, th, GlassOpts{
			UseStyle:         true,
			Style:            st,
			BackdropLuma:     0.25,
			BackdropImg:      backdrop,
			BackdropVersion:  uint64(i + 1),
			BackdropFullSize: image.Pt(128, 64),
			NoShadow:         true,
		}, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(120, 40)}
		})
		if dims.Size != image.Pt(120, 40) {
			t.Fatalf("style %v dims = %v, want 120x40", st, dims.Size)
		}
	}
}

func BenchmarkLiveHUDTick(b *testing.B) {
	var ft FrameTimer
	tk := NewLiveHUDTicker(10)
	var ops op.Ops
	var buf [64]byte
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	// Warm ring buffer.
	for i := range frameTimerCap {
		ft.Record(now.Add(time.Duration(i) * 16 * time.Millisecond))
	}
	now = now.Add(time.Duration(frameTimerCap) * 16 * time.Millisecond)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ops.Reset()
		now = now.Add(16 * time.Millisecond)
		ft.Record(now)
		_ = ft.AppendCompact(buf[:0])
		tk.Schedule(layout.Context{Ops: &ops, Now: now})
	}
}

func BenchmarkCachedOpPanelReplay(b *testing.B) {
	th := theme.New()
	var cache CachedOpPanel
	var ops op.Ops
	var router input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(320, 480)),
	}
	key := OpCacheKey{Version: 1, Size: image.Pt(320, 480), ThemeID: 1}
	build := func(gtx layout.Context) layout.Dimensions {
		for range 12 {
			Label(th, "Parametric Property Row: 123.45 mm").Layout(gtx, th)
		}
		return layout.Dimensions{Size: image.Pt(320, 480)}
	}
	// Warm cache.
	cache.Layout(gtx, key, build)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ops.Reset()
		cache.Layout(gtx, key, build)
	}
}
