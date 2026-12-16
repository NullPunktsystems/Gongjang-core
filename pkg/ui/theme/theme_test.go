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
	if p.BgPanel.R != 0x12 || p.BgPanel.G != 0x14 || p.BgPanel.B != 0x1A || p.BgPanel.A != 0xAD {
		t.Fatalf("PrecisionDark BgPanel = %#v, want #12141AAD", p.BgPanel)
	}
	if p.BgElevated.R != 0x2A || p.BgElevated.G != 0x2D || p.BgElevated.B != 0x38 || p.BgElevated.A != 0xC8 {
		t.Fatalf("PrecisionDark BgElevated = %#v, want #2A2D38C8", p.BgElevated)
	}
	if p.BgCardInset.R != 0xFF || p.BgCardInset.G != 0xFF || p.BgCardInset.B != 0xFF || p.BgCardInset.A != 0x0B {
		t.Fatalf("PrecisionDark BgCardInset = %#v, want #FFFFFF0B", p.BgCardInset)
	}
	if p.BgControl.R != 0xFF || p.BgControl.G != 0xFF || p.BgControl.B != 0xFF || p.BgControl.A != 0x0F {
		t.Fatalf("PrecisionDark BgControl = %#v, want #FFFFFF0F", p.BgControl)
	}
	if p.BgHover.R != 0xFF || p.BgHover.G != 0xFF || p.BgHover.B != 0xFF || p.BgHover.A != 0x1A {
		t.Fatalf("PrecisionDark BgHover = %#v, want #FFFFFF1A", p.BgHover)
	}
	if p.BgActive.R != 0xFF || p.BgActive.G != 0xFF || p.BgActive.B != 0xFF || p.BgActive.A != 0x2E {
		t.Fatalf("PrecisionDark BgActive = %#v, want #FFFFFF2E", p.BgActive)
	}
	if p.TextSecondary.R != 0xC8 || p.TextSecondary.G != 0xCD || p.TextSecondary.B != 0xD8 ||
		p.TextMuted.R != 0x8E || p.TextMuted.G != 0x95 || p.TextMuted.B != 0xA5 {
		t.Fatalf("PrecisionDark inks unexpected: secondary=%#v muted=%#v", p.TextSecondary, p.TextMuted)
	}
	if p.AccentPrimary.R != 0xFF || p.AccentPrimary.G != 0x6B || p.AccentPrimary.B != 0x2B {
		t.Fatalf("PrecisionDark AccentPrimary = %#v, want #FF6B2B", p.AccentPrimary)
	}
	if p.GlassFill.R != 0x12 || p.GlassFill.G != 0x14 || p.GlassFill.B != 0x1A || p.GlassFill.A != 0xAD ||
		p.GlassFillClear.R != 0x16 || p.GlassFillClear.G != 0x18 || p.GlassFillClear.B != 0x1E || p.GlassFillClear.A != 0x8F ||
		p.GlassFillElevated.R != 0x2C || p.GlassFillElevated.G != 0x30 || p.GlassFillElevated.B != 0x3D || p.GlassFillElevated.A != 0xC8 {
		t.Fatalf("PrecisionDark glass fills = (%#v, %#v, %#v)", p.GlassFill, p.GlassFillClear, p.GlassFillElevated)
	}
	if p.GlassRimTop.A != 56 || p.GlassRimSide.A != 18 || p.GlassRimBottom.A != 10 || p.GlassInnerHighlight.A != 20 || p.GlassShadow.A != 153 {
		t.Fatalf("PrecisionDark glass rim/shadow alphas unexpected: top=%d side=%d bot=%d inner=%d shadow=%d",
			p.GlassRimTop.A, p.GlassRimSide.A, p.GlassRimBottom.A, p.GlassInnerHighlight.A, p.GlassShadow.A)
	}
}

func TestTechnicalDaylightFrostedGlassTokens(t *testing.T) {
	p := theme.TechnicalDaylight()
	if p.BgWindow.R != 0xF2 || p.BgWindow.G != 0xF1 || p.BgWindow.B != 0xEC || p.BgWindow.A != 0xFF {
		t.Fatalf("TechnicalDaylight BgWindow = %#v, want #F2F1ECFF", p.BgWindow)
	}
	if p.BgCardInset.A != 12 || p.BgControl.A != 18 || p.BgHover.A != 28 || p.BgActive.A != 41 {
		t.Fatalf("TechnicalDaylight tonal alphas unexpected: card=%d ctrl=%d hover=%d active=%d",
			p.BgCardInset.A, p.BgControl.A, p.BgHover.A, p.BgActive.A)
	}
	if p.GlassFill.A != 199 || p.GlassFillElevated.A != 224 {
		t.Fatalf("TechnicalDaylight glass fills = (%#v, %#v)", p.GlassFill, p.GlassFillElevated)
	}
	if p.GlassRimTop.A != 242 || p.GlassRimSide.A != 23 || p.GlassRimBottom.A != 36 || p.GlassInnerHighlight.A != 179 || p.GlassShadow.A != 41 {
		t.Fatalf("TechnicalDaylight glass rim/shadow alphas unexpected: top=%d side=%d bot=%d inner=%d shadow=%d",
			p.GlassRimTop.A, p.GlassRimSide.A, p.GlassRimBottom.A, p.GlassInnerHighlight.A, p.GlassShadow.A)
	}
}

func TestThemeSemanticRadii(t *testing.T) {
	th := theme.New()
	if th.RadiusPill != 999 || th.RadiusDock != 20 || th.RadiusCard != 12 || th.RadiusButton != 10 || th.RadiusInput != 8 || th.RadiusRow != 8 {
		t.Fatalf("unexpected theme radii: pill=%v dock=%v card=%v btn=%v input=%v row=%v",
			th.RadiusPill, th.RadiusDock, th.RadiusCard, th.RadiusButton, th.RadiusInput, th.RadiusRow)
	}
}
