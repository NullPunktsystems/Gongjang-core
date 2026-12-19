package components_test

import (
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestButtonDisabledIgnoresClicksAndHover(t *testing.T) {
	variants := []components.ButtonVariant{
		components.ButtonPrimary,
		components.ButtonSecondary,
		components.ButtonGhost,
		components.ButtonDanger,
	}

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		mode := "dark"
		if !dark {
			mode = "daylight"
		}

		t.Run(mode, func(t *testing.T) {
			for _, variant := range variants {
				var (
					router  input.Router
					ops     op.Ops
					clk     widget.Clickable
					clicked int
				)

				render := func(disabled bool, sz components.ButtonSize) layout.Dimensions {
					ops.Reset()
					gtx := hoverCtx(&ops, &router, 240, 80)
					dims := components.Button(
						gtx, th, &clk, "Confirm", variant, sz, true,
						func() { clicked++ },
						components.ButtonOpts{Disabled: disabled},
					)
					router.Frame(&ops)
					return dims
				}

				// Frame 1: render disabled button and check dimensions.
				d := render(true, components.ButtonStandard)
				if d.Size.Y != 26 || d.Size.X <= 0 {
					t.Fatalf("variant=%d disabled Standard dims = %v, want width>0 height=26", variant, d.Size)
				}
				if dc := render(true, components.ButtonCompact); dc.Size.Y != 22 || dc.Size.X <= 0 {
					t.Fatalf("variant=%d disabled Compact dims = %v, want width>0 height=22", variant, dc.Size)
				}
				render(true, components.ButtonStandard)

				// Pointer hover + press + release over the disabled button must not hover, set CursorPointer, or click.
				pt := f32.Pt(float32(d.Size.X)/2, float32(d.Size.Y)/2)
				router.Queue(
					pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pt, Time: 10 * time.Millisecond},
					pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pt, Time: 15 * time.Millisecond},
					pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pt, Time: 20 * time.Millisecond},
				)
				render(true, components.ButtonStandard)
				render(true, components.ButtonStandard)

				if clicked != 0 {
					t.Fatalf("variant=%d disabled button invoked onClick %d times, want 0", variant, clicked)
				}
				if clk.Hovered() {
					t.Fatalf("variant=%d disabled button reported Hovered()=true", variant)
				}
				if got := router.Cursor(); got == pointer.CursorPointer {
					t.Fatalf("variant=%d disabled button set CursorPointer", variant)
				}

				// Programmatic pending click must also be drained without invoking onClick.
				clk.Click()
				render(true, components.ButtonStandard)
				if clicked != 0 {
					t.Fatalf("variant=%d disabled button fired queued Click()", variant)
				}

				// Re-enabling must not replay the drained click, and a fresh click must work.
				render(false, components.ButtonStandard)
				if clicked != 0 {
					t.Fatalf("variant=%d re-enabled button replayed drained click", variant)
				}
				clk.Click()
				render(false, components.ButtonStandard)
				if clicked != 1 {
					t.Fatalf("variant=%d enabled button clicked = %d, want 1", variant, clicked)
				}
			}
		})
	}
}
