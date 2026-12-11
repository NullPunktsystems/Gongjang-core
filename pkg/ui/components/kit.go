// Package components provides Aperture's industrial aerospace CAD/CAE UI component kit:
// flat 1-2dp beveled containers, KPI readout grids, machined segmented controls,
// rectangular engineering sliders, aligned data tables, and hairline status badges.
package components

import (
	"image"
	"image/color"
	"math"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/cinderflaer/gongjang-core/pkg/ui/theme"
)

// Tone identifies semantic badge / KPI pill colors.
type Tone uint8

const (
	ToneNeutral Tone = iota
	ToneAccent
	ToneNominal
	ToneCaution
	ToneCritical
	TonePurple
)

// ToneColors returns (background, foreground) colors for a semantic tone.
func ToneColors(th *theme.Theme, tone Tone) (color.NRGBA, color.NRGBA) {
	switch tone {
	case ToneAccent:
		return withAlpha(th.Pal.AccentPrimary, 48), th.Pal.AccentPrimary
	case ToneNominal:
		return withAlpha(th.Pal.StatusNominal, 44), th.Pal.StatusNominal
	case ToneCaution:
		return withAlpha(th.Pal.StatusCaution, 48), th.Pal.StatusCaution
	case ToneCritical:
		return withAlpha(th.Pal.StatusCritical, 48), th.Pal.StatusCritical
	case TonePurple:
		return withAlpha(th.Pal.AIGhostAccent, 48), th.Pal.AIGhostAccent
	default:
		return th.Pal.BgElevated, th.Pal.TextSecondary
	}
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = a
	return c
}

// IndustrialToneStyle returns (surface, border, accentBar, foreground) colors for a
// semantic industrial CAD badge or banner with WCAG AA+ contrast in Dark and Light themes.
func IndustrialToneStyle(th *theme.Theme, tone Tone) (bg, border, accent, fg color.NRGBA) {
	if th.Dark {
		bg = color.NRGBA{R: 0x22, G: 0x27, B: 0x2F, A: 0xFF}
		switch tone {
		case ToneAccent:
			return bg, color.NRGBA{R: 0x31, G: 0x5C, B: 0x96, A: 0xFF}, th.Pal.AccentPrimary, color.NRGBA{R: 0x9C, G: 0xC8, B: 0xFF, A: 0xFF}
		case ToneNominal:
			return bg, color.NRGBA{R: 0x3A, G: 0x6E, B: 0x4E, A: 0xFF}, th.Pal.StatusNominal, color.NRGBA{R: 0x9F, G: 0xE3, B: 0xB8, A: 0xFF}
		case ToneCaution:
			return bg, color.NRGBA{R: 0x7D, G: 0x63, B: 0x2A, A: 0xFF}, th.Pal.StatusCaution, color.NRGBA{R: 0xF2, G: 0xD2, B: 0x8B, A: 0xFF}
		case ToneCritical:
			return bg, color.NRGBA{R: 0x8A, G: 0x3D, B: 0x3D, A: 0xFF}, th.Pal.StatusCritical, color.NRGBA{R: 0xF5, G: 0xA6, B: 0xA6, A: 0xFF}
		case TonePurple:
			return bg, color.NRGBA{R: 0x63, G: 0x4F, B: 0x8C, A: 0xFF}, th.Pal.AIGhostAccent, color.NRGBA{R: 0xCE, G: 0xBF, B: 0xF2, A: 0xFF}
		default:
			return th.Pal.BgElevated, th.Pal.BorderSubtle, color.NRGBA{}, th.Pal.TextSecondary
		}
	}
	bg = color.NRGBA{R: 0xEC, G: 0xEF, B: 0xF3, A: 0xFF}
	switch tone {
	case ToneAccent:
		return bg, color.NRGBA{R: 0x2B, G: 0x6C, B: 0xB0, A: 0xFF}, th.Pal.AccentPrimary, color.NRGBA{R: 0x1A, G: 0x44, B: 0x80, A: 0xFF}
	case ToneNominal:
		return bg, color.NRGBA{R: 0x2F, G: 0x85, B: 0x50, A: 0xFF}, th.Pal.StatusNominal, color.NRGBA{R: 0x14, G: 0x53, B: 0x2D, A: 0xFF}
	case ToneCaution:
		return bg, color.NRGBA{R: 0xB4, G: 0x69, B: 0x0E, A: 0xFF}, th.Pal.StatusCaution, color.NRGBA{R: 0x78, G: 0x35, B: 0x0F, A: 0xFF}
	case ToneCritical:
		return bg, color.NRGBA{R: 0xC5, G: 0x30, B: 0x30, A: 0xFF}, th.Pal.StatusCritical, color.NRGBA{R: 0x8B, G: 0x1A, B: 0x1A, A: 0xFF}
	case TonePurple:
		return bg, color.NRGBA{R: 0x6B, G: 0x46, B: 0xC1, A: 0xFF}, th.Pal.AIGhostAccent, color.NRGBA{R: 0x55, G: 0x21, B: 0x96, A: 0xFF}
	default:
		return th.Pal.BgHeader, th.Pal.BorderSubtle, color.NRGBA{}, th.Pal.TextSecondary
	}
}

// Card renders a flat industrial CAD container with a 2dp bevel, 1px hairline
// border, and an optional crisp bold section title.
func Card(gtx layout.Context, th *theme.Theme, title string, body layout.Widget) layout.Dimensions {
	bg := color.NRGBA{R: 0x24, G: 0x29, B: 0x30, A: 0xFF}
	border := th.Pal.BorderSubtle
	if !th.Dark {
		bg = th.Pal.BgElevated
	}
	r := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if title == "" {
			return body(gtx)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, title)
				lbl.TextSize = unit.Sp(13)
				lbl.Font.Weight = font.SemiBold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, lbl.Layout)
			}),
			layout.Rigid(body),
		)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Min.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

// Badge renders a crisp industrial CAD status tag (2dp bevel, muted slate surface,
// 1px semantic hairline border, and 2px left accent bar for non-neutral tones).
func Badge(gtx layout.Context, th *theme.Theme, text string, tone Tone) layout.Dimensions {
	bg, border, accent, fg := IndustrialToneStyle(th, tone)
	r := gtx.Dp(unit.Dp(2))
	leftPad := unit.Dp(6)
	if accent.A > 0 {
		leftPad = unit.Dp(8)
	}

	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: leftPad, Right: unit.Dp(6), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, text)
		lbl.TextSize = unit.Sp(12)
		lbl.Font.Weight = font.SemiBold
		lbl.MaxLines = 1
		lbl.Color = fg
		return lbl.Layout(gtx)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, dims.Size.X, dims.Size.Y)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	if accent.A > 0 && rect.Dy() > 2 {
		barW := max(2, gtx.Dp(unit.Dp(2)))
		paint.FillShape(gtx.Ops, accent, clip.Rect{Min: image.Pt(1, 1), Max: image.Pt(1+barW, rect.Max.Y-1)}.Op())
	}
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return dims
}

// KPI describes a single high-contrast metric tile.
type KPI struct {
	Label string
	Value string
	Badge string
	Tone  Tone
}

// KPIGrid renders a responsive multi-column grid of crisp KPI metric tiles.
func KPIGrid(gtx layout.Context, th *theme.Theme, cols int, metrics []KPI) layout.Dimensions {
	if cols < 1 {
		cols = 2
	}
	if len(metrics) == 0 {
		return layout.Dimensions{}
	}
	gap := unit.Dp(6)
	var rows []layout.FlexChild
	for i := 0; i < len(metrics); i += cols {
		start := i
		end := min(i+cols, len(metrics))
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var rowItems []layout.FlexChild
			for j := start; j < end; j++ {
				m := metrics[j]
				isLast := j == end-1
				rowItems = append(rowItems, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					rightPad := gap
					if isLast {
						rightPad = 0
					}
					return layout.Inset{Right: rightPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return kpiTile(gtx, th, m)
					})
				}))
			}
			// Pad incomplete final row so tiles keep uniform width
			for pad := end - start; pad < cols; pad++ {
				rowItems = append(rowItems, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{}
				}))
			}
			bottomPad := gap
			if end >= len(metrics) {
				bottomPad = 0
			}
			return layout.Inset{Bottom: bottomPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, rowItems...)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func kpiTile(gtx layout.Context, th *theme.Theme, m KPI) layout.Dimensions {
	bg := color.NRGBA{R: 0x1D, G: 0x21, B: 0x27, A: 0xFF}
	border := th.Pal.BorderSubtle
	if !th.Dark {
		bg = th.Pal.BgPanel
	}
	r := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(7), Bottom: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, m.Label)
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if m.Badge == "" {
							return layout.Dimensions{}
						}
						return Badge(gtx, th, m.Badge, m.Tone)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				val := material.Body1(th.Mat, m.Value)
				val.TextSize = unit.Sp(14)
				val.Font.Weight = font.Bold
				val.MaxLines = 1
				val.Color = th.Pal.TextPrimary
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, val.Layout)
			}),
		)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Max.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

// SegmentedControl renders a crisp machined CAD segmented bar (2dp bevel,
// 1px hairline border, flat active segment with 2px bottom accent bar).
func SegmentedControl(gtx layout.Context, th *theme.Theme, labels []string, activeIdx int, clicks []widget.Clickable, onSelect func(int)) layout.Dimensions {
	trackBg := th.Pal.BgHeader
	thumbBg := th.Pal.BgSelection
	border := th.Pal.BorderSubtle
	if !th.Dark {
		thumbBg = th.Pal.BgElevated
	}
	r := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(unit.Dp(1)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(labels))
		for i, text := range labels {
			idx := i
			lblText := text
			if idx >= len(clicks) {
				break
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				for clicks[idx].Clicked(gtx) {
					if onSelect != nil {
						onSelect(idx)
					}
				}
				return clicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					isActive := idx == activeIdx
					hovered := clicks[idx].Hovered()
					innerMacro := op.Record(gtx.Ops)
					innerDims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, lblText)
						lbl.TextSize = unit.Sp(12.5)
						lbl.MaxLines = 1
						if isActive {
							lbl.Font.Weight = font.SemiBold
							lbl.Color = th.Pal.TextPrimary
						} else {
							lbl.Color = th.Pal.TextSecondary
						}
						return lbl.Layout(gtx)
					})
					innerCall := innerMacro.Stop()
					thumbRect := image.Rect(0, 0, innerDims.Size.X, innerDims.Size.Y)
					if isActive {
						paint.FillShape(gtx.Ops, thumbBg, clip.UniformRRect(thumbRect, gtx.Dp(unit.Dp(1))).Op(gtx.Ops))
						paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(0, max(0, thumbRect.Max.Y-2)), Max: thumbRect.Max}.Op())
					} else if hovered {
						paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(thumbRect).Op())
					}
					if idx > 0 {
						paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(1, innerDims.Size.Y)}.Op())
					}
					innerCall.Add(gtx.Ops)
					return innerDims
				})
			}))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, dims.Size.X, dims.Size.Y)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, trackBg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return dims
}

// SegmentedControlFull renders a full-width machined CAD segmented strip with
// equal-width Flexed(1) segments aligned edge-to-edge.
func SegmentedControlFull(gtx layout.Context, th *theme.Theme, labels []string, activeIdx int, clicks []widget.Clickable, onSelect func(int)) layout.Dimensions {
	trackBg := th.Pal.BgHeader
	thumbBg := th.Pal.BgSelection
	border := th.Pal.BorderSubtle
	if !th.Dark {
		thumbBg = th.Pal.BgElevated
	}
	r := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(unit.Dp(1)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		children := make([]layout.FlexChild, 0, len(labels))
		for i, text := range labels {
			idx := i
			lblText := text
			if idx >= len(clicks) {
				break
			}
			children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				for clicks[idx].Clicked(gtx) {
					if onSelect != nil {
						onSelect(idx)
					}
				}
				return clicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					isActive := idx == activeIdx
					hovered := clicks[idx].Hovered()
					innerMacro := op.Record(gtx.Ops)
					innerDims := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, lblText)
							lbl.TextSize = unit.Sp(12.5)
							lbl.MaxLines = 1
							if isActive {
								lbl.Font.Weight = font.SemiBold
								lbl.Color = th.Pal.TextPrimary
							} else {
								lbl.Color = th.Pal.TextSecondary
							}
							return lbl.Layout(gtx)
						})
					})
					innerCall := innerMacro.Stop()
					segW := max(innerDims.Size.X, gtx.Constraints.Max.X)
					thumbRect := image.Rect(0, 0, segW, innerDims.Size.Y)
					if isActive {
						paint.FillShape(gtx.Ops, thumbBg, clip.UniformRRect(thumbRect, gtx.Dp(unit.Dp(1))).Op(gtx.Ops))
						paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(0, max(0, thumbRect.Max.Y-2)), Max: thumbRect.Max}.Op())
					} else if hovered {
						paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(thumbRect).Op())
					}
					if idx > 0 {
						paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(1, innerDims.Size.Y)}.Op())
					}
					innerCall.Add(gtx.Ops)
					return layout.Dimensions{Size: image.Pt(segW, innerDims.Size.Y)}
				})
			}))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Max.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, trackBg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

// SliderRow renders a machined CAD engineering slider with a thin rectangular track,
// sharp rectangular thumb (zero Material circle thumb), label on left, and readout on right.
// Returns true when value changed.
func SliderRow(gtx layout.Context, th *theme.Theme, label, valueText string, fl *widget.Float, minVal, maxVal float32) (layout.Dimensions, bool) {
	changed := fl.Update(gtx)
	dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, label)
						lbl.TextSize = unit.Sp(12.5)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						val := material.Body2(th.Mat, valueText)
						val.TextSize = unit.Sp(12.5)
						val.Font.Weight = font.SemiBold
						val.MaxLines = 1
						val.Color = th.Pal.TextPrimary
						return val.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				trackW := gtx.Constraints.Max.X
				trackH := gtx.Dp(unit.Dp(24))
				if trackW < 8 {
					return layout.Dimensions{Size: image.Pt(trackW, trackH)}
				}
				barH := max(3, gtx.Dp(unit.Dp(4)))
				thumbW := max(7, gtx.Dp(unit.Dp(8)))
				thumbH := max(13, gtx.Dp(unit.Dp(14)))
				midY := trackH / 2

				val := fl.Value
				if val < 0 {
					val = 0
				} else if val > 1 {
					val = 1
				}

				trackCol := color.NRGBA{R: 0x32, G: 0x38, B: 0x42, A: 0xFF}
				if !th.Dark {
					trackCol = th.Pal.BorderSubtle
				}
				trackRect := image.Rect(0, midY-barH/2, trackW, midY-barH/2+barH)
				paint.FillShape(gtx.Ops, trackCol, clip.Rect(trackRect).Op())

				usableW := max(0, trackW-thumbW)
				thumbX := int(val * float32(usableW))
				fillEnd := min(trackW, thumbX+thumbW/2)
				if fillEnd > 0 {
					fillCol := th.Pal.AccentPrimary
					if th.Dark {
						fillCol = color.NRGBA{R: 0xE2, G: 0xA8, B: 0x2B, A: 0xFF}
					}
					paint.FillShape(gtx.Ops, fillCol, clip.Rect(image.Rect(0, trackRect.Min.Y, fillEnd, trackRect.Max.Y)).Op())
				}

				thumbRect := image.Rect(thumbX, midY-thumbH/2, thumbX+thumbW, midY-thumbH/2+thumbH)
				thumbCol := color.NRGBA{R: 0xE8, G: 0xEE, B: 0xF5, A: 0xFF}
				if !th.Dark {
					thumbCol = th.Pal.TextPrimary
				}
				if fl.Dragging() {
					thumbCol = th.Pal.AccentPrimary
				}
				paint.FillShape(gtx.Ops, thumbCol, clip.Rect(thumbRect).Op())
				paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(thumbRect).Path(), Width: 1}.Op())

				fgtx := gtx
				fgtx.Constraints = layout.Exact(image.Pt(trackW, trackH))
				fl.Layout(fgtx, layout.Horizontal, unit.Dp(4))
				return layout.Dimensions{Size: image.Pt(trackW, trackH)}
			}),
		)
	})
	_ = minVal
	_ = maxVal
	return dims, changed
}

// SetSliderNorm sets widget.Float to normalized [0..1] from value in [minVal..maxVal]
// only when the user is not actively dragging it.
func SetSliderNorm(fl *widget.Float, val, minVal, maxVal float64) {
	if fl == nil || fl.Dragging() {
		return
	}
	if maxVal <= minVal || math.IsNaN(val) || math.IsInf(val, 0) {
		fl.Value = 0
		return
	}
	t := (val - minVal) / (maxVal - minVal)
	if math.IsNaN(t) || t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	fl.Value = float32(t)
}

// SliderValue maps widget.Float.Value [0..1] back to [minVal..maxVal].
func SliderValue(fl *widget.Float, minVal, maxVal float64) float64 {
	return minVal + float64(fl.Value)*(maxVal-minVal)
}

// TableCell represents one cell in a DataTable. If BadgeTone is non-zero or IsBadge
// is true, it renders as a colored semantic pill.
type TableCell struct {
	Text    string
	IsBadge bool
	Tone    Tone
}

// DataTable renders an aligned multi-column table with subtle alternating row tints.
func DataTable(gtx layout.Context, th *theme.Theme, headers []string, weights []float32, rows [][]TableCell) layout.Dimensions {
	if len(headers) == 0 {
		return layout.Dimensions{}
	}
	if len(weights) != len(headers) {
		weights = make([]float32, len(headers))
		for i := range weights {
			weights[i] = 1
		}
	}
	headerBg := color.NRGBA{R: 0x21, G: 0x25, B: 0x2C, A: 0xFF}
	altBg := color.NRGBA{R: 0x27, G: 0x2C, B: 0x34, A: 0xFF}
	if !th.Dark {
		headerBg = th.Pal.BgHeader
		altBg = th.Pal.BgPanel
	}

	var flexRows []layout.FlexChild
	// Header row
	flexRows = append(flexRows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			cols := make([]layout.FlexChild, len(headers))
			for i, h := range headers {
				txt := h
				cols[i] = layout.Flexed(weights[i], func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, txt)
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextSecondary
					return lbl.Layout(gtx)
				})
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, cols...)
		})
		call := macro.Stop()
		paint.FillShape(gtx.Ops, headerBg, clip.Rect{Max: image.Pt(max(dims.Size.X, gtx.Constraints.Max.X), dims.Size.Y)}.Op())
		call.Add(gtx.Ops)
		return dims
	}))

	// Data rows
	for rIdx, row := range rows {
		r := row
		even := rIdx%2 == 1
		flexRows = append(flexRows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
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
						lbl := material.Body2(th.Mat, cell.Text)
						lbl.TextSize = unit.Sp(12.5)
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
					})
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, cols...)
			})
			call := macro.Stop()
			if even {
				paint.FillShape(gtx.Ops, altBg, clip.Rect{Max: image.Pt(max(dims.Size.X, gtx.Constraints.Max.X), dims.Size.Y)}.Op())
			}
			call.Add(gtx.Ops)
			return dims
		}))
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, flexRows...)
}

// ActionButton renders a crisp single-line machined CAD button (2dp bevel, 1px hairline border).
func ActionButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, primary bool, bgOverride color.NRGBA, onClick func()) layout.Dimensions {
	for clk.Clicked(gtx) {
		if onClick != nil {
			onClick()
		}
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := th.Pal.BgElevated
		fg := th.Pal.TextPrimary
		border := th.Pal.BorderStrong
		if bgOverride.A > 0 {
			bg = bgOverride
			fg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			border = bgOverride
		} else if primary {
			bg = th.Pal.AccentPrimary
			fg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			border = th.Pal.AccentPrimary
		} else if clk.Hovered() {
			bg = th.Pal.BgHover
		}
		macro := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, label)
				lbl.TextSize = unit.Sp(12.5)
				lbl.Font.Weight = font.SemiBold
				lbl.MaxLines = 1
				lbl.Color = fg
				return lbl.Layout(gtx)
			})
		})
		call := macro.Stop()
		w := max(dims.Size.X, gtx.Constraints.Min.X)
		r := image.Rect(0, 0, w, dims.Size.Y)
		rr := clip.UniformRRect(r, gtx.Dp(unit.Dp(2)))
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: r.Max}
	})
}

// Divider renders a subtle 1px horizontal separator line with vertical breathing room.
func Divider(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := image.Pt(gtx.Constraints.Max.X, 1)
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
		return layout.Dimensions{Size: sz}
	})
}
