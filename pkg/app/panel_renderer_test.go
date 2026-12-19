package app

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestGioPanelBuilderSliderNormalization(t *testing.T) {
	t.Parallel()

	sliders := make(map[string]*widget.Float)
	pb := newGioPanelBuilder(theme.New(), sliders, make(map[string]*widget.Clickable), make(map[string]*widget.Clickable))

	pb.Slider("span", "Wing Span", 125.0, 50.0, 200.0, "mm", nil)
	fl, ok := sliders["span"]
	if !ok {
		t.Fatal("expected slider widget to be created")
	}
	wantNorm := float32(0.5)
	if math.Abs(float64(fl.Value-wantNorm)) > 1e-5 {
		t.Fatalf("slider normalized Value = %v, want %v", fl.Value, wantNorm)
	}
	if got := components.SliderValue(fl, 50.0, 200.0); math.Abs(got-125.0) > 1e-4 {
		t.Fatalf("SliderValue round-trip = %v, want 125.0", got)
	}

	// NaN value must not poison widget.Float.Value.
	components.SetSliderNorm(fl, math.NaN(), 50.0, 200.0)
	if math.IsNaN(float64(fl.Value)) {
		t.Fatal("SetSliderNorm allowed NaN into widget.Float.Value")
	}
}
