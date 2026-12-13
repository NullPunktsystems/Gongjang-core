package theme_test

import (
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

func TestThemeToggleAndUnits(t *testing.T) {
	th := theme.New()
	if !th.Dark || th.Units != units.SystemSI {
		t.Fatalf("unexpected default theme state")
	}
	th.ToggleTheme()
	if th.Dark {
		t.Fatalf("expected light theme after toggle")
	}
	th.CycleUnits()
	if th.Units != units.SystemAviation {
		t.Fatalf("expected Aviation units, got %v", th.Units)
	}
	if !strings.HasSuffix(th.FormatSpeed(100.0), "kt") {
		t.Fatalf("expected knots in Aviation mode, got %q", th.FormatSpeed(100.0))
	}
	if !strings.HasSuffix(th.FormatLength(10.0), "ft") {
		t.Fatalf("expected ft in Aviation mode, got %q", th.FormatLength(10.0))
	}
}

func TestParseLengthSI(t *testing.T) {
	cases := []struct {
		expr string
		want float64
	}{
		{"10 ft", 3.048},
		{"10ft", 3.048},
		{"250 mm", 0.25},
		{"250mm", 0.25},
		{"1e-3m", 0.001},
		{"-2 in", -0.0508},
		{"-2in", -0.0508},
	}
	for _, tc := range cases {
		got, err := theme.ParseLengthSI(tc.expr)
		if err != nil || math.Abs(got-tc.want) > 1e-9 {
			t.Fatalf("ParseLengthSI(%q) = %v, err=%v; want %v", tc.expr, got, err, tc.want)
		}
	}

	for _, bad := range []string{"", "   ", "NaN", "Inf", "-Inf", "+Inf", "NaN m", "Inf ft", "1e308 nm", "10 ft bogus", "250mm extra", "12 parsecs"} {
		if got, err := theme.ParseLengthSI(bad); err == nil {
			t.Fatalf("ParseLengthSI(%q) unexpectedly succeeded with %v", bad, got)
		}
	}
}

func TestAIGhostAccentNeutralSteel(t *testing.T) {
	dark := theme.PrecisionDark().AIGhostAccent
	if dark.R != 0x8B || dark.G != 0x95 || dark.B != 0xA5 || dark.A != 0xFF {
		t.Fatalf("PrecisionDark AIGhostAccent = %#v, want #8B95A5", dark)
	}
	light := theme.TechnicalDaylight().AIGhostAccent
	if light.R != 0x47 || light.G != 0x55 || light.B != 0x69 || light.A != 0xFF {
		t.Fatalf("TechnicalDaylight AIGhostAccent = %#v, want #475569", light)
	}
}

func TestPrecisionDarkFourTierElevation(t *testing.T) {
	p := theme.PrecisionDark()
	if p.BgCanvas.R != 0x0B || p.BgCanvas.G != 0x0D || p.BgCanvas.B != 0x11 {
		t.Fatalf("Tier 0 BgCanvas = %#v, want #0B0D11", p.BgCanvas)
	}
	if p.BgPanel.R != 0x16 || p.BgPanel.G != 0x19 || p.BgPanel.B != 0x20 {
		t.Fatalf("Tier 1 BgPanel = %#v, want #161920", p.BgPanel)
	}
	if p.BgHeader.R != 0x1D || p.BgHeader.G != 0x21 || p.BgHeader.B != 0x2A {
		t.Fatalf("Tier 2 BgHeader = %#v, want #1D212A", p.BgHeader)
	}
	if p.BgElevated.R != 0x25 || p.BgElevated.G != 0x2A || p.BgElevated.B != 0x36 {
		t.Fatalf("Tier 3 BgElevated = %#v, want #252A36", p.BgElevated)
	}
}
