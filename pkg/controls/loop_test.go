package controls_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/controls"
)

func TestPIDController_AntiWindupAndReset(t *testing.T) {
	t.Parallel()

	pid := controls.PIDController{
		Kp:     1.0,
		Ki:     2.0,
		Kd:     0.1,
		OutMin: -5.0,
		OutMax: 5.0,
	}

	// Drive saturated for many steps; output must stay clamped and integrator must not wind up.
	var out float64
	for i := 0; i < 200; i++ {
		out = pid.Step(100.0, 0.0, 0.01)
		if out != 5.0 {
			t.Fatalf("step %d: expected saturated output 5.0, got %v", i, out)
		}
	}

	// Once measured jumps slightly above setpoint, a non-wound-up controller drops quickly.
	out = pid.Step(100.0, 102.0, 0.01)
	if out >= 5.0 {
		t.Fatalf("expected controller to leave upper saturation immediately, got %v", out)
	}

	pid.Reset()
	if got := pid.Step(1.0, 1.0, 0.01); got != 0 {
		t.Fatalf("expected 0 output after Reset with zero error, got %v", got)
	}
}

func TestPIDController_DerivativeOnMeasurementNoKick(t *testing.T) {
	t.Parallel()

	pid := controls.PIDController{
		Kp:         0,
		Ki:         0,
		Kd:         1.0,
		DerivAlpha: 0.5,
	}

	// First step initializes prevMeasured with zero derivative kick.
	if got := pid.Step(10.0, 2.0, 0.01); got != 0 {
		t.Fatalf("expected 0 initial derivative output, got %v", got)
	}
	// Pure setpoint step with constant measurement must produce zero derivative kick.
	if got := pid.Step(100.0, 2.0, 0.01); got != 0 {
		t.Fatalf("expected 0 derivative kick on setpoint change, got %v", got)
	}
	// Measurement rising from 2.0 to 3.0 over 0.1s gives rawDeriv = -10, filtered = -5.
	got := pid.Step(100.0, 3.0, 0.1)
	if math.Abs(got-(-5.0)) > 1e-12 {
		t.Fatalf("expected filtered derivative output -5.0, got %v", got)
	}
}

func TestPIDController_NaNSafety(t *testing.T) {
	t.Parallel()

	pid := controls.PIDController{Kp: 2.0, Ki: 0.5, Kd: 0.1, OutMin: -10, OutMax: 10}
	good := pid.Step(5.0, 3.0, 0.01)
	if math.IsNaN(good) || math.IsInf(good, 0) {
		t.Fatalf("expected finite output, got %v", good)
	}

	for _, tc := range []struct {
		sp, meas, dt float64
	}{
		{math.NaN(), 3.0, 0.01},
		{5.0, math.NaN(), 0.01},
		{5.0, 3.0, math.NaN()},
		{5.0, 3.0, 0},
		{5.0, 3.0, -0.01},
		{math.Inf(1), 3.0, 0.01},
	} {
		if got := pid.Step(tc.sp, tc.meas, tc.dt); got != good {
			t.Fatalf("Step(%v,%v,%v) = %v, want held output %v", tc.sp, tc.meas, tc.dt, got, good)
		}
	}
}

func TestRateLimiter_SymmetricAsymmetricAndLimits(t *testing.T) {
	t.Parallel()

	sym := controls.RateLimiter{MaxRiseRate: 10.0, Min: -5.0, Max: 5.0}
	if got := sym.Step(4.0, 0.1); math.Abs(got-1.0) > 1e-12 {
		t.Fatalf("symmetric rise: got %v, want 1.0", got)
	}
	if got := sym.Step(-4.0, 0.1); math.Abs(got-0.0) > 1e-12 {
		t.Fatalf("symmetric fall: got %v, want 0.0", got)
	}
	if got := sym.Step(100.0, 1.0); got != 5.0 {
		t.Fatalf("position clamp max: got %v, want 5.0", got)
	}

	asym := controls.RateLimiter{MaxRiseRate: 20.0, MaxFallRate: 5.0}
	if got := asym.Step(10.0, 0.1); math.Abs(got-2.0) > 1e-12 {
		t.Fatalf("asymmetric rise: got %v, want 2.0", got)
	}
	if got := asym.Step(0.0, 0.1); math.Abs(got-1.5) > 1e-12 {
		t.Fatalf("asymmetric fall: got %v, want 1.5", got)
	}

	// Non-finite and non-positive dt preserve state.
	if got := asym.Step(math.NaN(), 0.1); math.Abs(got-1.5) > 1e-12 {
		t.Fatalf("NaN target changed state to %v", got)
	}
	if got := asym.Step(0.0, -0.1); math.Abs(got-1.5) > 1e-12 {
		t.Fatalf("negative dt changed state to %v", got)
	}

	asym.Reset(3.25)
	if got := asym.Value(); got != 3.25 {
		t.Fatalf("Reset/Value = %v, want 3.25", got)
	}
}

func TestBiquadNotch_AttenuatesCenterPassesOthers(t *testing.T) {
	t.Parallel()

	const (
		sampleHz = 1000.0
		notchHz  = 60.0
		q        = 5.0
		n        = 2000
		start    = 1000 // measure steady-state RMS after transient settles
	)

	measureRMS := func(freqHz float64) float64 {
		f := controls.NewBiquadNotch(notchHz, q, sampleHz)
		sumSq := 0.0
		count := 0
		for i := 0; i < n; i++ {
			x := math.Sin(2.0 * math.Pi * freqHz * float64(i) / sampleHz)
			y := f.Step(x)
			if i >= start {
				sumSq += y * y
				count++
			}
		}
		return math.Sqrt(sumSq / float64(count))
	}

	inRMS := 1.0 / math.Sqrt2
	notchRMS := measureRMS(notchHz)
	lowRMS := measureRMS(5.0)
	highRMS := measureRMS(300.0)

	if notchRMS/inRMS > 0.05 {
		t.Fatalf("notch failed to attenuate %v Hz: gain = %v", notchHz, notchRMS/inRMS)
	}
	if lowRMS/inRMS < 0.95 {
		t.Fatalf("notch attenuated low passband (5 Hz): gain = %v", lowRMS/inRMS)
	}
	if highRMS/inRMS < 0.95 {
		t.Fatalf("notch attenuated high passband (300 Hz): gain = %v", highRMS/inRMS)
	}

	// Invalid parameters yield unity passthrough; NaN returns 0 without state corruption.
	pass := controls.NewBiquadNotch(600.0, 5.0, sampleHz) // above Nyquist
	if got := pass.Step(0.75); got != 0.75 {
		t.Fatalf("passthrough Step(0.75) = %v, want 0.75", got)
	}
	if got := pass.Step(math.NaN()); got != 0 {
		t.Fatalf("Step(NaN) = %v, want 0", got)
	}
}

func TestStepResponseMetrics(t *testing.T) {
	t.Parallel()

	// Closed-loop style underdamped step response toward target 1.0.
	tSamples := []float64{0, 0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 1.0}
	ySamples := []float64{0, 0.1, 0.5, 0.9, 1.2, 1.08, 0.99, 1.01, 1.0, 0.995}

	m := controls.StepResponseMetrics(tSamples, ySamples, 1.0)
	if math.Abs(m.RiseTime-0.2) > 1e-12 {
		t.Errorf("RiseTime = %v, want 0.2", m.RiseTime)
	}
	if math.Abs(m.OvershootPct-20.0) > 1e-12 {
		t.Errorf("OvershootPct = %v, want 20.0", m.OvershootPct)
	}
	if math.Abs(m.SettlingTime2Pct-0.6) > 1e-12 {
		t.Errorf("SettlingTime2Pct = %v, want 0.6", m.SettlingTime2Pct)
	}
	if math.Abs(m.SteadyStateErr-0.005) > 1e-12 {
		t.Errorf("SteadyStateErr = %v, want 0.005", m.SteadyStateErr)
	}

	// Empty / mismatched / NaN target return zero metrics.
	if z := controls.StepResponseMetrics(nil, nil, 1.0); z != (controls.StepMetrics{}) {
		t.Errorf("expected zero metrics for empty slices, got %+v", z)
	}
	if z := controls.StepResponseMetrics([]float64{0}, []float64{0, 1}, 1.0); z != (controls.StepMetrics{}) {
		t.Errorf("expected zero metrics for mismatched slices, got %+v", z)
	}
	if z := controls.StepResponseMetrics(tSamples, ySamples, math.NaN()); z != (controls.StepMetrics{}) {
		t.Errorf("expected zero metrics for NaN target, got %+v", z)
	}
}

func BenchmarkPIDStep(b *testing.B) {
	pid := controls.PIDController{
		Kp:         1.5,
		Ki:         0.8,
		Kd:         0.2,
		OutMin:     -10.0,
		OutMax:     10.0,
		DerivAlpha: 0.25,
	}
	b.ReportAllocs()
	var sink float64
	for i := 0; i < b.N; i++ {
		sink = pid.Step(1.0, float64(i&1)*0.1, 0.001)
	}
	_ = sink
}
