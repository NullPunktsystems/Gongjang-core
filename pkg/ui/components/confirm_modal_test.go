package components

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestConfirmModalInteractions(t *testing.T) {
	t.Parallel()

	opts := ConfirmModalOpts{
		HeaderTitle:  "Confirm Permanent Delete",
		BadgeLabel:   "PERMANENT",
		BadgeTone:    ToneCritical,
		Title:        `Delete "Prototype A" permanently?`,
		Body:         "This removes /work/proto_a.camber from disk and cannot be undone.",
		ConfirmLabel: "Delete",
		CancelLabel:  "Cancel",
		Destructive:  true,
	}

	clickAt := func(router *input.Router, pt f32.Point) {
		router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pt},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pt},
		)
	}

	renderFrame := func(m *ConfirmModal, router *input.Router, th *theme.Theme, o ConfirmModalOpts) (layout.Dimensions, ConfirmModalAction) {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)),
		}
		dims, act := m.Layout(gtx, th, o)
		router.Frame(&ops)
		return dims, act
	}

	// Dark & Daylight render cleanly.
	for _, dark := range []bool{true, false} {
		var m ConfirmModal
		var router input.Router
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		dims, act := renderFrame(&m, &router, th, opts)
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("dark=%v dims=%+v, want (1280,800)", dark, dims.Size)
		}
		if act != ConfirmModalNone {
			t.Fatalf("dark=%v initial action=%v, want None", dark, act)
		}
	}

	// Esc dismisses.
	{
		var m ConfirmModal
		var router input.Router
		th := theme.New()
		renderFrame(&m, &router, th, opts)
		router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
		_, act := renderFrame(&m, &router, th, opts)
		if act != ConfirmModalCanceled {
			t.Fatalf("Esc action = %v, want Canceled", act)
		}
	}

	// Backdrop click dismisses; click inside card does NOT dismiss.
	{
		var m ConfirmModal
		var router input.Router
		th := theme.New()
		renderFrame(&m, &router, th, opts)

		// Click center of modal card (inside card, not on backdrop).
		clickAt(&router, f32.Pt(640, 390))
		_, act := renderFrame(&m, &router, th, opts)
		if act != ConfirmModalNone {
			t.Fatalf("inside-card click action = %v, want None", act)
		}

		// Click backdrop at top-left outside centered 460dp card.
		clickAt(&router, f32.Pt(20, 20))
		_, act = renderFrame(&m, &router, th, opts)
		if act != ConfirmModalCanceled {
			t.Fatalf("backdrop click action = %v, want Canceled", act)
		}
	}

	// Cancel and Confirm button clicks.
	{
		var m ConfirmModal
		var router input.Router
		th := theme.New()
		renderFrame(&m, &router, th, opts)
		m.cancelClk.Click()
		_, act := renderFrame(&m, &router, th, opts)
		if act != ConfirmModalCanceled {
			t.Fatalf("Cancel button action = %v, want Canceled", act)
		}

		busyOpts := opts
		busyOpts.Busy = true
		m.confirmClk.Click()
		_, act = renderFrame(&m, &router, th, busyOpts)
		if act != ConfirmModalNone {
			t.Fatalf("Busy confirm click action = %v, want None", act)
		}

		m.confirmClk.Click()
		dims, act := renderFrame(&m, &router, th, opts)
		if act != ConfirmModalConfirmed {
			t.Fatalf("Confirm button action = %v, want Confirmed", act)
		}
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("Confirm click returned dims %+v, want (1280,800) so modal stays painted on error/busy transition", dims.Size)
		}
		if _, ok := router.WakeupTime(); !ok {
			t.Fatal("Confirm click must schedule an immediate redraw via op.InvalidateCmd")
		}
	}
}
