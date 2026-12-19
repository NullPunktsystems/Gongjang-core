package components

import (
	"image"
	"image/color"
	"math"

	"github.com/NullPunktsystems/santokki/f32"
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

// MenuBarHeightDp is the canonical compact desktop menu bar height.
const MenuBarHeightDp = unit.Dp(26)

var menuDropdownBlockerTag byte

// CenteredLabel lays out lbl with relaxed Min constraints so Gio never
// stretches the label box to h and pins glyphs to y=0, then optically centers
// the cap-height/baseline band vertically inside height h.
func CenteredLabel(gtx layout.Context, h int, alignX layout.Direction, lbl material.LabelStyle) layout.Dimensions {
	if h <= 0 {
		h = gtx.Constraints.Max.Y
	}
	macro := op.Record(gtx.Ops)
	mgtx := gtx
	mgtx.Constraints.Min = image.Point{}
	if h > 0 && (mgtx.Constraints.Max.Y == 0 || mgtx.Constraints.Max.Y > h) {
		mgtx.Constraints.Max.Y = h
	}
	dims := lbl.Layout(mgtx)
	call := macro.Stop()

	if h < dims.Size.Y {
		h = dims.Size.Y
	}
	w := max(dims.Size.X, gtx.Constraints.Min.X)

	var offX int
	switch alignX {
	case layout.Center, layout.N, layout.S:
		if w > dims.Size.X {
			offX = (w - dims.Size.X) / 2
		}
	case layout.E, layout.NE, layout.SE:
		if w > dims.Size.X {
			offX = w - dims.Size.X
		}
	}

	// dims.Baseline is the distance from the bottom of dims.Size.Y up to the
	// baseline, so ascent = dims.Size.Y - dims.Baseline is the distance from
	// y=0 down to the baseline. Capital letters in gofont sit in roughly
	// [0.22*ascent .. 1.0*ascent], whose optical center is ~0.61*ascent.
	ascent := dims.Size.Y - dims.Baseline
	var offY int
	if ascent > 0 {
		visualCenter := float64(ascent) * 0.61
		offY = int(math.Round(float64(h)/2.0 - visualCenter))
	} else {
		offY = (h - dims.Size.Y) / 2
	}
	if offY < 0 {
		offY = 0
	}

	stack := op.Offset(image.Pt(offX, offY)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	stack.Pop()

	return layout.Dimensions{
		Size:     image.Pt(w, h),
		Baseline: max(0, h-(offY+ascent)),
	}
}

// HRow lays out children in a fixed-height horizontal row (h pixels tall) with
// horizontal padding padH. It clears Constraints.Min.Y to 0 and caps Max.Y to h
// before invoking layout.Flex{Axis: Horizontal, Alignment: Middle}, making the
// Gio layout.Exact + layout.Flex top-pinning bug structurally impossible, then
// vertically centers the resulting row inside height h.
func HRow(gtx layout.Context, h int, padH unit.Dp, children ...layout.FlexChild) layout.Dimensions {
	if h <= 0 {
		h = gtx.Constraints.Max.Y
	}
	rowGtx := gtx
	rowGtx.Constraints.Min.Y = 0
	if h > 0 {
		rowGtx.Constraints.Max.Y = h
	}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: padH, Right: padH}.Layout(rowGtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{
			Axis:      layout.Horizontal,
			Alignment: layout.Middle,
		}.Layout(gtx, children...)
	})
	call := macro.Stop()

	if h < dims.Size.Y {
		h = dims.Size.Y
	}
	offY := (h - dims.Size.Y) / 2
	stack := op.Offset(image.Pt(0, offY)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	stack.Pop()

	w := max(dims.Size.X, gtx.Constraints.Min.X)
	return layout.Dimensions{Size: image.Pt(w, h)}
}

// drawDisclosureTriangle draws a crisp filled vector disclosure triangle
// (pointing down when expanded, right when collapsed) so zero font-glyph tofu
// can ever appear regardless of font weight or platform font coverage.
func drawDisclosureTriangle(ops *op.Ops, cx, cy, sz float32, expanded bool, col color.NRGBA) {
	var p clip.Path
	p.Begin(ops)
	r := sz * 0.5
	if expanded {
		p.MoveTo(f32.Pt(cx-r, cy-r*0.55))
		p.LineTo(f32.Pt(cx+r, cy-r*0.55))
		p.LineTo(f32.Pt(cx, cy+r*0.75))
	} else {
		p.MoveTo(f32.Pt(cx-r*0.55, cy-r))
		p.LineTo(f32.Pt(cx+r*0.75, cy))
		p.LineTo(f32.Pt(cx-r*0.55, cy+r))
	}
	p.Close()
	paint.FillShape(ops, col, clip.Outline{Path: p.End()}.Op())
}

// drawVectorCheck draws a crisp stroked vector checkmark inside a box of size sz.
func drawVectorCheck(ops *op.Ops, x, y, sz float32, col color.NRGBA) {
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(f32.Pt(x+sz*0.18, y+sz*0.52))
	p.LineTo(f32.Pt(x+sz*0.42, y+sz*0.76))
	p.LineTo(f32.Pt(x+sz*0.84, y+sz*0.26))
	paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: max(1.5, sz*0.15)}.Op())
}

// MenuItem defines a single entry, section header, or divider inside a desktop IDE MenuDropdown.
type MenuItem struct {
	Label    string
	Shortcut string
	Checked  bool
	Disabled bool
	Divider  bool
	IsHeader bool
	Submenu  []MenuItem
	Click    *widget.Clickable
	OnClick  func()
}

// ToolButton is a compatibility forwarding alias for Trace callers;
// new code should call Button(..., ButtonGhost, ButtonCompact, active, onClick).
func ToolButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, active bool, onClick func()) layout.Dimensions {
	return Button(gtx, th, clk, label, ButtonGhost, ButtonCompact, active, onClick)
}

// ToolSep renders a crisp 1px x 18dp vertical toolbar divider with 5dp horizontal margin.
func ToolSep(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	h := gtx.Dp(unit.Dp(18))
	return layout.Inset{Left: unit.Dp(5), Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := image.Pt(1, h)
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
		return layout.Dimensions{Size: sz}
	})
}

// MenuBarItem renders a crisp 26dp desktop menu bar trigger (File, Edit, View, ...).
func MenuBarItem(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, open bool, onClick func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onClick != nil {
				onClick()
			}
		}
	}
	h := gtx.Dp(MenuBarHeightDp)

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered, _ := trackHover(gtx, clk)
		macro := op.Record(gtx.Ops)
		innerGtx := gtx
		innerGtx.Constraints.Min = image.Point{}
		innerGtx.Constraints.Max.Y = h
		dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(innerGtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12)
			lbl.MaxLines = 1
			if open || hovered {
				lbl.Color = th.Pal.TextPrimary
			} else {
				lbl.Color = th.Pal.TextSecondary
			}
			return CenteredLabel(gtx, h, layout.Center, lbl)
		})
		call := macro.Stop()

		w := max(dims.Size.X, gtx.Constraints.Min.X)
		if gtx.Constraints.Max.X > 0 && w > gtx.Constraints.Max.X {
			w = gtx.Constraints.Max.X
		}
		rect := image.Rect(0, 0, w, h)
		pillRect := image.Rect(0, gtx.Dp(unit.Dp(2)), w, max(gtx.Dp(unit.Dp(2)), h-gtx.Dp(unit.Dp(2))))
		pillR := themeRadiusPx(gtx, th.RadiusRow, unit.Dp(8), pillRect.Dx(), pillRect.Dy())
		pillRR := clip.UniformRRect(pillRect, pillR)
		if open {
			bg := th.Pal.BgActive
			if bg.A == 0 {
				bg = th.Pal.BgSelection
			}
			paint.FillShape(gtx.Ops, bg, pillRR.Op(gtx.Ops))
		} else if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, pillRR.Op(gtx.Ops))
		}
		if clk != nil {
			addPointerCursor(gtx, rect)
		}
		cl := clip.Rect(rect).Push(gtx.Ops)
		offX := max(0, (w-dims.Size.X)/2)
		st := op.Offset(image.Pt(offX, 0)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
		cl.Pop()
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// MenuBarItemInteractive renders a MenuBarItem with standard desktop 1-click
// toggle and hover-to-switch behavior:
//   - Clicking toggles this menu open/closed in 1 click.
//   - When anyMenuOpen is true and this menu is not open, hovering immediately
//     switches to this menu on the same frame and invalidates for repaint.
func MenuBarItemInteractive(
	gtx layout.Context,
	th *theme.Theme,
	clk *widget.Clickable,
	label string,
	anyMenuOpen bool,
	isThisOpen bool,
	onOpen func(),
	onClose func(),
) layout.Dimensions {
	clicked := false
	if clk != nil {
		for clk.Clicked(gtx) {
			clicked = true
		}
	}
	renderOpen := isThisOpen
	if clicked {
		if isThisOpen {
			renderOpen = false
			if onClose != nil {
				onClose()
			}
		} else {
			renderOpen = true
			if onOpen != nil {
				onOpen()
			}
		}
		gtx.Execute(op.InvalidateCmd{})
	} else if anyMenuOpen && !isThisOpen && clk != nil && clk.Hovered() {
		renderOpen = true
		if onOpen != nil {
			onOpen()
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	return MenuBarItem(gtx, th, clk, label, renderOpen, nil)
}

// MenuDismissBackdrop lays out a press-outside dismiss hit area strictly clipped
// to [0, excludeTopPx .. full.X, full.Y] so pointer Move/Enter/Press events on
// the top menu bar pass straight through to MenuBarItemInteractive.
func MenuDismissBackdrop(
	gtx layout.Context,
	excludeTopPx int,
	clk *widget.Clickable,
	onDismiss func(),
) layout.Dimensions {
	full := gtx.Constraints.Max
	if excludeTopPx < 0 {
		excludeTopPx = 0
	}
	if excludeTopPx >= full.Y || clk == nil {
		return layout.Dimensions{Size: full}
	}
	remH := full.Y - excludeTopPx
	st := op.Offset(image.Pt(0, excludeTopPx)).Push(gtx.Ops)
	area := clip.Rect{Max: image.Pt(full.X, remH)}.Push(gtx.Ops)
	event.Op(gtx.Ops, clk)
	dismissed := false
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: clk,
			Kinds:  pointer.Press | pointer.Release,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		if pe.Kind == pointer.Press {
			dismissed = true
		}
	}
	area.Pop()
	st.Pop()
	if dismissed {
		if onDismiss != nil {
			onDismiss()
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	return layout.Dimensions{Size: full}
}

// MenuDropdown renders a flat 1px-bordered crisp desktop dropdown menu.
// When height exceeds available viewport space (e.g. at 720p), it clamps and
// scrolls cleanly. For retained scroll, keyboard focus, and submenu state,
// call MenuDropdownWithState.
func MenuDropdown(gtx layout.Context, th *theme.Theme, widthDp int, items []MenuItem) layout.Dimensions {
	return MenuDropdownWithState(gtx, th, widthDp, items, nil)
}

// DocTabBar renders a classic 25dp desktop IDE document tab strip. The active
// tab has a 2px steel-blue top accent bar and 1px side borders seamlessly
// joining the canvas below; inactive tabs sit above a crisp 1px baseline.
// When tabs exceed available width, DocTabBar automatically windows around
// activeIdx so the active tab is ALWAYS visible and never clipped off-screen.
func DocTabBar(gtx layout.Context, th *theme.Theme, tabs []string, activeIdx int, clicks []widget.Clickable, onSelect func(int)) layout.Dimensions {
	h := gtx.Dp(unit.Dp(24))
	totalW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(totalW, h)}.Op())
	// Crisp 1px bottom baseline across the full strip
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, h-1),
		Max: image.Pt(totalW, h),
	}.Op())

	if len(tabs) == 0 || totalW <= 0 {
		return layout.Dimensions{Size: image.Pt(totalW, h)}
	}
	if activeIdx < 0 || activeIdx >= len(tabs) {
		activeIdx = 0
	}

	// Measure each tab's natural width using a scratch ops buffer
	padX := gtx.Dp(unit.Dp(10))
	tabWidths, sumW := measureTabWidths(gtx, th, tabs, activeIdx, totalW, h, padX)

	overflowState := tabOverflowStateFor(clicks)
	overflowBtnW := gtx.Dp(TabOverflowButtonWidthDp)
	hasOverflow := sumW > totalW && overflowState != nil && totalW > overflowBtnW
	availW := totalW
	if hasOverflow {
		availW = max(0, totalW-overflowBtnW)
	}
	startIdx, endIdx := VisibleTabWindow(tabWidths, activeIdx, availW)
	hasOverflow = hasOverflow && (startIdx > 0 || endIdx < len(tabs))
	if !hasOverflow && overflowState != nil {
		overflowState.Close()
	}

	barGtx := gtx
	barGtx.Constraints.Min = image.Pt(totalW, h)
	barGtx.Constraints.Max = image.Pt(totalW, h)

	children := make([]layout.FlexChild, 0, endIdx-startIdx+1)
	usedTabsW := 0
	for i := startIdx; i < endIdx; i++ {
		idx := i
		txt := tabs[i]
		usedTabsW += tabWidths[i]
		var clk *widget.Clickable
		if idx < len(clicks) {
			clk = &clicks[idx]
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if clk != nil {
				for clk.Clicked(gtx) {
					if onSelect != nil {
						onSelect(idx)
					}
				}
			}
			isActive := idx == activeIdx
			drawTab := func(gtx layout.Context) layout.Dimensions {
				hovered, _ := trackHover(gtx, clk)
				macro := op.Record(gtx.Ops)
				tgtx := gtx
				tgtx.Constraints.Min = image.Point{}
				tgtx.Constraints.Max.Y = h
				dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, txt)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					if isActive {
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
					} else {
						lbl.Color = th.Pal.TextSecondary
						if hovered {
							lbl.Color = th.Pal.TextPrimary
						}
					}
					return CenteredLabel(gtx, h, layout.Center, lbl)
				})
				call := macro.Stop()

				tw := dims.Size.X
				if isActive {
					paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{
						Min: image.Pt(0, max(0, h-2)),
						Max: image.Pt(tw, h),
					}.Op())
				} else if hovered {
					hoverRect := image.Rect(0, 0, tw, max(0, h-1))
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(hoverRect).Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(hoverRect).Path(), Width: 1}.Op())
				}
				if clk != nil {
					addPointerCursor(gtx, image.Rect(0, 0, tw, h))
				}
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: image.Pt(tw, h)}
			}
			if clk == nil {
				return drawTab(gtx)
			}
			return clk.Layout(gtx, drawTab)
		}))
	}

	if hasOverflow {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return LayoutTabOverflowButton(gtx, th, overflowState, h)
		}))
	}

	layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(barGtx, children...)
	if hasOverflow && overflowState.Open {
		overflowItems := BuildTabOverflowItems(overflowState, tabs, activeIdx, startIdx, endIdx, nil, onSelect)
		deferTabOverflowPopup(gtx, th, overflowState, min(usedTabsW, max(0, totalW-overflowBtnW)), h, totalW, false, overflowItems)
	}
	return layout.Dimensions{Size: image.Pt(totalW, h)}
}

// DockHeader renders the canonical borderless 26dp IDE tool-window title bar
// with 12sp SemiBold title and optional right widget.
func DockHeader(gtx layout.Context, th *theme.Theme, title string, rightExtra layout.Widget) layout.Dimensions {
	h := gtx.Dp(unit.Dp(26))
	w := gtx.Constraints.Max.X

	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(w, h))
	return HRow(hgtx, h, unit.Dp(10),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, title)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextPrimary
			return CenteredLabel(gtx, h, layout.W, lbl)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if rightExtra == nil {
				return layout.Dimensions{}
			}
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, rightExtra)
		}),
	)
}

// BottomTabStrip renders classic SCADE-style 30dp bottom-attached pane tabs
// separated by crisp 1px hairlines.
func BottomTabStrip(gtx layout.Context, th *theme.Theme, tabs []string, activeIdx int, clicks []widget.Clickable, onSelect func(int)) layout.Dimensions {
	h := gtx.Dp(unit.Dp(24))
	totalW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(totalW, h)}.Op())
	// 1px top hairline across the strip
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(totalW, 1)}.Op())

	if len(tabs) == 0 || totalW <= 0 {
		return layout.Dimensions{Size: image.Pt(totalW, h)}
	}
	if activeIdx < 0 || activeIdx >= len(tabs) {
		activeIdx = 0
	}

	padX := gtx.Dp(unit.Dp(10))
	tabWidths, sumW := measureTabWidths(gtx, th, tabs, activeIdx, totalW, h, padX)
	overflowState := tabOverflowStateFor(clicks)
	overflowBtnW := gtx.Dp(TabOverflowButtonWidthDp)
	hasOverflow := sumW > totalW && overflowState != nil && totalW > overflowBtnW
	availW := totalW
	if hasOverflow {
		availW = max(0, totalW-overflowBtnW)
	}
	startIdx, endIdx := VisibleTabWindow(tabWidths, activeIdx, availW)
	hasOverflow = hasOverflow && (startIdx > 0 || endIdx < len(tabs))
	if !hasOverflow && overflowState != nil {
		overflowState.Close()
	}

	barGtx := gtx
	barGtx.Constraints.Min = image.Pt(totalW, h)
	barGtx.Constraints.Max = image.Pt(totalW, h)

	children := make([]layout.FlexChild, 0, endIdx-startIdx+1)
	usedTabsW := 0
	for i := startIdx; i < endIdx; i++ {
		idx := i
		txt := tabs[i]
		usedTabsW += tabWidths[i]
		var clk *widget.Clickable
		if idx < len(clicks) {
			clk = &clicks[idx]
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if clk != nil {
				for clk.Clicked(gtx) {
					if onSelect != nil {
						onSelect(idx)
					}
				}
			}
			isActive := idx == activeIdx
			drawTab := func(gtx layout.Context) layout.Dimensions {
				hovered, _ := trackHover(gtx, clk)
				macro := op.Record(gtx.Ops)
				tgtx := gtx
				tgtx.Constraints.Min = image.Point{}
				tgtx.Constraints.Max.Y = h
				dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, txt)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					if isActive {
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
					} else {
						lbl.Color = th.Pal.TextSecondary
						if hovered {
							lbl.Color = th.Pal.TextPrimary
						}
					}
					return CenteredLabel(gtx, h, layout.Center, lbl)
				})
				call := macro.Stop()

				tw := dims.Size.X
				if isActive {
					paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(tw, h)}.Op())
					paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(0, h-2), Max: image.Pt(tw, h)}.Op())
				} else if hovered {
					hoverRect := image.Rect(0, 1, tw, h)
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(hoverRect).Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(hoverRect).Path(), Width: 1}.Op())
				}
				if clk != nil {
					addPointerCursor(gtx, image.Rect(0, 0, tw, h))
				}
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: image.Pt(tw, h)}
			}
			if clk == nil {
				return drawTab(gtx)
			}
			return clk.Layout(gtx, drawTab)
		}))
	}
	if hasOverflow {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return LayoutTabOverflowButton(gtx, th, overflowState, h)
		}))
	}

	layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(barGtx, children...)
	if hasOverflow && overflowState.Open {
		overflowItems := BuildTabOverflowItems(overflowState, tabs, activeIdx, startIdx, endIdx, nil, onSelect)
		deferTabOverflowPopup(gtx, th, overflowState, min(usedTabsW, max(0, totalW-overflowBtnW)), h, totalW, true, overflowItems)
	}
	return layout.Dimensions{Size: image.Pt(totalW, h)}
}

// TreeRow renders a 22dp desktop hierarchy tree row with 12dp*depth indent and
// subtle vertical guide ticks, disclosure caret, monochrome tag, 11sp label,
// quiet right-aligned meta, and full-row selection fill.
func TreeRow(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, depth int, hasChildren, expanded, selected bool, tag, label, meta string, onClick func()) layout.Dimensions {
	return treeRowLayout(gtx, th, clk, nil, depth, hasChildren, expanded, selected, tag, label, meta, onClick, nil)
}
