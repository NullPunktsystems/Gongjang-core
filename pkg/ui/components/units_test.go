package components_test

import (
	"image"
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

func TestUnitsFromSIToSIRoundtrip(t *testing.T) {
	t.Parallel()

	systems := []units.UnitSystem{units.SystemSI, units.SystemAviation, units.SystemImperial}
	quantities := []components.UnitQuantity{
		components.QuantityLength,
		components.QuantityMass,
		components.QuantitySpeed,
		components.QuantityAltitude,
		components.QuantityForce,
		components.QuantityAngle,
	}
	values := []float64{0, 1.5, -12.25, 1000.0, math.Pi / 4}

	for _, sys := range systems {
		for _, q := range quantities {
			for _, v := range values {
				disp := components.FromSI(sys, q, v)
				back := components.ToSI(sys, q, disp)
				if math.Abs(back-v) > 1e-9 {
					t.Fatalf("roundtrip mismatch sys=%v q=%d v=%g -> disp=%g -> back=%g", sys, q, v, disp, back)
				}
			}
		}
	}
}

func TestUnitsFormattingAcrossSystems(t *testing.T) {
	t.Parallel()

	th := theme.New()

	// SI
	th.Units = units.SystemSI
	if got := components.FormatLength(th, 10.0); got != "10.00 m" {
		t.Fatalf("SI FormatLength(10) = %q, want %q", got, "10.00 m")
	}
	if got := components.FormatMass(th, 500.0); got != "500.0 kg" {
		t.Fatalf("SI FormatMass(500) = %q, want %q", got, "500.0 kg")
	}
	if got := components.FormatSpeed(th, 100.0); got != "100.0 m/s" {
		t.Fatalf("SI FormatSpeed(100) = %q, want %q", got, "100.0 m/s")
	}
	if got := components.FormatAltitude(th, 3000.0); got != "3000 m" {
		t.Fatalf("SI FormatAltitude(3000) = %q, want %q", got, "3000 m")
	}
	if got := components.FormatForce(th, 1000.0); got != "1000.0 N" {
		t.Fatalf("SI FormatForce(1000) = %q, want %q", got, "1000.0 N")
	}
	if got := components.FormatAngle(th, math.Pi/2); got != "1.57 rad" {
		t.Fatalf("SI FormatAngle(pi/2) = %q, want %q", got, "1.57 rad")
	}

	// Aviation
	th.Units = units.SystemAviation
	if got := components.FormatLength(th, 0.3048); got != "1.00 ft" {
		t.Fatalf("Aviation FormatLength = %q, want %q", got, "1.00 ft")
	}
	if got := components.FormatMass(th, units.KilogramsPerPoundMass*10); got != "10.0 lb" {
		t.Fatalf("Aviation FormatMass = %q, want %q", got, "10.0 lb")
	}
	if got := components.FormatSpeed(th, units.KnotsToMPS(250)); got != "250.0 kt" {
		t.Fatalf("Aviation FormatSpeed = %q, want %q", got, "250.0 kt")
	}
	if got := components.FormatAltitude(th, units.FeetToMeters(10000)); got != "10000 ft" {
		t.Fatalf("Aviation FormatAltitude = %q, want %q", got, "10000 ft")
	}
	if got := components.FormatForce(th, units.LbfToNewtons(500)); got != "500.0 lbf" {
		t.Fatalf("Aviation FormatForce = %q, want %q", got, "500.0 lbf")
	}
	if got := components.FormatAngle(th, math.Pi/2); got != "90.0 deg" {
		t.Fatalf("Aviation FormatAngle(pi/2) = %q, want %q", got, "90.0 deg")
	}

	// Imperial
	th.Units = units.SystemImperial
	if got := components.FormatSpeed(th, units.FPSToMPS(100)); got != "100.0 ft/s" {
		t.Fatalf("Imperial FormatSpeed = %q, want %q", got, "100.0 ft/s")
	}
	if got := components.FormatAngle(th, math.Pi); got != "180.0 deg" {
		t.Fatalf("Imperial FormatAngle(pi) = %q, want %q", got, "180.0 deg")
	}

	// Nil theme defaults to SI without panic.
	if got := components.FormatLength(nil, 2.5); got != "2.50 m" {
		t.Fatalf("nil theme FormatLength = %q, want %q", got, "2.50 m")
	}
}

func TestUnitsNonFiniteSafety(t *testing.T) {
	t.Parallel()

	nonFinite := []float64{math.NaN(), math.Inf(1), math.Inf(-1)}
	systems := []units.UnitSystem{units.SystemSI, units.SystemAviation, units.SystemImperial}
	quantities := []components.UnitQuantity{
		components.QuantityLength,
		components.QuantityMass,
		components.QuantitySpeed,
		components.QuantityAltitude,
		components.QuantityForce,
		components.QuantityAngle,
	}

	for _, sys := range systems {
		for _, q := range quantities {
			for _, bad := range nonFinite {
				if got := components.FromSI(sys, q, bad); got != 0 {
					t.Fatalf("FromSI(%v, %d, %v) = %v, want 0", sys, q, bad, got)
				}
				if got := components.ToSI(sys, q, bad); got != 0 {
					t.Fatalf("ToSI(%v, %d, %v) = %v, want 0", sys, q, bad, got)
				}
				s := components.FormatUnitValue(sys, q, bad, 2)
				if strings.Contains(s, "NaN") || strings.Contains(s, "Inf") {
					t.Fatalf("FormatUnitValue leaked non-finite string: %q", s)
				}
				if !strings.HasPrefix(s, "-- ") {
					t.Fatalf("FormatUnitValue(%v, %d, %v) = %q, want '-- <unit>'", sys, q, bad, s)
				}
			}
		}
	}
}

func TestUnitSliderRowLayout(t *testing.T) {
	t.Parallel()

	for _, sys := range []units.UnitSystem{units.SystemSI, units.SystemAviation, units.SystemImperial} {
		th := theme.New()
		th.Units = sys
		var (
			fl     widget.Float
			router input.Router
			ops    op.Ops
		)
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(280, 52)),
		}
		dims, ev := components.UnitSliderRow(gtx, th, "Span", components.QuantityLength, 2, &fl, 10.0, 2.0, 30.0)
		if dims.Size.X != 280 || dims.Size.Y != 52 {
			t.Fatalf("UnitSliderRow(%v) dims = %v, want (280, 52)", sys, dims.Size)
		}
		if ev.Changed {
			t.Fatalf("UnitSliderRow(%v) unexpectedly changed on idle frame", sys)
		}
	}
}

func TestUnitSliderRowAngleInlineEntry(t *testing.T) {
	cases := []struct {
		name  string
		sys   units.UnitSystem
		input string
		want  float64 // SI radians
	}{
		{"Aviation_bare_deg", units.SystemAviation, "45", math.Pi / 4},
		{"Aviation_explicit_rad", units.SystemAviation, "1 rad", 1.0},
		{"Imperial_explicit_deg", units.SystemImperial, "90 deg", math.Pi / 2},
		{"SI_bare_rad", units.SystemSI, "0.5", 0.5},
		{"SI_explicit_deg", units.SystemSI, "45 deg", math.Pi / 4},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			th := theme.New()
			th.Units = tc.sys
			var (
				router input.Router
				ops    op.Ops
				fl     widget.Float
			)
			curSI := 0.25
			frame := func() components.SliderEvent {
				ops.Reset()
				gtx := layout.Context{
					Ops:         &ops,
					Source:      router.Source(),
					Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
					Constraints: layout.Exact(image.Pt(300, 52)),
				}
				_, ev := components.UnitSliderRow(gtx, th, "Sweep", components.QuantityAngle, 2, &fl, curSI, 0, math.Pi)
				router.Frame(&ops)
				if ev.Changed {
					curSI = ev.Value
				}
				return ev
			}

			// Mount slider and confirm idle ev.Value is in SI radians.
			idleEv := frame()
			if math.Abs(idleEv.Value-0.25) > 1e-6 {
				t.Fatalf("idle ev.Value = %g, want 0.25 rad", idleEv.Value)
			}

			// Click right-aligned readout to enter inline edit mode.
			readoutPos := f32.Pt(268, 14)
			router.Queue(
				pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: readoutPos},
				pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: readoutPos},
			)
			frame()
			frame()

			// Type input and commit with Return.
			router.Queue(
				key.EditEvent{Range: key.Range{Start: 0, End: 100}, Text: tc.input},
				key.Event{Name: key.NameReturn, State: key.Press},
			)
			ev := frame()
			if !ev.Changed || !ev.DragEnd {
				t.Fatalf("inline commit %q event = %+v, want Changed=true DragEnd=true", tc.input, ev)
			}
			if math.Abs(curSI-tc.want) > 1e-4 {
				t.Fatalf("inline %q (%v) = %g rad, want %g rad", tc.input, tc.sys, curSI, tc.want)
			}
		})
	}
}
