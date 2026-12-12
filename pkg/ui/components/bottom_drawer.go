package components

import (
	"image"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// BottomDrawer holds retained state for a collapsible, drag-resizable bottom
// IDE drawer (Console, Problems, Telemetry, Output). Zero value starts collapsed
// in accordance with Nullpunkt Law 10 (calm first-run progressive disclosure).
type BottomDrawer struct {
	Open        bool
	HeightDp    int
	MinHeightDp int
	MaxHeightDp int
	ActiveTab   int
	Splitter    DragSplitter
	ToggleClick widget.Clickable

	tabClicks []widget.Clickable
}

// Layout renders the BottomDrawer: when open, a top DragSplitter, a 24dp
// BottomDrawerHeader, and body constrained to HeightDp; when collapsed, only
// the 24dp BottomDrawerHeader strip.
func (d *BottomDrawer) Layout(
	gtx layout.Context,
	th *theme.Theme,
	tabs []string,
	body layout.Widget,
) layout.Dimensions {
	if d.HeightDp <= 0 {
		d.HeightDp = 180
	}
	if d.MinHeightDp <= 0 {
		d.MinHeightDp = 96
	}
	if d.MaxHeightDp <= 0 {
		d.MaxHeightDp = 420
	}
	if cap(d.tabClicks) < len(tabs) {
		d.tabClicks = make([]widget.Clickable, len(tabs))
	} else {
		d.tabClicks = d.tabClicks[:len(tabs)]
	}

	if !d.Open {
		return BottomDrawerHeader(
			gtx,
			th,
			tabs,
			d.ActiveTab,
			d.tabClicks,
			false,
			&d.ToggleClick,
			func(idx int) {
				d.ActiveTab = idx
				d.Open = true
			},
			func() {
				d.Open = true
			},
		)
	}

	var deltaPx int
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.Splitter.LayoutHorizontal(gtx, th, &deltaPx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return BottomDrawerHeader(
				gtx,
				th,
				tabs,
				d.ActiveTab,
				d.tabClicks,
				true,
				&d.ToggleClick,
				func(idx int) {
					d.ActiveTab = idx
				},
				func() {
					d.Open = false
				},
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			bodyH := gtx.Dp(unit.Dp(d.HeightDp))
			if gtx.Constraints.Max.Y > 0 && bodyH > gtx.Constraints.Max.Y {
				bodyH = gtx.Constraints.Max.Y
			}
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, bodyH)}.Op())
			if body == nil {
				return layout.Dimensions{Size: image.Pt(w, bodyH)}
			}
			bgtx := gtx
			bgtx.Constraints = layout.Constraints{
				Min: image.Pt(w, 0),
				Max: image.Pt(w, bodyH),
			}
			body(bgtx)
			return layout.Dimensions{Size: image.Pt(w, bodyH)}
		}),
	)

	if deltaPx != 0 {
		scale := gtx.Metric.PxPerDp
		if scale <= 0 {
			scale = 1
		}
		// Dragging the top splitter upward (negative deltaPx) expands the drawer.
		d.HeightDp -= int(float32(deltaPx) / scale)
		if d.HeightDp < d.MinHeightDp {
			d.HeightDp = d.MinHeightDp
		}
		if d.HeightDp > d.MaxHeightDp {
			d.HeightDp = d.MaxHeightDp
		}
	}
	return dims
}

// BottomDrawerHeader renders a 24dp bottom drawer tab bar built strictly with
// HRow and CenteredLabel, featuring hairline-separated tabs, a 2px bottom
// Signal Orange indicator on the active tab, and a right-aligned Expand /
// Collapse toggle button.
func BottomDrawerHeader(
	gtx layout.Context,
	th *theme.Theme,
	tabs []string,
	activeIdx int,
	tabClicks []widget.Clickable,
	open bool,
	toggleClick *widget.Clickable,
	onSelect func(int),
	onToggle func(),
) layout.Dimensions {
	h := gtx.Dp(unit.Dp(24))
	totalW := gtx.Constraints.Max.X

	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(totalW, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(totalW, 1)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, h-1),
		Max: image.Pt(totalW, h),
	}.Op())

	if toggleClick != nil {
		for toggleClick.Clicked(gtx) {
			if onToggle != nil {
				onToggle()
			}
		}
	}

	return HRow(gtx, h, 0,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			var list layout.List
			list.Axis = layout.Horizontal
			return list.Layout(gtx, len(tabs), func(gtx layout.Context, idx int) layout.Dimensions {
				txt := tabs[idx]
				var clk *widget.Clickable
				if idx < len(tabClicks) {
					clk = &tabClicks[idx]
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
					hovered := clk != nil && clk.Hovered()
					macro := op.Record(gtx.Ops)
					tgtx := gtx
					tgtx.Constraints.Min = image.Point{}
					tgtx.Constraints.Max.Y = h
					dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, txt)
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						if isActive && open {
							lbl.Font.Weight = font.SemiBold
							lbl.Color = th.Pal.TextPrimary
						} else {
							lbl.Color = th.Pal.TextSecondary
						}
						return CenteredLabel(gtx, h, layout.Center, lbl)
					})
					call := macro.Stop()

					tw := dims.Size.X
					if isActive && open {
						paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(tw, h)}.Op())
						paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(tw-1, 0), Max: image.Pt(tw, h)}.Op())
						paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(0, h-2), Max: image.Pt(tw, h)}.Op())
					} else {
						if hovered {
							paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Min: image.Pt(0, 1), Max: image.Pt(tw, h-1)}.Op())
						}
						paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(tw-1, 4), Max: image.Pt(tw, h-4)}.Op())
					}
					call.Add(gtx.Ops)
					return layout.Dimensions{Size: image.Pt(tw, h)}
				}
				if clk == nil {
					return drawTab(gtx)
				}
				return clk.Layout(gtx, drawTab)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			toggleLabel := "Expand"
			if open {
				toggleLabel = "Collapse"
			}
			drawToggle := func(gtx layout.Context) layout.Dimensions {
				hovered := toggleClick != nil && toggleClick.Hovered()
				macro := op.Record(gtx.Ops)
				tgtx := gtx
				tgtx.Constraints.Min = image.Point{}
				tgtx.Constraints.Max.Y = h
				dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, toggleLabel)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextSecondary
					if hovered {
						lbl.Color = th.Pal.TextPrimary
					}
					return CenteredLabel(gtx, h, layout.Center, lbl)
				})
				call := macro.Stop()

				tw := dims.Size.X
				if hovered {
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Min: image.Pt(0, 1), Max: image.Pt(tw, h-1)}.Op())
				}
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, 4), Max: image.Pt(1, h-4)}.Op())
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: image.Pt(tw, h)}
			}
			if toggleClick == nil {
				return drawToggle(gtx)
			}
			return toggleClick.Layout(gtx, drawToggle)
		}),
	)
}
