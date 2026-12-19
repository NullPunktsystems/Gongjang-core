package components

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

const maxExprDepth = 64

// EvalNumericExpr safely evaluates a pure arithmetic expression supporting
// +, -, *, /, unary +/-, parentheses, and decimal/scientific literals.
// Division by zero, NaN, Inf, unbalanced parentheses, or trailing tokens
// return an error.
func EvalNumericExpr(expr string) (float64, error) {
	s := strings.TrimSpace(expr)
	if s == "" {
		return 0, errors.New("empty numeric expression")
	}
	p := &exprParser{src: s}
	val, err := p.parseAddSub(0)
	if err != nil {
		return 0, err
	}
	p.skipSpaces()
	if p.pos < len(p.src) {
		return 0, fmt.Errorf("unexpected token %q in expression %q", p.src[p.pos:], expr)
	}
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("non-finite expression result for %q", expr)
	}
	return val, nil
}

type exprParser struct {
	src string
	pos int
}

func (p *exprParser) skipSpaces() {
	for p.pos < len(p.src) && unicode.IsSpace(rune(p.src[p.pos])) {
		p.pos++
	}
}

func (p *exprParser) parseAddSub(depth int) (float64, error) {
	if depth > maxExprDepth {
		return 0, errors.New("expression nesting too deep")
	}
	left, err := p.parseMulDiv(depth)
	if err != nil {
		return 0, err
	}
	for {
		p.skipSpaces()
		if p.pos >= len(p.src) {
			break
		}
		op := p.src[p.pos]
		if op != '+' && op != '-' {
			break
		}
		p.pos++
		right, err := p.parseMulDiv(depth)
		if err != nil {
			return 0, err
		}
		if op == '+' {
			left += right
		} else {
			left -= right
		}
		if math.IsNaN(left) || math.IsInf(left, 0) {
			return 0, errors.New("non-finite arithmetic overflow")
		}
	}
	return left, nil
}

func (p *exprParser) parseMulDiv(depth int) (float64, error) {
	left, err := p.parseUnary(depth)
	if err != nil {
		return 0, err
	}
	for {
		p.skipSpaces()
		if p.pos >= len(p.src) {
			break
		}
		op := p.src[p.pos]
		if op != '*' && op != '/' {
			break
		}
		p.pos++
		right, err := p.parseUnary(depth)
		if err != nil {
			return 0, err
		}
		if op == '*' {
			left *= right
		} else {
			if right == 0 {
				return 0, errors.New("division by zero")
			}
			left /= right
		}
		if math.IsNaN(left) || math.IsInf(left, 0) {
			return 0, errors.New("non-finite arithmetic overflow")
		}
	}
	return left, nil
}

func (p *exprParser) parseUnary(depth int) (float64, error) {
	if depth > maxExprDepth {
		return 0, errors.New("expression nesting too deep")
	}
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return 0, errors.New("unexpected end of expression")
	}
	switch p.src[p.pos] {
	case '+':
		p.pos++
		return p.parseUnary(depth + 1)
	case '-':
		p.pos++
		v, err := p.parseUnary(depth + 1)
		if err != nil {
			return 0, err
		}
		return -v, nil
	default:
		return p.parsePrimary(depth)
	}
}

func (p *exprParser) parsePrimary(depth int) (float64, error) {
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return 0, errors.New("unexpected end of expression")
	}
	if p.src[p.pos] == '(' {
		p.pos++
		v, err := p.parseAddSub(depth + 1)
		if err != nil {
			return 0, err
		}
		p.skipSpaces()
		if p.pos >= len(p.src) || p.src[p.pos] != ')' {
			return 0, errors.New("missing closing parenthesis")
		}
		p.pos++
		return v, nil
	}
	return p.parseNumber()
}

func (p *exprParser) parseNumber() (float64, error) {
	start := p.pos
	hasDigit := false
	for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
		hasDigit = true
		p.pos++
	}
	if p.pos < len(p.src) && p.src[p.pos] == '.' {
		p.pos++
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			hasDigit = true
			p.pos++
		}
	}
	if !hasDigit {
		return 0, fmt.Errorf("expected number at %q", p.src[start:])
	}
	if p.pos < len(p.src) && (p.src[p.pos] == 'e' || p.src[p.pos] == 'E') {
		expPos := p.pos
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
			p.pos++
		}
		expDigits := false
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			expDigits = true
			p.pos++
		}
		if !expDigits {
			// Roll back so a trailing unit starting with 'e' isn't misread as exponent.
			p.pos = expPos
		}
	}
	val, err := strconv.ParseFloat(p.src[start:p.pos], 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, errors.New("non-finite number")
	}
	return val, nil
}

// knownUnitSuffixes is ordered longest-first so compound suffixes like "ft/s"
// and "mm" match before single-character suffixes like "s" or "m".
var knownUnitSuffixes = []string{
	"meters", "inches", "meter", "slugs", "knots",
	"km/h", "ft/s", "m/s", "inhg", "inch", "feet", "slug", "dbms", "dbsm",
	"lbm", "lbs", "lbf", "kph", "mph", "kts", "fps", "fpm", "mps", "deg", "rad", "kpa", "psi", "psf", "atm", "bar", "rpm",
	"mm", "cm", "km", "ft", "in", "nm", "kg", "mg", "lb", "oz", "kt", "kn", "pa", "m²", "ft²",
	"°c", "°f", "°", "%", "m", "g", "s", "k", "n",
}

// splitExprUnit separates an optional trailing unit suffix from an arithmetic
// expression, e.g. "35mm" -> ("35", "mm"), "12.5*2 mm" -> ("12.5*2", "mm"),
// "450g" -> ("450", "g"), "12deg" -> ("12", "deg"), "1.2/2" -> ("1.2/2", "").
func splitExprUnit(raw string) (exprPart, unitPart string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	low := strings.ToLower(s)
	for _, suf := range knownUnitSuffixes {
		if !strings.HasSuffix(low, suf) {
			continue
		}
		cut := len(s) - len(suf)
		if cut <= 0 {
			continue
		}
		prev := s[cut-1]
		// Ensure suffix boundary is after a digit, ')', '.', or whitespace
		// (not inside another word).
		if prev == ' ' || prev == '\t' || prev == ')' || prev == '.' || (prev >= '0' && prev <= '9') {
			return strings.TrimSpace(s[:cut]), suf
		}
	}
	return s, ""
}

// InferUnitHint extracts a normalized unit hint from a formatted display value
// (e.g. "12.4 m" -> "m", "450 g" -> "g", "32.0 deg" -> "deg", "100%" -> "%").
func InferUnitHint(formattedValue string) string {
	s := strings.TrimSpace(formattedValue)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	_, u := splitExprUnit(s)
	return u
}

// ParseNumericInput evaluates an arithmetic expression with optional unit suffix
// and converts the result into the slider/property's canonical SI (or degree) value.
//
// Examples:
//   - "35mm" (hint "m"/"length") -> 0.035
//   - "450g" (hint "kg"/"mass")  -> 0.45
//   - "12deg" (hint "deg")       -> 12.0
//   - "1.2/2" (hint "m")         -> 0.6
//   - "10" (hint "length", SystemAviation) -> 3.048 (10 ft in meters)
func ParseNumericInput(raw, unitHint string, sys units.UnitSystem) (float64, error) {
	exprPart, explicitUnit := splitExprUnit(raw)
	val, err := EvalNumericExpr(exprPart)
	if err != nil {
		return 0, err
	}

	hint := strings.ToLower(strings.TrimSpace(unitHint))
	u := strings.ToLower(strings.TrimSpace(explicitUnit))

	// When user typed an explicit unit suffix, convert directly to canonical internal unit.
	if u != "" {
		return convertExplicitUnit(val, u, hint)
	}

	// No explicit suffix: interpret bare number using the active display unit system & hint.
	switch hint {
	case "length", "m":
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.FeetToMeters(val), nil
		}
		return val, nil
	case "ft":
		return units.FeetToMeters(val), nil
	case "mm":
		return val, nil
	case "in":
		return units.InchesToMeters(val), nil
	case "mass", "kg":
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.LbmToKg(val), nil
		}
		return val, nil
	case "g":
		return val / 1000.0, nil
	case "lbm", "lb":
		return units.LbmToKg(val), nil
	case "speed", "m/s":
		switch sys {
		case units.SystemAviation:
			return units.KnotsToMPS(val), nil
		case units.SystemImperial:
			return units.FPSToMPS(val), nil
		default:
			return val, nil
		}
	case "kt":
		return units.KnotsToMPS(val), nil
	case "ft/s":
		return units.FPSToMPS(val), nil
	case "force", "n":
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.LbfToNewtons(val), nil
		}
		return val, nil
	case "lbf":
		return units.LbfToNewtons(val), nil
	case "area", "m²", "m^2":
		if sys == units.SystemAviation || sys == units.SystemImperial {
			return units.SqFeetToSqMeters(val), nil
		}
		return val, nil
	default:
		return val, nil
	}
}

func convertExplicitUnit(val float64, u, hint string) (float64, error) {
	switch u {
	// Length -> SI meters
	case "m", "meter", "meters":
		return val, nil
	case "mm":
		if hint == "mm" {
			return val, nil
		}
		return units.MillimetersToMeters(val), nil
	case "cm":
		return val * 0.01, nil
	case "km":
		return val * units.MetersPerKilometer, nil
	case "ft", "feet":
		return units.FeetToMeters(val), nil
	case "in", "inch", "inches":
		return units.InchesToMeters(val), nil
	case "nm":
		return units.NauticalMilesToMeters(val), nil

	// Mass -> SI kilograms
	case "kg":
		return val, nil
	case "g":
		return val * 0.001, nil
	case "mg":
		return val * 1e-6, nil
	case "lbm", "lb", "lbs":
		return units.LbmToKg(val), nil
	case "oz":
		return units.LbmToKg(val / 16.0), nil
	case "slug", "slugs":
		return units.SlugsToKg(val), nil

	// Angles -> degrees by default (radians if hint == "rad")
	case "deg", "°":
		if hint == "rad" {
			return units.DegToRad(val), nil
		}
		return val, nil
	case "rad":
		if hint == "rad" {
			return val, nil
		}
		return units.RadToDeg(val), nil

	// Speed -> SI m/s
	case "m/s", "mps":
		return val, nil
	case "kt", "kts", "kn", "knots":
		return units.KnotsToMPS(val), nil
	case "ft/s", "fps":
		return units.FPSToMPS(val), nil
	case "fpm":
		return units.FPMToMPS(val), nil
	case "km/h", "kph":
		return units.KPHToMPS(val), nil

	// Force -> SI N
	case "n":
		return val, nil
	case "lbf":
		return units.LbfToNewtons(val), nil

	// Area -> SI m^2
	case "m²":
		return val, nil
	case "ft²":
		return units.SqFeetToSqMeters(val), nil

	// Pressure -> SI Pa
	case "pa":
		return val, nil
	case "kpa":
		return val * 1000.0, nil
	case "bar":
		return units.BarToPa(val), nil
	case "psi":
		return units.PSIToPa(val), nil
	case "psf":
		return units.PSFToPa(val), nil
	case "inhg":
		return units.InHgToPa(val), nil
	case "atm":
		return val * units.PascalsPerAtmosphere, nil

	// Percent & dimensionless
	case "%", "rpm", "s", "k", "°c", "°f", "dbsm", "dbms":
		return val, nil
	default:
		return 0, fmt.Errorf("unsupported unit suffix %q", u)
	}
}

// FormatMassDisplay formats an SI kilogram value using the active unit system,
// with sub-kg gram / 0.001 kg precision below 10 kg in SI and lbm in Aviation/Imperial.
func FormatMassDisplay(th *theme.Theme, kg float64) string {
	sys := units.SystemSI
	if th != nil {
		sys = th.Units
	}
	switch sys {
	case units.SystemAviation, units.SystemImperial:
		lbm := units.KgToLbm(kg)
		if math.Abs(lbm) < 10.0 {
			return fmt.Sprintf("%.3f lbm", lbm)
		}
		return fmt.Sprintf("%.2f lbm", lbm)
	default:
		abs := math.Abs(kg)
		if abs < 1.0 {
			grams := kg * 1000.0
			if math.Abs(grams) < 10.0 && math.Abs(grams-math.Round(grams)) > 1e-4 {
				return fmt.Sprintf("%.1f g", grams)
			}
			return fmt.Sprintf("%.0f g", grams)
		}
		if abs < 10.0 {
			return fmt.Sprintf("%.3f kg", kg)
		}
		return fmt.Sprintf("%.2f kg", kg)
	}
}

// FormatLengthSignedDisplay formats a signed SI meter value in the active unit system.
func FormatLengthSignedDisplay(th *theme.Theme, meters float64) string {
	sys := units.SystemSI
	if th != nil {
		sys = th.Units
	}
	switch sys {
	case units.SystemAviation, units.SystemImperial:
		return fmt.Sprintf("%+.2f ft", units.MetersToFeet(meters))
	default:
		return fmt.Sprintf("%+.2f m", meters)
	}
}

// FormatLengthDisplay formats an SI meter value with the requested precision in
// the active unit system.
func FormatLengthDisplay(th *theme.Theme, meters float64, prec int) string {
	sys := units.SystemSI
	if th != nil {
		sys = th.Units
	}
	switch sys {
	case units.SystemAviation, units.SystemImperial:
		return fmt.Sprintf("%.*f ft", prec, units.MetersToFeet(meters))
	default:
		return fmt.Sprintf("%.*f m", prec, meters)
	}
}

func massUnitSuffix(th *theme.Theme) string {
	if th != nil && (th.Units == units.SystemAviation || th.Units == units.SystemImperial) {
		return "lbm"
	}
	return "kg"
}

func lengthUnitSuffix(th *theme.Theme) string {
	if th != nil && (th.Units == units.SystemAviation || th.Units == units.SystemImperial) {
		return "ft"
	}
	return "m"
}
