package components

import (
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"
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
		rect := image.Rect(0, 0, w, h)
		if hovered {
			inX := min(gtx.Dp(unit.Dp(4)), max(0, w/8))
			pillRect := image.Rect(inX, 1, max(inX, w-inX), max(1, h-1))
			pillR := themeRadiusPx(gtx, th.RadiusRow, unit.Dp(8), pillRect.Dx(), pillRect.Dy())
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.UniformRRect(pillRect, pillR).Op(gtx.Ops))
		}
		if clk != nil {
			addPointerCursor(gtx, rect)
		}

		rgtx := gtx
		rgtx.Constraints = layout.Exact(rect.Max)
		triW := gtx.Dp(unit.Dp(16))
		triSz := gtx.Dp(unit.Dp(8))
		HRow(rgtx, h, unit.Dp(10),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				drawDisclosureTriangle(gtx.Ops, float32(triW)*0.4, float32(triSz)*0.5, float32(triSz), expanded, th.Pal.TextMuted)
				return layout.Dimensions{Size: image.Pt(triW, triSz)}
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, title)
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Weight = font.SemiBold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextSecondary
				if hovered {
					lbl.Color = th.Pal.TextPrimary
				}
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

// propRowFrame draws a borderless 2-column (48% | 52%) PropertyGrid row
// with generous breathing room and zero 1px horizontal wireframe dividers.
func propRowFrame(gtx layout.Context, th *theme.Theme, h int, label string, even bool, valueWidget func(gtx layout.Context) layout.Dimensions) layout.Dimensions {
	_ = even
	w := gtx.Constraints.Max.X
	labelW := int(float32(w) * 0.48)
	valW := max(0, w-labelW)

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
		off := op.Offset(image.Pt(labelW, 0)).Push(gtx.Ops)
		rightClip := clip.Rect{Max: image.Pt(valW, h)}.Push(gtx.Ops)
		vgtx := gtx
		vgtx.Constraints = layout.Exact(image.Pt(valW, h))
		valueWidget(vgtx)
		rightClip.Pop()
		off.Pop()
	}

	return layout.Dimensions{Size: image.Pt(w, h)}
}

// PropRowText renders a 32dp borderless 2-column read-only telemetry row with
// muted label and tabular monospace value.
func PropRowText(gtx layout.Context, th *theme.Theme, label, value string, even bool) layout.Dimensions {
	h := gtx.Dp(unit.Dp(32))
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
	sz := gtx.Dp(unit.Dp(22))
	draw := func(gtx layout.Context) layout.Dimensions {
		hovered, pressed := trackHover(gtx, clk)
		bg := th.Pal.BgControl
		if bg.A == 0 {
			bg = th.Pal.BgElevated
		}
		switch {
		case pressed:
			if th.Pal.BgActive.A > 0 {
				bg = th.Pal.BgActive
			} else {
				bg = th.Pal.BgSelection
			}
		case hovered:
			bg = th.Pal.BgHover
		}
		rect := image.Rect(0, 0, sz, sz)
		r := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), sz, sz)
		rr := clip.UniformRRect(rect, r)
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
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

// PropRowStepper renders a 32dp borderless 2-column editable Property | Value [-] [+] row
// with a rounded tonal value pill and borderless stepper buttons.
func PropRowStepper(gtx layout.Context, th *theme.Theme, label, value string, even bool, minusClk, plusClk *widget.Clickable, onMinus, onPlus func()) layout.Dimensions {
	h := gtx.Dp(unit.Dp(32))
	fieldH := gtx.Dp(unit.Dp(24))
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
						fieldR := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), fw, fieldH)
						rr := clip.UniformRRect(rect, fieldR)
						bg := th.Pal.BgControl
						if bg.A == 0 {
							bg = th.Pal.BgElevated
						}
						paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
						fgtx := gtx
						fgtx.Constraints = layout.Exact(rect.Max)
						cl := rr.Push(gtx.Ops)
						layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(fgtx, func(gtx layout.Context) layout.Dimensions {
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

// PropRowToggle renders a 32dp borderless 2-column Property | On / Off toggle row.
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
			hovered, pressed := trackHover(gtx, clk)
			cellRect := image.Rect(0, 0, gtx.Constraints.Max.X, h)
			cellR := themeRadiusPx(gtx, th.RadiusRow, unit.Dp(8), cellRect.Dx(), cellRect.Dy())
			cellRR := clip.UniformRRect(cellRect, cellR)
			if pressed {
				bg := th.Pal.BgActive
				if bg.A == 0 {
					bg = th.Pal.BgSelection
				}
				paint.FillShape(gtx.Ops, bg, cellRR.Op(gtx.Ops))
			} else if hovered {
				paint.FillShape(gtx.Ops, th.Pal.BgHover, cellRR.Op(gtx.Ops))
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
							boxR := clampRadiusPx(gtx.Dp(unit.Dp(5)), boxSz, boxSz)
							boxRR := clip.UniformRRect(rect, boxR)
							if value {
								paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, boxRR.Op(gtx.Ops))
								drawVectorCheck(gtx.Ops, 0, 0, float32(boxSz), th.Mat.ContrastFg)
							} else {
								boxBg := th.Pal.BgControl
								if boxBg.A == 0 {
									boxBg = th.Pal.BgElevated
								}
								if hovered {
									boxBg = th.Pal.BgHover
								}
								paint.FillShape(gtx.Ops, boxBg, boxRR.Op(gtx.Ops))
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
// (26dp sticky header, 24dp virtualized rows, vertical column hairlines).
// Backed by a virtualized widget.List so large tables render in O(visible rows).
// Callers needing persistent scroll state should call DenseGridTableVirtual directly.
func DenseGridTable(gtx layout.Context, th *theme.Theme, headers []string, weights []float32, rows [][]TableCell) layout.Dimensions {
	return DenseGridTableVirtual(gtx, th, nil, headers, weights, rows)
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
	cl.Pop()
	return layout.Dimensions{Size: image.Pt(w, h)}
}

// FloatingHUDPlate renders a floating iOS-26 Liquid Glass HUD container
// over the 3D viewport.
func FloatingHUDPlate(gtx layout.Context, th *theme.Theme, body layout.Widget) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	return GlassSurface(gtx, th, GlassOpts{
		Radius:   th.RadiusCADPanel,
		Elevated: true,
		UseStyle: true,
		Style:    GlassStyleFrosted,
		NoBorder: true,
		Padding:  layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(4), Bottom: unit.Dp(4)},
	}, body)
}
