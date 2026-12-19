package components

import (
	"image"
	"sync"
	"weak"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// TabOverflowState retains interactive state for a horizontal tab strip's
// overflow "..." trigger button and its popup dropdown menu.
type TabOverflowState struct {
	Open       bool
	Btn        widget.Clickable
	ItemClicks []widget.Clickable
	DropState  MenuDropdownState
}

// Close closes the overflow dropdown and resets dropdown focus.
func (s *TabOverflowState) Close() {
	if s == nil {
		return
	}
	s.Open = false
	s.DropState.Reset()
}

// EnsureClicks grows ItemClicks to at least n entries.
func (s *TabOverflowState) EnsureClicks(n int) {
	if len(s.ItemClicks) < n {
		grown := make([]widget.Clickable, n)
		copy(grown, s.ItemClicks)
		s.ItemClicks = grown
	}
}

type tabOverflowEntry struct {
	ref   weak.Pointer[widget.Clickable]
	state *TabOverflowState
}

var (
	tabOverflowMu    sync.Mutex
	tabOverflowCache = make(map[*widget.Clickable]tabOverflowEntry)
)

// tabOverflowStateFor returns a leak-free retained TabOverflowState keyed by
// the first Clickable in a tab strip's slice so existing stateless signatures
// (DocTabBar, BottomTabStrip, SubTabStrip) gain overflow dropdown support.
func tabOverflowStateFor(clicks []widget.Clickable) *TabOverflowState {
	if len(clicks) == 0 {
		return nil
	}
	k := &clicks[0]
	tabOverflowMu.Lock()
	defer tabOverflowMu.Unlock()
	if ent, ok := tabOverflowCache[k]; ok && ent.ref.Value() == k {
		return ent.state
	}
	if len(tabOverflowCache) > 256 {
		for ck, ent := range tabOverflowCache {
			if ent.ref.Value() == nil {
				delete(tabOverflowCache, ck)
			}
		}
	}
	st := &TabOverflowState{}
	tabOverflowCache[k] = tabOverflowEntry{
		ref:   weak.Make(k),
		state: st,
	}
	return st
}

// VisibleTabWindow computes the widest contiguous tab range [start, end)
// containing activeIdx that fits within maxW pixels.
func VisibleTabWindow(tabWidths []int, activeIdx, maxW int) (startIdx, endIdx int) {
	n := len(tabWidths)
	if n == 0 || maxW <= 0 {
		return 0, 0
	}
	sumW := 0
	for _, tw := range tabWidths {
		sumW += tw
	}
	if sumW <= maxW {
		return 0, n
	}
	if activeIdx < 0 || activeIdx >= n {
		activeIdx = 0
	}
	startIdx = activeIdx
	endIdx = activeIdx + 1
	used := tabWidths[activeIdx]
	for {
		progressed := false
		if endIdx < n && used+tabWidths[endIdx] <= maxW {
			used += tabWidths[endIdx]
			endIdx++
			progressed = true
		}
		if startIdx > 0 && used+tabWidths[startIdx-1] <= maxW {
			startIdx--
			used += tabWidths[startIdx]
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return startIdx, endIdx
}

// TabOverflowButtonWidthDp is the canonical width of the "..." overflow trigger.
const TabOverflowButtonWidthDp = unit.Dp(28)

// LayoutTabOverflowButton renders a compact "..." trigger button at height h.
// Clicking toggles state.Open and invalidates for repaint.
func LayoutTabOverflowButton(
	gtx layout.Context,
	th *theme.Theme,
	state *TabOverflowState,
	h int,
) layout.Dimensions {
	w := gtx.Dp(TabOverflowButtonWidthDp)
	if gtx.Constraints.Max.X > 0 && w > gtx.Constraints.Max.X {
		w = gtx.Constraints.Max.X
	}
	if w <= 0 || h <= 0 || state == nil {
		return layout.Dimensions{Size: image.Pt(max(0, w), max(0, h))}
	}
	toggled := false
	for state.Btn.Clicked(gtx) {
		state.Open = !state.Open
		state.DropState.Reset()
		toggled = true
	}
	if toggled {
		gtx.Execute(op.InvalidateCmd{})
	}
	bgtx := gtx
	bgtx.Constraints = layout.Exact(image.Pt(w, h))
	return state.Btn.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
		hovered, _ := trackHover(gtx, &state.Btn)
		rect := image.Rect(0, 0, w, h)
		if state.Open {
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
		} else if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
		}
		addPointerCursor(gtx, rect)
		lbl := material.Body2(th.Mat, "...")
		lbl.TextSize = unit.Sp(12)
		lbl.Font.Weight = font.SemiBold
		lbl.MaxLines = 1
		if state.Open || hovered {
			lbl.Color = th.Pal.TextPrimary
		} else {
			lbl.Color = th.Pal.TextSecondary
		}
		return CenteredLabel(gtx, h, layout.Center, lbl)
	})
}

// BuildTabOverflowItems builds MenuItem entries for all tabs hidden outside
// [startIdx, endIdx).
func BuildTabOverflowItems(
	state *TabOverflowState,
	labels []string,
	activeIdx int,
	startIdx, endIdx int,
	disabled []bool,
	onSelect func(int),
) []MenuItem {
	if state == nil || len(labels) == 0 {
		return nil
	}
	hiddenCount := startIdx + max(0, len(labels)-endIdx)
	if hiddenCount <= 0 {
		return nil
	}
	state.EnsureClicks(hiddenCount)
	items := make([]MenuItem, 0, hiddenCount)
	ci := 0
	appendTab := func(i int) {
		idx := i
		isDisabled := i < len(disabled) && disabled[i]
		it := MenuItem{
			Label:    labels[i],
			Checked:  i == activeIdx,
			Disabled: isDisabled,
		}
		if !isDisabled {
			it.Click = &state.ItemClicks[ci]
			it.OnClick = func() {
				state.Close()
				if onSelect != nil {
					onSelect(idx)
				}
			}
		}
		ci++
		items = append(items, it)
	}
	for i := 0; i < startIdx && i < len(labels); i++ {
		appendTab(i)
	}
	for i := max(0, endIdx); i < len(labels); i++ {
		appendTab(i)
	}
	return items
}

// deferTabOverflowPopup schedules the overflow dropdown popup above or below a
// standalone tab strip using op.Defer so it paints over sibling panels.
func deferTabOverflowPopup(
	gtx layout.Context,
	th *theme.Theme,
	state *TabOverflowState,
	anchorX int,
	barH int,
	totalW int,
	openAbove bool,
	items []MenuItem,
) {
	if state == nil || !state.Open || len(items) == 0 {
		return
	}
	// Escape closes the overflow dropdown.
	escClosed := false
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			escClosed = true
		}
	}
	if escClosed {
		state.Close()
		gtx.Execute(op.InvalidateCmd{})
		return
	}

	const widthDp = 190
	dropW := gtx.Dp(unit.Dp(widthDp))
	dropX := anchorX
	if dropX+dropW > totalW {
		dropX = max(0, totalW-dropW)
	}

	m := op.Record(gtx.Ops)
	dropY := barH
	if openAbove {
		estH := min(gtx.Dp(unit.Dp(260)), len(items)*gtx.Dp(unit.Dp(26))+gtx.Dp(unit.Dp(8)))
		dropY = -estH
	}
	st := op.Offset(image.Pt(dropX, dropY)).Push(gtx.Ops)
	dgtx := gtx
	dgtx.Constraints.Min = image.Point{}
	dgtx.Constraints.Max = image.Pt(max(dropW, totalW-dropX), gtx.Dp(unit.Dp(280)))
	MenuDropdownWithState(dgtx, th, widthDp, items, &state.DropState)
	st.Pop()
	op.Defer(gtx.Ops, m.Stop())
}

// measureTabWidths measures natural horizontal widths (including padX on each side)
// for a list of tab labels at 12sp.
func measureTabWidths(gtx layout.Context, th *theme.Theme, labels []string, activeIdx, totalW, h, padX int) ([]int, int) {
	widths := make([]int, len(labels))
	sumW := 0
	var scratch op.Ops
	for i, title := range labels {
		sgtx := gtx
		sgtx.Ops = &scratch
		sgtx.Constraints.Min = image.Point{}
		sgtx.Constraints.Max = image.Pt(max(1, totalW), max(1, h))
		lbl := material.Body2(th.Mat, title)
		lbl.TextSize = unit.Sp(12)
		lbl.MaxLines = 1
		if i == activeIdx {
			lbl.Font.Weight = font.SemiBold
		}
		d := lbl.Layout(sgtx)
		tw := d.Size.X + padX*2
		widths[i] = tw
		sumW += tw
	}
	return widths, sumW
}
