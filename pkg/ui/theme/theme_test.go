package theme_test

import (
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/santokki/unit"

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
	if p.BgPanel.R != 0x12 || p.BgPanel.G != 0x14 || p.BgPanel.B != 0x1B || p.BgPanel.A != 0x8A {
		t.Fatalf("PrecisionDark BgPanel = %#v, want #12141B8A", p.BgPanel)
	}
	if p.BgElevated.R != 0x2A || p.BgElevated.G != 0x2D || p.BgElevated.B != 0x38 || p.BgElevated.A != 0xC8 {
		t.Fatalf("PrecisionDark BgElevated = %#v, want #2A2D38C8", p.BgElevated)
	}
	if p.BgCardInset.R != 52 || p.BgCardInset.G != 56 || p.BgCardInset.B != 68 || p.BgCardInset.A != 55 {
		t.Fatalf("PrecisionDark BgCardInset = %#v, want {52,56,68,55}", p.BgCardInset)
	}
	if p.BgControl.R != 60 || p.BgControl.G != 65 || p.BgControl.B != 78 || p.BgControl.A != 72 {
		t.Fatalf("PrecisionDark BgControl = %#v, want {60,65,78,72}", p.BgControl)
	}
	if p.BgHover.R != 255 || p.BgHover.G != 255 || p.BgHover.B != 255 || p.BgHover.A != 20 {
		t.Fatalf("PrecisionDark BgHover = %#v, want {255,255,255,20}", p.BgHover)
	}
	if p.BgActive.R != 255 || p.BgActive.G != 255 || p.BgActive.B != 255 || p.BgActive.A != 36 {
		t.Fatalf("PrecisionDark BgActive = %#v, want {255,255,255,36}", p.BgActive)
	}
	if p.BgSelection.R != 255 || p.BgSelection.G != 255 || p.BgSelection.B != 255 || p.BgSelection.A != 36 {
		t.Fatalf("PrecisionDark BgSelection = %#v, want {255,255,255,36}", p.BgSelection)
	}
	if p.TextSecondary.R != 0xC8 || p.TextSecondary.G != 0xCD || p.TextSecondary.B != 0xD8 ||
		p.TextMuted.R != 0x8E || p.TextMuted.G != 0x95 || p.TextMuted.B != 0xA5 {
		t.Fatalf("PrecisionDark inks unexpected: secondary=%#v muted=%#v", p.TextSecondary, p.TextMuted)
	}
	if p.AccentPrimary.R != 0xFF || p.AccentPrimary.G != 0x6B || p.AccentPrimary.B != 0x2B {
		t.Fatalf("PrecisionDark AccentPrimary = %#v, want #FF6B2B", p.AccentPrimary)
	}
	if p.GlassFill.R != 18 || p.GlassFill.G != 20 || p.GlassFill.B != 27 || p.GlassFill.A != 138 ||
		p.GlassFillClear.R != 18 || p.GlassFillClear.G != 21 || p.GlassFillClear.B != 28 || p.GlassFillClear.A != 107 ||
		p.GlassFillElevated.R != 0x2C || p.GlassFillElevated.G != 0x30 || p.GlassFillElevated.B != 0x3D || p.GlassFillElevated.A != 0xC8 {
		t.Fatalf("PrecisionDark glass fills = (%#v, %#v, %#v)", p.GlassFill, p.GlassFillClear, p.GlassFillElevated)
	}
	if p.GlassRimTop.A != 24 || p.GlassRimSide.A != 7 || p.GlassRimBottom.A != 4 || p.GlassInnerHighlight.A != 8 || p.GlassShadow.A != 153 {
		t.Fatalf("PrecisionDark glass rim/shadow alphas unexpected: top=%d side=%d bot=%d inner=%d shadow=%d",
			p.GlassRimTop.A, p.GlassRimSide.A, p.GlassRimBottom.A, p.GlassInnerHighlight.A, p.GlassShadow.A)
	}
}

func TestTechnicalDaylightFrostedGlassTokens(t *testing.T) {
	p := theme.TechnicalDaylight()
	if p.BgWindow.R != 0xF2 || p.BgWindow.G != 0xF1 || p.BgWindow.B != 0xEC || p.BgWindow.A != 0xFF {
		t.Fatalf("TechnicalDaylight BgWindow = %#v, want #F2F1ECFF", p.BgWindow)
	}
	if p.BgCardInset.A != 12 || p.BgControl.A != 18 || p.BgHover.A != 13 || p.BgActive.A != 20 {
		t.Fatalf("TechnicalDaylight tonal alphas unexpected: card=%d ctrl=%d hover=%d active=%d",
			p.BgCardInset.A, p.BgControl.A, p.BgHover.A, p.BgActive.A)
	}
	if p.GlassFill.A != 184 || p.GlassFillClear.A != 148 || p.GlassFillElevated.A != 224 {
		t.Fatalf("TechnicalDaylight glass fills = (%#v, %#v, %#v)", p.GlassFill, p.GlassFillClear, p.GlassFillElevated)
	}
	if p.GlassRimTop.A != 242 || p.GlassRimSide.A != 23 || p.GlassRimBottom.A != 36 || p.GlassInnerHighlight.A != 179 || p.GlassShadow.A != 41 {
		t.Fatalf("TechnicalDaylight glass rim/shadow alphas unexpected: top=%d side=%d bot=%d inner=%d shadow=%d",
			p.GlassRimTop.A, p.GlassRimSide.A, p.GlassRimBottom.A, p.GlassInnerHighlight.A, p.GlassShadow.A)
	}
}

func TestThemeSemanticRadii(t *testing.T) {
	th := theme.New()
	if th.RadiusPill != 999 || th.RadiusDock != 16 || th.RadiusCard != 10 || th.RadiusButton != 10 || th.RadiusInput != 10 || th.RadiusRow != 10 {
		t.Fatalf("unexpected theme radii: pill=%v dock=%v card=%v btn=%v input=%v row=%v",
			th.RadiusPill, th.RadiusDock, th.RadiusCard, th.RadiusButton, th.RadiusInput, th.RadiusRow)
	}
	if th.RadiusCADPanel != 16 || th.RadiusCADControl != 10 || th.IndicatorBarDp != 2 {
		t.Fatalf("unexpected CAD chrome tokens: panel=%v control=%v indicator=%v",
			th.RadiusCADPanel, th.RadiusCADControl, th.IndicatorBarDp)
	}
}

func TestThemeHiDPISnapAndHairline(t *testing.T) {
	th := theme.New()
	for _, scale := range []float32{1.0, 1.25, 1.5, 1.75, 2.0} {
		m := unit.Metric{PxPerDp: scale, PxPerSp: scale}
		if got := th.HairlinePx(m); got != 1 {
			t.Fatalf("scale=%v HairlinePx = %d, want 1", scale, got)
		}
		if got := th.BorderPx(m); got < 1 {
			t.Fatalf("scale=%v BorderPx = %d, want >= 1", scale, got)
		}
		if got := th.IndicatorBarPx(m); got < 2 {
			t.Fatalf("scale=%v IndicatorBarPx = %d, want >= 2", scale, got)
		}
		if got := th.SnapPx(m, unit.Dp(float32(math.NaN()))); got != 0 {
			t.Fatalf("scale=%v SnapPx(NaN) = %d, want 0", scale, got)
		}
	}
}
