package components

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

// UnitQuantity identifies a physical quantity whose display unit adapts to
// theme.Theme.Units (SI, Aviation, or Imperial). All internal values are SI
// (m, kg, m/s, m, N, rad).
type UnitQuantity uint8

const (
	QuantityLength   UnitQuantity = iota // SI: m, Aviation: ft, Imperial: ft
	QuantityMass                         // SI: kg, Aviation: lb, Imperial: lb
	QuantitySpeed                        // SI: m/s, Aviation: kt, Imperial: ft/s
	QuantityAltitude                     // SI: m, Aviation: ft, Imperial: ft
	QuantityForce                        // SI: N, Aviation: lbf, Imperial: lbf
	QuantityAngle                        // SI: rad, Aviation: deg, Imperial: deg
)

func unitSystemOf(th *theme.Theme) units.UnitSystem {
	if th == nil {
		return units.SystemSI
	}
	return th.Units
}

// UnitSuffix returns the display unit suffix for quantity q under sys.
func UnitSuffix(sys units.UnitSystem, q UnitQuantity) string {
	switch q {
	case QuantityLength, QuantityAltitude:
		switch sys {
		case units.SystemAviation, units.SystemImperial:
			return "ft"
		default:
			return "m"
		}
	case QuantityMass:
		switch sys {
		case units.SystemAviation, units.SystemImperial:
			return "lb"
		default:
			return "kg"
		}
	case QuantitySpeed:
		switch sys {
		case units.SystemAviation:
			return "kt"
		case units.SystemImperial:
			return "ft/s"
		default:
			return "m/s"
		}
	case QuantityForce:
		switch sys {
		case units.SystemAviation, units.SystemImperial:
			return "lbf"
		default:
			return "N"
		}
	case QuantityAngle:
		switch sys {
		case units.SystemAviation, units.SystemImperial:
			return "deg"
		default:
			return "rad"
		}
	default:
		return ""
	}
}

// FromSI converts an SI value of quantity q into the active display unit system.
// Non-finite inputs (NaN, +/-Inf) return 0.
func FromSI(sys units.UnitSystem, q UnitQuantity, siVal float64) float64 {
	if math.IsNaN(siVal) || math.IsInf(siVal, 0) {
		return 0
	}
	switch q {
	case QuantityLength, QuantityAltitude:
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.MetersToFeet(siVal)
		}
		return siVal
	case QuantityMass:
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.KgToLbm(siVal)
		}
		return siVal
	case QuantitySpeed:
		switch sys {
		case units.SystemAviation:
			return units.MPSToKnots(siVal)
		case units.SystemImperial:
			return units.MPSToFPS(siVal)
		default:
			return siVal
		}
	case QuantityForce:
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.NewtonsToLbf(siVal)
		}
		return siVal
	case QuantityAngle:
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.RadToDeg(siVal)
		}
		return siVal
	default:
		return siVal
	}
}

// ToSI converts a display-unit value of quantity q under sys back into SI.
// Non-finite inputs (NaN, +/-Inf) return 0.
func ToSI(sys units.UnitSystem, q UnitQuantity, displayVal float64) float64 {
	if math.IsNaN(displayVal) || math.IsInf(displayVal, 0) {
		return 0
	}
	switch q {
	case QuantityLength, QuantityAltitude:
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.FeetToMeters(displayVal)
		}
		return displayVal
	case QuantityMass:
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.LbmToKg(displayVal)
		}
		return displayVal
	case QuantitySpeed:
		switch sys {
		case units.SystemAviation:
			return units.KnotsToMPS(displayVal)
		case units.SystemImperial:
			return units.FPSToMPS(displayVal)
		default:
			return displayVal
		}
	case QuantityForce:
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.LbfToNewtons(displayVal)
		}
		return displayVal
	case QuantityAngle:
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.DegToRad(displayVal)
		}
		return displayVal
	default:
		return displayVal
	}
}

// FormatUnitValue formats an SI scalar for quantity q under sys with the given
// decimal precision. Non-finite inputs render as "-- <unit>".
func FormatUnitValue(sys units.UnitSystem, q UnitQuantity, siVal float64, decimals int) string {
	suf := UnitSuffix(sys, q)
	if math.IsNaN(siVal) || math.IsInf(siVal, 0) {
		if suf == "" {
			return "--"
		}
		return "-- " + suf
	}
	if decimals < 0 {
		decimals = 0
	} else if decimals > 6 {
		decimals = 6
	}
	disp := FromSI(sys, q, siVal)
	if math.IsNaN(disp) || math.IsInf(disp, 0) {
		if suf == "" {
			return "--"
		}
		return "-- " + suf
	}
	if suf == "" {
		return fmt.Sprintf("%.*f", decimals, disp)
	}
	return fmt.Sprintf("%.*f %s", decimals, disp, suf)
}

// FormatLength formats an SI length in meters using th.Units.
func FormatLength(th *theme.Theme, meters float64) string {
	return FormatUnitValue(unitSystemOf(th), QuantityLength, meters, 2)
}

// FormatMass formats an SI mass in kilograms using th.Units.
func FormatMass(th *theme.Theme, kg float64) string {
	return FormatUnitValue(unitSystemOf(th), QuantityMass, kg, 1)
}

// FormatSpeed formats an SI speed in m/s using th.Units.
func FormatSpeed(th *theme.Theme, mps float64) string {
	return FormatUnitValue(unitSystemOf(th), QuantitySpeed, mps, 1)
}

// FormatAltitude formats an SI altitude in meters using th.Units.
func FormatAltitude(th *theme.Theme, meters float64) string {
	return FormatUnitValue(unitSystemOf(th), QuantityAltitude, meters, 0)
}

// FormatForce formats an SI force in newtons using th.Units.
func FormatForce(th *theme.Theme, newtons float64) string {
	return FormatUnitValue(unitSystemOf(th), QuantityForce, newtons, 1)
}

// FormatAngle formats an SI angle in radians using th.Units (rad in SI, deg in Aviation/Imperial).
func FormatAngle(th *theme.Theme, rad float64) string {
	sys := unitSystemOf(th)
	dec := 2
	if sys == units.SystemAviation || sys == units.SystemImperial {
		dec = 1
	}
	return FormatUnitValue(sys, QuantityAngle, rad, dec)
}

// UnitSliderRow renders a unit-aware industrial slider row whose readout and
// inline numeric entry automatically adapt to th.Units while keeping curSI,
// minSI, maxSI, and SliderEvent.Value strictly in SI.
func UnitSliderRow(
	gtx layout.Context,
	th *theme.Theme,
	label string,
	q UnitQuantity,
	decimals int,
	fl *widget.Float,
	curSI, minSI, maxSI float64,
) (layout.Dimensions, SliderEvent) {
	sys := unitSystemOf(th)
	formatted := FormatUnitValue(sys, q, curSI, decimals)
	if q == QuantityAngle && sys != units.SystemSI {
		dims, ev := SliderRow(
			gtx, th, label, formatted, fl,
			FromSI(sys, q, curSI),
			FromSI(sys, q, minSI),
			FromSI(sys, q, maxSI),
		)
		ev.Value = ToSI(sys, q, ev.Value)
		return dims, ev
	}
	return SliderRow(gtx, th, label, formatted, fl, curSI, minSI, maxSI)
}
