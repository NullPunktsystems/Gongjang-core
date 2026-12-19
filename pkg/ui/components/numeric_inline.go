package components

import (
	"image"
	"image/color"
	"math"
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

const (
	doubleClickWindow = 350 * time.Millisecond
	doubleClickSlopPx = 6.0
	shiftDragScale    = 0.1
)

type sliderInlineState struct {
	mu sync.Mutex

	hasDefault bool
	defaultVal float64

	valClick widget.Clickable
	ed       widget.Editor
	editing  bool
	hadFocus bool
	editUnit string

	trackTag     byte
	trackHovered bool
	lastPress    time.Time
	lastPressPos f32.Point
	inDrag       bool
	shiftDrag    bool
	prevDragX    float32
	effectiveVal float32
}

var (
	sliderInlineMu  sync.Mutex
	sliderInlineMap = map[weak.Pointer[widget.Float]]*sliderInlineState{}
)

func getSliderInlineState(fl *widget.Float) *sliderInlineState {
	if fl == nil {
		return nil
	}
	wp := weak.Make(fl)
	sliderInlineMu.Lock()
	defer sliderInlineMu.Unlock()
	if st, ok := sliderInlineMap[wp]; ok {
		return st
	}
	if len(sliderInlineMap) > 256 {
		for k := range sliderInlineMap {
			if k.Value() == nil {
				delete(sliderInlineMap, k)
			}
		}
	}
	st := &sliderInlineState{}
	st.ed.SingleLine = true
	st.ed.Submit = true
	sliderInlineMap[wp] = st
	return st
}

// SetSliderDefault explicitly registers the double-click reset default value
// for slider fl. If not called, double-clicking a slider resets it to the
// initial value latched on its first rendered frame.
func SetSliderDefault(fl *widget.Float, defaultVal float64) {
	st := getSliderInlineState(fl)
	if st == nil || math.IsNaN(defaultVal) || math.IsInf(defaultVal, 0) {
		return
	}
	st.mu.Lock()
	st.defaultVal = defaultVal
	st.hasDefault = true
	st.mu.Unlock()
}

// SliderRow renders the canonical 52dp industrial slider with double-click reset,
// Shift-drag 0.1x fine scrubbing, and click-to-type inline numeric entry.
func SliderRow(
	gtx layout.Context,
	th *theme.Theme,
	label, value string,
	fl *widget.Float,
	cur, minVal, maxVal float64,
) (layout.Dimensions, SliderEvent) {
	return FlyoutSliderRowCoalesced(gtx, th, label, value, fl, cur, minVal, maxVal)
}

func clamp01f32(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func normFromVal(val, minV, maxV float64) float32 {
	if maxV <= minV || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0
	}
	return clamp01f32(float32((val - minV) / (maxV - minV)))
}

func commitInlineText(raw, unitHint string, th *theme.Theme, minV, maxV float64) (float64, bool) {
	sys := units.SystemSI
	if th != nil {
		sys = th.Units
	}
	parsed, err := ParseNumericInput(raw, unitHint, sys)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return 0, false
	}
	trimmed := strings.TrimSpace(raw)
	if (strings.HasSuffix(trimmed, "%") || unitHint == "%") && minV >= 0 && maxV <= 1.0 && parsed > 1.0 {
		parsed /= 100.0
	}
	if maxV > minV {
		if parsed < minV {
			parsed = minV
		} else if parsed > maxV {
			parsed = maxV
		}
	}
	return parsed, true
}

func seedInlineText(displayVal string) string {
	s := strings.TrimSpace(displayVal)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	return strings.TrimSpace(s)
}

// flyoutSliderRowInteractive renders the 52dp engineering slider with:
//   - click-to-type inline numeric entry on the [value] readout (Enter/Tab commit, Esc cancel)
//   - double-click on the track to reset to default value
//   - Shift-drag 0.1x fine scrubbing sensitivity
//   - hover lift, CursorPointer, and immediate op.InvalidateCmd{}
func flyoutSliderRowInteractive(
	gtx layout.Context,
	th *theme.Theme,
	label, value string,
	fl *widget.Float,
	cur, minV, maxV float64,
) (dims layout.Dimensions, changed bool, overrideVal float64, hasOverride bool) {
	st := getSliderInlineState(fl)
	if st != nil {
		st.mu.Lock()
		if !st.hasDefault && !math.IsNaN(cur) && !math.IsInf(cur, 0) {
			st.defaultVal = cur
			st.hasDefault = true
		}
		st.mu.Unlock()
	}

	if fl != nil {
		changed = fl.Update(gtx)
	}

	h := gtx.Dp(unit.Dp(52))
	w := gtx.Constraints.Max.X

	rgtx := gtx
	rgtx.Constraints = layout.Exact(image.Pt(w, h))
	layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := Label(th, label)
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx, th)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							if st == nil {
								return drawTonalReadoutPill(gtx, th, value, false, false)
							}
							vDims, committed, nextVal := layoutInlineReadout(gtx, th, st, value, minV, maxV)
							if committed {
								overrideVal = nextVal
								hasOverride = true
								changed = true
								if fl != nil {
									fl.Value = normFromVal(nextVal, minV, maxV)
								}
							}
							return vDims
						})
					}),
				)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				fullW := gtx.Constraints.Max.X
				trackH := gtx.Constraints.Max.Y
				barH := max(5, gtx.Dp(unit.Dp(5)))
				thumbW := max(22, gtx.Dp(unit.Dp(22)))
				thumbH := max(14, gtx.Dp(unit.Dp(14)))
				rightInset := thumbW/2 + gtx.Dp(unit.Dp(6))
				trackW := fullW - rightInset
				if trackW < thumbW+4 || trackH < 6 {
					return layout.Dimensions{Size: image.Pt(fullW, trackH)}
				}
				usableW := max(1, trackW-thumbW)

				if st != nil && fl != nil {
					resetTriggered, resetVal, fineChanged := processSliderTrackPointer(gtx, st, fl, minV, maxV, usableW)
					if resetTriggered {
						overrideVal = resetVal
						hasOverride = true
						changed = true
					} else if fineChanged {
						changed = true
					}
				}

				midY := trackH / 2
				val := float32(0)
				if fl != nil {
					val = clamp01f32(fl.Value)
				}

				trackRect := image.Rect(0, midY-barH/2, trackW, midY-barH/2+barH)
				trackR := barH / 2
				trackBg := color.NRGBA{R: 255, G: 255, B: 255, A: 36}
				if !th.Dark {
					trackBg = th.Pal.BgControl
					if trackBg.A == 0 {
						trackBg = th.Pal.BorderSubtle
					}
				}
				paint.FillShape(gtx.Ops, trackBg, clip.UniformRRect(trackRect, trackR).Op(gtx.Ops))

				thumbX := int(val * float32(usableW))
				fillEnd := min(trackW, thumbX+thumbW/2)
				dragging := fl != nil && fl.Dragging()
				trackHovered := st != nil && st.trackHovered
				fillCol := th.Pal.AccentPrimary
				if fillEnd > 0 {
					fillRect := image.Rect(0, trackRect.Min.Y, fillEnd, trackRect.Max.Y)
					fillR := min(trackR, fillRect.Dx()/2)
					paint.FillShape(gtx.Ops, fillCol, clip.UniformRRect(fillRect, fillR).Op(gtx.Ops))
				}

				// iOS-26 Liquid Glass capsule slider knob (22dp x 14dp) with soft shadow + specular rim.
				thumbRect := image.Rect(thumbX, midY-thumbH/2, thumbX+thumbW, midY-thumbH/2+thumbH)
				thumbR := thumbH / 2
				if th.Pal.GlassShadow.A > 0 {
					sh1 := image.Rect(thumbRect.Min.X-1, thumbRect.Min.Y+1, thumbRect.Max.X+1, thumbRect.Max.Y+3)
					shCol1 := th.Pal.GlassShadow
					shCol1.A = uint8(int(shCol1.A) * 35 / 100)
					paint.FillShape(gtx.Ops, shCol1, clip.UniformRRect(sh1, thumbR+1).Op(gtx.Ops))

					sh2 := image.Rect(thumbRect.Min.X, thumbRect.Min.Y+1, thumbRect.Max.X, thumbRect.Max.Y+2)
					shCol2 := th.Pal.GlassShadow
					shCol2.A = uint8(int(shCol2.A) * 60 / 100)
					paint.FillShape(gtx.Ops, shCol2, clip.UniformRRect(sh2, thumbR).Op(gtx.Ops))
				}
				thumbCol := color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
				if dragging {
					thumbCol = th.Pal.AccentPrimary
				}
				thumbRR := clip.UniformRRect(thumbRect, thumbR)
				paint.FillShape(gtx.Ops, thumbCol, thumbRR.Op(gtx.Ops))
				thumbRim := th.Pal.GlassRimTop
				strokeW := float32(1)
				if !th.Dark {
					thumbRim = th.Pal.BorderStrong
					strokeW = 1.25
				}
				if dragging {
					thumbRim = th.Pal.AccentPrimary
				} else if trackHovered && !th.Dark {
					thumbRim = hoverBorderLift(th)
				}
				if thumbRim.A > 0 {
					paint.FillShape(gtx.Ops, thumbRim, clip.Stroke{Path: thumbRR.Path(gtx.Ops), Width: strokeW}.Op())
				}

				if fl != nil {
					fgtx := gtx
					fgtx.Constraints = layout.Exact(image.Pt(trackW, trackH))
					fl.Layout(fgtx, layout.Horizontal, unit.Dp(4))

					if st != nil {
						hitRect := image.Rect(0, 0, trackW, trackH)
						cl := clip.Rect(hitRect).Push(gtx.Ops)
						pass := pointer.PassOp{}.Push(gtx.Ops)
						event.Op(gtx.Ops, &st.trackTag)
						pointer.CursorPointer.Add(gtx.Ops)
						pass.Pop()
						cl.Pop()
					}
				}
				return layout.Dimensions{Size: image.Pt(fullW, trackH)}
			}),
		)
	})
	return layout.Dimensions{Size: image.Pt(w, h)}, changed, overrideVal, hasOverride
}

func processSliderTrackPointer(
	gtx layout.Context,
	st *sliderInlineState,
	fl *widget.Float,
	minV, maxV float64,
	usableW int,
) (resetTriggered bool, resetVal float64, fineChanged bool) {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &st.trackTag,
			Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Enter | pointer.Leave,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Enter:
			if !st.trackHovered {
				st.trackHovered = true
				gtx.Execute(op.InvalidateCmd{})
			}
		case pointer.Leave:
			if st.trackHovered {
				st.trackHovered = false
				gtx.Execute(op.InvalidateCmd{})
			}
		case pointer.Press:
			if pe.Buttons.Contain(pointer.ButtonPrimary) {
				isDbl := !st.lastPress.IsZero() &&
					gtx.Now.Sub(st.lastPress) <= doubleClickWindow &&
					math.Abs(float64(pe.Position.X-st.lastPressPos.X)) <= doubleClickSlopPx &&
					math.Abs(float64(pe.Position.Y-st.lastPressPos.Y)) <= doubleClickSlopPx
				if isDbl && st.hasDefault {
					st.lastPress = time.Time{}
					st.inDrag = false
					st.shiftDrag = false
					defVal := clampFloat(st.defaultVal, minV, maxV)
					fl.Value = normFromVal(defVal, minV, maxV)
					st.effectiveVal = fl.Value
					return true, defVal, false
				}
				st.lastPress = gtx.Now
				st.lastPressPos = pe.Position
				st.inDrag = true
				st.shiftDrag = pe.Modifiers.Contain(key.ModShift)
				st.prevDragX = pe.Position.X
				st.effectiveVal = clamp01f32(fl.Value)
			}
		case pointer.Drag:
			if !st.inDrag {
				st.inDrag = true
				st.prevDragX = pe.Position.X
				st.effectiveVal = clamp01f32(fl.Value)
			}
			shift := pe.Modifiers.Contain(key.ModShift)
			dx := pe.Position.X - st.prevDragX
			st.prevDragX = pe.Position.X
			if shift {
				st.shiftDrag = true
				if usableW > 0 {
					delta := (dx / float32(usableW)) * float32(shiftDragScale)
					st.effectiveVal = clamp01f32(st.effectiveVal + delta)
				}
				fl.Value = st.effectiveVal
				fineChanged = true
			} else {
				st.shiftDrag = false
				st.effectiveVal = clamp01f32(fl.Value)
			}
		case pointer.Release, pointer.Cancel:
			if st.shiftDrag {
				fl.Value = st.effectiveVal
				fineChanged = true
			}
			st.inDrag = false
			st.shiftDrag = false
		}
	}
	return false, 0, fineChanged
}

func layoutInlineReadout(
	gtx layout.Context,
	th *theme.Theme,
	st *sliderInlineState,
	displayVal string,
	minV, maxV float64,
) (dims layout.Dimensions, committed bool, nextVal float64) {
	if !st.editing {
		for st.valClick.Clicked(gtx) {
			st.editing = true
			st.hadFocus = false
			st.editUnit = InferUnitHint(displayVal)
			st.ed.SingleLine = true
			st.ed.Submit = true
			st.ed.SetText(seedInlineText(displayVal))
			st.ed.SetCaret(0, st.ed.Len())
			gtx.Execute(key.FocusCmd{Tag: &st.ed})
		}
	}

	if st.editing {
		return layoutActiveNumericEditor(gtx, th, &st.ed, &st.editing, &st.hadFocus, st.editUnit, minV, maxV, gtx.Dp(unit.Dp(84)), gtx.Dp(unit.Dp(20)))
	}

	return st.valClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hovered, pressed := trackHover(gtx, &st.valClick)
		idims := drawTonalReadoutPill(gtx, th, displayVal, hovered, pressed)
		addPointerCursor(gtx, image.Rect(0, 0, idims.Size.X, idims.Size.Y))
		return idims
	}), false, 0
}

func drawTonalReadoutPill(gtx layout.Context, th *theme.Theme, displayVal string, hovered, pressed bool) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	igtx := gtx
	igtx.Constraints.Min = image.Point{}
	idims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
		valLbl := Label(th, displayVal)
		valLbl.TextSize = unit.Sp(12)
		valLbl.Font.Typeface = font.Typeface("monospace")
		valLbl.Font.Weight = font.SemiBold
		valLbl.MaxLines = 1
		valLbl.Color = th.Pal.TextPrimary
		return valLbl.Layout(gtx, th)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, idims.Size.X, idims.Size.Y)
	inR := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), rect.Dx(), rect.Dy())
	rr := clip.UniformRRect(rect, inR)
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
	call.Add(gtx.Ops)
	return idims
}

func layoutActiveNumericEditor(
	gtx layout.Context,
	th *theme.Theme,
	ed *widget.Editor,
	editing *bool,
	hadFocus *bool,
	unitHint string,
	minV, maxV float64,
	boxW, boxH int,
) (dims layout.Dimensions, committed bool, nextVal float64) {
	focused := TrackEditorFocus(gtx, ed)
	if focused {
		*hadFocus = true
	}

	shouldCommit := false
	shouldCancel := false
	submittedText := ""
	hasSubmitText := false

	for {
		ev, ok := ed.Update(gtx)
		if !ok {
			break
		}
		if se, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			shouldCommit = true
			submittedText = se.Text
			hasSubmitText = true
		}
	}

	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: ed, Name: key.NameEscape},
			key.Filter{Focus: ed, Name: key.NameTab},
			key.Filter{Focus: ed, Name: key.NameReturn},
			key.Filter{Focus: ed, Name: key.NameEnter},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		if ke.Name == key.NameEscape {
			shouldCancel = true
		} else {
			shouldCommit = true
		}
	}

	if *hadFocus && !focused && !shouldCancel {
		shouldCommit = true
	}

	if shouldCancel {
		*editing = false
		*hadFocus = false
	} else if shouldCommit {
		raw := ed.Text()
		if hasSubmitText {
			raw = submittedText
		}
		*editing = false
		*hadFocus = false
		if val, ok := commitInlineText(raw, unitHint, th, minV, maxV); ok {
			committed = true
			nextVal = val
		}
	}

	if gtx.Constraints.Max.X > 0 && boxW > gtx.Constraints.Max.X {
		boxW = gtx.Constraints.Max.X
	}
	egtx := gtx
	egtx.Constraints = layout.Exact(image.Pt(boxW, boxH))
	rect := image.Rect(0, 0, boxW, boxH)
	inR := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), boxW, boxH)
	rr := clip.UniformRRect(rect, inR)
	edBg := th.Pal.BgControl
	if edBg.A == 0 {
		edBg = th.Pal.BgElevated
	}
	paint.FillShape(gtx.Ops, edBg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1.5}.Op())

	cl := rr.Push(gtx.Ops)
	layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(egtx, func(gtx layout.Context) layout.Dimensions {
		textMacro := op.Record(gtx.Ops)
		paint.ColorOp{Color: th.Pal.TextPrimary}.Add(gtx.Ops)
		textMat := textMacro.Stop()

		selMacro := op.Record(gtx.Ops)
		paint.ColorOp{Color: th.Pal.BgSelection}.Add(gtx.Ops)
		selMat := selMacro.Stop()

		fnt := font.Font{Typeface: font.Typeface("monospace")}
		return ed.Layout(gtx, th.Mat.Shaper, fnt, unit.Sp(12), textMat, selMat)
	})
	cl.Pop()

	return layout.Dimensions{Size: rect.Max}, committed, nextVal
}
