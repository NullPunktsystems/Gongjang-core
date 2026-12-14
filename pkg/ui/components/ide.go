package components

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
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
	Divider  bool
	IsHeader bool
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
		if open {
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
		} else if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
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
func MenuDropdown(gtx layout.Context, th *theme.Theme, widthDp int, items []MenuItem) layout.Dimensions {
	if widthDp <= 0 {
		widthDp = 210
	}
	w := gtx.Dp(unit.Dp(widthDp))
	if gtx.Constraints.Max.X > 0 && w > gtx.Constraints.Max.X {
		w = gtx.Constraints.Max.X
	}
	rowH := gtx.Dp(unit.Dp(26))
	hdrH := gtx.Dp(unit.Dp(22))
	hasAnyCheck := false
	for _, it := range items {
		if it.Checked {
			hasAnyCheck = true
			break
		}
	}
	checkW := gtx.Dp(unit.Dp(18))

	macro := op.Record(gtx.Ops)
	innerGtx := gtx
	innerGtx.Constraints.Min = image.Pt(w, 0)
	innerGtx.Constraints.Max.X = w

	dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(innerGtx, func(gtx layout.Context) layout.Dimensions {
		var list layout.List
		list.Axis = layout.Vertical
		return list.Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
			it := items[i]
			if it.Divider {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					sz := image.Pt(max(0, w-gtx.Dp(unit.Dp(20))), 1)
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
					return layout.Dimensions{Size: sz}
				})
			}
			if it.IsHeader {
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
			if it.Click != nil {
				rowClicked := false
				for it.Click.Clicked(gtx) {
					rowClicked = true
					if it.OnClick != nil {
						it.OnClick()
					}
				}
				if rowClicked {
					gtx.Execute(op.InvalidateCmd{})
				}
			}
			drawRow := func(gtx layout.Context) layout.Dimensions {
				hovered, _ := trackHover(gtx, it.Click)
				rect := image.Rect(0, 0, w, rowH)
				if hovered {
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
				}
				if it.Click != nil {
					addPointerCursor(gtx, rect)
				}
				rowGtx := gtx
				rowGtx.Constraints = layout.Exact(rect.Max)
				layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(rowGtx, func(gtx layout.Context) layout.Dimensions {
					return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
						rowCols := make([]layout.FlexChild, 0, 3)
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
							lbl.Color = th.Pal.TextPrimary
							return CenteredLabel(gtx, rowH, layout.W, lbl)
						}))
						if it.Shortcut != "" {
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
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, rowCols...)
					})
				})
				return layout.Dimensions{Size: rect.Max}
			}
			if it.Click == nil {
				return drawRow(gtx)
			}
			return it.Click.Layout(gtx, drawRow)
		})
	})
	call := macro.Stop()

	box := image.Rect(0, 0, w, dims.Size.Y)
	if th.Dark {
		halo := image.Rect(-1, -1, w+1, dims.Size.Y+1)
		paint.FillShape(gtx.Ops, color.NRGBA{A: 72}, clip.Rect(halo).Op())
	}
	paint.FillShape(gtx.Ops, th.Pal.BgElevated, clip.Rect(box).Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(box).Path(), Width: 1}.Op())
	blocker := clip.Rect(box).Push(gtx.Ops)
	event.Op(gtx.Ops, &menuDropdownBlockerTag)
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &menuDropdownBlockerTag,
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
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: box.Max}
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
	tabWidths := make([]int, len(tabs))
	sumW := 0
	var scratch op.Ops
	for i, title := range tabs {
		sgtx := gtx
		sgtx.Ops = &scratch
		sgtx.Constraints.Min = image.Pt(0, 0)
		sgtx.Constraints.Max = image.Pt(totalW, h)
		lbl := material.Body2(th.Mat, title)
		lbl.TextSize = unit.Sp(12)
		lbl.MaxLines = 1
		if i == activeIdx {
			lbl.Font.Weight = font.SemiBold
		}
		d := lbl.Layout(sgtx)
		tw := d.Size.X + padX*2
		tabWidths[i] = tw
		sumW += tw
	}

	// Determine visible range [startIdx..endIdx) ensuring activeIdx is ALWAYS inside
	startIdx := 0
	endIdx := len(tabs)
	if sumW > totalW {
		// Expand outward from activeIdx until we fill totalW
		startIdx = activeIdx
		endIdx = activeIdx + 1
		used := tabWidths[activeIdx]
		for {
			progressed := false
			if endIdx < len(tabs) && used+tabWidths[endIdx] <= totalW {
				used += tabWidths[endIdx]
				endIdx++
				progressed = true
			}
			if startIdx > 0 && used+tabWidths[startIdx-1] <= totalW {
				startIdx--
				used += tabWidths[startIdx]
				progressed = true
			}
			if !progressed {
				break
			}
		}
	}

	barGtx := gtx
	barGtx.Constraints.Min = image.Pt(totalW, h)
	barGtx.Constraints.Max = image.Pt(totalW, h)

	children := make([]layout.FlexChild, 0, endIdx-startIdx)
	for i := startIdx; i < endIdx; i++ {
		idx := i
		txt := tabs[i]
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

	layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(barGtx, children...)
	return layout.Dimensions{Size: image.Pt(totalW, h)}
}

// DockHeader renders the canonical flat 26dp IDE tool-window title bar with
// BgHeader fill, 12sp SemiBold title, optional right widget, and 1px bottom hairline.
func DockHeader(gtx layout.Context, th *theme.Theme, title string, rightExtra layout.Widget) layout.Dimensions {
	h := gtx.Dp(unit.Dp(26))
	w := gtx.Constraints.Max.X

	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, h-1),
		Max: image.Pt(w, h),
	}.Op())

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

	barGtx := gtx
	barGtx.Constraints.Min = image.Pt(totalW, h)
	barGtx.Constraints.Max = image.Pt(totalW, h)

	var list layout.List
	list.Axis = layout.Horizontal
	list.Layout(barGtx, len(tabs), func(gtx layout.Context, idx int) layout.Dimensions {
		txt := tabs[idx]
		var clk *widget.Clickable
		if idx < len(clicks) {
			clk = &clicks[idx]
		}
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
	})
	return layout.Dimensions{Size: image.Pt(totalW, h)}
}

// TreeRow renders a 22dp desktop hierarchy tree row with 12dp*depth indent and
// subtle vertical guide ticks, disclosure caret, monochrome tag, 11sp label,
// quiet right-aligned meta, and full-row selection fill.
func TreeRow(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, depth int, hasChildren, expanded, selected bool, tag, label, meta string, onClick func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onClick != nil {
				onClick()
			}
		}
	}
	if depth < 0 {
		depth = 0
	}
	h := gtx.Dp(unit.Dp(24))
	w := gtx.Constraints.Max.X
	stepPx := gtx.Dp(unit.Dp(14))
	basePad := gtx.Dp(unit.Dp(8))
	caretW := gtx.Dp(unit.Dp(14))

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered, _ := trackHover(gtx, clk)
		rect := image.Rect(0, 0, w, h)
		if selected {
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			if hovered {
				paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
			}
			// Crisp 2px left selection bar
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, h)}.Op())
		} else if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
		}
		if clk != nil {
			addPointerCursor(gtx, rect)
		}

		// Subtle vertical indent guide ticks
		guideCol := withAlpha(th.Pal.BorderSubtle, 140)
		for d := 0; d < depth; d++ {
			gx := basePad + d*stepPx + caretW/2
			if gx < w {
				paint.FillShape(gtx.Ops, guideCol, clip.Rect{
					Min: image.Pt(gx, 0),
					Max: image.Pt(gx+1, h),
				}.Op())
			}
		}

		leftIndentDp := unit.Dp(8 + depth*14)
		rgtx := gtx
		rgtx.Constraints = layout.Exact(rect.Max)
		clipStack := clip.Rect(rect).Push(gtx.Ops)
		layout.Inset{Left: leftIndentDp, Right: unit.Dp(8)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						triSz := gtx.Dp(unit.Dp(8))
						if hasChildren {
							drawDisclosureTriangle(gtx.Ops, float32(caretW)*0.5, float32(triSz)*0.5, float32(triSz), expanded, th.Pal.TextSecondary)
						}
						return layout.Dimensions{Size: image.Pt(caretW, triSz)}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if tag == "" {
							return layout.Dimensions{}
						}
						return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							macro := op.Record(gtx.Ops)
							tdims := layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, tag)
								lbl.TextSize = unit.Sp(12)
								lbl.Font.Weight = font.SemiBold
								lbl.MaxLines = 1
								lbl.Color = th.Pal.TextSecondary
								return lbl.Layout(gtx)
							})
							tcall := macro.Stop()
							trect := image.Rect(0, 0, tdims.Size.X, tdims.Size.Y)
							rr := clip.UniformRRect(trect, gtx.Dp(unit.Dp(2)))
							paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
							paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
							tcall.Add(gtx.Ops)
							return tdims
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, label)
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						if selected {
							lbl.Font.Weight = font.SemiBold
						}
						lbl.Color = th.Pal.TextPrimary
						return CenteredLabel(gtx, h, layout.W, lbl)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if meta == "" {
							return layout.Dimensions{}
						}
						// Cap right-aligned metadata to at most 36% of row width so primary labels NEVER crush to ".."
						metaCap := max(gtx.Dp(unit.Dp(32)), (w*36)/100)
						if gtx.Constraints.Max.X > metaCap {
							gtx.Constraints.Max.X = metaCap
						}
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, meta)
							lbl.TextSize = unit.Sp(12)
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextMuted
							return CenteredLabel(gtx, h, layout.E, lbl)
						})
					}),
				)
			})
		})
		clipStack.Pop()
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}
