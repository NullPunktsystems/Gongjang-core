package app

import (
	"fmt"
	"image/color"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ext"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// gioPanelBuilder translates backend-agnostic ext.PanelBuilder calls into
// Gongjang Core's machined Go + Gio industrial widgets so domain plugins
// never need to import gioui.org to build consistent inspector/explorer panels.
type gioPanelBuilder struct {
	th       *theme.Theme
	sliders  map[string]*widget.Float
	toggles  map[string]*widget.Clickable
	actions  map[string]*widget.Clickable
	children []layout.FlexChild
}

var _ ext.PanelBuilder = (*gioPanelBuilder)(nil)

func newGioPanelBuilder(th *theme.Theme, sliders map[string]*widget.Float, toggles, actions map[string]*widget.Clickable) *gioPanelBuilder {
	return &gioPanelBuilder{th: th, sliders: sliders, toggles: toggles, actions: actions}
}

func (b *gioPanelBuilder) Section(title string) {
	b.children = append(b.children,
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(b.th.Mat, title)
			lbl.Color = b.th.Pal.TextPrimary
			lbl.TextSize = unit.Sp(12)
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
	)
}

func (b *gioPanelBuilder) Metric(label, value string, nominal bool) {
	valCol := b.th.Pal.StatusNominal
	if !nominal {
		valCol = b.th.Pal.StatusCaution
	}
	b.children = append(b.children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Caption(b.th.Mat, label)
					l.Color = b.th.Pal.TextSecondary
					l.TextSize = unit.Sp(11)
					return l.Layout(gtx)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					v := material.Caption(b.th.Mat, value)
					v.Color = valCol
					v.TextSize = unit.Sp(11)
					return v.Layout(gtx)
				}),
			)
		})
	}))
}

func (b *gioPanelBuilder) Slider(id, label string, value, minVal, maxVal float64, unitLabel string, onChange func(float64)) {
	fl, ok := b.sliders[id]
	if !ok {
		fl = &widget.Float{}
		b.sliders[id] = fl
	}
	components.SetSliderNorm(fl, value, minVal, maxVal)
	valTxt := fmt.Sprintf("%.2f %s", value, unitLabel)
	b.children = append(b.children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		d, ev := components.FlyoutSliderRowCoalesced(gtx, b.th, label, valTxt, fl, value, minVal, maxVal)
		if ev.Changed && onChange != nil {
			onChange(ev.Value)
		}
		return d
	}))
}

func (b *gioPanelBuilder) Toggle(id, label string, value bool, onChange func(bool)) {
	clk, ok := b.toggles[id]
	if !ok {
		clk = &widget.Clickable{}
		b.toggles[id] = clk
	}
	b.children = append(b.children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			state := "OFF"
			if value {
				state = "ON"
			}
			return components.ActionButton(gtx, b.th, clk, fmt.Sprintf("%s: %s", label, state), value, color.NRGBA{}, func() {
				if onChange != nil {
					onChange(!value)
				}
			})
		})
	}))
}

func (b *gioPanelBuilder) Action(id, label string, primary bool, onClick func()) {
	clk, ok := b.actions[id]
	if !ok {
		clk = &widget.Clickable{}
		b.actions[id] = clk
	}
	b.children = append(b.children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return components.ActionButton(gtx, b.th, clk, label, primary, color.NRGBA{}, onClick)
		})
	}))
}

func (b *gioPanelBuilder) layout(gtx layout.Context) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, b.children...)
	})
}
