package components

import (
	"image"
	"image/color"
	"strings"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

type shortcutRow struct {
	isHeader bool
	category string
	title    string
	shortcut string
}

// ShortcutsModal renders a centered, manifest-driven keyboard shortcuts reference
// overlay grouped by command Category with live search filtering and Esc/backdrop
// dismissal in strict Industrial CAD styling.
type ShortcutsModal struct {
	open        bool
	backdropClk widget.Clickable
	cardClk     widget.Clickable
	closeClk    widget.Clickable
	searchEd    widget.Editor
	list        widget.List
}

// Open displays the keyboard shortcuts modal and resets scroll state.
func (m *ShortcutsModal) Open() {
	m.open = true
	m.searchEd.SingleLine = true
	m.list.Axis = layout.Vertical
}

// Close hides the keyboard shortcuts modal.
func (m *ShortcutsModal) Close() {
	m.open = false
}

// Toggle switches the modal between open and closed states.
func (m *ShortcutsModal) Toggle() {
	if m.open {
		m.Close()
	} else {
		m.Open()
	}
}

// IsOpen reports whether the modal is currently visible.
func (m *ShortcutsModal) IsOpen() bool {
	return m.open
}

// Layout draws the centered 680x480 keyboard shortcuts modal when open.
func (m *ShortcutsModal) Layout(
	gtx layout.Context,
	th *theme.Theme,
	title string,
	commands []schema.CommandDef,
) layout.Dimensions {
	if !m.open || th == nil {
		return layout.Dimensions{}
	}

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			m.Close()
			return layout.Dimensions{}
		}
	}
	if m.backdropClk.Clicked(gtx) || m.closeClk.Clicked(gtx) {
		m.Close()
		return layout.Dimensions{}
	}
	// Drain card clicks so clicking inside the dialog does not bubble to backdrop.
	for m.cardClk.Clicked(gtx) {
	}

	m.searchEd.SingleLine = true
	m.list.Axis = layout.Vertical
	if strings.TrimSpace(title) == "" {
		title = "Keyboard Shortcuts"
	}
	rows := buildShortcutRows(commands, m.searchEd.Text())

	scrim := color.NRGBA{R: 0x0A, G: 0x0B, B: 0x0D, A: 0x96}
	if !th.Dark {
		scrim = color.NRGBA{R: 0x11, G: 0x13, B: 0x15, A: 0x5A}
	}

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return m.backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := gtx.Dp(unit.Dp(680))
				maxH := gtx.Dp(unit.Dp(480))
				margin := gtx.Dp(unit.Dp(32))
				if availW := gtx.Constraints.Max.X - margin; availW > 0 && availW < maxW {
					maxW = availW
				}
				if availH := gtx.Constraints.Max.Y - margin; availH > 0 && availH < maxH {
					maxH = availH
				}
				cgtx := gtx
				cgtx.Constraints = layout.Exact(image.Pt(maxW, maxH))
				return m.cardClk.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
					return m.layoutCard(gtx, th, title, rows)
				})
			})
		}),
	)
}

func (m *ShortcutsModal) layoutCard(
	gtx layout.Context,
	th *theme.Theme,
	title string,
	rows []shortcutRow,
) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	return GlassSurface(gtx, th, GlassOpts{
		Radius:   th.RadiusCADPanel,
		Elevated: true,
		UseStyle: true,
		Style:    GlassStyleFrosted,
		NoBorder: true,
	}, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.layoutHeader(gtx, th, title)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.layoutSearch(gtx, th)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if len(rows) == 0 {
					return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, "No matching keyboard shortcuts.")
						lbl.TextSize = unit.Sp(12)
						lbl.Color = th.Pal.TextMuted
						return lbl.Layout(gtx)
					})
				}
				return material.List(th.Mat, &m.list).Layout(gtx, len(rows), func(gtx layout.Context, idx int) layout.Dimensions {
					return m.layoutRow(gtx, th, rows[idx], idx)
				})
			}),
		)
	})
}

func (m *ShortcutsModal) layoutHeader(gtx layout.Context, th *theme.Theme, title string) layout.Dimensions {
	h := gtx.Dp(unit.Dp(34))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, max(0, h-1)), Max: image.Pt(w, h)}.Op())

	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(8)}.Layout(hgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body1(th.Mat, title)
				lbl.TextSize = unit.Sp(13)
				lbl.Font.Weight = font.Bold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return CenteredLabel(gtx, h, layout.W, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.closeClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					hovered, _ := trackHover(gtx, &m.closeClk)
					innerMacro := op.Record(gtx.Ops)
					innerDims := layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, "Esc  Close")
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						if hovered {
							lbl.Color = th.Pal.TextPrimary
						} else {
							lbl.Color = th.Pal.TextSecondary
						}
						return CenteredLabel(gtx, h, layout.Center, lbl)
					})
					innerCall := innerMacro.Stop()
					rect := image.Rect(0, gtx.Dp(unit.Dp(4)), innerDims.Size.X, max(gtx.Dp(unit.Dp(4)), innerDims.Size.Y-gtx.Dp(unit.Dp(4))))
					if hovered {
						btnR := themeRadiusPx(gtx, th.RadiusPill, unit.Dp(999), rect.Dx(), rect.Dy())
						btnRR := clip.UniformRRect(rect, btnR)
						paint.FillShape(gtx.Ops, th.Pal.BgHover, btnRR.Op(gtx.Ops))
						drawGlassRim(gtx.Ops, th, rect, btnR, true)
					}
					addPointerCursor(gtx, image.Rect(0, 0, innerDims.Size.X, innerDims.Size.Y))
					innerCall.Add(gtx.Ops)
					return innerDims
				})
			}),
		)
	})
}

func (m *ShortcutsModal) layoutSearch(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	ed := material.Editor(th.Mat, &m.searchEd, "Filter shortcuts by command, category, or key...")
	ed.Color = th.Pal.TextPrimary
	ed.HintColor = th.Pal.TextMuted
	ed.TextSize = unit.Sp(12)

	return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Min
				rect := image.Rectangle{Max: sz}
				inR := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), sz.X, sz.Y)
				r := clip.UniformRRect(rect, inR)
				bg := th.Pal.BgControl
				if bg.A == 0 {
					bg = th.Pal.BgCanvas
				}
				paint.FillShape(gtx.Ops, bg, r.Op(gtx.Ops))
				drawGlassRim(gtx.Ops, th, rect, inR, false)
				return layout.Dimensions{Size: sz}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, ed.Layout)
			},
		)
	})
}

func (m *ShortcutsModal) layoutRow(gtx layout.Context, th *theme.Theme, row shortcutRow, idx int) layout.Dimensions {
	w := gtx.Constraints.Max.X
	if row.isHeader {
		h := gtx.Dp(unit.Dp(24))
		paint.FillShape(gtx.Ops, th.Pal.BgCategory, clip.Rect{Max: image.Pt(w, h)}.Op())
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, max(0, h-1)), Max: image.Pt(w, h)}.Op())
		rgtx := gtx
		rgtx.Constraints = layout.Exact(image.Pt(w, h))
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, strings.ToUpper(row.category))
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.MaxLines = 1
			lbl.Color = th.Pal.TextSecondary
			return CenteredLabel(gtx, h, layout.W, lbl)
		})
	}

	h := gtx.Dp(unit.Dp(28))
	if idx%2 == 1 {
		paint.FillShape(gtx.Ops, th.Pal.BgRowAlt, clip.Rect{Max: image.Pt(w, h)}.Op())
	}
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, max(0, h-1)), Max: image.Pt(w, h)}.Op())

	rgtx := gtx
	rgtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, row.title)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return CenteredLabel(gtx, h, layout.W, lbl)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				capH := gtx.Dp(unit.Dp(20))
				macro := op.Record(gtx.Ops)
				dims := layout.Inset{Left: unit.Dp(7), Right: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, row.shortcut)
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Typeface = font.Typeface("monospace")
					lbl.Font.Weight = font.SemiBold
					lbl.MaxLines = 1
					lbl.Color = th.Pal.TextPrimary
					return CenteredLabel(gtx, capH, layout.Center, lbl)
				})
				call := macro.Stop()
				keyRect := image.Rect(0, 0, dims.Size.X, capH)
				keyR := themeRadiusPx(gtx, th.RadiusInput, unit.Dp(8), dims.Size.X, capH)
				rr := clip.UniformRRect(keyRect, keyR)
				keyBg := th.Pal.BgControl
				if keyBg.A == 0 {
					keyBg = th.Pal.BgElevated
				}
				paint.FillShape(gtx.Ops, keyBg, rr.Op(gtx.Ops))
				drawGlassRim(gtx.Ops, th, keyRect, keyR, false)
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: image.Pt(dims.Size.X, capH)}
			}),
		)
	})
}

func buildShortcutRows(commands []schema.CommandDef, rawQuery string) []shortcutRow {
	query := strings.ToLower(strings.TrimSpace(rawQuery))
	var catOrder []string
	grouped := make(map[string][]schema.CommandDef)

	for i := 0; i < len(commands); i++ {
		c := commands[i]
		sc := strings.TrimSpace(c.Shortcut)
		if sc == "" {
			continue
		}
		if query != "" && !matchesShortcutQuery(c, query) {
			continue
		}
		cat := strings.TrimSpace(c.Category)
		if cat == "" {
			cat = "General"
		}
		if _, exists := grouped[cat]; !exists {
			catOrder = append(catOrder, cat)
		}
		grouped[cat] = append(grouped[cat], c)
	}

	rows := make([]shortcutRow, 0, len(catOrder)*2)
	for i := 0; i < len(catOrder); i++ {
		cat := catOrder[i]
		rows = append(rows, shortcutRow{isHeader: true, category: cat})
		items := grouped[cat]
		for j := 0; j < len(items); j++ {
			rows = append(rows, shortcutRow{
				category: cat,
				title:    items[j].Title,
				shortcut: strings.TrimSpace(items[j].Shortcut),
			})
		}
	}
	return rows
}

func matchesShortcutQuery(c schema.CommandDef, query string) bool {
	if strings.Contains(strings.ToLower(c.Title), query) ||
		strings.Contains(strings.ToLower(c.Category), query) ||
		strings.Contains(strings.ToLower(c.Shortcut), query) ||
		strings.Contains(strings.ToLower(c.Subtitle), query) {
		return true
	}
	for i := 0; i < len(c.Keywords); i++ {
		if strings.Contains(strings.ToLower(c.Keywords[i]), query) {
			return true
		}
	}
	return false
}
