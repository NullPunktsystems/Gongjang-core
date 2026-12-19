package components_test

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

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

func TestTextInputFocusTracker(t *testing.T) {
	th := theme.New()
	var router input.Router
	var ops op.Ops
	var ed widget.Editor
	ed.SingleLine = true

	newCtx := func() layout.Context {
		ops.Reset()
		return layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(320, 40)),
		}
	}

	// Frame 1: mount editor and request keyboard focus.
	components.ResetTextInputFocus()
	gtx := newCtx()
	if components.TrackEditorFocus(gtx, nil) {
		t.Fatalf("TrackEditorFocus(nil) = true, want false")
	}
	components.TextInput(gtx, th, &ed, "Filter...")
	gtx.Execute(key.FocusCmd{Tag: &ed})
	router.Frame(&ops)
	if components.AnyTextInputFocused() {
		t.Fatalf("frame 1: AnyTextInputFocused() = true before focus settled, want false")
	}

	// Frame 2: editor is mounted and focused.
	components.ResetTextInputFocus()
	gtx = newCtx()
	components.TextInput(gtx, th, &ed, "Filter...")
	if !components.TrackEditorFocus(gtx, &ed) {
		t.Fatalf("frame 2: TrackEditorFocus(&ed) = false, want true")
	}
	router.Frame(&ops)
	if !components.AnyTextInputFocused() {
		t.Fatalf("frame 2: AnyTextInputFocused() = false, want true")
	}

	// Frame 3: editor is unmounted; tracker must auto-clear to false.
	components.ResetTextInputFocus()
	gtx = newCtx()
	router.Frame(&ops)
	if components.AnyTextInputFocused() {
		t.Fatalf("frame 3: AnyTextInputFocused() = true after unmount, want false")
	}
}
