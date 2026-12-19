package workbench

import (
	"image"

	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func (s *Shell) ensureMenuState(n int) {
	if s.menuCloseFn == nil {
		s.menuCloseFn = s.CloseMenu
	}
	if len(s.menuClicks) < n {
		grown := make([]widget.Clickable, n)
		copy(grown, s.menuClicks)
		s.menuClicks = grown
	}
	if len(s.menuOffsets) < n {
		grown := make([]int, n)
		copy(grown, s.menuOffsets)
		s.menuOffsets = grown
	}
	if len(s.menuOpenFns) < n {
		oldLen := len(s.menuOpenFns)
		grown := make([]func(), n)
		copy(grown, s.menuOpenFns)
		for i := oldLen; i < n; i++ {
			idx := i
			grown[i] = func() { s.SetOpenMenu(idx) }
		}
		s.menuOpenFns = grown
	}
}

func (s *Shell) ensureDropClicks(n int) {
	if len(s.dropClicks) < n {
		grown := make([]widget.Clickable, n)
		copy(grown, s.dropClicks)
		s.dropClicks = grown
	}
	if len(s.dropTargets) < n {
		grown := make([]func(), n)
		copy(grown, s.dropTargets)
		s.dropTargets = grown
	}
	if len(s.dropOnClicks) < n {
		oldLen := len(s.dropOnClicks)
		grown := make([]func(), n)
		copy(grown, s.dropOnClicks)
		for i := oldLen; i < n; i++ {
			idx := i
			grown[i] = func() {
				s.CloseMenu()
				if fn := s.dropTargets[idx]; fn != nil {
					fn()
				}
			}
		}
		s.dropOnClicks = grown
	}
}

func (s *Shell) layoutMenuBar(gtx layout.Context, th *theme.Theme, appIcon func(layout.Context, int) layout.Dimensions, menus []MenuSpec, interactive bool) layout.Dimensions {
	totalW := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y
	if totalW <= 0 || h <= 0 {
		return layout.Dimensions{Size: image.Pt(max(0, totalW), max(0, h))}
	}

	paint.FillShape(gtx.Ops, th.Pal.BgWindow, clip.Rect{Max: image.Pt(totalW, h)}.Op())

	s.ensureMenuState(len(menus))
	anyOpen := interactive && s.openMenu >= 0

	cl := clip.Rect{Max: image.Pt(totalW, h)}.Push(gtx.Ops)
	curX := 0
	if appIcon != nil {
		leftPad := gtx.Dp(unit.Dp(10))
		iconSz := min(gtx.Dp(unit.Dp(16)), max(1, h-gtx.Dp(unit.Dp(4))))
		iconGap := gtx.Dp(unit.Dp(8))
		yOff := max(0, (h-iconSz)/2)
		off := op.Offset(image.Pt(leftPad, yOff)).Push(gtx.Ops)
		igtx := gtx
		igtx.Constraints = layout.Exact(image.Pt(iconSz, iconSz))
		appIcon(igtx, iconSz)
		off.Pop()
		curX = leftPad + iconSz + iconGap
	}
	for i, m := range menus {
		s.menuOffsets[i] = curX
		if curX >= totalW {
			break
		}
		idx := i
		off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
		igtx := gtx
		igtx.Constraints.Min = image.Point{}
		igtx.Constraints.Max = image.Pt(max(0, totalW-curX), h)

		var d layout.Dimensions
		if interactive {
			d = components.MenuBarItemInteractive(
				igtx,
				th,
				&s.menuClicks[idx],
				m.Label,
				anyOpen,
				s.openMenu == idx,
				s.menuOpenFns[idx],
				s.menuCloseFn,
			)
		} else {
			d = components.MenuBarItem(igtx, th, nil, m.Label, false, nil)
		}
		off.Pop()
		curX += d.Size.X
	}
	cl.Pop()

	return layout.Dimensions{Size: image.Pt(totalW, h)}
}

func (s *Shell) handleMenuBarGlobalKeys(gtx layout.Context, menus []MenuSpec) {
	if len(menus) == 0 || components.AnyTextInputFocused() {
		return
	}
	toggled := false
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameAlt},
			key.Filter{Name: key.NameF10},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		if s.openMenu >= 0 {
			s.CloseMenu()
		} else {
			s.SetOpenMenu(0)
			if len(menus[0].Items) > 0 {
				s.menuDropState.MoveFocus(s.buildMenuItems(menus[0].Items), +1)
			}
		}
		toggled = true
	}
	if toggled {
		gtx.Execute(op.InvalidateCmd{})
	}
}

func countMenuSpecs(specs []MenuItemSpec) int {
	total := len(specs)
	for _, sp := range specs {
		if len(sp.Submenu) > 0 {
			total += countMenuSpecs(sp.Submenu)
		}
	}
	return total
}

func (s *Shell) buildMenuItems(specs []MenuItemSpec) []components.MenuItem {
	total := countMenuSpecs(specs)
	s.ensureDropClicks(total)
	if cap(s.dropItemsPool) < total {
		s.dropItemsPool = make([]components.MenuItem, total)
	} else {
		s.dropItemsPool = s.dropItemsPool[:total]
	}
	clickIdx := 0
	poolIdx := 0
	return s.buildMenuItemsRec(specs, &clickIdx, &poolIdx)
}

func (s *Shell) buildMenuItemsRec(specs []MenuItemSpec, clickIdx, poolIdx *int) []components.MenuItem {
	start := *poolIdx
	*poolIdx += len(specs)
	items := s.dropItemsPool[start : start+len(specs)]
	for i, spec := range specs {
		ci := *clickIdx
		*clickIdx++
		it := components.MenuItem{
			Label:    spec.Label,
			Shortcut: spec.Shortcut,
			Checked:  spec.Checked,
			Disabled: spec.Disabled,
			Divider:  spec.Separator,
			IsHeader: spec.IsHeader,
		}
		if len(spec.Submenu) > 0 {
			it.Submenu = s.buildMenuItemsRec(spec.Submenu, clickIdx, poolIdx)
		}
		if !spec.Disabled && !spec.Separator && !spec.IsHeader {
			s.dropTargets[ci] = spec.OnClick
			it.Click = &s.dropClicks[ci]
			if len(it.Submenu) == 0 {
				it.OnClick = s.dropOnClicks[ci]
			}
		} else {
			s.dropTargets[ci] = nil
		}
		items[i] = it
	}
	return items
}

func (s *Shell) layoutMenuOverlay(gtx layout.Context, th *theme.Theme, menuBarH int, menus []MenuSpec, menuIdx int) {
	if menuIdx < 0 || menuIdx >= len(menus) {
		return
	}
	menu := menus[menuIdx]
	var items []components.MenuItem
	if menu.CustomDropdown == nil {
		items = s.buildMenuItems(menu.Items)
	}

	// Full keyboard navigation while a menu dropdown is open:
	// Esc closes submenu first then menu; Up/Down moves item focus;
	// Right opens submenu or advances to next menu; Left closes submenu or
	// moves to previous menu; Enter/Return activates focused item.
	navDirty := false
	menuClosed := false
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: key.NameUpArrow},
			key.Filter{Name: key.NameDownArrow},
			key.Filter{Name: key.NameLeftArrow},
			key.Filter{Name: key.NameRightArrow},
			key.Filter{Name: key.NameReturn},
			key.Filter{Name: key.NameEnter},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NameEscape:
			if s.menuDropState.CloseSubmenu() {
				navDirty = true
				continue
			}
			s.CloseMenu()
			navDirty = true
			menuClosed = true
		case key.NameDownArrow:
			if len(items) > 0 && s.menuDropState.MoveFocus(items, +1) {
				navDirty = true
			}
		case key.NameUpArrow:
			if len(items) > 0 && s.menuDropState.MoveFocus(items, -1) {
				navDirty = true
			}
		case key.NameRightArrow:
			if len(items) > 0 && s.menuDropState.OpenSubmenu(items) {
				navDirty = true
				continue
			}
			if len(menus) > 1 {
				next := (menuIdx + 1) % len(menus)
				s.SetOpenMenu(next)
				menuIdx = next
				menu = menus[menuIdx]
				if menu.CustomDropdown == nil {
					items = s.buildMenuItems(menu.Items)
					s.menuDropState.MoveFocus(items, +1)
				} else {
					items = nil
				}
				navDirty = true
			}
		case key.NameLeftArrow:
			if s.menuDropState.CloseSubmenu() {
				navDirty = true
				continue
			}
			if len(menus) > 1 {
				prev := (menuIdx - 1 + len(menus)) % len(menus)
				s.SetOpenMenu(prev)
				menuIdx = prev
				menu = menus[menuIdx]
				if menu.CustomDropdown == nil {
					items = s.buildMenuItems(menu.Items)
					s.menuDropState.MoveFocus(items, +1)
				} else {
					items = nil
				}
				navDirty = true
			}
		case key.NameReturn, key.NameEnter:
			if len(items) > 0 {
				executed, openedSub := s.menuDropState.ActivateFocused(items)
				if executed || openedSub {
					navDirty = true
				}
				if s.openMenu < 0 {
					menuClosed = true
				}
			}
		}
		if menuClosed {
			break
		}
	}
	if navDirty {
		gtx.Execute(op.InvalidateCmd{})
	}
	if menuClosed {
		return
	}

	// Clipped outside-click dismiss backdrop strictly below menuBarH so clicks
	// and hover-switches on top menu bar items pass straight through.
	if s.menuCloseFn == nil {
		s.menuCloseFn = s.CloseMenu
	}
	components.MenuDismissBackdrop(gtx, menuBarH, &s.backdropClick, s.menuCloseFn)
	if s.openMenu < 0 {
		return
	}

	full := gtx.Constraints.Max
	widthDp := menu.WidthDp
	if widthDp <= 0 {
		widthDp = 210
	}
	dropW := min(gtx.Dp(unit.Dp(widthDp)), max(0, full.X))
	dropX := 0
	if menuIdx >= 0 && menuIdx < len(s.menuOffsets) {
		dropX = s.menuOffsets[menuIdx]
	}
	if dropX+dropW > full.X {
		dropX = max(0, full.X-dropW)
	}

	dropY := menuBarH + gtx.Dp(unit.Dp(4))
	st := op.Offset(image.Pt(dropX, dropY)).Push(gtx.Ops)
	dgtx := gtx
	dgtx.Constraints.Min = image.Point{}
	dgtx.Constraints.Max = image.Pt(max(0, full.X-dropX), max(0, full.Y-dropY))

	if menu.CustomDropdown != nil {
		menu.CustomDropdown(dgtx, th, s.CloseMenu)
	} else {
		components.MenuDropdownWithStateAt(dgtx, th, widthDp, items, &s.menuDropState, image.Pt(dropX, dropY))
	}
	st.Pop()
}

func (s *Shell) layoutTabOverflowOverlay(gtx layout.Context, th *theme.Theme, topOffsetPx int) {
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
		s.tabOverflow.Close()
		gtx.Execute(op.InvalidateCmd{})
		return
	}

	components.MenuDismissBackdrop(gtx, topOffsetPx, &s.tabOverflowDrop, func() {
		s.tabOverflow.Close()
	})
	if !s.tabOverflow.Open || len(s.tabOverflowItems) == 0 {
		return
	}

	const widthDp = 200
	full := gtx.Constraints.Max
	dropW := min(gtx.Dp(unit.Dp(widthDp)), max(0, full.X))
	dropX := s.tabOverflowAnchor
	if dropX+dropW > full.X {
		dropX = max(0, full.X-dropW)
	}
	st := op.Offset(image.Pt(dropX, topOffsetPx)).Push(gtx.Ops)
	dgtx := gtx
	dgtx.Constraints.Min = image.Point{}
	dgtx.Constraints.Max = image.Pt(max(0, full.X-dropX), max(0, full.Y-topOffsetPx))
	components.MenuDropdownWithStateAt(dgtx, th, widthDp, s.tabOverflowItems, &s.tabOverflow.DropState, image.Pt(dropX, topOffsetPx))
	st.Pop()
}
