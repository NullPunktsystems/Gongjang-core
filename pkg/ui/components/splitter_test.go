package components_test

import (
	"image"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func splitterContext(ops *op.Ops, router *input.Router, w, h int) layout.Context {
	return layout.Context{
		Ops:    ops,
		Source: router.Source(),
		Metric: unit.Metric{
			PxPerDp: 1,
			PxPerSp: 1,
		},
		Constraints: layout.Constraints{
			Max: image.Pt(w, h),
		},
	}
}

func TestDragSplitterVerticalResizeNoOscillation(t *testing.T) {
	th := theme.New()
	var (
		router   input.Router
		ops      op.Ops
		splitter components.DragSplitter
		panelW   = 240
	)

	layoutFrame := func() layout.Dimensions {
		ops.Reset()
		gtx := splitterContext(&ops, &router, 400, 300)
		// Position splitter at x = panelW so moving panelW shifts the hit area just like a real IDE layout.
		off := op.Offset(image.Pt(panelW, 0)).Push(gtx.Ops)
		var delta int
		dims := splitter.LayoutVertical(gtx, th, &delta)
		off.Pop()
		panelW += delta
		router.Frame(&ops)
		return dims
	}

	// Frame 1: register hit area at x=[240..246]
	if dims := layoutFrame(); dims.Size != image.Pt(6, 300) {
		t.Fatalf("LayoutVertical dims = %v, want (6, 300)", dims.Size)
	}

	// Move over splitter (triggers Enter) + press at window x=242 (local x=2)
	router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(242, 50)},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(242, 50)},
	)
	layoutFrame()
	if !splitter.Hovered() || !splitter.Dragging() {
		t.Fatalf("expected hovered=true dragging=true, got hovered=%v dragging=%v", splitter.Hovered(), splitter.Dragging())
	}

	// Drag 15px right in two coalesced moves within one frame (247 then 257)
	router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(247, 50)},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(257, 50)},
	)
	layoutFrame()
	if panelW != 255 {
		t.Fatalf("panelW after +15px drag = %d, want 255", panelW)
	}

	// Next frame at same window position x=257 (splitter moved to 255, so local x=2 again) -> zero delta, no oscillation!
	router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(257, 50)},
	)
	layoutFrame()
	if panelW != 255 {
		t.Fatalf("panelW after stationary drag = %d, want 255 (oscillation detected)", panelW)
	}

	// Drag 10px left to x=247 -> panelW should become 245
	router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(247, 50)},
	)
	layoutFrame()
	if panelW != 245 {
		t.Fatalf("panelW after -10px drag = %d, want 245", panelW)
	}

	// Release & move away (triggers Leave)
	router.Queue(
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(247, 50)},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(200, 50)},
	)
	layoutFrame()
	if splitter.Dragging() || splitter.Hovered() {
		t.Fatalf("expected dragging=false hovered=false after release/leave, got dragging=%v hovered=%v", splitter.Dragging(), splitter.Hovered())
	}
}

func TestDragSplitterHorizontalResizeAndCancel(t *testing.T) {
	th := theme.New()
	var (
		router   input.Router
		ops      op.Ops
		splitter components.DragSplitter
		splitY   = 200
	)

	layoutFrame := func() layout.Dimensions {
		ops.Reset()
		gtx := splitterContext(&ops, &router, 400, 300)
		off := op.Offset(image.Pt(0, splitY)).Push(gtx.Ops)
		var delta int
		dims := splitter.LayoutHorizontal(gtx, th, &delta)
		off.Pop()
		splitY += delta
		router.Frame(&ops)
		return dims
	}

	if dims := layoutFrame(); dims.Size != image.Pt(400, 6) {
		t.Fatalf("LayoutHorizontal dims = %v, want (400, 6)", dims.Size)
	}

	// Press at y=202, drag up by 25px to y=177
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(100, 202)},
	)
	layoutFrame()

	router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(100, 177)},
	)
	layoutFrame()
	if splitY != 175 {
		t.Fatalf("splitY after -25px drag = %d, want 175", splitY)
	}

	// Cancel stops dragging cleanly
	router.Queue(
		pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse},
	)
	layoutFrame()
	if splitter.Dragging() || splitter.Hovered() {
		t.Fatalf("expected dragging=false hovered=false after cancel, got dragging=%v hovered=%v", splitter.Dragging(), splitter.Hovered())
	}
}

func TestDragSplitterDoubleClickReset(t *testing.T) {
	t.Parallel()

	th := theme.New()
	var (
		router   input.Router
		ops      op.Ops
		splitter components.DragSplitter
		resets   int
	)
	splitter.OnReset = func() { resets++ }

	layoutFrame := func() bool {
		ops.Reset()
		gtx := splitterContext(&ops, &router, 400, 300)
		off := op.Offset(image.Pt(100, 0)).Push(gtx.Ops)
		var delta int
		splitter.LayoutVertical(gtx, th, &delta)
		off.Pop()
		router.Frame(&ops)
		return splitter.ResetRequested()
	}

	layoutFrame()
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(103, 50), Time: 100 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(103, 50), Time: 120 * time.Millisecond},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(103, 50), Time: 250 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(103, 50), Time: 270 * time.Millisecond},
	)
	gotReset := layoutFrame()
	if !gotReset || resets != 1 {
		t.Fatalf("double-click must trigger reset: gotReset=%v resets=%d", gotReset, resets)
	}
	if splitter.Dragging() {
		t.Fatalf("double-click reset must not leave splitter dragging")
	}
}
