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
