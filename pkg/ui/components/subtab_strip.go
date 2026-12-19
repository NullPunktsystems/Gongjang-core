package components

import (
	"image"
	"image/color"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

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

	// Dark recessed capsule track spanning the visible sub-tabs.
	n := min(len(labels), len(clicks))
	if n == 0 || barW <= 0 {
		return layout.Dimensions{Size: image.Pt(barW, barH)}
	}
	if activeIdx < 0 || activeIdx >= n {
		activeIdx = 0
	}

	padX := gtx.Dp(unit.Dp(7))
	insetPx := gtx.Dp(unit.Dp(2))
	pillH := max(1, barH-insetPx*2)
	tabWidths, sumW := measureTabWidths(gtx, th, labels[:n], activeIdx, barW, pillH, padX)
	overflowState := tabOverflowStateFor(clicks[:n])
	overflowBtnW := gtx.Dp(TabOverflowButtonWidthDp)
	hasOverflow := sumW+insetPx*2 > barW && overflowState != nil && barW > overflowBtnW+insetPx*2
	availW := max(0, barW-insetPx*2)
	if hasOverflow {
		availW = max(0, availW-overflowBtnW)
	}
	startIdx, endIdx := VisibleTabWindow(tabWidths, activeIdx, availW)
	hasOverflow = hasOverflow && (startIdx > 0 || endIdx < n)
	if !hasOverflow && overflowState != nil {
		overflowState.Close()
	}

	activeBg := th.Pal.BgActive
	if activeBg.A == 0 {
		activeBg = th.Pal.GlassFillElevated
	}
	trackBg := color.NRGBA{R: 0, G: 0, B: 0, A: 90}
	if !th.Dark {
		trackBg = th.Pal.BgCardInset
		if trackBg.A == 0 {
			trackBg = th.Pal.BgControl
		}
	}

	var activeX, activeW int
	var activeHovered bool

	macro := op.Record(gtx.Ops)
	curX := insetPx
	for i := startIdx; i < endIdx; i++ {
		lblText := labels[i]
		for clicks[i].Clicked(gtx) {
			if onSelect != nil {
				onSelect(i)
			}
		}
		if curX >= insetPx+availW {
			break
		}
		off := op.Offset(image.Pt(curX, insetPx)).Push(gtx.Ops)
		tabGtx := gtx
		tabGtx.Constraints.Min = image.Point{}
		tabGtx.Constraints.Max = image.Pt(max(0, insetPx+availW-curX), pillH)

		d := clicks[i].Layout(tabGtx, func(gtx layout.Context) layout.Dimensions {
			isActive := i == activeIdx
			hovered, _ := trackHover(gtx, &clicks[i])

			innerMacro := op.Record(gtx.Ops)
			innerDims := layout.Inset{Left: unit.Dp(7), Right: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
				return CenteredLabel(gtx, pillH, layout.Center, lbl)
			})
			innerCall := innerMacro.Stop()

			tabW := innerDims.Size.X
			tabRect := image.Rect(0, 0, tabW, pillH)
			tabR := themeRadiusPx(gtx, th.RadiusPill, unit.Dp(999), tabW, pillH)
			tabRR := clip.UniformRRect(tabRect, tabR)
			if isActive {
				activeX = curX
				activeW = tabW
				activeHovered = hovered
			} else if hovered {
				paint.FillShape(gtx.Ops, th.Pal.BgHover, tabRR.Op(gtx.Ops))
			}
			addPointerCursor(gtx, tabRect)

			innerCall.Add(gtx.Ops)
			return layout.Dimensions{Size: image.Pt(tabW, pillH)}
		})
		off.Pop()
		curX += d.Size.X
	}

	if hasOverflow {
		btnX := min(curX, max(insetPx, barW-insetPx-overflowBtnW))
		off := op.Offset(image.Pt(btnX, insetPx)).Push(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints = layout.Exact(image.Pt(overflowBtnW, pillH))
		LayoutTabOverflowButton(bgtx, th, overflowState, pillH)
		off.Pop()
		curX = btnX + overflowBtnW
		if overflowState.Open {
			overflowItems := BuildTabOverflowItems(overflowState, labels[:n], activeIdx, startIdx, endIdx, nil, onSelect)
			deferTabOverflowPopup(gtx, th, overflowState, btnX, barH, barW, false, overflowItems)
		}
	}
	call := macro.Stop()

	trackW := min(barW, curX+insetPx)
	trackRect := image.Rect(0, 0, trackW, barH)
	trackR := themeRadiusPx(gtx, th.RadiusPill, unit.Dp(999), trackW, barH)
	trackRR := clip.UniformRRect(trackRect, trackR)
	paint.FillShape(gtx.Ops, trackBg, trackRR.Op(gtx.Ops))
	trackClip := trackRR.Push(gtx.Ops)
	if activeW > 0 {
		drawX, drawW := stepPillSlide(gtx, &clicks[0], activeIdx, activeX, activeW)
		pillRect := image.Rect(drawX, insetPx, drawX+drawW, insetPx+pillH)
		pillR := themeRadiusPx(gtx, th.RadiusPill, unit.Dp(999), pillRect.Dx(), pillRect.Dy())
		pillRR := clip.UniformRRect(pillRect, pillR)
		fill := activeBg
		if activeHovered {
			fill = liftGlassFill(fill, th.Dark)
		}
		paint.FillShape(gtx.Ops, fill, pillRR.Op(gtx.Ops))
		drawActivePillTopEdge(gtx.Ops, th, pillRect, pillR)
	}
	call.Add(gtx.Ops)
	trackClip.Pop()

	return layout.Dimensions{Size: image.Pt(barW, barH)}
}
