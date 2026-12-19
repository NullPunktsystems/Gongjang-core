package dock_test

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

type stubPanel struct {
	id    dock.PanelID
	title string
	laid  bool
	size  image.Point
}

func (s *stubPanel) ID() dock.PanelID { return s.id }
func (s *stubPanel) Title() string    { return s.title }
func (s *stubPanel) Layout(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
	s.laid = true
	s.size = gtx.Constraints.Max
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func TestDefaultLayoutsSerializeRoundtrip(t *testing.T) {
	modes := []string{"cad", "aero", "struct_prop", "flight_fbw", "blueprint", "ai_mcp", "stealth_radar"}
	for _, mode := range modes {
		wl := dock.DefaultLayout(mode)
		if wl.Root == nil {
			t.Fatalf("mode %s returned nil root", mode)
		}
		raw, err := wl.Serialize()
		if err != nil {
			t.Fatalf("mode %s serialize failed: %v", mode, err)
		}
		back, err := dock.Deserialize(raw)
		if err != nil {
			t.Fatalf("mode %s deserialize failed: %v", mode, err)
		}
		if back.Mode != mode || back.Root == nil {
			t.Fatalf("mode %s roundtrip mismatch: %+v", mode, back)
		}
	}
}

func TestHideTabBarAndSafeFixedSizing(t *testing.T) {
	th := theme.New()
	left := &stubPanel{id: "left_p", title: "Left"}
	right := &stubPanel{id: "right_p", title: "Right"}
	reg := map[dock.PanelID]dock.Panel{
		left.id:  left,
		right.id: right,
	}

	root := &dock.Node{
		ID:           "root",
		IsSplit:      true,
		Axis:         dock.AxisHorizontal,
		FixedFirstDp: 260,
		First:        &dock.Node{ID: "l", Tabs: []dock.PanelID{"left_p"}, HideTabBar: true},
		Second: &dock.Node{
			ID:            "r_split",
			IsSplit:       true,
			Axis:          dock.AxisVertical,
			FixedSecondDp: 180,
			First:         &dock.Node{ID: "rt", Tabs: []dock.PanelID{"right_p"}, HideTabBar: true},
			Second:        &dock.Node{ID: "rb", Tabs: []dock.PanelID{"right_p"}},
		},
	}

	// Test normal, narrow, and tiny constraints to ensure no overflow or panic.
	for _, sz := range []image.Point{{1280, 720}, {300, 200}, {80, 50}, {0, 0}} {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
		}
		dims := root.Layout(gtx, th, reg)
		if dims.Size.X > sz.X || dims.Size.Y > sz.Y {
			t.Fatalf("layout overflowed %v: got %v", sz, dims.Size)
		}
		if sz.X == 1280 && left.size.Y != 720 {
			t.Fatalf("HideTabBar leaf should receive full height 720, got %d", left.size.Y)
		}
	}

	// Standalone single-tab and multi-tab leaves with visible tab bars must clamp cleanly
	// when constrained below the 32dp tab bar height (including {80, 12}, {80, 1}, and {0, 0}).
	leaves := []*dock.Node{
		{ID: "single_leaf", Tabs: []dock.PanelID{"left_p"}},
		{ID: "multi_leaf", Tabs: []dock.PanelID{"left_p", "right_p"}, Active: 1},
	}
	for _, leaf := range leaves {
		for _, sz := range []image.Point{{80, 12}, {80, 1}, {0, 0}} {
			var ops op.Ops
			gtx := layout.Context{
				Ops:         &ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(sz),
			}
			dims := leaf.Layout(gtx, th, reg)
			if dims.Size.X > sz.X || dims.Size.Y > sz.Y {
				t.Fatalf("leaf %s overflowed %v: got %v", leaf.ID, sz, dims.Size)
			}
		}
	}
}

func TestDockNodeSplitResizableAndDoubleClickReset(t *testing.T) {
	t.Parallel()

	th := theme.New()
	left := &stubPanel{id: "left_p", title: "Left"}
	right := &stubPanel{id: "right_p", title: "Right"}
	reg := map[dock.PanelID]dock.Panel{
		left.id:  left,
		right.id: right,
	}

	node := &dock.Node{
		ID:      "root",
		IsSplit: true,
		Axis:    dock.AxisHorizontal,
		Ratio:   0.50,
		First:   &dock.Node{ID: "l", Tabs: []dock.PanelID{"left_p"}, HideTabBar: true},
		Second:  &dock.Node{ID: "r", Tabs: []dock.PanelID{"right_p"}, HideTabBar: true},
	}

	var r input.Router
	step := func(evs ...pointer.Event) {
		for _, e := range evs {
			r.Queue(e)
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1000, 600)),
		}
		node.Layout(gtx, th, reg)
		r.Frame(&ops)
	}

	step()
	splitX := float32(left.size.X + 3)
	// Drag splitter 100px to the right.
	step(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(splitX, 200), Time: 100 * time.Millisecond})
	step(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(splitX+100, 200), Time: 150 * time.Millisecond})
	step(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(splitX+100, 200), Time: 180 * time.Millisecond})
	if node.Ratio <= 0.55 {
		t.Fatalf("dragging dock.Node splitter right must increase Ratio, got %v", node.Ratio)
	}

	// Double-click splitter at its new position -> resets Ratio back to 0.50.
	step()
	newSplitX := float32(left.size.X + 3)
	step(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(newSplitX, 200), Time: 700 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(newSplitX, 200), Time: 720 * time.Millisecond},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(newSplitX, 200), Time: 840 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(newSplitX, 200), Time: 860 * time.Millisecond},
	)
	if math.Abs(float64(node.Ratio-0.50)) > 1e-4 {
		t.Fatalf("double-clicking dock.Node splitter must reset Ratio to 0.50, got %v", node.Ratio)
	}
}

func TestDockTabBarScrollPersistenceAndOverflowSwitch(t *testing.T) {
	t.Parallel()

	th := theme.New()
	titles := []string{
		"Flight PFD",
		"Aerodynamics",
		"Propulsion Deck",
		"Structural V-n",
		"Telemetry Stream",
		"S-Plane Poles",
	}
	tabs := make([]dock.PanelID, len(titles))
	reg := make(map[dock.PanelID]dock.Panel, len(titles))
	for i, title := range titles {
		id := dock.PanelID("tab_" + title)
		tabs[i] = id
		reg[id] = &stubPanel{id: id, title: title}
	}

	leaf := &dock.Node{
		ID:     "multi_leaf",
		Tabs:   tabs,
		Active: 0,
	}

	var r input.Router
	paneSize := image.Pt(320, 400)
	step := func(evs ...pointer.Event) layout.Dimensions {
		for _, e := range evs {
			r.Queue(e)
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(paneSize),
		}
		dims := leaf.Layout(gtx, th, reg)
		r.Frame(&ops)
		return dims
	}

	// Frame 1 & 2: layout 6 tabs in 320px width; bounds must not overflow and overflow state must engage.
	dims := step()
	if dims.Size.X > paneSize.X || dims.Size.Y > paneSize.Y {
		t.Fatalf("6-tab bar overflowed %v: got %v", paneSize, dims.Size)
	}
	dims = step()
	if dims.Size.X > paneSize.X || dims.Size.Y > paneSize.Y {
		t.Fatalf("6-tab bar frame 2 overflowed %v: got %v", paneSize, dims.Size)
	}
	pos0 := leaf.TabScrollPosition()
	if !pos0.BeforeEnd && pos0.Count >= len(tabs) {
		t.Fatalf("expected 6 tabs in 320px to overflow horizontally, got position %+v", pos0)
	}

	// Scroll the horizontal tab bar right and confirm scroll position persists on a subsequent idle frame.
	step(pointer.Event{
		Kind:     pointer.Scroll,
		Source:   pointer.Mouse,
		Position: f32.Pt(120, 14),
		Scroll:   f32.Pt(140, 0),
		Time:     100 * time.Millisecond,
	})
	posScrolled := leaf.TabScrollPosition()
	if posScrolled.First == 0 && posScrolled.Offset == 0 {
		t.Fatalf("expected horizontal scroll to advance tab list position, got %+v", posScrolled)
	}
	step()
	posPersisted := leaf.TabScrollPosition()
	if posPersisted.First != posScrolled.First || posPersisted.Offset != posScrolled.Offset {
		t.Fatalf("tab scroll position did not persist across frames: got %+v, want %+v", posPersisted, posScrolled)
	}

	// Click the "..." overflow button at the right edge of the 320px tab bar (width 28dp -> x ~ 306, y ~ 14).
	btnPos := f32.Pt(float32(paneSize.X-14), 14)
	step(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: btnPos, Time: 200 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: btnPos, Time: 220 * time.Millisecond},
	)
	step()
	if !leaf.TabOverflowOpen() {
		t.Fatalf("clicking tab overflow button must open overflow dropdown")
	}

	// Click the last item (index 5, "S-Plane Poles") inside the deferred dropdown below the 28px bar.
	// Dropdown is anchored at dropX = 320-190 = 130, y = 28, top inset 4px, each row ~26px.
	itemPos := f32.Pt(220, float32(28+4+5*26+13))
	step(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: itemPos, Time: 300 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: itemPos, Time: 320 * time.Millisecond},
	)
	step()
	if leaf.Active != 5 {
		t.Fatalf("clicking 6th overflow item must switch Active to 5, got %d", leaf.Active)
	}
	if leaf.TabOverflowOpen() {
		t.Fatalf("selecting an overflow tab must close the overflow dropdown")
	}

	// Also verify 1024x700 split pane width (e.g. 460px left pane) never clips constraints.
	paneSize = image.Pt(460, 700)
	dims = step()
	if dims.Size.X > paneSize.X || dims.Size.Y > paneSize.Y {
		t.Fatalf("6-tab bar overflowed 1024x700 pane %v: got %v", paneSize, dims.Size)
	}
}
