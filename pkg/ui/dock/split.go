package dock

import (
	"image"
	"math"
	"sync"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Split ratio bounds applied when a SplitLayout leaves MinRatio/MaxRatio unset.
const (
	DefaultMinSplitRatio = 0.15
	DefaultMaxSplitRatio = 0.85
	defaultSplitRatio    = 0.5
)

// SplitPreset is one named workspace arrangement: 1 pane (single), 2 panes split
// along Axis (dual), or 4 panes in a 2x2 grid ordered TL, TR, BL, BR (quad).
type SplitPreset struct {
	ID    string
	Label string
	Axis  Axis
	Panes []PanelID
	// Ratio is the initial primary divider position in [0, 1]; 0 means 0.5.
	// Quad grids also start their horizontal divider at this ratio.
	Ratio float32
}

// SplitPane is one pane placed by SplitLayout.
type SplitPane struct {
	ID    PanelID
	Index int
	Rect  image.Rectangle
}

// SyncState is the selection and cursor shared by every pane of a split so
// cross-probing views (schematic / board / 3D, plot / viewport) stay in lockstep.
// Rev increments on every change so panes can detect updates cheaply.
type SyncState struct {
	Kind      string
	ID        string
	HasCursor bool
	CursorX   float64
	CursorY   float64
	Rev       uint64
}

type dividerDrag struct {
	active  bool
	hovered bool
	grab    float32
	last    float32
	moved   bool
}

// SplitLayout manages split presets, per-preset divider ratios with clamping,
// and synchronized selection/cursor state. It is safe for concurrent use; pane
// render callbacks run without the lock held, so they may call Select/SetCursor.
type SplitLayout struct {
	// MinRatio / MaxRatio bound divider ratios (defaults 0.15 / 0.85).
	MinRatio, MaxRatio float32
	// MinPaneDp keeps every pane at least this wide/tall when space allows.
	MinPaneDp unit.Dp

	mu      sync.Mutex
	presets []SplitPreset
	active  int
	ratios  map[string][2]float32
	shared  SyncState
	drags   [2]dividerDrag
}

// NewSplitLayout returns a layout over presets, activating the first. Presets
// whose pane count is not 1, 2, or 4 are skipped.
func NewSplitLayout(presets ...SplitPreset) *SplitLayout {
	l := &SplitLayout{ratios: make(map[string][2]float32)}
	for _, p := range presets {
		switch len(p.Panes) {
		case 1, 2, 4:
			p.Panes = append([]PanelID(nil), p.Panes...)
			l.presets = append(l.presets, p)
		}
	}
	return l
}

// Presets returns a copy of the registered presets in order.
func (l *SplitLayout) Presets() []SplitPreset {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]SplitPreset, len(l.presets))
	for i, p := range l.presets {
		p.Panes = append([]PanelID(nil), p.Panes...)
		out[i] = p
	}
	return out
}

// Active returns the active preset (zero value when none are registered).
func (l *SplitLayout) Active() SplitPreset {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, _ := l.activeLocked()
	p.Panes = append([]PanelID(nil), p.Panes...)
	return p
}

func (l *SplitLayout) activeLocked() (SplitPreset, bool) {
	if l.active < 0 || l.active >= len(l.presets) {
		return SplitPreset{}, false
	}
	return l.presets[l.active], true
}

// SetActive switches to the preset with id, keeping each preset's own divider
// ratios. It reports whether id exists.
func (l *SplitLayout) SetActive(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, p := range l.presets {
		if p.ID == id {
			if i != l.active {
				l.active = i
				l.drags = [2]dividerDrag{}
			}
			return true
		}
	}
	return false
}

func (l *SplitLayout) bounds() (float32, float32) {
	minRatio, maxRatio := l.MinRatio, l.MaxRatio
	if minRatio <= 0 || minRatio >= 0.5 {
		minRatio = DefaultMinSplitRatio
	}
	if maxRatio <= 0.5 || maxRatio >= 1 {
		maxRatio = DefaultMaxSplitRatio
	}
	return minRatio, maxRatio
}

// Ratio returns divider i (0 = primary, 1 = quad horizontal) of the active preset.
func (l *SplitLayout) Ratio(i int) float32 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ratioLocked(i)
}

func (l *SplitLayout) ratioLocked(i int) float32 {
	p, ok := l.activeLocked()
	if !ok || i < 0 || i > 1 {
		return defaultSplitRatio
	}
	minRatio, maxRatio := l.bounds()
	if r, ok := l.ratios[p.ID]; ok {
		return ClampSplitRatio(r[i], minRatio, maxRatio)
	}
	init := p.Ratio
	if init <= 0 {
		init = defaultSplitRatio
	}
	return ClampSplitRatio(init, minRatio, maxRatio)
}

// SetRatio sets divider i of the active preset, returning the clamped value.
func (l *SplitLayout) SetRatio(i int, r float32) float32 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.setRatioLocked(i, r)
}

func (l *SplitLayout) setRatioLocked(i int, r float32) float32 {
	p, ok := l.activeLocked()
	if !ok || i < 0 || i > 1 {
		return defaultSplitRatio
	}
	cur := [2]float32{l.ratioLocked(0), l.ratioLocked(1)}
	minRatio, maxRatio := l.bounds()
	cur[i] = ClampSplitRatio(r, minRatio, maxRatio)
	if l.ratios == nil {
		l.ratios = make(map[string][2]float32)
	}
	l.ratios[p.ID] = cur
	return cur[i]
}

// Select sets the synchronized selection and returns the new state.
func (l *SplitLayout) Select(kind, id string) SyncState {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.shared.Kind, l.shared.ID = kind, id
	l.shared.Rev++
	return l.shared
}

// SetCursor sets the synchronized cursor (in the panes' shared coordinate space).
// Non-finite coordinates are ignored.
func (l *SplitLayout) SetCursor(x, y float64) SyncState {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !splitFinite(x) || !splitFinite(y) {
		return l.shared
	}
	l.shared.HasCursor, l.shared.CursorX, l.shared.CursorY = true, x, y
	l.shared.Rev++
	return l.shared
}

// ClearCursor hides the synchronized cursor.
func (l *SplitLayout) ClearCursor() SyncState {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.shared.HasCursor {
		l.shared.HasCursor = false
		l.shared.Rev++
	}
	return l.shared
}

// Sync returns the current synchronized selection/cursor state.
func (l *SplitLayout) Sync() SyncState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.shared
}

// ClampSplitRatio clamps r to [minRatio, maxRatio] (bounds in either order);
// NaN/Inf yield the midpoint of the range.
func ClampSplitRatio(r, minRatio, maxRatio float32) float32 {
	floor, ceil := min(minRatio, maxRatio), max(minRatio, maxRatio)
	if math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) {
		return (floor + ceil) / 2
	}
	return max(floor, min(r, ceil))
}

// ClampDividerPx clamps the first pane's size so both panes keep at least
// minPanePx; when avail cannot fit two minimum panes it splits evenly.
func ClampDividerPx(firstPx, availPx, minPanePx int) int {
	if availPx <= 0 {
		return 0
	}
	minPanePx = max(minPanePx, 0)
	if availPx < 2*minPanePx {
		return availPx / 2
	}
	return max(minPanePx, min(firstPx, availPx-minPanePx))
}

// splitSpan divides span [start, end) at ratio leaving dividerPx between the parts.
func splitSpan(start, end int, ratio float32, dividerPx, minPanePx int) (firstEnd, secondStart int) {
	avail := max(0, end-start-dividerPx)
	first := ClampDividerPx(int(math.Round(float64(avail)*float64(ratio))), avail, minPanePx)
	return start + first, start + first + min(dividerPx, end-start)
}

// PaneRects places the active preset's panes inside bounds with dividerPx
// hairlines between them. Divider rects are returned in order (primary first).
func (l *SplitLayout) PaneRects(bounds image.Rectangle, dividerPx, minPanePx int) ([]SplitPane, []image.Rectangle) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.paneRectsLocked(bounds, dividerPx, minPanePx)
}

func (l *SplitLayout) paneRectsLocked(b image.Rectangle, dividerPx, minPanePx int) ([]SplitPane, []image.Rectangle) {
	p, ok := l.activeLocked()
	if !ok || b.Empty() {
		return nil, nil
	}
	dividerPx = max(dividerPx, 0)
	pane := func(i int, r image.Rectangle) SplitPane {
		return SplitPane{ID: p.Panes[i], Index: i, Rect: r}
	}
	var panes []SplitPane
	var dividers []image.Rectangle
	switch len(p.Panes) {
	case 1:
		panes = []SplitPane{pane(0, b)}
	case 2:
		if p.Axis == AxisVertical {
			e, s := splitSpan(b.Min.Y, b.Max.Y, l.ratioLocked(0), dividerPx, minPanePx)
			panes = []SplitPane{
				pane(0, image.Rect(b.Min.X, b.Min.Y, b.Max.X, e)),
				pane(1, image.Rect(b.Min.X, s, b.Max.X, b.Max.Y)),
			}
			dividers = []image.Rectangle{image.Rect(b.Min.X, e, b.Max.X, s)}
			break
		}
		e, s := splitSpan(b.Min.X, b.Max.X, l.ratioLocked(0), dividerPx, minPanePx)
		panes = []SplitPane{
			pane(0, image.Rect(b.Min.X, b.Min.Y, e, b.Max.Y)),
			pane(1, image.Rect(s, b.Min.Y, b.Max.X, b.Max.Y)),
		}
		dividers = []image.Rectangle{image.Rect(e, b.Min.Y, s, b.Max.Y)}
	default: // 4: 2x2 grid TL, TR, BL, BR
		xe, xs := splitSpan(b.Min.X, b.Max.X, l.ratioLocked(0), dividerPx, minPanePx)
		ye, ys := splitSpan(b.Min.Y, b.Max.Y, l.ratioLocked(1), dividerPx, minPanePx)
		panes = []SplitPane{
			pane(0, image.Rect(b.Min.X, b.Min.Y, xe, ye)),
			pane(1, image.Rect(xs, b.Min.Y, b.Max.X, ye)),
			pane(2, image.Rect(b.Min.X, ys, xe, b.Max.Y)),
			pane(3, image.Rect(xs, ys, b.Max.X, b.Max.Y)),
		}
		dividers = []image.Rectangle{
			image.Rect(xe, b.Min.Y, xs, b.Max.Y),
			image.Rect(b.Min.X, ye, b.Max.X, ys),
		}
	}
	return panes, dividers
}

// dividerVertical reports whether divider i of p is a vertical line (dragged along X).
func dividerVertical(p SplitPreset, i int) bool {
	if len(p.Panes) == 4 {
		return i == 0
	}
	return p.Axis != AxisVertical
}

// Layout renders the active preset filling gtx.Constraints.Max. Each pane is
// clipped to its rect and drawn by renderPane; dividers are 1px hairlines with a
// 5dp drag handle that turns into a 2px accent line while hovered or dragged.
func (l *SplitLayout) Layout(gtx layout.Context, th *theme.Theme, renderPane func(gtx layout.Context, pane SplitPane) layout.Dimensions) layout.Dimensions {
	size := gtx.Constraints.Max
	bounds := image.Rectangle{Max: size}
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect(bounds).Op())

	minPane := gtx.Dp(l.MinPaneDp)
	l.mu.Lock()
	preset, _ := l.activeLocked()
	panes, dividers := l.paneRectsLocked(bounds, 1, minPane)
	l.mu.Unlock()

	for _, pn := range panes {
		if pn.Rect.Empty() || renderPane == nil {
			continue
		}
		off := op.Offset(pn.Rect.Min).Push(gtx.Ops)
		cl := clip.Rect{Max: pn.Rect.Size()}.Push(gtx.Ops)
		pgtx := gtx
		pgtx.Constraints = layout.Exact(pn.Rect.Size())
		renderPane(pgtx, pn)
		cl.Pop()
		off.Pop()
	}

	handle := gtx.Dp(unit.Dp(5))
	for i, d := range dividers {
		l.layoutDivider(gtx, th, preset, i, d, size, handle)
	}
	return layout.Dimensions{Size: size}
}

func (l *SplitLayout) layoutDivider(gtx layout.Context, th *theme.Theme, preset SplitPreset, i int, line image.Rectangle, size image.Point, handle int) {
	vertical := dividerVertical(preset, i)
	var hit image.Rectangle
	cursor := pointer.CursorRowResize
	avail := size.Y - 1
	if vertical {
		c := (line.Min.X + line.Max.X) / 2
		hit = image.Rect(c-handle/2, line.Min.Y, c-handle/2+handle, line.Max.Y)
		cursor = pointer.CursorColResize
		avail = size.X - 1
	} else {
		c := (line.Min.Y + line.Max.Y) / 2
		hit = image.Rect(line.Min.X, c-handle/2, line.Max.X, c-handle/2+handle)
	}

	l.mu.Lock()
	drag := &l.drags[i]
	off := op.Offset(hit.Min).Push(gtx.Ops)
	area := clip.Rect{Max: hit.Size()}.Push(gtx.Ops)
	event.Op(gtx.Ops, drag)
	cursor.Add(gtx.Ops)
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: drag,
			Kinds:  pointer.Enter | pointer.Leave | pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		along := pe.Position.Y
		if vertical {
			along = pe.Position.X
		}
		switch pe.Kind {
		case pointer.Enter:
			drag.hovered = true
		case pointer.Leave:
			drag.hovered = false
		case pointer.Press:
			if pe.Buttons.Contain(pointer.ButtonPrimary) {
				drag.active, drag.grab, drag.moved = true, along, false
			}
		case pointer.Drag:
			if drag.active {
				// Positions are local to this frame's handle; only the latest counts.
				drag.last, drag.moved = along, true
			}
		case pointer.Release, pointer.Cancel:
			drag.active = false
		}
	}
	area.Pop()
	off.Pop()
	if drag.moved && avail > 0 {
		delta := (drag.last - drag.grab) / float32(avail)
		l.setRatioLocked(i, l.ratioLocked(i)+delta)
		drag.moved = false
	}
	highlight := drag.active || drag.hovered
	l.mu.Unlock()

	col := th.Pal.BorderSubtle
	if highlight {
		col = th.Pal.AccentPrimary
		if vertical {
			line = image.Rect(line.Min.X, line.Min.Y, line.Min.X+2, line.Max.Y)
		} else {
			line = image.Rect(line.Min.X, line.Min.Y, line.Max.X, line.Min.Y+2)
		}
	}
	paint.FillShape(gtx.Ops, col, clip.Rect(line).Op())
}

func splitFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
