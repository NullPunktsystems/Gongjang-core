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
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestHoverTooltipZeroAllocIdle(t *testing.T) {
	th := theme.New()
	var (
		state  components.TooltipState
		router input.Router
		ops    op.Ops
	)
	child := func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(80, 28)}
	}
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(320, 120)),
	}

	// Warm up one frame so TooltipState initializes its filter and ops buffer grows.
	components.HoverTooltip(gtx, th, &state, "Select Tool (V)", child)
	router.Frame(&ops)

	allocs := testing.AllocsPerRun(50, func() {
		ops.Reset()
		gtx.Ops = &ops
		components.HoverTooltip(gtx, th, &state, "Select Tool (V)", child)
	})
	if allocs != 0 {
		t.Fatalf("HoverTooltip idle allocs = %.1f, want 0", allocs)
	}
}

func TestHoverTooltipClickableZeroAllocIdle(t *testing.T) {
	th := theme.New()
	var (
		clk    widget.Clickable
		router input.Router
		ops    op.Ops
	)
	child := func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(80, 28)}
	}
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(320, 120)),
	}

	components.HoverTooltipClickable(gtx, th, &clk, "Move Tool (G)", child)
	router.Frame(&ops)

	allocs := testing.AllocsPerRun(50, func() {
		ops.Reset()
		gtx.Ops = &ops
		components.HoverTooltipClickable(gtx, th, &clk, "Move Tool (G)", child)
	})
	if allocs != 0 {
		t.Fatalf("HoverTooltipClickable idle allocs = %.1f, want 0", allocs)
	}
}

func TestHoverTooltipHoverAndClickPassthrough(t *testing.T) {
	t.Parallel()

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		var (
			state   components.TooltipState
			clk     widget.Clickable
			clicked bool
			router  input.Router
			ops     op.Ops
		)
		step := func(evs ...pointer.Event) {
			for _, e := range evs {
				router.Queue(e)
			}
			ops.Reset()
			gtx := layout.Context{
				Ops:         &ops,
				Source:      router.Source(),
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(320, 160)),
			}
			components.HoverTooltip(gtx, th, &state, "Toggle Symmetry Mirror", func(gtx layout.Context) layout.Dimensions {
				for clk.Clicked(gtx) {
					clicked = true
				}
				bgtx := gtx
				bgtx.Constraints = layout.Exact(image.Pt(80, 28))
				return clk.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Pt(80, 28)}
				})
			}, components.TooltipOpts{Placement: components.TooltipRight})
			router.Frame(&ops)
		}

		// Frame 1: idle.
		step()
		if state.Hovered() {
			t.Fatalf("expected Hovered=false at rest")
		}

		// Frame 2: pointer enters target -> tooltip becomes active and invalidates.
		step(pointer.Event{
			Kind:     pointer.Move,
			Source:   pointer.Mouse,
			Position: f32.Pt(20, 14),
			Time:     10 * time.Millisecond,
		})
		if !state.Hovered() {
			t.Fatalf("expected Hovered=true on pointer enter")
		}
		if _, ok := router.WakeupTime(); !ok {
			t.Fatalf("expected op.InvalidateCmd on tooltip hover enter")
		}

		// Frame 3: click inside target must still pass through to child Clickable.
		step(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(20, 14), Time: 20 * time.Millisecond},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(20, 14), Time: 40 * time.Millisecond},
		)
		if !clicked {
			t.Fatalf("child Clickable inside HoverTooltip did not receive click")
		}

		// Frame 4: pointer leaves target -> tooltip hides and invalidates.
		step(pointer.Event{
			Kind:     pointer.Move,
			Source:   pointer.Mouse,
			Position: f32.Pt(250, 120),
			Time:     60 * time.Millisecond,
		})
		if state.Hovered() {
			t.Fatalf("expected Hovered=false after pointer leave")
		}
	}
}
