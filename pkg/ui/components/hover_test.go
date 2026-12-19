package components_test

import (
	"image"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func hoverCtx(ops *op.Ops, router *input.Router, w, h int) layout.Context {
	return layout.Context{
		Ops:    ops,
		Source: router.Source(),
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{
			Max: image.Pt(w, h),
		},
	}
}

func assertHoverCycle(
	t *testing.T,
	name string,
	hoverPt f32.Point,
	outsidePt f32.Point,
	wantCursor pointer.Cursor,
	isHovered func() bool,
	render func(gtx layout.Context),
) {
	t.Helper()
	var (
		router input.Router
		ops    op.Ops
	)
	frame := func() {
		ops.Reset()
		gtx := hoverCtx(&ops, &router, 320, 120)
		render(gtx)
		router.Frame(&ops)
	}

	// Frame 1: register hit area at rest.
	frame()
	if isHovered() {
		t.Fatalf("%s: expected hovered=false at rest", name)
	}

	// Frame 2: enter hit area -> immediate hovered=true, cursor set, invalidation triggered.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Position: hoverPt,
		Time:     10 * time.Millisecond,
	})
	frame()
	if !isHovered() {
		t.Fatalf("%s: expected hovered=true on exact enter frame at %v", name, hoverPt)
	}
	if got := router.Cursor(); got != wantCursor {
		t.Fatalf("%s: cursor on hover = %v, want %v", name, got, wantCursor)
	}
	if _, ok := router.WakeupTime(); !ok {
		t.Fatalf("%s: expected immediate op.InvalidateCmd on hover enter", name)
	}

	// Frame 3: steady hover -> remains hovered, cursor preserved, no spurious invalidation.
	frame()
	if !isHovered() {
		t.Fatalf("%s: expected hovered=true while steady", name)
	}
	if got := router.Cursor(); got != wantCursor {
		t.Fatalf("%s: cursor while steady = %v, want %v", name, got, wantCursor)
	}

	// Frame 4: leave hit area -> immediate hovered=false and invalidation triggered.
	router.Queue(pointer.Event{
		Kind:     pointer.Move,
		Source:   pointer.Mouse,
		Position: outsidePt,
		Time:     20 * time.Millisecond,
	})
	frame()
	if isHovered() {
		t.Fatalf("%s: expected hovered=false on exact leave frame at %v", name, outsidePt)
	}
	if _, ok := router.WakeupTime(); !ok {
		t.Fatalf("%s: expected immediate op.InvalidateCmd on hover exit", name)
	}
}

func TestUnifiedHoverCursorAndInvalidation(t *testing.T) {
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		mode := "dark"
		if !dark {
			mode = "daylight"
		}

		t.Run("Button_"+mode, func(t *testing.T) {
			for _, variant := range []components.ButtonVariant{
				components.ButtonPrimary,
				components.ButtonSecondary,
				components.ButtonGhost,
				components.ButtonDanger,
			} {
				var clk widget.Clickable
				assertHoverCycle(t, "Button", f32.Pt(20, 12), f32.Pt(300, 110), pointer.CursorPointer, clk.Hovered, func(gtx layout.Context) {
					components.Button(gtx, th, &clk, "Run Solver", variant, components.ButtonStandard, false, nil)
				})
			}
		})

		t.Run("SegmentedControl_"+mode, func(t *testing.T) {
			clicks := make([]widget.Clickable, 3)
			labels := []string{"SHADED", "WIRE", "X-RAY"}
			assertHoverCycle(t, "SegmentedControl", f32.Pt(20, 12), f32.Pt(300, 110), pointer.CursorPointer, clicks[0].Hovered, func(gtx layout.Context) {
				components.SegmentedControl(gtx, th, labels, 1, clicks, components.SegmentedOpts{}, nil)
			})
		})

		t.Run("SubTabStrip_"+mode, func(t *testing.T) {
			clicks := make([]widget.Clickable, 3)
			labels := []string{"3D View", "Polars", "Struct"}
			assertHoverCycle(t, "SubTabStrip", f32.Pt(20, 12), f32.Pt(300, 110), pointer.CursorPointer, clicks[0].Hovered, func(gtx layout.Context) {
				components.SubTabStrip(gtx, th, clicks, labels, 1, nil)
			})
		})

		t.Run("SelectableListRow_"+mode, func(t *testing.T) {
			var clk widget.Clickable
			assertHoverCycle(t, "SelectableTextRow", f32.Pt(40, 12), f32.Pt(40, 100), pointer.CursorPointer, clk.Hovered, func(gtx layout.Context) {
				components.SelectableTextRow(gtx, th, &clk, "Main Wing", "12.4 m", false)
			})
		})

		t.Run("PropRowToggle_"+mode, func(t *testing.T) {
			var clk widget.Clickable
			// Right value cell starts at 48% of 320px (~154px).
			assertHoverCycle(t, "PropRowToggle", f32.Pt(180, 12), f32.Pt(40, 100), pointer.CursorPointer, clk.Hovered, func(gtx layout.Context) {
				components.PropRowToggle(gtx, th, "Symmetric", false, false, &clk, nil)
			})
		})

		t.Run("MenuBarItemInteractive_"+mode, func(t *testing.T) {
			var clk widget.Clickable
			assertHoverCycle(t, "MenuBarItemInteractive", f32.Pt(16, 12), f32.Pt(300, 110), pointer.CursorPointer, clk.Hovered, func(gtx layout.Context) {
				components.MenuBarItemInteractive(gtx, th, &clk, "File", false, false, nil, nil)
			})
		})

		t.Run("MenuDropdown_"+mode, func(t *testing.T) {
			var clk widget.Clickable
			items := []components.MenuItem{
				{Label: "Export STEP", Shortcut: "Ctrl+E", Click: &clk},
			}
			assertHoverCycle(t, "MenuDropdown", f32.Pt(40, 16), f32.Pt(300, 110), pointer.CursorPointer, clk.Hovered, func(gtx layout.Context) {
				components.MenuDropdown(gtx, th, 200, items)
			})
		})

		t.Run("FloatingContextMenu_"+mode, func(t *testing.T) {
			var clk widget.Clickable
			items := []components.ContextMenuItem{
				{Label: "Duplicate", Click: &clk},
			}
			assertHoverCycle(t, "FloatingContextMenu", f32.Pt(40, 16), f32.Pt(300, 110), pointer.CursorPointer, clk.Hovered, func(gtx layout.Context) {
				components.FloatingContextMenu(gtx, th, items)
			})
		})

		t.Run("DragSplitterVertical_"+mode, func(t *testing.T) {
			var splitter components.DragSplitter
			assertHoverCycle(t, "DragSplitterVertical", f32.Pt(3, 40), f32.Pt(200, 40), pointer.CursorColResize, splitter.Hovered, func(gtx layout.Context) {
				var delta int
				d := splitter.LayoutVertical(gtx, th, &delta)
				if d.Size.X != 6 {
					t.Errorf("DragSplitter vertical hit width = %d, want 6", d.Size.X)
				}
			})
		})

		t.Run("DragSplitterHorizontal_"+mode, func(t *testing.T) {
			var splitter components.DragSplitter
			assertHoverCycle(t, "DragSplitterHorizontal", f32.Pt(40, 3), f32.Pt(40, 100), pointer.CursorRowResize, splitter.Hovered, func(gtx layout.Context) {
				var delta int
				d := splitter.LayoutHorizontal(gtx, th, &delta)
				if d.Size.Y != 6 {
					t.Errorf("DragSplitter horizontal hit height = %d, want 6", d.Size.Y)
				}
			})
		})
	}
}

func TestSelectableListRowOptionsAndDisabled(t *testing.T) {
	th := theme.New()
	var router input.Router
	var ops op.Ops
	var clk widget.Clickable

	// Default height = 26dp.
	gtx := hoverCtx(&ops, &router, 240, 100)
	d := components.SelectableListRow(gtx, th, &clk, components.SelectableListRowOpts{Selected: true}, nil)
	if d.Size != image.Pt(240, 26) {
		t.Fatalf("SelectableListRow default dims = %v, want (240, 26)", d.Size)
	}

	// Custom height + disabled does not set pointer cursor or hover state.
	ops.Reset()
	gtx = hoverCtx(&ops, &router, 240, 100)
	d = components.SelectableListRow(gtx, th, &clk, components.SelectableListRowOpts{
		HeightDp:      unit.Dp(30),
		PadH:          unit.Dp(12),
		HideAccentBar: true,
		Disabled:      true,
	}, nil)
	router.Frame(&ops)
	if d.Size != image.Pt(240, 30) {
		t.Fatalf("SelectableListRow custom dims = %v, want (240, 30)", d.Size)
	}
	router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(20, 15)})
	ops.Reset()
	gtx = hoverCtx(&ops, &router, 240, 100)
	components.SelectableListRow(gtx, th, &clk, components.SelectableListRowOpts{Disabled: true}, nil)
	router.Frame(&ops)
	if router.Cursor() == pointer.CursorPointer {
		t.Fatalf("disabled SelectableListRow must not emit CursorPointer")
	}
}

func TestHoverTrackerConcurrentRace(t *testing.T) {
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			th := theme.New()
			var router input.Router
			var ops op.Ops
			var clk widget.Clickable
			for i := 0; i < 10; i++ {
				ops.Reset()
				gtx := hoverCtx(&ops, &router, 200, 40)
				components.Button(gtx, th, &clk, "Test", components.ButtonSecondary, components.ButtonStandard, false, nil)
				router.Frame(&ops)
				pt := f32.Pt(10, 10)
				if i%2 == 1 {
					pt = f32.Pt(190, 35)
				}
				router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pt})
			}
		}()
	}
	wg.Wait()
}
