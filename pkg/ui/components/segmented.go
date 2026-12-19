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

// SegmentedOpts configures the canonical Industrial CAD SegmentedControl layout.
type SegmentedOpts struct {
	FullWidth    bool    // true = fill Constraints.Max.X (equal-width when labels fit, proportional auto-fit when tight); false = intrinsic width
	HeightDp     unit.Dp // 0 defaults to 26dp (matches ButtonStandard; use 22dp to match ButtonCompact)
	IndicatorTop bool    // true = 2px AccentPrimary indicator bar on top edge; false = bottom edge (default)
}

// SegmentedControl renders the single canonical Industrial CAD segmented
// switcher (2dp chamfered corners, 1px HairlinePx perimeter border, 1px inner
// dividers, BgActive active fill with crisp 2px AccentPrimary bottom/top
// indicator bar, hover/pressed states, and CenteredLabel >=12sp).
func SegmentedControl(
	gtx layout.Context,
	th *theme.Theme,
	labels []string,
	activeIdx int,
	clicks []widget.Clickable,
	opts SegmentedOpts,
	onSelect func(int),
) layout.Dimensions {
	n := min(len(labels), len(clicks))
	if n == 0 {
		return layout.Dimensions{}
	}
	ptrs := make([]*widget.Clickable, n)
	for i := 0; i < n; i++ {
		ptrs[i] = &clicks[i]
	}
	return segmentedControlPtrs(gtx, th, labels[:n], activeIdx, ptrs, opts, onSelect)
}

// SegmentedStrip is a thin forwarding wrapper to the single canonical
// SegmentedControl (preserved for untouched license_modal.go compatibility).
func SegmentedStrip(
	gtx layout.Context,
	th *theme.Theme,
	clicks []*widget.Clickable,
	labels []string,
	active []bool,
	stripH int,
	onClick func(idx int),
) layout.Dimensions {
	activeIdx := -1
	for i, a := range active {
		if a {
			activeIdx = i
			break
		}
	}
	var hDp unit.Dp
	if stripH > 0 && gtx.Metric.PxPerDp > 0 {
		hDp = unit.Dp(float32(stripH) / gtx.Metric.PxPerDp)
	}
	return segmentedControlPtrs(gtx, th, labels, activeIdx, clicks, SegmentedOpts{HeightDp: hDp}, onClick)
}

func segmentedControlPtrs(
	gtx layout.Context,
	th *theme.Theme,
	labels []string,
	activeIdx int,
	clicks []*widget.Clickable,
	opts SegmentedOpts,
	onSelect func(int),
) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	n := min(len(labels), len(clicks))
	if n == 0 {
		return layout.Dimensions{}
	}

	hDp := opts.HeightDp
	if hDp <= 0 {
		hDp = unit.Dp(26)
	}
	insetPx := th.HairlinePx(gtx.Metric)
	innerH := max(1, gtx.Dp(hDp)-2*insetPx)
	padX := unit.Dp(10)
	if opts.FullWidth {
		padX = unit.Dp(6)
	}

	trackBg := th.Pal.BgPanel
	if !th.Dark {
		trackBg = th.Pal.BgCardInset
		if trackBg.A == 0 {
			trackBg = th.Pal.BgControl
		}
	}
	activeBg := th.Pal.BgActive
	if activeBg.A == 0 {
		activeBg = th.Pal.BgSelection
	}
	ctrlRadDp := th.RadiusCADControl
	if ctrlRadDp <= 0 {
		ctrlRadDp = unit.Dp(2)
	}

	var activeX, activeW int
	var activeHovered bool
	var animKey *widget.Clickable
	for _, c := range clicks[:n] {
		if c != nil {
			animKey = c
			break
		}
	}

	// For FullWidth controls, compute segment widths so labels never clip
	// into awkward ellipsis ("Pro...", "Mo...") in narrow inspector docks.
	var segWidths []int
	innerTotalW := max(0, gtx.Constraints.Max.X-2*insetPx)
	if opts.FullWidth && innerTotalW > 0 {
		segWidths, padX = computeFullWidthSegmentWidths(gtx, th, labels[:n], activeIdx, innerTotalW, innerH, padX)
	}

	macro := op.Record(gtx.Ops)
	offInner := op.Offset(image.Pt(insetPx, insetPx)).Push(gtx.Ops)
	var curX int
	totalW := innerTotalW
	for idx := 0; idx < n; idx++ {
		clk := clicks[idx]
		if clk == nil {
			continue
		}
		lblText := labels[idx]
		for clk.Clicked(gtx) {
			if onSelect != nil {
				onSelect(idx)
			}
		}
		isActive := idx == activeIdx
		segGtx := gtx
		var fixedW int
		if opts.FullWidth && len(segWidths) == n {
			fixedW = segWidths[idx]
			segGtx.Constraints.Min = image.Pt(fixedW, 0)
			segGtx.Constraints.Max = image.Pt(fixedW, innerH)
		} else {
			segGtx.Constraints.Min = image.Point{}
			segGtx.Constraints.Max = image.Pt(max(0, totalW-curX), innerH)
		}

		off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
		d := clk.Layout(segGtx, func(gtx layout.Context) layout.Dimensions {
			hovered, pressed := trackHover(gtx, clk)

			innerMacro := op.Record(gtx.Ops)
			innerDims := layout.Inset{Left: padX, Right: padX}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, lblText)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				if isActive {
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextPrimary
				} else {
					lbl.Color = th.Pal.TextSecondary
					if hovered || pressed {
						lbl.Color = th.Pal.TextPrimary
					}
				}
				return CenteredLabel(gtx, innerH, layout.Center, lbl)
			})
			innerCall := innerMacro.Stop()

			segW := innerDims.Size.X
			if opts.FullWidth && len(segWidths) == n {
				segW = fixedW
			}
			segRect := image.Rect(0, 0, segW, innerH)
			segR := themeRadiusPx(gtx, ctrlRadDp, unit.Dp(2), segW, innerH)
			segRR := clip.UniformRRect(segRect, segR)
			switch {
			case isActive:
				activeX = curX
				activeW = segW
				activeHovered = hovered
			case pressed:
				paint.FillShape(gtx.Ops, activeBg, segRR.Op(gtx.Ops))
			case hovered:
				paint.FillShape(gtx.Ops, th.Pal.BgHover, segRR.Op(gtx.Ops))
			}
			addPointerCursor(gtx, segRect)
			cl := segRR.Push(gtx.Ops)
			offX := max(0, (segW-innerDims.Size.X)/2)
			st := op.Offset(image.Pt(offX, 0)).Push(gtx.Ops)
			innerCall.Add(gtx.Ops)
			st.Pop()
			cl.Pop()
			return layout.Dimensions{Size: image.Pt(segW, innerH)}
		})
		off.Pop()
		// Crisp 1px vertical hairline divider between adjacent inactive segments.
		if idx > 0 && idx != activeIdx && idx-1 != activeIdx && th.Pal.BorderSubtle.A > 0 {
			divW := th.HairlinePx(gtx.Metric)
			divPad := max(2, innerH/5)
			divRect := image.Rect(curX, divPad, curX+divW, max(divPad+1, innerH-divPad))
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect(divRect).Op())
		}
		curX += d.Size.X
	}
	offInner.Pop()
	call := macro.Stop()

	outW := curX + 2*insetPx
	if opts.FullWidth && gtx.Constraints.Max.X > 0 {
		outW = max(outW, gtx.Constraints.Max.X)
	}
	outH := innerH + 2*insetPx
	rect := image.Rect(0, 0, outW, outH)
	radius := themeRadiusPx(gtx, ctrlRadDp, unit.Dp(2), rect.Dx(), rect.Dy())
	rr := clip.UniformRRect(rect, radius)
	paint.FillShape(gtx.Ops, trackBg, rr.Op(gtx.Ops))
	outerClip := rr.Push(gtx.Ops)
	if activeW > 0 {
		drawX, drawW := stepPillSlide(gtx, animKey, activeIdx, activeX, activeW)
		segRect := image.Rect(insetPx+drawX, insetPx, insetPx+drawX+drawW, insetPx+innerH)
		segR := themeRadiusPx(gtx, ctrlRadDp, unit.Dp(2), segRect.Dx(), segRect.Dy())
		segRR := clip.UniformRRect(segRect, segR)
		fill := activeBg
		if activeHovered {
			fill = liftGlassFill(fill, th.Dark)
		}
		paint.FillShape(gtx.Ops, fill, segRR.Op(gtx.Ops))
		DrawCADIndicatorBar(gtx.Ops, gtx, th, segRect, opts.IndicatorTop, th.Pal.AccentPrimary)
	}
	call.Add(gtx.Ops)
	outerClip.Pop()
	DrawCADBorder(gtx.Ops, gtx, th, rect, radius, th.Pal.BorderSubtle)
	return layout.Dimensions{Size: rect.Max}
}

// computeFullWidthSegmentWidths chooses equal-width slots when all labels fit
// comfortably, and falls back to proportional intrinsic-width allocation with
// tightened padding when the container is narrow so labels never clip.
func computeFullWidthSegmentWidths(
	gtx layout.Context,
	th *theme.Theme,
	labels []string,
	activeIdx int,
	totalW, innerH int,
	defaultPadX unit.Dp,
) ([]int, unit.Dp) {
	n := len(labels)
	widths := make([]int, n)
	if n == 0 || totalW <= 0 {
		return widths, defaultPadX
	}

	textW := make([]int, n)
	maxTextW := 0
	sumTextW := 0
	var scratch op.Ops
	for i, lblText := range labels {
		scratch.Reset()
		mgtx := gtx
		mgtx.Ops = &scratch
		mgtx.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(max(totalW, 1), innerH)}
		lbl := material.Body2(th.Mat, lblText)
		lbl.TextSize = unit.Sp(12)
		lbl.MaxLines = 1
		if i == activeIdx {
			lbl.Font.Weight = font.SemiBold
		}
		d := lbl.Layout(mgtx)
		textW[i] = d.Size.X
		if d.Size.X > maxTextW {
			maxTextW = d.Size.X
		}
		sumTextW += d.Size.X
	}

	padX := defaultPadX
	padPx := gtx.Dp(padX)
	equalW := totalW / n
	if maxTextW+2*padPx <= equalW {
		used := 0
		for i := 0; i < n; i++ {
			if i == n-1 {
				widths[i] = max(0, totalW-used)
			} else {
				widths[i] = equalW
			}
			used += widths[i]
		}
		return widths, padX
	}

	// Tighten horizontal padding so all labels fit cleanly without truncation.
	for _, cand := range []unit.Dp{unit.Dp(4), unit.Dp(2), unit.Dp(1)} {
		if cand < padX {
			padX = cand
			padPx = gtx.Dp(padX)
			if sumTextW+2*padPx*n <= totalW {
				break
			}
		}
	}

	// Distribute width proportionally to intrinsic text width + equal share of slack.
	minTotal := sumTextW + 2*padPx*n
	slack := totalW - minTotal
	used := 0
	if slack >= 0 {
		extraEach := slack / n
		for i := 0; i < n; i++ {
			if i == n-1 {
				widths[i] = max(1, totalW-used)
			} else {
				widths[i] = textW[i] + 2*padPx + extraEach
			}
			used += widths[i]
		}
		return widths, padX
	}

	// Extremely tight container: proportional share of totalW.
	denom := max(1, sumTextW)
	for i := 0; i < n; i++ {
		if i == n-1 {
			widths[i] = max(1, totalW-used)
		} else {
			widths[i] = max(1, (totalW*textW[i])/denom)
		}
		used += widths[i]
	}
	return widths, padX
}
