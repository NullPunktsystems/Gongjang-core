// Package theme implements Aperture's Precision Dark & Technical Daylight
// engineering themes, embedded typography, and live SI/Aviation/Imperial unit
// formatting and expression parsing.
package theme

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"gioui.org/font/gofont"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/cinderflaer/gongjang-core/pkg/units"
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

// PrecisionDark returns the default crisp flat charcoal desktop engineering IDE palette.
func PrecisionDark() Palette {
	return Palette{
		BgCanvas:       hex(0x181B1F),
		BgPanel:        hex(0x22262C),
		BgElevated:     hex(0x2B3038),
		BgHeader:       hex(0x1C1F24),
		BgHover:        hex(0x303640),
		BgSelection:    hex(0x243B5C),
		BgRowAlt:       hex(0x262B32),
		BgCategory:     hex(0x282D35),
		BorderSubtle:   hex(0x343A44),
		BorderStrong:   hex(0x47505E),
		TextPrimary:    hex(0xE2E6EC),
		TextSecondary:  hex(0x939CA8),
		TextMuted:      hex(0x6B7380),
		AccentPrimary:  hex(0x2F74D0),
		SelectionCAD:   hex(0x4E8AE0),
		StatusNominal:  hex(0x3DA86A),
		StatusCaution:  hex(0xC89B3C),
		StatusCritical: hex(0xC95B5B),
		AIGhostAccent:  hex(0x8B6FC2),
		AxisX:          hex(0xCC5A5A),
		AxisY:          hex(0x52A86B),
		AxisZ:          hex(0x5688CC),
	}
}

// TechnicalDaylight returns the crisp classic light industrial CAD/CAE workstation palette.
func TechnicalDaylight() Palette {
	return Palette{
		BgCanvas:       hex(0xFFFFFF),
		BgPanel:        hex(0xF3F4F6),
		BgElevated:     hex(0xFFFFFF),
		BgHeader:       hex(0xE8EAED),
		BgHover:        hex(0xDCE1E8),
		BgSelection:    hex(0xD3E3FA),
		BgRowAlt:       hex(0xF8F9FB),
		BgCategory:     hex(0xE5E8ED),
		BorderSubtle:   hex(0xC8CDD5),
		BorderStrong:   hex(0xA0A8B4),
		TextPrimary:    hex(0x1A1E24),
		TextSecondary:  hex(0x555E6B),
		TextMuted:      hex(0x737D8C),
		AccentPrimary:  hex(0x1D63C2),
		SelectionCAD:   hex(0xD97706),
		StatusNominal:  hex(0x15803D),
		StatusCaution:  hex(0xB45309),
		StatusCritical: hex(0xDC2626),
		AIGhostAccent:  hex(0x7E22CE),
		AxisX:          hex(0xDC2626),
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
	mt.TextSize = unit.Sp(13)
	mt.FingerSize = unit.Dp(32)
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
	t.Mat.ContrastFg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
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

// ParseLengthSI parses a unit-annotated length string (e.g. "12.5 ft", "420 mm", "3.2 m") into SI meters.
func ParseLengthSI(expr string) (float64, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) == 0 {
		return 0, fmt.Errorf("empty length expression")
	}
	val, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, err
	}
	if len(fields) == 1 {
		return val, nil
	}
	switch strings.ToLower(fields[1]) {
	case "m", "meter", "meters":
		return val, nil
	case "mm":
		return units.MillimetersToMeters(val), nil
	case "ft", "feet":
		return units.FeetToMeters(val), nil
	case "in", "inch", "inches":
		return units.InchesToMeters(val), nil
	case "nm":
		return units.NauticalMilesToMeters(val), nil
	default:
		return 0, fmt.Errorf("unknown length unit %q", fields[1])
	}
}
