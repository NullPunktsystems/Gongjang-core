package components

import (
	"image"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/gpu/headless"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func makeBenchViewportRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			off := x * 4
			row[off] = uint8((x * 180) / max(w, 1))
			row[off+1] = uint8((y * 140) / max(h, 1))
			row[off+2] = uint8(50 + ((x ^ y) & 63))
			row[off+3] = 255
		}
	}
	return img
}

type benchSurfaceSpec struct {
	pos   image.Point
	size  image.Point
	rad   unit.Dp
	clear bool
}

func apertureGlassSurfaceSpecs(w, h int) []benchSurfaceSpec {
	sheetH := h - 24
	return []benchSurfaceSpec{
		{pos: image.Pt(w-12-320, 12), size: image.Pt(320, sheetH), rad: unit.Dp(20), clear: false},
		{pos: image.Pt(62, 12), size: image.Pt(240, sheetH), rad: unit.Dp(20), clear: false},
		{pos: image.Pt(12, (h-310)/2), size: image.Pt(42, 310), rad: unit.Dp(999), clear: true},
		{pos: image.Pt((w-420)/2, 10), size: image.Pt(420, 34), rad: unit.Dp(999), clear: true},
		{pos: image.Pt(310, 10), size: image.Pt(180, 34), rad: unit.Dp(999), clear: true},
		{pos: image.Pt(w-340-190, 10), size: image.Pt(190, 34), rad: unit.Dp(999), clear: true},
		{pos: image.Pt(w-340-124, 52), size: image.Pt(116, 134), rad: unit.Dp(12), clear: true},
		{pos: image.Pt(310, h-46), size: image.Pt(150, 34), rad: unit.Dp(999), clear: true},
		{pos: image.Pt((w-408)/2, h-46), size: image.Pt(260, 34), rad: unit.Dp(999), clear: true},
		{pos: image.Pt((w-408)/2+268, h-46), size: image.Pt(140, 34), rad: unit.Dp(999), clear: true},
	}
}

func benchmarkHeadlessGioOrbitGlassFrame(b *testing.B, w, h int) {
	win, err := headless.NewWindow(w, h)
	if err != nil {
		b.Skipf("headless.NewWindow unavailable: %v", err)
	}
	defer win.Release()

	sharp := makeBenchViewportRGBA(w, h)
	var blurCache swrast.BackdropBlurCache
	th := theme.New()
	specs := apertureGlassSurfaceSpecs(w, h)
	fullSz := image.Pt(w, h)
	var router input.Router
	var ops op.Ops

	runFrame := func(ver uint64) {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(fullSz),
		}
		frosted := blurCache.GetLightFrosted(sharp, ver)
		vpOp := paint.NewImageOp(sharp)
		vpOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		for _, sp := range specs {
			off := op.Offset(sp.pos).Push(gtx.Ops)
			sgtx := gtx
			sgtx.Constraints = layout.Exact(sp.size)
			sz := sp.size
			GlassSurface(sgtx, th, GlassOpts{
				Radius:           sp.rad,
				Clear:            sp.clear,
				BackdropImg:      frosted,
				SharpBackdropImg: sharp,
				BackdropVersion:  ver,
				BackdropFullSize: fullSz,
				BackdropOffset:   sp.pos,
			}, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: sz}
			})
			off.Pop()
		}
		if err := win.Frame(&ops); err != nil {
			b.Fatalf("win.Frame: %v", err)
		}
	}

	// Warm double-buffered cache slots (2 frames) before steady-state orbit timing.
	runFrame(1)
	runFrame(2)
	durs := make([]int64, b.N)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		runFrame(uint64(i + 3))
		durs[i] = time.Since(t0).Nanoseconds()
	}
	reportFrameMetrics(b, durs)
}

func BenchmarkHeadlessGioOrbitGlassFrame_900p(b *testing.B) {
	benchmarkHeadlessGioOrbitGlassFrame(b, 1440, 900)
}

func BenchmarkHeadlessGioOrbitGlassFrame_1080p(b *testing.B) {
	benchmarkHeadlessGioOrbitGlassFrame(b, 1920, 1080)
}
