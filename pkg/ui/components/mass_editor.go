package components

import (
	"fmt"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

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
		return func(gtx layout.Context) layout.Dimensions {
			fl := hooks.Slider(key)
			dims, ev := PropRowSliderCoalesced(gtx, th, label, valText, alt, fl, cur, minV, maxV)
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
			return CompactActionButton(gtx, th, hooks.Click("mass_add_item"), "+ Add Mass Item", false, th.Pal.AccentPrimary, func() {
				if hooks.OnAdd != nil {
					hooks.OnAdd()
				}
			})
		})
	})

	for i, item := range items {
		idx := i
		it := item
		key := fmt.Sprintf("mi_%d_%s", idx, strings.ReplaceAll(it.ID, " ", "_"))
		maxKg := 50.0
		if it.DryMassKg > 25.0 {
			maxKg = it.DryMassKg * 2.0
		}
		maxFuelKg := 50.0
		if it.FuelMassKg > 25.0 {
			maxFuelKg = it.FuelMassKg * 2.0
		}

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
							return PropRowText(gtx, th, it.Name, fmt.Sprintf("%.2f kg", it.DryMassKg+it.FuelMassKg), false)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return CompactActionButton(gtx, th, hooks.Click(key+"_del"), "Delete", false, th.Pal.StatusCritical, func() {
								if hooks.OnDelete != nil {
									hooks.OnDelete(idx)
								}
							})
						}),
					)
				})
			},
			makeSliderRow(key+"_dry", "Dry Mass (kg)", fmt.Sprintf("%.2f kg", it.DryMassKg), it.DryMassKg, 0.0, maxKg, true, func(v float64, commit bool) {
				next := it
				next.DryMassKg = v
				dispatch(next, commit)
			}),
			makeSliderRow(key+"_fuel", "Fuel / Wet (kg)", fmt.Sprintf("%.2f kg", it.FuelMassKg), it.FuelMassKg, 0.0, maxFuelKg, false, func(v float64, commit bool) {
				next := it
				next.FuelMassKg = v
				dispatch(next, commit)
			}),
			makeSliderRow(key+"_cgx", "CG X (m)", fmt.Sprintf("%+.2f m", it.CGCAD.X), it.CGCAD.X, -5.0, 25.0, true, func(v float64, commit bool) {
				next := it
				next.CGCAD.X = v
				dispatch(next, commit)
			}),
			makeSliderRow(key+"_cgy", "CG Y (m)", fmt.Sprintf("%+.2f m", it.CGCAD.Y), it.CGCAD.Y, -10.0, 10.0, false, func(v float64, commit bool) {
				next := it
				next.CGCAD.Y = v
				dispatch(next, commit)
			}),
			makeSliderRow(key+"_cgz", "CG Z (m)", fmt.Sprintf("%+.2f m", it.CGCAD.Z), it.CGCAD.Z, -5.0, 5.0, true, func(v float64, commit bool) {
				next := it
				next.CGCAD.Z = v
				dispatch(next, commit)
			}),
		)
	}
	return rows
}
