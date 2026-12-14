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
	// Outer 1dp border inset on top and bottom yields total height == hDp.
	innerH := max(1, gtx.Dp(hDp)-2*gtx.Dp(unit.Dp(1)))
	radius := gtx.Dp(unit.Dp(2))
	padX := unit.Dp(10)
	if opts.FullWidth {
		padX = unit.Dp(6)
	}

	trackBg := th.Pal.BgHeader
	activeBg := th.Pal.BgSelection
	if !th.Dark {
		activeBg = th.Pal.BgElevated
	}

	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(unit.Dp(1)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
				cl := clip.Rect(segRect).Push(gtx.Ops)
				switch {
				case isActive:
					paint.FillShape(gtx.Ops, activeBg, clip.Rect(segRect).Op())
					borderCol := withAlpha(th.Pal.AccentPrimary, 140)
					if hovered {
						borderCol = th.Pal.AccentPrimary
					}
					paint.FillShape(gtx.Ops, borderCol, clip.Stroke{
						Path:  clip.Rect(segRect).Path(),
						Width: 1,
					}.Op())
				case pressed:
					paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(segRect).Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{
						Path:  clip.Rect(segRect).Path(),
						Width: 1,
					}.Op())
				case hovered:
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(segRect).Op())
					paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{
						Path:  clip.Rect(segRect).Path(),
						Width: 1,
					}.Op())
				}
				if idx > 0 && !isActive && idx-1 != activeIdx {
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(1, innerH)}.Op())
				}
				addPointerCursor(gtx, segRect)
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
	rr := clip.UniformRRect(rect, radius)
	paint.FillShape(gtx.Ops, trackBg, rr.Op(gtx.Ops))
	outerClip := rr.Push(gtx.Ops)
	call.Add(gtx.Ops)
	outerClip.Pop()
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	return layout.Dimensions{Size: rect.Max}
}
