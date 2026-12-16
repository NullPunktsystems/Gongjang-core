package workbench

import (
	"image"
	"image/color"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// ResolveStatusItems applies responsive width filtering and label shortening
// to items for a window of width windowWidthDp:
//   - Items with MinWidthDp > 0 and windowWidthDp < MinWidthDp are dropped.
//   - Below StatusNarrowWidthDp (1100dp), items with Priority > 0 are dropped.
//   - Below StatusCompactWidthDp (1440dp), items with Priority > 1 are dropped
//     and ShortLabel is preferred when non-empty.
func ResolveStatusItems(items []StatusItem, windowWidthDp int) []ResolvedStatusItem {
	if len(items) == 0 {
		return nil
	}
	compact := windowWidthDp < StatusCompactWidthDp
	narrow := windowWidthDp < StatusNarrowWidthDp
	out := make([]ResolvedStatusItem, 0, len(items))
	for i, it := range items {
		if it.MinWidthDp > 0 && windowWidthDp < it.MinWidthDp {
			continue
		}
		if narrow && it.Priority > 0 {
			continue
		}
		if compact && it.Priority > 1 {
			continue
		}
		txt := it.Label
		if compact && it.ShortLabel != "" {
			txt = it.ShortLabel
		}
		if txt == "" {
			continue
		}
		out = append(out, ResolvedStatusItem{
			Index:      i,
			Text:       txt,
			AlignRight: it.AlignRight,
			Tone:       it.Tone,
			OnClick:    it.OnClick,
		})
	}
	return out
}

func (s *Shell) ensureStatusState(n int) {
	if len(s.statusClicks) < n {
		grown := make([]widget.Clickable, n)
		copy(grown, s.statusClicks)
		s.statusClicks = grown
	}
	if len(s.statusHovered) < n {
		grown := make([]bool, n)
		copy(grown, s.statusHovered)
		s.statusHovered = grown
	}
}

func (s *Shell) layoutStatusBar(gtx layout.Context, th *theme.Theme, items []StatusItem) layout.Dimensions {
	totalW := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y
	if totalW <= 0 || h <= 0 {
		return layout.Dimensions{Size: image.Pt(max(0, totalW), max(0, h))}
	}

	paint.FillShape(gtx.Ops, th.Pal.BgWindow, clip.Rect{Max: image.Pt(totalW, h)}.Op())

	s.ensureStatusState(len(items))
	resolved := ResolveStatusItems(items, pxToDp(gtx, totalW))
	if len(resolved) == 0 {
		return layout.Dimensions{Size: image.Pt(totalW, h)}
	}

	var leftItems, rightItems []ResolvedStatusItem
	for _, it := range resolved {
		if it.AlignRight {
			rightItems = append(rightItems, it)
		} else {
			leftItems = append(leftItems, it)
		}
	}

	// Record right-aligned cells first to reserve their width cleanly.
	type cellRec struct {
		w    int
		call op.CallOp
	}
	rightRecs := make([]cellRec, 0, len(rightItems))
	rightTotalW := 0
	for _, it := range rightItems {
		m := op.Record(gtx.Ops)
		cgtx := gtx
		cgtx.Constraints.Min = image.Point{}
		cgtx.Constraints.Max = image.Pt(totalW, h)
		d := s.layoutStatusCell(cgtx, th, it)
		call := m.Stop()
		if d.Size.X <= 0 {
			continue
		}
		rightRecs = append(rightRecs, cellRec{w: d.Size.X, call: call})
		rightTotalW += d.Size.X
	}

	cl := clip.Rect{Max: image.Pt(totalW, h)}.Push(gtx.Ops)

	leftBudget := max(0, totalW-rightTotalW)
	curX := 0
	if leftBudget > 0 {
		lcl := clip.Rect{Max: image.Pt(leftBudget, h)}.Push(gtx.Ops)
		for _, it := range leftItems {
			if curX >= leftBudget {
				break
			}
			off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
			cgtx := gtx
			cgtx.Constraints.Min = image.Point{}
			cgtx.Constraints.Max = image.Pt(max(0, leftBudget-curX), h)
			d := s.layoutStatusCell(cgtx, th, it)
			off.Pop()
			curX += d.Size.X
		}
		lcl.Pop()
	}

	rx := max(curX, totalW-rightTotalW)
	for _, rec := range rightRecs {
		if rx >= totalW {
			break
		}
		off := op.Offset(image.Pt(rx, 0)).Push(gtx.Ops)
		rec.call.Add(gtx.Ops)
		off.Pop()
		rx += rec.w
	}

	cl.Pop()
	return layout.Dimensions{Size: image.Pt(totalW, h)}
}

func (s *Shell) layoutStatusCell(gtx layout.Context, th *theme.Theme, item ResolvedStatusItem) layout.Dimensions {
	accent := statusToneColor(th, item.Tone)
	drawPill := func(gtx layout.Context, hovered bool) layout.Dimensions {
		padX := gtx.Dp(unit.Dp(3))
		padY := gtx.Dp(unit.Dp(2))
		h := max(1, gtx.Constraints.Max.Y)
		pillH := max(1, h-padY*2)
		m := op.Record(gtx.Ops)
		cgtx := gtx
		cgtx.Constraints.Min = image.Point{}
		cgtx.Constraints.Max = image.Pt(max(0, gtx.Constraints.Max.X-padX*2), pillH)
		d := components.StatusCell(cgtx, th, item.Text, accent)
		call := m.Stop()
		if d.Size.X <= 0 {
			return layout.Dimensions{}
		}
		pillRect := image.Rect(padX, padY, padX+d.Size.X, padY+pillH)
		rad := min(gtx.Dp(th.RadiusPill), pillH/2)
		rr := clip.UniformRRect(pillRect, rad)
		bg := th.Pal.GlassFill
		if hovered {
			bg = th.Pal.BgHover
		}
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, th.Pal.GlassRimSide, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		off := op.Offset(image.Pt(padX, padY)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return layout.Dimensions{Size: image.Pt(d.Size.X+padX*2, h)}
	}
	if item.OnClick == nil {
		return drawPill(gtx, false)
	}
	clk := &s.statusClicks[item.Index]
	for clk.Clicked(gtx) {
		item.OnClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hovered := updateHover(gtx, clk, &s.statusHovered[item.Index])
		d := drawPill(gtx, hovered)
		addPointerCursor(gtx, image.Rect(0, 0, d.Size.X, d.Size.Y))
		return d
	})
}

func statusToneColor(th *theme.Theme, tone components.Tone) color.NRGBA {
	var neutral color.NRGBA
	switch tone {
	case components.ToneCaution:
		return th.Pal.StatusCaution
	case components.ToneCritical:
		return th.Pal.StatusCritical
	default:
		return neutral
	}
}
