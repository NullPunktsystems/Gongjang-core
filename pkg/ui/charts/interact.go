package charts

import (
	"fmt"
	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/Gongjang-core/pkg/plot"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"time"
)

const (
	pinUnpinRadiusPx  = 14.0
	scatterSnapDistPx = 14.0
	maxTooltipSeries  = 6

	minZoomFactor = 0.82
	maxZoomFactor = 1.22
	minViewSpan   = 1e-9

	doubleClickMaxInterval = 400 * time.Millisecond
	doubleClickMaxDistPx   = 8.0
)

// SnappedPoint is one finite data sample matched to a hover cursor or pin.
type SnappedPoint struct {
	SeriesIdx  int
	PointIdx   int
	SeriesName string
	Color      color.NRGBA
	X          float64
	Y          float64
	ScreenX    float32
	ScreenY    float32
}

// SnapResult holds all snapped samples for a cursor or pinned reference.
type SnapResult struct {
	Valid     bool
	Monotonic bool
	AnchorX   float64
	AnchorY   float64
	ScreenX   float32
	ScreenY   float32
	Points    []SnappedPoint
}

// DeltaMeasurement holds the delta between a hovered point and a pinned reference.
type DeltaMeasurement struct {
	Valid    bool
	DX       float64
	DY       float64
	Slope    float64
	HasSlope bool
	PinX     float64
	PinY     float64
	HoverX   float64
	HoverY   float64
}

// ViewRange is an explicit data-space window overriding the spec's axis ranges.
type ViewRange struct {
	XMin, XMax float64
	YMin, YMax float64
}

func (v ViewRange) valid() bool {
	return isFinite(v.XMin) && isFinite(v.XMax) && isFinite(v.YMin) && isFinite(v.YMax) &&
		v.XMax-v.XMin > minViewSpan && v.YMax-v.YMin > minViewSpan
}

// State retains hover, click-to-pin, and pan/zoom interaction state for a single chart.
// Store State directly on the owning panel struct; its zero value is ready to use.
//
// Pointer bindings: move = hover crosshair, left-click = focus & pin / unpin,
// double-click = reset zoom, right-click = clear pin, Ctrl+wheel (or wheel while
// click-focused) = zoom about the cursor, middle-drag = pan.
type State struct {
	mu sync.Mutex

	hovering  bool
	hoverPos  f32.Point
	hoverSnap SnapResult

	pinned       bool
	pinX         float64
	pinY         float64
	pinSeriesIdx int
	pinMonotonic bool
	pinSnap      SnapResult

	viewActive bool
	view       ViewRange
	panning    bool
	panLast    f32.Point

	zoomFocused         bool
	hasLastPrimaryClick bool
	lastClickTime       time.Duration
	lastClickWall       time.Time
	lastClickPos        f32.Point

	resetZoomClk     widget.Clickable
	resetZoomHovered bool
}

// Snapshot returns a race-safe copy of the current hover and pin state.
func (s *State) Snapshot() (hovering bool, hover SnapResult, pinned bool, pin SnapResult) {
	if s == nil {
		return false, SnapResult{}, false, SnapResult{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hovering, cloneSnap(s.hoverSnap), s.pinned, cloneSnap(s.pinSnap)
}

// SetHover sets the hover position in chart-local pixel coordinates.
func (s *State) SetHover(pos f32.Point) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.hovering = true
	s.hoverPos = pos
	s.mu.Unlock()
}

// ClearHover clears active hover state without affecting any pinned point.
func (s *State) ClearHover() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.hovering = false
	s.hoverSnap = SnapResult{}
	s.mu.Unlock()
}

// PinAt pins the chart reference in data coordinates (resolved on next LayoutInteractive).
func (s *State) PinAt(x, y float64, seriesIdx int, monotonic bool) {
	if s == nil || !isFinite(x) || !isFinite(y) {
		return
	}
	s.mu.Lock()
	s.pinned = true
	s.pinX = x
	s.pinY = y
	s.pinSeriesIdx = seriesIdx
	s.pinMonotonic = monotonic
	s.mu.Unlock()
}

// ClearPin clears any pinned reference point.
func (s *State) ClearPin() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.pinned = false
	s.pinSnap = SnapResult{}
	s.mu.Unlock()
}

// View returns the active pan/zoom window, if any.
func (s *State) View() (ViewRange, bool) {
	if s == nil {
		return ViewRange{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view, s.viewActive
}

// SetView overrides the visible data window. Degenerate or non-finite ranges are ignored.
func (s *State) SetView(v ViewRange) {
	if s == nil || !v.valid() {
		return
	}
	s.mu.Lock()
	s.view = v
	s.viewActive = true
	s.mu.Unlock()
}

// ResetView restores the spec's own axis ranges.
func (s *State) ResetView() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.viewActive = false
	s.view = ViewRange{}
	s.panning = false
	s.zoomFocused = false
	s.hasLastPrimaryClick = false
	s.mu.Unlock()
}

// Focused reports whether the chart has explicit click-focus for wheel zoom.
func (s *State) Focused() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.zoomFocused
}

// SetFocused sets explicit click-focus for wheel zoom.
func (s *State) SetFocused(focused bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.zoomFocused = focused
	s.mu.Unlock()
}

func applyView(spec *plot.PlotSpec, v ViewRange) {
	xMin, xMax, yMin, yMax := v.XMin, v.XMax, v.YMin, v.YMax
	if !spec.XAxis.LogScale {
		spec.XAxis.Min, spec.XAxis.Max = &xMin, &xMax
	}
	if !spec.YAxis.LogScale {
		spec.YAxis.Min, spec.YAxis.Max = &yMin, &yMax
	}
}

// zoomRange scales [start, end] by factor about anchor (factor < 1 zooms in).
func zoomRange(start, end, anchor, factor float64) (float64, float64) {
	if !isFinite(factor) || factor <= 0 {
		return start, end
	}
	nStart := anchor - (anchor-start)*factor
	nEnd := anchor + (end-anchor)*factor
	if nEnd-nStart < minViewSpan {
		return start, end
	}
	return nStart, nEnd
}

func scrollZoomFactor(scrollY float32) float64 {
	if scrollY == 0 {
		return 1.0
	}
	return math.Min(maxZoomFactor, math.Max(minZoomFactor, math.Pow(1.0012, float64(scrollY))))
}

// pixelAxis maps chart-local pixels to data along one linear axis using the
// fixed pixel extents of the plot box and the current data window.
type pixelAxis struct {
	px0, px1 float64 // pixel positions of lo and hi
	lo, hi   float64
}

func (a pixelAxis) toData(px float64) float64 {
	d := a.px1 - a.px0
	if math.Abs(d) < 1e-9 {
		return a.lo
	}
	return a.lo + (px-a.px0)/d*(a.hi-a.lo)
}

func (a pixelAxis) dataPerPixel() float64 {
	d := a.px1 - a.px0
	if math.Abs(d) < 1e-9 {
		return 0
	}
	return (a.hi - a.lo) / d
}

func cloneSnap(sr SnapResult) SnapResult {
	if len(sr.Points) == 0 {
		return sr
	}
	pts := make([]SnappedPoint, len(sr.Points))
	copy(pts, sr.Points)
	sr.Points = pts
	return sr
}

func chartPointerFilter(target event.Tag) pointer.Filter {
	return pointer.Filter{
		Target:  target,
		Kinds:   pointer.Enter | pointer.Move | pointer.Drag | pointer.Leave | pointer.Press | pointer.Release | pointer.Cancel | pointer.Scroll,
		ScrollY: pointer.ScrollRange{Min: -10000, Max: 10000},
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// isMonotonicChart reports whether spec should use shared-X vertical snapping
// rather than 2D Euclidean screen-space snapping.
func isMonotonicChart(spec plot.PlotSpec) bool {
	switch spec.Kind {
	case plot.KindSPlane, plot.KindVn, plot.KindPareto:
		return false
	}

	lineSeriesCount := 0
	for _, s := range spec.Series {
		n := min(len(s.X), len(s.Y))
		if n < 2 || s.Points {
			continue
		}
		lineSeriesCount++
		dir := 0 // +1 non-decreasing, -1 non-increasing
		hasPrev := false
		var prevX float64
		for i := range n {
			if !isFinite(s.X[i]) || !isFinite(s.Y[i]) {
				continue
			}
			if !hasPrev {
				prevX = s.X[i]
				hasPrev = true
				continue
			}
			dx := s.X[i] - prevX
			if dx > 1e-12 {
				if dir < 0 {
					return false
				}
				dir = 1
			} else if dx < -1e-12 {
				if dir > 0 {
					return false
				}
				dir = -1
			}
			prevX = s.X[i]
		}
		// Vertical or degenerate series (all X identical) use 2D snap.
		if dir == 0 {
			return false
		}
	}
	return lineSeriesCount > 0
}

func screenMappers(spec plot.PlotSpec, lay plot.ComputedLayout, headerH int) (mapX, mapY func(float64) float32) {
	mapX = func(v float64) float32 { return float32(lay.MapX(v, spec.XAxis)) }
	mapY = func(v float64) float32 { return float32(lay.MapY(v, spec.YAxis) + float64(headerH)) }
	return mapX, mapY
}

// snapToData finds the closest finite data point(s) to cursorPos (in chart-local pixels).
func snapToData(
	spec plot.PlotSpec,
	lay plot.ComputedLayout,
	headerH int,
	palette []color.NRGBA,
	cursorPos f32.Point,
) SnapResult {
	if len(spec.Series) == 0 {
		return SnapResult{}
	}
	mapX, mapY := screenMappers(spec, lay, headerH)
	if isMonotonicChart(spec) {
		return snapMonotonic(spec, mapX, mapY, palette, cursorPos)
	}
	return snapEuclidean(spec, mapX, mapY, palette, cursorPos)
}

func snapMonotonic(
	spec plot.PlotSpec,
	mapX, mapY func(float64) float32,
	palette []color.NRGBA,
	cursorPos f32.Point,
) SnapResult {
	// Pass 1: anchor X from the closest point in screen-X across line series.
	bestDistX := math.Inf(1)
	var anchorX float64
	var anchorSX float32
	found := false

	for _, s := range spec.Series {
		n := min(len(s.X), len(s.Y))
		if n == 0 || s.Points {
			continue
		}
		for i := range n {
			if !isFinite(s.X[i]) || !isFinite(s.Y[i]) {
				continue
			}
			sx := mapX(s.X[i])
			if dx := math.Abs(float64(sx - cursorPos.X)); dx < bestDistX {
				bestDistX = dx
				anchorX = s.X[i]
				anchorSX = sx
				found = true
			}
		}
	}
	if !found {
		return snapEuclidean(spec, mapX, mapY, palette, cursorPos)
	}
	return snapMonotonicAtX(spec, mapX, mapY, palette, anchorX, anchorSX, cursorPos.Y, -1)
}

func snapMonotonicAtX(
	spec plot.PlotSpec,
	mapX, mapY func(float64) float32,
	palette []color.NRGBA,
	anchorX float64,
	anchorSX float32,
	targetScreenY float32,
	preferredSeries int,
) SnapResult {
	points := make([]SnappedPoint, 0, len(spec.Series))
	for si, s := range spec.Series {
		n := min(len(s.X), len(s.Y))
		bestIdx := -1
		bestDX := math.Inf(1)
		for i := range n {
			if !isFinite(s.X[i]) || !isFinite(s.Y[i]) {
				continue
			}
			if dx := math.Abs(s.X[i] - anchorX); dx < bestDX {
				bestDX = dx
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			continue
		}
		sx := mapX(s.X[bestIdx])
		sy := mapY(s.Y[bestIdx])
		// Scatter markers overlaid on monotonic curves only join the tooltip
		// when the cursor is near their X.
		if s.Points && math.Abs(float64(sx-anchorSX)) > scatterSnapDistPx {
			continue
		}
		points = append(points, SnappedPoint{
			SeriesIdx:  si,
			PointIdx:   bestIdx,
			SeriesName: seriesDisplayName(s, si),
			Color:      seriesColor(s, si, palette),
			X:          s.X[bestIdx],
			Y:          s.Y[bestIdx],
			ScreenX:    sx,
			ScreenY:    sy,
		})
	}
	if len(points) == 0 {
		return SnapResult{}
	}

	primary := points[0]
	if preferredSeries >= 0 {
		for _, pt := range points {
			if pt.SeriesIdx == preferredSeries {
				primary = pt
				break
			}
		}
	} else {
		bestDY := math.Abs(float64(primary.ScreenY - targetScreenY))
		for _, pt := range points[1:] {
			if dy := math.Abs(float64(pt.ScreenY - targetScreenY)); dy < bestDY {
				bestDY = dy
				primary = pt
			}
		}
	}

	return SnapResult{
		Valid:     true,
		Monotonic: true,
		AnchorX:   primary.X,
		AnchorY:   primary.Y,
		ScreenX:   primary.ScreenX,
		ScreenY:   primary.ScreenY,
		Points:    points,
	}
}

func snapEuclidean(
	spec plot.PlotSpec,
	mapX, mapY func(float64) float32,
	palette []color.NRGBA,
	cursorPos f32.Point,
) SnapResult {
	bestDist2 := math.Inf(1)
	var best SnappedPoint
	found := false

	for si, s := range spec.Series {
		n := min(len(s.X), len(s.Y))
		for i := range n {
			if !isFinite(s.X[i]) || !isFinite(s.Y[i]) {
				continue
			}
			sx := mapX(s.X[i])
			sy := mapY(s.Y[i])
			dx := float64(sx - cursorPos.X)
			dy := float64(sy - cursorPos.Y)
			if d2 := dx*dx + dy*dy; d2 < bestDist2 {
				bestDist2 = d2
				best = SnappedPoint{
					SeriesIdx:  si,
					PointIdx:   i,
					SeriesName: seriesDisplayName(s, si),
					Color:      seriesColor(s, si, palette),
					X:          s.X[i],
					Y:          s.Y[i],
					ScreenX:    sx,
					ScreenY:    sy,
				}
				found = true
			}
		}
	}
	if !found {
		return SnapResult{}
	}
	return SnapResult{
		Valid:   true,
		AnchorX: best.X,
		AnchorY: best.Y,
		ScreenX: best.ScreenX,
		ScreenY: best.ScreenY,
		Points:  []SnappedPoint{best},
	}
}

func resolvePinnedSnap(
	pinX, pinY float64,
	pinSeriesIdx int,
	pinMonotonic bool,
	spec plot.PlotSpec,
	lay plot.ComputedLayout,
	headerH int,
	palette []color.NRGBA,
) SnapResult {
	if len(spec.Series) == 0 || !isFinite(pinX) || !isFinite(pinY) {
		return SnapResult{}
	}
	mapX, mapY := screenMappers(spec, lay, headerH)
	pinSX := mapX(pinX)
	pinSY := mapY(pinY)
	if pinMonotonic && isMonotonicChart(spec) {
		return snapMonotonicAtX(spec, mapX, mapY, palette, pinX, pinSX, pinSY, pinSeriesIdx)
	}
	return snapEuclidean(spec, mapX, mapY, palette, f32.Pt(pinSX, pinSY))
}

// ComputeDelta returns ΔX, ΔY, and ΔY/ΔX between a pinned reference and a hovered snap.
func ComputeDelta(pin, hover SnapResult) DeltaMeasurement {
	if !pin.Valid || !hover.Valid {
		return DeltaMeasurement{}
	}
	if !isFinite(pin.AnchorX) || !isFinite(pin.AnchorY) || !isFinite(hover.AnchorX) || !isFinite(hover.AnchorY) {
		return DeltaMeasurement{}
	}
	dx := hover.AnchorX - pin.AnchorX
	dy := hover.AnchorY - pin.AnchorY
	dm := DeltaMeasurement{
		Valid:  true,
		DX:     dx,
		DY:     dy,
		PinX:   pin.AnchorX,
		PinY:   pin.AnchorY,
		HoverX: hover.AnchorX,
		HoverY: hover.AnchorY,
	}
	if math.Abs(dx) > 1e-9 && isFinite(dy/dx) {
		dm.Slope = dy / dx
		dm.HasSlope = true
	}
	return dm
}

// clampTooltipRect positions a tooltip of tipSize near anchor while keeping it
// strictly inside bounds, flipping horizontally/vertically as needed.
func clampTooltipRect(anchor, tipSize image.Point, bounds image.Rectangle) image.Rectangle {
	const (
		margin = 4
		gap    = 12
	)
	w, h := tipSize.X, tipSize.Y
	if w <= 0 || h <= 0 || bounds.Empty() {
		return image.Rectangle{}
	}

	x := anchor.X + gap
	if x+w > bounds.Max.X-margin {
		x = anchor.X - gap - w
	}
	y := anchor.Y - h/2
	if y+h > bounds.Max.Y-margin {
		y = anchor.Y - gap - h
	}
	if y < bounds.Min.Y+margin {
		y = anchor.Y + gap
	}

	if minX, maxX := bounds.Min.X+margin, bounds.Max.X-margin-w; maxX < minX {
		x = bounds.Min.X
	} else {
		x = clampInt(x, minX, maxX)
	}
	if minY, maxY := bounds.Min.Y+margin, bounds.Max.Y-margin-h; maxY < minY {
		y = bounds.Min.Y
	} else {
		y = clampInt(y, minY, maxY)
	}
	return image.Rect(x, y, x+w, y+h)
}

func clampInt(v, lo, hi int) int {
	return max(lo, min(v, hi))
}

func seriesDisplayName(s plot.SeriesData, idx int) string {
	if s.Name != "" {
		return s.Name
	}
	return fmt.Sprintf("Series %d", idx+1)
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}

func formatValue(v float64) string {
	return formatNumber(v, "%.3e", "%.4g")
}

func formatDelta(v float64) string {
	return formatNumber(v, "%+.3e", "%+.4g")
}

func formatNumber(v float64, sciFmt, plainFmt string) string {
	if !isFinite(v) {
		return "—"
	}
	av := math.Abs(v)
	if av < 1e-12 {
		return "0"
	}
	if av >= 1e5 || av < 1e-3 {
		return fmt.Sprintf(sciFmt, v)
	}
	return fmt.Sprintf(plainFmt, v)
}

func formatAxisValue(v float64, ax plot.AxisSpec) string {
	if len(ax.TickLabels) > 0 && isFinite(v) {
		idx := int(math.Round(v))
		if idx >= 0 && idx < len(ax.TickLabels) && math.Abs(v-float64(idx)) < 1e-3 {
			return ax.TickLabels[idx]
		}
	}
	s := formatValue(v)
	if ax.Unit != "" && s != "—" {
		return s + " " + ax.Unit
	}
	return s
}

func formatSeriesY(v float64, seriesName string, yAxis plot.AxisSpec) string {
	s := formatValue(v)
	if yAxis.Unit == "" || s == "—" {
		return s
	}
	// Avoid duplicating the unit when the series name already ends with "(unit)".
	if strings.Contains(seriesName, "("+yAxis.Unit+")") {
		return s
	}
	return s + " " + yAxis.Unit
}
