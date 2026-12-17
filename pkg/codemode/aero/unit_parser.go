package aero

import (
	"math"
	"strconv"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

// ParsedConstraint represents a single explicit physical quantity or range
// extracted deterministically from an engineering prompt.
type ParsedConstraint struct {
	Dimension string  `json:"dimension"`           // canonical dimension e.g. "mach", "temperature_c", "length_mm"
	Op        string  `json:"op"`                  // "=", "<", "<=", ">", ">=", "range"
	Value     float64 `json:"value"`               // normalized value in canonical dimension (low bound for "range")
	MaxValue  float64 `json:"max_value,omitempty"` // normalized high bound when Op == "range"
	Unit      string  `json:"unit"`                // canonical display unit e.g. "Mach", "C", "mm", "oz", "dBsm"
	RawText   string  `json:"raw_text"`            // matched substring in original prompt
	StartPos  int     `json:"start_pos"`           // byte offset start in prompt
	EndPos    int     `json:"end_pos"`             // byte offset end in prompt
}

// TargetValue returns the scalar target for a constraint (midpoint for ranges).
func (c ParsedConstraint) TargetValue() float64 {
	if c.Op == "range" {
		return 0.5 * (c.Value + c.MaxValue)
	}
	return c.Value
}

// SatisfiedBy reports whether observed satisfies the parsed constraint within
// a small relative/absolute numerical tolerance.
func (c ParsedConstraint) SatisfiedBy(observed float64) bool {
	if math.IsNaN(observed) || math.IsInf(observed, 0) {
		return false
	}
	tol := 1e-6 * math.Max(1.0, math.Abs(c.Value))
	switch c.Op {
	case "<":
		return observed < c.Value+tol
	case "<=":
		return observed <= c.Value+tol
	case ">":
		return observed > c.Value-tol
	case ">=":
		return observed >= c.Value-tol
	case "range":
		hiTol := 1e-6 * math.Max(1.0, math.Abs(c.MaxValue))
		return observed >= c.Value-tol && observed <= c.MaxValue+hiTol
	default:
		eqTol := math.Max(1e-4, 0.02*math.Abs(c.Value))
		return math.Abs(observed-c.Value) <= eqTol
	}
}

type unitDef struct {
	dimension string
	canonUnit string
	scale     float64
	offset    float64 // normalized = value*scale + offset
}

// ParseConstraints extracts explicit engineering quantities, comparators, and
// ranges from prompt in a single linear pass (< 15 us, zero regex).
func ParseConstraints(prompt string) []ParsedConstraint {
	n := len(prompt)
	if n == 0 {
		return nil
	}

	var out []ParsedConstraint
	i := 0
	for i < n {
		// Skip whitespace and punctuation separators.
		if isSep(prompt[i]) {
			i++
			continue
		}

		// 1. Check prefix-unit pattern: "Mach 1.8", "mach >= 1.6", "M 0.85", "M=1.8", "M1.8".
		if c, next, ok := tryParsePrefixMach(prompt, i); ok {
			out = append(out, c)
			i = next
			continue
		}

		// 2. Check optional comparator phrase/symbol followed by number + unit (or range + unit).
		op, opStart, afterOp := scanComparator(prompt, i)
		if afterOp > i {
			j := skipSpaces(prompt, afterOp)
			// Handle "under Mach 1.2" or "at least M 1.6" where comparator precedes Mach prefix.
			if c, next, ok := tryParsePrefixMachWithOp(prompt, j, op, opStart); ok {
				out = append(out, c)
				i = next
				continue
			}
			if c, next, ok := tryParseValueAndUnit(prompt, j, op, opStart); ok {
				out = append(out, c)
				i = next
				continue
			}
		}

		// 3. Direct number + unit (or range + unit) without leading comparator.
		if isNumStart(prompt, i) {
			if c, next, ok := tryParseValueAndUnit(prompt, i, "=", i); ok {
				out = append(out, c)
				i = next
				continue
			}
		}

		// Advance past current word/token to avoid rescanning inside words.
		i = advanceToken(prompt, i)
	}
	return out
}

func isSep(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == ',' || b == ';' || b == '(' || b == ')' || b == '[' || b == ']' || b == '{' || b == '}'
}

func skipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

func advanceToken(s string, i int) int {
	if i >= len(s) {
		return i
	}
	b := s[i]
	if isAlpha(b) {
		for i < len(s) && (isAlpha(s[i]) || isDigit(s[i]) || s[i] == '_') {
			i++
		}
		return i
	}
	if isDigit(b) {
		for i < len(s) && (isDigit(s[i]) || s[i] == '.') {
			i++
		}
		return i
	}
	return i + 1
}

func isAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isWordBoundary(s string, idx int) bool {
	if idx <= 0 || idx >= len(s) {
		return true
	}
	return !isAlpha(s[idx-1]) && !isDigit(s[idx-1])
}

func isWordEnd(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	return !isAlpha(s[idx]) && !isDigit(s[idx])
}

func isNumStart(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	b := s[i]
	if isDigit(b) {
		return true
	}
	if (b == '-' || b == '+') && i+1 < len(s) {
		if isDigit(s[i+1]) || (s[i+1] == '.' && i+2 < len(s) && isDigit(s[i+2])) {
			return i == 0 || isSep(s[i-1]) || s[i-1] == '=' || s[i-1] == '<' || s[i-1] == '>' || s[i-1] == ':'
		}
	}
	if b == '.' && i+1 < len(s) && isDigit(s[i+1]) {
		return i == 0 || isSep(s[i-1])
	}
	return false
}

// scanNumber parses an optional sign + integer/decimal/scientific float at s[i:].
func scanNumber(s string, i int) (val float64, end int, ok bool) {
	n := len(s)
	if i >= n {
		return 0, i, false
	}
	j := i
	if s[j] == '-' || s[j] == '+' {
		j++
	}
	digits := 0
	for j < n && isDigit(s[j]) {
		j++
		digits++
	}
	if j < n && s[j] == '.' {
		// Do not consume ".." range operator as a decimal point.
		if j+1 < n && s[j+1] == '.' {
			// leave ".." for range parser
		} else {
			j++
			for j < n && isDigit(s[j]) {
				j++
				digits++
			}
		}
	}
	if digits == 0 {
		return 0, i, false
	}
	// Optional scientific exponent e.g. 1.5e-3 (only if followed by digits).
	if j < n && (s[j] == 'e' || s[j] == 'E') {
		k := j + 1
		if k < n && (s[k] == '+' || s[k] == '-') {
			k++
		}
		expDigits := 0
		for k < n && isDigit(s[k]) {
			k++
			expDigits++
		}
		if expDigits > 0 {
			j = k
		}
	}
	v, err := strconv.ParseFloat(s[i:j], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, i, false
	}
	return v, j, true
}

// scanComparator detects symbolic or word comparators at s[i:].
func scanComparator(s string, i int) (op string, start int, next int) {
	n := len(s)
	if i >= n {
		return "", i, i
	}
	// Symbolic comparators.
	if i+1 < n {
		two := s[i : i+2]
		if two == "<=" || two == ">=" {
			return two, i, i + 2
		}
	}
	// UTF-8 <= (≤) and >= (≥).
	if i+3 <= n {
		tri := s[i : i+3]
		if tri == "≤" {
			return "<=", i, i + 3
		}
		if tri == "≥" {
			return ">=", i, i + 3
		}
	}
	switch s[i] {
	case '<':
		return "<", i, i + 1
	case '>':
		return ">", i, i + 1
	case '=':
		return "=", i, i + 1
	}

	if !isWordBoundary(s, i) {
		return "", i, i
	}

	// Word comparators (case-insensitive).
	if end, ok := matchPhraseCI(s, i, "no more than"); ok {
		return "<=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "not exceeding"); ok {
		return "<=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "at most"); ok {
		return "<=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "up to"); ok {
		return "<=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "within"); ok {
		return "<=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "max"); ok {
		return "<=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "maximum"); ok {
		return "<=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "less than"); ok {
		return "<", i, end
	}
	if end, ok := matchPhraseCI(s, i, "under"); ok {
		return "<", i, end
	}
	if end, ok := matchPhraseCI(s, i, "below"); ok {
		return "<", i, end
	}
	if end, ok := matchPhraseCI(s, i, "at least"); ok {
		return ">=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "no less than"); ok {
		return ">=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "min"); ok {
		return ">=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "minimum"); ok {
		return ">=", i, end
	}
	if end, ok := matchPhraseCI(s, i, "more than"); ok {
		return ">", i, end
	}
	if end, ok := matchPhraseCI(s, i, "greater than"); ok {
		return ">", i, end
	}
	if end, ok := matchPhraseCI(s, i, "over"); ok {
		return ">", i, end
	}
	if end, ok := matchPhraseCI(s, i, "above"); ok {
		return ">", i, end
	}
	if end, ok := matchPhraseCI(s, i, "exceed"); ok {
		return ">", i, end
	}
	if end, ok := matchPhraseCI(s, i, "exceeding"); ok {
		return ">", i, end
	}
	return "", i, i
}

func matchPhraseCI(s string, i int, phrase string) (int, bool) {
	if i+len(phrase) > len(s) {
		return i, false
	}
	if !strings.EqualFold(s[i:i+len(phrase)], phrase) {
		return i, false
	}
	end := i + len(phrase)
	if !isWordEnd(s, end) {
		return i, false
	}
	return end, true
}

func tryParsePrefixMach(s string, i int) (ParsedConstraint, int, bool) {
	return tryParsePrefixMachWithOp(s, i, "=", i)
}

func tryParsePrefixMachWithOp(s string, i int, leadingOp string, spanStart int) (ParsedConstraint, int, bool) {
	if !isWordBoundary(s, i) {
		return ParsedConstraint{}, i, false
	}
	j := i
	matched := false
	if end, ok := matchPhraseCI(s, i, "mach"); ok {
		j = end
		matched = true
	} else if i < len(s) && s[i] == 'M' {
		// Accept "M 0.85", "M=1.8", "M>=1.6", "M1.8", "M: 1.8" (uppercase M only to avoid English "m").
		if i+1 < len(s) {
			nxt := s[i+1]
			if nxt == ' ' || nxt == '\t' || nxt == '=' || nxt == '<' || nxt == '>' || nxt == ':' || isDigit(nxt) {
				j = i + 1
				matched = true
			}
		}
	}
	if !matched {
		return ParsedConstraint{}, i, false
	}

	j = skipSpaces(s, j)
	if j < len(s) && s[j] == ':' {
		j = skipSpaces(s, j+1)
	}
	op := leadingOp
	if innerOp, _, afterInner := scanComparator(s, j); afterInner > j {
		op = innerOp
		j = skipSpaces(s, afterInner)
	}

	val, numEnd, ok := scanNumber(s, j)
	if !ok {
		return ParsedConstraint{}, i, false
	}
	// Check optional range "Mach 1.4..1.8" or "Mach 1.4 to 1.8".
	if hi, rangeEnd, isRange := scanRangeTail(s, numEnd); isRange {
		lo := val
		if lo > hi {
			lo, hi = hi, lo
		}
		return ParsedConstraint{
			Dimension: "mach",
			Op:        "range",
			Value:     lo,
			MaxValue:  hi,
			Unit:      "Mach",
			RawText:   strings.TrimSpace(s[spanStart:rangeEnd]),
			StartPos:  spanStart,
			EndPos:    rangeEnd,
		}, rangeEnd, true
	}

	return ParsedConstraint{
		Dimension: "mach",
		Op:        op,
		Value:     val,
		Unit:      "Mach",
		RawText:   strings.TrimSpace(s[spanStart:numEnd]),
		StartPos:  spanStart,
		EndPos:    numEnd,
	}, numEnd, true
}

func scanRangeTail(s string, i int) (hi float64, end int, ok bool) {
	j := skipSpaces(s, i)
	if j+2 <= len(s) && s[j:j+2] == ".." {
		k := skipSpaces(s, j+2)
		if v, e, ok := scanNumber(s, k); ok {
			return v, e, true
		}
	}
	if tEnd, ok := matchPhraseCI(s, j, "to"); ok {
		k := skipSpaces(s, tEnd)
		if v, e, ok := scanNumber(s, k); ok {
			return v, e, true
		}
	}
	// Tight hyphen range "10-20 mm" (no spaces before '-', next char is digit).
	if i < len(s) && s[i] == '-' && i+1 < len(s) && isDigit(s[i+1]) {
		if v, e, ok := scanNumber(s, i+1); ok {
			return v, e, true
		}
	}
	return 0, i, false
}

func tryParseValueAndUnit(s string, numStart int, op string, spanStart int) (ParsedConstraint, int, bool) {
	val, numEnd, ok := scanNumber(s, numStart)
	if !ok {
		return ParsedConstraint{}, numStart, false
	}

	// Check for range "10..20 mm" or "10 to 20 C" or "10-20 mm".
	isRange := false
	hiVal := 0.0
	afterVal := numEnd
	if hi, rangeEnd, ok := scanRangeTail(s, numEnd); ok {
		// Ensure a unit follows the second number so we don't turn arbitrary numbers into ranges.
		if ud, unitEnd, uok := scanUnit(s, rangeEnd); uok {
			loN := val*ud.scale + ud.offset
			hiN := hi*ud.scale + ud.offset
			if !isFinite(loN) || !isFinite(hiN) {
				return ParsedConstraint{}, numStart, false
			}
			if loN > hiN {
				loN, hiN = hiN, loN
			}
			return ParsedConstraint{
				Dimension: ud.dimension,
				Op:        "range",
				Value:     loN,
				MaxValue:  hiN,
				Unit:      ud.canonUnit,
				RawText:   strings.TrimSpace(s[spanStart:unitEnd]),
				StartPos:  spanStart,
				EndPos:    unitEnd,
			}, unitEnd, true
		}
		isRange = false
		_ = hiVal
	}
	_ = isRange

	ud, unitEnd, uok := scanUnit(s, afterVal)
	if !uok {
		return ParsedConstraint{}, numStart, false
	}
	normVal := val*ud.scale + ud.offset
	if !isFinite(normVal) {
		return ParsedConstraint{}, numStart, false
	}
	return ParsedConstraint{
		Dimension: ud.dimension,
		Op:        op,
		Value:     normVal,
		Unit:      ud.canonUnit,
		RawText:   strings.TrimSpace(s[spanStart:unitEnd]),
		StartPos:  spanStart,
		EndPos:    unitEnd,
	}, unitEnd, true
}

func scanUnit(s string, i int) (unitDef, int, bool) {
	n := len(s)
	hadSpace := i < n && (s[i] == ' ' || s[i] == '\t')
	j := skipSpaces(s, i)
	if j >= n {
		return unitDef{}, i, false
	}

	// Single symbol units: '%', '°', '°C', '°F', '℃', '℉', 'Ω', 'Ω', 'ω', 'µm', 'μm', 'µs', 'μs', 'µA', 'μA'.
	if s[j] == '%' {
		return unitDef{dimension: "percent", canonUnit: "%", scale: 1}, j + 1, true
	}
	if strings.HasPrefix(s[j:], "℃") {
		return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 1}, j + len("℃"), true
	}
	if strings.HasPrefix(s[j:], "℉") {
		return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 5.0 / 9.0, offset: -32.0 * 5.0 / 9.0}, j + len("℉"), true
	}
	if strings.HasPrefix(s[j:], "°") {
		afterDeg := skipSpaces(s, j+len("°"))
		if afterDeg < n && (s[afterDeg] == 'C' || s[afterDeg] == 'c') && isWordEnd(s, afterDeg+1) {
			return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 1}, afterDeg + 1, true
		}
		if afterDeg < n && (s[afterDeg] == 'F' || s[afterDeg] == 'f') && isWordEnd(s, afterDeg+1) {
			return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 5.0 / 9.0, offset: -32.0 * 5.0 / 9.0}, afterDeg + 1, true
		}
		return unitDef{dimension: "angle_deg", canonUnit: "deg", scale: 1}, j + len("°"), true
	}
	if strings.HasPrefix(s[j:], "Ω") {
		return unitDef{dimension: "resistance_ohm", canonUnit: "ohm", scale: 1}, j + len("Ω"), true
	}
	if strings.HasPrefix(s[j:], "Ω") {
		return unitDef{dimension: "resistance_ohm", canonUnit: "ohm", scale: 1}, j + len("Ω"), true
	}
	if strings.HasPrefix(s[j:], "ω") {
		return unitDef{dimension: "resistance_ohm", canonUnit: "ohm", scale: 1}, j + len("ω"), true
	}
	for _, mu := range []string{"µ", "μ"} {
		if strings.HasPrefix(s[j:], mu) {
			rest := j + len(mu)
			if rest < n && isWordEnd(s, rest+1) {
				switch s[rest] {
				case 'm', 'M':
					return unitDef{dimension: "length_mm", canonUnit: "mm", scale: 1e-3}, rest + 1, true
				case 'A', 'a':
					return unitDef{dimension: "current_a", canonUnit: "A", scale: 1e-6}, rest + 1, true
				case 's', 'S':
					return unitDef{dimension: "time_s", canonUnit: "s", scale: 1e-6}, rest + 1, true
				}
			}
		}
	}

	// Read ASCII alphabetic unit token.
	k := j
	for k < n && isAlpha(s[k]) {
		k++
	}
	if k == j {
		return unitDef{}, i, false
	}
	tok := s[j:k]
	low := strings.ToLower(tok)

	// Two-token units like "deg C", "deg F", "oz/ft2".
	if low == "deg" {
		after := skipSpaces(s, k)
		if after < n && (s[after] == 'C' || s[after] == 'c') && isWordEnd(s, after+1) {
			return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 1}, after + 1, true
		}
		if after < n && (s[after] == 'F' || s[after] == 'f') && isWordEnd(s, after+1) {
			return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 5.0 / 9.0, offset: -32.0 * 5.0 / 9.0}, after + 1, true
		}
		return unitDef{dimension: "angle_deg", canonUnit: "deg", scale: 1}, k, true
	}

	// Case-sensitive SI prefix checks first where m (milli) vs M (mega) differs.
	switch tok {
	case "MW":
		return unitDef{dimension: "power_w", canonUnit: "W", scale: 1e6}, k, true
	case "mW":
		return unitDef{dimension: "power_w", canonUnit: "W", scale: 1e-3}, k, true
	case "MOhm", "Mohm":
		return unitDef{dimension: "resistance_ohm", canonUnit: "ohm", scale: 1e6}, k, true
	case "mOhm", "mohm":
		return unitDef{dimension: "resistance_ohm", canonUnit: "ohm", scale: 1e-3}, k, true
	case "mPa":
		return unitDef{dimension: "pressure_pa", canonUnit: "Pa", scale: 1e-3}, k, true
	case "MPa":
		return unitDef{dimension: "pressure_pa", canonUnit: "Pa", scale: 1e6}, k, true
	case "MN":
		return unitDef{dimension: "force_n", canonUnit: "N", scale: 1e6}, k, true
	case "mN":
		return unitDef{dimension: "force_n", canonUnit: "N", scale: 1e-3}, k, true
	case "A":
		return unitDef{dimension: "current_a", canonUnit: "A", scale: 1}, k, true
	case "V":
		return unitDef{dimension: "voltage_v", canonUnit: "V", scale: 1}, k, true
	case "W":
		return unitDef{dimension: "power_w", canonUnit: "W", scale: 1}, k, true
	case "N":
		return unitDef{dimension: "force_n", canonUnit: "N", scale: 1}, k, true
	case "K":
		return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 1, offset: -273.15}, k, true
	case "F":
		return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 5.0 / 9.0, offset: -32.0 * 5.0 / 9.0}, k, true
	case "m":
		return unitDef{dimension: "length_mm", canonUnit: "mm", scale: 1e3}, k, true
	}

	// Unambiguous / case-insensitive engineering units.
	switch low {
	// Temperature
	case "c", "degc", "celsius":
		return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 1}, k, true
	case "degf", "fahrenheit":
		return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 5.0 / 9.0, offset: -32.0 * 5.0 / 9.0}, k, true
	case "kelvin":
		return unitDef{dimension: "temperature_c", canonUnit: "C", scale: 1, offset: -273.15}, k, true

	// Length (normalized to mm)
	case "mm":
		return unitDef{dimension: "length_mm", canonUnit: "mm", scale: 1}, k, true
	case "um", "micron", "microns":
		return unitDef{dimension: "length_mm", canonUnit: "mm", scale: 1e-3}, k, true
	case "cm":
		return unitDef{dimension: "length_mm", canonUnit: "mm", scale: 10}, k, true
	case "km":
		return unitDef{dimension: "length_mm", canonUnit: "mm", scale: 1e6}, k, true
	case "mil", "mils":
		return unitDef{dimension: "length_mm", canonUnit: "mm", scale: 0.0254}, k, true
	case "inch", "inches":
		return unitDef{dimension: "length_mm", canonUnit: "mm", scale: 25.4}, k, true
	case "in":
		if !hadSpace {
			return unitDef{dimension: "length_mm", canonUnit: "mm", scale: 25.4}, k, true
		}

	// Copper weight
	case "oz":
		return unitDef{dimension: "copper_oz", canonUnit: "oz", scale: 1}, k, true

	// RCS / dBsm
	case "dbsm":
		return unitDef{dimension: "rcs_dbsm", canonUnit: "dBsm", scale: 1}, k, true

	// Angle (normalized to deg)
	case "degree", "degrees":
		return unitDef{dimension: "angle_deg", canonUnit: "deg", scale: 1}, k, true
	case "rad", "radian", "radians":
		return unitDef{dimension: "angle_deg", canonUnit: "deg", scale: 180.0 / math.Pi}, k, true

	// Voltage (normalized to V)
	case "v", "volt", "volts":
		return unitDef{dimension: "voltage_v", canonUnit: "V", scale: 1}, k, true
	case "mv":
		return unitDef{dimension: "voltage_v", canonUnit: "V", scale: 1e-3}, k, true
	case "kv":
		return unitDef{dimension: "voltage_v", canonUnit: "V", scale: 1e3}, k, true

	// Current (normalized to A)
	case "amp", "amps":
		return unitDef{dimension: "current_a", canonUnit: "A", scale: 1}, k, true
	case "ma":
		return unitDef{dimension: "current_a", canonUnit: "A", scale: 1e-3}, k, true
	case "ua":
		return unitDef{dimension: "current_a", canonUnit: "A", scale: 1e-6}, k, true
	case "ka":
		return unitDef{dimension: "current_a", canonUnit: "A", scale: 1e3}, k, true

	// Frequency (normalized to Hz)
	case "hz":
		return unitDef{dimension: "frequency_hz", canonUnit: "Hz", scale: 1}, k, true
	case "khz":
		return unitDef{dimension: "frequency_hz", canonUnit: "Hz", scale: 1e3}, k, true
	case "mhz":
		return unitDef{dimension: "frequency_hz", canonUnit: "Hz", scale: 1e6}, k, true
	case "ghz":
		return unitDef{dimension: "frequency_hz", canonUnit: "Hz", scale: 1e9}, k, true

	// Percent & Ratio / Safety Factor
	case "pct", "percent":
		return unitDef{dimension: "percent", canonUnit: "%", scale: 1}, k, true
	case "x", "sf":
		return unitDef{dimension: "ratio", canonUnit: "x", scale: 1}, k, true

	// Power (normalized to W)
	case "w", "watt", "watts":
		return unitDef{dimension: "power_w", canonUnit: "W", scale: 1}, k, true
	case "mw":
		return unitDef{dimension: "power_w", canonUnit: "W", scale: 1e-3}, k, true
	case "kw":
		return unitDef{dimension: "power_w", canonUnit: "W", scale: 1e3}, k, true

	// Resistance (normalized to ohm)
	case "ohm", "ohms":
		return unitDef{dimension: "resistance_ohm", canonUnit: "ohm", scale: 1}, k, true
	case "kohm", "kohms":
		return unitDef{dimension: "resistance_ohm", canonUnit: "ohm", scale: 1e3}, k, true
	case "megohm", "megohms":
		return unitDef{dimension: "resistance_ohm", canonUnit: "ohm", scale: 1e6}, k, true

	// Force (normalized to N)
	case "newton", "newtons":
		return unitDef{dimension: "force_n", canonUnit: "N", scale: 1}, k, true
	case "kn":
		return unitDef{dimension: "force_n", canonUnit: "N", scale: 1e3}, k, true
	case "lbf":
		return unitDef{dimension: "force_n", canonUnit: "N", scale: 4.4482216}, k, true

	// Mass (normalized to kg)
	case "kg":
		return unitDef{dimension: "mass_kg", canonUnit: "kg", scale: 1}, k, true
	case "g":
		return unitDef{dimension: "mass_kg", canonUnit: "kg", scale: 1e-3}, k, true
	case "mg":
		return unitDef{dimension: "mass_kg", canonUnit: "kg", scale: 1e-6}, k, true
	case "lb", "lbs":
		return unitDef{dimension: "mass_kg", canonUnit: "kg", scale: 0.45359237}, k, true
	case "tonne", "tonnes":
		return unitDef{dimension: "mass_kg", canonUnit: "kg", scale: 1e3}, k, true

	// Pressure (normalized to Pa)
	case "pa":
		return unitDef{dimension: "pressure_pa", canonUnit: "Pa", scale: 1}, k, true
	case "kpa":
		return unitDef{dimension: "pressure_pa", canonUnit: "Pa", scale: 1e3}, k, true
	case "mpa":
		return unitDef{dimension: "pressure_pa", canonUnit: "Pa", scale: 1e6}, k, true
	case "gpa":
		return unitDef{dimension: "pressure_pa", canonUnit: "Pa", scale: 1e9}, k, true
	case "bar":
		return unitDef{dimension: "pressure_pa", canonUnit: "Pa", scale: 1e5}, k, true
	case "psi":
		return unitDef{dimension: "pressure_pa", canonUnit: "Pa", scale: 6894.757}, k, true

	// Time (normalized to s)
	case "sec", "secs":
		return unitDef{dimension: "time_s", canonUnit: "s", scale: 1}, k, true
	case "ms":
		return unitDef{dimension: "time_s", canonUnit: "s", scale: 1e-3}, k, true
	case "us":
		return unitDef{dimension: "time_s", canonUnit: "s", scale: 1e-6}, k, true
	case "ns":
		return unitDef{dimension: "time_s", canonUnit: "s", scale: 1e-9}, k, true
	}

	return unitDef{}, i, false
}

// ApplyUnitBindings matches parsed physical constraints to spec.UnitBindings,
// clamps to [GoalMin, GoalMax], overrides decision.GoalMean[idx] with exact
// user constraints (GoalStd[idx] = 0, ActiveProb[idx] = 1.0), and returns the
// structured list of bound targets.
func ApplyUnitBindings(
	spec neural.AeroIntentSpec,
	decision *neural.AeroIntentDecision,
	parsed []ParsedConstraint,
) []BoundTarget {
	return ApplyUnitBindingsWithPrompt("", spec, decision, parsed)
}

// ApplyUnitBindingsWithPrompt is identical to ApplyUnitBindings but also uses
// the original prompt text around each constraint's [StartPos, EndPos] span to
// score ContextKeywords proximity when multiple goals share a physical dimension.
func ApplyUnitBindingsWithPrompt(
	prompt string,
	spec neural.AeroIntentSpec,
	decision *neural.AeroIntentDecision,
	parsed []ParsedConstraint,
) []BoundTarget {
	if decision == nil || len(parsed) == 0 || len(spec.UnitBindings) == 0 {
		return nil
	}
	goalDim := len(spec.GoalNames)
	if goalDim == 0 {
		goalDim = len(decision.GoalMean)
	}
	if goalDim == 0 {
		return nil
	}

	if len(decision.GoalMean) < goalDim {
		buf := make([]float64, goalDim)
		copy(buf, decision.GoalMean)
		decision.GoalMean = buf
	}
	if len(decision.GoalStd) < goalDim {
		buf := make([]float64, goalDim)
		copy(buf, decision.GoalStd)
		decision.GoalStd = buf
	}
	if len(decision.ActiveProb) < goalDim {
		buf := make([]float64, goalDim)
		copy(buf, decision.ActiveProb)
		decision.ActiveProb = buf
	}

	promptLow := strings.ToLower(prompt)
	usedGoal := make(map[int]bool, len(parsed))
	bounds := make([]BoundTarget, 0, len(parsed))

	for _, c := range parsed {
		bestIdx := -1
		bestScore := -1.0
		target := c.TargetValue()

		for bi, b := range spec.UnitBindings {
			if b.GoalIndex < 0 || b.GoalIndex >= goalDim {
				continue
			}
			if !strings.EqualFold(b.Dimension, c.Dimension) {
				continue
			}

			score := 10.0
			if !usedGoal[b.GoalIndex] {
				score += 3.0
			}
			if b.MaxVal > b.MinVal && target >= b.MinVal && target <= b.MaxVal {
				score += 5.0
			}
			if len(b.ContextKeywords) > 0 {
				score += scoreContextKeywords(promptLow, c, b.ContextKeywords)
			}
			if score > bestScore {
				bestScore = score
				bestIdx = bi
			}
		}

		if bestIdx < 0 {
			continue
		}
		b := spec.UnitBindings[bestIdx]
		gIdx := b.GoalIndex
		usedGoal[gIdx] = true

		clampedTarget := clampGoalVal(target, spec, b, gIdx)
		clampedVal := clampGoalVal(c.Value, spec, b, gIdx)
		clampedMax := 0.0
		if c.Op == "range" {
			clampedMax = clampGoalVal(c.MaxValue, spec, b, gIdx)
			if clampedVal > clampedMax {
				clampedVal, clampedMax = clampedMax, clampedVal
			}
			clampedTarget = 0.5 * (clampedVal + clampedMax)
		}

		decision.GoalMean[gIdx] = clampedTarget
		decision.GoalStd[gIdx] = 0
		decision.ActiveProb[gIdx] = 1.0

		op := c.Op
		if op == "" || op == "=" {
			if b.DefaultOp != "" {
				op = b.DefaultOp
			} else {
				op = "="
			}
		}
		goalName := b.GoalName
		if goalName == "" && gIdx < len(spec.GoalNames) {
			goalName = spec.GoalNames[gIdx]
		}

		bt := BoundTarget{
			GoalIndex:   gIdx,
			GoalName:    goalName,
			Dimension:   c.Dimension,
			Op:          op,
			TargetValue: clampedVal,
			MaxValue:    clampedMax,
			Unit:        c.Unit,
			RawText:     c.RawText,
		}
		if c.Op != "range" {
			bt.TargetValue = clampedTarget
		}
		bounds = append(bounds, bt)
	}
	return bounds
}

func scoreContextKeywords(promptLow string, c ParsedConstraint, keywords []string) float64 {
	const window = 48
	var snippet string
	var anchor int
	if len(promptLow) > 0 && c.StartPos >= 0 && c.EndPos <= len(promptLow) {
		lo := max(0, c.StartPos-window)
		hi := min(len(promptLow), c.EndPos+window)
		snippet = promptLow[lo:hi]
		anchor = c.StartPos - lo
	} else {
		snippet = strings.ToLower(c.RawText)
		anchor = 0
	}
	if snippet == "" {
		return 0
	}

	best := 0.0
	for _, kw := range keywords {
		kwLow := strings.ToLower(strings.TrimSpace(kw))
		if kwLow == "" {
			continue
		}
		pos := strings.Index(snippet, kwLow)
		if pos < 0 {
			continue
		}
		dist := pos - anchor
		if dist < 0 {
			dist = -dist
		}
		s := 20.0 + 10.0/(1.0+float64(dist)/8.0)
		if s > best {
			best = s
		}
	}
	return best
}

func clampGoalVal(v float64, spec neural.AeroIntentSpec, b neural.AeroIntentUnitBinding, idx int) float64 {
	lo := math.Inf(-1)
	hi := math.Inf(1)
	if idx < len(spec.GoalMin) && isFinite(spec.GoalMin[idx]) {
		lo = spec.GoalMin[idx]
	}
	if idx < len(spec.GoalMax) && isFinite(spec.GoalMax[idx]) {
		hi = spec.GoalMax[idx]
	}
	if b.MaxVal > b.MinVal {
		if b.MinVal > lo {
			lo = b.MinVal
		}
		if b.MaxVal < hi {
			hi = b.MaxVal
		}
	}
	if lo <= hi {
		if v < lo {
			v = lo
		}
		if v > hi {
			v = hi
		}
	}
	return v
}
