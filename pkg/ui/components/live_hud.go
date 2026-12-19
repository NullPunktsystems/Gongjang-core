package components

import (
	"image"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const (
	defaultLiveHUDHz = 10.0
	minLiveHUDHz     = 1.0
	maxLiveHUDHz     = 120.0

	frameTimerCap      = 128
	maxValidFrameDelta = 2 * time.Second
)

// LiveHUDWindow is satisfied directly by *santokki/app.Window so LiveHUDTicker
// can delegate coalesced periodic invalidation to Santokki's native zero-idle
// window ticker.
type LiveHUDWindow interface {
	SetLiveHUDRate(hz float64)
}

// LiveHUDTicker schedules throttled Gio redraw invalidations for always-updating
// telemetry overlays (such as FPS or live sensor counters) without spinning the
// UI loop at 100% CPU when the rest of the application is idle.
type LiveHUDTicker struct {
	interval      time.Duration
	hz            float64
	paused        bool
	lastScheduled time.Time
	ticks         uint64
	win           LiveHUDWindow
}

// AttachWindow binds a Santokki app.Window so SetHz and SetPaused drive
// Window.SetLiveHUDRate directly (0 idle goroutines when paused).
func (t *LiveHUDTicker) AttachWindow(win LiveHUDWindow) {
	t.win = win
	t.syncWindowRate()
}

func (t *LiveHUDTicker) syncWindowRate() {
	if t.win == nil {
		return
	}
	if t.paused {
		t.win.SetLiveHUDRate(0)
		return
	}
	t.win.SetLiveHUDRate(t.Hz())
}

// NewLiveHUDTicker creates a ticker clamped to [1, 120] Hz (default 10 Hz).
func NewLiveHUDTicker(hz float64) LiveHUDTicker {
	t := LiveHUDTicker{}
	t.SetHz(hz)
	return t
}

// SetHz updates the target refresh frequency, clamping invalid or out-of-range
// values safely into [1, 120] Hz.
func (t *LiveHUDTicker) SetHz(hz float64) {
	if math.IsNaN(hz) || math.IsInf(hz, 0) || hz <= 0 {
		hz = defaultLiveHUDHz
	}
	if hz < minLiveHUDHz {
		hz = minLiveHUDHz
	} else if hz > maxLiveHUDHz {
		hz = maxLiveHUDHz
	}
	t.hz = hz
	t.interval = time.Duration(float64(time.Second) / hz)
	if t.interval < time.Millisecond {
		t.interval = time.Millisecond
	}
	t.syncWindowRate()
}

// Hz returns the configured refresh frequency in Hertz.
func (t *LiveHUDTicker) Hz() float64 {
	if t.hz <= 0 {
		return defaultLiveHUDHz
	}
	return t.hz
}

// Interval returns the duration between scheduled HUD invalidations.
func (t *LiveHUDTicker) Interval() time.Duration {
	if t.interval <= 0 {
		return time.Second / time.Duration(defaultLiveHUDHz)
	}
	return t.interval
}

// SetPaused pauses or resumes scheduled invalidations.
func (t *LiveHUDTicker) SetPaused(paused bool) {
	t.paused = paused
	t.syncWindowRate()
}

// Paused reports whether scheduled invalidations are currently paused.
func (t *LiveHUDTicker) Paused() bool {
	return t.paused
}

// Ticks returns the number of invalidation commands emitted.
func (t *LiveHUDTicker) Ticks() uint64 {
	return t.ticks
}

// Schedule emits a throttled op.InvalidateCmd on gtx unless paused. It clamps
// monotonically against gtx.Now so clock jitter never schedules in the past or
// triggers a tight redraw spin.
func (t *LiveHUDTicker) Schedule(gtx layout.Context) (next time.Time, scheduled bool) {
	if t.paused {
		return time.Time{}, false
	}
	// When bound to a Santokki app.Window, Window.SetLiveHUDRate already drives
	// coalesced invalidation natively without per-frame op.InvalidateCmd churn.
	if t.win != nil {
		t.ticks++
		return time.Time{}, true
	}
	iv := t.Interval()
	now := gtx.Now
	if now.IsZero() {
		now = time.Now()
	}
	next = now.Add(iv)
	if !t.lastScheduled.IsZero() && !next.After(t.lastScheduled) {
		next = t.lastScheduled.Add(iv)
	}
	t.lastScheduled = next
	t.ticks++
	if gtx.Ops != nil {
		gtx.Execute(op.InvalidateCmd{At: next})
	}
	return next, true
}

// FrameStats summarizes rolling frame timing metrics.
type FrameStats struct {
	FPS     float64
	P50Ms   float64
	P99Ms   float64
	LastMs  float64
	Samples int
}

// FrameTimer tracks rolling frame durations in a fixed-capacity ring buffer
// with zero heap allocations per frame.
type FrameTimer struct {
	ring    [frameTimerCap]time.Duration
	scratch [frameTimerCap]time.Duration
	lastNow time.Time
	head    int
	count   int
	lastDT  time.Duration
}

// Record records a new frame timestamp and returns the clamped delta duration.
func (ft *FrameTimer) Record(now time.Time) time.Duration {
	if now.IsZero() {
		return 0
	}
	if ft.lastNow.IsZero() {
		ft.lastNow = now
		return 0
	}
	dt := now.Sub(ft.lastNow)
	ft.lastNow = now
	if dt <= 0 || dt > maxValidFrameDelta {
		return 0
	}
	ft.RecordDuration(dt)
	return dt
}

// RecordDuration appends a frame duration directly into the rolling ring.
func (ft *FrameTimer) RecordDuration(dt time.Duration) {
	if dt <= 0 || dt > maxValidFrameDelta {
		return
	}
	ft.ring[ft.head] = dt
	ft.head = (ft.head + 1) % frameTimerCap
	if ft.count < frameTimerCap {
		ft.count++
	}
	ft.lastDT = dt
}

// Reset clears all recorded frame samples.
func (ft *FrameTimer) Reset() {
	ft.lastNow = time.Time{}
	ft.head = 0
	ft.count = 0
	ft.lastDT = 0
}

// Stats computes FPS, p50, and p99 milliseconds without allocating on the heap.
func (ft *FrameTimer) Stats() FrameStats {
	n := ft.count
	if n == 0 {
		return FrameStats{}
	}
	buf := ft.scratch[:n]
	copy(buf, ft.ring[:n])
	slices.Sort(buf)

	p50 := buf[n/2]
	p99Idx := (n*99 - 1) / 100
	if p99Idx < 0 {
		p99Idx = 0
	} else if p99Idx >= n {
		p99Idx = n - 1
	}
	p99 := buf[p99Idx]

	var sum time.Duration
	for i := range n {
		sum += buf[i]
	}
	avgSec := sum.Seconds() / float64(n)
	fps := 0.0
	if avgSec > 0 {
		fps = 1.0 / avgSec
	}
	return FrameStats{
		FPS:     fps,
		P50Ms:   float64(p50) / float64(time.Millisecond),
		P99Ms:   float64(p99) / float64(time.Millisecond),
		LastMs:  float64(ft.lastDT) / float64(time.Millisecond),
		Samples: n,
	}
}

// AppendCompact formats the current frame stats into dst using strconv
// (zero fmt.Sprintf allocations): "60.0 FPS | p50 16.6ms | p99 18.2ms".
func (ft *FrameTimer) AppendCompact(dst []byte) []byte {
	st := ft.Stats()
	if st.Samples == 0 {
		return append(dst, "--.- FPS | p50 --.-ms"...)
	}
	dst = strconv.AppendFloat(dst, st.FPS, 'f', 1, 64)
	dst = append(dst, " FPS | p50 "...)
	dst = strconv.AppendFloat(dst, st.P50Ms, 'f', 1, 64)
	dst = append(dst, "ms | p99 "...)
	dst = strconv.AppendFloat(dst, st.P99Ms, 'f', 1, 64)
	dst = append(dst, "ms"...)
	return dst
}

// TabularFPSOverlay renders a compact, throttled industrial FPS & frame-time
// HUD badge backed by LiveHUDTicker and FrameTimer with a reusable [64]byte
// formatting buffer.
type TabularFPSOverlay struct {
	Ticker   LiveHUDTicker
	Timer    FrameTimer
	buf      [64]byte
	lastText string
	lastEmit time.Time
}

// NewTabularFPSOverlay constructs an FPS HUD overlay refreshing at hz (default 10 Hz).
func NewTabularFPSOverlay(hz float64) *TabularFPSOverlay {
	return &TabularFPSOverlay{
		Ticker: NewLiveHUDTicker(hz),
	}
}

// Update records a frame timestamp and refreshes the cached text buffer only
// when the ticker interval has elapsed (avoiding string churn every frame).
func (o *TabularFPSOverlay) Update(now time.Time) string {
	o.Timer.Record(now)
	iv := o.Ticker.Interval()
	if o.lastText == "" || o.lastEmit.IsZero() || now.Sub(o.lastEmit) >= iv {
		b := o.Timer.AppendCompact(o.buf[:0])
		o.lastText = string(b)
		o.lastEmit = now
	}
	return o.lastText
}

// Layout records the frame, schedules the next throttled HUD invalidation, and
// paints a compact monospace badge using theme tokens and the >= 12sp floor.
func (o *TabularFPSOverlay) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	now := gtx.Now
	if now.IsZero() {
		now = time.Now()
	}
	txt := o.Update(now)
	o.Ticker.Schedule(gtx)

	padX := gtx.Dp(unit.Dp(8))
	padY := gtx.Dp(unit.Dp(4))

	macro := op.Record(gtx.Ops)
	lbl := LabelStyle{
		Text:     txt,
		Color:    th.Pal.TextPrimary,
		TextSize: minTextSizeSp,
		Font:     font.Font{Typeface: font.Typeface("monospace")},
		MaxLines: 1,
	}
	cgtx := gtx
	cgtx.Constraints.Min = image.Point{}
	if cgtx.Constraints.Max.X > 2*padX {
		cgtx.Constraints.Max.X -= 2 * padX
	}
	dims := lbl.Layout(cgtx, th)
	call := macro.Stop()

	boxSize := image.Pt(dims.Size.X+2*padX, dims.Size.Y+2*padY)
	rr := gtx.Dp(unit.Dp(4))
	rect := image.Rectangle{Max: boxSize}

	stack := clip.RRect{Rect: rect, SE: rr, SW: rr, NW: rr, NE: rr}.Push(gtx.Ops)
	paint.ColorOp{Color: th.Pal.BgElevated}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	stack.Pop()

	stroke := clip.Stroke{
		Path:  clip.RRect{Rect: rect, SE: rr, SW: rr, NW: rr, NE: rr}.Path(gtx.Ops),
		Width: 1,
	}.Op().Push(gtx.Ops)
	paint.ColorOp{Color: th.Pal.BorderSubtle}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	stroke.Pop()

	off := op.Offset(image.Pt(padX, padY)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()

	return layout.Dimensions{Size: boxSize}
}
