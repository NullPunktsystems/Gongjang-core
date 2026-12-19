package components

import (
	"image"
	"image/color"
	"sync"
	"weak"

	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

var (
	hoverTrackMu sync.Mutex
	hoverActive  = map[weak.Pointer[widget.Clickable]]struct{}{}
)

// trackHover updates clk for the current frame, returns its live (hovered, pressed)
// state, and immediately issues op.InvalidateCmd{} on hover enter/exit transitions
// so hover visuals never lag a frame.
func trackHover(gtx layout.Context, clk *widget.Clickable) (hovered, pressed bool) {
	if clk == nil {
		return false, false
	}
	clk.Update(gtx)
	hovered = clk.Hovered()
	pressed = clk.Pressed()

	wp := weak.Make(clk)
	changed := false

	hoverTrackMu.Lock()
	if hovered {
		if _, ok := hoverActive[wp]; !ok {
			hoverActive[wp] = struct{}{}
			changed = true
			if len(hoverActive) > 64 {
				for k := range hoverActive {
					if k.Value() == nil {
						delete(hoverActive, k)
					}
				}
			}
		}
	} else {
		if _, ok := hoverActive[wp]; ok {
			delete(hoverActive, wp)
			changed = true
		}
	}
	hoverTrackMu.Unlock()

	if changed {
		gtx.Execute(op.InvalidateCmd{})
	}
	return hovered, pressed
}

// addPointerCursor registers pointer.CursorPointer inside rect so interactive
// clickable controls display a hand cursor immediately on hover.
func addPointerCursor(gtx layout.Context, rect image.Rectangle) {
	if rect.Empty() {
		return
	}
	st := clip.Rect(rect).Push(gtx.Ops)
	pointer.CursorPointer.Add(gtx.Ops)
	st.Pop()
}

// hoverBorderLift returns a subtly contrasted border color for hovered controls
// that already display BorderStrong at rest, maintaining WCAG AA+ contrast in
// both Precision Dark and Technical Daylight themes.
func hoverBorderLift(th *theme.Theme) color.NRGBA {
	if th == nil {
		return color.NRGBA{}
	}
	if th.Dark {
		return scaleNRGBA(th.Pal.BorderStrong, 1.32)
	}
	return scaleNRGBA(th.Pal.BorderStrong, 0.78)
}
