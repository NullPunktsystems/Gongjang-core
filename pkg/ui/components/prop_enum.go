package components

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

type stepperInlineState struct {
	mu           sync.Mutex
	hasDefault   bool
	defaultVal   float64
	boxClick     widget.Clickable
	ed           widget.Editor
	editing      bool
	hadFocus     bool
	editUnit     string
	lastPress    time.Time
	lastPressPos f32.Point
	dblTag       byte
}

var (
	stepperInlineMu  sync.Mutex
	stepperInlineMap = map[weak.Pointer[widget.Clickable]]*stepperInlineState{}
)

func getStepperInlineState(anchor *widget.Clickable) *stepperInlineState {
	if anchor == nil {
		return nil
	}
	wp := weak.Make(anchor)
	stepperInlineMu.Lock()
	defer stepperInlineMu.Unlock()
	if st, ok := stepperInlineMap[wp]; ok {
		return st
	}
	if len(stepperInlineMap) > 256 {
		for k := range stepperInlineMap {
			if k.Value() == nil {
				delete(stepperInlineMap, k)
			}
		}
	}
	st := &stepperInlineState{}
	st.ed.SingleLine = true
	st.ed.Submit = true
	stepperInlineMap[wp] = st
	return st
}

// PropRowStepperEditable renders a 26dp 2-column Property | [Value] [-] [+] row
// with click-to-type inline numeric entry (math expressions + unit suffixes +
// TrackEditorFocus) and double-click-to-reset to defaultVal.
func PropRowStepperEditable(
	gtx layout.Context,
	th *theme.Theme,
	label, value string,
	even bool,
	minusClk, plusClk *widget.Clickable,
	cur, minVal, maxVal, defaultVal float64,
	unitHint string,
	onMinus, onPlus func(),
	onSet func(float64),
) layout.Dimensions {
	anchor := minusClk
	if anchor == nil {
		anchor = plusClk
	}
	st := getStepperInlineState(anchor)
	if st != nil {
		st.mu.Lock()
		if !st.hasDefault {
			if !math.IsNaN(defaultVal) && !math.IsInf(defaultVal, 0) {
				st.defaultVal = defaultVal
				st.hasDefault = true
			} else if !math.IsNaN(cur) && !math.IsInf(cur, 0) {
				st.defaultVal = cur
				st.hasDefault = true
			}
		}
		st.mu.Unlock()
	}

	h := gtx.Dp(unit.Dp(32))
	fieldH := gtx.Dp(unit.Dp(24))
	fieldR := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), fieldH*4, fieldH)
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
						if st == nil || onSet == nil {
							return drawStaticStepperBox(gtx, th, fw, fieldH, fieldR, value)
						}

						if !st.editing {
							for {
								ev, ok := gtx.Event(pointer.Filter{
									Target: &st.dblTag,
									Kinds:  pointer.Press,
								})
								if !ok {
									break
								}
								pe, ok := ev.(pointer.Event)
								if !ok || !pe.Buttons.Contain(pointer.ButtonPrimary) {
									continue
								}
								isDbl := !st.lastPress.IsZero() &&
									gtx.Now.Sub(st.lastPress) <= doubleClickWindow &&
									math.Abs(float64(pe.Position.X-st.lastPressPos.X)) <= doubleClickSlopPx &&
									math.Abs(float64(pe.Position.Y-st.lastPressPos.Y)) <= doubleClickSlopPx
								if isDbl && st.hasDefault {
									st.lastPress = time.Time{}
									st.editing = false
									onSet(clampFloat(st.defaultVal, minVal, maxVal))
								} else {
									st.lastPress = gtx.Now
									st.lastPressPos = pe.Position
								}
							}
							for st.boxClick.Clicked(gtx) {
								st.editing = true
								st.hadFocus = false
								hint := unitHint
								if hint == "" {
									hint = InferUnitHint(value)
								}
								st.editUnit = hint
								st.ed.SingleLine = true
								st.ed.Submit = true
								st.ed.SetText(seedInlineText(value))
								st.ed.SetCaret(0, st.ed.Len())
								gtx.Execute(key.FocusCmd{Tag: &st.ed})
							}
						}

						if st.editing {
							d, committed, nextVal := layoutActiveNumericEditor(gtx, th, &st.ed, &st.editing, &st.hadFocus, st.editUnit, minVal, maxVal, fw, fieldH)
							if committed {
								onSet(nextVal)
							}
							return d
						}

						return st.boxClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							hovered, pressed := trackHover(gtx, &st.boxClick)
							rect := image.Rect(0, 0, fw, fieldH)
							r := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), fw, fieldH)
							rr := clip.UniformRRect(rect, r)
							bg := th.Pal.BgControl
							if bg.A == 0 {
								bg = th.Pal.BgElevated
							}
							if pressed {
								if th.Pal.BgActive.A > 0 {
									bg = th.Pal.BgActive
								} else {
									bg = th.Pal.BgSelection
								}
							} else if hovered {
								bg = th.Pal.BgHover
							}
							paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
							addPointerCursor(gtx, rect)

							passCl := clip.Rect(rect).Push(gtx.Ops)
							pass := pointer.PassOp{}.Push(gtx.Ops)
							event.Op(gtx.Ops, &st.dblTag)
							pass.Pop()
							passCl.Pop()

							fgtx := gtx
							fgtx.Constraints = layout.Exact(rect.Max)
							cl := rr.Push(gtx.Ops)
							layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(fgtx, func(gtx layout.Context) layout.Dimensions {
								lbl := Label(th, value)
								lbl.TextSize = unit.Sp(12)
								lbl.Font.Typeface = font.Typeface("monospace")
								lbl.MaxLines = 1
								lbl.Color = th.Pal.TextPrimary
								return CenteredText(gtx, th, fieldH, layout.W, lbl)
							})
							cl.Pop()
							return layout.Dimensions{Size: rect.Max}
						})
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

func drawStaticStepperBox(gtx layout.Context, th *theme.Theme, fw, fieldH, fieldR int, value string) layout.Dimensions {
	rect := image.Rect(0, 0, fw, fieldH)
	r := clampRadiusPx(fieldR, fw, fieldH)
	rr := clip.UniformRRect(rect, r)
	bg := th.Pal.BgControl
	if bg.A == 0 {
		bg = th.Pal.BgElevated
	}
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	fgtx := gtx
	fgtx.Constraints = layout.Exact(rect.Max)
	cl := rr.Push(gtx.Ops)
	layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(fgtx, func(gtx layout.Context) layout.Dimensions {
		lbl := Label(th, value)
		lbl.TextSize = unit.Sp(12)
		lbl.Font.Typeface = font.Typeface("monospace")
		lbl.MaxLines = 1
		lbl.Color = th.Pal.TextPrimary
		return CenteredText(gtx, th, fieldH, layout.W, lbl)
	})
	cl.Pop()
	return layout.Dimensions{Size: rect.Max}
}

// PropEnumState holds persistent Gio interaction state for PropRowEnum / PropEnum.
type PropEnumState struct {
	Open      bool
	BtnClick  widget.Clickable
	OptClicks []widget.Clickable
}

func (s *PropEnumState) ensureOptClicks(n int) {
	if len(s.OptClicks) < n {
		grown := make([]widget.Clickable, n)
		copy(grown, s.OptClicks)
		s.OptClicks = grown
	}
}

// PropEnum is a convenience alias for PropRowEnum.
func PropEnum(
	gtx layout.Context,
	th *theme.Theme,
	state *PropEnumState,
	label, current string,
	options []string,
	even bool,
	onSelect func(string),
) layout.Dimensions {
	return PropRowEnum(gtx, th, state, label, current, options, even, onSelect)
}

// PropRowEnum renders a 26dp 2-column Property | [Value v] dropdown row.
// Clicking the value trigger opens a deferred floating option list; selecting
// an option invokes onSelect and closes the dropdown.
func PropRowEnum(
	gtx layout.Context,
	th *theme.Theme,
	state *PropEnumState,
	label, current string,
	options []string,
	even bool,
	onSelect func(string),
) layout.Dimensions {
	if state == nil {
		state = &PropEnumState{}
	}
	state.ensureOptClicks(len(options))

	for state.BtnClick.Clicked(gtx) {
		state.Open = !state.Open
	}
	if state.Open {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				state.Open = false
			}
		}
		for i, opt := range options {
			for state.OptClicks[i].Clicked(gtx) {
				state.Open = false
				if onSelect != nil {
					onSelect(opt)
				}
			}
		}
	}

	h := gtx.Dp(unit.Dp(32))
	fieldH := gtx.Dp(unit.Dp(24))

	return propRowFrame(gtx, th, h, label, even, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				fw := gtx.Constraints.Max.X
				if fw < 1 {
					return layout.Dimensions{}
				}
				dims := state.BtnClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					hovered, pressed := trackHover(gtx, &state.BtnClick)
					rect := image.Rect(0, 0, fw, fieldH)
					fieldR := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), fw, fieldH)
					rr := clip.UniformRRect(rect, fieldR)
					bg := th.Pal.BgControl
					if bg.A == 0 {
						bg = th.Pal.BgElevated
					}
					if state.Open || pressed {
						if th.Pal.BgActive.A > 0 {
							bg = th.Pal.BgActive
						} else {
							bg = th.Pal.BgSelection
						}
						paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
						if state.Open {
							paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1.5}.Op())
						}
					} else if hovered {
						paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
					} else {
						paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
					}
					addPointerCursor(gtx, rect)

					fgtx := gtx
					fgtx.Constraints = layout.Exact(rect.Max)
					layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(fgtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								lbl := Label(th, current)
								lbl.TextSize = unit.Sp(12)
								lbl.MaxLines = 1
								lbl.Color = th.Pal.TextPrimary
								return CenteredText(gtx, th, fieldH, layout.W, lbl)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								triSz := float32(gtx.Dp(unit.Dp(7)))
								drawDisclosureTriangle(gtx.Ops, triSz*0.5, triSz*0.5, triSz, true, th.Pal.TextSecondary)
								return layout.Dimensions{Size: image.Pt(int(triSz), int(triSz))}
							}),
						)
					})
					return layout.Dimensions{Size: rect.Max}
				})

				if state.Open && len(options) > 0 {
					optH := gtx.Dp(unit.Dp(24))
					padV := gtx.Dp(unit.Dp(4))
					menuH := len(options)*optH + padV*2
					m := op.Record(gtx.Ops)
					off := op.Offset(image.Pt(0, fieldH+4)).Push(gtx.Ops)
					mgtx := gtx
					mgtx.Constraints = layout.Exact(image.Pt(fw, menuH))
					GlassSurface(mgtx, th, GlassOpts{
						Radius:   th.RadiusCADPanel,
						Elevated: true,
						UseStyle: true,
						Style:    GlassStyleFrosted,
						NoBorder: true,
					}, func(gtx layout.Context) layout.Dimensions {
						for i, opt := range options {
							oy := padV + i*optH
							oOff := op.Offset(image.Pt(0, oy)).Push(gtx.Ops)
							ogtx := gtx
							ogtx.Constraints = layout.Exact(image.Pt(fw, optH))
							isSel := opt == current
							state.OptClicks[i].Layout(ogtx, func(gtx layout.Context) layout.Dimensions {
								hovered, _ := trackHover(gtx, &state.OptClicks[i])
								inX := min(gtx.Dp(unit.Dp(4)), max(0, fw/6))
								r := image.Rect(inX, 1, max(inX, fw-inX), max(1, optH-1))
								rowR := themeRadiusPx(gtx, th.RadiusRow, unit.Dp(10), r.Dx(), r.Dy())
								if isSel {
									GlassActivePill(gtx.Ops, gtx, th, r, rowR, false)
								} else if hovered {
									GlassHoverPill(gtx.Ops, th, r, rowR)
								}
								addPointerCursor(gtx, r)
								layout.Inset{Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									lbl := Label(th, opt)
									lbl.TextSize = unit.Sp(12)
									lbl.MaxLines = 1
									if isSel {
										lbl.Font.Weight = font.SemiBold
										lbl.Color = th.Pal.AccentPrimary
									} else {
										lbl.Color = th.Pal.TextPrimary
									}
									return CenteredText(gtx, th, optH, layout.W, lbl)
								})
								return layout.Dimensions{Size: image.Pt(fw, optH)}
							})
							oOff.Pop()
						}
						return layout.Dimensions{Size: image.Pt(fw, menuH)}
					})
					off.Pop()
					op.Defer(gtx.Ops, m.Stop())
				}

				return dims
			})
		})
	})
}

// formatPropValueForTheme formats a numeric property value using th.Units for
// physical dimensions (length, mass, speed, area) and sub-kg precision below 10 kg.
func formatPropValueForTheme(th *theme.Theme, v float64, unitStr string, step float64) string {
	prec := 2
	switch {
	case step >= 1:
		prec = 0
	case step >= 0.1:
		prec = 1
	case step >= 0.01:
		prec = 2
	case step > 0:
		prec = 3
	}
	sys := units.SystemSI
	if th != nil {
		sys = th.Units
	}
	switch strings.ToLower(strings.TrimSpace(unitStr)) {
	case "length", "m":
		return FormatLengthDisplay(th, v, prec)
	case "mass", "kg":
		return FormatMassDisplay(th, v)
	case "speed", "m/s":
		switch sys {
		case units.SystemAviation:
			return fmt.Sprintf("%.*f kt", prec, units.MPSToKnots(v))
		case units.SystemImperial:
			return fmt.Sprintf("%.*f ft/s", prec, units.MPSToFPS(v))
		default:
			return fmt.Sprintf("%.*f m/s", prec, v)
		}
	case "area", "m²", "m^2":
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return fmt.Sprintf("%.*f ft²", prec, units.SqMetersToSqFeet(v))
		}
		return fmt.Sprintf("%.*f m²", prec, v)
	case "":
		return fmt.Sprintf("%.*f", prec, v)
	default:
		return fmt.Sprintf("%.*f %s", prec, v, unitStr)
	}
}

func formatReadonlyWithUnit(th *theme.Theme, txt, unitStr string) string {
	u := strings.ToLower(strings.TrimSpace(unitStr))
	if txt == "" {
		return ""
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(txt), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		switch u {
		case "length", "mass", "speed", "area", "m", "kg", "m/s", "m²", "m^2":
			return formatPropValueForTheme(th, f, unitStr, 0.01)
		}
	}
	switch u {
	case "", "length", "mass", "speed", "area":
		return txt
	default:
		if strings.HasSuffix(txt, unitStr) {
			return txt
		}
		return txt + " " + unitStr
	}
}
