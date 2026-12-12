package dock

import (
	"image"
	"math"
	"sync"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func splitTestPresets() []SplitPreset {
	return []SplitPreset{
		{ID: "single", Label: "Single", Panes: []PanelID{"pcb"}},
		{ID: "sch_pcb", Label: "Schematic + PCB", Axis: AxisHorizontal, Panes: []PanelID{"schematic", "pcb"}},
		{ID: "pcb_3d", Label: "PCB / 3D", Axis: AxisVertical, Panes: []PanelID{"pcb", "viewport3d"}, Ratio: 0.6},
		{ID: "quad", Label: "Quad CAD", Panes: []PanelID{"iso", "top", "left", "front"}},
		{ID: "bad", Label: "Three", Panes: []PanelID{"a", "b", "c"}},
	}
}

func TestSplitLayoutPresetsAndActivation(t *testing.T) {
	l := NewSplitLayout(splitTestPresets()...)
	ps := l.Presets()
	if len(ps) != 4 {
		t.Fatalf("presets = %d, want 4 (3-pane preset skipped)", len(ps))
	}
	ps[0].Panes[0] = "mutated"
	if l.Active().Panes[0] != "pcb" {
		t.Fatalf("Presets must return copies")
	}
	if l.Active().ID != "single" {
		t.Fatalf("first preset must be active")
	}
	if l.SetActive("missing") {
		t.Fatalf("unknown preset must be rejected")
	}
	if !l.SetActive("pcb_3d") || l.Active().ID != "pcb_3d" {
		t.Fatalf("SetActive failed")
	}
	if r := l.Ratio(0); r != 0.6 {
		t.Fatalf("initial ratio = %v, want preset 0.6", r)
	}

	var zero SplitLayout
	if zero.Active().ID != "" || zero.SetRatio(0, 0.3) != defaultSplitRatio {
		t.Fatalf("zero layout must be inert")
	}
	if panes, divs := zero.PaneRects(image.Rect(0, 0, 100, 100), 1, 0); panes != nil || divs != nil {
		t.Fatalf("zero layout must place nothing")
	}
}

func TestSplitRatioClampingAndPerPresetMemory(t *testing.T) {
	l := NewSplitLayout(splitTestPresets()...)
	l.SetActive("sch_pcb")
	if r := l.Ratio(0); r != 0.5 {
		t.Fatalf("default ratio = %v", r)
	}
	if r := l.SetRatio(0, 0.99); r != DefaultMaxSplitRatio {
		t.Fatalf("upper clamp = %v", r)
	}
	if r := l.SetRatio(0, -3); r != DefaultMinSplitRatio {
		t.Fatalf("lower clamp = %v", r)
	}
	if r := l.SetRatio(0, float32(math.NaN())); r != 0.5 {
		t.Fatalf("NaN ratio = %v, want midpoint", r)
	}
	l.SetRatio(0, 0.3)

	l.SetActive("quad")
	l.SetRatio(1, 0.7)
	if l.Ratio(0) != 0.5 || l.Ratio(1) != 0.7 {
		t.Fatalf("quad ratios = %v/%v", l.Ratio(0), l.Ratio(1))
	}
	l.SetActive("sch_pcb")
	if r := l.Ratio(0); r != 0.3 {
		t.Fatalf("ratio must persist per preset, got %v", r)
	}
	if r := l.Ratio(5); r != defaultSplitRatio {
		t.Fatalf("out-of-range divider = %v", r)
	}

	custom := NewSplitLayout(splitTestPresets()...)
	custom.MinRatio, custom.MaxRatio = 0.25, 0.75
	custom.SetActive("sch_pcb")
	if r := custom.SetRatio(0, 0.9); r != 0.75 {
		t.Fatalf("custom clamp = %v", r)
	}
	custom.MinRatio, custom.MaxRatio = 0.7, 0.2 // invalid -> defaults
	if r := custom.SetRatio(0, 0.05); r != DefaultMinSplitRatio {
		t.Fatalf("invalid bounds must fall back to defaults, got %v", r)
	}

	if got := ClampSplitRatio(0.9, 0.8, 0.2); got != 0.8 {
		t.Fatalf("swapped bounds clamp = %v", got)
	}
}

func TestClampDividerPx(t *testing.T) {
	cases := []struct{ first, avail, minPane, want int }{
		{50, 100, 10, 50},
		{2, 100, 10, 10},
		{99, 100, 10, 90},
		{80, 15, 10, 7}, // cannot fit two min panes -> even split
		{10, 0, 10, 0},
		{-5, 100, -1, 0},
	}
	for _, c := range cases {
		if got := ClampDividerPx(c.first, c.avail, c.minPane); got != c.want {
			t.Errorf("ClampDividerPx(%d, %d, %d) = %d, want %d", c.first, c.avail, c.minPane, got, c.want)
		}
	}
}

func TestSplitPaneRectsTileBounds(t *testing.T) {
	l := NewSplitLayout(splitTestPresets()...)
	b := image.Rect(0, 0, 401, 301)

	panes, divs := l.PaneRects(b, 1, 0)
	if len(panes) != 1 || panes[0].Rect != b || len(divs) != 0 {
		t.Fatalf("single = %+v %+v", panes, divs)
	}

	l.SetActive("sch_pcb")
	l.SetRatio(0, 0.25)
	panes, divs = l.PaneRects(b, 1, 0)
	if len(panes) != 2 || len(divs) != 1 {
		t.Fatalf("dual = %+v %+v", panes, divs)
	}
	if panes[0].Rect != image.Rect(0, 0, 100, 301) || divs[0] != image.Rect(100, 0, 101, 301) || panes[1].Rect != image.Rect(101, 0, 401, 301) {
		t.Fatalf("dual horizontal rects = %v | %v | %v", panes[0].Rect, divs[0], panes[1].Rect)
	}
	if panes[0].ID != "schematic" || panes[1].Index != 1 {
		t.Fatalf("pane identity = %+v", panes)
	}

	l.SetActive("pcb_3d")
	panes, divs = l.PaneRects(b, 1, 0)
	if panes[0].Rect.Max.Y != 180 || divs[0].Dy() != 1 || panes[1].Rect.Min.Y != 181 || panes[1].Rect.Max.Y != 301 {
		t.Fatalf("dual vertical = %v | %v | %v", panes[0].Rect, divs[0], panes[1].Rect)
	}

	// Min pane size wins over the ratio.
	l.SetRatio(0, DefaultMinSplitRatio)
	panes, _ = l.PaneRects(b, 1, 100)
	if panes[0].Rect.Dy() != 100 {
		t.Fatalf("min pane clamp: top height = %d, want 100", panes[0].Rect.Dy())
	}

	l.SetActive("quad")
	panes, divs = l.PaneRects(b, 1, 0)
	if len(panes) != 4 || len(divs) != 2 {
		t.Fatalf("quad = %d panes %d dividers", len(panes), len(divs))
	}
	area := 0
	for i, p := range panes {
		area += p.Rect.Dx() * p.Rect.Dy()
		for j := i + 1; j < len(panes); j++ {
			if p.Rect.Overlaps(panes[j].Rect) {
				t.Fatalf("panes %d and %d overlap", i, j)
			}
		}
	}
	if want := 400 * 300; area != want {
		t.Fatalf("quad pane area = %d, want %d (bounds minus 1px dividers)", area, want)
	}
	if panes[0].Rect.Max.X != panes[2].Rect.Max.X || panes[0].Rect.Max.Y != panes[1].Rect.Max.Y {
		t.Fatalf("quad grid must align: %+v", panes)
	}
	if !dividerVertical(l.Active(), 0) || dividerVertical(l.Active(), 1) {
		t.Fatalf("quad divider orientation wrong")
	}
}

func TestSplitSyncSelectionAndCursor(t *testing.T) {
	l := NewSplitLayout(splitTestPresets()...)
	s := l.Select("component", "U1")
	if s.Kind != "component" || s.ID != "U1" || s.Rev != 1 {
		t.Fatalf("select = %+v", s)
	}
	s = l.SetCursor(12.5, -3)
	if !s.HasCursor || s.CursorX != 12.5 || s.CursorY != -3 || s.Rev != 2 || s.ID != "U1" {
		t.Fatalf("cursor = %+v", s)
	}
	if s = l.SetCursor(math.NaN(), 0); s.Rev != 2 {
		t.Fatalf("NaN cursor must be ignored")
	}
	if s = l.ClearCursor(); s.HasCursor || s.Rev != 3 {
		t.Fatalf("clear = %+v", s)
	}
	if s = l.ClearCursor(); s.Rev != 3 {
		t.Fatalf("clearing an absent cursor must not bump Rev")
	}
	if l.Sync() != s {
		t.Fatalf("Sync must return current state")
	}
}

func TestSplitLayoutRenderAndDividerDrag(t *testing.T) {
	th := theme.New()
	l := NewSplitLayout(splitTestPresets()...)
	l.SetActive("sch_pcb")
	var router input.Router
	const w, h = 401, 200
	var rendered []SplitPane
	frame := func(events ...event.Event) {
		router.Queue(events...)
		rendered = rendered[:0]
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Constraints: layout.Exact(image.Pt(w, h)),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		}
		l.Layout(gtx, th, func(gtx layout.Context, p SplitPane) layout.Dimensions {
			if gtx.Constraints.Max != p.Rect.Size() {
				t.Errorf("pane %s constraints %v, want %v", p.ID, gtx.Constraints.Max, p.Rect.Size())
			}
			rendered = append(rendered, p)
			l.Select("pane", string(p.ID)) // callbacks may touch shared state
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
		router.Frame(&ops)
	}

	frame()
	if len(rendered) != 2 {
		t.Fatalf("rendered %d panes", len(rendered))
	}
	divX := float32(rendered[0].Rect.Max.X) + 0.5
	frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: f32.Pt(divX, 100)},
		pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonPrimary, Position: f32.Pt(divX+80, 100)},
	)
	frame(pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: f32.Pt(divX+80, 100)})
	if r := l.Ratio(0); math.Abs(float64(r)-0.7) > 0.01 {
		t.Fatalf("ratio after 80px drag = %v, want ~0.7", r)
	}

	// Dragging far past the edge clamps at MaxRatio.
	divX = float32(l.ratioPx(w)) + 0.5
	frame(pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: f32.Pt(divX, 50)})
	frame(pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonPrimary, Position: f32.Pt(divX+1000, 50)})
	frame(pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: f32.Pt(divX+1000, 50)})
	if r := l.Ratio(0); r != DefaultMaxSplitRatio {
		t.Fatalf("ratio after overshoot = %v, want %v", r, DefaultMaxSplitRatio)
	}

	for _, id := range []string{"single", "pcb_3d", "quad"} {
		l.SetActive(id)
		frame()
		if want := len(l.Active().Panes); len(rendered) != want {
			t.Fatalf("%s rendered %d panes, want %d", id, len(rendered), want)
		}
	}
	var ops op.Ops
	l.Layout(layout.Context{Ops: &ops, Constraints: layout.Exact(image.Pt(0, 0))}, th, nil)
}

// ratioPx returns the active primary divider x for a w-wide horizontal split.
func (l *SplitLayout) ratioPx(w int) int {
	panes, _ := l.PaneRects(image.Rect(0, 0, w, 10), 1, 0)
	return panes[0].Rect.Max.X
}

func TestSplitLayoutConcurrentAccess(t *testing.T) {
	l := NewSplitLayout(splitTestPresets()...)
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 200 {
				l.SetActive([]string{"single", "sch_pcb", "pcb_3d", "quad"}[(i+id)%4])
				l.SetRatio(i%2, float32(i%10)/10)
				l.Select("net", "GND")
				l.SetCursor(float64(i), float64(id))
				_ = l.Sync()
				_, _ = l.PaneRects(image.Rect(0, 0, 300, 200), 1, 20)
			}
		}(g)
	}
	wg.Wait()
}
