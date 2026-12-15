package components_test

import (
	"testing"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestTextPrimitivesDarkAndDaylight(t *testing.T) {
	t.Parallel()

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		gtx := testContext(320, 240)

		lbl := components.Label(th, "Machined Label")
		lbl.TextSize = unit.Sp(8) // Must clamp up to >= 12sp floor.
		if d := lbl.Layout(gtx, th); d.Size.X <= 0 || d.Size.Y <= 0 {
			t.Fatalf("dark=%v Label dims = %v, want positive", dark, d.Size)
		}

		if d := components.CenteredText(gtx, th, 30, layout.Center, lbl); d.Size.Y != 30 {
			t.Fatalf("dark=%v CenteredText height = %d, want 30", dark, d.Size.Y)
		}

		var ed widget.Editor
		ed.SingleLine = true
		if d := components.TextInput(gtx, th, &ed, "Enter value..."); d.Size.Y < 26 || d.Size.X <= 0 {
			t.Fatalf("dark=%v TextInput (empty) dims = %v, want w>0 h>=26", dark, d.Size)
		}
		ed.SetText("12.500")
		if d := components.TextInput(gtx, th, &ed, "Enter value...", components.TextInputOpts{Monospace: true}); d.Size.Y < 26 {
			t.Fatalf("dark=%v TextInput (filled) dims = %v, want h>=26", dark, d.Size)
		}

		var list widget.List
		list.Axis = layout.Vertical
		d := components.ScrollList(gtx, th, &list, 25, func(gtx layout.Context, i int) layout.Dimensions {
			return components.CenteredText(gtx, th, 24, layout.W, components.Label(th, "Row"))
		})
		if d.Size.X <= 0 || d.Size.Y <= 0 {
			t.Fatalf("dark=%v ScrollList dims = %v, want positive", dark, d.Size)
		}
	}
}
