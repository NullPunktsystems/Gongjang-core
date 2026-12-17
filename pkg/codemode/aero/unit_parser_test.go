package aero

import (
	"math"
	"testing"
)

func TestParseConstraints(t *testing.T) {
	tests := []struct {
		name   string
		prompt string
		want   []ParsedConstraint
	}{
		{
			name:   "mach prefix variants",
			prompt: "optimize cruise at Mach 1.8 and M 0.85 with mach >= 1.6 and M1.4",
			want: []ParsedConstraint{
				{Dimension: "mach", Op: "=", Value: 1.8, Unit: "Mach"},
				{Dimension: "mach", Op: "=", Value: 0.85, Unit: "Mach"},
				{Dimension: "mach", Op: ">=", Value: 1.6, Unit: "Mach"},
				{Dimension: "mach", Op: "=", Value: 1.4, Unit: "Mach"},
			},
		},
		{
			name:   "temperature comparators and symbols",
			prompt: "keep hotspot < 65 C, board <= 70 degC, under 85°C, above 20 °C",
			want: []ParsedConstraint{
				{Dimension: "temperature_c", Op: "<", Value: 65, Unit: "C"},
				{Dimension: "temperature_c", Op: "<=", Value: 70, Unit: "C"},
				{Dimension: "temperature_c", Op: "<", Value: 85, Unit: "C"},
				{Dimension: "temperature_c", Op: ">", Value: 20, Unit: "C"},
			},
		},
		{
			name:   "negative dBsm and ratio and percent",
			prompt: "reduce frontal signature below -20 dBsm, margin > 1.5x, at least 1.8 sf, ripple < 3%",
			want: []ParsedConstraint{
				{Dimension: "rcs_dbsm", Op: "<", Value: -20, Unit: "dBsm"},
				{Dimension: "ratio", Op: ">", Value: 1.5, Unit: "x"},
				{Dimension: "ratio", Op: ">=", Value: 1.8, Unit: "x"},
				{Dimension: "percent", Op: "<", Value: 3, Unit: "%"},
			},
		},
		{
			name:   "length normalization mm um cm m mil",
			prompt: "clearance within 0.2 mm, pitch 200 um, thickness 35 µm, span 1.2 m, gap 8 mil",
			want: []ParsedConstraint{
				{Dimension: "length_mm", Op: "<=", Value: 0.2, Unit: "mm"},
				{Dimension: "length_mm", Op: "=", Value: 0.2, Unit: "mm"},
				{Dimension: "length_mm", Op: "=", Value: 0.035, Unit: "mm"},
				{Dimension: "length_mm", Op: "=", Value: 1200, Unit: "mm"},
				{Dimension: "length_mm", Op: "=", Value: 0.2032, Unit: "mm"},
			},
		},
		{
			name:   "tight electrical and mechanical units",
			prompt: "2oz pour, 28V bus, 5A load, 150 mW, 15 W, 100 MHz, 2.4 GHz, 12 deg, 45 kN, 50 ohm, 120 kg",
			want: []ParsedConstraint{
				{Dimension: "copper_oz", Op: "=", Value: 2, Unit: "oz"},
				{Dimension: "voltage_v", Op: "=", Value: 28, Unit: "V"},
				{Dimension: "current_a", Op: "=", Value: 5, Unit: "A"},
				{Dimension: "power_w", Op: "=", Value: 0.15, Unit: "W"},
				{Dimension: "power_w", Op: "=", Value: 15, Unit: "W"},
				{Dimension: "frequency_hz", Op: "=", Value: 1e8, Unit: "Hz"},
				{Dimension: "frequency_hz", Op: "=", Value: 2.4e9, Unit: "Hz"},
				{Dimension: "angle_deg", Op: "=", Value: 12, Unit: "deg"},
				{Dimension: "force_n", Op: "=", Value: 45000, Unit: "N"},
				{Dimension: "resistance_ohm", Op: "=", Value: 50, Unit: "ohm"},
				{Dimension: "mass_kg", Op: "=", Value: 120, Unit: "kg"},
			},
		},
		{
			name:   "ranges dotdot and to",
			prompt: "keep spacing 10..20 mm and temp 25 to 65 C and Mach 1.4..1.8",
			want: []ParsedConstraint{
				{Dimension: "length_mm", Op: "range", Value: 10, MaxValue: 20, Unit: "mm"},
				{Dimension: "temperature_c", Op: "range", Value: 25, MaxValue: 65, Unit: "C"},
				{Dimension: "mach", Op: "range", Value: 1.4, MaxValue: 1.8, Unit: "Mach"},
			},
		},
		{
			name:   "no false positives on chatty text",
			prompt: "what is a good way to design a board in 2026 for a friend",
			want:   nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseConstraints(tc.prompt)
			if len(got) != len(tc.want) {
				t.Fatalf("ParseConstraints(%q) returned %d items %+v, want %d %+v", tc.prompt, len(got), got, len(tc.want), tc.want)
			}
			for i := range tc.want {
				w := tc.want[i]
				g := got[i]
				if g.Dimension != w.Dimension || g.Op != w.Op || g.Unit != w.Unit {
					t.Errorf("item[%d] = %+v, want dim=%s op=%s unit=%s", i, g, w.Dimension, w.Op, w.Unit)
				}
				if math.Abs(g.Value-w.Value) > 1e-6*math.Max(1, math.Abs(w.Value)) {
					t.Errorf("item[%d].Value = %g, want %g", i, g.Value, w.Value)
				}
				if w.Op == "range" && math.Abs(g.MaxValue-w.MaxValue) > 1e-6*math.Max(1, math.Abs(w.MaxValue)) {
					t.Errorf("item[%d].MaxValue = %g, want %g", i, g.MaxValue, w.MaxValue)
				}
				if g.StartPos < 0 || g.EndPos <= g.StartPos || g.EndPos > len(tc.prompt) {
					t.Errorf("item[%d] invalid span [%d:%d] for len=%d", i, g.StartPos, g.EndPos, len(tc.prompt))
				}
			}
		})
	}
}

func TestParsedConstraintSatisfiedBy(t *testing.T) {
	c1 := ParsedConstraint{Op: "<=", Value: 65}
	if !c1.SatisfiedBy(64.9) || !c1.SatisfiedBy(65.0) || c1.SatisfiedBy(65.5) {
		t.Fatalf("unexpected <= satisfaction")
	}
	c2 := ParsedConstraint{Op: "range", Value: 10, MaxValue: 20}
	if !c2.SatisfiedBy(15) || c2.SatisfiedBy(9.5) || c2.SatisfiedBy(20.5) {
		t.Fatalf("unexpected range satisfaction")
	}
	if c2.TargetValue() != 15 {
		t.Fatalf("range TargetValue = %g, want 15", c2.TargetValue())
	}
}

func BenchmarkParseConstraints(b *testing.B) {
	prompt := "Optimize supersonic cruise at Mach 1.8 keeping peak temperature < 65 C, frontal signature below -20 dBsm, clearance within 0.2 mm, and margin >= 1.5x"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res := ParseConstraints(prompt)
		if len(res) != 5 {
			b.Fatalf("expected 5 constraints, got %d", len(res))
		}
	}
}

func TestParseConstraintsAdversarialAndUnicode(t *testing.T) {
	// 1. Unicode units and comparators.
	unicodePrompt := "keep ≤ 65℃, ambient ≥ 68℉, gap 200µm, impedance 50Ω and 100Ω"
	got := ParseConstraints(unicodePrompt)
	if len(got) != 5 {
		t.Fatalf("unicode prompt returned %d items %+v, want 5", len(got), got)
	}
	if got[0].Dimension != "temperature_c" || got[0].Op != "<=" || math.Abs(got[0].Value-65) > 1e-6 {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[1].Dimension != "temperature_c" || got[1].Op != ">=" || math.Abs(got[1].Value-20) > 1e-6 {
		t.Errorf("got[1] = %+v (68F should be 20C)", got[1])
	}
	if got[2].Dimension != "length_mm" || math.Abs(got[2].Value-0.2) > 1e-6 {
		t.Errorf("got[2] = %+v (200um should be 0.2mm)", got[2])
	}
	if got[3].Dimension != "resistance_ohm" || math.Abs(got[3].Value-50) > 1e-6 {
		t.Errorf("got[3] = %+v", got[3])
	}
	if got[4].Dimension != "resistance_ohm" || math.Abs(got[4].Value-100) > 1e-6 {
		t.Errorf("got[4] = %+v", got[4])
	}

	// 2. Adversarial overflows, NaN/Inf, malformed ranges, and invalid UTF-8 bytes.
	adversarial := []string{
		"1e999 mm",
		"-1e999 C",
		"1e308 km", // overflows float64 when scaled by 1e6 -> must be rejected, not Inf!
		"10..1e999 mm",
		"1e308..1e308 km",
		"10.. mm",
		"..20 mm",
		"10..20..30 mm",
		"10 to mm",
		"10- mm",
		"--5 mm",
		"Mach NaN",
		"Mach Inf",
		"Mach 1e999",
		"< <= > >= ≤ ≥",
		"\xff\xfe\xfd 10 mm \x00 65℃",
		string(make([]byte, 4096)),
	}
	for _, s := range adversarial {
		res := ParseConstraints(s)
		for _, c := range res {
			if math.IsNaN(c.Value) || math.IsInf(c.Value, 0) {
				t.Fatalf("ParseConstraints(%q) produced non-finite Value: %+v", s, c)
			}
			if math.IsNaN(c.MaxValue) || math.IsInf(c.MaxValue, 0) {
				t.Fatalf("ParseConstraints(%q) produced non-finite MaxValue: %+v", s, c)
			}
			if c.StartPos < 0 || c.EndPos <= c.StartPos || c.EndPos > len(s) {
				t.Fatalf("ParseConstraints(%q) produced out-of-bounds span: %+v", s, c)
			}
		}
	}
}

func FuzzParseConstraints(f *testing.F) {
	seeds := []string{
		"Mach 1.8, < 65 C, 0.2 mm, 2oz, below -20 dBsm, >= 1.5x, < 3%",
		"10..20 mm and 25 to 65 ℃ and 200µm and 50Ω",
		"1e999 mm 1e308 km -1e999 C 10.. ..20 10..20..30",
		"what is a good way to design a board?",
		"",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, prompt string) {
		res := ParseConstraints(prompt)
		for _, c := range res {
			if math.IsNaN(c.Value) || math.IsInf(c.Value, 0) {
				t.Fatalf("non-finite Value for %q: %+v", prompt, c)
			}
			if math.IsNaN(c.MaxValue) || math.IsInf(c.MaxValue, 0) {
				t.Fatalf("non-finite MaxValue for %q: %+v", prompt, c)
			}
			if c.Dimension == "" || c.Unit == "" {
				t.Fatalf("empty Dimension/Unit for %q: %+v", prompt, c)
			}
			if c.StartPos < 0 || c.EndPos <= c.StartPos || c.EndPos > len(prompt) {
				t.Fatalf("invalid span [%d:%d] len=%d for %q", c.StartPos, c.EndPos, len(prompt), prompt)
			}
		}
	})
}
