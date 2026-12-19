package systems

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func sectionCard(gtx layout.Context, th *theme.Theme, title, subtitle string, body layout.Widget) layout.Dimensions {
	r := gtx.Dp(unit.Dp(2))
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			rr := clip.UniformRRect(rect, r)
			paint.FillShape(gtx.Ops, th.Pal.BgCanvas, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, title)
								lbl.TextSize = unit.Sp(12)
								lbl.Font.Weight = font.Bold
								lbl.Color = th.Pal.TextPrimary
								return lbl.Layout(gtx)
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, subtitle)
								lbl.TextSize = unit.Sp(12)
								lbl.Color = th.Pal.TextMuted
								lbl.MaxLines = 1
								return layout.E.Layout(gtx, lbl.Layout)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Divider(gtx, th)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(body),
				)
			})
		}),
	)
}

func statusBadge(gtx layout.Context, th *theme.Theme, text string, accent color.NRGBA) layout.Dimensions {
	r := gtx.Dp(unit.Dp(1))
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			rr := clip.UniformRRect(rect, r)
			paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, accent, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
			bar := image.Rect(0, 0, gtx.Dp(unit.Dp(2)), rect.Dy())
			paint.FillShape(gtx.Ops, accent, clip.Rect(bar).Op())
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, text)
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Weight = font.SemiBold
				lbl.Color = th.Pal.TextPrimary
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		}),
	)
}

func annunciatorTile(gtx layout.Context, th *theme.Theme, label string, lit bool, accent color.NRGBA) layout.Dimensions {
	r := gtx.Dp(unit.Dp(1))
	bg := th.Pal.BgElevated
	border := th.Pal.BorderSubtle
	fg := th.Pal.TextMuted
	if lit {
		border = accent
		fg = th.Pal.TextPrimary
		if th.Dark {
			bg = color.NRGBA{R: accent.R / 4, G: accent.G / 4, B: accent.B / 4, A: 255}
		} else {
			bg = color.NRGBA{
				R: uint8(min(255, int(accent.R)/6+215)),
				G: uint8(min(255, int(accent.G)/6+215)),
				B: uint8(min(255, int(accent.B)/6+215)),
				A: 255,
			}
		}
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			rr := clip.UniformRRect(rect, r)
			paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
			if lit {
				bar := image.Rect(0, 0, gtx.Dp(unit.Dp(3)), rect.Dy())
				paint.FillShape(gtx.Ops, accent, clip.Rect(bar).Op())
			}
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Weight = font.Bold
				lbl.Color = fg
				lbl.MaxLines = 1
				return layout.Center.Layout(gtx, lbl.Layout)
			})
		}),
	)
}

func switchButton(gtx layout.Context, th *theme.Theme, click *widget.Clickable, label string, on, guarded, guardOpen bool, onClick func()) layout.Dimensions {
	if click.Clicked(gtx) && onClick != nil {
		onClick()
	}
	r := gtx.Dp(unit.Dp(1))
	bg := th.Pal.BgElevated
	border := th.Pal.BorderSubtle
	stateStr := "OFF"
	stateCol := th.Pal.TextMuted
	if guarded && !guardOpen {
		stateStr = "GRD"
		border = th.Pal.StatusCaution
		stateCol = th.Pal.StatusCaution
	} else if on {
		bg = th.Pal.BgSelection
		border = th.Pal.BorderStrong
		stateStr = "ON"
		stateCol = th.Pal.TextPrimary
	}
	return click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				rect := image.Rectangle{Max: gtx.Constraints.Min}
				rr := clip.UniformRRect(rect, r)
				paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
				paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
				if on {
					bar := image.Rect(0, 0, gtx.Dp(unit.Dp(2)), rect.Dy())
					paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect(bar).Op())
				}
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, label)
							lbl.TextSize = unit.Sp(12)
							lbl.Font.Weight = font.Medium
							lbl.Color = th.Pal.TextPrimary
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							st := material.Body2(th.Mat, stateStr)
							st.TextSize = unit.Sp(12)
							st.Font.Weight = font.Bold
							st.Color = stateCol
							st.MaxLines = 1
							return st.Layout(gtx)
						}),
					)
				})
			}),
		)
	})
}

func breakerButton(gtx layout.Context, th *theme.Theme, click *widget.Clickable, id string, popped bool, amps float64, onClick func()) layout.Dimensions {
	if click.Clicked(gtx) && onClick != nil {
		onClick()
	}
	r := gtx.Dp(unit.Dp(1))
	bg := th.Pal.BgElevated
	border := th.Pal.BorderSubtle
	stateStr := "IN"
	subCol := th.Pal.TextMuted
	barCol := th.Pal.BorderStrong
	if popped {
		border = th.Pal.StatusCritical
		stateStr = "POP"
		subCol = th.Pal.StatusCritical
		barCol = th.Pal.StatusCritical
		if th.Dark {
			bg = color.NRGBA{R: 64, G: 24, B: 24, A: 255}
		} else {
			bg = color.NRGBA{R: 250, G: 228, B: 228, A: 255}
		}
	}
	short := strings.ReplaceAll(id, "_", " ")
	return click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				rect := image.Rectangle{Max: gtx.Constraints.Min}
				rr := clip.UniformRRect(rect, r)
				paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
				paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
				if popped {
					bar := image.Rect(0, 0, gtx.Dp(unit.Dp(2)), rect.Dy())
					paint.FillShape(gtx.Ops, barCol, clip.Rect(bar).Op())
				}
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, short)
							lbl.TextSize = unit.Sp(12)
							lbl.Font.Weight = font.Medium
							lbl.Color = th.Pal.TextPrimary
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							sub := material.Body2(th.Mat, fmt.Sprintf("%s  %.0fA", stateStr, amps))
							sub.TextSize = unit.Sp(12)
							sub.Font.Weight = font.Bold
							sub.Color = subCol
							sub.MaxLines = 1
							return sub.Layout(gtx)
						}),
					)
				})
			}),
		)
	})
}

func faultButton(gtx layout.Context, th *theme.Theme, click *widget.Clickable, label string, active bool, onClick func()) layout.Dimensions {
	if click.Clicked(gtx) && onClick != nil {
		onClick()
	}
	r := gtx.Dp(unit.Dp(1))
	bg := th.Pal.BgElevated
	border := th.Pal.BorderStrong
	fg := th.Pal.TextPrimary
	if active {
		border = th.Pal.StatusCritical
		if th.Dark {
			bg = color.NRGBA{R: 84, G: 28, B: 28, A: 255}
		} else {
			bg = color.NRGBA{R: 250, G: 224, B: 224, A: 255}
		}
	}
	return click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				rect := image.Rectangle{Max: gtx.Constraints.Min}
				rr := clip.UniformRRect(rect, r)
				paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
				paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, label)
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = fg
					lbl.MaxLines = 1
					return layout.Center.Layout(gtx, lbl.Layout)
				})
			}),
		)
	})
}

func metricCell(gtx layout.Context, th *theme.Theme, label, value string, nominal bool) layout.Dimensions {
	r := gtx.Dp(unit.Dp(1))
	valCol := th.Pal.TextPrimary
	if !nominal {
		valCol = th.Pal.StatusCaution
	}
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			rr := clip.UniformRRect(rect, r)
			paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, label)
						l.TextSize = unit.Sp(12)
						l.Color = th.Pal.TextMuted
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						v := material.Body2(th.Mat, value)
						v.TextSize = unit.Sp(13)
						v.Font.Weight = font.Bold
						v.Color = valCol
						v.MaxLines = 1
						return v.Layout(gtx)
					}),
				)
			})
		}),
	)
}

func propulsionTile(gtx layout.Context, th *theme.Theme, u PropulsionUnit, accent color.NRGBA) layout.Dimensions {
	r := gtx.Dp(unit.Dp(1))
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			rr := clip.UniformRRect(rect, r)
			paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
			bar := image.Rect(0, 0, gtx.Dp(unit.Dp(3)), rect.Dy())
			paint.FillShape(gtx.Ops, accent, clip.Rect(bar).Op())
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, u.Name)
								lbl.TextSize = unit.Sp(12)
								lbl.Font.Weight = font.Bold
								lbl.Color = th.Pal.TextPrimary
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								st := material.Body2(th.Mat, u.Status)
								st.TextSize = unit.Sp(12)
								st.Font.Weight = font.Bold
								st.Color = accent
								st.MaxLines = 1
								return st.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						val := material.Body2(th.Mat, fmt.Sprintf("%.0f RPM  •  %.0f °C  •  %.1f kN", u.RPM, u.TempC, u.OutputKN))
						val.TextSize = unit.Sp(12)
						val.Color = th.Pal.TextMuted
						val.MaxLines = 1
						return val.Layout(gtx)
					}),
				)
			})
		}),
	)
}
