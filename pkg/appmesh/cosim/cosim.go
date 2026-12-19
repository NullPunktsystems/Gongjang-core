// Package cosim is a deterministic lockstep co-simulation bridge shared by
// apps on the gongjang mesh. Endpoints exchange versioned StateFrames; the
// Coordinator advances a CosimClock and steps all endpoints against a
// consistent snapshot of the previous tick, so results never depend on
// goroutine scheduling.
package cosim

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
)

// SchemaVersion tags marshalled telemetry frames.
const SchemaVersion = "cosim-frame/v1"

const (
	maxSignals   = 4096
	maxNameBytes = 128
)

// CosimClock is a fixed-step simulation clock. It counts integer ticks so
// time never accumulates floating-point drift. The zero value is unusable;
// build one with NewClock.
type CosimClock struct {
	mu   sync.Mutex
	dt   float64
	tick uint64
}

// NewClock returns a clock with step dt seconds.
func NewClock(dt float64) (*CosimClock, error) {
	if !finite(dt) || dt <= 0 {
		return nil, fmt.Errorf("cosim: invalid step %v", dt)
	}
	return &CosimClock{dt: dt}, nil
}

// Step advances one tick and returns the new tick count.
func (c *CosimClock) Step() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick++
	return c.tick
}

// Tick returns the current tick count.
func (c *CosimClock) Tick() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tick
}

// Dt returns the step length in seconds.
func (c *CosimClock) Dt() float64 { return c.dt }

// Now returns simulated seconds elapsed.
func (c *CosimClock) Now() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return float64(c.tick) * c.dt
}

// Reset rewinds the clock to tick zero.
func (c *CosimClock) Reset() {
	c.mu.Lock()
	c.tick = 0
	c.mu.Unlock()
}

// StateFrame is one endpoint's published state for one tick.
type StateFrame struct {
	Schema  string             `json:"schema_version"`
	Source  string             `json:"source"`
	Tick    uint64             `json:"tick"`
	SimTime float64            `json:"sim_time_s"`
	Signals map[string]float64 `json:"signals"`
}

// Clone returns a deep copy.
func (f StateFrame) Clone() StateFrame {
	out := f
	out.Signals = make(map[string]float64, len(f.Signals))
	for k, v := range f.Signals {
		out.Signals[k] = v
	}
	return out
}

// Validate checks schema, naming, and finiteness.
func (f *StateFrame) Validate() error {
	if f.Schema == "" {
		f.Schema = SchemaVersion
	}
	if f.Schema != SchemaVersion {
		return fmt.Errorf("cosim: unsupported schema %q", f.Schema)
	}
	if strings.TrimSpace(f.Source) == "" || len(f.Source) > maxNameBytes {
		return errors.New("cosim: frame source missing or too long")
	}
	if !finite(f.SimTime) || f.SimTime < 0 {
		return errors.New("cosim: invalid sim time")
	}
	if len(f.Signals) > maxSignals {
		return fmt.Errorf("cosim: %d signals exceeds limit %d", len(f.Signals), maxSignals)
	}
	for k, v := range f.Signals {
		if k == "" || len(k) > maxNameBytes {
			return fmt.Errorf("cosim: bad signal name %q", k)
		}
		if !finite(v) {
			return fmt.Errorf("cosim: signal %q is not finite", k)
		}
	}
	return nil
}

// MarshalFrame validates and encodes f as JSON. Map keys are emitted sorted,
// so equal frames produce identical bytes.
func MarshalFrame(f StateFrame) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(f)
}

// UnmarshalFrame decodes and validates a JSON frame.
func UnmarshalFrame(raw []byte) (StateFrame, error) {
	var f StateFrame
	if err := json.Unmarshal(raw, &f); err != nil {
		return StateFrame{}, fmt.Errorf("cosim: decode frame: %w", err)
	}
	if err := f.Validate(); err != nil {
		return StateFrame{}, err
	}
	return f, nil
}

// Hash returns the hex SHA-256 of the frame's canonical encoding.
func (f StateFrame) Hash() (string, error) {
	raw, err := MarshalFrame(f)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// BridgeEndpoint is one participant in a co-simulation, for example a plant
// model or a controller.
//
// Step receives the frames every endpoint (including itself) published on the
// previous tick, keyed by endpoint ID, and returns its signals for this tick.
// Step may run concurrently with other endpoints' Step calls and must not
// mutate the supplied frames.
type BridgeEndpoint interface {
	ID() string
	Step(ctx context.Context, tick uint64, dt float64, inputs map[string]StateFrame) (map[string]float64, error)
}

// FuncEndpoint adapts a function to BridgeEndpoint.
type FuncEndpoint struct {
	Name string
	Fn   func(ctx context.Context, tick uint64, dt float64, inputs map[string]StateFrame) (map[string]float64, error)
}

// ID implements BridgeEndpoint.
func (e FuncEndpoint) ID() string { return e.Name }

// Step implements BridgeEndpoint.
func (e FuncEndpoint) Step(ctx context.Context, tick uint64, dt float64, in map[string]StateFrame) (map[string]float64, error) {
	return e.Fn(ctx, tick, dt, in)
}

// Coordinator runs endpoints in deterministic lockstep.
type Coordinator struct {
	clock *CosimClock

	mu        sync.Mutex
	endpoints []BridgeEndpoint
	latest    map[string]StateFrame
	trace     []map[string]StateFrame
	record    bool
}

// NewCoordinator returns a coordinator driven by clock.
func NewCoordinator(clock *CosimClock) *Coordinator {
	return &Coordinator{clock: clock, latest: map[string]StateFrame{}}
}

// Record makes the coordinator keep every tick's frames for Trace.
func (c *Coordinator) Record(on bool) {
	c.mu.Lock()
	c.record = on
	c.mu.Unlock()
}

// Register adds an endpoint. IDs must be unique and non-empty.
func (c *Coordinator) Register(ep BridgeEndpoint) error {
	if ep == nil {
		return errors.New("cosim: nil endpoint")
	}
	rawID := ep.ID()
	id := strings.TrimSpace(rawID)
	if id == "" || len(rawID) > maxNameBytes {
		return errors.New("cosim: endpoint id missing or too long")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.endpoints {
		if e.ID() == rawID || strings.TrimSpace(e.ID()) == id {
			return fmt.Errorf("cosim: duplicate endpoint %q", id)
		}
	}
	c.endpoints = append(c.endpoints, ep)
	sortEndpointsByID(c.endpoints)
	return nil
}

func sortEndpointsByID(eps []BridgeEndpoint) {
	sort.Slice(eps, func(i, j int) bool { return eps[i].ID() < eps[j].ID() })
}

// Latest returns a copy of the most recent frame from endpoint id.
func (c *Coordinator) Latest(id string) (StateFrame, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.latest[id]
	if !ok {
		return StateFrame{}, false
	}
	return f.Clone(), true
}

// Trace returns the recorded per-tick frames (empty unless Record(true)).
func (c *Coordinator) Trace() []map[string]StateFrame {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]map[string]StateFrame, len(c.trace))
	for i, m := range c.trace {
		cp := make(map[string]StateFrame, len(m))
		for k, v := range m {
			cp[k] = v.Clone()
		}
		out[i] = cp
	}
	return out
}

// Step advances the clock one tick and steps every endpoint concurrently
// against the previous tick's snapshot. The first error (by endpoint ID
// order) aborts the tick, leaving the published state and clock unchanged.
func (c *Coordinator) Step(ctx context.Context) error {
	if c == nil || c.clock == nil {
		return errors.New("cosim: nil clock")
	}
	c.mu.Lock()
	eps := append([]BridgeEndpoint(nil), c.endpoints...)
	snap := make(map[string]StateFrame, len(c.latest))
	for k, v := range c.latest {
		snap[k] = v
	}
	c.mu.Unlock()
	if len(eps) == 0 {
		return errors.New("cosim: no endpoints registered")
	}

	tick := c.clock.Tick() + 1
	dt := c.clock.Dt()
	simTime := float64(tick) * dt

	outs := make([]map[string]float64, len(eps))
	errs := make([]error, len(eps))
	var wg sync.WaitGroup
	for i, ep := range eps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					errs[i] = fmt.Errorf("endpoint panic: %v", r)
				}
			}()
			in := make(map[string]StateFrame, len(snap))
			for k, v := range snap {
				in[k] = v.Clone()
			}
			outs[i], errs[i] = ep.Step(ctx, tick, dt, in)
		}()
	}
	wg.Wait()

	frames := make(map[string]StateFrame, len(eps))
	for i, ep := range eps {
		if errs[i] != nil {
			return fmt.Errorf("cosim: endpoint %q tick %d: %w", ep.ID(), tick, errs[i])
		}
		f := StateFrame{Schema: SchemaVersion, Source: ep.ID(), Tick: tick, SimTime: simTime, Signals: outs[i]}
		if f.Signals == nil {
			f.Signals = map[string]float64{}
		}
		if err := f.Validate(); err != nil {
			return fmt.Errorf("cosim: endpoint %q tick %d: %w", ep.ID(), tick, err)
		}
		frames[ep.ID()] = f.Clone()
	}

	c.clock.Step()
	c.mu.Lock()
	for k, v := range frames {
		c.latest[k] = v
	}
	if c.record {
		c.trace = append(c.trace, frames)
	}
	c.mu.Unlock()
	return nil
}

// Run steps n ticks, stopping early on error or context cancellation.
func (c *Coordinator) Run(ctx context.Context, n int) error {
	for range n {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.Step(ctx); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Plant co-test harness
// ---------------------------------------------------------------------------

// PlantCoTest couples a plant to a controller and checks the closed loop.
// Controller outputs (the actuator signals) reach the plant one tick later,
// and plant outputs (the measurements) reach the controller one tick later.
type PlantCoTest struct {
	Plant      BridgeEndpoint
	Controller BridgeEndpoint
	Dt         float64
	Steps      int
	// Check, if set, runs after every tick with the latest frames; a non-nil
	// return fails the test at that tick.
	Check func(tick uint64, frames map[string]StateFrame) error
}

// CoTestResult summarises a harness run.
type CoTestResult struct {
	Ticks int
	// Digest is a SHA-256 over every recorded frame; two runs of a
	// deterministic setup yield equal digests.
	Digest string
	Final  map[string]StateFrame
}

// Run executes the co-test.
func (t PlantCoTest) Run(ctx context.Context) (CoTestResult, error) {
	clock, err := NewClock(t.Dt)
	if err != nil {
		return CoTestResult{}, err
	}
	if t.Steps <= 0 {
		return CoTestResult{}, errors.New("cosim: steps must be positive")
	}
	co := NewCoordinator(clock)
	co.Record(true)
	for _, ep := range []BridgeEndpoint{t.Plant, t.Controller} {
		if err := co.Register(ep); err != nil {
			return CoTestResult{}, err
		}
	}
	for range t.Steps {
		if err := ctx.Err(); err != nil {
			return CoTestResult{}, err
		}
		if err := co.Step(ctx); err != nil {
			return CoTestResult{}, err
		}
		if t.Check != nil {
			frames := map[string]StateFrame{}
			for _, ep := range []BridgeEndpoint{t.Plant, t.Controller} {
				f, _ := co.Latest(ep.ID())
				frames[ep.ID()] = f
			}
			if err := t.Check(clock.Tick(), frames); err != nil {
				return CoTestResult{}, fmt.Errorf("cosim: check failed at tick %d: %w", clock.Tick(), err)
			}
		}
	}

	h := sha256.New()
	ids := []string{t.Plant.ID(), t.Controller.ID()}
	sort.Strings(ids)
	for _, m := range co.Trace() {
		for _, id := range ids {
			raw, err := MarshalFrame(m[id])
			if err != nil {
				return CoTestResult{}, err
			}
			h.Write(raw)
		}
	}
	final := map[string]StateFrame{}
	for _, id := range ids {
		final[id], _ = co.Latest(id)
	}
	return CoTestResult{Ticks: t.Steps, Digest: hex.EncodeToString(h.Sum(nil)), Final: final}, nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
