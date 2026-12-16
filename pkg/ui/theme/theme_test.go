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

func TestPrecisionDarkLiquidGlassTokens(t *testing.T) {
	p := theme.PrecisionDark()
	if p.BgWindow.R != 0 || p.BgWindow.G != 0 || p.BgWindow.B != 0 || p.BgWindow.A != 0xFF {
		t.Fatalf("PrecisionDark BgWindow = %#v, want #000000FF", p.BgWindow)
	}
	if p.BgCanvas != p.BgWindow {
		t.Fatalf("PrecisionDark BgCanvas = %#v, want %#v", p.BgCanvas, p.BgWindow)
	}
	if p.BgPanel.R != 0x0D || p.BgPanel.G != 0x0D || p.BgPanel.B != 0x10 || p.BgPanel.A != 0xE0 {
		t.Fatalf("PrecisionDark BgPanel = %#v, want #0D0D10E0", p.BgPanel)
	}
	if p.BgElevated.R != 0x16 || p.BgElevated.G != 0x16 || p.BgElevated.B != 0x1C || p.BgElevated.A != 0xE6 {
		t.Fatalf("PrecisionDark BgElevated = %#v, want #16161CE6", p.BgElevated)
	}
	if p.BgControl.R != 0x1F || p.BgControl.G != 0x1F || p.BgControl.B != 0x26 || p.BgControl.A != 0xE0 {
		t.Fatalf("PrecisionDark BgControl = %#v, want #1F1F26E0", p.BgControl)
	}
	if p.AccentPrimary.R != 0xFF || p.AccentPrimary.G != 0x6B || p.AccentPrimary.B != 0x2B {
		t.Fatalf("PrecisionDark AccentPrimary = %#v, want #FF6B2B", p.AccentPrimary)
	}
	if p.GlassFill.A != 0xD9 || p.GlassFillElevated.A != 0xE6 {
		t.Fatalf("PrecisionDark glass fills = (%#v, %#v)", p.GlassFill, p.GlassFillElevated)
	}
	if p.GlassRimTop.A != 56 || p.GlassRimSide.A != 23 || p.GlassRimBottom.A != 13 || p.GlassInnerHighlight.A != 20 || p.GlassShadow.A != 140 {
		t.Fatalf("PrecisionDark glass rim/shadow alphas unexpected: top=%d side=%d bot=%d inner=%d shadow=%d",
			p.GlassRimTop.A, p.GlassRimSide.A, p.GlassRimBottom.A, p.GlassInnerHighlight.A, p.GlassShadow.A)
	}
}

func TestTechnicalDaylightFrostedGlassTokens(t *testing.T) {
	p := theme.TechnicalDaylight()
	if p.BgWindow.R != 0xF2 || p.BgWindow.G != 0xF1 || p.BgWindow.B != 0xEC || p.BgWindow.A != 0xFF {
		t.Fatalf("TechnicalDaylight BgWindow = %#v, want #F2F1ECFF", p.BgWindow)
	}
	if p.GlassFill.A != 199 || p.GlassFillElevated.A != 230 {
		t.Fatalf("TechnicalDaylight glass fills = (%#v, %#v)", p.GlassFill, p.GlassFillElevated)
	}
	if p.GlassRimTop.A != 235 || p.GlassRimSide.A != 31 || p.GlassRimBottom.A != 46 || p.GlassInnerHighlight.A != 166 || p.GlassShadow.A != 36 {
		t.Fatalf("TechnicalDaylight glass rim/shadow alphas unexpected: top=%d side=%d bot=%d inner=%d shadow=%d",
			p.GlassRimTop.A, p.GlassRimSide.A, p.GlassRimBottom.A, p.GlassInnerHighlight.A, p.GlassShadow.A)
	}
}

func TestThemeSemanticRadii(t *testing.T) {
	th := theme.New()
	if th.RadiusPill != 999 || th.RadiusDock != 16 || th.RadiusCard != 14 || th.RadiusButton != 10 || th.RadiusInput != 8 || th.RadiusRow != 8 {
		t.Fatalf("unexpected theme radii: pill=%v dock=%v card=%v btn=%v input=%v row=%v",
			th.RadiusPill, th.RadiusDock, th.RadiusCard, th.RadiusButton, th.RadiusInput, th.RadiusRow)
	}
}
