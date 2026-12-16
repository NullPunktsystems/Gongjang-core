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

// SubTabStrip renders a flush 24dp secondary workspace sub-tab bar with a
// BgHeader fill, 1px BorderSubtle bottom hairline, clean 2px bottom
// AccentPrimary active indicator, and bright TextPrimary active label.
func SubTabStrip(
	gtx layout.Context,
	th *theme.Theme,
	clicks []widget.Clickable,
	labels []string,
	activeIdx int,
	onSelect func(idx int),
) layout.Dimensions {
	if th == nil || len(labels) == 0 {
		return layout.Dimensions{}
	}
	barH := gtx.Dp(unit.Dp(24))
	barW := gtx.Constraints.Max.X
	if barW < 0 {
		barW = 0
	}

	// Flush 0dp bar background and 1px bottom hairline.
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(barW, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, max(0, barH-1)),
		Max: image.Pt(barW, barH),
	}.Op())

	n := min(len(labels), len(clicks))
	if n == 0 || barW <= 0 {
		return layout.Dimensions{Size: image.Pt(barW, barH)}
	}
	if activeIdx < 0 || activeIdx >= n {
		activeIdx = 0
	}

	padX := gtx.Dp(unit.Dp(12))
	tabWidths, sumW := measureTabWidths(gtx, th, labels[:n], activeIdx, barW, barH, padX)
	overflowState := tabOverflowStateFor(clicks[:n])
	overflowBtnW := gtx.Dp(TabOverflowButtonWidthDp)
	hasOverflow := sumW > barW && overflowState != nil && barW > overflowBtnW
	availW := barW
	if hasOverflow {
		availW = max(0, barW-overflowBtnW)
	}
	startIdx, endIdx := VisibleTabWindow(tabWidths, activeIdx, availW)
	hasOverflow = hasOverflow && (startIdx > 0 || endIdx < n)
	if !hasOverflow && overflowState != nil {
		overflowState.Close()
	}

	curX := 0
	for i := startIdx; i < endIdx; i++ {
		lblText := labels[i]
		for clicks[i].Clicked(gtx) {
			if onSelect != nil {
				onSelect(i)
			}
		}
		if curX >= availW {
			break
		}
		off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
		tabGtx := gtx
		tabGtx.Constraints.Min = image.Point{}
		tabGtx.Constraints.Max = image.Pt(max(0, availW-curX), barH)

		d := clicks[i].Layout(tabGtx, func(gtx layout.Context) layout.Dimensions {
			isActive := i == activeIdx
			hovered, _ := trackHover(gtx, &clicks[i])

			innerMacro := op.Record(gtx.Ops)
			innerDims := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, lblText)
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
				return CenteredLabel(gtx, barH, layout.Center, lbl)
			})
			innerCall := innerMacro.Stop()

			tabW := innerDims.Size.X
			tabRect := image.Rect(0, 0, tabW, barH)
			if isActive {
				paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{
					Min: image.Pt(0, max(0, barH-2)),
					Max: image.Pt(tabW, barH),
				}.Op())
			} else if hovered {
				hoverRect := image.Rect(0, 0, tabW, max(0, barH-1))
				paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(hoverRect).Op())
				paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(hoverRect).Path(), Width: 1}.Op())
			}
			addPointerCursor(gtx, tabRect)

			innerCall.Add(gtx.Ops)
			return layout.Dimensions{Size: image.Pt(tabW, barH)}
		})
		off.Pop()
		curX += d.Size.X
	}

	if hasOverflow {
		btnX := min(curX, max(0, barW-overflowBtnW))
		off := op.Offset(image.Pt(btnX, 0)).Push(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints = layout.Exact(image.Pt(overflowBtnW, barH))
		LayoutTabOverflowButton(bgtx, th, overflowState, barH)
		off.Pop()
		if overflowState.Open {
			overflowItems := BuildTabOverflowItems(overflowState, labels[:n], activeIdx, startIdx, endIdx, nil, onSelect)
			deferTabOverflowPopup(gtx, th, overflowState, btnX, barH, barW, false, overflowItems)
		}
	}

	return layout.Dimensions{Size: image.Pt(barW, barH)}
}
