package components

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/icons"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// ExportFormatBar renders ONE crisp segmented format selector and ONE primary
// Signal Orange Export CTA directly from exports.json (Nullpunkt Law 1 & Law 10).
func ExportFormatBar(
	gtx layout.Context,
	th *theme.Theme,
	formats []schema.ExportFormatDef,
	selectedID string,
	clicks []widget.Clickable,
	primaryClk *widget.Clickable,
	onSelect func(string),
	onExport func(schema.ExportFormatDef),
) layout.Dimensions {
	if len(formats) == 0 {
		return layout.Dimensions{}
	}

	activeIdx := -1
	primaryIdx := -1
	labels := make([]string, len(formats))
	for i, f := range formats {
		labels[i] = f.Label
		if f.ID == selectedID {
			activeIdx = i
		}
		if f.Primary && primaryIdx < 0 {
			primaryIdx = i
		}
	}
	if activeIdx < 0 {
		if primaryIdx >= 0 {
			activeIdx = primaryIdx
		} else {
			activeIdx = 0
		}
	}

	selected := formats[activeIdx]
	ctaLabel := "Export " + selected.Label
	if selected.Extension != "" {
		ctaLabel = fmt.Sprintf("Export %s (%s)", selected.Label, selected.Extension)
	}

	barH := gtx.Dp(unit.Dp(32))
	return HRow(gtx, barH, unit.Dp(0),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return SegmentedControl(gtx, th, labels, activeIdx, clicks, SegmentedOpts{}, func(idx int) {
				if idx >= 0 && idx < len(formats) && onSelect != nil {
					onSelect(formats[idx].ID)
				}
			})
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if primaryClk == nil {
				lbl := material.Body2(th.Mat, ctaLabel)
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Weight = font.SemiBold
				lbl.Color = th.Pal.TextPrimary
				return CenteredLabel(gtx, barH, layout.Center, lbl)
			}
			return Button(gtx, th, primaryClk, ctaLabel, ButtonPrimary, ButtonStandard, false, func() {
				if onExport != nil {
					onExport(selected)
				}
			})
		}),
	)
}

// SchemaToolRailState holds persistent Gio interaction state for SchemaToolRail.
// Store it on the owning view struct so clicks persist across frames.
type SchemaToolRailState struct {
	clicks []widget.Clickable
}

func (s *SchemaToolRailState) ensureClicks(n int) {
	if len(s.clicks) < n {
		grown := make([]widget.Clickable, n)
		copy(grown, s.clicks)
		s.clicks = grown
	}
}

// SchemaToolRail renders a 42dp vertical Left Tool Rail directly from
// tool_rail.json using pkg/ui/icons.Draw and floating plain-English hover
// tooltips (Nullpunkt Law 1 & Law 10).
func SchemaToolRail(
	gtx layout.Context,
	th *theme.Theme,
	rail *SchemaToolRailState,
	defs []schema.ToolRailItemDef,
	activeID string,
	onTrigger func(commandID string),
) layout.Dimensions {
	w := gtx.Dp(unit.Dp(42))
	if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < w {
		w = gtx.Constraints.Max.X
	}
	insetPad := gtx.Dp(unit.Dp(4))
	itemH := gtx.Dp(unit.Dp(36))
	sepH := gtx.Dp(unit.Dp(7))
	iconPx := float32(gtx.Dp(unit.Dp(18)))

	if rail != nil {
		rail.ensureClicks(len(defs))
	}

	topIndices := make([]int, 0, len(defs))
	botIndices := make([]int, 0, len(defs))
	for i, d := range defs {
		if d.PinBottom {
			botIndices = append(botIndices, i)
		} else {
			topIndices = append(topIndices, i)
		}
	}

	calcGroupH := func(indices []int) int {
		h := 0
		for pos, idx := range indices {
			if pos > 0 && defs[idx].SeparatorBefore {
				h += sepH
			}
			h += itemH
		}
		return h
	}

	topH := calcGroupH(topIndices)
	botH := calcGroupH(botIndices)
	minNeededH := topH + botH
	if len(topIndices) > 0 && len(botIndices) > 0 {
		minNeededH += sepH
	}

	totalH := gtx.Constraints.Max.Y
	if totalH <= 0 || totalH < minNeededH {
		totalH = minNeededH
	}

	drawSeparator := func(y int) {
		pad := gtx.Dp(unit.Dp(6))
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
			Min: image.Pt(pad, y+sepH/2),
			Max: image.Pt(max(pad+1, w-pad), y+sepH/2+1),
		}.Op())
	}

	drawButton := func(y int, idx int) {
		def := defs[idx]
		var clk *widget.Clickable
		if rail != nil {
			clk = &rail.clicks[idx]
			for clk.Clicked(gtx) {
				if onTrigger != nil {
					onTrigger(def.CommandID)
				}
			}
		}

		isActive := def.ID == activeID || (def.CommandID != "" && def.CommandID == activeID)
		var hovered bool

		off := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints = layout.Exact(image.Pt(w, itemH))

		drawBtn := func(gtx layout.Context) layout.Dimensions {
			hovered, _ = trackHover(gtx, clk)
			rect := image.Rect(0, 0, w, itemH)
			hitW := max(1, w-insetPad*2)
			hitH := min(gtx.Dp(unit.Dp(34)), max(1, itemH-gtx.Dp(unit.Dp(2))))
			btnSz := min(hitW, hitH)
			bx := (w - btnSz) / 2
			by := (itemH - btnSz) / 2
			pillRect := image.Rect(bx, by, bx+btnSz, by+btnSz)
			pillR := clampRadiusPx(gtx.Dp(unit.Dp(12)), btnSz, btnSz)
			pillRR := clip.UniformRRect(pillRect, pillR)
			iconCol := th.Pal.TextSecondary
			switch {
			case isActive:
				accentBg := withAlpha(th.Pal.AccentPrimary, 28)
				if !th.Dark {
					accentBg = withAlpha(th.Pal.AccentPrimary, 36)
				}
				paint.FillShape(gtx.Ops, accentBg, pillRR.Op(gtx.Ops))
				iconCol = th.Pal.SelectionCAD
				if iconCol.A == 0 || !th.Dark {
					iconCol = th.Pal.AccentPrimary
				}
			case hovered:
				paint.FillShape(gtx.Ops, th.Pal.BgHover, pillRR.Op(gtx.Ops))
				iconCol = th.Pal.TextPrimary
			}
			if clk != nil {
				addPointerCursor(gtx, rect)
			}

			if icons.Has(def.Icon) {
				ix := (w - int(iconPx)) / 2
				iy := (itemH - int(iconPx)) / 2
				ioff := op.Offset(image.Pt(ix, iy)).Push(gtx.Ops)
				icons.Draw(gtx.Ops, def.Icon, iconPx, iconCol)
				ioff.Pop()
			} else {
				lbl := material.Body2(th.Mat, def.Label)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				lbl.Color = iconCol
				if isActive {
					lbl.Font.Weight = font.SemiBold
				}
				CenteredLabel(gtx, itemH, layout.Center, lbl)
			}
			return layout.Dimensions{Size: rect.Max}
		}

		if clk != nil {
			clk.Layout(bgtx, drawBtn)
		} else {
			drawBtn(bgtx)
		}

		// Floating plain-English hover tooltip deferred above adjacent canvas.
		if hovered {
			tipText := strings.TrimSpace(def.Tooltip)
			if tipText == "" {
				tipText = def.Label
			}
			if tipText != "" {
				if def.Shortcut != "" {
					tipText = tipText + " (" + def.Shortcut + ")"
				}
				tipMacro := op.Record(gtx.Ops)
				tipOff := op.Offset(image.Pt(w+gtx.Dp(unit.Dp(6)), (itemH-gtx.Dp(unit.Dp(24)))/2)).Push(gtx.Ops)
				drawRailTooltip(gtx, th, tipText)
				tipOff.Pop()
				op.Defer(gtx.Ops, tipMacro.Stop())
			}
		}

		off.Pop()
	}

	curY := 0
	for pos, idx := range topIndices {
		if pos > 0 && defs[idx].SeparatorBefore {
			drawSeparator(curY)
			curY += sepH
		}
		drawButton(curY, idx)
		curY += itemH
	}

	if len(botIndices) > 0 {
		botStartY := max(curY+sepH, totalH-botH)
		if len(topIndices) > 0 {
			drawSeparator(botStartY - sepH)
		}
		y := botStartY
		for pos, idx := range botIndices {
			if pos > 0 && defs[idx].SeparatorBefore {
				drawSeparator(y)
				y += sepH
			}
			drawButton(y, idx)
			y += itemH
		}
	}

	return layout.Dimensions{Size: image.Pt(w, totalH)}
}

func drawRailTooltip(gtx layout.Context, th *theme.Theme, text string) {
	tipH := gtx.Dp(unit.Dp(24))
	tgtx := gtx
	tgtx.Constraints.Min = image.Point{}
	tgtx.Constraints.Max = image.Pt(gtx.Dp(unit.Dp(260)), tipH)

	GlassSurface(tgtx, th, GlassOpts{
		Radius:   unit.Dp(12),
		Elevated: true,
		Padding:  layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)},
	}, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, text)
		lbl.TextSize = unit.Sp(12)
		lbl.MaxLines = 1
		lbl.Color = th.Pal.TextPrimary
		return CenteredLabel(gtx, tipH, layout.W, lbl)
	})
}

// PropStore abstracts domain state access for SchemaInspector so any Nullpunkt
// app can drive its Right Precision Property Inspector purely from inspector.json.
type PropStore interface {
	GetFloat(key string) float64
	SetFloat(key string, val float64)
	GetBool(key string) bool
	SetBool(key string, val bool)
	GetText(key string) string
	Action(key string)
}

// PropEnumStore is an optional extension of PropStore for SchemaInspector rows
// with editor "enum" / "PropEnum" / "select".
type PropEnumStore interface {
	GetEnumOptions(key string) []string
	SetEnum(key string, val string)
}

// SchemaInspectorState holds persistent Gio scroll, collapse, and editor state
// for SchemaInspector. Store it on the owning view struct across frames.
type SchemaInspectorState struct {
	List     widget.List
	Expanded map[string]bool

	catClicks    map[string]*widget.Clickable
	minusClicks  map[string]*widget.Clickable
	plusClicks   map[string]*widget.Clickable
	toggleClicks map[string]*widget.Clickable
	actionClicks map[string]*widget.Clickable
	sliders      map[string]*widget.Float
	enumStates   map[string]*PropEnumState
}

func (s *SchemaInspectorState) initMaps() {
	if s.Expanded == nil {
		s.Expanded = make(map[string]bool)
	}
	if s.catClicks == nil {
		s.catClicks = make(map[string]*widget.Clickable)
	}
	if s.minusClicks == nil {
		s.minusClicks = make(map[string]*widget.Clickable)
	}
	if s.plusClicks == nil {
		s.plusClicks = make(map[string]*widget.Clickable)
	}
	if s.toggleClicks == nil {
		s.toggleClicks = make(map[string]*widget.Clickable)
	}
	if s.actionClicks == nil {
		s.actionClicks = make(map[string]*widget.Clickable)
	}
	if s.sliders == nil {
		s.sliders = make(map[string]*widget.Float)
	}
	if s.enumStates == nil {
		s.enumStates = make(map[string]*PropEnumState)
	}
}

func (s *SchemaInspectorState) isExpanded(title string, defaultExpanded bool) bool {
	s.initMaps()
	v, ok := s.Expanded[title]
	if !ok {
		s.Expanded[title] = defaultExpanded
		return defaultExpanded
	}
	return v
}

func getOrNewClick(m map[string]*widget.Clickable, key string) *widget.Clickable {
	if c, ok := m[key]; ok {
		return c
	}
	c := new(widget.Clickable)
	m[key] = c
	return c
}

func getOrNewFloat(m map[string]*widget.Float, key string) *widget.Float {
	if f, ok := m[key]; ok {
		return f
	}
	f := new(widget.Float)
	m[key] = f
	return f
}

func getOrNewEnum(m map[string]*PropEnumState, key string) *PropEnumState {
	if e, ok := m[key]; ok {
		return e
	}
	e := new(PropEnumState)
	m[key] = e
	return e
}

type inspectorRowItem struct {
	isCategory bool
	cat        schema.PropCategoryDef
	row        schema.PropRowDef
	even       bool
}

// SchemaInspector renders a scrollable, collapsible 2-column Precision Property
// Inspector directly from inspector.json using PropStore.
func SchemaInspector(
	gtx layout.Context,
	th *theme.Theme,
	state *SchemaInspectorState,
	cats []schema.PropCategoryDef,
	store PropStore,
) layout.Dimensions {
	if len(cats) == 0 {
		return layout.Dimensions{}
	}
	if state == nil {
		state = &SchemaInspectorState{}
	}
	state.initMaps()
	state.List.Axis = layout.Vertical

	items := make([]inspectorRowItem, 0, len(cats)*4)
	for _, cat := range cats {
		expanded := state.isExpanded(cat.Title, cat.Expanded)
		items = append(items, inspectorRowItem{
			isCategory: true,
			cat:        cat,
		})
		if expanded {
			for i, r := range cat.Rows {
				items = append(items, inspectorRowItem{
					isCategory: false,
					cat:        cat,
					row:        r,
					even:       i%2 == 1,
				})
			}
		}
	}

	return state.List.Layout(gtx, len(items), func(gtx layout.Context, idx int) layout.Dimensions {
		it := items[idx]
		if it.isCategory {
			title := it.cat.Title
			expanded := state.isExpanded(title, it.cat.Expanded)
			clk := getOrNewClick(state.catClicks, title)
			return PropCategoryHeader(gtx, th, clk, title, expanded, func() {
				state.Expanded[title] = !expanded
			})
		}

		r := it.row
		switch r.Editor {
		case "stepper":
			var val float64
			if store != nil {
				val = store.GetFloat(r.Key)
			}
			valText := formatPropValueForTheme(th, val, r.Unit, r.Step)
			minusClk := getOrNewClick(state.minusClicks, r.Key)
			plusClk := getOrNewClick(state.plusClicks, r.Key)
			return PropRowStepperEditable(gtx, th, r.Label, valText, it.even, minusClk, plusClk,
				val, r.Min, r.Max, val, r.Unit,
				func() {
					if store != nil {
						store.SetFloat(r.Key, clampFloat(val-r.Step, r.Min, r.Max))
					}
				},
				func() {
					if store != nil {
						store.SetFloat(r.Key, clampFloat(val+r.Step, r.Min, r.Max))
					}
				},
				func(next float64) {
					if store != nil {
						store.SetFloat(r.Key, clampFloat(next, r.Min, r.Max))
					}
				},
			)

		case "slider":
			var val float64
			if store != nil {
				val = store.GetFloat(r.Key)
			}
			fl := getOrNewFloat(state.sliders, r.Key)
			valText := formatPropValueForTheme(th, val, r.Unit, r.Step)
			dims, ev := FlyoutSliderRowCoalesced(gtx, th, r.Label, valText, fl, val, r.Min, r.Max)
			if ev.Changed && store != nil {
				next := ev.Value
				if r.Step > 0 {
					next = math.Round(next/r.Step) * r.Step
				}
				store.SetFloat(r.Key, clampFloat(next, r.Min, r.Max))
			}
			return dims

		case "enum", "PropEnum", "select":
			var cur string
			var opts []string
			if store != nil {
				cur = store.GetText(r.Key)
				if es, ok := store.(PropEnumStore); ok {
					opts = es.GetEnumOptions(r.Key)
				}
			}
			if len(opts) == 0 && strings.Contains(r.Unit, ",") {
				for _, part := range strings.Split(r.Unit, ",") {
					if trimmed := strings.TrimSpace(part); trimmed != "" {
						opts = append(opts, trimmed)
					}
				}
			}
			es := getOrNewEnum(state.enumStates, r.Key)
			return PropRowEnum(gtx, th, es, r.Label, cur, opts, it.even, func(selected string) {
				if store == nil {
					return
				}
				if enumStore, ok := store.(PropEnumStore); ok {
					enumStore.SetEnum(r.Key, selected)
					return
				}
				store.Action(r.Key + ":" + selected)
			})

		case "toggle":
			var b bool
			if store != nil {
				b = store.GetBool(r.Key)
			}
			clk := getOrNewClick(state.toggleClicks, r.Key)
			return PropRowToggle(gtx, th, r.Label, b, it.even, clk, func() {
				if store != nil {
					store.SetBool(r.Key, !b)
				}
			})

		case "action":
			btnText := r.Label
			if store != nil {
				if custom := strings.TrimSpace(store.GetText(r.Key)); custom != "" {
					btnText = custom
				}
			}
			clk := getOrNewClick(state.actionClicks, r.Key)
			rowH := gtx.Dp(unit.Dp(28))
			return propRowFrame(gtx, th, rowH, r.Label, it.even, func(gtx layout.Context) layout.Dimensions {
				return HRow(gtx, rowH, unit.Dp(6),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return ActionButton(gtx, th, clk, btnText, false, color.NRGBA{}, func() {
							if store != nil {
								store.Action(r.Key)
							}
						})
					}),
				)
			})

		default:
			var txt string
			if store != nil {
				txt = store.GetText(r.Key)
			}
			txt = formatReadonlyWithUnit(th, txt, r.Unit)
			return PropRowText(gtx, th, r.Label, txt, it.even)
		}
	})
}

func clampFloat(v, minV, maxV float64) float64 {
	if minV <= maxV {
		if v < minV {
			return minV
		}
		if v > maxV {
			return maxV
		}
	}
	return v
}
