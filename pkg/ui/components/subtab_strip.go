package components

import (
	"image"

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

// SubTabStrip renders a flush 24dp Industrial CAD sub-tab bar with BgHeader
// fill, 1px HairlinePx BorderSubtle bottom hairline, auto-fitting compact tab
// padding (so tabs never clip into "Pro..." / "Mo..."), overflow popover for
// excess tabs, and a crisp 2px bottom AccentPrimary active indicator bar.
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

	n := min(len(labels), len(clicks))
	if n == 0 || barW <= 0 {
		return layout.Dimensions{Size: image.Pt(barW, barH)}
	}
	if activeIdx < 0 || activeIdx >= n {
		activeIdx = 0
	}

	insetPx := th.HairlinePx(gtx.Metric)
	tabH := max(1, barH-insetPx)

	// Auto-fit horizontal padding (8dp -> 5dp -> 3dp) so standard tab sets fit
	// crisply without ellipsis truncation or unnecessary overflow menus.
	padXDp := unit.Dp(8)
	padX := gtx.Dp(padXDp)
	tabWidths, sumW := measureTabWidths(gtx, th, labels[:n], activeIdx, barW, tabH, padX)
	if sumW > barW {
		for _, cand := range []unit.Dp{unit.Dp(5), unit.Dp(3)} {
			candPx := gtx.Dp(cand)
			wCand, sCand := measureTabWidths(gtx, th, labels[:n], activeIdx, barW, tabH, candPx)
			padXDp = cand
			padX = candPx
			tabWidths = wCand
			sumW = sCand
			if sumW <= barW {
				break
			}
		}
	}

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

	activeBg := th.Pal.BgActive
	if activeBg.A == 0 {
		activeBg = th.Pal.BgSelection
	}
	trackBg := th.Pal.BgHeader
	if trackBg.A == 0 {
		trackBg = th.Pal.BgPanel
	}
	ctrlRadDp := th.RadiusCADControl
	if ctrlRadDp <= 0 {
		ctrlRadDp = unit.Dp(2)
	}

	var activeX, activeW int
	var activeHovered bool

	macro := op.Record(gtx.Ops)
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
		tabGtx.Constraints.Max = image.Pt(max(0, availW-curX), tabH)

		d := clicks[i].Layout(tabGtx, func(gtx layout.Context) layout.Dimensions {
			isActive := i == activeIdx
			hovered, _ := trackHover(gtx, &clicks[i])

			innerMacro := op.Record(gtx.Ops)
			innerDims := layout.Inset{Left: padXDp, Right: padXDp}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
				return CenteredLabel(gtx, tabH, layout.Center, lbl)
			})
			innerCall := innerMacro.Stop()

			tabW := innerDims.Size.X
			tabRect := image.Rect(0, 0, tabW, tabH)
			tabR := themeRadiusPx(gtx, ctrlRadDp, unit.Dp(2), tabW, tabH)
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
			return layout.Dimensions{Size: image.Pt(tabW, tabH)}
		})
		off.Pop()
		curX += d.Size.X
	}

	if hasOverflow {
		btnX := min(curX, max(0, barW-overflowBtnW))
		off := op.Offset(image.Pt(btnX, 0)).Push(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints = layout.Exact(image.Pt(overflowBtnW, tabH))
		LayoutTabOverflowButton(bgtx, th, overflowState, tabH)
		off.Pop()
		if overflowState.Open {
			overflowItems := BuildTabOverflowItems(overflowState, labels[:n], activeIdx, startIdx, endIdx, nil, onSelect)
			deferTabOverflowPopup(gtx, th, overflowState, btnX, barH, barW, false, overflowItems)
		}
	}
	call := macro.Stop()

	barRect := image.Rect(0, 0, barW, barH)
	paint.FillShape(gtx.Ops, trackBg, clip.Rect(barRect).Op())
	barClip := clip.Rect(barRect).Push(gtx.Ops)
	if activeW > 0 {
		drawX, drawW := stepPillSlide(gtx, &clicks[0], activeIdx, activeX, activeW)
		tabRect := image.Rect(drawX, 0, drawX+drawW, tabH)
		tabR := themeRadiusPx(gtx, ctrlRadDp, unit.Dp(2), tabRect.Dx(), tabRect.Dy())
		fill := activeBg
		if activeHovered {
			fill = liftGlassFill(fill, th.Dark)
		}
		paint.FillShape(gtx.Ops, fill, clip.UniformRRect(tabRect, tabR).Op(gtx.Ops))
		DrawCADIndicatorBar(gtx.Ops, gtx, th, tabRect, false, th.Pal.AccentPrimary)
	}
	call.Add(gtx.Ops)
	// Crisp 1px HairlinePx bottom divider spanning the full strip width.
	if th.Pal.BorderSubtle.A > 0 {
		lineY := max(0, barH-insetPx)
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect(image.Rect(0, lineY, barW, barH)).Op())
	}
	barClip.Pop()

	return layout.Dimensions{Size: image.Pt(barW, barH)}
}
