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

// FlyoutSliderRowCoalesced renders the canonical machined engineering slider
// while freezing [minVal, maxVal] for the duration of an active drag and
// reporting DragStart / Dragging / DragEnd transitions for coalesced Undo.
func FlyoutSliderRowCoalesced(
	gtx layout.Context,
	th *theme.Theme,
	label, value string,
	fl *widget.Float,
	cur, minVal, maxVal float64,
) (layout.Dimensions, SliderEvent) {
	return evalSliderLayout(fl, cur, minVal, maxVal, func() (layout.Dimensions, bool) {
		return flyoutSliderRow(gtx, th, label, value, fl)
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

// ButtonVariant selects one of the 4 canonical machined CAD button styles.
type ButtonVariant uint8

const (
	ButtonPrimary   ButtonVariant = iota // Solid AccentPrimary fill, ContrastFg text (max 1 per view)
	ButtonSecondary                      // BgElevated fill, TextPrimary text, BorderStrong border
	ButtonGhost                          // Transparent at rest; BgHover on hover; BgSelection+AccentPrimary when active
	ButtonDanger                         // BgElevated fill, StatusCritical text & border
)

// ButtonSize selects the canonical button height.
type ButtonSize uint8

const (
	ButtonStandard ButtonSize = iota // 26dp height, 10dp horizontal padding
	ButtonCompact                    // 22dp height, 8dp horizontal padding
)

// ButtonOpts configures optional Button behavior without breaking existing callers.
type ButtonOpts struct {
	Disabled bool
}

// Button renders the single canonical machined CAD button with ONE shared 2dp
// corner radius, 1px hairline border, hover/pressed feedback, and CenteredLabel (>=12sp).
func Button(
	gtx layout.Context,
	th *theme.Theme,
	clk *widget.Clickable,
	label string,
	variant ButtonVariant,
	size ButtonSize,
	active bool,
	onClick func(),
	opts ...ButtonOpts,
) layout.Dimensions {
	disabled := len(opts) > 0 && opts[0].Disabled
	if clk != nil {
		if disabled {
			for clk.Clicked(gtx) {
			}
		} else {
			for clk.Clicked(gtx) {
				if onClick != nil {
					onClick()
				}
			}
		}
	}
	btnH := gtx.Dp(unit.Dp(26))
	padX := unit.Dp(10)
	if size == ButtonCompact {
		btnH = gtx.Dp(unit.Dp(22))
		padX = unit.Dp(8)
	}
	radius := gtx.Dp(unit.Dp(2))

	draw := func(gtx layout.Context) layout.Dimensions {
		var hovered, pressed bool
		if !disabled {
			hovered, pressed = trackHover(gtx, clk)
		}

		var bg, fg, border color.NRGBA
		weight := font.SemiBold

		if disabled {
			fg = th.Pal.TextMuted
			weight = font.Normal
			border = th.Pal.BorderSubtle
			if variant != ButtonGhost {
				bg = th.Pal.BgPanel
			}
		} else {
			switch variant {
			case ButtonPrimary:
				bg = th.Pal.AccentPrimary
				fg = th.Mat.ContrastFg
				border = th.Pal.AccentPrimary
				if pressed {
					bg = scaleNRGBA(bg, 0.85)
					border = bg
				} else if hovered {
					if th.Dark {
						bg = scaleNRGBA(bg, 1.08)
						border = scaleNRGBA(th.Pal.AccentPrimary, 1.18)
					} else {
						bg = scaleNRGBA(bg, 0.90)
						border = scaleNRGBA(th.Pal.AccentPrimary, 0.78)
					}
				}
			case ButtonGhost:
				fg = th.Pal.TextSecondary
				if !active {
					weight = font.Normal
				}
				switch {
				case active:
					bg = th.Pal.BgSelection
					fg = th.Pal.TextPrimary
					border = withAlpha(th.Pal.AccentPrimary, 140)
					if hovered {
						border = th.Pal.AccentPrimary
					}
				case pressed:
					bg = th.Pal.BgSelection
					fg = th.Pal.TextPrimary
					border = hoverBorderLift(th)
				case hovered:
					bg = th.Pal.BgHover
					fg = th.Pal.TextPrimary
					border = th.Pal.BorderStrong
				}
			case ButtonDanger:
				danger := th.Pal.StatusCritical
				if danger.A == 0 {
					danger = color.NRGBA{R: 0xD4, G: 0x58, B: 0x58, A: 0xFF}
				}
				bg = th.Pal.BgElevated
				fg = danger
				border = danger
				if pressed {
					bg = withAlpha(danger, 56)
				} else if hovered {
					bg = withAlpha(danger, 36)
					if th.Dark {
						border = scaleNRGBA(danger, 1.18)
					} else {
						border = scaleNRGBA(danger, 0.82)
					}
				}
			default: // ButtonSecondary
				bg = th.Pal.BgElevated
				fg = th.Pal.TextPrimary
				border = th.Pal.BorderStrong
				switch {
				case active:
					bg = th.Pal.BgSelection
					border = withAlpha(th.Pal.AccentPrimary, 140)
					if hovered {
						border = th.Pal.AccentPrimary
					}
				case pressed:
					bg = th.Pal.BgSelection
					border = hoverBorderLift(th)
				case hovered:
					bg = th.Pal.BgHover
					border = hoverBorderLift(th)
				}
			}
		}

		macro := op.Record(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints.Min = image.Pt(gtx.Constraints.Min.X, 0)
		bgtx.Constraints.Max.Y = btnH
		dims := layout.Inset{Left: padX, Right: padX}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, label)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = weight
			lbl.MaxLines = 1
			lbl.Color = fg
			return CenteredLabel(gtx, btnH, layout.Center, lbl)
		})
		call := macro.Stop()

		w := max(dims.Size.X, gtx.Constraints.Min.X)
		if gtx.Constraints.Max.X > 0 && w > gtx.Constraints.Max.X {
			w = gtx.Constraints.Max.X
		}
		rect := image.Rect(0, 0, w, btnH)
		rr := clip.UniformRRect(rect, radius)
		if bg.A > 0 {
			paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		}
		if border.A > 0 {
			paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		}
		if clk != nil && !disabled {
			addPointerCursor(gtx, rect)
		}
		cl := clip.Rect(rect).Push(gtx.Ops)
		offX := max(0, (w-dims.Size.X)/2)
		st := op.Offset(image.Pt(offX, 0)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
		cl.Pop()
		return layout.Dimensions{Size: rect.Max}
	}

	if clk == nil || disabled {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

func scaleNRGBA(c color.NRGBA, f float64) color.NRGBA {
	clamp := func(v uint8) uint8 {
		n := int(math.Round(float64(v) * f))
		if n < 0 {
			return 0
		}
		if n > 255 {
			return 255
		}
		return uint8(n)
	}
	return color.NRGBA{R: clamp(c.R), G: clamp(c.G), B: clamp(c.B), A: c.A}
}

// ActionButton is a compatibility forwarding alias for Trace callers;
// new code should call Button directly.
func ActionButton(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, label string, primary bool, bgOverride color.NRGBA, onClick func()) layout.Dimensions {
	variant := ButtonSecondary
	if primary {
		variant = ButtonPrimary
	} else if bgOverride.A > 0 && bgOverride == th.Pal.StatusCritical {
		variant = ButtonDanger
	}
	return Button(gtx, th, clk, label, variant, ButtonStandard, false, onClick)
}

// Divider renders a subtle 1px horizontal separator line with vertical breathing room.
func Divider(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := image.Pt(gtx.Constraints.Max.X, 1)
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
		return layout.Dimensions{Size: sz}
	})
}
