// Package charts renders pkg/plot.PlotSpec interactively on the GPU using
// Gio's native vector clip.Path / clip.Stroke primitives, with hover snapping,
// click-to-pin delta measurement, crosshairs, and wheel zoom / middle-drag pan.
package charts

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/plot"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Layout renders spec into the available Gio constraints without interactive state.
// Use LayoutInteractive with a retained *State for hover crosshairs, tooltips, pin, and pan/zoom.
func Layout(gtx layout.Context, th *theme.Theme, spec plot.PlotSpec) layout.Dimensions {
	return LayoutInteractive(gtx, th, nil, spec)
}

// LayoutInteractive renders spec into the available Gio constraints using GPU vector paths,
// with numeric X/Y tick labels, axis titles with units, plot border, series legend,
// strict clip.Rect around curves/points, and hover/pin/pan/zoom inspection when state != nil.
func LayoutInteractive(gtx layout.Context, th *theme.Theme, state *State, spec plot.PlotSpec) layout.Dimensions {
	sz := gtx.Constraints.Max
	if sz.X < 60 || sz.Y < 70 {
		return layout.Dimensions{Size: sz}
	}
	headerH := gtx.Dp(unit.Dp(34))
	footerPad := gtx.Dp(unit.Dp(26))

	if v, ok := state.View(); ok {
		applyView(&spec, v)
	}
	autoPadY(&spec)

	spec.Width = sz.X
	spec.Height = max(40, sz.Y-headerH-footerPad)
	lay := plot.ComputeLayout(spec)
	r := lay.PlotRect

	// Background & plot canvas (offset down by headerH so title & Y-axis label never collide).
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: sz}.Op())
	plotBox := image.Rect(int(r.X0), int(r.Y0)+headerH, int(r.X1), int(r.Y1)+headerH)
	if plotBox.Dx() < 10 || plotBox.Dy() < 10 {
		return layout.Dimensions{Size: sz}
	}
	paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect(plotBox).Op())

	mapY := func(v float64) float64 {
		return lay.MapY(v, spec.YAxis) + float64(headerH)
	}

	drawGrid(gtx, th, spec, lay, plotBox, mapY)

	palette := seriesPalette(th)
	plotClip := clip.Rect(plotBox).Push(gtx.Ops)
	drawContours(gtx, th, spec, lay, mapY)
	drawSeries(gtx, spec, lay, mapY, palette)
	plotClip.Pop()

	drawBorder(gtx.Ops, th.Pal.BorderStrong, plotBox)
	drawTicks(gtx, th, spec, lay, plotBox, sz, mapY)
	drawTitlesAndLegend(gtx, th, spec, plotBox, sz, headerH, palette)

	if state != nil {
		hoverSnap, pinSnap, hovering, pinned := processChartPointerEvents(
			gtx, state, spec, lay, headerH, plotBox, palette,
		)
		drawInteractiveOverlay(gtx, th, spec, plotBox, hoverSnap, pinSnap, hovering, pinned)
		drawResetZoomPill(gtx, th, state, plotBox)
	}

	return layout.Dimensions{Size: sz}
}

// autoPadY adds +12% top / 5% bottom headroom when the Y range is not fixed,
// so peaks never clip at the top border.
func autoPadY(spec *plot.PlotSpec) {
	if spec.YAxis.Min != nil || spec.YAxis.Max != nil || len(spec.Series) == 0 {
		return
	}
	yMin, yMax := math.Inf(1), math.Inf(-1)
	for _, s := range spec.Series {
		for _, y := range s.Y {
			if isFinite(y) {
				yMin = math.Min(yMin, y)
				yMax = math.Max(yMax, y)
			}
		}
	}
	if math.IsInf(yMin, 1) || math.IsInf(yMax, -1) {
		return
	}
	span := yMax - yMin
	if span < 1e-6 {
		span = 1.0
	}
	lo := yMin - 0.05*span
	hi := yMax + 0.12*span
	spec.YAxis.Min = &lo
	spec.YAxis.Max = &hi
}

// seriesPalette is a high-contrast 6-color engineering palette so multi-series
// charts never reuse identical hues.
func seriesPalette(th *theme.Theme) []color.NRGBA {
	return []color.NRGBA{
		th.Pal.AccentPrimary,
		{R: 0xF5, G: 0x9E, B: 0x0B, A: 0xFF}, // Amber
		{R: 0x5A, G: 0x94, B: 0xD6, A: 0xFF}, // Steel Blue
		{R: 0x9A, G: 0xA3, B: 0xB0, A: 0xFF}, // Slate
		th.Pal.StatusCritical,
		{R: 0xC4, G: 0x8B, B: 0x45, A: 0xFF}, // Bronze
	}
}

func drawGrid(gtx layout.Context, th *theme.Theme, spec plot.PlotSpec, lay plot.ComputedLayout, plotBox image.Rectangle, mapY func(float64) float64) {
	for _, xt := range lay.XTicks {
		px := int(lay.MapX(xt, spec.XAxis))
		if px >= plotBox.Min.X && px <= plotBox.Max.X {
			fillRect(gtx.Ops, th.Pal.BorderSubtle, image.Rect(px, plotBox.Min.Y, px+1, plotBox.Max.Y))
		}
	}
	for _, yt := range lay.YTicks {
		py := int(mapY(yt))
		if py >= plotBox.Min.Y && py <= plotBox.Max.Y {
			fillRect(gtx.Ops, th.Pal.BorderSubtle, image.Rect(plotBox.Min.X, py, plotBox.Max.X, py+1))
		}
	}

	// Highlight zero axes when 0 falls strictly within the plot range (s-plane & V-n).
	if lay.XMin < 0 && lay.XMax > 0 {
		px0 := int(lay.MapX(0, spec.XAxis))
		if px0 > plotBox.Min.X && px0 < plotBox.Max.X {
			col := th.Pal.BorderStrong
			if spec.Kind == plot.KindSPlane {
				col = th.Pal.StatusCritical
			}
			fillRect(gtx.Ops, col, image.Rect(px0, plotBox.Min.Y, px0+1, plotBox.Max.Y))
		}
	}
	if lay.YMin < 0 && lay.YMax > 0 {
		py0 := int(mapY(0))
		if py0 > plotBox.Min.Y && py0 < plotBox.Max.Y {
			fillRect(gtx.Ops, th.Pal.BorderStrong, image.Rect(plotBox.Min.X, py0, plotBox.Max.X, py0+1))
		}
	}
}

func drawContours(gtx layout.Context, th *theme.Theme, spec plot.PlotSpec, lay plot.ComputedLayout, mapY func(float64) float64) {
	for _, cl := range lay.Contours {
		var p clip.Path
		p.Begin(gtx.Ops)
		for _, seg := range cl.Segments {
			p.MoveTo(f32.Pt(float32(lay.MapX(seg[0].X, spec.XAxis)), float32(mapY(seg[0].Y))))
			p.LineTo(f32.Pt(float32(lay.MapX(seg[1].X, spec.XAxis)), float32(mapY(seg[1].Y))))
		}
		paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: p.End(), Width: 1.3}.Op())
	}
}

func drawSeries(gtx layout.Context, spec plot.PlotSpec, lay plot.ComputedLayout, mapY func(float64) float64, palette []color.NRGBA) {
	for si, s := range spec.Series {
		n := min(len(s.X), len(s.Y))
		if n == 0 {
			continue
		}
		col := seriesColor(s, si, palette)
		if !s.Points && n >= 2 {
			var p clip.Path
			p.Begin(gtx.Ops)
			started, hasSeg := false, false
			for i := range n {
				if !isFinite(s.X[i]) || !isFinite(s.Y[i]) {
					started = false
					continue
				}
				pt := f32.Pt(float32(lay.MapX(s.X[i], spec.XAxis)), float32(mapY(s.Y[i])))
				if !started {
					p.MoveTo(pt)
					started = true
				} else {
					p.LineTo(pt)
					hasSeg = true
				}
			}
			path := p.End()
			if hasSeg {
				paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path, Width: 1.8}.Op())
			}
			continue
		}
		for i := range n {
			if !isFinite(s.X[i]) || !isFinite(s.Y[i]) {
				continue
			}
			cx := int(lay.MapX(s.X[i], spec.XAxis))
			cy := int(mapY(s.Y[i]))
			if spec.Kind == plot.KindSPlane {
				// Crisp 'X' pole marker for s-plane.
				var xp clip.Path
				xp.Begin(gtx.Ops)
				xp.MoveTo(f32.Pt(float32(cx-4), float32(cy-4)))
				xp.LineTo(f32.Pt(float32(cx+4), float32(cy+4)))
				xp.MoveTo(f32.Pt(float32(cx+4), float32(cy-4)))
				xp.LineTo(f32.Pt(float32(cx-4), float32(cy+4)))
				paint.FillShape(gtx.Ops, col, clip.Stroke{Path: xp.End(), Width: 1.8}.Op())
			} else {
				fillRect(gtx.Ops, col, image.Rect(cx-3, cy-3, cx+3, cy+3))
			}
		}
	}
}

func drawBorder(ops *op.Ops, col color.NRGBA, b image.Rectangle) {
	fillRect(ops, col, image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+1))
	fillRect(ops, col, image.Rect(b.Min.X, b.Max.Y-1, b.Max.X, b.Max.Y))
	fillRect(ops, col, image.Rect(b.Min.X, b.Min.Y, b.Min.X+1, b.Max.Y))
	fillRect(ops, col, image.Rect(b.Max.X-1, b.Min.Y, b.Max.X, b.Max.Y))
}

func drawTicks(gtx layout.Context, th *theme.Theme, spec plot.PlotSpec, lay plot.ComputedLayout, plotBox image.Rectangle, sz image.Point, mapY func(float64) float64) {
	lastTickX := -1000
	minTickGapX := 38
	if len(spec.XAxis.TickLabels) > 0 {
		minTickGapX = 20
	}
	for _, xt := range lay.XTicks {
		px := int(lay.MapX(xt, spec.XAxis))
		if px < plotBox.Min.X || px > plotBox.Max.X {
			continue
		}
		fillRect(gtx.Ops, th.Pal.BorderStrong, image.Rect(px, plotBox.Max.Y, px+1, plotBox.Max.Y+4))
		if px-lastTickX < minTickGapX {
			continue
		}
		lastTickX = px
		txt := tickText(xt, spec.XAxis)
		tx := px - len(txt)*3
		if tx > sz.X-len(txt)*6-4 {
			tx = sz.X - len(txt)*6 - 4
		}
		drawTextAt(gtx, th, txt, tx, plotBox.Max.Y+4, unit.Sp(12), th.Pal.TextSecondary)
	}

	lastTickY := -1000
	for _, yt := range lay.YTicks {
		py := int(mapY(yt))
		if py < plotBox.Min.Y || py > plotBox.Max.Y {
			continue
		}
		fillRect(gtx.Ops, th.Pal.BorderStrong, image.Rect(plotBox.Min.X-4, py, plotBox.Min.X, py+1))
		if lastTickY != -1000 && absInt(py-lastTickY) < 15 {
			continue
		}
		lastTickY = py
		drawTextAt(gtx, th, tickText(yt, spec.YAxis), max(4, plotBox.Min.X-46), py-7, unit.Sp(12), th.Pal.TextSecondary)
	}
}

func tickText(v float64, ax plot.AxisSpec) string {
	if len(ax.TickLabels) > 0 {
		idx := int(math.Round(v))
		if idx >= 0 && idx < len(ax.TickLabels) {
			return ax.TickLabels[idx]
		}
	}
	return fmt.Sprintf("%.3g", v)
}

func drawTitlesAndLegend(gtx layout.Context, th *theme.Theme, spec plot.PlotSpec, plotBox image.Rectangle, sz image.Point, headerH int, palette []color.NRGBA) {
	if xTitle := formatAxisTitle(spec.XAxis); xTitle != "" {
		tx := plotBox.Min.X + plotBox.Dx()/2 - len(xTitle)*3
		ty := min(sz.Y-16, plotBox.Max.Y+20)
		drawTextAt(gtx, th, xTitle, max(4, tx), ty, unit.Sp(12), th.Pal.TextSecondary)
	}

	// Y-axis title in row 2 of the header band (left side).
	yTitleEndX := plotBox.Min.X
	if yTitle := formatAxisTitle(spec.YAxis); yTitle != "" {
		drawTextAt(gtx, th, yTitle, 6, max(18, headerH-16), unit.Sp(12), th.Pal.TextSecondary)
		yTitleEndX = max(yTitleEndX, 6+measureTextWidth(gtx, th, yTitle, unit.Sp(12))+10)
	}

	if spec.Title != "" {
		drawTextAt(gtx, th, spec.Title, max(8, plotBox.Min.X), 2, unit.Sp(12.5), th.Pal.TextPrimary)
	}

	// Legend placed right-to-left on header row 2; items that would collide with
	// the Y title are dropped rather than overlapped.
	if len(spec.Series) == 0 || plotBox.Dx() <= 120 {
		return
	}
	type legItem struct {
		name string
		col  color.NRGBA
		w    int
	}
	var items []legItem
	for si, s := range spec.Series {
		if s.Name == "" {
			continue
		}
		items = append(items, legItem{
			name: s.Name,
			col:  seriesColor(s, si, palette),
			w:    measureTextWidth(gtx, th, s.Name, unit.Sp(12)) + 18,
		})
	}
	curX := plotBox.Max.X
	legY := max(18, headerH-16)
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		xStart := curX - it.w
		if xStart < yTitleEndX {
			break
		}
		fillRect(gtx.Ops, it.col, image.Rect(xStart, legY+6, xStart+10, legY+9))
		drawTextAt(gtx, th, it.name, xStart+13, legY, unit.Sp(12), th.Pal.TextPrimary)
		curX = xStart - 10
	}
}

func fillRect(ops *op.Ops, col color.NRGBA, r image.Rectangle) {
	paint.FillShape(ops, col, clip.Rect(r).Op())
}

func seriesColor(s plot.SeriesData, si int, palette []color.NRGBA) color.NRGBA {
	if s.Color.A != 0 {
		return color.NRGBA{R: s.Color.R, G: s.Color.G, B: s.Color.B, A: s.Color.A}
	}
	return palette[si%len(palette)]
}

func formatAxisTitle(a plot.AxisSpec) string {
	if a.Label == "" {
		return ""
	}
	if a.Unit != "" {
		return fmt.Sprintf("%s (%s)", a.Label, a.Unit)
	}
	return a.Label
}

func drawTextAt(gtx layout.Context, th *theme.Theme, s string, x, y int, size unit.Sp, col color.NRGBA) {
	x, y = max(x, 0), max(y, 0)
	stack := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	cgtx := gtx
	cgtx.Constraints.Min = image.Point{}
	cgtx.Constraints.Max = image.Pt(max(1, gtx.Constraints.Max.X-x), max(1, gtx.Constraints.Max.Y-y))
	lbl := material.Body2(th.Mat, s)
	lbl.TextSize = size
	lbl.Color = col
	lbl.MaxLines = 1
	lbl.Layout(cgtx)
	stack.Pop()
}

func measureTextWidth(gtx layout.Context, th *theme.Theme, s string, size unit.Sp) int {
	mGtx := gtx
	mGtx.Constraints.Min = image.Point{}
	mGtx.Constraints.Max = image.Pt(600, 24)
	rec := op.Record(mGtx.Ops)
	lbl := material.Body2(th.Mat, s)
	lbl.TextSize = size
	lbl.MaxLines = 1
	dims := lbl.Layout(mGtx)
	_ = rec.Stop()
	return dims.Size.X
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
