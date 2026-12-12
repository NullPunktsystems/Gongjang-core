package components

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestSegmentedStripDarkLightAndClick(t *testing.T) {
	labels := []string{"SHADED", "WIRE", "X-RAY"}
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.Dark = false
			th.Pal = theme.TechnicalDaylight()
		}
		clicks := []*widget.Clickable{{}, {}, {}}
		active := []bool{true, false, false}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(600, 40)},
		}
		dims := SegmentedStrip(gtx, th, clicks, labels, active, 24, nil)
		if dims.Size.X <= 0 || dims.Size.Y < 24 {
			t.Fatalf("dark=%v: unexpected dims %+v", dark, dims.Size)
		}
	}

	// Click callback via input.Router
	th := theme.New()
	clicks := []*widget.Clickable{{}, {}, {}}
	active := []bool{true, false, false}
	clicked := -1
	var router input.Router
	render := func() {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(600, 40)},
		}
		SegmentedStrip(gtx, th, clicks, labels, active, 24, func(idx int) {
			clicked = idx
		})
		router.Frame(&ops)
	}
	render()
	pos := f32.Pt(16, 12)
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
	render()
	if clicked != 0 {
		t.Fatalf("expected segment 0 clicked, got %d", clicked)
	}
}
