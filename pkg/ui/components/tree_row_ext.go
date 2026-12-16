package components

import (
	"image"
	"sync"
	"weak"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

var (
	treeChevronMu  sync.Mutex
	treeChevronMap = map[weak.Pointer[widget.Clickable]]*widget.Clickable{}
)

func getTreeChevronClick(rowClk *widget.Clickable) *widget.Clickable {
	if rowClk == nil {
		return nil
	}
	wp := weak.Make(rowClk)
	treeChevronMu.Lock()
	defer treeChevronMu.Unlock()
	if c, ok := treeChevronMap[wp]; ok {
		return c
	}
	if len(treeChevronMap) > 512 {
		for k := range treeChevronMap {
			if k.Value() == nil {
				delete(treeChevronMap, k)
			}
		}
	}
	c := new(widget.Clickable)
	treeChevronMap[wp] = c
	return c
}

// TreeRowWithDisclosure renders a 24dp desktop hierarchy tree row where the
// disclosure chevron has its own independent hit target (firing only onToggle)
// separated from the row body click target (firing only onSelect).
// If chevronClk is nil and onToggle != nil, an internal per-row clickable is
// lazily allocated and tracked via weak.Pointer.
func TreeRowWithDisclosure(
	gtx layout.Context,
	th *theme.Theme,
	rowClk, chevronClk *widget.Clickable,
	depth int,
	hasChildren, expanded, selected bool,
	tag, label, meta string,
	onSelect, onToggle func(),
) layout.Dimensions {
	if chevronClk == nil && hasChildren && onToggle != nil {
		chevronClk = getTreeChevronClick(rowClk)
	}
	return treeRowLayout(gtx, th, rowClk, chevronClk, depth, hasChildren, expanded, selected, tag, label, meta, onSelect, onToggle)
}

func treeRowLayout(
	gtx layout.Context,
	th *theme.Theme,
	clk, chevronClk *widget.Clickable,
	depth int,
	hasChildren, expanded, selected bool,
	tag, label, meta string,
	onClick, onToggle func(),
) layout.Dimensions {
	if chevronClk != nil && hasChildren {
		for chevronClk.Clicked(gtx) {
			if onToggle != nil {
				onToggle()
			}
		}
	}
	if clk != nil {
		for clk.Clicked(gtx) {
			if onClick != nil {
				onClick()
			}
		}
	}
	if depth < 0 {
		depth = 0
	}
	h := gtx.Dp(unit.Dp(24))
	w := gtx.Constraints.Max.X
	stepPx := gtx.Dp(unit.Dp(14))
	basePad := gtx.Dp(unit.Dp(8))
	caretW := gtx.Dp(unit.Dp(16))
	caretX := basePad + depth*stepPx

	separateChevron := hasChildren && chevronClk != nil

	drawRow := func(gtx layout.Context) layout.Dimensions {
		hovered, _ := trackHover(gtx, clk)
		rect := image.Rect(0, 0, w, h)
		if selected {
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			if hovered {
				paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
			}
			// Crisp 2px left selection bar
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, h)}.Op())
		} else if hovered {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(rect).Path(), Width: 1}.Op())
		}
		if clk != nil {
			addPointerCursor(gtx, rect)
		}

		// Subtle vertical indent guide ticks
		guideCol := withAlpha(th.Pal.BorderSubtle, 140)
		for d := 0; d < depth; d++ {
			gx := basePad + d*stepPx + caretW/2
			if gx < w {
				paint.FillShape(gtx.Ops, guideCol, clip.Rect{
					Min: image.Pt(gx, 0),
					Max: image.Pt(gx+1, h),
				}.Op())
			}
		}

		leftIndentDp := unit.Dp(8 + depth*14)
		rgtx := gtx
		rgtx.Constraints = layout.Exact(rect.Max)
		clipStack := clip.Rect(rect).Push(gtx.Ops)
		layout.Inset{Left: leftIndentDp, Right: unit.Dp(8)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						triSz := gtx.Dp(unit.Dp(8))
						// When separateChevron is active, the chevron is drawn in the
						// independent top-layer hit target so its click does not bubble to clk.
						if hasChildren && !separateChevron {
							drawDisclosureTriangle(gtx.Ops, float32(caretW)*0.5, float32(triSz)*0.5, float32(triSz), expanded, th.Pal.TextSecondary)
						}
						return layout.Dimensions{Size: image.Pt(caretW, triSz)}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if tag == "" {
							return layout.Dimensions{}
						}
						return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							macro := op.Record(gtx.Ops)
							tdims := layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := Label(th, tag)
								lbl.TextSize = unit.Sp(12)
								lbl.Font.Weight = font.SemiBold
								lbl.MaxLines = 1
								lbl.Color = th.Pal.TextSecondary
								return lbl.Layout(gtx, th)
							})
							tcall := macro.Stop()
							trect := image.Rect(0, 0, tdims.Size.X, tdims.Size.Y)
							rr := clip.UniformRRect(trect, gtx.Dp(unit.Dp(2)))
							paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
							paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
							tcall.Add(gtx.Ops)
							return tdims
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := Label(th, label)
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						if selected {
							lbl.Font.Weight = font.SemiBold
						}
						lbl.Color = th.Pal.TextPrimary
						return CenteredText(gtx, th, h, layout.W, lbl)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if meta == "" {
							return layout.Dimensions{}
						}
						metaCap := max(gtx.Dp(unit.Dp(32)), (w*36)/100)
						if gtx.Constraints.Max.X > metaCap {
							gtx.Constraints.Max.X = metaCap
						}
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := Label(th, meta)
							lbl.TextSize = unit.Sp(12)
							lbl.MaxLines = 1
							lbl.Color = th.Pal.TextMuted
							return CenteredText(gtx, th, h, layout.E, lbl)
						})
					}),
				)
			})
		})
		clipStack.Pop()
		return layout.Dimensions{Size: rect.Max}
	}

	var dims layout.Dimensions
	if clk == nil {
		dims = drawRow(gtx)
	} else {
		dims = clk.Layout(gtx, drawRow)
	}

	// Independent disclosure chevron hit target layered AFTER clk.Layout so
	// pointer hits on the chevron resolve solely to chevronClk without selecting.
	if separateChevron && caretX < w {
		hitW := min(caretW, w-caretX)
		if hitW > 0 {
			off := op.Offset(image.Pt(caretX, 0)).Push(gtx.Ops)
			cgtx := gtx
			cgtx.Constraints = layout.Exact(image.Pt(hitW, h))
			chevronClk.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
				cHovered, cPressed := trackHover(gtx, chevronClk)
				cRect := image.Rect(0, 0, hitW, h)
				triCol := th.Pal.TextSecondary
				if cPressed {
					paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(cRect).Op())
					triCol = th.Pal.AccentPrimary
				} else if cHovered {
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(cRect).Op())
					triCol = th.Pal.TextPrimary
				}
				addPointerCursor(gtx, cRect)
				triSz := float32(gtx.Dp(unit.Dp(8)))
				drawDisclosureTriangle(gtx.Ops, float32(hitW)*0.5, float32(h)*0.5, triSz, expanded, triCol)
				return layout.Dimensions{Size: cRect.Max}
			})
			off.Pop()
		}
	}

	return dims
}
