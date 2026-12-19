package charts

import (
	"fmt"
	"image"
	"image/color"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const carpetMinTextSp = unit.Sp(12)

func carpetWithAlpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = a
	return c
}

func carpetIsoColor(th *theme.Theme, curve CarpetIsoCurve, idx int) color.NRGBA {
	if curve.Color.A != 0 {
		return curve.Color
	}
	palette := [6]color.NRGBA{
		th.Pal.AccentPrimary,
		th.Pal.StatusCaution,
		{R: 0x5A, G: 0x94, B: 0xD6, A: 0xFF}, // Steel Blue
		th.Pal.TextSecondary,
		th.Pal.StatusCritical,
		{R: 0xC4, G: 0x8B, B: 0x45, A: 0xFF}, // Bronze
	}
	return palette[idx%len(palette)]
}

func drawCarpetTextAt(gtx layout.Context, th *theme.Theme, s string, x, y int, size unit.Sp, col color.NRGBA) {
	if s == "" || th == nil || th.Mat == nil || th.Mat.Shaper == nil {
		return
	}
	if size < carpetMinTextSp {
		size = carpetMinTextSp
	}
	x, y = max(x, 0), max(y, 0)
	stack := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	cgtx := gtx
	cgtx.Constraints.Min = image.Point{}
	cgtx.Constraints.Max = image.Pt(max(1, gtx.Constraints.Max.X-x), max(1, gtx.Constraints.Max.Y-y))

	macro := op.Record(cgtx.Ops)
	paint.ColorOp{Color: col}.Add(cgtx.Ops)
	textMat := macro.Stop()

	wl := widget.Label{MaxLines: 1}
	wl.Layout(cgtx, th.Mat.Shaper, font.Font{}, size, s, textMat)
	stack.Pop()
}

func drawCarpetGridLines(gtx layout.Context, th *theme.Theme, vr ViewRange, plotBox image.Rectangle, st *CarpetPlotState) {
	for _, xt := range st.xTicks {
		px := int(carpetMapX(xt, vr, plotBox))
		if px >= plotBox.Min.X && px <= plotBox.Max.X {
			fillRect(gtx.Ops, th.Pal.BorderSubtle, image.Rect(px, plotBox.Min.Y, px+1, plotBox.Max.Y))
		}
	}
	for _, yt := range st.yTicks {
		py := int(carpetMapY(yt, vr, plotBox))
		if py >= plotBox.Min.Y && py <= plotBox.Max.Y {
			fillRect(gtx.Ops, th.Pal.BorderSubtle, image.Rect(plotBox.Min.X, py, plotBox.Max.X, py+1))
		}
	}
}

func drawCarpetFeasibility(gtx layout.Context, th *theme.Theme, spec CarpetPlotSpec, vr ViewRange, plotBox image.Rectangle) {
	feasFill := carpetWithAlpha(th.Pal.BgSelection, 110)
	infeasFill := carpetWithAlpha(th.Pal.StatusCritical, 28)
	infeasHatch := carpetWithAlpha(th.Pal.StatusCritical, 76)

	// Pass 1: feasible quads (single batched clip.Path).
	var feasPath clip.Path
	feasPath.Begin(gtx.Ops)
	hasFeas := false
	for r := 0; r < spec.Rows-1; r++ {
		for c := 0; c < spec.Cols-1; c++ {
			c00 := spec.Grid[r*spec.Cols+c]
			c01 := spec.Grid[r*spec.Cols+c+1]
			c11 := spec.Grid[(r+1)*spec.Cols+c+1]
			c10 := spec.Grid[(r+1)*spec.Cols+c]
			if !c00.Feasible || !c01.Feasible || !c11.Feasible || !c10.Feasible ||
				!isFinite(c00.X) || !isFinite(c00.Y) ||
				!isFinite(c01.X) || !isFinite(c01.Y) ||
				!isFinite(c11.X) || !isFinite(c11.Y) ||
				!isFinite(c10.X) || !isFinite(c10.Y) {
				continue
			}
			feasPath.MoveTo(f32.Pt(carpetMapX(c00.X, vr, plotBox), carpetMapY(c00.Y, vr, plotBox)))
			feasPath.LineTo(f32.Pt(carpetMapX(c01.X, vr, plotBox), carpetMapY(c01.Y, vr, plotBox)))
			feasPath.LineTo(f32.Pt(carpetMapX(c11.X, vr, plotBox), carpetMapY(c11.Y, vr, plotBox)))
			feasPath.LineTo(f32.Pt(carpetMapX(c10.X, vr, plotBox), carpetMapY(c10.Y, vr, plotBox)))
			feasPath.Close()
			hasFeas = true
		}
	}
	feasSpec := feasPath.End()
	if hasFeas {
		paint.FillShape(gtx.Ops, feasFill, clip.Outline{Path: feasSpec}.Op())
	}

	// Pass 2: infeasible quads fill.
	var infeasPath clip.Path
	infeasPath.Begin(gtx.Ops)
	hasInfeas := false
	for r := 0; r < spec.Rows-1; r++ {
		for c := 0; c < spec.Cols-1; c++ {
			c00 := spec.Grid[r*spec.Cols+c]
			c01 := spec.Grid[r*spec.Cols+c+1]
			c11 := spec.Grid[(r+1)*spec.Cols+c+1]
			c10 := spec.Grid[(r+1)*spec.Cols+c]
			if (c00.Feasible && c01.Feasible && c11.Feasible && c10.Feasible) ||
				!isFinite(c00.X) || !isFinite(c00.Y) ||
				!isFinite(c01.X) || !isFinite(c01.Y) ||
				!isFinite(c11.X) || !isFinite(c11.Y) ||
				!isFinite(c10.X) || !isFinite(c10.Y) {
				continue
			}
			infeasPath.MoveTo(f32.Pt(carpetMapX(c00.X, vr, plotBox), carpetMapY(c00.Y, vr, plotBox)))
			infeasPath.LineTo(f32.Pt(carpetMapX(c01.X, vr, plotBox), carpetMapY(c01.Y, vr, plotBox)))
			infeasPath.LineTo(f32.Pt(carpetMapX(c11.X, vr, plotBox), carpetMapY(c11.Y, vr, plotBox)))
			infeasPath.LineTo(f32.Pt(carpetMapX(c10.X, vr, plotBox), carpetMapY(c10.Y, vr, plotBox)))
			infeasPath.Close()
			hasInfeas = true
		}
	}
	infeasSpec := infeasPath.End()
	if hasInfeas {
		paint.FillShape(gtx.Ops, infeasFill, clip.Outline{Path: infeasSpec}.Op())

		// Pass 3: subtle diagonal hatch over infeasible quads.
		var hatchPath clip.Path
		hatchPath.Begin(gtx.Ops)
		for r := 0; r < spec.Rows-1; r++ {
			for c := 0; c < spec.Cols-1; c++ {
				c00 := spec.Grid[r*spec.Cols+c]
				c01 := spec.Grid[r*spec.Cols+c+1]
				c11 := spec.Grid[(r+1)*spec.Cols+c+1]
				c10 := spec.Grid[(r+1)*spec.Cols+c]
				if (c00.Feasible && c01.Feasible && c11.Feasible && c10.Feasible) ||
					!isFinite(c00.X) || !isFinite(c00.Y) ||
					!isFinite(c01.X) || !isFinite(c01.Y) ||
					!isFinite(c11.X) || !isFinite(c11.Y) ||
					!isFinite(c10.X) || !isFinite(c10.Y) {
					continue
				}
				hatchPath.MoveTo(f32.Pt(carpetMapX(c00.X, vr, plotBox), carpetMapY(c00.Y, vr, plotBox)))
				hatchPath.LineTo(f32.Pt(carpetMapX(c11.X, vr, plotBox), carpetMapY(c11.Y, vr, plotBox)))
			}
		}
		paint.FillShape(gtx.Ops, infeasHatch, clip.Stroke{Path: hatchPath.End(), Width: 0.9}.Op())
	}
}

func drawCarpetIsolines(gtx layout.Context, th *theme.Theme, spec CarpetPlotSpec, vr ViewRange, plotBox image.Rectangle) {
	// Family 1: constant VarA (rows).
	var pA clip.Path
	pA.Begin(gtx.Ops)
	hasA := false
	for r := 0; r < spec.Rows; r++ {
		started := false
		for c := 0; c < spec.Cols; c++ {
			cell := spec.Grid[r*spec.Cols+c]
			if !isFinite(cell.X) || !isFinite(cell.Y) {
				started = false
				continue
			}
			pt := f32.Pt(carpetMapX(cell.X, vr, plotBox), carpetMapY(cell.Y, vr, plotBox))
			if !started {
				pA.MoveTo(pt)
				started = true
			} else {
				pA.LineTo(pt)
				hasA = true
			}
		}
	}
	specA := pA.End()
	if hasA {
		paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: specA, Width: 1.3}.Op())
	}

	// Family 2: constant VarB (cols).
	var pB clip.Path
	pB.Begin(gtx.Ops)
	hasB := false
	for c := 0; c < spec.Cols; c++ {
		started := false
		for r := 0; r < spec.Rows; r++ {
			cell := spec.Grid[r*spec.Cols+c]
			if !isFinite(cell.X) || !isFinite(cell.Y) {
				started = false
				continue
			}
			pt := f32.Pt(carpetMapX(cell.X, vr, plotBox), carpetMapY(cell.Y, vr, plotBox))
			if !started {
				pB.MoveTo(pt)
				started = true
			} else {
				pB.LineTo(pt)
				hasB = true
			}
		}
	}
	specB := pB.End()
	if hasB {
		paint.FillShape(gtx.Ops, carpetWithAlpha(th.Pal.TextMuted, 190), clip.Stroke{Path: specB, Width: 1.1}.Op())
	}
}

func drawCarpetIsoContours(gtx layout.Context, th *theme.Theme, spec CarpetPlotSpec, vr ViewRange, plotBox image.Rectangle, st *CarpetPlotState) {
	for i, curve := range spec.IsoCurves {
		if i >= len(st.isoRanges) {
			break
		}
		rng := st.isoRanges[i]
		if rng.end <= rng.start {
			continue
		}
		var p clip.Path
		p.Begin(gtx.Ops)
		for k := rng.start; k < rng.end; k++ {
			seg := st.isoSegs[k]
			p.MoveTo(f32.Pt(carpetMapX(seg.x0, vr, plotBox), carpetMapY(seg.y0, vr, plotBox)))
			p.LineTo(f32.Pt(carpetMapX(seg.x1, vr, plotBox), carpetMapY(seg.y1, vr, plotBox)))
		}
		col := carpetIsoColor(th, curve, i)
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: 1.8}.Op())

		if curve.Label != "" {
			mid := st.isoSegs[(rng.start+rng.end)/2]
			lx := int(carpetMapX(0.5*(mid.x0+mid.x1), vr, plotBox)) + 4
			ly := int(carpetMapY(0.5*(mid.y0+mid.y1), vr, plotBox)) - 14
			drawCarpetTextAt(gtx, th, curve.Label, lx, ly, carpetMinTextSp, col)
		}
	}
}

func drawCarpetCurveLabels(gtx layout.Context, th *theme.Theme, spec CarpetPlotSpec, vr ViewRange, plotBox image.Rectangle, st *CarpetPlotState) {
	stepR := max(1, spec.Rows/4)
	for r := 0; r < spec.Rows; r += stepR {
		if r >= len(st.varALabels) {
			break
		}
		cell := spec.Grid[r*spec.Cols+spec.Cols-1]
		if !isFinite(cell.X) || !isFinite(cell.Y) {
			continue
		}
		px := int(carpetMapX(cell.X, vr, plotBox)) + 4
		py := int(carpetMapY(cell.Y, vr, plotBox)) - 7
		if px >= plotBox.Min.X && px < plotBox.Max.X-24 && py >= plotBox.Min.Y && py < plotBox.Max.Y-12 {
			drawCarpetTextAt(gtx, th, st.varALabels[r], px, py, carpetMinTextSp, th.Pal.TextMuted)
		}
	}
	stepC := max(1, spec.Cols/4)
	for c := 0; c < spec.Cols; c += stepC {
		if c >= len(st.varBLabels) {
			break
		}
		cell := spec.Grid[(spec.Rows-1)*spec.Cols+c]
		if !isFinite(cell.X) || !isFinite(cell.Y) {
			continue
		}
		px := int(carpetMapX(cell.X, vr, plotBox)) - 10
		py := int(carpetMapY(cell.Y, vr, plotBox)) + 4
		if px >= plotBox.Min.X && px < plotBox.Max.X-24 && py >= plotBox.Min.Y && py < plotBox.Max.Y-12 {
			drawCarpetTextAt(gtx, th, st.varBLabels[c], px, py, carpetMinTextSp, th.Pal.TextMuted)
		}
	}
}

func drawCarpetTicksAndTitles(gtx layout.Context, th *theme.Theme, spec CarpetPlotSpec, vr ViewRange, plotBox image.Rectangle, sz image.Point, st *CarpetPlotState) {
	lastX := -1000
	for i, xt := range st.xTicks {
		px := int(carpetMapX(xt, vr, plotBox))
		if px < plotBox.Min.X || px > plotBox.Max.X {
			continue
		}
		fillRect(gtx.Ops, th.Pal.BorderStrong, image.Rect(px, plotBox.Max.Y, px+1, plotBox.Max.Y+4))
		if px-lastX < 44 || i >= len(st.xTickStrs) {
			continue
		}
		lastX = px
		txt := st.xTickStrs[i]
		tx := min(sz.X-len(txt)*7-4, max(4, px-len(txt)*3))
		drawCarpetTextAt(gtx, th, txt, tx, plotBox.Max.Y+4, carpetMinTextSp, th.Pal.TextSecondary)
	}

	lastY := -1000
	for i, yt := range st.yTicks {
		py := int(carpetMapY(yt, vr, plotBox))
		if py < plotBox.Min.Y || py > plotBox.Max.Y {
			continue
		}
		fillRect(gtx.Ops, th.Pal.BorderStrong, image.Rect(plotBox.Min.X-4, py, plotBox.Min.X, py+1))
		if (lastY != -1000 && absInt(py-lastY) < 16) || i >= len(st.yTickStrs) {
			continue
		}
		lastY = py
		drawCarpetTextAt(gtx, th, st.yTickStrs[i], max(4, plotBox.Min.X-48), py-7, carpetMinTextSp, th.Pal.TextSecondary)
	}

	if st.xTitleStr != "" {
		tx := plotBox.Min.X + plotBox.Dx()/2 - len(st.xTitleStr)*3
		drawCarpetTextAt(gtx, th, st.xTitleStr, max(4, tx), min(sz.Y-16, plotBox.Max.Y+18), carpetMinTextSp, th.Pal.TextSecondary)
	}
	if st.yTitleStr != "" {
		drawCarpetTextAt(gtx, th, st.yTitleStr, 6, max(16, plotBox.Min.Y-16), carpetMinTextSp, th.Pal.TextSecondary)
	}
	if spec.Title != "" {
		drawCarpetTextAt(gtx, th, spec.Title, max(8, plotBox.Min.X), 2, unit.Sp(12.5), th.Pal.TextPrimary)
	}
}

func drawCarpetInteractiveOverlay(
	gtx layout.Context,
	th *theme.Theme,
	spec CarpetPlotSpec,
	state *CarpetPlotState,
	vr ViewRange,
	plotBox image.Rectangle,
) {
	state.mu.Lock()
	hovering := state.hovering && state.hoverOK
	hRow, hCol := state.hoverRow, state.hoverCol
	selected := state.selectedOK
	sRow, sCol := state.selectedRow, state.selectedCol
	state.mu.Unlock()

	// Persistent selected-point reticle.
	if selected && sRow >= 0 && sRow < spec.Rows && sCol >= 0 && sCol < spec.Cols {
		cell := spec.Grid[sRow*spec.Cols+sCol]
		if isFinite(cell.X) && isFinite(cell.Y) {
			sx := int(carpetMapX(cell.X, vr, plotBox))
			sy := int(carpetMapY(cell.Y, vr, plotBox))
			if image.Pt(sx, sy).In(plotBox) {
				fillDiamond(gtx.Ops, float32(sx), float32(sy), 6, th.Pal.AccentPrimary)
				fillDiamond(gtx.Ops, float32(sx), float32(sy), 3, th.Pal.BgCanvas)
				fillRect(gtx.Ops, th.Pal.AccentPrimary, image.Rect(sx-9, sy, sx-4, sy+1))
				fillRect(gtx.Ops, th.Pal.AccentPrimary, image.Rect(sx+5, sy, sx+10, sy+1))
				fillRect(gtx.Ops, th.Pal.AccentPrimary, image.Rect(sx, sy-9, sx+1, sy-4))
				fillRect(gtx.Ops, th.Pal.AccentPrimary, image.Rect(sx, sy+5, sx+1, sy+10))
			}
		}
	}

	if !hovering || hRow < 0 || hRow >= spec.Rows || hCol < 0 || hCol >= spec.Cols {
		return
	}
	cell := spec.Grid[hRow*spec.Cols+hCol]
	if !isFinite(cell.X) || !isFinite(cell.Y) {
		return
	}
	hx := int(carpetMapX(cell.X, vr, plotBox))
	hy := int(carpetMapY(cell.Y, vr, plotBox))
	if !image.Pt(hx, hy).In(plotBox) {
		return
	}

	// Crosshair + snapped node ring.
	crossCol := carpetWithAlpha(th.Pal.BorderStrong, 180)
	fillRect(gtx.Ops, crossCol, image.Rect(hx, plotBox.Min.Y, hx+1, plotBox.Max.Y))
	fillRect(gtx.Ops, crossCol, image.Rect(plotBox.Min.X, hy, plotBox.Max.X, hy+1))
	fillRect(gtx.Ops, th.Pal.AccentPrimary, image.Rect(hx-4, hy-4, hx+5, hy+5))
	fillRect(gtx.Ops, th.Pal.BgCanvas, image.Rect(hx-2, hy-2, hx+3, hy+3))

	// Build/reuse readout tooltip lines.
	if !state.tipValid || state.tipRow != hRow || state.tipCol != hCol {
		state.tipRow = hRow
		state.tipCol = hCol
		state.tipValid = true
		state.tipFeas = cell.Feasible
		state.tipLines = state.tipLines[:0]

		varALbl := spec.VarALabel
		if varALbl == "" {
			varALbl = "VarA"
		}
		varBLbl := spec.VarBLabel
		if varBLbl == "" {
			varBLbl = "VarB"
		}
		state.tipLines = append(state.tipLines,
			fmt.Sprintf("%s: %.4g %s  %s: %.4g %s", varALbl, cell.VarA, spec.VarAUnit, varBLbl, cell.VarB, spec.VarBUnit),
			fmt.Sprintf("X: %.4g %s  Y: %.4g %s", cell.X, spec.XUnit, cell.Y, spec.YUnit),
		)
		for i, name := range spec.ScalarNames {
			if i >= len(cell.Scalars) || !isFinite(cell.Scalars[i]) {
				continue
			}
			u := ""
			if i < len(spec.ScalarUnits) {
				u = spec.ScalarUnits[i]
			}
			if u != "" {
				state.tipLines = append(state.tipLines, fmt.Sprintf("%s: %.4g %s", name, cell.Scalars[i], u))
			} else {
				state.tipLines = append(state.tipLines, fmt.Sprintf("%s: %.4g", name, cell.Scalars[i]))
			}
		}
		if cell.Feasible {
			state.tipLines = append(state.tipLines, "Status: Feasible")
		} else {
			state.tipLines = append(state.tipLines, "Status: Infeasible")
		}
	}

	lineH := 16
	cardW := 212
	cardH := len(state.tipLines)*lineH + 10
	cx := hx + 12
	if cx+cardW > plotBox.Max.X-4 {
		cx = hx - cardW - 12
	}
	cx = max(plotBox.Min.X+4, cx)
	cy := hy + 10
	if cy+cardH > plotBox.Max.Y-4 {
		cy = hy - cardH - 10
	}
	cy = max(plotBox.Min.Y+4, cy)

	card := image.Rect(cx, cy, cx+cardW, cy+cardH)
	rr := clip.UniformRRect(card, gtx.Dp(unit.Dp(2)))
	paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

	for i, line := range state.tipLines {
		col := th.Pal.TextPrimary
		if i == len(state.tipLines)-1 {
			if state.tipFeas {
				col = th.Pal.TextSecondary
			} else {
				col = th.Pal.StatusCritical
			}
		}
		drawCarpetTextAt(gtx, th, line, cx+8, cy+5+i*lineH, carpetMinTextSp, col)
	}
}

func drawCarpetResetButton(gtx layout.Context, th *theme.Theme, state *CarpetPlotState, plotBox image.Rectangle) {
	if _, active := state.View(); !active {
		return
	}
	const btnW, btnH = 78, 22
	rect := image.Rect(plotBox.Max.X-btnW-6, plotBox.Min.Y+6, plotBox.Max.X-6, plotBox.Min.Y+6+btnH)
	if state.resetBtn.Clicked(gtx) {
		state.ResetView()
		return
	}

	bg := th.Pal.BgElevated
	if state.resetBtn.Hovered() {
		bg = th.Pal.BgHover
	}
	rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(2)))
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	drawCarpetTextAt(gtx, th, "Reset View", rect.Min.X+8, rect.Min.Y+3, carpetMinTextSp, th.Pal.TextPrimary)

	stack := op.Offset(rect.Min).Push(gtx.Ops)
	cgtx := gtx
	cgtx.Constraints = layout.Exact(rect.Size())
	state.resetBtn.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: rect.Size()}
	})
	stack.Pop()
}
