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
	m, err := theme.ParseLengthSI("10 ft")
	if err != nil || math.Abs(m-3.048) > 1e-9 {
		t.Fatalf("expected 3.048 m, got %v err=%v", m, err)
	}
	mm, err := theme.ParseLengthSI("250 mm")
	if err != nil || math.Abs(mm-0.25) > 1e-9 {
		t.Fatalf("expected 0.25 m, got %v err=%v", mm, err)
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
