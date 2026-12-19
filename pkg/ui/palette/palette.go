// Package palette provides a domain-agnostic industrial fuzzy command palette
// with keyboard navigation, MRU sorting, category tags highlighted exclusively
// on the focused row, and shortcut hints.
package palette

import (
	"fmt"
	"image"
	"image/color"
	"sort"
	"strings"
	"unicode"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const (
	defaultMaxVisible = 32
	minUITextSp       = unit.Sp(12)
)

// CommandItem describes a single executable action surfaced in CommandPalette.
type CommandItem struct {
	ID       string
	Category string
	Title    string
	Subtitle string
	Shortcut string
	Keywords []string
	Execute  func()
}

// CommandPalette is a retained-state, keyboard-navigable industrial command
// launcher with fuzzy matching and MRU (most-recently-used) ranking.
type CommandPalette struct {
	Placeholder string
	MaxVisible  int

	open            bool
	needFocus       bool
	needSelectAll   bool
	queryEd         widget.Editor
	list            widget.List
	backdropClk     widget.Clickable
	closeClk        widget.Clickable
	rowClicks       map[string]*widget.Clickable
	selectedIdx     int
	prevQuery       string
	lastListHeight  int

	mruSeq  uint64
	mruRank map[string]uint64
}

// New constructs a retained CommandPalette ready for immediate-mode Layout.
func New() *CommandPalette {
	p := &CommandPalette{
		Placeholder: "Search commands...",
		MaxVisible:  defaultMaxVisible,
		list:        widget.List{List: layout.List{Axis: layout.Vertical}},
		rowClicks:   make(map[string]*widget.Clickable),
		mruRank:     make(map[string]uint64),
	}
	p.queryEd.SingleLine = true
	p.queryEd.Submit = true
	return p
}

// IsOpen reports whether the command palette modal is currently visible.
func (p *CommandPalette) IsOpen() bool { return p.open }

// Open displays the palette, resets selection to the top match, selects all
// existing query text for immediate replacement, and requests keyboard focus.
func (p *CommandPalette) Open() {
	p.open = true
	p.needFocus = true
	p.needSelectAll = true
	p.selectedIdx = 0
	p.list.Position = layout.Position{}
	if n := len([]rune(p.queryEd.Text())); n > 0 {
		p.queryEd.SetCaret(n, 0)
	}
}

// Close hides the palette.
func (p *CommandPalette) Close() {
	p.open = false
	p.needFocus = false
}

// Toggle opens the palette if closed, or closes it if open.
func (p *CommandPalette) Toggle() {
	if p.open {
		p.Close()
	} else {
		p.Open()
	}
}

// Query returns the current search query string.
func (p *CommandPalette) Query() string {
	return p.queryEd.Text()
}

// SetQuery sets the search filter programmatically and resets selection.
func (p *CommandPalette) SetQuery(q string) {
	p.queryEd.SetText(q)
	p.prevQuery = "\x00"
	p.selectedIdx = 0
}

// SelectedIndex returns the currently highlighted result index.
func (p *CommandPalette) SelectedIndex() int {
	return p.selectedIdx
}

// RecordUsage records that command id was executed so MRU sorting prioritizes it.
func (p *CommandPalette) RecordUsage(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	if p.mruRank == nil {
		p.mruRank = make(map[string]uint64)
	}
	p.mruSeq++
	p.mruRank[id] = p.mruSeq
}

// MRURank returns the monotonic recency sequence number for id (0 if unused).
func (p *CommandPalette) MRURank(id string) uint64 {
	if p.mruRank == nil {
		return 0
	}
	return p.mruRank[id]
}

func (p *CommandPalette) clickFor(id string) *widget.Clickable {
	if p.rowClicks == nil {
		p.rowClicks = make(map[string]*widget.Clickable)
	}
	c, ok := p.rowClicks[id]
	if !ok {
		c = &widget.Clickable{}
		p.rowClicks[id] = c
	}
	return c
}

type scoredItem struct {
	item  CommandItem
	score int
	mru   uint64
}

// Filter scores, MRU-sorts, and caps items matching query.
func (p *CommandPalette) Filter(items []CommandItem, query string) []CommandItem {
	q := strings.TrimSpace(query)
	scored := make([]scoredItem, 0, len(items))

	for _, it := range items {
		mru := p.MRURank(it.ID)
		if q == "" {
			scored = append(scored, scoredItem{
				item:  it,
				score: 100,
				mru:   mru,
			})
			continue
		}

		hay := it.Category + " " + it.Title + " " + it.Subtitle + " " + it.Shortcut + " " + strings.Join(it.Keywords, " ")
		sc, ok := FuzzyMatchScore(q, hay)
		if !ok {
			continue
		}
		if titleSc, titleOK := FuzzyMatchScore(q, it.Title); titleOK {
			sc += 40 + titleSc/4
		}
		if mru > 0 {
			sc += 15
		}
		scored = append(scored, scoredItem{
			item:  it,
			score: sc,
			mru:   mru,
		})
	}

	sort.SliceStable(scored, func(i, j int) bool {
		if q == "" {
			if scored[i].mru != scored[j].mru {
				return scored[i].mru > scored[j].mru
			}
			return false
		}
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].mru > scored[j].mru
	})

	limit := p.MaxVisible
	if limit <= 0 {
		limit = defaultMaxVisible
	}
	if len(scored) > limit {
		scored = scored[:limit]
	}

	out := make([]CommandItem, len(scored))
	for i := range scored {
		out[i] = scored[i].item
	}
	return out
}

// FuzzyMatchScore returns a positive relevance score if every rune in query
// appears in order inside target (case-insensitive). Exact prefix matches,
// contiguous substrings, and word-boundary hits receive higher scores.
func FuzzyMatchScore(query, target string) (int, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 100, true
	}
	t := strings.ToLower(target)
	if idx := strings.Index(t, q); idx >= 0 {
		bonus := 80
		if idx == 0 {
			bonus = 120
		} else if idx > 0 && isWordBoundary(rune(t[idx-1])) {
			bonus = 100
		}
		return max(1, bonus-idx/4), true
	}

	qr := []rune(q)
	tr := []rune(t)
	qi := 0
	consec := 0
	score := 0
	for ti := 0; ti < len(tr) && qi < len(qr); ti++ {
		if tr[ti] == qr[qi] {
			qi++
			consec++
			pts := 6 + consec*3
			if ti == 0 || isWordBoundary(tr[ti-1]) {
				pts += 10
			}
			score += pts
		} else {
			consec = 0
		}
	}
	if qi < len(qr) {
		return 0, false
	}
	return max(1, score), true
}

func isWordBoundary(r rune) bool {
	return unicode.IsSpace(r) || r == '-' || r == '_' || r == '.' || r == '/' || r == ':'
}

func (p *CommandPalette) executeItem(it CommandItem) {
	p.RecordUsage(it.ID)
	p.Close()
	if it.Execute != nil {
		it.Execute()
	}
}

// Layout draws the centered machined 2dp Command Palette modal overlay when open.
func (p *CommandPalette) Layout(gtx layout.Context, th *theme.Theme, items []CommandItem) layout.Dimensions {
	if !p.open || th == nil {
		return layout.Dimensions{}
	}

	p.queryEd.SingleLine = true
	p.queryEd.Submit = true
	p.list.Axis = layout.Vertical

	curQuery := p.queryEd.Text()
	if curQuery != p.prevQuery {
		p.prevQuery = curQuery
		p.selectedIdx = 0
	}

	results := p.Filter(items, curQuery)
	if len(results) == 0 {
		p.selectedIdx = 0
	} else if p.selectedIdx >= len(results) {
		p.selectedIdx = len(results) - 1
	} else if p.selectedIdx < 0 {
		p.selectedIdx = 0
	}

	// Process keyboard navigation (Escape, Up, Down, Enter).
	rowH := gtx.Dp(unit.Dp(30))
	navMoved := false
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
			if len(results) > 0 {
				p.selectedIdx = (p.selectedIdx - 1 + len(results)) % len(results)
				navMoved = true
			}
		case key.NameDownArrow:
			if len(results) > 0 {
				p.selectedIdx = (p.selectedIdx + 1) % len(results)
				navMoved = true
			}
		case key.NameReturn, key.NameEnter:
			if p.selectedIdx >= 0 && p.selectedIdx < len(results) {
				p.executeItem(results[p.selectedIdx])
				return layout.Dimensions{}
			}
		}
	}
	if navMoved {
		p.ensureSelectedVisible(len(results), rowH)
		gtx.Execute(op.InvalidateCmd{})
	}

	// Handle Enter submitted directly from widget.Editor.
	for {
		ev, ok := p.queryEd.Update(gtx)
		if !ok {
			break
		}
		if _, submitted := ev.(widget.SubmitEvent); submitted {
			if p.selectedIdx >= 0 && p.selectedIdx < len(results) {
				p.executeItem(results[p.selectedIdx])
				return layout.Dimensions{}
			}
		}
	}

	if p.backdropClk.Clicked(gtx) || p.closeClk.Clicked(gtx) {
		p.Close()
		return layout.Dimensions{}
	}

	if p.needFocus {
		p.needFocus = false
		gtx.Execute(key.FocusCmd{Tag: &p.queryEd})
	}
	if p.needSelectAll {
		p.needSelectAll = false
		if n := len([]rune(p.queryEd.Text())); n > 0 {
			p.queryEd.SetCaret(n, 0)
		}
	}

	winW := gtx.Constraints.Max.X
	winH := gtx.Constraints.Max.Y
	modalW := min(gtx.Dp(unit.Dp(620)), max(gtx.Dp(unit.Dp(280)), winW-gtx.Dp(unit.Dp(32))))
	if modalW > winW {
		modalW = winW
	}
	modalMaxH := min(gtx.Dp(unit.Dp(460)), max(gtx.Dp(unit.Dp(180)), winH-gtx.Dp(unit.Dp(96))))
	if modalMaxH > winH {
		modalMaxH = winH
	}
	modalX := max(0, (winW-modalW)/2)
	minTopY := gtx.Dp(unit.Dp(76))
	modalY := max(minTopY, min(gtx.Dp(unit.Dp(96)), max(0, (winH-modalMaxH)/4)))
	if modalY+modalMaxH > winH {
		modalY = max(minTopY, winH-modalMaxH)
	}

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			scrim := color.NRGBA{R: 0x0B, G: 0x0D, B: 0x10, A: 0x9C}
			if !th.Dark {
				scrim = color.NRGBA{R: 0x18, G: 0x1B, B: 0x1F, A: 0x52}
			}
			paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: gtx.Constraints.Max}.Op())
			return p.backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			st := op.Offset(image.Pt(modalX, modalY)).Push(gtx.Ops)
			defer st.Pop()

			mgtx := gtx
			mgtx.Constraints = layout.Exact(image.Pt(modalW, modalMaxH))

			palFill := color.NRGBA{R: 0x15, G: 0x17, B: 0x20, A: 0xF0}
			if !th.Dark {
				palFill = color.NRGBA{R: 0xF8, G: 0xFA, B: 0xFF, A: 0xF5}
			}
			return components.GlassSurface(mgtx, th, components.GlassOpts{
				Radius:       th.RadiusDock,
				Elevated:     true,
				FillOverride: palFill,
			}, func(gtx layout.Context) layout.Dimensions {
				scope := clip.Rect{Max: image.Pt(modalW, modalMaxH)}.Push(gtx.Ops)
				event.Op(gtx.Ops, p)
				scope.Pop()

				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return p.layoutSearchHeader(gtx, th, len(results))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, 1)}.Op())
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						p.lastListHeight = gtx.Constraints.Max.Y
						if len(results) == 0 {
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, "No matching commands.")
								lbl.TextSize = minUITextSp
								lbl.Color = th.Pal.TextMuted
								return lbl.Layout(gtx)
							})
						}
						return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.List(th.Mat, &p.list).Layout(gtx, len(results), func(gtx layout.Context, idx int) layout.Dimensions {
								act := results[idx]
								return p.layoutActionRow(gtx, th, act, idx == p.selectedIdx)
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return p.layoutFooter(gtx, th, len(results), len(items))
					}),
				)
			})
		}),
	)
}

func (p *CommandPalette) layoutSearchHeader(gtx layout.Context, th *theme.Theme, count int) layout.Dimensions {
	h := gtx.Dp(unit.Dp(40))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())

	placeholder := p.Placeholder
	if strings.TrimSpace(placeholder) == "" {
		placeholder = "Search commands..."
	}

	return components.HRow(gtx, h, unit.Dp(10),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, "CMD")
			lbl.TextSize = minUITextSp
			lbl.Font.Weight = font.Bold
			lbl.Color = th.Pal.AccentPrimary
			return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.CenteredLabel(gtx, h, layout.W, lbl)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			ed := material.Editor(th.Mat, &p.queryEd, placeholder)
			ed.TextSize = unit.Sp(13)
			ed.Color = th.Pal.TextPrimary
			ed.HintColor = th.Pal.TextMuted
			return ed.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			cnt := material.Body2(th.Mat, fmt.Sprintf("%d hits", count))
			cnt.TextSize = minUITextSp
			cnt.Color = th.Pal.TextMuted
			return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.CenteredLabel(gtx, h, layout.E, cnt)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.closeClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				box := image.Pt(gtx.Dp(unit.Dp(40)), gtx.Dp(unit.Dp(22)))
				r := min(gtx.Dp(th.RadiusPill), min(box.X, box.Y)/2)
				if r <= 0 {
					r = min(box.X, box.Y) / 2
				}
				rr := clip.UniformRRect(image.Rectangle{Max: box}, r)
				bg := th.Pal.BgControl
				if bg.A == 0 {
					bg = th.Pal.BgElevated
				}
				if p.closeClk.Hovered() {
					bg = th.Pal.BgHover
				}
				paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
				pst := clip.Rect{Max: box}.Push(gtx.Ops)
				pointer.CursorPointer.Add(gtx.Ops)
				pst.Pop()
				l := material.Body2(th.Mat, "ESC")
				l.TextSize = minUITextSp
				l.Color = th.Pal.TextSecondary
				bgtx := gtx
				bgtx.Constraints = layout.Constraints{Min: image.Pt(box.X, 0), Max: box}
				components.CenteredLabel(bgtx, box.Y, layout.Center, l)
				return layout.Dimensions{Size: box}
			})
		}),
	)
}

func (p *CommandPalette) layoutActionRow(
	gtx layout.Context,
	th *theme.Theme,
	act CommandItem,
	selected bool,
) layout.Dimensions {
	clk := p.clickFor(act.ID)
	for clk.Clicked(gtx) {
		p.executeItem(act)
	}
	rowH := gtx.Dp(unit.Dp(30))
	w := gtx.Constraints.Max.X

	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		clk.Update(gtx)
		hovered := clk.Hovered()
		rect := image.Rect(0, 0, w, rowH)
		inX := min(gtx.Dp(unit.Dp(6)), max(0, w/8))
		pillRect := image.Rect(inX, 1, max(inX, w-inX), max(1, rowH-1))
		pillR := min(gtx.Dp(unit.Dp(10)), min(pillRect.Dx(), pillRect.Dy())/2)
		pillRR := clip.UniformRRect(pillRect, pillR)
		switch {
		case selected:
			paint.FillShape(gtx.Ops, th.Pal.BgSelection, pillRR.Op(gtx.Ops))
		case hovered:
			paint.FillShape(gtx.Ops, th.Pal.BgHover, pillRR.Op(gtx.Ops))
		}
		pst := clip.Rect(rect).Push(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		pst.Pop()

		children := make([]layout.FlexChild, 0, 5)
		if act.Category != "" {
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					catW := gtx.Dp(unit.Dp(96))
					cgtx := gtx
					cgtx.Constraints.Min.X = catW
					cgtx.Constraints.Max.X = catW
					lbl := material.Body2(th.Mat, strings.ToUpper(act.Category))
					lbl.TextSize = minUITextSp
					lbl.MaxLines = 1
					if selected {
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.AccentPrimary
					} else {
						lbl.Color = th.Pal.TextMuted
					}
					return components.CenteredLabel(cgtx, rowH, layout.W, lbl)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			)
		}

		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			text := act.Title
			if act.Subtitle != "" {
				text = act.Title + " - " + act.Subtitle
			}
			lbl := material.Body2(th.Mat, text)
			lbl.TextSize = minUITextSp
			lbl.MaxLines = 1
			if selected {
				lbl.Font.Weight = font.SemiBold
				lbl.Color = th.Pal.TextPrimary
			} else {
				lbl.Color = th.Pal.TextSecondary
			}
			return components.CenteredLabel(gtx, rowH, layout.W, lbl)
		}))

		if act.Shortcut != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, act.Shortcut)
					lbl.TextSize = minUITextSp
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextMuted
					return components.CenteredLabel(gtx, rowH, layout.E, lbl)
				}),
			)
		}

		return components.HRow(gtx, rowH, unit.Dp(10), children...)
	})
}

func (p *CommandPalette) layoutFooter(gtx layout.Context, th *theme.Theme, shown, total int) layout.Dimensions {
	h := gtx.Dp(unit.Dp(26))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(w, 1)}.Op())

	summary := fmt.Sprintf("%d / %d commands", shown, total)
	return components.HRow(gtx, h, unit.Dp(10),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, summary)
			lbl.TextSize = minUITextSp
			lbl.Color = th.Pal.TextMuted
			lbl.MaxLines = 1
			return components.CenteredLabel(gtx, h, layout.W, lbl)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, "Up/Down Navigate   Enter Run   Esc Close")
			lbl.TextSize = minUITextSp
			lbl.Color = th.Pal.TextMuted
			lbl.MaxLines = 1
			return components.CenteredLabel(gtx, h, layout.E, lbl)
		}),
	)
}

// ensureSelectedVisible adjusts p.list.Position so p.selectedIdx remains inside
// the visible viewport window when navigating past the top or bottom row.
func (p *CommandPalette) ensureSelectedVisible(total, rowH int) {
	if total <= 0 {
		p.list.Position = layout.Position{}
		return
	}
	visRows := 0
	if p.lastListHeight > 0 && rowH > 0 {
		visRows = p.lastListHeight / rowH
	}
	if visRows <= 0 {
		if p.list.Position.Count > 1 {
			visRows = p.list.Position.Count - 1
		} else if p.list.Position.Count == 1 {
			visRows = 1
		} else {
			visRows = 10
		}
	}
	first := p.list.Position.First
	if p.selectedIdx < first {
		p.list.Position.First = p.selectedIdx
		p.list.Position.Offset = 0
		p.list.Position.BeforeEnd = p.selectedIdx < total-1
		return
	}
	if p.selectedIdx >= first+visRows {
		newFirst := p.selectedIdx - visRows + 1
		if newFirst < 0 {
			newFirst = 0
		}
		p.list.Position.First = newFirst
		p.list.Position.Offset = 0
		p.list.Position.BeforeEnd = newFirst+visRows < total
	}
}
