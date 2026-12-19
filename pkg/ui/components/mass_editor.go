package components

import (
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// DiscreteMassEntry describes one editable lumped-mass row in a CAD property
// inspector (dry mass, optional consumable fuel/wet mass, and 3D CG position).
type DiscreteMassEntry struct {
	ID         string
	Name       string
	DryMassKg  float64
	FuelMassKg float64
	CGCAD      math3d.Vec3
}

// DiscreteMassHooks connects BuildDiscreteMassRows to caller-managed state and
// persistent Gio widget pools.
type DiscreteMassHooks struct {
	OnAdd     func()
	OnDelete  func(idx int)
	OnPreview func(idx int, next DiscreteMassEntry)
	OnUpdate  func(idx int, next DiscreteMassEntry)
	Click     func(key string) *widget.Clickable
	Slider    func(key string) *widget.Float
}

// BuildDiscreteMassRows builds reusable Industrial CAD property-grid rows for
// adding, deleting, and adjusting discrete dry/wet mass items and 3D CG coords.
func BuildDiscreteMassRows(th *theme.Theme, items []DiscreteMassEntry, hooks DiscreteMassHooks) []func(layout.Context) layout.Dimensions {
	if th == nil || hooks.Click == nil || hooks.Slider == nil {
		return nil
	}

	makeSliderRow := func(key, label, valText string, cur, minV, maxV float64, alt bool, apply func(float64, bool)) func(layout.Context) layout.Dimensions {
		_ = alt
		return func(gtx layout.Context) layout.Dimensions {
			fl := hooks.Slider(key)
			dims, ev := FlyoutSliderRowCoalesced(gtx, th, label, valText, fl, cur, minV, maxV)
			if apply != nil {
				if ev.DragEnd {
					apply(ev.Value, true)
				} else if ev.Changed {
					apply(ev.Value, false)
				}
			}
			return dims
		}
	}

	rows := make([]func(layout.Context) layout.Dimensions, 0, 1+len(items)*6)
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return Button(gtx, th, hooks.Click("mass_add_item"), "+ Add Mass Item", ButtonSecondary, ButtonCompact, false, func() {
				if hooks.OnAdd != nil {
					hooks.OnAdd()
				}
			})
		})
	})

	massUnit := massUnitSuffix(th)
	lenUnit := lengthUnitSuffix(th)

	dynamicMassMax := func(cur float64) float64 {
		switch {
		case cur > 25.0:
			return cur * 2.0
		case cur > 0 && cur < 2.0:
			return math.Max(5.0, cur*2.5)
		default:
			return 50.0
		}
	}
	dynamicCGBounds := func(cur, baseLo, baseHi float64) (float64, float64) {
		lo, hi := baseLo, baseHi
		if cur < lo {
			lo = cur - math.Max(10.0, math.Abs(cur)*0.5)
		}
		if cur > hi {
			hi = cur + math.Max(10.0, math.Abs(cur)*0.5)
		}
		return lo, hi
	}

	for i, item := range items {
		idx := i
		it := item
		key := fmt.Sprintf("mi_%d_%s", idx, strings.ReplaceAll(it.ID, " ", "_"))
		maxKg := dynamicMassMax(it.DryMassKg)
		maxFuelKg := dynamicMassMax(it.FuelMassKg)
		cgXLo, cgXHi := dynamicCGBounds(it.CGCAD.X, -20.0, 100.0)
		cgYLo, cgYHi := dynamicCGBounds(it.CGCAD.Y, -50.0, 50.0)
		cgZLo, cgZHi := dynamicCGBounds(it.CGCAD.Z, -20.0, 20.0)

		dispatch := func(next DiscreteMassEntry, commit bool) {
			if commit {
				if hooks.OnUpdate != nil {
					hooks.OnUpdate(idx, next)
				}
				return
			}
			if hooks.OnPreview != nil {
				hooks.OnPreview(idx, next)
			} else if hooks.OnUpdate != nil {
				hooks.OnUpdate(idx, next)
			}
		}

		rows = append(rows,
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceBetween, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return PropRowText(gtx, th, it.Name, FormatMassDisplay(th, it.DryMassKg+it.FuelMassKg), false)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return Button(gtx, th, hooks.Click(key+"_del"), "Delete", ButtonDanger, ButtonCompact, false, func() {
								if hooks.OnDelete != nil {
									hooks.OnDelete(idx)
								}
							})
						}),
					)
				})
			},
			makeSliderRow(key+"_dry", fmt.Sprintf("Dry Mass (%s)", massUnit), FormatMassDisplay(th, it.DryMassKg), it.DryMassKg, 0.0, maxKg, true, func(v float64, commit bool) {
				next := it
				next.DryMassKg = v
				dispatch(next, commit)
			}),
			makeSliderRow(key+"_fuel", fmt.Sprintf("Fuel / Wet (%s)", massUnit), FormatMassDisplay(th, it.FuelMassKg), it.FuelMassKg, 0.0, maxFuelKg, false, func(v float64, commit bool) {
				next := it
				next.FuelMassKg = v
				dispatch(next, commit)
			}),
			makeSliderRow(key+"_cgx", fmt.Sprintf("CG X (%s)", lenUnit), FormatLengthSignedDisplay(th, it.CGCAD.X), it.CGCAD.X, cgXLo, cgXHi, true, func(v float64, commit bool) {
				next := it
				next.CGCAD.X = v
				dispatch(next, commit)
			}),
			makeSliderRow(key+"_cgy", fmt.Sprintf("CG Y (%s)", lenUnit), FormatLengthSignedDisplay(th, it.CGCAD.Y), it.CGCAD.Y, cgYLo, cgYHi, false, func(v float64, commit bool) {
				next := it
				next.CGCAD.Y = v
				dispatch(next, commit)
			}),
			makeSliderRow(key+"_cgz", fmt.Sprintf("CG Z (%s)", lenUnit), FormatLengthSignedDisplay(th, it.CGCAD.Z), it.CGCAD.Z, cgZLo, cgZHi, true, func(v float64, commit bool) {
				next := it
				next.CGCAD.Z = v
				dispatch(next, commit)
			}),
		)
	}
	return rows
}
