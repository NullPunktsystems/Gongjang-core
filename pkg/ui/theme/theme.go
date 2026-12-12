// Package theme implements Aperture's Precision Dark & Technical Daylight
// engineering themes, embedded typography, and live SI/Aviation/Imperial unit
// formatting and expression parsing.
package theme

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	"gioui.org/font/gofont"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

// Palette holds exact industrial CAD/CAE color tokens (WCAG AA+ contrast).
type Palette struct {
	BgCanvas       color.NRGBA
	BgPanel        color.NRGBA
	BgElevated     color.NRGBA
	BgHeader       color.NRGBA
	BgHover        color.NRGBA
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
}

// PrecisionDark returns the default crisp anodized-graphite industrial CAD palette
// (matching Ingenium's Precision Dark system: #131415 canvas, #1A1C1E panels, #E86F3A signal accent,
// high-contrast typography, and neutral machined selection surfaces with zero muddy color washes).
func PrecisionDark() Palette {
	return Palette{
		BgCanvas:       hex(0x131415),
		BgPanel:        hex(0x1A1C1E),
		BgElevated:     hex(0x222528),
		BgHeader:       hex(0x16181A),
		BgHover:        hex(0x2A2E33),
		BgSelection:    hex(0x25282D),
		BgRowAlt:       hex(0x1E2023),
		BgCategory:     hex(0x202326),
		BorderSubtle:   hex(0x2F343A),
		BorderStrong:   hex(0x4A515B),
		TextPrimary:    hex(0xF2F4F7),
		TextSecondary:  hex(0xBDC4CE),
		TextMuted:      hex(0x8F97A3),
		AccentPrimary:  hex(0xE86F3A),
		SelectionCAD:   hex(0xF08A5D),
		StatusNominal:  hex(0x3DA86A),
		StatusCaution:  hex(0xD99B38),
		StatusCritical: hex(0xD45858),
		AIGhostAccent:  hex(0x8B95A5),
		AxisX:          hex(0xD95B5B),
		AxisY:          hex(0x4CA86B),
		AxisZ:          hex(0x5288CC),
	}
}

// TechnicalDaylight returns the crisp warm drafting-vellum industrial CAD palette
// (matching Ingenium's Technical Daylight system: #F2F1EC vellum, #FFFFFF surfaces, #B84316 accent,
// high-contrast ink typography, and neutral machined selection surfaces).
func TechnicalDaylight() Palette {
	return Palette{
		BgCanvas:       hex(0xF2F1EC),
		BgPanel:        hex(0xFFFFFF),
		BgElevated:     hex(0xE7E5DD),
		BgHeader:       hex(0xECEAE2),
		BgHover:        hex(0xDFDDD4),
		BgSelection:    hex(0xE5E2D9),
		BgRowAlt:       hex(0xF7F6F1),
		BgCategory:     hex(0xE5E3DB),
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
	}
}

func hex(v uint32) color.NRGBA {
	return color.NRGBA{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
		A: 0xFF,
	}
}

// Theme wraps Gio's material.Theme with Aperture's palette and unit profile.
type Theme struct {
	Mat   *material.Theme
	Pal   Palette
	Dark  bool
	Units units.UnitSystem
}

// New constructs the default Precision Dark SI engineering theme.
func New() *Theme {
	mt := material.NewTheme()
	mt.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	mt.TextSize = unit.Sp(12)
	mt.FingerSize = unit.Dp(24)
	t := &Theme{
		Mat:   mt,
		Pal:   PrecisionDark(),
		Dark:  true,
		Units: units.SystemSI,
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
