package components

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

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestSubTabStripDarkAndLightViewports(t *testing.T) {
	labels := []string{"3D Viewport", "Aero Polars", "Propulsion", "Stealth RCS"}
	widths := []int{1440, 1024}

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.Dark = false
			th.Pal = theme.TechnicalDaylight()
		}
		for _, w := range widths {
			clicks := make([]widget.Clickable, len(labels))
			var ops op.Ops
			gtx := layout.Context{
				Ops:         &ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(w, 24)),
			}
			dims := SubTabStrip(gtx, th, clicks, labels, 1, nil)
			if dims.Size.X != w || dims.Size.Y != 24 {
				t.Fatalf("dark=%v width=%d: got dims %+v, want (%d, 24)", dark, w, dims.Size, w)
			}
		}
	}

	// Empty labels returns zero dimensions safely.
	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1440, 24)),
	}
	if d := SubTabStrip(gtx, th, nil, nil, 0, nil); d.Size != (image.Point{}) {
		t.Fatalf("expected zero dims for empty labels, got %+v", d.Size)
	}
}

func TestSubTabStripClickSelectionCallback(t *testing.T) {
	th := theme.New()
	labels := []string{"3D", "Aero", "Struct"}
	clicks := make([]widget.Clickable, len(labels))
	active := 0
	selected := -1

	var router input.Router
	renderFrame := func() {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1440, 24)),
		}
		SubTabStrip(gtx, th, clicks, labels, active, func(idx int) {
			selected = idx
			active = idx
		})
		router.Frame(&ops)
	}

	// Frame 1: register hit areas for all tabs.
	renderFrame()

	// Click inside the second tab ("Aero"): tab 0 ("3D") is ~38px wide (12+14+12),
	// so x=64, y=12 lands squarely inside tab 1.
	pos := f32.Pt(64, 12)
	router.Queue(
		pointer.Event{
			Kind:      pointer.Press,
			Source:    pointer.Mouse,
			PointerID: 1,
			Buttons:   pointer.ButtonPrimary,
			Position:  pos,
			Time:      10 * time.Millisecond,
		},
		pointer.Event{
			Kind:      pointer.Release,
			Source:    pointer.Mouse,
			PointerID: 1,
			Buttons:   0,
			Position:  pos,
			Time:      20 * time.Millisecond,
		},
	)

	// Frame 2: process queued click events.
	renderFrame()

	if selected != 1 || active != 1 {
		t.Fatalf("expected tab 1 selected after click at (64,12), got selected=%d active=%d", selected, active)
	}
}
