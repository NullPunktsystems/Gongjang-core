package charts

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/gpu/headless"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/plot"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func testContext(w, h int) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Constraints: layout.Constraints{Max: image.Pt(w, h)},
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
}

// chartHarness drives LayoutInteractive through a real input.Router.
type chartHarness struct {
	th     *theme.Theme
	router input.Router
	state  State
	spec   plot.PlotSpec
	w, h   int
}

func (hc *chartHarness) frame(events ...event.Event) {
	if len(events) > 0 {
		hc.router.Queue(events...)
	}
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Source:      hc.router.Source(),
		Constraints: layout.Constraints{Max: image.Pt(hc.w, hc.h)},
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
	LayoutInteractive(gtx, hc.th, &hc.state, hc.spec)
	hc.router.Frame(&ops)
}

func TestNiceTicksNegativeAndNarrowRanges(t *testing.T) {
	cases := []struct {
		name    string
		lo, hi  float64
		target  int
		minTick int
	}{
		{"convergence_-66_to_-30_padded", -67.8, -25.7, 5, 4},
		{"convergence_-70_to_-25", -70.0, -25.0, 5, 4},
		{"zero_crossing_-3_to_9", -3.6, 10.44, 5, 4},
		{"small_positive_0_to_1.2", 0.0, 1.2, 5, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ticks := plot.NiceTicks(tc.lo, tc.hi, tc.target)
			if len(ticks) < tc.minTick {
				t.Fatalf("NiceTicks(%.2f, %.2f, %d) = %v, want >= %d ticks", tc.lo, tc.hi, tc.target, ticks, tc.minTick)
			}
			for i := 1; i < len(ticks); i++ {
				if ticks[i] <= ticks[i-1] {
					t.Fatalf("ticks not strictly increasing: %v", ticks)
				}
			}
		})
	}
}

func TestCustomXAxisTickLabels(t *testing.T) {
	stations := []string{"0", "2", "2.5", "13", "3", "4", "4.5", "5", "6", "7", "9"}
	xs := make([]float64, len(stations))
	ys := make([]float64, len(stations))
	for i := range stations {
		xs[i] = float64(i)
		ys[i] = 300.0 + float64(i)*120.0
	}
	spec := plot.PlotSpec{
		Kind:   plot.KindLine,
		Width:  520,
		Height: 240,
		Title:  "Station Total Temperature",
		XAxis:  plot.AxisSpec{Label: "Station", TickLabels: stations},
		YAxis:  plot.AxisSpec{Label: "Tt", Unit: "K"},
		Series: []plot.SeriesData{{Name: "Tt (K)", X: xs, Y: ys}},
	}
	lay := plot.ComputeLayout(spec)
	if len(lay.XTicks) != len(stations) {
		t.Fatalf("expected %d custom X ticks, got %d (%v)", len(stations), len(lay.XTicks), lay.XTicks)
	}
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		if dims := Layout(testContext(520, 240), th, spec); dims.Size != image.Pt(520, 240) {
			t.Errorf("Layout(dark=%v) size = %v, want (520,240)", dark, dims.Size)
		}
	}
}

func TestDistinctSeriesColorsAndOverride(t *testing.T) {
	palette := seriesPalette(theme.New())
	seen := make(map[color.NRGBA]bool)
	for i := range palette {
		c := seriesColor(plot.SeriesData{Name: "S"}, i, palette)
		if seen[c] {
			t.Fatalf("duplicate color %v at series index %d", c, i)
		}
		seen[c] = true
	}
	custom := color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xFF}
	if got := seriesColor(plot.SeriesData{Color: custom}, 0, palette); got != (color.NRGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xFF}) {
		t.Fatalf("explicit series color override failed: got %v", got)
	}
}

func TestLayoutNonPanicAcrossKindsAndSizes(t *testing.T) {
	specs := []plot.PlotSpec{
		{Kind: plot.KindLine, Title: "Empty Spec"},
		{
			Kind:   plot.KindLine,
			Title:  "Constant Series",
			XAxis:  plot.AxisSpec{Label: "Time", Unit: "s"},
			YAxis:  plot.AxisSpec{Label: "Nz", Unit: "g"},
			Series: []plot.SeriesData{{Name: "Nz", X: []float64{0, 1, 2}, Y: []float64{1, 1, 1}}},
		},
		{
			Kind:  plot.KindVn,
			Title: "V-n Envelope",
			Series: []plot.SeriesData{
				{Name: "Pos Limit", X: []float64{0, 100, 410}, Y: []float64{0, 9, 9}},
				{Name: "Neg Limit", X: []float64{0, 100, 410}, Y: []float64{0, -3, -3}},
				{Name: "V_D Limit", X: []float64{410, 410}, Y: []float64{9, -3}},
			},
		},
		{
			Kind:   plot.KindSPlane,
			Title:  "s-Plane",
			Series: []plot.SeriesData{{Name: "Poles", X: []float64{-1.2, -1.2, -0.02}, Y: []float64{2.4, -2.4, 0.1}, Points: true}},
		},
	}
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		for _, sz := range [][2]int{{40, 40}, {160, 120}, {640, 320}} {
			for _, sp := range specs {
				if dims := Layout(testContext(sz[0], sz[1]), th, sp); dims.Size != image.Pt(sz[0], sz[1]) {
					t.Fatalf("Layout(%q, dark=%v, %v) returned %v", sp.Title, dark, sz, dims.Size)
				}
			}
		}
	}
}

func TestMonotonicAndEuclideanSnapping(t *testing.T) {
	palette := seriesPalette(theme.New())
	const headerH = 34

	t.Run("monotonic_multi_series_shared_X", func(t *testing.T) {
		spec := plot.PlotSpec{
			Kind: plot.KindLine, Width: 600, Height: 300,
			XAxis: plot.AxisSpec{Label: "Alpha", Unit: "deg"},
			Series: []plot.SeriesData{
				{Name: "A", X: []float64{-4, 0, 4, 8, 12}, Y: []float64{-0.4, 0.0, 0.44, 0.88, 1.25}},
				{Name: "B", X: []float64{-4, 0, 4, 8, 12}, Y: []float64{-0.2, 0.22, 0.66, 1.10, 1.48}},
			},
		}
		if !isMonotonicChart(spec) {
			t.Fatalf("expected monotonic chart")
		}
		lay := plot.ComputeLayout(spec)
		target := f32.Pt(float32(lay.MapX(4.1, spec.XAxis)), float32(lay.MapY(0.66, spec.YAxis)+headerH))
		snap := snapToData(spec, lay, headerH, palette, target)
		if !snap.Valid || !snap.Monotonic || len(snap.Points) != 2 {
			t.Fatalf("expected 2-point monotonic snap, got %+v", snap)
		}
		if snap.AnchorX != 4 || snap.AnchorY != 0.66 {
			t.Errorf("anchor = (%v, %v), want (4, 0.66)", snap.AnchorX, snap.AnchorY)
		}
	})

	t.Run("non_monotonic_loop_euclidean", func(t *testing.T) {
		spec := plot.PlotSpec{
			Kind: plot.KindLine, Width: 600, Height: 300,
			Series: []plot.SeriesData{
				{Name: "CD", X: []float64{0.045, 0.020, 0.015, 0.022, 0.055}, Y: []float64{-0.4, -0.1, 0.2, 0.6, 1.2}},
			},
		}
		if isMonotonicChart(spec) {
			t.Fatalf("expected non-monotonic detection")
		}
		lay := plot.ComputeLayout(spec)
		target := f32.Pt(float32(lay.MapX(0.022, spec.XAxis)), float32(lay.MapY(0.6, spec.YAxis)+headerH))
		snap := snapToData(spec, lay, headerH, palette, target)
		if !snap.Valid || snap.Monotonic || snap.AnchorX != 0.022 || snap.AnchorY != 0.6 {
			t.Errorf("got %+v, want Euclidean snap at (0.022, 0.6)", snap)
		}
	})

	t.Run("splane_euclidean", func(t *testing.T) {
		spec := plot.PlotSpec{
			Kind: plot.KindSPlane, Width: 600, Height: 300,
			Series: []plot.SeriesData{{Name: "Poles", X: []float64{-2.5, -2.5, -0.05}, Y: []float64{3.1, -3.1, 0.08}, Points: true}},
		}
		if isMonotonicChart(spec) {
			t.Fatalf("expected KindSPlane to use Euclidean snapping")
		}
		lay := plot.ComputeLayout(spec)
		target := f32.Pt(float32(lay.MapX(-2.5, spec.XAxis)), float32(lay.MapY(-3.1, spec.YAxis)+headerH))
		if snap := snapToData(spec, lay, headerH, palette, target); !snap.Valid || snap.AnchorX != -2.5 || snap.AnchorY != -3.1 {
			t.Errorf("expected pole (-2.5, -3.1), got %+v", snap)
		}
	})
}

func lineHarness() *chartHarness {
	return &chartHarness{
		th: theme.New(),
		w:  640,
		h:  320,
		spec: plot.PlotSpec{
			Kind:   plot.KindLine,
			Title:  "CL vs Alpha",
			XAxis:  plot.AxisSpec{Label: "Alpha", Unit: "deg"},
			YAxis:  plot.AxisSpec{Label: "CL"},
			Series: []plot.SeriesData{{Name: "VLM", X: []float64{-4, 0, 4, 8, 12}, Y: []float64{-0.32, 0.08, 0.48, 0.88, 1.20}}},
		},
	}
}

// screenPoint maps data (x, y) to chart-local pixels using the same auto-padded
// Y range LayoutInteractive applies.
func (hc *chartHarness) screenPoint(x, y float64) f32.Point {
	probe := hc.spec
	probe.Width = hc.w
	probe.Height = hc.h - 34 - 26
	autoPadY(&probe)
	lay := plot.ComputeLayout(probe)
	return f32.Pt(float32(lay.MapX(x, probe.XAxis)), float32(lay.MapY(y, probe.YAxis)+34))
}

func TestPointerHoverPinDeltaUnpinAndLeaveCancel(t *testing.T) {
	hc := lineHarness()
	ptA0 := hc.screenPoint(0, 0.08)
	ptA8 := hc.screenPoint(8, 0.88)
	click := func(pos f32.Point, btn pointer.Buttons) []event.Event {
		return []event.Event{
			pointer.Event{Kind: pointer.Press, Buttons: btn, Position: pos},
			pointer.Event{Kind: pointer.Release, Buttons: btn, Position: pos},
		}
	}

	hc.frame()
	hc.frame(pointer.Event{Kind: pointer.Move, Position: ptA0})
	hovering, hSnap, pinned, _ := hc.state.Snapshot()
	if !hovering || !hSnap.Valid || hSnap.AnchorX != 0 || pinned {
		t.Fatalf("after Move(ptA0): hovering=%v snap=%+v pinned=%v", hovering, hSnap, pinned)
	}

	hc.frame(click(ptA0, pointer.ButtonPrimary)...)
	_, _, pinned, pSnap := hc.state.Snapshot()
	if !pinned || pSnap.AnchorX != 0 || pSnap.AnchorY != 0.08 {
		t.Fatalf("after click(ptA0): pinned=%v pin=%+v, want (0, 0.08)", pinned, pSnap)
	}

	hc.frame(pointer.Event{Kind: pointer.Move, Position: ptA8})
	hovering, hSnap, pinned, pSnap = hc.state.Snapshot()
	if !hovering || !pinned || hSnap.AnchorX != 8 {
		t.Fatalf("after Move(ptA8): hovering=%v pinned=%v hover=%+v", hovering, pinned, hSnap)
	}
	delta := ComputeDelta(pSnap, hSnap)
	if !delta.Valid || math.Abs(delta.DX-8) > 1e-6 || math.Abs(delta.DY-0.80) > 1e-6 {
		t.Fatalf("delta = %+v, want DX=8 DY=0.80", delta)
	}
	if !delta.HasSlope || math.Abs(delta.Slope-0.10) > 1e-6 {
		t.Fatalf("slope = %+v, want 0.10", delta)
	}

	hc.frame(pointer.Event{Kind: pointer.Leave, Position: ptA8})
	if hovering, _, pinned, _ = hc.state.Snapshot(); hovering || !pinned {
		t.Errorf("after Leave: hovering=%v pinned=%v, want false/true", hovering, pinned)
	}

	hc.frame(pointer.Event{Kind: pointer.Move, Position: ptA8})
	hc.frame(pointer.Event{Kind: pointer.Cancel})
	if hovering, _, pinned, _ = hc.state.Snapshot(); hovering || !pinned {
		t.Errorf("after Cancel: hovering=%v pinned=%v, want false/true", hovering, pinned)
	}

	hc.frame(click(ptA0, pointer.ButtonPrimary)...)
	if _, _, pinned, _ = hc.state.Snapshot(); pinned {
		t.Errorf("clicking the pinned point should unpin")
	}

	hc.frame(click(ptA8, pointer.ButtonPrimary)...)
	if _, _, pinned, _ = hc.state.Snapshot(); !pinned {
		t.Fatalf("expected pin after clicking ptA8")
	}
	hc.frame(click(ptA0, pointer.ButtonSecondary)...)
	if _, _, pinned, _ = hc.state.Snapshot(); pinned {
		t.Errorf("right-click should clear pin")
	}
}

func TestWheelZoomAndMiddleDragPan(t *testing.T) {
	hc := lineHarness()
	center := hc.screenPoint(4, 0.48)

	hc.frame()
	if _, ok := hc.state.View(); ok {
		t.Fatalf("view must be inactive before interaction")
	}

	// Ctrl+Wheel up (negative Y) zooms in about the cursor.
	hc.frame(pointer.Event{Kind: pointer.Scroll, Position: center, Scroll: f32.Pt(0, -120), Modifiers: key.ModCtrl})
	hc.frame()
	v1, ok := hc.state.View()
	if !ok {
		t.Fatalf("expected active view after wheel zoom")
	}
	if span := v1.XMax - v1.XMin; span >= 16 {
		t.Fatalf("x span after zoom-in = %v, want < 16", span)
	}
	if v1.XMin >= 4 || v1.XMax <= 4 {
		t.Fatalf("zoom must keep cursor anchor x=4 inside view, got [%v, %v]", v1.XMin, v1.XMax)
	}

	// Middle-drag 60px to the right pans the data window left (smaller X).
	end := f32.Pt(center.X+60, center.Y)
	hc.frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonTertiary, Position: center},
		pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonTertiary, Position: end},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonTertiary, Position: end},
	)
	v2, _ := hc.state.View()
	if v2.XMin >= v1.XMin {
		t.Fatalf("pan right should decrease XMin: before %v after %v", v1.XMin, v2.XMin)
	}
	if math.Abs((v2.XMax-v2.XMin)-(v1.XMax-v1.XMin)) > 1e-9 {
		t.Fatalf("pan must preserve span")
	}
	if _, _, pinned, _ := hc.state.Snapshot(); pinned {
		t.Fatalf("middle-click must not pin")
	}

	hc.state.ResetView()
	if _, ok := hc.state.View(); ok {
		t.Fatalf("ResetView must deactivate the view")
	}
}

func TestScrollZoomGuardDoubleClickAndResetPill(t *testing.T) {
	hc := lineHarness()
	center := hc.screenPoint(4, 0.48)

	// Frame 1: register hit areas.
	hc.frame()

	// Unguarded wheel scroll (no Ctrl, not click-focused) MUST NOT zoom.
	hc.frame(pointer.Event{Kind: pointer.Scroll, Position: center, Scroll: f32.Pt(0, -120)})
	if _, ok := hc.state.View(); ok {
		t.Fatalf("unguarded wheel scroll must not zoom an unfocused chart")
	}

	// Ctrl+Scroll zooms immediately without prior click-focus.
	hc.frame(pointer.Event{Kind: pointer.Scroll, Position: center, Scroll: f32.Pt(0, -120), Modifiers: key.ModCtrl})
	if _, ok := hc.state.View(); !ok {
		t.Fatalf("Ctrl+Scroll must zoom chart")
	}

	// Double-click inside plotBox resets zoom.
	hc.frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: center, Time: 100 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: center, Time: 120 * time.Millisecond},
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: center, Time: 250 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: center, Time: 270 * time.Millisecond},
	)
	if _, ok := hc.state.View(); ok {
		t.Fatalf("double-click inside plotBox must reset zoom")
	}

	// Clicking once gives explicit click-focus so plain wheel scroll now zooms.
	hc.frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: center, Time: 900 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: center, Time: 920 * time.Millisecond},
	)
	if !hc.state.Focused() {
		t.Fatalf("primary click must grant explicit click-focus")
	}
	hc.frame(pointer.Event{Kind: pointer.Scroll, Position: center, Scroll: f32.Pt(0, -120)})
	if _, ok := hc.state.View(); !ok {
		t.Fatalf("wheel scroll while click-focused must zoom chart")
	}

	// Render frame so the Reset Zoom pill registers its hit area, then click it.
	hc.frame()
	probe := hc.spec
	probe.Width = hc.w
	probe.Height = hc.h - 34 - 26
	autoPadY(&probe)
	lay := plot.ComputeLayout(probe)
	pillPt := f32.Pt(float32(int(lay.PlotRect.X1)-24), float32(int(lay.PlotRect.Y0)+34+16))
	hc.frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: pillPt, Time: 1500 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: pillPt, Time: 1520 * time.Millisecond},
	)
	hc.frame()
	if _, ok := hc.state.View(); ok {
		t.Fatalf("clicking Reset Zoom pill must call ResetView()")
	}

	// Leaving the chart clears click-focus so subsequent unguarded scroll does not zoom.
	hc.frame(pointer.Event{Kind: pointer.Leave, Position: center})
	if hc.state.Focused() {
		t.Fatalf("pointer.Leave must clear chart click-focus")
	}
	hc.frame(pointer.Event{Kind: pointer.Scroll, Position: center, Scroll: f32.Pt(0, -120)})
	if _, ok := hc.state.View(); ok {
		t.Fatalf("unguarded scroll after Leave must not zoom")
	}
}

func TestZoomRangeAndSetViewValidation(t *testing.T) {
	lo, hi := zoomRange(0, 10, 5, 0.5)
	if lo != 2.5 || hi != 7.5 {
		t.Fatalf("zoomRange center = [%v, %v], want [2.5, 7.5]", lo, hi)
	}
	lo, hi = zoomRange(0, 10, 0, 2)
	if lo != 0 || hi != 20 {
		t.Fatalf("zoomRange edge anchor = [%v, %v], want [0, 20]", lo, hi)
	}
	if lo, hi = zoomRange(0, 10, 5, math.NaN()); lo != 0 || hi != 10 {
		t.Fatalf("NaN factor must be ignored")
	}
	if f := scrollZoomFactor(1e6); f != maxZoomFactor {
		t.Fatalf("scroll factor clamp = %v", f)
	}

	var s State
	s.SetView(ViewRange{XMin: 1, XMax: 1, YMin: 0, YMax: 1})
	s.SetView(ViewRange{XMin: math.Inf(-1), XMax: 1, YMin: 0, YMax: 1})
	if _, ok := s.View(); ok {
		t.Fatalf("degenerate views must be rejected")
	}
	var nilState *State
	nilState.SetView(ViewRange{XMax: 1, YMax: 1})
	if _, ok := nilState.View(); ok {
		t.Fatalf("nil state must report no view")
	}
}

func TestClampTooltipRectAllCornersAndNarrowBounds(t *testing.T) {
	bounds := image.Rect(64, 68, 560, 260)
	tip := image.Pt(150, 72)
	cases := []struct {
		name   string
		anchor image.Point
		tip    image.Point
		bounds image.Rectangle
	}{
		{"top_left", image.Pt(bounds.Min.X+2, bounds.Min.Y+2), tip, bounds},
		{"top_right", image.Pt(bounds.Max.X-2, bounds.Min.Y+2), tip, bounds},
		{"bottom_left", image.Pt(bounds.Min.X+2, bounds.Max.Y-2), tip, bounds},
		{"bottom_right", image.Pt(bounds.Max.X-2, bounds.Max.Y-2), tip, bounds},
		{"center", image.Pt(310, 164), tip, bounds},
		{"narrow", image.Pt(80, 90), image.Pt(180, 90), image.Rect(64, 68, 200, 140)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := clampTooltipRect(tc.anchor, tc.tip, tc.bounds)
			if r.Empty() {
				t.Fatalf("empty rect")
			}
			if r.Min.X < tc.bounds.Min.X || r.Min.Y < tc.bounds.Min.Y {
				t.Errorf("clipped top/left: %v in %v", r, tc.bounds)
			}
			if tc.tip.X <= tc.bounds.Dx() && r.Max.X > tc.bounds.Max.X {
				t.Errorf("clipped right: %v in %v", r, tc.bounds)
			}
			if tc.tip.Y <= tc.bounds.Dy() && r.Max.Y > tc.bounds.Max.Y {
				t.Errorf("clipped bottom: %v in %v", r, tc.bounds)
			}
		})
	}
}

func TestEdgeCasesEmptyOnePointNaNAndLongSeriesNames(t *testing.T) {
	th := theme.New()
	if got := formatValue(math.NaN()); got != "—" {
		t.Errorf("formatValue(NaN) = %q", got)
	}
	if got := formatDelta(math.Inf(-1)); got != "—" {
		t.Errorf("formatDelta(-Inf) = %q", got)
	}
	if got := formatDelta(0.25); got != "+0.25" {
		t.Errorf("formatDelta(0.25) = %q, want +0.25", got)
	}
	if got := formatAxisValue(2, plot.AxisSpec{TickLabels: []string{"0", "2", "2.5", "3"}}); got != "2.5" {
		t.Errorf("formatAxisValue custom tick = %q", got)
	}
	if got := formatSeriesY(1.5, "Tt (K)", plot.AxisSpec{Unit: "K"}); got != "1.5" {
		t.Errorf("formatSeriesY must not duplicate unit, got %q", got)
	}
	if got := truncateRunes("Very Long Aerospace Series Name Exceeding Limit", 20); !strings.HasSuffix(got, "…") {
		t.Errorf("expected ellipsis truncation, got %q", got)
	}

	many := make([]plot.SeriesData, 0, 8)
	for i := range 8 {
		many = append(many, plot.SeriesData{
			Name: strings.Repeat("Long Supercritical Series ", i%3+1),
			X:    []float64{0, math.NaN(), 4, 8},
			Y:    []float64{0.1 * float64(i), 0.5, math.Inf(1), 0.9},
		})
	}
	edgeSpecs := []plot.PlotSpec{
		{Kind: plot.KindLine, Title: "Empty"},
		{Kind: plot.KindLine, Title: "Single", Series: []plot.SeriesData{{Name: "Only", X: []float64{5}, Y: []float64{10}}}},
		{Kind: plot.KindLine, Title: "All NaN", Series: []plot.SeriesData{{Name: "Bad", X: []float64{math.NaN(), math.Inf(1)}, Y: []float64{math.Inf(-1), math.NaN()}}}},
		{Kind: plot.KindLine, Title: "Mixed + overflow", XAxis: plot.AxisSpec{Label: "Alpha", Unit: "deg"}, Series: many},
	}
	for _, sp := range edgeSpecs {
		var st State
		st.SetHover(f32.Pt(200, 150))
		st.PinAt(0, 0.1, 0, true)
		for _, sz := range [][2]int{{40, 40}, {180, 120}, {520, 260}} {
			if dims := LayoutInteractive(testContext(sz[0], sz[1]), th, &st, sp); dims.Size != image.Pt(sz[0], sz[1]) {
				t.Fatalf("LayoutInteractive(%q, %v) = %v", sp.Title, sz, dims.Size)
			}
		}
	}
}

func TestStateConcurrencyRaceSafety(t *testing.T) {
	th := theme.New()
	var state State
	spec := plot.PlotSpec{
		Kind:   plot.KindLine,
		Series: []plot.SeriesData{{Name: "Nz", X: []float64{0, 1, 2, 3, 4}, Y: []float64{1.0, 1.8, 3.2, 2.4, 1.1}}},
	}
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 40 {
				state.SetHover(f32.Pt(float32(100+i*4), float32(100+id*10)))
				state.PinAt(float64(i%5), 1.0+float64(i%3), 0, true)
				_, _, _, _ = state.Snapshot()
				if i%5 == 0 {
					state.SetView(ViewRange{XMin: 0, XMax: 4, YMin: 0, YMax: 4})
				}
				if i%7 == 0 {
					state.ClearHover()
					state.ResetView()
				}
				if i%11 == 0 {
					state.ClearPin()
				}
			}
		}(g)
	}
	for range 30 {
		LayoutInteractive(testContext(480, 240), th, &state, spec)
	}
	wg.Wait()
}

// TestRenderInteractiveChartProofPNGs renders GPU-rasterized PNGs of hovered and
// pinned-with-delta charts in Dark & Light themes when GONGJANG_CHART_PROOF_DIR is set.
func TestRenderInteractiveChartProofPNGs(t *testing.T) {
	outDir := os.Getenv("GONGJANG_CHART_PROOF_DIR")
	if outDir == "" {
		t.Skip("set GONGJANG_CHART_PROOF_DIR to emit rendered PNG proof screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}
	const w, h = 680, 340
	win, err := headless.NewWindow(w, h)
	if err != nil {
		t.Fatalf("headless.NewWindow: %v", err)
	}
	defer win.Release()

	hc := lineHarness()
	hc.w, hc.h = w, h
	hoverPt := hc.screenPoint(8, 0.88)

	for _, sc := range []struct {
		name string
		dark bool
		pin  bool
	}{
		{"chart_hover_dark.png", true, false},
		{"chart_pin_delta_dark.png", true, true},
		{"chart_hover_light.png", false, false},
		{"chart_pin_delta_light.png", false, true},
	} {
		th := theme.New()
		if !sc.dark {
			th.ToggleTheme()
		}
		var st State
		if sc.pin {
			st.PinAt(0, 0.08, 0, true)
		}
		st.SetHover(hoverPt)
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Constraints: layout.Exact(image.Pt(w, h)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		LayoutInteractive(gtx, th, &st, hc.spec)
		if err := win.Frame(&ops); err != nil {
			t.Fatalf("win.Frame(%s): %v", sc.name, err)
		}
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		if err := win.Screenshot(img); err != nil {
			t.Fatalf("win.Screenshot(%s): %v", sc.name, err)
		}
		outPath := filepath.Join(outDir, sc.name)
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create %s: %v", outPath, err)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			t.Fatalf("png.Encode(%s): %v", outPath, err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close %s: %v", outPath, err)
		}
	}
}
