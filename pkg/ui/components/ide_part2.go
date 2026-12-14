package components

import (
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"image"
	"image/color"
)

// CategoryHeader renders the canonical 28dp full-width Tier 2 inspector
// category bar with 1px top/bottom hairlines and a vertically centered disclosure caret.
func CategoryHeader(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, title string, expanded bool, onToggle func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onToggle != nil {
				onToggle()
			}
		}
	}
	h := gtx.Dp(unit.Dp(28))
	w := gtx.Constraints.Max.X

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered, _ := trackHover(gtx, clk)
		bg := th.Pal.BgCategory
		border := th.Pal.BorderSubtle
		if hovered {
			bg = th.Pal.BgHover
			border = th.Pal.BorderStrong
		}
		rect := image.Rect(0, 0, w, h)
		paint.FillShape(gtx.Ops, bg, clip.Rect(rect).Op())
		paint.FillShape(gtx.Ops, border, clip.Rect{Max: image.Pt(w, 1)}.Op())
		paint.FillShape(gtx.Ops, border, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())
		if clk != nil {
			addPointerCursor(gtx, rect)
		}

		rgtx := gtx
		rgtx.Constraints = layout.Exact(rect.Max)
		triW := gtx.Dp(unit.Dp(16))
		triSz := gtx.Dp(unit.Dp(8))
		HRow(rgtx, h, unit.Dp(10),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				drawDisclosureTriangle(gtx.Ops, float32(triW)*0.4, float32(triSz)*0.5, float32(triSz), expanded, th.Pal.TextSecondary)
				return layout.Dimensions{Size: image.Pt(triW, triSz)}
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, title)
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Weight = font.SemiBold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return CenteredLabel(gtx, h, layout.W, lbl)
			}),
		)
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// PropCategoryHeader is a compatibility forwarding alias for Trace callers;
// new code should call CategoryHeader directly.
func PropCategoryHeader(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, title string, expanded bool, onToggle func()) layout.Dimensions {
	return CategoryHeader(gtx, th, clk, title, expanded, onToggle)
}

// propRowFrame draws a standard 2-column (48% | 52%) PropertyGrid row with a
// subtle horizontal bottom hairline only.
func propRowFrame(gtx layout.Context, th *theme.Theme, h int, label string, even bool, valueWidget func(gtx layout.Context) layout.Dimensions) layout.Dimensions {
	w := gtx.Constraints.Max.X
	bg := th.Pal.BgPanel
	if even {
		bg = th.Pal.BgRowAlt
	}
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(w, h)}.Op())

	labelW := int(float32(w) * 0.48)
	valW := max(0, w-labelW-1)

	paint.FillShape(gtx.Ops, withAlpha(th.Pal.BorderSubtle, 150), clip.Rect{
		Min: image.Pt(0, h-1),
		Max: image.Pt(w, h),
	}.Op())

	// Left cell (Property name)
	leftClip := clip.Rect{Max: image.Pt(labelW, h)}.Push(gtx.Ops)
	lgtx := gtx
	lgtx.Constraints = layout.Exact(image.Pt(labelW, h))
	layout.Inset{Left: unit.Dp(10), Right: unit.Dp(6)}.Layout(lgtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, label)
		lbl.TextSize = unit.Sp(12)
		lbl.MaxLines = 1
		lbl.Color = th.Pal.TextSecondary
		return CenteredLabel(gtx, h, layout.W, lbl)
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

// PropRowText renders a 26dp 2-column read-only telemetry row with a muted
// label, tabular monospace value, and subtle horizontal bottom hairline only.
func PropRowText(gtx layout.Context, th *theme.Theme, label, value string, even bool) layout.Dimensions {
	h := gtx.Dp(unit.Dp(26))
	return propRowFrame(gtx, th, h, label, even, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, value)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Typeface = font.Typeface("monospace")
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextPrimary
			return CenteredLabel(gtx, h, layout.W, lbl)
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
	sz := gtx.Dp(unit.Dp(20))
	draw := func(gtx layout.Context) layout.Dimensions {
		hovered, pressed := trackHover(gtx, clk)
		bg := th.Pal.BgElevated
		border := th.Pal.BorderStrong
		switch {
		case pressed:
			bg = th.Pal.BgSelection
			border = hoverBorderLift(th)
		case hovered:
			bg = th.Pal.BgHover
			border = hoverBorderLift(th)
		}
		rect := image.Rect(0, 0, sz, sz)
		rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(2)))
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		if clk != nil {
			addPointerCursor(gtx, rect)
		}
		bgtx := gtx
		bgtx.Constraints = layout.Exact(rect.Max)
		lbl := material.Body2(th.Mat, glyph)
		lbl.TextSize = unit.Sp(12)
		lbl.Font.Weight = font.Bold
		lbl.MaxLines = 1
		lbl.Color = th.Pal.TextPrimary
		CenteredLabel(bgtx, sz, layout.Center, lbl)
		return layout.Dimensions{Size: rect.Max}
	}
	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

// PropRowStepper renders a 26dp 2-column editable Property | [Value] [-] [+] row
// with a recessed Tier 3 value box and precision stepper buttons.
func PropRowStepper(gtx layout.Context, th *theme.Theme, label, value string, even bool, minusClk, plusClk *widget.Clickable, onMinus, onPlus func()) layout.Dimensions {
	h := gtx.Dp(unit.Dp(26))
	fieldH := gtx.Dp(unit.Dp(20))
	fieldR := gtx.Dp(unit.Dp(2))
	return propRowFrame(gtx, th, h, label, even, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						fw := gtx.Constraints.Max.X
						if fw < 1 {
							return layout.Dimensions{}
						}
						rect := image.Rect(0, 0, fw, fieldH)
						rr := clip.UniformRRect(rect, fieldR)
						paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
						paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
						fgtx := gtx
						fgtx.Constraints = layout.Exact(rect.Max)
						cl := clip.Rect(rect).Push(gtx.Ops)
						layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(fgtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, value)
							lbl.TextSize = unit.Sp(12)
							lbl.Font.Typeface = font.Typeface("monospace")
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextPrimary
							return CenteredLabel(gtx, fieldH, layout.W, lbl)
						})
						cl.Pop()
						return layout.Dimensions{Size: rect.Max}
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

// PropRowToggle renders a 26dp 2-column Property | [x] On / [ ] Off checkbox row.
func PropRowToggle(gtx layout.Context, th *theme.Theme, label string, value bool, even bool, clk *widget.Clickable, onToggle func()) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onToggle != nil {
				onToggle()
			}
		}
	}
	h := gtx.Dp(unit.Dp(26))
	boxSz := gtx.Dp(unit.Dp(16))

	return propRowFrame(gtx, th, h, label, even, func(gtx layout.Context) layout.Dimensions {
		drawCell := func(gtx layout.Context) layout.Dimensions {
			hovered, pressed := trackHover(gtx, clk)
			cellRect := image.Rect(0, 0, gtx.Constraints.Max.X, h)
			boxBorder := th.Pal.BorderStrong
			if pressed {
				paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(cellRect).Op())
				boxBorder = hoverBorderLift(th)
			} else if hovered {
				paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(cellRect).Op())
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(cellRect).Path(), Width: 1}.Op())
				boxBorder = hoverBorderLift(th)
			}
			if clk != nil {
				addPointerCursor(gtx, cellRect)
			}
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							rect := image.Rect(0, 0, boxSz, boxSz)
							if value {
								paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
								paint.FillShape(gtx.Ops, boxBorder, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
								drawVectorCheck(gtx.Ops, 0, 0, float32(boxSz), th.Pal.TextPrimary)
							} else {
								boxBg := th.Pal.BgElevated
								if hovered {
									boxBg = th.Pal.BgHover
								}
								paint.FillShape(gtx.Ops, boxBg, clip.Rect(rect).Op())
								paint.FillShape(gtx.Ops, boxBorder, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
							}
							return layout.Dimensions{Size: rect.Max}
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							stateText := "Off"
							stateCol := th.Pal.TextSecondary
							if value {
								stateText = "On"
								stateCol = th.Pal.TextPrimary
							} else if hovered {
								stateCol = th.Pal.TextPrimary
							}
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, stateText)
								lbl.TextSize = unit.Sp(12)
								lbl.MaxLines = 1
								lbl.Color = stateCol
								return CenteredLabel(gtx, h, layout.W, lbl)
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
	hdrH := gtx.Dp(unit.Dp(26))
	rowH := gtx.Dp(unit.Dp(24))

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
			lbl := material.Body2(th.Mat, headers[cIdx])
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextSecondary
			return CenteredLabel(gtx, hdrH, layout.W, lbl)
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
				if cell.IsBadge {
					lbl := material.Body2(th.Mat, cell.Text)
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
					return CenteredLabel(gtx, rowH, layout.W, lbl)
				}
				lbl := material.Body2(th.Mat, cell.Text)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return CenteredLabel(gtx, rowH, layout.W, lbl)
			})
		})
		curY += rowH
	}

	// Crisp 1px outer frame
	outer := image.Rect(0, 0, totalW, curY)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(outer).Path(), Width: 1}.Op())
	return layout.Dimensions{Size: outer.Max}
}

// StatusDot draws a sharp 2px vertical hairline indicator of height sizeDp (0dp radius).
func StatusDot(gtx layout.Context, col color.NRGBA, sizeDp unit.Dp) layout.Dimensions {
	barH := max(4, gtx.Dp(sizeDp))
	rect := image.Rect(0, 0, 2, barH)
	paint.FillShape(gtx.Ops, col, clip.Rect(rect).Op())
	return layout.Dimensions{Size: rect.Max}
}

// StatusCell renders a flat 24dp hairline-separated status bar cell (12sp text,
// 10dp horizontal padding, subtle 1px right divider). Neutral/nominal cells use
// TextSecondary; warning/error accents (StatusCaution / StatusCritical) tint
// the label SemiBold.
func StatusCell(gtx layout.Context, th *theme.Theme, text string, accent color.NRGBA) layout.Dimensions {
	h := gtx.Dp(unit.Dp(24))

	macro := op.Record(gtx.Ops)
	sgtx := gtx
	sgtx.Constraints.Min = image.Point{}
	sgtx.Constraints.Max.Y = h
	dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(sgtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, text)
		lbl.TextSize = unit.Sp(12)
		lbl.MaxLines = 1
		if accent.A > 0 && (accent == th.Pal.StatusCaution || accent == th.Pal.StatusCritical) {
			lbl.Font.Weight = font.SemiBold
			lbl.Color = accent
		} else {
			lbl.Color = th.Pal.TextSecondary
		}
		return CenteredLabel(gtx, h, layout.W, lbl)
	})
	call := macro.Stop()

	w := dims.Size.X
	if gtx.Constraints.Max.X > 0 && w > gtx.Constraints.Max.X {
		w = gtx.Constraints.Max.X
	}
	cl := clip.Rect{Max: image.Pt(w, h)}.Push(gtx.Ops)
	call.Add(gtx.Ops)
	// Subtle 1px right divider
	if w > 0 {
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
			Min: image.Pt(w-1, 4),
			Max: image.Pt(w, h-4),
		}.Op())
	}
	cl.Pop()
	return layout.Dimensions{Size: image.Pt(w, h)}
}

// flyoutSliderRow renders the canonical 52dp industrial slider with an inline
// "Label  [value]" header above a thin track and sharp rectangular thumb.
// Right-side track inset (>= thumbW/2 + 6dp) ensures a 100% thumb never clips
// against the right dock border.
func flyoutSliderRow(gtx layout.Context, th *theme.Theme, label, value string, fl *widget.Float) (layout.Dimensions, bool) {
	changed := false
	if fl != nil {
		changed = fl.Update(gtx)
	}
	h := gtx.Dp(unit.Dp(52))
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
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							valLbl := material.Body2(th.Mat, "["+value+"]")
							valLbl.TextSize = unit.Sp(12)
							valLbl.Font.Typeface = font.Typeface("monospace")
							valLbl.Font.Weight = font.SemiBold
							valLbl.MaxLines = 1
							valLbl.Color = th.Pal.TextPrimary
							return valLbl.Layout(gtx)
						})
					}),
				)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				fullW := gtx.Constraints.Max.X
				trackH := gtx.Constraints.Max.Y
				barH := max(4, gtx.Dp(unit.Dp(4)))
				thumbW := max(7, gtx.Dp(unit.Dp(8)))
				thumbH := max(13, gtx.Dp(unit.Dp(14)))
				// Right-side track inset >= half thumb width + 6dp so 100% thumb never clips.
				rightInset := thumbW/2 + gtx.Dp(unit.Dp(6))
				trackW := fullW - rightInset
				if trackW < thumbW+4 || trackH < 6 {
					return layout.Dimensions{Size: image.Pt(fullW, trackH)}
				}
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

				trackRect := image.Rect(0, midY-barH/2, trackW, midY-barH/2+barH)
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect(trackRect).Op())

				usableW := max(0, trackW-thumbW)
				thumbX := int(val * float32(usableW))
				fillEnd := min(trackW, thumbX+thumbW/2)
				fillCol := th.Pal.BorderStrong
				if !th.Dark {
					fillCol = th.Pal.TextMuted
				}
				if fl != nil && fl.Dragging() {
					fillCol = th.Pal.AccentPrimary
				}
				if fillEnd > 0 {
					fillRect := image.Rect(0, trackRect.Min.Y, fillEnd, trackRect.Max.Y)
					paint.FillShape(gtx.Ops, fillCol, clip.Rect(fillRect).Op())
				}

				thumbRect := image.Rect(thumbX, midY-thumbH/2, thumbX+thumbW, midY-thumbH/2+thumbH)
				thumbCol := th.Pal.TextPrimary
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
				return layout.Dimensions{Size: image.Pt(fullW, trackH)}
			}),
		)
	})
	return layout.Dimensions{Size: image.Pt(w, h)}, changed
}

// FloatingHUDPlate renders a translucent industrial floating HUD container
// with a crisp 1px border over the 3D viewport.
func FloatingHUDPlate(gtx layout.Context, th *theme.Theme, body layout.Widget) layout.Dimensions {
	bg := withAlpha(th.Pal.BgHeader, 0xE6)
	border := th.Pal.BorderStrong
	if !th.Dark {
		bg = withAlpha(th.Pal.BgPanel, 0xEE)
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
