package charts

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sync"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/plot"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// CarpetCell is one node on a 2D parametric carpet-plot grid (Rows x Cols)
// mapping design variables (VarA, VarB) to display coordinates (X, Y) plus
// named scalar outputs and a feasibility flag.
type CarpetCell struct {
	VarA     float64
	VarB     float64
	X        float64
	Y        float64
	Scalars  []float64
	Feasible bool
}

// CarpetIsoCurve requests a marching-squares iso-contour polyline for
// Grid[i].Scalars[ScalarIdx] == Level.
type CarpetIsoCurve struct {
	ScalarIdx int
	Level     float64
	Label     string
	Color     color.NRGBA
}

// CarpetPlotSpec describes a 2D swept carpet plot with constant-VarA /
// constant-VarB isolines, iso-contours, feasibility shading, and click selection.
type CarpetPlotSpec struct {
	Title       string
	XLabel      string
	XUnit       string
	YLabel      string
	YUnit       string
	VarALabel   string
	VarAUnit    string
	VarBLabel   string
	VarBUnit    string
	ScalarNames []string
	ScalarUnits []string
	Rows        int          // constant-VarA family count (0..Rows-1)
	Cols        int          // constant-VarB family count (0..Cols-1)
	Grid        []CarpetCell // row-major length Rows*Cols
	IsoCurves   []CarpetIsoCurve
	OnSelect    func(row, col int)
}

type carpetSeg struct {
	x0, y0 float64
	x1, y1 float64
}

type carpetIsoRange struct {
	start int
	end   int
}

type carpetCacheKey struct {
	rows      int
	cols      int
	nIso      int
	xMin      float64
	xMax      float64
	yMin      float64
	yMax      float64
	xLabel    string
	xUnit     string
	yLabel    string
	yUnit     string
	varALabel string
	varBLabel string
	w, h      int
	dataHash  uint64
}

// CarpetPlotState retains hover, selection, pan/zoom view state, and reusable
// scratch buffers for a 2D carpet plot so idle layout/render performs 0 allocs.
type CarpetPlotState struct {
	mu sync.Mutex

	hovering bool
	hoverPos f32.Point
	hoverRow int
	hoverCol int
	hoverOK  bool

	selectedOK  bool
	selectedRow int
	selectedCol int

	viewActive bool
	view       ViewRange
	panning    bool
	panLast    f32.Point

	zoomFocused         bool
	hasLastPrimaryClick bool
	lastClickTime       time.Duration
	lastClickWall       time.Time
	lastClickPos        f32.Point

	resetBtn widget.Clickable

	// Cached layout/contour/label scratch buffers (reused across frames).
	cacheValid bool
	cacheKey   carpetCacheKey
	xTicks     []float64
	yTicks     []float64
	xTickStrs  []string
	yTickStrs  []string
	xTitleStr  string
	yTitleStr  string
	varALabels []string
	varBLabels []string
	isoSegs    []carpetSeg
	isoRanges  []carpetIsoRange

	// Reusable tooltip line buffer (only populated when hovering).
	tipRow   int
	tipCol   int
	tipValid bool
	tipLines []string
	tipFeas  bool
}

// Selected returns the currently selected (row, col) grid point, if any.
func (s *CarpetPlotState) Selected() (row, col int, ok bool) {
	if s == nil {
		return 0, 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selectedRow, s.selectedCol, s.selectedOK
}

// SetSelected selects grid node (row, col). Negative indices clear selection.
func (s *CarpetPlotState) SetSelected(row, col int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if row < 0 || col < 0 {
		s.selectedOK = false
		s.selectedRow = 0
		s.selectedCol = 0
	} else {
		s.selectedOK = true
		s.selectedRow = row
		s.selectedCol = col
	}
	s.mu.Unlock()
}

// ClearSelected clears any selected grid point.
func (s *CarpetPlotState) ClearSelected() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.selectedOK = false
	s.selectedRow = 0
	s.selectedCol = 0
	s.mu.Unlock()
}

// Hovered returns the currently hovered snapped (row, col) grid node, if any.
func (s *CarpetPlotState) Hovered() (row, col int, ok bool) {
	if s == nil {
		return 0, 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hovering || !s.hoverOK {
		return 0, 0, false
	}
	return s.hoverRow, s.hoverCol, true
}

// View returns the active pan/zoom window, if any.
func (s *CarpetPlotState) View() (ViewRange, bool) {
	if s == nil {
		return ViewRange{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view, s.viewActive
}

// SetView overrides the visible data window. Degenerate or non-finite ranges are ignored.
func (s *CarpetPlotState) SetView(v ViewRange) {
	if s == nil || !v.valid() {
		return
	}
	s.mu.Lock()
	s.view = v
	s.viewActive = true
	s.mu.Unlock()
}

// ResetView restores the automatic data-driven bounds.
func (s *CarpetPlotState) ResetView() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.viewActive = false
	s.view = ViewRange{}
	s.panning = false
	s.zoomFocused = false
	s.mu.Unlock()
}

func carpetDataBounds(spec CarpetPlotSpec) (ViewRange, bool) {
	n := spec.Rows * spec.Cols
	if spec.Rows < 2 || spec.Cols < 2 || len(spec.Grid) < n {
		return ViewRange{}, false
	}
	xMin, xMax := math.Inf(1), math.Inf(-1)
	yMin, yMax := math.Inf(1), math.Inf(-1)
	for i := 0; i < n; i++ {
		c := spec.Grid[i]
		if !isFinite(c.X) || !isFinite(c.Y) {
			continue
		}
		if c.X < xMin {
			xMin = c.X
		}
		if c.X > xMax {
			xMax = c.X
		}
		if c.Y < yMin {
			yMin = c.Y
		}
		if c.Y > yMax {
			yMax = c.Y
		}
	}
	if math.IsInf(xMin, 1) || math.IsInf(yMin, 1) {
		return ViewRange{}, false
	}
	dx := xMax - xMin
	if dx < 1e-9 {
		dx = 1.0
	}
	dy := yMax - yMin
	if dy < 1e-9 {
		dy = 1.0
	}
	return ViewRange{
		XMin: xMin - 0.08*dx,
		XMax: xMax + 0.08*dx,
		YMin: yMin - 0.08*dy,
		YMax: yMax + 0.12*dy,
	}, true
}

func carpetSpecHash(spec CarpetPlotSpec) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	mix := func(u uint64) {
		h ^= u
		h *= prime64
	}
	n := spec.Rows * spec.Cols
	if n > len(spec.Grid) {
		n = len(spec.Grid)
	}
	for i := 0; i < n; i++ {
		c := spec.Grid[i]
		mix(math.Float64bits(c.VarA))
		mix(math.Float64bits(c.VarB))
		mix(math.Float64bits(c.X))
		mix(math.Float64bits(c.Y))
		if c.Feasible {
			mix(1)
		} else {
			mix(0)
		}
		for _, sv := range c.Scalars {
			mix(math.Float64bits(sv))
		}
	}
	for _, ic := range spec.IsoCurves {
		mix(uint64(ic.ScalarIdx))
		mix(math.Float64bits(ic.Level))
	}
	return h
}

func (s *CarpetPlotState) ensureCache(spec CarpetPlotSpec, vr ViewRange, plotBox image.Rectangle) {
	key := carpetCacheKey{
		rows:      spec.Rows,
		cols:      spec.Cols,
		nIso:      len(spec.IsoCurves),
		xMin:      vr.XMin,
		xMax:      vr.XMax,
		yMin:      vr.YMin,
		yMax:      vr.YMax,
		xLabel:    spec.XLabel,
		xUnit:     spec.XUnit,
		yLabel:    spec.YLabel,
		yUnit:     spec.YUnit,
		varALabel: spec.VarALabel,
		varBLabel: spec.VarBLabel,
		w:         plotBox.Dx(),
		h:         plotBox.Dy(),
		dataHash:  carpetSpecHash(spec),
	}
	if s.cacheValid && s.cacheKey == key {
		return
	}
	s.cacheKey = key
	s.cacheValid = true
	s.tipValid = false

	s.xTicks = plot.NiceTicks(vr.XMin, vr.XMax, 5)
	s.yTicks = plot.NiceTicks(vr.YMin, vr.YMax, 5)
	s.xTickStrs = s.xTickStrs[:0]
	for _, xt := range s.xTicks {
		s.xTickStrs = append(s.xTickStrs, fmt.Sprintf("%.3g", xt))
	}
	s.yTickStrs = s.yTickStrs[:0]
	for _, yt := range s.yTicks {
		s.yTickStrs = append(s.yTickStrs, fmt.Sprintf("%.3g", yt))
	}
	s.xTitleStr = formatCarpetAxisTitle(spec.XLabel, spec.XUnit)
	s.yTitleStr = formatCarpetAxisTitle(spec.YLabel, spec.YUnit)

	s.varALabels = s.varALabels[:0]
	for r := 0; r < spec.Rows; r++ {
		cell := spec.Grid[r*spec.Cols]
		s.varALabels = append(s.varALabels, fmt.Sprintf("%.3g", cell.VarA))
	}
	s.varBLabels = s.varBLabels[:0]
	for c := 0; c < spec.Cols; c++ {
		cell := spec.Grid[c]
		s.varBLabels = append(s.varBLabels, fmt.Sprintf("%.3g", cell.VarB))
	}

	s.computeIsoContours(spec)
}

func formatCarpetAxisTitle(label, unitStr string) string {
	if label == "" {
		return ""
	}
	if unitStr != "" {
		return label + " (" + unitStr + ")"
	}
	return label
}

func (s *CarpetPlotState) computeIsoContours(spec CarpetPlotSpec) {
	s.isoSegs = s.isoSegs[:0]
	s.isoRanges = s.isoRanges[:0]
	if spec.Rows < 2 || spec.Cols < 2 || len(spec.Grid) < spec.Rows*spec.Cols {
		return
	}

	for _, curve := range spec.IsoCurves {
		start := len(s.isoSegs)
		if curve.ScalarIdx < 0 || !isFinite(curve.Level) {
			s.isoRanges = append(s.isoRanges, carpetIsoRange{start: start, end: start})
			continue
		}
		for r := 0; r < spec.Rows-1; r++ {
			for c := 0; c < spec.Cols-1; c++ {
				c00 := spec.Grid[r*spec.Cols+c]
				c01 := spec.Grid[r*spec.Cols+c+1]
				c11 := spec.Grid[(r+1)*spec.Cols+c+1]
				c10 := spec.Grid[(r+1)*spec.Cols+c]
				if !carpetCellHasScalar(c00, curve.ScalarIdx) ||
					!carpetCellHasScalar(c01, curve.ScalarIdx) ||
					!carpetCellHasScalar(c11, curve.ScalarIdx) ||
					!carpetCellHasScalar(c10, curve.ScalarIdx) {
					continue
				}
				v00 := c00.Scalars[curve.ScalarIdx]
				v01 := c01.Scalars[curve.ScalarIdx]
				v11 := c11.Scalars[curve.ScalarIdx]
				v10 := c10.Scalars[curve.ScalarIdx]
				s.appendMarchingSquaresCell(c00, c01, c11, c10, v00, v01, v11, v10, curve.Level)
			}
		}
		s.isoRanges = append(s.isoRanges, carpetIsoRange{start: start, end: len(s.isoSegs)})
	}
}

func carpetCellHasScalar(c CarpetCell, idx int) bool {
	return isFinite(c.X) && isFinite(c.Y) && idx >= 0 && idx < len(c.Scalars) && isFinite(c.Scalars[idx])
}

func interpEdge(a, b CarpetCell, va, vb, level float64) (float64, float64) {
	denom := vb - va
	t := 0.5
	if math.Abs(denom) > 1e-15 {
		t = (level - va) / denom
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
	}
	return a.X + t*(b.X-a.X), a.Y + t*(b.Y-a.Y)
}

func (s *CarpetPlotState) appendMarchingSquaresCell(
	c00, c01, c11, c10 CarpetCell,
	v00, v01, v11, v10, level float64,
) {
	mask := 0
	if v00 >= level {
		mask |= 1
	}
	if v01 >= level {
		mask |= 2
	}
	if v11 >= level {
		mask |= 4
	}
	if v10 >= level {
		mask |= 8
	}
	if mask == 0 || mask == 15 {
		return
	}

	// Edge indices: 0=top(00-01), 1=right(01-11), 2=bottom(11-10), 3=left(10-00).
	var ex, ey [4]float64
	if (mask&1) != ((mask >> 1) & 1) {
		ex[0], ey[0] = interpEdge(c00, c01, v00, v01, level)
	}
	if ((mask >> 1) & 1) != ((mask >> 2) & 1) {
		ex[1], ey[1] = interpEdge(c01, c11, v01, v11, level)
	}
	if ((mask >> 2) & 1) != ((mask >> 3) & 1) {
		ex[2], ey[2] = interpEdge(c11, c10, v11, v10, level)
	}
	if ((mask >> 3) & 1) != (mask & 1) {
		ex[3], ey[3] = interpEdge(c10, c00, v10, v00, level)
	}

	addPair := func(eA, eB int) {
		s.isoSegs = append(s.isoSegs, carpetSeg{x0: ex[eA], y0: ey[eA], x1: ex[eB], y1: ey[eB]})
	}

	switch mask {
	case 1, 14:
		addPair(3, 0)
	case 2, 13:
		addPair(0, 1)
	case 3, 12:
		addPair(3, 1)
	case 4, 11:
		addPair(1, 2)
	case 5:
		center := 0.25 * (v00 + v01 + v11 + v10)
		if center >= level {
			addPair(3, 2)
			addPair(0, 1)
		} else {
			addPair(3, 0)
			addPair(1, 2)
		}
	case 6, 9:
		addPair(0, 2)
	case 7, 8:
		addPair(3, 2)
	case 10:
		center := 0.25 * (v00 + v01 + v11 + v10)
		if center >= level {
			addPair(3, 0)
			addPair(1, 2)
		} else {
			addPair(3, 2)
			addPair(0, 1)
		}
	}
}

func carpetMapX(x float64, vr ViewRange, plotBox image.Rectangle) float32 {
	t := (x - vr.XMin) / (vr.XMax - vr.XMin)
	return float32(plotBox.Min.X) + float32(t)*float32(plotBox.Dx())
}

func carpetMapY(y float64, vr ViewRange, plotBox image.Rectangle) float32 {
	t := (y - vr.YMin) / (vr.YMax - vr.YMin)
	return float32(plotBox.Max.Y) - float32(t)*float32(plotBox.Dy())
}

func carpetSnapNearest(spec CarpetPlotSpec, vr ViewRange, plotBox image.Rectangle, pos f32.Point) (row, col int, ok bool) {
	bestDistSq := math.Inf(1)
	for r := 0; r < spec.Rows; r++ {
		for c := 0; c < spec.Cols; c++ {
			cell := spec.Grid[r*spec.Cols+c]
			if !isFinite(cell.X) || !isFinite(cell.Y) {
				continue
			}
			sx := float64(carpetMapX(cell.X, vr, plotBox))
			sy := float64(carpetMapY(cell.Y, vr, plotBox))
			dx := sx - float64(pos.X)
			dy := sy - float64(pos.Y)
			d2 := dx*dx + dy*dy
			if d2 < bestDistSq {
				bestDistSq = d2
				row, col, ok = r, c, true
			}
		}
	}
	return row, col, ok
}

func processCarpetPointerEvents(
	gtx layout.Context,
	state *CarpetPlotState,
	spec CarpetPlotSpec,
	vr ViewRange,
	plotBox image.Rectangle,
) (selCallbackRow, selCallbackCol int, invokeSelect bool) {
	if state == nil {
		return 0, 0, false
	}

	areaStack := clip.Rect(plotBox).Push(gtx.Ops)
	event.Op(gtx.Ops, state)
	areaStack.Pop()

	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  state,
			Kinds:   pointer.Move | pointer.Enter | pointer.Leave | pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -10000, Max: 10000},
			ScrollY: pointer.ScrollRange{Min: -10000, Max: 10000},
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}

		state.mu.Lock()
		switch pe.Kind {
		case pointer.Enter, pointer.Move:
			state.hovering = true
			state.hoverPos = pe.Position
			r, c, found := carpetSnapNearest(spec, vr, plotBox, pe.Position)
			state.hoverRow, state.hoverCol, state.hoverOK = r, c, found

		case pointer.Leave:
			state.hovering = false
			state.hoverOK = false
			state.panning = false

		case pointer.Cancel:
			state.panning = false

		case pointer.Press:
			switch {
			case pe.Buttons.Contain(pointer.ButtonTertiary):
				state.panning = true
				state.panLast = pe.Position
				state.zoomFocused = true
			case pe.Buttons.Contain(pointer.ButtonSecondary):
				state.selectedOK = false
				state.selectedRow = 0
				state.selectedCol = 0
			case pe.Buttons.Contain(pointer.ButtonPrimary):
				state.zoomFocused = true
				nowWall := time.Now()
				if carpetIsDoubleClick(state, pe.Time, nowWall, pe.Position) {
					state.viewActive = false
					state.view = ViewRange{}
					state.panning = false
					state.hasLastPrimaryClick = false
				} else {
					state.hasLastPrimaryClick = true
					state.lastClickTime = pe.Time
					state.lastClickWall = nowWall
					state.lastClickPos = pe.Position
					if r, c, found := carpetSnapNearest(spec, vr, plotBox, pe.Position); found {
						state.selectedOK = true
						state.selectedRow = r
						state.selectedCol = c
						selCallbackRow, selCallbackCol, invokeSelect = r, c, true
					}
				}
			}

		case pointer.Drag:
			if state.panning && plotBox.Dx() > 0 && plotBox.Dy() > 0 {
				dxPx := float64(pe.Position.X - state.panLast.X)
				dyPx := float64(pe.Position.Y - state.panLast.Y)
				state.panLast = pe.Position
				cur := vr
				if state.viewActive && state.view.valid() {
					cur = state.view
				}
				shiftX := -dxPx * (cur.XMax - cur.XMin) / float64(plotBox.Dx())
				shiftY := dyPx * (cur.YMax - cur.YMin) / float64(plotBox.Dy())
				next := ViewRange{
					XMin: cur.XMin + shiftX,
					XMax: cur.XMax + shiftX,
					YMin: cur.YMin + shiftY,
					YMax: cur.YMax + shiftY,
				}
				if next.valid() {
					state.view = next
					state.viewActive = true
				}
			}

		case pointer.Release:
			if !pe.Buttons.Contain(pointer.ButtonTertiary) {
				state.panning = false
			}

		case pointer.Scroll:
			allowZoom := pe.Modifiers.Contain(key.ModCtrl) || state.zoomFocused
			if allowZoom && pe.Scroll.Y != 0 && plotBox.Dx() > 0 && plotBox.Dy() > 0 {
				cur := vr
				if state.viewActive && state.view.valid() {
					cur = state.view
				}
				factor := scrollZoomFactor(pe.Scroll.Y)
				fx := clamp01(float64(pe.Position.X-float32(plotBox.Min.X)) / float64(plotBox.Dx()))
				fy := clamp01(float64(float32(plotBox.Max.Y)-pe.Position.Y) / float64(plotBox.Dy()))
				ax := cur.XMin + fx*(cur.XMax-cur.XMin)
				ay := cur.YMin + fy*(cur.YMax-cur.YMin)
				nXMin, nXMax := zoomRange(cur.XMin, cur.XMax, ax, factor)
				nYMin, nYMax := zoomRange(cur.YMin, cur.YMax, ay, factor)
				next := ViewRange{XMin: nXMin, XMax: nXMax, YMin: nYMin, YMax: nYMax}
				if next.valid() {
					state.view = next
					state.viewActive = true
				}
			}
		}
		state.mu.Unlock()
	}

	return selCallbackRow, selCallbackCol, invokeSelect
}

func carpetIsDoubleClick(state *CarpetPlotState, evTime time.Duration, nowWall time.Time, pos f32.Point) bool {
	if !state.hasLastPrimaryClick {
		return false
	}
	dx := float64(pos.X - state.lastClickPos.X)
	dy := float64(pos.Y - state.lastClickPos.Y)
	if math.Hypot(dx, dy) > doubleClickMaxDistPx {
		return false
	}
	if evTime > 0 && state.lastClickTime > 0 && evTime >= state.lastClickTime {
		return evTime-state.lastClickTime <= doubleClickMaxInterval
	}
	return nowWall.Sub(state.lastClickWall) <= doubleClickMaxInterval
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// LayoutCarpetPlot renders a 2D carpet plot with constant-VarA / constant-VarB
// isolines, marching-squares iso-contours, feasibility shading, hover snapping
// with readout tooltip, click-to-select reticle, and pan/zoom controls.
// It uses zero gioui.org/widget/material imports and obeys Nullpunkt Industrial
// UI Law (>=12sp typography, 0-2dp corners, Precision Dark & Technical Daylight).
func LayoutCarpetPlot(gtx layout.Context, th *theme.Theme, state *CarpetPlotState, spec CarpetPlotSpec) layout.Dimensions {
	sz := gtx.Constraints.Max
	if th == nil || sz.X < 80 || sz.Y < 80 {
		return layout.Dimensions{Size: sz}
	}

	headerH := gtx.Dp(unit.Dp(32))
	footerH := gtx.Dp(unit.Dp(36))
	leftPad := gtx.Dp(unit.Dp(54))
	rightPad := gtx.Dp(unit.Dp(18))

	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: sz}.Op())

	plotBox := image.Rect(leftPad, headerH, sz.X-rightPad, sz.Y-footerH)
	if plotBox.Dx() < 20 || plotBox.Dy() < 20 {
		return layout.Dimensions{Size: sz}
	}
	paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect(plotBox).Op())

	baseVR, ok := carpetDataBounds(spec)
	if !ok {
		drawBorder(gtx.Ops, th.Pal.BorderStrong, plotBox)
		if spec.Title != "" {
			drawCarpetTextAt(gtx, th, spec.Title, plotBox.Min.X, 4, unit.Sp(12.5), th.Pal.TextPrimary)
		}
		return layout.Dimensions{Size: sz}
	}

	vr := baseVR
	if v, active := state.View(); active && v.valid() {
		vr = v
	}

	// Process pointer events before rendering so hover/selection/zoom apply this frame.
	if state != nil {
		row, col, invoke := processCarpetPointerEvents(gtx, state, spec, vr, plotBox)
		if invoke && spec.OnSelect != nil {
			spec.OnSelect(row, col)
		}
		if v, active := state.View(); active && v.valid() {
			vr = v
		} else {
			vr = baseVR
		}
		state.ensureCache(spec, vr, plotBox)
	}

	var localScratch *CarpetPlotState
	if state != nil {
		localScratch = state
	} else {
		localScratch = &CarpetPlotState{}
		localScratch.ensureCache(spec, vr, plotBox)
	}

	drawCarpetGridLines(gtx, th, vr, plotBox, localScratch)

	plotClip := clip.Rect(plotBox).Push(gtx.Ops)
	drawCarpetFeasibility(gtx, th, spec, vr, plotBox)
	drawCarpetIsolines(gtx, th, spec, vr, plotBox)
	drawCarpetIsoContours(gtx, th, spec, vr, plotBox, localScratch)
	drawCarpetCurveLabels(gtx, th, spec, vr, plotBox, localScratch)
	plotClip.Pop()

	drawBorder(gtx.Ops, th.Pal.BorderStrong, plotBox)
	drawCarpetTicksAndTitles(gtx, th, spec, vr, plotBox, sz, localScratch)

	if state != nil {
		drawCarpetInteractiveOverlay(gtx, th, spec, state, vr, plotBox)
		drawCarpetResetButton(gtx, th, state, plotBox)
	}

	return layout.Dimensions{Size: sz}
}
