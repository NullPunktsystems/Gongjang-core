package cosim

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
)

// integrator plant: x[k+1] = x[k] + u*dt, where u comes from the controller's previous frame.
func plant(x0 float64) BridgeEndpoint {
	x := x0
	return FuncEndpoint{Name: "plant", Fn: func(_ context.Context, tick uint64, dt float64, in map[string]StateFrame) (map[string]float64, error) {
		if c, ok := in["ctrl"]; ok {
			x += c.Signals["u"] * dt
		}
		return map[string]float64{"x": x}, nil
	}}
}

func pController(k, ref float64) BridgeEndpoint {
	return FuncEndpoint{Name: "ctrl", Fn: func(_ context.Context, _ uint64, _ float64, in map[string]StateFrame) (map[string]float64, error) {
		x := 0.0
		if p, ok := in["plant"]; ok {
			x = p.Signals["x"]
		}
		return map[string]float64{"u": k * (ref - x)}, nil
	}}
}

func TestClock(t *testing.T) {
	if _, err := NewClock(0); err == nil {
		t.Fatal("zero dt accepted")
	}
	if _, err := NewClock(math.NaN()); err == nil {
		t.Fatal("NaN dt accepted")
	}
	c, _ := NewClock(0.25)
	for range 4 {
		c.Step()
	}
	if c.Tick() != 4 || c.Now() != 1.0 {
		t.Fatalf("tick=%d now=%v", c.Tick(), c.Now())
	}
	c.Reset()
	if c.Tick() != 0 {
		t.Fatal("reset failed")
	}
}

func TestFrameRoundTripAndValidation(t *testing.T) {
	f := StateFrame{Source: "a", Tick: 3, SimTime: 0.3, Signals: map[string]float64{"b": 2, "a": 1}}
	raw, err := MarshalFrame(f)
	if err != nil {
		t.Fatal(err)
	}
	g, err := UnmarshalFrame(raw)
	if err != nil {
		t.Fatal(err)
	}
	if g.Schema != SchemaVersion || g.Signals["b"] != 2 || g.Tick != 3 {
		t.Fatalf("round trip: %+v", g)
	}
	h1, _ := f.Hash()
	h2, _ := g.Hash()
	if h1 != h2 || len(h1) != 64 {
		t.Fatalf("hash mismatch %s %s", h1, h2)
	}

	bad := []StateFrame{
		{Source: "", Signals: map[string]float64{}},
		{Source: "a", Signals: map[string]float64{"x": math.Inf(1)}},
		{Source: "a", SimTime: -1},
		{Source: "a", Schema: "other/v9"},
		{Source: "a", Signals: map[string]float64{"": 1}},
	}
	for i, b := range bad {
		if _, err := MarshalFrame(b); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
	if _, err := UnmarshalFrame([]byte("{")); err == nil {
		t.Error("malformed JSON accepted")
	}
}

func TestLockstepOneTickLatency(t *testing.T) {
	clock, _ := NewClock(0.1)
	co := NewCoordinator(clock)
	if err := co.Step(context.Background()); err == nil {
		t.Fatal("step with no endpoints should fail")
	}
	if err := co.Register(plant(1)); err != nil {
		t.Fatal(err)
	}
	if err := co.Register(plant(1)); err == nil {
		t.Fatal("duplicate id accepted")
	}
	if err := co.Register(pController(2, 0)); err != nil {
		t.Fatal(err)
	}
	if err := co.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Tick 1: nobody has published yet, so plant stays at 1 and u = 2*(0-0) = 0.
	p, _ := co.Latest("plant")
	c, _ := co.Latest("ctrl")
	if p.Signals["x"] != 1 || c.Signals["u"] != 0 || p.Tick != 1 {
		t.Fatalf("tick1 plant=%v ctrl=%v", p, c)
	}
	if err := co.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Tick 2: ctrl saw x=1 on tick 1 -> u = -2 at tick 2; plant used tick-1 u=0.
	c, _ = co.Latest("ctrl")
	if c.Signals["u"] != -2 {
		t.Fatalf("tick2 u = %v", c.Signals["u"])
	}
	if math.Abs(c.SimTime-0.2) > 1e-12 {
		t.Fatalf("sim time %v", c.SimTime)
	}
}

func TestEndpointErrorLeavesStateUntouched(t *testing.T) {
	clock, _ := NewClock(1)
	co := NewCoordinator(clock)
	boom := errors.New("boom")
	_ = co.Register(FuncEndpoint{Name: "bad", Fn: func(context.Context, uint64, float64, map[string]StateFrame) (map[string]float64, error) {
		return nil, boom
	}})
	_ = co.Register(plant(0))
	err := co.Step(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if clock.Tick() != 0 {
		t.Fatal("clock advanced on failure")
	}
	if _, ok := co.Latest("plant"); ok {
		t.Fatal("partial frames published on failure")
	}
}

func TestNonFiniteOutputRejected(t *testing.T) {
	clock, _ := NewClock(1)
	co := NewCoordinator(clock)
	_ = co.Register(FuncEndpoint{Name: "nan", Fn: func(context.Context, uint64, float64, map[string]StateFrame) (map[string]float64, error) {
		return map[string]float64{"v": math.NaN()}, nil
	}})
	if err := co.Step(context.Background()); err == nil {
		t.Fatal("NaN output accepted")
	}
}

func TestRunCancel(t *testing.T) {
	clock, _ := NewClock(1)
	co := NewCoordinator(clock)
	_ = co.Register(plant(0))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := co.Run(ctx, 5); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestPlantCoTestConvergesAndIsDeterministic(t *testing.T) {
	run := func() CoTestResult {
		res, err := PlantCoTest{
			Plant: plant(1), Controller: pController(2, 0), Dt: 0.05, Steps: 400,
		}.Run(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	a, b := run(), run()
	if a.Digest != b.Digest || a.Digest == "" {
		t.Fatalf("non-deterministic digest %q vs %q", a.Digest, b.Digest)
	}
	if x := a.Final["plant"].Signals["x"]; math.Abs(x) > 1e-3 {
		t.Fatalf("did not converge: x = %v", x)
	}
}

func TestPlantCoTestCheckFailure(t *testing.T) {
	_, err := PlantCoTest{
		Plant: plant(1), Controller: pController(2, 0), Dt: 0.1, Steps: 50,
		Check: func(tick uint64, f map[string]StateFrame) error {
			if tick == 7 {
				return errors.New("limit")
			}
			return nil
		},
	}.Run(context.Background())
	if err == nil {
		t.Fatal("expected check failure")
	}
	if _, err := (PlantCoTest{Plant: plant(0), Controller: pController(1, 0), Dt: 0, Steps: 1}).Run(context.Background()); err == nil {
		t.Fatal("bad dt accepted")
	}
}

// Exercised under -race: many endpoints stepping concurrently.
func TestManyEndpointsRace(t *testing.T) {
	clock, _ := NewClock(0.01)
	co := NewCoordinator(clock)
	co.Record(true)
	for i := range 16 {
		name := string(rune('a' + i))
		_ = co.Register(FuncEndpoint{Name: name, Fn: func(_ context.Context, tick uint64, _ float64, in map[string]StateFrame) (map[string]float64, error) {
			sum := 0.0
			for _, f := range in {
				sum += f.Signals["v"]
			}
			return map[string]float64{"v": sum/16 + 1}, nil
		}})
	}
	go func() {
		for range 50 {
			co.Latest("a")
			co.Trace()
		}
	}()
	if err := co.Run(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	if len(co.Trace()) != 100 {
		t.Fatal("trace length")
	}
}

func TestNilClockEndpointPanicAndLongPaddedID(t *testing.T) {
	nilCo := NewCoordinator(nil)
	_ = nilCo.Register(plant(0))
	if err := nilCo.Step(context.Background()); err == nil {
		t.Fatal("expected error when coordinator clock is nil")
	}

	clock, _ := NewClock(0.1)
	co := NewCoordinator(clock)
	paddedLong := strings.Repeat(" ", maxNameBytes) + "a"
	if err := co.Register(FuncEndpoint{Name: paddedLong, Fn: func(context.Context, uint64, float64, map[string]StateFrame) (map[string]float64, error) {
		return nil, nil
	}}); err == nil {
		t.Fatal("expected >maxNameBytes raw endpoint ID to be rejected at Register")
	}
	_ = co.Register(plant(1))
	if err := co.Register(FuncEndpoint{Name: " plant ", Fn: func(context.Context, uint64, float64, map[string]StateFrame) (map[string]float64, error) {
		return nil, nil
	}}); err == nil {
		t.Fatal("expected whitespace-padded duplicate endpoint ID to be rejected")
	}

	_ = co.Register(FuncEndpoint{Name: "panicker", Fn: func(context.Context, uint64, float64, map[string]StateFrame) (map[string]float64, error) {
		panic("solver exploded")
	}})
	err := co.Step(context.Background())
	if err == nil || !strings.Contains(err.Error(), "endpoint panic") {
		t.Fatalf("expected recovered endpoint panic error, got %v", err)
	}
	if clock.Tick() != 0 {
		t.Fatal("clock must not advance when an endpoint panics")
	}
}
