package components

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/cinderflaer/gongjang-core/pkg/ui/theme"
)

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

// ToolButton renders a flat 26dp tall desktop toolbar button (2dp corner radius,
// subtle border/highlight only when active or hovered, zero web-pill bloat).
func ToolButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, active bool, onClick func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onClick != nil {
				onClick()
			}
		}
	}
	h := gtx.Dp(unit.Dp(26))
	r := gtx.Dp(unit.Dp(2))

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered := clk != nil && clk.Hovered()
		fg := th.Pal.TextPrimary

		macro := op.Record(gtx.Ops)
		innerGtx := gtx
		innerGtx.Constraints.Min = image.Pt(0, h)
		innerGtx.Constraints.Max.Y = h
		dims := layout.Inset{Left: unit.Dp(9), Right: unit.Dp(9)}.Layout(innerGtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.MaxLines = 1
				if active {
					lbl.Font.Weight = font.SemiBold
				}
				lbl.Color = fg
				return lbl.Layout(gtx)
			})
		})
		call := macro.Stop()

		w := max(dims.Size.X, gtx.Constraints.Min.X)
		rect := image.Rect(0, 0, w, h)
		if active {
			rr := clip.UniformRRect(rect, r)
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		} else if hovered {
			rr := clip.UniformRRect(rect, r)
			paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		}
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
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

// MenuBarItem renders a crisp 32dp desktop menu bar trigger (File, Edit, View, ...).
func MenuBarItem(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, open bool, onClick func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onClick != nil {
				onClick()
			}
		}
	}
	h := gtx.Dp(unit.Dp(32))

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered := clk != nil && clk.Hovered()
		macro := op.Record(gtx.Ops)
		innerGtx := gtx
		innerGtx.Constraints.Min = image.Pt(0, h)
		innerGtx.Constraints.Max.Y = h
		dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(innerGtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return lbl.Layout(gtx)
			})
		})
		call := macro.Stop()

		w := max(dims.Size.X, gtx.Constraints.Min.X)
		rect := image.Rect(0, 0, w, h)
		if open {
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
		} else if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
		}
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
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
	rowH := gtx.Dp(unit.Dp(32))
	hdrH := gtx.Dp(unit.Dp(26))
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
		children := make([]layout.FlexChild, 0, len(items))
		for i := range items {
			it := items[i]
			if it.Divider {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						sz := image.Pt(max(0, w-gtx.Dp(unit.Dp(20))), 1)
						paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
						return layout.Dimensions{Size: sz}
					})
				}))
				continue
			}
			if it.IsHeader {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					rect := image.Rect(0, 0, w, hdrH)
					hgtx := gtx
					hgtx.Constraints = layout.Exact(rect.Max)
					layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(hgtx, func(gtx layout.Context) layout.Dimensions {
						return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min = image.Point{}
							lbl := material.Body2(th.Mat, it.Label)
							lbl.TextSize = unit.Sp(12)
							lbl.Font.Weight = font.SemiBold
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextMuted
							return lbl.Layout(gtx)
						})
					})
					return layout.Dimensions{Size: rect.Max}
				}))
				continue
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if it.Click != nil {
					for it.Click.Clicked(gtx) {
						if it.OnClick != nil {
							it.OnClick()
						}
					}
				}
				drawRow := func(gtx layout.Context) layout.Dimensions {
					hovered := it.Click != nil && it.Click.Hovered()
					rect := image.Rect(0, 0, w, rowH)
					if hovered {
						paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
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
								lbl.TextSize = unit.Sp(13)
								lbl.MaxLines = 1
								lbl.Color = th.Pal.TextPrimary
								return lbl.Layout(gtx)
							}))
							if it.Shortcut != "" {
								rowCols = append(rowCols, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Body2(th.Mat, it.Shortcut)
										lbl.TextSize = unit.Sp(12)
										lbl.MaxLines = 1
										lbl.Color = th.Pal.TextMuted
										return lbl.Layout(gtx)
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
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	call := macro.Stop()

	box := image.Rect(0, 0, w, dims.Size.Y)
	paint.FillShape(gtx.Ops, th.Pal.BgElevated, clip.Rect(box).Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(box).Path(), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: box.Max}
}

// DocTabBar renders a classic 25dp desktop IDE document tab strip. The active
// tab has a 2px steel-blue top accent bar and 1px side borders seamlessly
// joining the canvas below; inactive tabs sit above a crisp 1px baseline.
// When tabs exceed available width, DocTabBar automatically windows around
// activeIdx so the active tab is ALWAYS visible and never clipped off-screen.
func DocTabBar(gtx layout.Context, th *theme.Theme, tabs []string, activeIdx int, clicks []widget.Clickable, onSelect func(int)) layout.Dimensions {
	h := gtx.Dp(unit.Dp(32))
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
		lbl.TextSize = unit.Sp(12.5)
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
				hovered := clk != nil && clk.Hovered()
				macro := op.Record(gtx.Ops)
				tgtx := gtx
				tgtx.Constraints.Min = image.Pt(0, h)
				tgtx.Constraints.Max.Y = h
				dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, txt)
						lbl.TextSize = unit.Sp(12.5)
						lbl.MaxLines = 1
						if isActive {
							lbl.Font.Weight = font.SemiBold
							lbl.Color = th.Pal.TextPrimary
						} else {
							lbl.Color = th.Pal.TextSecondary
						}
						return lbl.Layout(gtx)
					})
				})
				call := macro.Stop()

				tw := dims.Size.X
				if isActive {
					// Fill down to y=h to seamlessly cover the bottom baseline
					paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect{Max: image.Pt(tw, h)}.Op())
					// 2px top steel-blue accent bar
					paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(tw, 2)}.Op())
					// 1px left and right borders
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(1, h)}.Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(tw-1, 0), Max: image.Pt(tw, h)}.Op())
				} else {
					if hovered {
						paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Max: image.Pt(tw, h-1)}.Op())
					}
					// Subtle 1px right divider
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(tw-1, 3), Max: image.Pt(tw, h-4)}.Op())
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

// DockHeader renders a flat 32dp IDE tool-window title bar with subtle header
// tint, 13.5sp SemiBold title, optional right widget, and a 1px bottom hairline.
func DockHeader(gtx layout.Context, th *theme.Theme, title string, rightExtra layout.Widget) layout.Dimensions {
	h := gtx.Dp(unit.Dp(32))
	w := gtx.Constraints.Max.X

	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, h-1),
		Max: image.Pt(w, h),
	}.Op())

	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(w, h))
	layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(hgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, title)
					lbl.TextSize = unit.Sp(13.5)
					lbl.Font.Weight = font.SemiBold
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextPrimary
					return lbl.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if rightExtra == nil {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, rightExtra)
				}),
			)
		})
	})
	return layout.Dimensions{Size: image.Pt(w, h)}
}

// BottomTabStrip renders classic SCADE-style 30dp bottom-attached pane tabs
// separated by crisp 1px hairlines.
func BottomTabStrip(gtx layout.Context, th *theme.Theme, tabs []string, activeIdx int, clicks []widget.Clickable, onSelect func(int)) layout.Dimensions {
	h := gtx.Dp(unit.Dp(30))
	totalW := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(totalW, h)}.Op())
	// 1px top hairline across the strip
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(totalW, 1)}.Op())

	barGtx := gtx
	barGtx.Constraints.Min = image.Pt(totalW, h)
	barGtx.Constraints.Max = image.Pt(totalW, h)

	children := make([]layout.FlexChild, 0, len(tabs))
	for i, title := range tabs {
		idx := i
		txt := title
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
				hovered := clk != nil && clk.Hovered()
				macro := op.Record(gtx.Ops)
				tgtx := gtx
				tgtx.Constraints.Min = image.Pt(0, h)
				tgtx.Constraints.Max.Y = h
				dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, txt)
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						if isActive {
							lbl.Font.Weight = font.SemiBold
							lbl.Color = th.Pal.TextPrimary
						} else {
							lbl.Color = th.Pal.TextSecondary
						}
						return lbl.Layout(gtx)
					})
				})
				call := macro.Stop()

				tw := dims.Size.X
				if isActive {
					// Seamlessly attach to pane above by covering top hairline
					paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(tw, h)}.Op())
					// 1px left/right hairlines and 2px bottom accent indicator
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(1, h)}.Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(tw-1, 0), Max: image.Pt(tw, h)}.Op())
					paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(0, h-2), Max: image.Pt(tw, h)}.Op())
				} else {
					if hovered {
						paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Min: image.Pt(0, 1), Max: image.Pt(tw, h)}.Op())
					}
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(tw-1, 3), Max: image.Pt(tw, h-3)}.Op())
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
	h := gtx.Dp(unit.Dp(28))
	w := gtx.Constraints.Max.X
	stepPx := gtx.Dp(unit.Dp(14))
	basePad := gtx.Dp(unit.Dp(8))
	caretW := gtx.Dp(unit.Dp(14))

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered := clk != nil && clk.Hovered()
		rect := image.Rect(0, 0, w, h)
		if selected {
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			// Crisp 2px left selection bar
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, h)}.Op())
		} else if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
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
						lbl.TextSize = unit.Sp(12.5)
						lbl.MaxLines = 1
						if selected {
							lbl.Font.Weight = font.SemiBold
						}
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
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
							return lbl.Layout(gtx)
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

// PropCategoryHeader renders a 32dp full-width shaded PropertyGrid category bar
// with 1px top/bottom hairlines and a vertically centered disclosure caret.
func PropCategoryHeader(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, title string, expanded bool, onToggle func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onToggle != nil {
				onToggle()
			}
		}
	}
	h := gtx.Dp(unit.Dp(32))
	w := gtx.Constraints.Max.X

	draw := func(gtx layout.Context) layout.Dimensions {
		bg := th.Pal.BgCategory
		if clk != nil && clk.Hovered() {
			bg = th.Pal.BgHover
		}
		rect := image.Rect(0, 0, w, h)
		paint.FillShape(gtx.Ops, bg, clip.Rect(rect).Op())
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(w, 1)}.Op())
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())

		rgtx := gtx
		rgtx.Constraints = layout.Exact(rect.Max)
		triW := gtx.Dp(unit.Dp(16))
		triSz := gtx.Dp(unit.Dp(8))
		layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						drawDisclosureTriangle(gtx.Ops, float32(triW)*0.4, float32(triSz)*0.5, float32(triSz), expanded, th.Pal.TextSecondary)
						return layout.Dimensions{Size: image.Pt(triW, triSz)}
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, title)
						lbl.TextSize = unit.Sp(13.5)
						lbl.Font.Weight = font.SemiBold
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
					}),
				)
			})
		})
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// propRowFrame draws a standard 2-column (48% | 52%) hairline-split PropertyGrid row.
func propRowFrame(gtx layout.Context, th *theme.Theme, h int, label string, even bool, valueWidget func(gtx layout.Context) layout.Dimensions) layout.Dimensions {
	w := gtx.Constraints.Max.X
	bg := th.Pal.BgPanel
	if even {
		bg = th.Pal.BgRowAlt
	}
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(w, h)}.Op())

	labelW := int(float32(w) * 0.48)
	valW := max(0, w-labelW-1)

	// Vertical 1px center divider
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(labelW, 0),
		Max: image.Pt(labelW+1, h),
	}.Op())
	// Bottom 1px hairline
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, h-1),
		Max: image.Pt(w, h),
	}.Op())

	// Left cell (Property name)
	leftClip := clip.Rect{Max: image.Pt(labelW, h)}.Push(gtx.Ops)
	lgtx := gtx
	lgtx.Constraints = layout.Exact(image.Pt(labelW, h))
	layout.Inset{Left: unit.Dp(10), Right: unit.Dp(6)}.Layout(lgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(13)
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextSecondary
			return lbl.Layout(gtx)
		})
	})
	leftClip.Pop()

	// Right cell (Value editor)
	if valW > 0 {
		off := op.Offset(image.Pt(labelW+1, 0)).Push(gtx.Ops)
		rightClip := clip.Rect{Max: image.Pt(valW, h)}.Push(gtx.Ops)
		vgtx := gtx
		vgtx.Constraints = layout.Exact(image.Pt(valW, h))
		valueWidget(vgtx)
		rightClip.Pop()
		off.Pop()
	}

	return layout.Dimensions{Size: image.Pt(w, h)}
}

// PropRowText renders a 32dp 2-column hairline-split Property | Value row.
func PropRowText(gtx layout.Context, th *theme.Theme, label, value string, even bool) layout.Dimensions {
	h := gtx.Dp(unit.Dp(32))
	return propRowFrame(gtx, th, h, label, even, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				lbl := material.Body2(th.Mat, value)
				lbl.TextSize = unit.Sp(13)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return lbl.Layout(gtx)
			})
		})
	})
}

func stepperBtn(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, glyph string, onClick func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onClick != nil {
				onClick()
			}
		}
	}
	sz := gtx.Dp(unit.Dp(22))
	draw := func(gtx layout.Context) layout.Dimensions {
		bg := th.Pal.BgElevated
		if clk != nil && clk.Hovered() {
			bg = th.Pal.BgHover
		}
		rect := image.Rect(0, 0, sz, sz)
		rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(2)))
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		bgtx := gtx
		bgtx.Constraints = layout.Exact(rect.Max)
		layout.Center.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, glyph)
			lbl.TextSize = unit.Sp(12.5)
			lbl.Font.Weight = font.Bold
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextPrimary
			return lbl.Layout(gtx)
		})
		return layout.Dimensions{Size: rect.Max}
	}
	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// PropRowStepper renders a 32dp 2-column hairline Property | Value [-] [+] row
// with crisp 24x24dp flat precision stepper buttons on the right of the value cell.
func PropRowStepper(gtx layout.Context, th *theme.Theme, label, value string, even bool, minusClk, plusClk *widget.Clickable, onMinus, onPlus func()) layout.Dimensions {
	h := gtx.Dp(unit.Dp(32))
	return propRowFrame(gtx, th, h, label, even, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, value)
						lbl.TextSize = unit.Sp(13)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return stepperBtn(gtx, th, minusClk, "−", onMinus)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return stepperBtn(gtx, th, plusClk, "+", onPlus)
						})
					}),
				)
			})
		})
	})
}

// PropRowSlider renders a 32dp 2-column hairline Property | [compact thin bar] Value
// inline scrubber row (high-density CAD control, never a tall Material slider).
// Returns dimensions and true when fl's value changed.
func PropRowSlider(gtx layout.Context, th *theme.Theme, label, value string, even bool, fl *widget.Float) (layout.Dimensions, bool) {
	changed := false
	if fl != nil {
		changed = fl.Update(gtx)
	}
	h := gtx.Dp(unit.Dp(32))
	dims := propRowFrame(gtx, th, h, label, even, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						trackW := gtx.Constraints.Max.X
						if trackW < 8 {
							return layout.Dimensions{Size: image.Pt(trackW, h)}
						}
						// Draw compact thin engineering scrubber bar + interactive widget.Float hit area
						barH := max(3, gtx.Dp(unit.Dp(4)))
						thumbW := max(6, gtx.Dp(unit.Dp(7)))
						thumbH := max(12, gtx.Dp(unit.Dp(14)))
						midY := h / 2

						val := float32(0)
						if fl != nil {
							val = fl.Value
						}
						if val < 0 {
							val = 0
						} else if val > 1 {
							val = 1
						}

						// Background track
						trackRect := image.Rect(0, midY-barH/2, trackW, midY-barH/2+barH)
						paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect(trackRect).Op())

						// Active filled portion
						usableW := max(0, trackW-thumbW)
						thumbX := int(val * float32(usableW))
						fillEnd := min(trackW, thumbX+thumbW/2)
						if fillEnd > 0 {
							fillRect := image.Rect(0, trackRect.Min.Y, fillEnd, trackRect.Max.Y)
							paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect(fillRect).Op())
						}

						// Crisp flat rectangular thumb
						thumbRect := image.Rect(thumbX, midY-thumbH/2, thumbX+thumbW, midY-thumbH/2+thumbH)
						thumbCol := th.Pal.TextPrimary
						if fl != nil && fl.Dragging() {
							thumbCol = th.Pal.AccentPrimary
						}
						paint.FillShape(gtx.Ops, thumbCol, clip.Rect(thumbRect).Op())
						paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(thumbRect).Path(), Width: 1}.Op())

						if fl != nil {
							fgtx := gtx
							fgtx.Constraints = layout.Exact(image.Pt(trackW, h))
							fl.Layout(fgtx, layout.Horizontal, unit.Dp(4))
						}
						return layout.Dimensions{Size: image.Pt(trackW, h)}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, value)
							lbl.TextSize = unit.Sp(12)
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextPrimary
							return lbl.Layout(gtx)
						})
					}),
				)
			})
		})
	})
	return dims, changed
}

// PropRowToggle renders a 32dp 2-column hairline Property | [x] On / [ ] Off checkbox row.
func PropRowToggle(gtx layout.Context, th *theme.Theme, label string, value bool, even bool, clk *widget.Clickable, onToggle func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onToggle != nil {
				onToggle()
			}
		}
	}
	h := gtx.Dp(unit.Dp(32))
	boxSz := gtx.Dp(unit.Dp(16))

	return propRowFrame(gtx, th, h, label, even, func(gtx layout.Context) layout.Dimensions {
		drawCell := func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							rect := image.Rect(0, 0, boxSz, boxSz)
							if value {
								paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect(rect).Op())
								paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
								drawVectorCheck(gtx.Ops, 0, 0, float32(boxSz), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
							} else {
								paint.FillShape(gtx.Ops, th.Pal.BgElevated, clip.Rect(rect).Op())
								paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
							}
							return layout.Dimensions{Size: rect.Max}
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							stateText := "Off"
							stateCol := th.Pal.TextSecondary
							if value {
								stateText = "On"
								stateCol = th.Pal.TextPrimary
							}
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, stateText)
								lbl.TextSize = unit.Sp(13)
								lbl.MaxLines = 1
								lbl.Color = stateCol
								return lbl.Layout(gtx)
							})
						}),
					)
				})
			})
		}
		if clk == nil {
			return drawCell(gtx)
		}
		return clk.Layout(gtx, drawCell)
	})
}

// DenseGridTable renders a crisp 1px-hairline engineering spreadsheet table
// (22dp header, 21dp rows, vertical column hairlines, compact 10sp single-line text).
func DenseGridTable(gtx layout.Context, th *theme.Theme, headers []string, weights []float32, rows [][]TableCell) layout.Dimensions {
	if len(headers) == 0 {
		return layout.Dimensions{}
	}
	if len(weights) != len(headers) {
		weights = make([]float32, len(headers))
		for i := range weights {
			weights[i] = 1
		}
	}

	totalW := gtx.Constraints.Max.X
	hdrH := gtx.Dp(unit.Dp(30))
	rowH := gtx.Dp(unit.Dp(28))

	// Compute integer column widths summing to totalW
	var weightSum float32
	for _, wt := range weights {
		if wt <= 0 {
			wt = 1
		}
		weightSum += wt
	}
	colWidths := make([]int, len(headers))
	usedW := 0
	for i, wt := range weights {
		if wt <= 0 {
			wt = 1
		}
		if i == len(headers)-1 {
			colWidths[i] = max(0, totalW-usedW)
		} else {
			cw := int(float32(totalW) * (wt / weightSum))
			colWidths[i] = cw
			usedW += cw
		}
	}

	drawGridRow := func(y int, h int, bg color.NRGBA, bottomCol color.NRGBA, drawCell func(cIdx int, gtx layout.Context)) {
		offRow := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(totalW, h)}.Op())
		x := 0
		for cIdx, cw := range colWidths {
			if cIdx > 0 && x < totalW {
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
					Min: image.Pt(x, 0),
					Max: image.Pt(x+1, h),
				}.Op())
			}
			if cw > 0 {
				offCol := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
				cClip := clip.Rect{Max: image.Pt(cw, h)}.Push(gtx.Ops)
				cgtx := gtx
				cgtx.Constraints = layout.Exact(image.Pt(cw, h))
				drawCell(cIdx, cgtx)
				cClip.Pop()
				offCol.Pop()
			}
			x += cw
		}
		paint.FillShape(gtx.Ops, bottomCol, clip.Rect{
			Min: image.Pt(0, h-1),
			Max: image.Pt(totalW, h),
		}.Op())
		offRow.Pop()
	}

	// Header row
	drawGridRow(0, hdrH, th.Pal.BgHeader, th.Pal.BorderStrong, func(cIdx int, gtx layout.Context) {
		layout.Inset{Left: unit.Dp(8), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				lbl := material.Body2(th.Mat, headers[cIdx])
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Weight = font.SemiBold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextSecondary
				return lbl.Layout(gtx)
			})
		})
	})

	curY := hdrH
	for rIdx, row := range rows {
		bg := th.Pal.BgPanel
		if rIdx%2 == 1 {
			bg = th.Pal.BgRowAlt
		}
		r := row
		drawGridRow(curY, rowH, bg, th.Pal.BorderSubtle, func(cIdx int, gtx layout.Context) {
			var cell TableCell
			if cIdx < len(r) {
				cell = r[cIdx]
			}
			layout.Inset{Left: unit.Dp(8), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					if cell.IsBadge {
						return Badge(gtx, th, cell.Text, cell.Tone)
					}
					lbl := material.Body2(th.Mat, cell.Text)
					lbl.TextSize = unit.Sp(12.5)
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextPrimary
					return lbl.Layout(gtx)
				})
			})
		})
		curY += rowH
	}

	// Crisp 1px outer frame
	outer := image.Rect(0, 0, totalW, curY)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(outer).Path(), Width: 1}.Op())
	return layout.Dimensions{Size: outer.Max}
}

// StatusDot draws a crisp circular status indicator dot of sizeDp diameter.
func StatusDot(gtx layout.Context, col color.NRGBA, sizeDp unit.Dp) layout.Dimensions {
	dotSz := max(4, gtx.Dp(sizeDp))
	rect := image.Rect(0, 0, dotSz, dotSz)
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(rect, dotSz/2).Op(gtx.Ops))
	return layout.Dimensions{Size: rect.Max}
}

// StatusCell renders a flat 28dp hairline-separated status bar cell (12sp text,
// 10dp horizontal padding, subtle 1px right divider). If accent has non-zero alpha,
// a crisp 7dp circular status indicator dot is drawn vertically centered on the text midline.
func StatusCell(gtx layout.Context, th *theme.Theme, text string, accent color.NRGBA) layout.Dimensions {
	h := gtx.Dp(unit.Dp(28))

	macro := op.Record(gtx.Ops)
	sgtx := gtx
	sgtx.Constraints.Min = image.Pt(0, h)
	sgtx.Constraints.Max.Y = h
	dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(sgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if accent.A == 0 {
						return layout.Dimensions{}
					}
					return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return StatusDot(gtx, accent, unit.Dp(7))
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, text)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextSecondary
					return lbl.Layout(gtx)
				}),
			)
		})
	})
	call := macro.Stop()

	w := dims.Size.X
	call.Add(gtx.Ops)
	// Subtle 1px right divider
	if w > 0 {
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
			Min: image.Pt(w-1, 4),
			Max: image.Pt(w, h-4),
		}.Op())
	}
	return layout.Dimensions{Size: image.Pt(w, h)}
}

// FlyoutCategoryHeader renders a crisp 32dp dark industrial inspector category bar
// with left-aligned 13.5sp title, vertically centered disclosure caret, and 1px hairlines.
func FlyoutCategoryHeader(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, title string, expanded bool, onToggle func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onToggle != nil {
				onToggle()
			}
		}
	}
	h := gtx.Dp(unit.Dp(32))
	w := gtx.Constraints.Max.X

	draw := func(gtx layout.Context) layout.Dimensions {
		bg := color.NRGBA{R: 0x16, G: 0x1A, B: 0x20, A: 0xFF}
		if !th.Dark {
			bg = th.Pal.BgCategory
		}
		if clk != nil && clk.Hovered() {
			bg = th.Pal.BgHover
		}
		rect := image.Rect(0, 0, w, h)
		paint.FillShape(gtx.Ops, bg, clip.Rect(rect).Op())
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(w, 1)}.Op())
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())

		rgtx := gtx
		rgtx.Constraints = layout.Exact(rect.Max)
		triW := gtx.Dp(unit.Dp(16))
		triSz := gtx.Dp(unit.Dp(8))
		layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						drawDisclosureTriangle(gtx.Ops, float32(triW)*0.4, float32(triSz)*0.5, float32(triSz), expanded, th.Pal.TextSecondary)
						return layout.Dimensions{Size: image.Pt(triW, triSz)}
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, title)
						lbl.TextSize = unit.Sp(13.5)
						lbl.Font.Weight = font.SemiBold
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
					}),
				)
			})
		})
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// FlyoutSliderRow renders a sleek 50dp industrial slider with an inline
// "Label  [value]" header above a full-width thin track and crisp rectangular thumb.
// Returns dimensions and true when fl's value changed.
func FlyoutSliderRow(gtx layout.Context, th *theme.Theme, label, value string, fl *widget.Float) (layout.Dimensions, bool) {
	changed := false
	if fl != nil {
		changed = fl.Update(gtx)
	}
	h := gtx.Dp(unit.Dp(50))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, withAlpha(th.Pal.BorderSubtle, 110), clip.Rect{
		Min: image.Pt(0, h-1),
		Max: image.Pt(w, h),
	}.Op())

	rgtx := gtx
	rgtx.Constraints = layout.Exact(image.Pt(w, h))
	layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, label)
						lbl.TextSize = unit.Sp(13)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							valLbl := material.Body2(th.Mat, "["+value+"]")
							valLbl.TextSize = unit.Sp(13)
							valLbl.Font.Weight = font.SemiBold
							valLbl.MaxLines = 1
							valLbl.Color = th.Pal.TextPrimary
							return valLbl.Layout(gtx)
						})
					}),
				)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				trackW := gtx.Constraints.Max.X
				trackH := gtx.Constraints.Max.Y
				if trackW < 8 || trackH < 6 {
					return layout.Dimensions{Size: image.Pt(trackW, trackH)}
				}
				barH := max(4, gtx.Dp(unit.Dp(4)))
				thumbW := max(7, gtx.Dp(unit.Dp(8)))
				thumbH := max(13, gtx.Dp(unit.Dp(14)))
				midY := trackH / 2

				val := float32(0)
				if fl != nil {
					val = fl.Value
				}
				if val < 0 {
					val = 0
				} else if val > 1 {
					val = 1
				}

				trackCol := color.NRGBA{R: 0x32, G: 0x38, B: 0x42, A: 0xFF}
				if !th.Dark {
					trackCol = th.Pal.BorderSubtle
				}
				trackRect := image.Rect(0, midY-barH/2, trackW, midY-barH/2+barH)
				paint.FillShape(gtx.Ops, trackCol, clip.Rect(trackRect).Op())

				usableW := max(0, trackW-thumbW)
				thumbX := int(val * float32(usableW))
				fillEnd := min(trackW, thumbX+thumbW/2)
				if fillEnd > 0 {
					fillCol := th.Pal.AccentPrimary
					if th.Dark {
						fillCol = color.NRGBA{R: 0xE2, G: 0xA8, B: 0x2B, A: 0xFF}
					}
					fillRect := image.Rect(0, trackRect.Min.Y, fillEnd, trackRect.Max.Y)
					paint.FillShape(gtx.Ops, fillCol, clip.Rect(fillRect).Op())
				}

				thumbRect := image.Rect(thumbX, midY-thumbH/2, thumbX+thumbW, midY-thumbH/2+thumbH)
				thumbCol := color.NRGBA{R: 0xF3, G: 0xF6, B: 0xFA, A: 0xFF}
				if !th.Dark {
					thumbCol = th.Pal.TextPrimary
				}
				if fl != nil && fl.Dragging() {
					thumbCol = th.Pal.AccentPrimary
				}
				paint.FillShape(gtx.Ops, thumbCol, clip.Rect(thumbRect).Op())
				paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(thumbRect).Path(), Width: 1}.Op())

				if fl != nil {
					fgtx := gtx
					fgtx.Constraints = layout.Exact(image.Pt(trackW, trackH))
					fl.Layout(fgtx, layout.Horizontal, unit.Dp(4))
				}
				return layout.Dimensions{Size: image.Pt(trackW, trackH)}
			}),
		)
	})
	return layout.Dimensions{Size: image.Pt(w, h)}, changed
}

// FloatingHUDPlate renders a translucent industrial floating HUD container
// with a crisp 1px border over the 3D viewport.
func FloatingHUDPlate(gtx layout.Context, th *theme.Theme, body layout.Widget) layout.Dimensions {
	bg := color.NRGBA{R: 0x16, G: 0x1A, B: 0x21, A: 0xDC}
	border := color.NRGBA{R: 0x3E, G: 0x46, B: 0x54, A: 0xFF}
	if !th.Dark {
		bg = color.NRGBA{R: 0xF6, G: 0xF8, B: 0xFB, A: 0xE8}
		border = th.Pal.BorderStrong
	}
	r := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, body)
	call := macro.Stop()

	rect := image.Rect(0, 0, dims.Size.X, dims.Size.Y)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return dims
}

// HUDActionButton renders a crisp 34dp button inside a FloatingHUDPlate.
// When accentCol.A > 0 and active is true, accentCol is used for the highlight border/fill.
func HUDActionButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, active bool, accentCol color.NRGBA, onClick func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onClick != nil {
				onClick()
			}
		}
	}
	h := gtx.Dp(unit.Dp(34))
	r := gtx.Dp(unit.Dp(2))

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered := clk != nil && clk.Hovered()
		macro := op.Record(gtx.Ops)
		igtx := gtx
		igtx.Constraints.Min = image.Pt(0, h)
		igtx.Constraints.Max.Y = h
		dims := layout.Inset{Left: unit.Dp(11), Right: unit.Dp(11)}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.MaxLines = 1
				if active {
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextPrimary
				} else {
					lbl.Color = th.Pal.TextSecondary
					if hovered {
						lbl.Color = th.Pal.TextPrimary
					}
				}
				return lbl.Layout(gtx)
			})
		})
		call := macro.Stop()

		rect := image.Rect(0, 0, dims.Size.X, h)
		rr := clip.UniformRRect(rect, r)
		if active {
			ac := th.Pal.AccentPrimary
			if accentCol.A > 0 {
				ac = accentCol
			}
			paint.FillShape(gtx.Ops, withAlpha(ac, 54), rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, ac, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		} else if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		}
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// CompactActionButton renders a full-width or intrinsic 30dp bordered industrial
// button (used in the Cross-Section Editor and inspector toolbars).
func CompactActionButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, active bool, accentCol color.NRGBA, onClick func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onClick != nil {
				onClick()
			}
		}
	}
	h := gtx.Dp(unit.Dp(30))
	r := gtx.Dp(unit.Dp(2))

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered := clk != nil && clk.Hovered()
		macro := op.Record(gtx.Ops)
		igtx := gtx
		igtx.Constraints.Min = image.Pt(gtx.Constraints.Min.X, h)
		igtx.Constraints.Max.Y = h
		dims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.MaxLines = 1
				if active || accentCol.A > 0 {
					lbl.Font.Weight = font.SemiBold
				}
				lbl.Color = th.Pal.TextPrimary
				return lbl.Layout(gtx)
			})
		})
		call := macro.Stop()

		w := max(dims.Size.X, gtx.Constraints.Min.X)
		rect := image.Rect(0, 0, w, h)
		rr := clip.UniformRRect(rect, r)
		bg := th.Pal.BgElevated
		border := th.Pal.BorderSubtle
		var barCol color.NRGBA
		if active {
			ac := th.Pal.AccentPrimary
			if accentCol.A > 0 {
				ac = accentCol
			}
			bg = withAlpha(ac, 48)
			border = ac
			barCol = ac
		} else if accentCol.A > 0 {
			bg = th.Pal.BgElevated
			if hovered {
				bg = th.Pal.BgHover
			}
			border = accentCol
			barCol = accentCol
		} else if hovered {
			bg = th.Pal.BgHover
			border = th.Pal.BorderStrong
		}
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		if barCol.A > 0 && h > 2 {
			barW := max(2, gtx.Dp(unit.Dp(2)))
			paint.FillShape(gtx.Ops, barCol, clip.Rect{Min: image.Pt(1, 1), Max: image.Pt(1+barW, h-1)}.Op())
		}
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// ContextMenuItem describes one action entry in FloatingContextMenu.
type ContextMenuItem struct {
	Label    string
	Click    *widget.Clickable
	Danger   bool
	Disabled bool
}

// FloatingContextMenu renders a floating industrial context menu plate with a
// dark surface, 1px border, >=12.5sp item labels, hover highlight, and crimson
// danger styling.
func FloatingContextMenu(gtx layout.Context, th *theme.Theme, items []ContextMenuItem) layout.Dimensions {
	if len(items) == 0 {
		return layout.Dimensions{}
	}
	menuW := gtx.Dp(unit.Dp(196))
	if gtx.Constraints.Max.X > 0 && menuW > gtx.Constraints.Max.X {
		menuW = gtx.Constraints.Max.X
	}
	rowH := gtx.Dp(unit.Dp(30))
	padV := gtx.Dp(unit.Dp(4))
	r := gtx.Dp(unit.Dp(2))
	rowR := gtx.Dp(unit.Dp(1))

	bg := color.NRGBA{R: 0x16, G: 0x1A, B: 0x21, A: 0xF2}
	border := color.NRGBA{R: 0x3E, G: 0x46, B: 0x54, A: 0xFF}
	if !th.Dark {
		bg = th.Pal.BgElevated
		border = th.Pal.BorderStrong
	}
	dangerCol := th.Pal.StatusCritical
	if dangerCol.A == 0 {
		dangerCol = color.NRGBA{R: 0xEF, G: 0x44, B: 0x44, A: 0xFF}
	}

	mgtx := gtx
	mgtx.Constraints = layout.Constraints{
		Min: image.Pt(menuW, 0),
		Max: image.Pt(menuW, gtx.Constraints.Max.Y),
	}

	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(mgtx, func(gtx layout.Context) layout.Dimensions {
		innerW := gtx.Constraints.Max.X
		children := make([]layout.FlexChild, 0, len(items))
		for i := range items {
			it := items[i]
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				drawRow := func(gtx layout.Context) layout.Dimensions {
					hovered := !it.Disabled && it.Click != nil && it.Click.Hovered()
					rowRect := image.Rect(0, 0, innerW, rowH)
					if hovered {
						hoverBg := th.Pal.BgHover
						if it.Danger {
							hoverBg = withAlpha(dangerCol, 42)
						}
						paint.FillShape(gtx.Ops, hoverBg, clip.UniformRRect(rowRect, rowR).Op(gtx.Ops))
					}
					rgtx := gtx
					rgtx.Constraints = layout.Exact(rowRect.Max)
					layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
						return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, it.Label)
							lbl.TextSize = unit.Sp(13)
							lbl.MaxLines = 1
							switch {
							case it.Disabled:
								lbl.Color = th.Pal.TextMuted
							case it.Danger:
								lbl.Color = dangerCol
								lbl.Font.Weight = font.Medium
							default:
								lbl.Color = th.Pal.TextPrimary
							}
							return lbl.Layout(gtx)
						})
					})
					return layout.Dimensions{Size: rowRect.Max}
				}

				if it.Disabled || it.Click == nil {
					return drawRow(gtx)
				}
				return it.Click.Layout(gtx, drawRow)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	call := macro.Stop()

	totalH := dims.Size.Y
	if totalH < len(items)*rowH+2*padV {
		totalH = len(items)*rowH + 2*padV
	}
	rect := image.Rect(0, 0, menuW, totalH)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}
