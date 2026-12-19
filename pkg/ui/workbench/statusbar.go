package workbench

import (
	"image"
	"image/color"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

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

	// Record right-aligned items first to reserve their width cleanly (separated by ·).
	type cellRec struct {
		w    int
		call op.CallOp
	}
	edgePad := gtx.Dp(unit.Dp(14))
	rightRecs := make([]cellRec, 0, len(rightItems)*2)
	rightTotalW := 0
	for i, it := range rightItems {
		if i > 0 {
			m := op.Record(gtx.Ops)
			dgtx := gtx
			dgtx.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(totalW, h)}
			d := layoutStatusDot(dgtx, th, h)
			call := m.Stop()
			if d.Size.X > 0 {
				rightRecs = append(rightRecs, cellRec{w: d.Size.X, call: call})
				rightTotalW += d.Size.X
			}
		}
		m := op.Record(gtx.Ops)
		cgtx := gtx
		cgtx.Constraints.Min = image.Point{}
		cgtx.Constraints.Max = image.Pt(max(0, totalW-edgePad*2), h)
		d := s.layoutStatusCell(cgtx, th, it)
		call := m.Stop()
		if d.Size.X <= 0 {
			continue
		}
		rightRecs = append(rightRecs, cellRec{w: d.Size.X, call: call})
		rightTotalW += d.Size.X
	}

	cl := clip.Rect{Max: image.Pt(totalW, h)}.Push(gtx.Ops)

	leftBudget := max(0, totalW-rightTotalW-edgePad*2)
	curX := edgePad
	if leftBudget > 0 {
		lcl := clip.Rect{Min: image.Pt(edgePad, 0), Max: image.Pt(edgePad+leftBudget, h)}.Push(gtx.Ops)
		for i, it := range leftItems {
			if curX >= edgePad+leftBudget {
				break
			}
			if i > 0 {
				off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
				dgtx := gtx
				dgtx.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(max(0, edgePad+leftBudget-curX), h)}
				dd := layoutStatusDot(dgtx, th, h)
				off.Pop()
				curX += dd.Size.X
				if curX >= edgePad+leftBudget {
					break
				}
			}
			off := op.Offset(image.Pt(curX, 0)).Push(gtx.Ops)
			cgtx := gtx
			cgtx.Constraints.Min = image.Point{}
			cgtx.Constraints.Max = image.Pt(max(0, edgePad+leftBudget-curX), h)
			d := s.layoutStatusCell(cgtx, th, it)
			off.Pop()
			curX += d.Size.X
		}
		lcl.Pop()
	}

	rx := max(curX, totalW-edgePad-rightTotalW)
	for _, rec := range rightRecs {
		if rx >= totalW-edgePad {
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

func layoutStatusDot(gtx layout.Context, th *theme.Theme, h int) layout.Dimensions {
	return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := components.Label(th, "·")
		lbl.TextSize = unit.Sp(12)
		lbl.Color = th.Pal.TextMuted
		lbl.MaxLines = 1
		return components.CenteredText(gtx, th, h, layout.Center, lbl)
	})
}

func (s *Shell) layoutStatusCell(gtx layout.Context, th *theme.Theme, item ResolvedStatusItem) layout.Dimensions {
	accent := statusToneColor(th, item.Tone)
	drawQuiet := func(gtx layout.Context, hovered bool) layout.Dimensions {
		h := max(1, gtx.Constraints.Max.Y)
		m := op.Record(gtx.Ops)
		cgtx := gtx
		cgtx.Constraints.Min = image.Point{}
		cgtx.Constraints.Max = image.Pt(max(0, gtx.Constraints.Max.X), h)
		d := layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
			lbl := components.Label(th, item.Text)
			lbl.TextSize = unit.Sp(12)
			lbl.MaxLines = 1
			if accent.A > 0 {
				lbl.Color = accent
			} else if hovered {
				lbl.Color = th.Pal.TextPrimary
			} else {
				lbl.Color = th.Pal.TextMuted
			}
			return components.CenteredText(gtx, th, h, layout.W, lbl)
		})
		call := m.Stop()
		if d.Size.X <= 0 {
			return layout.Dimensions{}
		}
		if hovered {
			padY := gtx.Dp(unit.Dp(2))
			pillH := max(1, h-padY*2)
			pillRect := image.Rect(0, padY, d.Size.X, padY+pillH)
			rr := clip.UniformRRect(pillRect, min(gtx.Dp(th.RadiusCADControl), pillH/2))
			paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
		}
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: image.Pt(d.Size.X, h)}
	}
	if item.OnClick == nil {
		return drawQuiet(gtx, false)
	}
	clk := &s.statusClicks[item.Index]
	for clk.Clicked(gtx) {
		item.OnClick()
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		hovered := updateHover(gtx, clk, &s.statusHovered[item.Index])
		d := drawQuiet(gtx, hovered)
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
