// Package theme implements Nullpunkt's Precision Dark & Technical Daylight
// engineering themes, embedded typography, and live SI/Aviation/Imperial unit
// formatting and expression parsing.
package theme

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	"github.com/NullPunktsystems/santokki/font/gofont"
	"github.com/NullPunktsystems/santokki/text"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

// Palette holds exact Pure Black + Liquid Glass and Technical Daylight color tokens (WCAG AA+ contrast).
type Palette struct {
	BgWindow       color.NRGBA
	BgCanvas       color.NRGBA
	BgPanel        color.NRGBA
	BgElevated     color.NRGBA
	BgCardInset    color.NRGBA
	BgControl      color.NRGBA
	BgHeader       color.NRGBA
	BgHover        color.NRGBA
	BgActive       color.NRGBA
	BgSelection    color.NRGBA
	BgRowAlt       color.NRGBA
	BgCategory     color.NRGBA
	BorderSubtle   color.NRGBA
	BorderStrong   color.NRGBA
	TextPrimary    color.NRGBA
	TextSecondary  color.NRGBA
	TextMuted      color.NRGBA
	AccentPrimary  color.NRGBA
	SelectionCAD   color.NRGBA
	StatusNominal  color.NRGBA
	StatusCaution  color.NRGBA
	StatusCritical color.NRGBA
	AIGhostAccent  color.NRGBA
	AxisX          color.NRGBA
	AxisY          color.NRGBA
	AxisZ          color.NRGBA

	// Specular Liquid Glass tokens
	GlassFill           color.NRGBA
	GlassFillClear      color.NRGBA
	GlassFillElevated   color.NRGBA
	GlassRimTop         color.NRGBA
	GlassRimSide        color.NRGBA
	GlassRimBottom      color.NRGBA
	GlassInnerHighlight color.NRGBA
	GlassShadow         color.NRGBA
}

// PrecisionDark returns the Smoked Frosted Graphite + Pure OLED Black dark palette:
// #000000 window/canvas, smoked translucent glass islands, tonal controls, and #FF6B2B signal accent.
func PrecisionDark() Palette {
	return Palette{
		BgWindow:       hex(0x000000),
		BgCanvas:       hex(0x000000),
		BgPanel:        hexA(0x12141B, 0x8A),
		BgElevated:     hexA(0x2A2D38, 0xC8),
		BgCardInset:    color.NRGBA{R: 52, G: 56, B: 68, A: 55},
		BgControl:      color.NRGBA{R: 60, G: 65, B: 78, A: 72},
		BgHeader:       hexA(0x12141B, 0x8A),
		BgHover:        color.NRGBA{R: 255, G: 255, B: 255, A: 20},
		BgActive:       color.NRGBA{R: 255, G: 255, B: 255, A: 36},
		BgSelection:    color.NRGBA{R: 255, G: 255, B: 255, A: 36},
		BgRowAlt:       color.NRGBA{R: 40, G: 44, B: 54, A: 48},
		BgCategory:     color.NRGBA{R: 52, G: 56, B: 68, A: 55},
		BorderSubtle:   color.NRGBA{R: 255, G: 255, B: 255, A: 18},
		BorderStrong:   color.NRGBA{R: 255, G: 255, B: 255, A: 41},
		TextPrimary:    hex(0xF5F7FA),
		TextSecondary:  hex(0xC8CDD8),
		TextMuted:      hex(0x8E95A5),
		AccentPrimary:  hex(0xFF6B2B),
		SelectionCAD:   hex(0xFF8552),
		StatusNominal:  hex(0x3DA86A),
		StatusCaution:  hex(0xD99B38),
		StatusCritical: hex(0xD45858),
		AIGhostAccent:  hex(0x8B95A5),
		AxisX:          hex(0xD95B5B),
		AxisY:          hex(0x4CA86B),
		AxisZ:          hex(0x5288CC),

		GlassFill:           color.NRGBA{R: 18, G: 20, B: 27, A: 138},
		GlassFillClear:      color.NRGBA{R: 18, G: 21, B: 28, A: 107},
		GlassFillElevated:   hexA(0x2C303D, 0xC8),
		GlassRimTop:         color.NRGBA{R: 255, G: 255, B: 255, A: 24},
		GlassRimSide:        color.NRGBA{R: 255, G: 255, B: 255, A: 7},
		GlassRimBottom:      color.NRGBA{R: 255, G: 255, B: 255, A: 4},
		GlassInnerHighlight: color.NRGBA{R: 255, G: 255, B: 255, A: 8},
		GlassShadow:         color.NRGBA{R: 0, G: 0, B: 0, A: 153},
	}
}

// TechnicalDaylight returns the crisp warm drafting-vellum frosted light glass palette
// (#F2F1EC vellum canvas, frosted white glass surfaces, #B84316 accent, and high-contrast ink typography).
func TechnicalDaylight() Palette {
	return Palette{
		BgWindow:       hex(0xF2F1EC),
		BgCanvas:       hex(0xF2F1EC),
		BgPanel:        color.NRGBA{R: 248, G: 250, B: 255, A: 199},
		BgElevated:     color.NRGBA{R: 255, G: 255, B: 255, A: 224},
		BgCardInset:    color.NRGBA{R: 17, G: 19, B: 21, A: 12},
		BgControl:      color.NRGBA{R: 17, G: 19, B: 21, A: 18},
		BgHeader:       hexA(0xECEAE2, 0xE0),
		BgHover:        color.NRGBA{R: 0, G: 0, B: 0, A: 13},
		BgActive:       color.NRGBA{R: 0, G: 0, B: 0, A: 20},
		BgSelection:    color.NRGBA{R: 0, G: 0, B: 0, A: 20},
		BgRowAlt:       hexA(0xF7F6F1, 0xE0),
		BgCategory:     hexA(0xE5E3DB, 0xE0),
		BorderSubtle:   hex(0xC9C5BC),
		BorderStrong:   hex(0x948F85),
		TextPrimary:    hex(0x111315),
		TextSecondary:  hex(0x3B4048),
		TextMuted:      hex(0x5E646E),
		AccentPrimary:  hex(0xB84316),
		SelectionCAD:   hex(0xD95D2B),
		StatusNominal:  hex(0x15803D),
		StatusCaution:  hex(0xB45309),
		StatusCritical: hex(0xC92A2A),
		AIGhostAccent:  hex(0x475569),
		AxisX:          hex(0xC92A2A),
		AxisY:          hex(0x16A34A),
		AxisZ:          hex(0x2563EB),

		GlassFill:           color.NRGBA{R: 248, G: 250, B: 255, A: 184},
		GlassFillClear:      color.NRGBA{R: 248, G: 250, B: 255, A: 148},
		GlassFillElevated:   color.NRGBA{R: 255, G: 255, B: 255, A: 224},
		GlassRimTop:         color.NRGBA{R: 255, G: 255, B: 255, A: 242},
		GlassRimSide:        color.NRGBA{R: 17, G: 19, B: 21, A: 23},
		GlassRimBottom:      color.NRGBA{R: 17, G: 19, B: 21, A: 36},
		GlassInnerHighlight: color.NRGBA{R: 255, G: 255, B: 255, A: 179},
		GlassShadow:         color.NRGBA{R: 17, G: 19, B: 21, A: 41},
	}
}

func hex(v uint32) color.NRGBA {
	return hexA(v, 0xFF)
}

func hexA(v uint32, a uint8) color.NRGBA {
	return color.NRGBA{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
		A: a,
	}
}

// Theme wraps Gio's base text shaper/theme with Nullpunkt's palette, semantic corner radii, and unit profile.
type Theme struct {
	Mat   *material.Theme
	Pal   Palette
	Dark  bool
	Units units.UnitSystem

	RadiusPill       unit.Dp
	RadiusDock       unit.Dp
	RadiusCard       unit.Dp
	RadiusButton     unit.Dp
	RadiusInput      unit.Dp
	RadiusRow        unit.Dp
	RadiusCADPanel   unit.Dp
	RadiusCADControl unit.Dp
	IndicatorBarDp   unit.Dp
}

// New constructs the default Precision Dark SI engineering theme.
func New() *Theme {
	mt := material.NewTheme()
	mt.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	mt.TextSize = unit.Sp(12)
	mt.FingerSize = unit.Dp(24)
	t := &Theme{
		Mat:              mt,
		Pal:              PrecisionDark(),
		Dark:             true,
		Units:            units.SystemSI,
		RadiusPill:       unit.Dp(999),
		RadiusDock:       unit.Dp(16),
		RadiusCard:       unit.Dp(10),
		RadiusButton:     unit.Dp(10),
		RadiusInput:      unit.Dp(10),
		RadiusRow:        unit.Dp(10),
		RadiusCADPanel:   unit.Dp(16),
		RadiusCADControl: unit.Dp(10),
		IndicatorBarDp:   unit.Dp(2),
	}
	t.syncMaterial()
	return t
}

// ToggleTheme switches between Precision Dark and Technical Daylight.
func (t *Theme) ToggleTheme() {
	t.Dark = !t.Dark
	if t.Dark {
		t.Pal = PrecisionDark()
	} else {
		t.Pal = TechnicalDaylight()
	}
	t.syncMaterial()
}

// CycleUnits cycles SI -> Aviation -> Imperial.
func (t *Theme) CycleUnits() {
	switch t.Units {
	case units.SystemSI:
		t.Units = units.SystemAviation
	case units.SystemAviation:
		t.Units = units.SystemImperial
	default:
		t.Units = units.SystemSI
	}
}

func (t *Theme) syncMaterial() {
	t.Mat.Bg = t.Pal.BgPanel
	t.Mat.Fg = t.Pal.TextPrimary
	t.Mat.ContrastBg = t.Pal.AccentPrimary
	if t.Dark {
		t.Mat.ContrastFg = hex(0x111213)
	} else {
		t.Mat.ContrastFg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
}

// FormatLength formats an SI meter value in the active display unit system.
func (t *Theme) FormatLength(meters float64) string {
	switch t.Units {
	case units.SystemAviation, units.SystemImperial:
		return fmt.Sprintf("%.3f ft", units.MetersToFeet(meters))
	default:
		return fmt.Sprintf("%.3f m", meters)
	}
}

// FormatSpeed formats an SI m/s value in the active display unit system.
func (t *Theme) FormatSpeed(mps float64) string {
	switch t.Units {
	case units.SystemAviation:
		return fmt.Sprintf("%.1f kt", units.MPSToKnots(mps))
	case units.SystemImperial:
		return fmt.Sprintf("%.1f ft/s", units.MPSToFPS(mps))
	default:
		return fmt.Sprintf("%.1f m/s", mps)
	}
}

// FormatMass formats an SI kilogram value in the active display unit system.
func (t *Theme) FormatMass(kg float64) string {
	switch t.Units {
	case units.SystemAviation, units.SystemImperial:
		return fmt.Sprintf("%.1f lbm", kg/units.KilogramsPerPoundMass)
	default:
		return fmt.Sprintf("%.1f kg", kg)
	}
}

// ParseLengthSI parses a unit-annotated length string (e.g. "12.5 ft", "420 mm", "250mm", "3.2 m") into SI meters.
func ParseLengthSI(expr string) (float64, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) == 0 {
		return 0, fmt.Errorf("empty length expression")
	}
	if len(fields) > 2 {
		return 0, fmt.Errorf("unexpected trailing tokens in length expression %q", expr)
	}
	numStr := fields[0]
	unitStr := ""
	if len(fields) == 2 {
		unitStr = fields[1]
	}
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil && len(fields) == 1 {
		cut := len(numStr)
		for cut > 0 {
			c := numStr[cut-1]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				cut--
			} else {
				break
			}
		}
		if cut > 0 && cut < len(numStr) {
			if parsed, pErr := strconv.ParseFloat(numStr[:cut], 64); pErr == nil {
				val = parsed
				unitStr = numStr[cut:]
				err = nil
			}
		}
	}
	if err != nil {
		return 0, err
	}
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("non-finite length value in %q", expr)
	}
	if unitStr == "" {
		return val, nil
	}
	var meters float64
	switch strings.ToLower(unitStr) {
	case "m", "meter", "meters":
		meters = val
	case "mm":
		meters = units.MillimetersToMeters(val)
	case "ft", "feet":
		meters = units.FeetToMeters(val)
	case "in", "inch", "inches":
		meters = units.InchesToMeters(val)
	case "nm":
		meters = units.NauticalMilesToMeters(val)
	default:
		return 0, fmt.Errorf("unknown length unit %q", unitStr)
	}
	if math.IsNaN(meters) || math.IsInf(meters, 0) {
		return 0, fmt.Errorf("length overflow in %q", expr)
	}
	return meters, nil
}

// SnapPx converts dp to an exact integer physical pixel distance at fractional
// HiDPI scales (125%, 150%, 175%, 200%) via Santokki's NaN-safe unit.Metric.SnapPx.
func (t *Theme) SnapPx(m unit.Metric, dp unit.Dp) int {
	return m.SnapPx(dp)
}

// HairlinePx returns the crisp 1-physical-pixel border/divider width at any
// fractional HiDPI scale via Santokki's unit.Metric.HairlinePx.
func (t *Theme) HairlinePx(m unit.Metric) int {
	return m.HairlinePx()
}

// BorderPx returns the theme's standard hairline border thickness snapped to
// exact physical pixels (at least 1px).
func (t *Theme) BorderPx(m unit.Metric) int {
	return m.HairlinePx()
}

// IndicatorBarPx returns the snapped physical pixel thickness (at least 2px)
// for crisp Industrial CAD active top/bottom tab and segment indicator bars.
func (t *Theme) IndicatorBarPx(m unit.Metric) int {
	dp := t.IndicatorBarDp
	if dp <= 0 {
		dp = unit.Dp(2)
	}
	return max(2, m.SnapPx(dp))
}
