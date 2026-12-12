package components

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// CommandItem represents a single executable action inside CommandPalette.
type CommandItem struct {
	ID       string
	Category string
	Title    string
	Subtitle string
	Shortcut string
	OnRun    func()
}

// CommandPalette is a stateful, keyboard-navigable industrial command launcher
// built with HRow and CenteredLabel. Store it on the owning view struct so
// editor, list, and click state persist across frames.
type CommandPalette struct {
	Open     bool
	Query    widget.Editor
	List     widget.List
	Selected int

	prevQuery      string
	focusRequested bool
	rowClicks      []widget.Clickable
	backdrop       widget.Clickable
}

// Show opens the palette, clears any previous search text, and focuses the query editor.
func (p *CommandPalette) Show() {
	p.Open = true
	p.Selected = 0
	p.prevQuery = ""
	p.Query.SetText("")
	p.focusRequested = true
}

// Close dismisses the palette.
func (p *CommandPalette) Close() {
	p.Open = false
	p.focusRequested = false
}

// Filtered returns the subset of items matching the current query text
// (case-insensitive substring match over Title, Category, Subtitle, ID, and Shortcut).
func (p *CommandPalette) Filtered(items []CommandItem) []CommandItem {
	q := strings.ToLower(strings.TrimSpace(p.Query.Text()))
	if q == "" {
		return items
	}
	out := make([]CommandItem, 0, len(items))
	for _, it := range items {
		if strings.Contains(strings.ToLower(it.Title), q) ||
			strings.Contains(strings.ToLower(it.Category), q) ||
			strings.Contains(strings.ToLower(it.Subtitle), q) ||
			strings.Contains(strings.ToLower(it.ID), q) ||
			strings.Contains(strings.ToLower(it.Shortcut), q) {
			out = append(out, it)
		}
	}
	return out
}

// Layout renders the CommandPalette modal overlay when Open is true.
func (p *CommandPalette) Layout(gtx layout.Context, th *theme.Theme, items []CommandItem) layout.Dimensions {
	if !p.Open {
		return layout.Dimensions{}
	}

	p.Query.SingleLine = true
	p.Query.Submit = true
	p.List.Axis = layout.Vertical

	if p.focusRequested {
		gtx.Execute(key.FocusCmd{Tag: &p.Query})
		p.focusRequested = false
	}

	filtered := p.Filtered(items)
	curQuery := p.Query.Text()
	if curQuery != p.prevQuery {
		p.prevQuery = curQuery
		p.Selected = 0
	}

	var runItem *CommandItem
	// Drain editor submit events.
	for {
		ev, ok := p.Query.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit && len(filtered) > 0 {
			idx := clampIndex(p.Selected, len(filtered))
			chosen := filtered[idx]
			runItem = &chosen
		}
	}

	// Drain keyboard navigation events routed to the palette or query editor.
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: key.NameUpArrow},
			key.Filter{Name: key.NameDownArrow},
			key.Filter{Name: key.NameReturn},
			key.Filter{Name: key.NameEnter},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NameEscape:
			p.Close()
			return layout.Dimensions{}
		case key.NameUpArrow:
			if len(filtered) > 0 {
				p.Selected = (p.Selected - 1 + len(filtered)) % len(filtered)
			}
		case key.NameDownArrow:
			if len(filtered) > 0 {
				p.Selected = (p.Selected + 1) % len(filtered)
			}
		case key.NameReturn, key.NameEnter:
			if len(filtered) > 0 {
				idx := clampIndex(p.Selected, len(filtered))
				chosen := filtered[idx]
				runItem = &chosen
			}
		}
	}

	if len(filtered) > 0 {
		p.Selected = clampIndex(p.Selected, len(filtered))
	} else {
		p.Selected = 0
	}

	if runItem != nil {
		p.Close()
		if runItem.OnRun != nil {
			runItem.OnRun()
		}
		return layout.Dimensions{}
	}

	for p.backdrop.Clicked(gtx) {
		p.Close()
		return layout.Dimensions{}
	}

	if cap(p.rowClicks) < len(filtered) {
		p.rowClicks = make([]widget.Clickable, len(filtered))
	} else {
		p.rowClicks = p.rowClicks[:len(filtered)]
	}

	fullSz := gtx.Constraints.Max
	scrim := color.NRGBA{R: 0, G: 0, B: 0, A: 112}
	if !th.Dark {
		scrim = color.NRGBA{R: 17, G: 19, B: 21, A: 72}
	}

	// Full-viewport clickable scrim backdrop.
	p.backdrop.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: fullSz}.Op())
		return layout.Dimensions{Size: fullSz}
	})

	// Modal geometry: centered horizontally, positioned near upper-third.
	modalW := min(gtx.Dp(unit.Dp(560)), max(gtx.Dp(unit.Dp(320)), fullSz.X-gtx.Dp(unit.Dp(32))))
	maxListH := min(gtx.Dp(unit.Dp(320)), max(gtx.Dp(unit.Dp(120)), fullSz.Y-gtx.Dp(unit.Dp(180))))
	topOff := min(gtx.Dp(unit.Dp(72)), max(gtx.Dp(unit.Dp(16)), fullSz.Y/8))
	leftOff := max(0, (fullSz.X-modalW)/2)

	stack := op.Offset(image.Pt(leftOff, topOff)).Push(gtx.Ops)
	modalGtx := gtx
	modalGtx.Constraints = layout.Constraints{
		Min: image.Pt(modalW, 0),
		Max: image.Pt(modalW, max(gtx.Dp(unit.Dp(160)), fullSz.Y-topOff-gtx.Dp(unit.Dp(24)))),
	}

	p.layoutPlate(modalGtx, th, filtered, len(items), maxListH)
	stack.Pop()

	return layout.Dimensions{Size: fullSz}
}

func (p *CommandPalette) layoutPlate(
	gtx layout.Context,
	th *theme.Theme,
	filtered []CommandItem,
	totalCount int,
	maxListH int,
) layout.Dimensions {
	searchH := gtx.Dp(unit.Dp(34))
	footerH := gtx.Dp(unit.Dp(24))
	rowH := gtx.Dp(unit.Dp(30))

	macro := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Search bar row.
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, searchH)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
				Min: image.Pt(0, searchH-1),
				Max: image.Pt(w, searchH),
			}.Op())
			return HRow(gtx, searchH, unit.Dp(10),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, ">")
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.AccentPrimary
					return CenteredLabel(gtx, searchH, layout.W, lbl)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					ed := material.Editor(th.Mat, &p.Query, "Type a command...")
					ed.TextSize = unit.Sp(12.5)
					ed.Color = th.Pal.TextPrimary
					ed.HintColor = th.Pal.TextMuted
					return ed.Layout(gtx)
				}),
			)
		}),
		// Scrollable command list.
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			listH := min(maxListH, max(rowH, len(filtered)*rowH))
			lgtx := gtx
			lgtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
			lgtx.Constraints.Max = image.Pt(gtx.Constraints.Max.X, listH)

			if len(filtered) == 0 {
				return HRow(lgtx, rowH, unit.Dp(12),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, "No matching commands")
						lbl.TextSize = unit.Sp(12)
						lbl.Color = th.Pal.TextMuted
						return CenteredLabel(gtx, rowH, layout.W, lbl)
					}),
				)
			}

			return p.List.Layout(lgtx, len(filtered), func(gtx layout.Context, i int) layout.Dimensions {
				it := filtered[i]
				return CommandPaletteRow(gtx, th, it, i == p.Selected, &p.rowClicks[i], func() {
					p.Close()
					if it.OnRun != nil {
						it.OnRun()
					}
				})
			})
		}),
		// Crisp footer with item count and key hints.
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, footerH)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(w, 1)}.Op())
			countText := fmt.Sprintf("%d commands", totalCount)
			if len(filtered) != totalCount {
				countText = fmt.Sprintf("%d / %d matches", len(filtered), totalCount)
			}
			return HRow(gtx, footerH, unit.Dp(10),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, countText)
					lbl.TextSize = unit.Sp(12)
					lbl.Color = th.Pal.TextMuted
					lbl.MaxLines = 1
					return CenteredLabel(gtx, footerH, layout.W, lbl)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, "Up/Down  Enter  Esc")
					lbl.TextSize = unit.Sp(12)
					lbl.Color = th.Pal.TextMuted
					lbl.MaxLines = 1
					return CenteredLabel(gtx, footerH, layout.E, lbl)
				}),
			)
		}),
	)
	call := macro.Stop()

	rect := image.Rect(0, 0, gtx.Constraints.Max.X, dims.Size.Y)
	r := gtx.Dp(unit.Dp(1))
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, rr.Op(gtx.Ops))
	call.Add(gtx.Ops)
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

	// Register hit area for keyboard focus routing.
	hit := clip.Rect(rect).Push(gtx.Ops)
	event.Op(gtx.Ops, p)
	hit.Pop()

	return layout.Dimensions{Size: rect.Max}
}

// CommandPaletteRow renders a single 30dp CommandPalette row using HRow and
// CenteredLabel. Only the selected row carries a 2px left Signal Orange accent
// bar and Signal Orange category tag; unselected rows stay quiet muted graphite.
func CommandPaletteRow(
	gtx layout.Context,
	th *theme.Theme,
	item CommandItem,
	selected bool,
	clk *widget.Clickable,
	onRun func(),
) layout.Dimensions {
	if clk != nil {
		for clk.Clicked(gtx) {
			if onRun != nil {
				onRun()
			}
		}
	}
	rowH := gtx.Dp(unit.Dp(30))
	w := gtx.Constraints.Max.X

	draw := func(gtx layout.Context) layout.Dimensions {
		hovered := clk != nil && clk.Hovered()
		rect := image.Rect(0, 0, w, rowH)
		switch {
		case selected:
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rect).Op())
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, rowH)}.Op())
		case hovered:
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rect).Op())
		}

		// Subtle 1px bottom divider.
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
			Min: image.Pt(0, rowH-1),
			Max: image.Pt(w, rowH),
		}.Op())

		children := make([]layout.FlexChild, 0, 5)
		if item.Category != "" {
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					catW := gtx.Dp(unit.Dp(76))
					cgtx := gtx
					cgtx.Constraints.Min.X = catW
					cgtx.Constraints.Max.X = catW
					lbl := material.Body2(th.Mat, strings.ToUpper(item.Category))
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					if selected {
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.AccentPrimary
					} else {
						lbl.Color = th.Pal.TextMuted
					}
					return CenteredLabel(cgtx, rowH, layout.W, lbl)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			)
		}

		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			text := item.Title
			if item.Subtitle != "" {
				text = item.Title + " — " + item.Subtitle
			}
			lbl := material.Body2(th.Mat, text)
			lbl.TextSize = unit.Sp(12)
			lbl.MaxLines = 1
			if selected {
				lbl.Font.Weight = font.SemiBold
				lbl.Color = th.Pal.TextPrimary
			} else {
				lbl.Color = th.Pal.TextSecondary
			}
			return CenteredLabel(gtx, rowH, layout.W, lbl)
		}))

		if item.Shortcut != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, item.Shortcut)
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextMuted
					return CenteredLabel(gtx, rowH, layout.E, lbl)
				}),
			)
		}

		return HRow(gtx, rowH, unit.Dp(10), children...)
	}

	if clk == nil {
		return draw(gtx)
	}
	return clk.Layout(gtx, draw)
}

func clampIndex(idx, n int) int {
	if n <= 0 {
		return 0
	}
	if idx < 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	return idx
}
