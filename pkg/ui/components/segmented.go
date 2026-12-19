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

// SegmentedOpts configures the canonical SegmentedControl layout.
type SegmentedOpts struct {
	FullWidth bool    // true = equal-width segments filling Constraints.Max.X; false = intrinsic width
	HeightDp  unit.Dp // 0 defaults to 26dp (matches ButtonStandard; use 22dp to match ButtonCompact)
}

// SegmentedControl renders the single canonical clipped machined CAD segmented
// mode switcher (2dp outer radius, 1px hairline border, BgSelection active fill
// with subtle accent highlight border, hover/pressed states, 1px inner dividers,
// CenteredLabel >=12sp).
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
	insetDp := unit.Dp(1)
	innerH := max(1, gtx.Dp(hDp)-2*gtx.Dp(insetDp))
	padX := unit.Dp(12)
	if opts.FullWidth {
		padX = unit.Dp(8)
	}

	trackBg := color.NRGBA{R: 0, G: 0, B: 0, A: 90}
	if !th.Dark {
		trackBg = th.Pal.BgCardInset
		if trackBg.A == 0 {
			trackBg = th.Pal.BgControl
		}
	}
	activeBg := th.Pal.BgActive
	if activeBg.A == 0 {
		activeBg = th.Pal.GlassFillElevated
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

	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(insetDp).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		totalW := gtx.Constraints.Max.X
		curX := 0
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
			if opts.FullWidth {
				fixedW = totalW / n
				if idx == n-1 {
					fixedW = max(0, totalW-curX)
				}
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
				if opts.FullWidth {
					segW = fixedW
				}
				segRect := image.Rect(0, 0, segW, innerH)
				segR := themeRadiusPx(gtx, th.RadiusPill, unit.Dp(999), segW, innerH)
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
			curX += d.Size.X
		}
		if opts.FullWidth {
			return layout.Dimensions{Size: image.Pt(totalW, innerH)}
		}
		return layout.Dimensions{Size: image.Pt(curX, innerH)}
	})
	call := macro.Stop()

	outW := dims.Size.X
	if opts.FullWidth {
		outW = max(dims.Size.X, gtx.Constraints.Max.X)
	}
	rect := image.Rect(0, 0, outW, dims.Size.Y)
	radius := themeRadiusPx(gtx, th.RadiusPill, unit.Dp(999), rect.Dx(), rect.Dy())
	rr := clip.UniformRRect(rect, radius)
	paint.FillShape(gtx.Ops, trackBg, rr.Op(gtx.Ops))
	outerClip := rr.Push(gtx.Ops)
	if activeW > 0 {
		drawX, drawW := stepPillSlide(gtx, animKey, activeIdx, activeX, activeW)
		inPx := gtx.Dp(insetDp)
		pillRect := image.Rect(inPx+drawX, inPx, inPx+drawX+drawW, inPx+innerH)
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
	outerClip.Pop()
	return layout.Dimensions{Size: rect.Max}
}
