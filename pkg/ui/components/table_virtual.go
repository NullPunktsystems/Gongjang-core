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

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func normalizeColWeights(n int, weights []float32) []float32 {
	if len(weights) == n {
		return weights
	}
	out := make([]float32, n)
	for i := range out {
		out[i] = 1
	}
	return out
}

func computeGridColWidths(totalW int, weights []float32) []int {
	var weightSum float32
	for _, wt := range weights {
		if wt <= 0 {
			wt = 1
		}
		weightSum += wt
	}
	colWidths := make([]int, len(weights))
	usedW := 0
	for i, wt := range weights {
		if wt <= 0 {
			wt = 1
		}
		if i == len(weights)-1 {
			colWidths[i] = max(0, totalW-usedW)
		} else {
			cw := int(float32(totalW) * (wt / weightSum))
			colWidths[i] = cw
			usedW += cw
		}
	}
	return colWidths
}

// DataTableVirtual renders an aligned multi-column table with a sticky header
// and a virtualized widget.List body so large tables lay out in O(visible rows).
// Pass a persistent *widget.List for interactive scrolling; if list is nil, a
// transient vertical widget.List is used (still O(visible rows) per frame).
func DataTableVirtual(
	gtx layout.Context,
	th *theme.Theme,
	list *widget.List,
	headers []string,
	weights []float32,
	rows [][]TableCell,
) layout.Dimensions {
	if len(headers) == 0 {
		return layout.Dimensions{}
	}
	weights = normalizeColWeights(len(headers), weights)
	if list == nil {
		list = &widget.List{List: layout.List{Axis: layout.Vertical}}
	} else {
		list.Axis = layout.Vertical
	}

	headerBg := th.Pal.BgHeader
	altBg := th.Pal.BgRowAlt

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			macro := op.Record(gtx.Ops)
			dims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				cols := make([]layout.FlexChild, len(headers))
				for i, h := range headers {
					txt := h
					cols[i] = layout.Flexed(weights[i], func(gtx layout.Context) layout.Dimensions {
						lbl := Label(th, txt)
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Weight = font.SemiBold
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx, th)
					})
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, cols...)
			})
			call := macro.Stop()
			w := max(dims.Size.X, gtx.Constraints.Max.X)
			paint.FillShape(gtx.Ops, headerBg, clip.Rect{Max: image.Pt(w, dims.Size.Y)}.Op())
			call.Add(gtx.Ops)
			return layout.Dimensions{Size: image.Pt(w, dims.Size.Y)}
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return ScrollList(gtx, th, list, len(rows), func(gtx layout.Context, rIdx int) layout.Dimensions {
				r := rows[rIdx]
				even := rIdx%2 == 1
				macro := op.Record(gtx.Ops)
				dims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					cols := make([]layout.FlexChild, len(headers))
					for cIdx := range headers {
						var cell TableCell
						if cIdx < len(r) {
							cell = r[cIdx]
						}
						cols[cIdx] = layout.Flexed(weights[cIdx], func(gtx layout.Context) layout.Dimensions {
							if cell.IsBadge {
								return Badge(gtx, th, cell.Text, cell.Tone)
							}
							lbl := Label(th, cell.Text)
							lbl.TextSize = unit.Sp(12.5)
							lbl.Color = th.Pal.TextPrimary
							return lbl.Layout(gtx, th)
						})
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, cols...)
				})
				call := macro.Stop()
				w := max(dims.Size.X, gtx.Constraints.Max.X)
				if even {
					paint.FillShape(gtx.Ops, altBg, clip.Rect{Max: image.Pt(w, dims.Size.Y)}.Op())
				}
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: image.Pt(w, dims.Size.Y)}
			})
		}),
	)
}

// DenseGridTableVirtual renders a crisp 1px-hairline engineering spreadsheet
// table (26dp sticky header, 24dp virtualized rows, vertical column hairlines)
// backed by widget.List so large tables render in O(visible rows).
func DenseGridTableVirtual(
	gtx layout.Context,
	th *theme.Theme,
	list *widget.List,
	headers []string,
	weights []float32,
	rows [][]TableCell,
) layout.Dimensions {
	if len(headers) == 0 {
		return layout.Dimensions{}
	}
	weights = normalizeColWeights(len(headers), weights)
	if list == nil {
		list = &widget.List{List: layout.List{Axis: layout.Vertical}}
	} else {
		list.Axis = layout.Vertical
	}

	totalW := gtx.Constraints.Max.X
	hdrH := gtx.Dp(unit.Dp(26))
	rowH := gtx.Dp(unit.Dp(24))
	colWidths := computeGridColWidths(totalW, weights)

	drawGridRow := func(gtx layout.Context, h int, bg color.NRGBA, bottomCol color.NRGBA, drawCell func(cIdx int, gtx layout.Context)) layout.Dimensions {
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
		return layout.Dimensions{Size: image.Pt(totalW, h)}
	}

	// Render sticky header + virtualized body.
	hdrDims := drawGridRow(gtx, hdrH, th.Pal.BgHeader, th.Pal.BorderStrong, func(cIdx int, gtx layout.Context) {
		layout.Inset{Left: unit.Dp(8), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := Label(th, headers[cIdx])
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextSecondary
			return CenteredText(gtx, th, hdrH, layout.W, lbl)
		})
	})

	bodyMaxH := max(0, gtx.Constraints.Max.Y-hdrDims.Size.Y)
	bodyH := 0
	if bodyMaxH > 0 && len(rows) > 0 {
		off := op.Offset(image.Pt(0, hdrDims.Size.Y)).Push(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints = layout.Constraints{
			Min: image.Pt(totalW, 0),
			Max: image.Pt(totalW, bodyMaxH),
		}
		bDims := ScrollList(bgtx, th, list, len(rows), func(gtx layout.Context, rIdx int) layout.Dimensions {
			bg := th.Pal.BgPanel
			if rIdx%2 == 1 {
				bg = th.Pal.BgRowAlt
			}
			r := rows[rIdx]
			return drawGridRow(gtx, rowH, bg, th.Pal.BorderSubtle, func(cIdx int, gtx layout.Context) {
				var cell TableCell
				if cIdx < len(r) {
					cell = r[cIdx]
				}
				layout.Inset{Left: unit.Dp(8), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if cell.IsBadge {
						lbl := Label(th, cell.Text)
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Weight = font.SemiBold
						lbl.MaxLines = 1
						switch cell.Tone {
						case ToneAccent:
							lbl.Color = th.Pal.AccentPrimary
						case ToneCaution:
							lbl.Color = th.Pal.StatusCaution
						case ToneCritical:
							lbl.Color = th.Pal.StatusCritical
						default:
							lbl.Color = th.Pal.TextSecondary
						}
						return CenteredText(gtx, th, rowH, layout.W, lbl)
					}
					lbl := Label(th, cell.Text)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextPrimary
					return CenteredText(gtx, th, rowH, layout.W, lbl)
				})
			})
		})
		off.Pop()
		bodyH = bDims.Size.Y
	}

	totalH := hdrDims.Size.Y + bodyH
	outer := image.Rect(0, 0, totalW, totalH)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(outer).Path(), Width: 1}.Op())
	return layout.Dimensions{Size: outer.Max}
}
