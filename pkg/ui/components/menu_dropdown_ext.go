package components

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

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
	rowY        map[int]int
	blockerTag  byte
}

func (s *MenuDropdownState) initDefaults() {
	if !s.initialized {
		s.initialized = true
		s.FocusedIdx = -1
		s.OpenSubmenuIdx = -1
		s.List.Axis = layout.Vertical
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

// MenuDropdownWithState renders a flat 1px-bordered desktop dropdown menu that
// clamps to available viewport height (scrolling cleanly at 720p), supports
// keyboard focus highlighting, and renders nested submenu flyouts.
func MenuDropdownWithState(
	gtx layout.Context,
	th *theme.Theme,
	widthDp int,
	items []MenuItem,
	state *MenuDropdownState,
) layout.Dimensions {
	if widthDp <= 0 {
		widthDp = 210
	}
	if state == nil {
		state = &MenuDropdownState{}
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

	checkW := gtx.Dp(unit.Dp(18))
	if state.rowY == nil {
		state.rowY = make(map[int]int, len(items))
	} else {
		clear(state.rowY)
	}

	box := image.Rect(0, 0, w, boxH)
	glassGtx := gtx
	glassGtx.Constraints = layout.Exact(image.Pt(w, boxH))
	menuFill := color.NRGBA{R: 0x16, G: 0x18, B: 0x20, A: 0xF2}
	if !th.Dark {
		menuFill = color.NRGBA{R: 0xF8, G: 0xFA, B: 0xFF, A: 0xF5}
	}
	GlassSurface(glassGtx, th, GlassOpts{
		Radius:       unit.Dp(16),
		Elevated:     true,
		FillOverride: menuFill,
	}, func(gtx layout.Context) layout.Dimensions {
		blocker := clip.Rect(box).Push(gtx.Ops)
		event.Op(gtx.Ops, &state.blockerTag)
		for {
			ev, ok := gtx.Event(pointer.Filter{
				Target: &state.blockerTag,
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
		layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			renderRow := func(gtx layout.Context, i int) layout.Dimensions {
				it := items[i]
				state.rowY[i] = curItemY
				if it.Divider {
					curItemY += divH
					return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						sz := image.Pt(max(0, w-gtx.Dp(unit.Dp(20))), 1)
						paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
						return layout.Dimensions{Size: sz}
					})
				}
				if it.IsHeader {
					curItemY += hdrH
					rect := image.Rect(0, 0, w, hdrH)
					hgtx := gtx
					hgtx.Constraints = layout.Exact(rect.Max)
					layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(hgtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, it.Label)
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Weight = font.SemiBold
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextMuted
						return CenteredLabel(gtx, hdrH, layout.W, lbl)
					})
					return layout.Dimensions{Size: rect.Max}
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

				drawRow := func(gtx layout.Context) layout.Dimensions {
					hovered := false
					if clickable {
						hovered, _ = trackHover(gtx, it.Click)
					}
					if hovered {
						state.FocusedIdx = i
						if hasSub {
							if state.OpenSubmenuIdx != i {
								state.OpenSubmenuIdx = i
								if state.SubmenuState == nil {
									state.SubmenuState = &MenuDropdownState{}
								}
								state.SubmenuState.Reset()
								gtx.Execute(op.InvalidateCmd{})
							}
						} else if state.OpenSubmenuIdx >= 0 {
							state.OpenSubmenuIdx = -1
							gtx.Execute(op.InvalidateCmd{})
						}
					}

					focused := !it.Disabled && (state.FocusedIdx == i || state.OpenSubmenuIdx == i)
					rect := image.Rect(0, 0, w, rowH)
					inX := min(gtx.Dp(unit.Dp(5)), max(0, w/8))
					pillRect := image.Rect(inX, 1, max(inX, w-inX), max(1, rowH-1))
					pillR := themeRadiusPx(gtx, th.RadiusRow, unit.Dp(8), pillRect.Dx(), pillRect.Dy())
					pillRR := clip.UniformRRect(pillRect, pillR)
					if focused {
						selBg := th.Pal.BgActive
						if selBg.A == 0 {
							selBg = th.Pal.BgSelection
						}
						paint.FillShape(gtx.Ops, selBg, pillRR.Op(gtx.Ops))
					} else if hovered {
						paint.FillShape(gtx.Ops, th.Pal.BgHover, pillRR.Op(gtx.Ops))
					}
					if clickable {
						addPointerCursor(gtx, rect)
					}

					rowGtx := gtx
					rowGtx.Constraints = layout.Exact(rect.Max)
					layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(rowGtx, func(gtx layout.Context) layout.Dimensions {
						return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
							rowCols := make([]layout.FlexChild, 0, 4)
							if hasAnyCheck {
								rowCols = append(rowCols, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									sz := float32(gtx.Dp(unit.Dp(12)))
									if it.Checked {
										drawVectorCheck(gtx.Ops, 0, 0, sz, th.Pal.AccentPrimary)
									}
									return layout.Dimensions{Size: image.Pt(checkW, int(sz))}
								}))
							}
							rowCols = append(rowCols, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, it.Label)
								lbl.TextSize = unit.Sp(12)
								lbl.MaxLines = 1
								if it.Disabled {
									lbl.Color = th.Pal.TextMuted
								} else {
									lbl.Color = th.Pal.TextPrimary
								}
								return CenteredLabel(gtx, rowH, layout.W, lbl)
							}))
							if it.Shortcut != "" && !hasSub {
								rowCols = append(rowCols, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Body2(th.Mat, it.Shortcut)
										lbl.TextSize = unit.Sp(12)
										lbl.MaxLines = 1
										lbl.Color = th.Pal.TextMuted
										return CenteredLabel(gtx, rowH, layout.E, lbl)
									})
								}))
							}
							if hasSub {
								rowCols = append(rowCols, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										sz := gtx.Dp(unit.Dp(8))
										col := th.Pal.TextSecondary
										if it.Disabled {
											col = th.Pal.TextMuted
										} else if focused || hovered {
											col = th.Pal.TextPrimary
										}
										drawDisclosureTriangle(gtx.Ops, float32(sz)/2, float32(rowH)/2, float32(sz), false, col)
										return layout.Dimensions{Size: image.Pt(sz, rowH)}
									})
								}))
							}
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, rowCols...)
						})
					})
					return layout.Dimensions{Size: rect.Max}
				}

				if !clickable {
					return drawRow(gtx)
				}
				return it.Click.Layout(gtx, drawRow)
			}

			if scrollable {
				ls := material.List(th.Mat, &state.List)
				ls.AnchorStrategy = material.Overlay
				ls.ScrollbarStyle.Indicator.Color = th.Pal.BorderStrong
				ls.ScrollbarStyle.Indicator.HoverColor = th.Pal.AccentPrimary
				return ls.Layout(gtx, len(items), renderRow)
			}
			return state.List.List.Layout(gtx, len(items), renderRow)
		})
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
			subY := state.rowY[state.OpenSubmenuIdx] - padY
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
			MenuDropdownWithState(sgtx, th, widthDp, subItems, state.SubmenuState)
			subOff.Pop()
		}
	}

	return layout.Dimensions{Size: box.Max}
}
