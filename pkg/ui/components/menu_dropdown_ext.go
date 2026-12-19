package components

import (
	"image"
	"image/color"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// MenuDropdownState retains scroll position, keyboard focus index, and open
// submenu flyout state across frames for MenuDropdownWithState.
type MenuDropdownState struct {
	List           widget.List
	FocusedIdx     int
	OpenSubmenuIdx int
	SubmenuState   *MenuDropdownState
	Scrollable     bool
	LastBoxHeight  int

	initialized bool
	rowY        []int
	blockerTag  byte

	curRowFn  layout.Widget
	curRowCtx menuRowDrawState
}

type menuRowDrawState struct {
	th            *theme.Theme
	items         []MenuItem
	idx           int
	clickable     bool
	hasSub        bool
	hasAnyCheck   bool
	w             int
	rowH          int
	padX          int
	checkW        int
	checkSz       float32
	shortcutGap   int
	triGap        int
	triSz         int
	pillRect      image.Rectangle
	pillR         int
	rowRect       image.Rectangle
	selBg         color.NRGBA
}

func (s *MenuDropdownState) initDefaults() {
	if !s.initialized {
		s.initialized = true
		s.FocusedIdx = -1
		s.OpenSubmenuIdx = -1
		s.List.Axis = layout.Vertical
	}
	if s.curRowFn == nil {
		s.curRowFn = s.drawCurrentRow
	}
}

// Reset clears keyboard focus, closes any open submenu, and scrolls back to top.
func (s *MenuDropdownState) Reset() {
	if s == nil {
		return
	}
	s.initialized = true
	s.FocusedIdx = -1
	s.OpenSubmenuIdx = -1
	s.Scrollable = false
	s.List.Axis = layout.Vertical
	s.List.Position = layout.Position{}
	if s.SubmenuState != nil {
		s.SubmenuState.Reset()
	}
}

// menuItemSelectable reports whether a menu entry can receive keyboard focus or clicks.
func menuItemSelectable(it MenuItem) bool {
	return !it.Divider && !it.IsHeader && !it.Disabled
}

// MoveFocus moves keyboard focus by delta (+1 or -1), skipping dividers,
// section headers, and disabled items, and scrolls the list so the newly
// focused item remains visible.
func (s *MenuDropdownState) MoveFocus(items []MenuItem, delta int) bool {
	if s == nil || len(items) == 0 || delta == 0 {
		return false
	}
	s.initDefaults()

	if s.OpenSubmenuIdx >= 0 && s.OpenSubmenuIdx < len(items) && len(items[s.OpenSubmenuIdx].Submenu) > 0 {
		if s.SubmenuState == nil {
			s.SubmenuState = &MenuDropdownState{}
		}
		return s.SubmenuState.MoveFocus(items[s.OpenSubmenuIdx].Submenu, delta)
	}

	step := 1
	if delta < 0 {
		step = -1
	}
	n := len(items)
	start := s.FocusedIdx
	if start < 0 || start >= n {
		if step > 0 {
			start = -1
		} else {
			start = n
		}
	}
	for range n {
		start = (start + step + n) % n
		if menuItemSelectable(items[start]) {
			s.FocusedIdx = start
			s.scrollFocusedIntoView(n)
			return true
		}
	}
	return false
}

// OpenSubmenu opens the submenu flyout for the currently focused item, if it has one.
func (s *MenuDropdownState) OpenSubmenu(items []MenuItem) bool {
	if s == nil || s.FocusedIdx < 0 || s.FocusedIdx >= len(items) {
		return false
	}
	s.initDefaults()
	it := items[s.FocusedIdx]
	if !menuItemSelectable(it) || len(it.Submenu) == 0 {
		return false
	}
	s.OpenSubmenuIdx = s.FocusedIdx
	if s.SubmenuState == nil {
		s.SubmenuState = &MenuDropdownState{}
	}
	s.SubmenuState.Reset()
	s.SubmenuState.MoveFocus(it.Submenu, +1)
	return true
}

// CloseSubmenu closes any active submenu flyout and reports whether one was open.
func (s *MenuDropdownState) CloseSubmenu() bool {
	if s == nil || s.OpenSubmenuIdx < 0 {
		return false
	}
	s.OpenSubmenuIdx = -1
	if s.SubmenuState != nil {
		s.SubmenuState.Reset()
	}
	return true
}

// ActivateFocused executes the focused item's OnClick callback or opens its
// submenu flyout.
func (s *MenuDropdownState) ActivateFocused(items []MenuItem) (executed bool, openedSubmenu bool) {
	if s == nil || len(items) == 0 {
		return false, false
	}
	s.initDefaults()
	if s.OpenSubmenuIdx >= 0 && s.OpenSubmenuIdx < len(items) && len(items[s.OpenSubmenuIdx].Submenu) > 0 {
		if s.SubmenuState != nil {
			return s.SubmenuState.ActivateFocused(items[s.OpenSubmenuIdx].Submenu)
		}
	}
	if s.FocusedIdx < 0 || s.FocusedIdx >= len(items) {
		return false, false
	}
	it := items[s.FocusedIdx]
	if !menuItemSelectable(it) {
		return false, false
	}
	if len(it.Submenu) > 0 {
		return false, s.OpenSubmenu(items)
	}
	if it.OnClick != nil {
		it.OnClick()
		return true, false
	}
	return false, false
}

func (s *MenuDropdownState) scrollFocusedIntoView(total int) {
	if s.FocusedIdx < 0 || total <= 0 {
		return
	}
	first := s.List.Position.First
	if s.FocusedIdx < first {
		s.List.Position.First = s.FocusedIdx
		s.List.Position.Offset = 0
		s.List.Position.BeforeEnd = s.FocusedIdx < total-1
		return
	}
	visCount := s.List.Position.Count
	if visCount > 1 && s.List.Position.OffsetLast > 0 {
		visCount--
	}
	if visCount <= 0 && s.LastBoxHeight > 0 {
		visCount = max(1, s.LastBoxHeight/26)
	}
	if visCount > 0 && s.FocusedIdx >= first+visCount {
		s.List.Position.First = max(0, s.FocusedIdx-visCount+1)
		s.List.Position.Offset = 0
		s.List.Position.BeforeEnd = s.List.Position.First+visCount < total
	}
}

// MenuDropdownWithState renders a Liquid Glass desktop dropdown menu that
// clamps to available viewport height (scrolling cleanly at 720p), supports
// keyboard focus highlighting, and renders nested submenu flyouts.
func MenuDropdownWithState(
	gtx layout.Context,
	th *theme.Theme,
	widthDp int,
	items []MenuItem,
	state *MenuDropdownState,
) layout.Dimensions {
	return MenuDropdownWithStateAt(gtx, th, widthDp, items, state, image.Point{})
}

// MenuDropdownWithStateAt renders MenuDropdownWithState anchored at screenPos
// so its santokki/liquidglass backdrop refracts the exact pixels beneath it.
func MenuDropdownWithStateAt(
	gtx layout.Context,
	th *theme.Theme,
	widthDp int,
	items []MenuItem,
	state *MenuDropdownState,
	screenPos image.Point,
) layout.Dimensions {
	if widthDp <= 0 {
		widthDp = 210
	}
	blockerTarget := &menuDropdownBlockerTag
	if state == nil {
		state = &MenuDropdownState{}
	} else {
		blockerTarget = &state.blockerTag
	}
	state.initDefaults()
	state.List.Axis = layout.Vertical

	w := gtx.Dp(unit.Dp(widthDp))
	if gtx.Constraints.Max.X > 0 && w > gtx.Constraints.Max.X {
		w = gtx.Constraints.Max.X
	}
	rowH := gtx.Dp(unit.Dp(26))
	hdrH := gtx.Dp(unit.Dp(22))
	divH := gtx.Dp(unit.Dp(9))
	padY := gtx.Dp(unit.Dp(4))
	padX := gtx.Dp(unit.Dp(12))
	divPadX := gtx.Dp(unit.Dp(10))
	divPadY := gtx.Dp(unit.Dp(4))
	checkW := gtx.Dp(unit.Dp(18))
	checkSz := float32(gtx.Dp(unit.Dp(12)))
	shortcutGap := gtx.Dp(unit.Dp(14))
	triGap := gtx.Dp(unit.Dp(10))
	triSz := gtx.Dp(unit.Dp(8))

	hasAnyCheck := false
	naturalContentH := padY * 2
	for _, it := range items {
		if it.Checked {
			hasAnyCheck = true
		}
		switch {
		case it.Divider:
			naturalContentH += divH
		case it.IsHeader:
			naturalContentH += hdrH
		default:
			naturalContentH += rowH
		}
	}

	maxAvailH := gtx.Constraints.Max.Y
	if maxAvailH > gtx.Dp(unit.Dp(8)) {
		maxAvailH -= gtx.Dp(unit.Dp(8))
	}
	boxH := naturalContentH
	scrollable := false
	if maxAvailH > 0 && boxH > maxAvailH {
		boxH = maxAvailH
		scrollable = true
	}
	state.Scrollable = scrollable
	state.LastBoxHeight = boxH

	if cap(state.rowY) < len(items) {
		state.rowY = make([]int, len(items))
	} else {
		state.rowY = state.rowY[:len(items)]
	}

	inX := min(gtx.Dp(unit.Dp(5)), max(0, w/8))
	pillRect := image.Rect(inX, 1, max(inX, w-inX), max(1, rowH-1))
	pillR := themeRadiusPx(gtx, th.RadiusRow, unit.Dp(8), pillRect.Dx(), pillRect.Dy())
	rowRect := image.Rect(0, 0, w, rowH)
	hdrRect := image.Rect(0, 0, w, hdrH)
	divW := max(0, w-2*divPadX)
	selBg := th.Pal.BgActive
	if selBg.A == 0 {
		selBg = th.Pal.BgSelection
	}

	box := image.Rect(0, 0, w, boxH)
	glassGtx := gtx
	glassGtx.Constraints = layout.Exact(image.Pt(w, boxH))
	menuStyle := GlassStyleDarkObsidian
	if !th.Dark {
		menuStyle = GlassStyleFrosted
	}
	GlassSurface(glassGtx, th, GlassOpts{
		Radius:         unit.Dp(14),
		Elevated:       true,
		UseStyle:       true,
		Style:          menuStyle,
		BackdropOffset: screenPos,
		NoBorder:       true,
	}, func(gtx layout.Context) layout.Dimensions {
		blocker := clip.Rect(box).Push(gtx.Ops)
		event.Op(gtx.Ops, blockerTarget)
		for {
			ev, ok := gtx.Event(pointer.Filter{
				Target: blockerTarget,
				Kinds:  pointer.Press | pointer.Release | pointer.Move | pointer.Enter | pointer.Leave,
			})
			if !ok {
				break
			}
			if pe, ok := ev.(pointer.Event); ok {
				if pe.Kind == pointer.Move || pe.Kind == pointer.Enter || pe.Kind == pointer.Leave {
					gtx.Execute(op.InvalidateCmd{})
				}
			}
		}
		blocker.Pop()

		curItemY := padY
		state.curRowCtx = menuRowDrawState{
			th:          th,
			items:       items,
			hasAnyCheck: hasAnyCheck,
			w:           w,
			rowH:        rowH,
			padX:        padX,
			checkW:      checkW,
			checkSz:     checkSz,
			shortcutGap: shortcutGap,
			triGap:      triGap,
			triSz:       triSz,
			pillRect:    pillRect,
			pillR:       pillR,
			rowRect:     rowRect,
			selBg:       selBg,
		}

		renderRow := func(gtx layout.Context, i int) layout.Dimensions {
			it := items[i]
			state.rowY[i] = curItemY
			if it.Divider {
				curItemY += divH
				doff := op.Offset(image.Pt(divPadX, divPadY)).Push(gtx.Ops)
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(divW, 1)}.Op())
				doff.Pop()
				return layout.Dimensions{Size: image.Pt(w, divH)}
			}
			if it.IsHeader {
				curItemY += hdrH
				hoff := op.Offset(image.Pt(padX, 0)).Push(gtx.Ops)
				hgtx := gtx
				hgtx.Constraints = layout.Constraints{
					Min: image.Point{},
					Max: image.Pt(max(0, w-2*padX), hdrH),
				}
				CenteredText(hgtx, th, hdrH, layout.W, LabelStyle{
					Text:     it.Label,
					TextSize: unit.Sp(12),
					Font:     font.Font{Weight: font.SemiBold},
					MaxLines: 1,
					Color:    th.Pal.TextMuted,
				})
				hoff.Pop()
				return layout.Dimensions{Size: hdrRect.Max}
			}
			curItemY += rowH
			hasSub := len(it.Submenu) > 0
			clickable := !it.Disabled && it.Click != nil
			if clickable {
				rowClicked := false
				for it.Click.Clicked(gtx) {
					rowClicked = true
					if hasSub {
						state.OpenSubmenuIdx = i
						state.FocusedIdx = i
						if state.SubmenuState == nil {
							state.SubmenuState = &MenuDropdownState{}
						}
						state.SubmenuState.Reset()
					} else if it.OnClick != nil {
						it.OnClick()
					}
				}
				if rowClicked {
					gtx.Execute(op.InvalidateCmd{})
				}
			}
			state.curRowCtx.idx = i
			state.curRowCtx.clickable = clickable
			state.curRowCtx.hasSub = hasSub
			if !clickable {
				return state.drawCurrentRow(gtx)
			}
			return it.Click.Layout(gtx, state.curRowFn)
		}

		if scrollable {
			layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				ls := material.List(th.Mat, &state.List)
				ls.AnchorStrategy = material.Overlay
				ls.ScrollbarStyle.Indicator.Color = th.Pal.BorderStrong
				ls.ScrollbarStyle.Indicator.HoverColor = th.Pal.AccentPrimary
				return ls.Layout(gtx, len(items), renderRow)
			})
		} else {
			state.List.Position = layout.Position{Count: len(items)}
			for i := range items {
				y := curItemY
				roff := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
				rgtx := gtx
				rgtx.Constraints = layout.Constraints{
					Min: image.Point{},
					Max: image.Pt(w, max(0, boxH-y)),
				}
				renderRow(rgtx, i)
				roff.Pop()
			}
		}
		return layout.Dimensions{Size: box.Max}
	})

	// Render active submenu flyout outside the parent dropdown clip so it can
	// extend cleanly to the right (or flip left if near the right edge).
	if state.OpenSubmenuIdx >= 0 && state.OpenSubmenuIdx < len(items) {
		subItems := items[state.OpenSubmenuIdx].Submenu
		if len(subItems) > 0 {
			if state.SubmenuState == nil {
				state.SubmenuState = &MenuDropdownState{}
			}
			subW := gtx.Dp(unit.Dp(widthDp))
			subX := w - 2
			if gtx.Constraints.Max.X > 0 && subX+subW > gtx.Constraints.Max.X {
				subX = -subW + 2
			}
			subY := 0
			if state.OpenSubmenuIdx < len(state.rowY) {
				subY = state.rowY[state.OpenSubmenuIdx] - padY
			}
			if subY < 0 {
				subY = 0
			}
			subOff := op.Offset(image.Pt(subX, subY)).Push(gtx.Ops)
			sgtx := gtx
			sgtx.Constraints.Min = image.Point{}
			if gtx.Constraints.Max.X > 0 {
				sgtx.Constraints.Max.X = max(subW, gtx.Constraints.Max.X-max(0, subX))
			}
			if gtx.Constraints.Max.Y > 0 {
				sgtx.Constraints.Max.Y = max(rowH*2, gtx.Constraints.Max.Y-subY)
			}
			MenuDropdownWithStateAt(sgtx, th, widthDp, subItems, state.SubmenuState, screenPos.Add(image.Pt(subX, subY)))
			subOff.Pop()
		}
	}

	return layout.Dimensions{Size: box.Max}
}

func (s *MenuDropdownState) drawCurrentRow(gtx layout.Context) layout.Dimensions {
	c := &s.curRowCtx
	i := c.idx
	it := c.items[i]
	th := c.th

	hovered := false
	if c.clickable {
		hovered, _ = trackHover(gtx, it.Click)
	}
	if hovered {
		s.FocusedIdx = i
		if c.hasSub {
			if s.OpenSubmenuIdx != i {
				s.OpenSubmenuIdx = i
				if s.SubmenuState == nil {
					s.SubmenuState = &MenuDropdownState{}
				}
				s.SubmenuState.Reset()
				gtx.Execute(op.InvalidateCmd{})
			}
		} else if s.OpenSubmenuIdx >= 0 {
			s.OpenSubmenuIdx = -1
			gtx.Execute(op.InvalidateCmd{})
		}
	}

	focused := !it.Disabled && (s.FocusedIdx == i || s.OpenSubmenuIdx == i)
	if focused {
		pillRR := clip.UniformRRect(c.pillRect, c.pillR)
		paint.FillShape(gtx.Ops, c.selBg, pillRR.Op(gtx.Ops))
	} else if hovered {
		pillRR := clip.UniformRRect(c.pillRect, c.pillR)
		paint.FillShape(gtx.Ops, th.Pal.BgHover, pillRR.Op(gtx.Ops))
	}
	if c.clickable {
		addPointerCursor(gtx, c.rowRect)
	}

	curX := c.padX
	if c.hasAnyCheck {
		if it.Checked {
			checkY := max(0, (c.rowH-int(c.checkSz))/2)
			drawVectorCheck(gtx.Ops, float32(curX), float32(checkY), c.checkSz, th.Pal.AccentPrimary)
		}
		curX += c.checkW
	}

	rightReserve := 0
	if c.hasSub {
		col := th.Pal.TextSecondary
		if it.Disabled {
			col = th.Pal.TextMuted
		} else if focused || hovered {
			col = th.Pal.TextPrimary
		}
		triX := c.w - c.padX - c.triSz
		drawDisclosureTriangle(gtx.Ops, float32(triX)+float32(c.triSz)/2, float32(c.rowH)/2, float32(c.triSz), false, col)
		rightReserve = c.triGap + c.triSz
	} else if it.Shortcut != "" {
		macro := op.Record(gtx.Ops)
		sgtx := gtx
		sgtx.Constraints = layout.Constraints{
			Min: image.Point{},
			Max: image.Pt(max(0, c.w-c.padX-curX), c.rowH),
		}
		sd := CenteredText(sgtx, th, c.rowH, layout.W, LabelStyle{
			Text:     it.Shortcut,
			TextSize: unit.Sp(12),
			MaxLines: 1,
			Color:    th.Pal.TextMuted,
		})
		call := macro.Stop()
		sx := max(curX, c.w-c.padX-sd.Size.X)
		soff := op.Offset(image.Pt(sx, 0)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		soff.Pop()
		rightReserve = c.shortcutGap + sd.Size.X
	}

	labelMaxW := max(0, c.w-c.padX-rightReserve-curX)
	lblCol := th.Pal.TextPrimary
	if it.Disabled {
		lblCol = th.Pal.TextMuted
	}
	loff := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{
		Min: image.Point{},
		Max: image.Pt(labelMaxW, c.rowH),
	}
	CenteredText(lgtx, th, c.rowH, layout.W, LabelStyle{
		Text:     it.Label,
		TextSize: unit.Sp(12),
		MaxLines: 1,
		Color:    lblCol,
	})
	loff.Pop()
	return layout.Dimensions{Size: c.rowRect.Max}
}
