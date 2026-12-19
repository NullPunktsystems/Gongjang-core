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

func TestSegmentedControlDarkLightAndClick(t *testing.T) {
	labels := []string{"SHADED", "WIRE", "X-RAY"}
	for _, dark := range []bool{true, false} {
		for _, full := range []bool{false, true} {
			th := theme.New()
			if !dark {
				th.Dark = false
				th.Pal = theme.TechnicalDaylight()
			}
			clicks := make([]widget.Clickable, 3)
			var ops op.Ops
			gtx := layout.Context{
				Ops:         &ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Constraints{Max: image.Pt(300, 40)},
			}
			dims := SegmentedControl(gtx, th, labels, 0, clicks, SegmentedOpts{FullWidth: full}, nil)
			if dims.Size.X <= 0 || dims.Size.Y != 26 {
				t.Fatalf("dark=%v full=%v: unexpected dims %+v (want h=26)", dark, full, dims.Size)
			}
			if full && dims.Size.X != 300 {
				t.Fatalf("dark=%v full=true: expected width=300, got %d", dark, dims.Size.X)
			}
		}
	}

	// Compact 22dp height matches ButtonCompact
	th := theme.New()
	clicks := make([]widget.Clickable, 3)
	clicked := -1
	var router input.Router
	render := func() layout.Dimensions {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(600, 40)},
		}
		d := SegmentedControl(gtx, th, labels, 0, clicks, SegmentedOpts{HeightDp: unit.Dp(22)}, func(idx int) {
			clicked = idx
		})
		router.Frame(&ops)
		return d
	}
	if d := render(); d.Size.Y != 22 {
		t.Fatalf("compact SegmentedControl height = %d, want 22", d.Size.Y)
	}
	pos := f32.Pt(16, 11)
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
