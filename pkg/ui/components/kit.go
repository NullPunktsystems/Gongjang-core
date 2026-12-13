// Package components provides Aperture's industrial aerospace CAD/CAE UI component kit:
// flat 1-2dp beveled containers, KPI readout grids, machined segmented controls,
// rectangular engineering sliders, aligned data tables, and hairline status badges.
package components

import (
	"image"
	"image/color"
	"math"
	"sync"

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
	case ToneCaution:
		return withAlpha(th.Pal.StatusCaution, 48), th.Pal.StatusCaution
	case ToneCritical:
		return withAlpha(th.Pal.StatusCritical, 48), th.Pal.StatusCritical
	case ToneNominal, TonePurple:
		return th.Pal.BgElevated, th.Pal.TextPrimary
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
		bg = th.Pal.BgElevated
		switch tone {
		case ToneAccent:
			return bg, th.Pal.AccentPrimary, th.Pal.AccentPrimary, th.Pal.TextPrimary
		case ToneCaution:
			return bg, color.NRGBA{R: 0x7D, G: 0x63, B: 0x2A, A: 0xFF}, th.Pal.StatusCaution, color.NRGBA{R: 0xF2, G: 0xD2, B: 0x8B, A: 0xFF}
		case ToneCritical:
			return bg, color.NRGBA{R: 0x8A, G: 0x3D, B: 0x3D, A: 0xFF}, th.Pal.StatusCritical, color.NRGBA{R: 0xF5, G: 0xA6, B: 0xA6, A: 0xFF}
		case ToneNominal, TonePurple:
			return bg, th.Pal.BorderSubtle, color.NRGBA{}, th.Pal.TextPrimary
		default:
			return bg, th.Pal.BorderSubtle, color.NRGBA{}, th.Pal.TextSecondary
		}
	}
	bg = th.Pal.BgElevated
	switch tone {
	case ToneAccent:
		return th.Pal.BgPanel, th.Pal.AccentPrimary, th.Pal.AccentPrimary, th.Pal.TextPrimary
	case ToneCaution:
		return bg, color.NRGBA{R: 0xB4, G: 0x69, B: 0x0E, A: 0xFF}, th.Pal.StatusCaution, color.NRGBA{R: 0x78, G: 0x35, B: 0x0F, A: 0xFF}
	case ToneCritical:
		return bg, color.NRGBA{R: 0xC5, G: 0x30, B: 0x30, A: 0xFF}, th.Pal.StatusCritical, color.NRGBA{R: 0x8B, G: 0x1A, B: 0x1A, A: 0xFF}
	case ToneNominal, TonePurple:
		return bg, th.Pal.BorderSubtle, color.NRGBA{}, th.Pal.TextPrimary
	default:
		return th.Pal.BgHeader, th.Pal.BorderSubtle, color.NRGBA{}, th.Pal.TextSecondary
	}
}

// Card renders a flat industrial CAD container with a 2dp bevel, 1px hairline
// border, and an optional crisp bold section title.
func Card(gtx layout.Context, th *theme.Theme, title string, body layout.Widget) layout.Dimensions {
	bg := th.Pal.BgPanel
	border := th.Pal.BorderSubtle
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

// Badge renders a crisp flat 0dp-radius industrial CAD status tag with a clean
// 1px hairline border and high-contrast label (zero inner stripe artifacts).
func Badge(gtx layout.Context, th *theme.Theme, text string, tone Tone) layout.Dimensions {
	bg, border, _, fg := IndustrialToneStyle(th, tone)
	h := gtx.Dp(unit.Dp(18))

	macro := op.Record(gtx.Ops)
	bgtx := gtx
	bgtx.Constraints.Min = image.Point{}
	dims := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, text)
		lbl.TextSize = unit.Sp(12)
		lbl.Font.Weight = font.SemiBold
		lbl.MaxLines = 1
		lbl.Color = fg
		return CenteredLabel(gtx, h, layout.Center, lbl)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, dims.Size.X, dims.Size.Y)
	paint.FillShape(gtx.Ops, bg, clip.Rect(rect).Op())
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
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
	bg := th.Pal.BgPanel
	border := th.Pal.BorderSubtle
	r := 0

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
		n := min(len(labels), len(clicks))
		curX := 0
		maxH := 0
		for idx := 0; idx < n; idx++ {
			lblText := labels[idx]
			for clicks[idx].Clicked(gtx) {
				if onSelect != nil {
					onSelect(idx)
				}
			}
			off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
			segGtx := gtx
			segGtx.Constraints.Min = image.Point{}
			segGtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-curX)
			d := clicks[idx].Layout(segGtx, func(gtx layout.Context) layout.Dimensions {
				isActive := idx == activeIdx
				hovered := clicks[idx].Hovered()
				innerMacro := op.Record(gtx.Ops)
				segH := gtx.Dp(unit.Dp(24))
				innerDims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, lblText)
					lbl.TextSize = unit.Sp(12.5)
					lbl.MaxLines = 1
					if isActive {
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
					} else {
						lbl.Color = th.Pal.TextSecondary
					}
					return CenteredLabel(gtx, segH, layout.Center, lbl)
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
			off.Pop()
			curX += d.Size.X
			if d.Size.Y > maxH {
				maxH = d.Size.Y
			}
		}
		return layout.Dimensions{Size: image.Pt(curX, maxH)}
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
		n := min(len(labels), len(clicks))
		if n == 0 {
			return layout.Dimensions{}
		}
		totalW := gtx.Constraints.Max.X
		curX := 0
		maxH := 0
		for idx := 0; idx < n; idx++ {
			lblText := labels[idx]
			for clicks[idx].Clicked(gtx) {
				if onSelect != nil {
					onSelect(idx)
				}
			}
			segW := totalW / n
			if idx == n-1 {
				segW = max(0, totalW-curX)
			}
			off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
			segGtx := gtx
			segGtx.Constraints.Min = image.Pt(segW, 0)
			segGtx.Constraints.Max.X = segW
			d := clicks[idx].Layout(segGtx, func(gtx layout.Context) layout.Dimensions {
				isActive := idx == activeIdx
				hovered := clicks[idx].Hovered()
				innerMacro := op.Record(gtx.Ops)
				segH := gtx.Dp(unit.Dp(26))
				innerDims := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, lblText)
					lbl.TextSize = unit.Sp(12.5)
					lbl.MaxLines = 1
					if isActive {
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
					} else {
						lbl.Color = th.Pal.TextSecondary
					}
					return CenteredLabel(gtx, segH, layout.Center, lbl)
				})
				innerCall := innerMacro.Stop()
				h := innerDims.Size.Y
				thumbRect := image.Rect(0, 0, segW, h)
				cl := clip.Rect(thumbRect).Push(gtx.Ops)
				if isActive {
					paint.FillShape(gtx.Ops, thumbBg, clip.UniformRRect(thumbRect, gtx.Dp(unit.Dp(1))).Op(gtx.Ops))
					paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(0, max(0, thumbRect.Max.Y-2)), Max: thumbRect.Max}.Op())
				} else if hovered {
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(thumbRect).Op())
				}
				if idx > 0 {
					paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(1, h)}.Op())
				}
				innerCall.Add(gtx.Ops)
				cl.Pop()
				return layout.Dimensions{Size: image.Pt(segW, h)}
			})
			off.Pop()
			curX += segW
			if d.Size.Y > maxH {
				maxH = d.Size.Y
			}
		}
		return layout.Dimensions{Size: image.Pt(totalW, maxH)}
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

				trackCol := th.Pal.BorderSubtle
				trackRect := image.Rect(0, midY-barH/2, trackW, midY-barH/2+barH)
				paint.FillShape(gtx.Ops, trackCol, clip.Rect(trackRect).Op())

				usableW := max(0, trackW-thumbW)
				thumbX := int(val * float32(usableW))
				fillEnd := min(trackW, thumbX+thumbW/2)
				fillCol := th.Pal.BorderStrong
				if !th.Dark {
					fillCol = th.Pal.TextMuted
				}
				if fl.Dragging() {
					fillCol = th.Pal.AccentPrimary
				}
				if fillEnd > 0 {
					paint.FillShape(gtx.Ops, fillCol, clip.Rect(image.Rect(0, trackRect.Min.Y, fillEnd, trackRect.Max.Y)).Op())
				}

				thumbRect := image.Rect(thumbX, midY-thumbH/2, thumbX+thumbW, midY-thumbH/2+thumbH)
				thumbCol := th.Pal.TextPrimary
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

// SliderEvent reports the mapped value and drag lifecycle of an interactive slider.
// Callers should apply live preview updates when Changed && Dragging, and commit
// a single Undo transaction when DragEnd is true.
type SliderEvent struct {
	Value     float64
	Changed   bool
	DragStart bool
	Dragging  bool
	DragEnd   bool
}

type sliderDragTrack struct {
	lo, hi float64
	dirty  bool
}

var (
	sliderDragMu sync.Mutex
	sliderDrags  = map[*widget.Float]*sliderDragTrack{}
)

// FreezeSliderBounds returns the latched [minVal, maxVal] range for fl while it
// is actively being dragged, preventing dynamic upper bounds (e.g. max = cur*2)
// from running away exponentially during a drag. When idle, it returns the
// caller's fresh bounds.
func FreezeSliderBounds(fl *widget.Float, minVal, maxVal float64) (float64, float64) {
	if fl == nil {
		return minVal, maxVal
	}
	sliderDragMu.Lock()
	defer sliderDragMu.Unlock()
	if tr, ok := sliderDrags[fl]; ok {
		return tr.lo, tr.hi
	}
	return minVal, maxVal
}

func evalSliderLayout(
	fl *widget.Float,
	cur, minVal, maxVal float64,
	layoutFn func() (layout.Dimensions, bool),
) (layout.Dimensions, SliderEvent) {
	if fl == nil {
		dims, _ := layoutFn()
		return dims, SliderEvent{Value: cur}
	}

	sliderDragMu.Lock()
	tr, wasDragging := sliderDrags[fl]
	lo, hi := minVal, maxVal
	if wasDragging {
		lo, hi = tr.lo, tr.hi
	}
	sliderDragMu.Unlock()

	if !wasDragging {
		SetSliderNorm(fl, cur, lo, hi)
	}

	dims, changed := layoutFn()
	nowDragging := fl.Dragging()
	val := SliderValue(fl, lo, hi)

	ev := SliderEvent{
		Value:    val,
		Changed:  changed,
		Dragging: nowDragging,
	}

	sliderDragMu.Lock()
	if !wasDragging && nowDragging {
		ev.DragStart = true
		sliderDrags[fl] = &sliderDragTrack{lo: lo, hi: hi, dirty: changed}
	} else if wasDragging && nowDragging {
		if tr != nil && changed {
			tr.dirty = true
		}
	} else if wasDragging && !nowDragging {
		wasDirty := changed
		if tr != nil && tr.dirty {
			wasDirty = true
		}
		delete(sliderDrags, fl)
		if wasDirty {
			ev.DragEnd = true
		}
	} else if changed {
		ev.DragStart = true
		ev.DragEnd = true
	}
	sliderDragMu.Unlock()

	return dims, ev
}

// PropRowSliderCoalesced renders PropRowSlider while freezing [minVal, maxVal]
// for the entire duration of an active drag and reporting DragStart / Dragging /
// DragEnd transitions so callers can preview smoothly and commit one Undo step.
func PropRowSliderCoalesced(
	gtx layout.Context,
	th *theme.Theme,
	label, value string,
	even bool,
	fl *widget.Float,
	cur, minVal, maxVal float64,
) (layout.Dimensions, SliderEvent) {
	return evalSliderLayout(fl, cur, minVal, maxVal, func() (layout.Dimensions, bool) {
		return PropRowSlider(gtx, th, label, value, even, fl)
	})
}

// FlyoutSliderRowCoalesced renders FlyoutSliderRow while freezing [minVal, maxVal]
// for the entire duration of an active drag and reporting DragStart / Dragging /
// DragEnd transitions so callers can preview smoothly and commit one Undo step.
func FlyoutSliderRowCoalesced(
	gtx layout.Context,
	th *theme.Theme,
	label, value string,
	fl *widget.Float,
	cur, minVal, maxVal float64,
) (layout.Dimensions, SliderEvent) {
	return evalSliderLayout(fl, cur, minVal, maxVal, func() (layout.Dimensions, bool) {
		return FlyoutSliderRow(gtx, th, label, value, fl)
	})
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
	headerBg := th.Pal.BgHeader
	altBg := th.Pal.BgRowAlt

	var list layout.List
	list.Axis = layout.Vertical
	return list.Layout(gtx, len(rows)+1, func(gtx layout.Context, idx int) layout.Dimensions {
		if idx == 0 {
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
		}
		rIdx := idx - 1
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
	})
}

// contrastInk selects dark ink (#111213) or pure white (#FFFFFF) for WCAG AA+
// text contrast against an arbitrary opaque fill color.
func contrastInk(bg color.NRGBA) color.NRGBA {
	lin := func(c uint8) float64 {
		v := float64(c) / 255.0
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	l := 0.2126*lin(bg.R) + 0.7152*lin(bg.G) + 0.0722*lin(bg.B)
	if (l+0.05)/0.0556 >= 1.05/(l+0.05) {
		return color.NRGBA{R: 0x11, G: 0x12, B: 0x13, A: 0xFF}
	}
	return color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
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
			fg = contrastInk(bgOverride)
			border = bgOverride
		} else if primary {
			bg = th.Pal.AccentPrimary
			fg = th.Mat.ContrastFg
			border = th.Pal.AccentPrimary
		} else if clk.Hovered() {
			bg = th.Pal.BgHover
		}
		macro := op.Record(gtx.Ops)
		btnH := gtx.Dp(unit.Dp(26))
		bgtx := gtx
		bgtx.Constraints.Min = image.Pt(gtx.Constraints.Min.X, 0)
		dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12.5)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = fg
			return CenteredLabel(gtx, btnH, layout.Center, lbl)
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
