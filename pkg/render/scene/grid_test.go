package scene

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestAdaptiveGridDecadeScalingAndThemes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		dist     float64
		wantStep float64
	}{
		{0.25, 0.01},
		{2.0, 0.1},
		{14.0, 1.0},
		{120.0, 10.0},
		{math.NaN(), 1.0},
	}

	for _, tc := range cases {
		cfg := AdaptiveGridConfig(tc.dist, true)
		if math.Abs(cfg.MinorStep-tc.wantStep) > 1e-9 {
			t.Fatalf("dist=%v: MinorStep=%v want %v", tc.dist, cfg.MinorStep, tc.wantStep)
		}
		segs := BuildAdaptiveGrid(math3d.Vec3{}, tc.dist, true)
		if len(segs) < 10 {
			t.Fatalf("dist=%v: expected grid segments, got %d", tc.dist, len(segs))
		}
	}

	darkCfg := AdaptiveGridConfig(14.0, true)
	lightCfg := AdaptiveGridConfig(14.0, false)
	if darkCfg.MinorColor == lightCfg.MinorColor || darkCfg.MajorColor == lightCfg.MajorColor {
		t.Fatalf("expected distinct dark and daylight grid colors")
	}
	// Daylight major lines must be darker than the #F2F1EC vellum background for contrast.
	if lightCfg.MajorColor.R >= 180 || lightCfg.MajorColor.G >= 180 || lightCfg.MajorColor.B >= 180 {
		t.Fatalf("daylight major grid color too pale for vellum contrast: %+v", lightCfg.MajorColor)
	}
	// +Y axis must be green (G > R and G > B) in both dark and daylight themes.
	if !(darkCfg.AxisYColor.G > darkCfg.AxisYColor.R && darkCfg.AxisYColor.G > darkCfg.AxisYColor.B) {
		t.Fatalf("dark AxisYColor must be green, got %+v", darkCfg.AxisYColor)
	}
	if !(lightCfg.AxisYColor.G > lightCfg.AxisYColor.R && lightCfg.AxisYColor.G > lightCfg.AxisYColor.B) {
		t.Fatalf("daylight AxisYColor must be green, got %+v", lightCfg.AxisYColor)
	}
}
