package workbench

import (
	"image"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func (s *Shell) ensureMenuState(n int) {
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
}

func (s *Shell) ensureDropClicks(n int) {
	if len(s.dropClicks) < n {
		grown := make([]widget.Clickable, n)
		copy(grown, s.dropClicks)
		s.dropClicks = grown
	}
}

func (s *Shell) layoutMenuBar(gtx layout.Context, th *theme.Theme, menus []MenuSpec, interactive bool) layout.Dimensions {
	totalW := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y
	if totalW <= 0 || h <= 0 {
		return layout.Dimensions{Size: image.Pt(max(0, totalW), max(0, h))}
	}

	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(totalW, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, max(0, h-1)),
		Max: image.Pt(totalW, h),
	}.Op())

	s.ensureMenuState(len(menus))
	anyOpen := interactive && s.openMenu >= 0

	cl := clip.Rect{Max: image.Pt(totalW, h)}.Push(gtx.Ops)
	curX := 0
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
				func() { s.SetOpenMenu(idx) },
				func() { s.CloseMenu() },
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

func (s *Shell) layoutMenuOverlay(gtx layout.Context, th *theme.Theme, menuBarH int, menu MenuSpec, menuIdx int) {
	// Escape key dismisses the active dropdown immediately.
	escDismissed := false
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			escDismissed = true
		}
	}
	if escDismissed {
		s.CloseMenu()
		gtx.Execute(op.InvalidateCmd{})
		return
	}

	// Clipped outside-click dismiss backdrop strictly below menuBarH so clicks
	// and hover-switches on top menu bar items pass straight through.
	components.MenuDismissBackdrop(gtx, menuBarH, &s.backdropClick, func() {
		s.CloseMenu()
	})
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

	st := op.Offset(image.Pt(dropX, menuBarH)).Push(gtx.Ops)
	dgtx := gtx
	dgtx.Constraints.Min = image.Point{}
	dgtx.Constraints.Max = image.Pt(max(0, full.X-dropX), max(0, full.Y-menuBarH))

	if menu.CustomDropdown != nil {
		menu.CustomDropdown(dgtx, th, s.CloseMenu)
	} else {
		s.ensureDropClicks(len(menu.Items))
		items := make([]components.MenuItem, 0, len(menu.Items))
		for i, spec := range menu.Items {
			it := components.MenuItem{
				Label:    spec.Label,
				Shortcut: spec.Shortcut,
				Checked:  spec.Checked,
				Divider:  spec.Separator,
				IsHeader: spec.IsHeader,
			}
			if !spec.Disabled && !spec.Separator && !spec.IsHeader {
				onClick := spec.OnClick
				it.Click = &s.dropClicks[i]
				it.OnClick = func() {
					s.CloseMenu()
					if onClick != nil {
						onClick()
					}
				}
			}
			items = append(items, it)
		}
		components.MenuDropdown(dgtx, th, widthDp, items)
	}
	st.Pop()
}
