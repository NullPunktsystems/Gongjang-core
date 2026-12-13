// Package ide provides the shared 4-zone industrial CAD workbench shell,
// collapsible resizable docks, bottom engineering console drawer, hardware VCS
// panel, and cloud/vault server panel.
package ide

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const (
	drawerCollapsedDp  = 24
	drawerDefaultDp    = 180
	drawerMinHeightDp  = 96
	drawerMaxHeightDp  = 420
	drawerCompactBarDp = 540
	ideMinTextSp       = unit.Sp(12)
)

// ProblemItem represents one diagnostic finding (DRC, DFM, physics, or bug-finder)
// shown in the Drawer Problems tab.
type ProblemItem struct {
	ID       string
	Source   string
	Severity string // "CRITICAL", "BLOCKER", "ERROR", "WARN", "INFO"
	Code     string
	Target   string
	Message  string
	Location string
	Fixable  bool
	FixLabel string
}

// TelemetryItem represents one key-value or metric row in the Drawer Telemetry tab.
type TelemetryItem struct {
	Category string
	Label    string
	Value    string
	Hint     string
}

// LogEntry represents one timestamped console log line in the Drawer Log tab.
type LogEntry struct {
	Timestamp string
	Source    string
	Level     string // "ERR", "WARN", "OK", "INFO"
	Message   string
}

// DrawerCustomTab allows host apps to append domain-specific tabs (e.g., Copilot, Git).
type DrawerCustomTab struct {
	Title        string
	CompactTitle string
	Layout       func(gtx layout.Context, th *theme.Theme) layout.Dimensions
}

// DrawerData supplies per-frame immutable data and callbacks to BottomDrawer.
type DrawerData struct {
	Problems        []ProblemItem
	Telemetry       []TelemetryItem
	Logs            []LogEntry
	ExtraTabs       []DrawerCustomTab
	OnSelectProblem func(ProblemItem)
	OnAutoFix       func(ProblemItem)
	OnRescan        func()
	OnClearLogs     func()
}

// BottomDrawer is a retained-state, collapsible, drag-resizable bottom
// engineering console with filterable Problems, Telemetry, Console Log, and
// optional custom tabs. All severity indicators use crisp tabular text with
// zero boxed badges or status dots.
type BottomDrawer struct {
	Open           bool
	ActiveTab      int
	HeightDp       int
	MinHeightDp    int
	MaxHeightDp    int
	SeverityFilter string // "", "ERROR", "WARN", "INFO"

	splitter   components.DragSplitter
	tabList    layout.List
	tabClicks  []widget.Clickable
	toggleClk  widget.Clickable
	filterClks [4]widget.Clickable
	rescanClk  widget.Clickable
	clearClk   widget.Clickable

	problemsList  widget.List
	telemetryList widget.List
	logList       widget.List
	rowClicks     map[string]*widget.Clickable
	fixClicks     map[string]*widget.Clickable
}

// NewBottomDrawer constructs a collapsed BottomDrawer with standard industrial defaults.
func NewBottomDrawer() *BottomDrawer {
	return &BottomDrawer{
		Open:          false,
		HeightDp:      drawerDefaultDp,
		MinHeightDp:   drawerMinHeightDp,
		MaxHeightDp:   drawerMaxHeightDp,
		tabList:       layout.List{Axis: layout.Horizontal},
		problemsList:  widget.List{List: layout.List{Axis: layout.Vertical}},
		telemetryList: widget.List{List: layout.List{Axis: layout.Vertical}},
		logList:       widget.List{List: layout.List{Axis: layout.Vertical}},
		rowClicks:     make(map[string]*widget.Clickable),
		fixClicks:     make(map[string]*widget.Clickable),
	}
}

// Toggle expands or collapses the drawer.
func (d *BottomDrawer) Toggle() {
	d.Open = !d.Open
}

// SelectTab activates tab index idx and expands the drawer (or collapses if
// clicking the already-active tab while open).
func (d *BottomDrawer) SelectTab(idx int) {
	if d.Open && d.ActiveTab == idx {
		d.Open = false
		return
	}
	d.ActiveTab = idx
	d.Open = true
}

// CurrentHeightDp returns the target height in dp (24dp when collapsed).
func (d *BottomDrawer) CurrentHeightDp() int {
	if !d.Open {
		return drawerCollapsedDp
	}
	if d.HeightDp <= 0 {
		return drawerDefaultDp
	}
	return d.HeightDp
}

// FilteredProblems returns problems matching SeverityFilter.
func (d *BottomDrawer) FilteredProblems(problems []ProblemItem) []ProblemItem {
	filter := strings.ToUpper(strings.TrimSpace(d.SeverityFilter))
	if filter == "" || filter == "ALL" {
		return problems
	}
	out := make([]ProblemItem, 0, len(problems))
	for _, p := range problems {
		if normalizeSeverityBucket(p.Severity) == filter {
			out = append(out, p)
		}
	}
	return out
}

func normalizeSeverityBucket(sev string) string {
	switch strings.ToUpper(strings.TrimSpace(sev)) {
	case "CRITICAL", "BLOCKER", "BLOCK", "BUG", "ERROR", "ERR":
		return "ERROR"
	case "WARNING", "WARN", "CAUTION":
		return "WARN"
	default:
		return "INFO"
	}
}

func (d *BottomDrawer) clickFor(m map[string]*widget.Clickable, key string) *widget.Clickable {
	c, ok := m[key]
	if !ok {
		c = &widget.Clickable{}
		m[key] = c
	}
	return c
}

// Layout draws the collapsible, resizable bottom engineering console drawer.
func (d *BottomDrawer) Layout(gtx layout.Context, th *theme.Theme, data DrawerData) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	if d.HeightDp <= 0 {
		d.HeightDp = drawerDefaultDp
	}
	if d.MinHeightDp <= 0 {
		d.MinHeightDp = drawerMinHeightDp
	}
	if d.MaxHeightDp <= 0 {
		d.MaxHeightDp = drawerMaxHeightDp
	}
	if d.rowClicks == nil {
		d.rowClicks = make(map[string]*widget.Clickable)
	}
	if d.fixClicks == nil {
		d.fixClicks = make(map[string]*widget.Clickable)
	}

	compact := gtx.Constraints.Max.X < gtx.Dp(unit.Dp(drawerCompactBarDp))
	tabs := drawerTabLabels(data, compact)
	if d.ActiveTab < 0 || d.ActiveTab >= len(tabs) {
		d.ActiveTab = 0
	}
	if cap(d.tabClicks) < len(tabs) {
		d.tabClicks = make([]widget.Clickable, len(tabs))
	} else {
		d.tabClicks = d.tabClicks[:len(tabs)]
	}

	if !d.Open {
		return d.layoutHeader(
			gtx, th, tabs, -1, false, compact,
			func(idx int) {
				d.ActiveTab = idx
				d.Open = true
			},
			func() {
				d.Open = true
			},
		)
	}

	var deltaPx int
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.splitter.LayoutHorizontal(gtx, th, &deltaPx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.layoutHeader(
				gtx, th, tabs, d.ActiveTab, true, compact,
				func(idx int) { d.SelectTab(idx) },
				func() { d.Open = false },
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			bodyH := gtx.Dp(unit.Dp(d.HeightDp))
			if gtx.Constraints.Max.Y > 0 && bodyH > gtx.Constraints.Max.Y {
				bodyH = gtx.Constraints.Max.Y
			}
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(w, bodyH)}.Op())

			bgtx := gtx
			bgtx.Constraints = layout.Exact(image.Pt(w, bodyH))
			switch d.ActiveTab {
			case 0:
				d.layoutProblemsPane(bgtx, th, data)
			case 1:
				d.layoutTelemetryPane(bgtx, th, data)
			case 2:
				d.layoutLogPane(bgtx, th, data)
			default:
				extraIdx := d.ActiveTab - 3
				if extraIdx >= 0 && extraIdx < len(data.ExtraTabs) && data.ExtraTabs[extraIdx].Layout != nil {
					data.ExtraTabs[extraIdx].Layout(bgtx, th)
				}
			}
			return layout.Dimensions{Size: image.Pt(w, bodyH)}
		}),
	)

	if deltaPx != 0 {
		scale := gtx.Metric.PxPerDp
		if scale <= 0 {
			scale = 1
		}
		d.HeightDp -= int(float32(deltaPx) / scale)
		if d.HeightDp < d.MinHeightDp {
			d.HeightDp = d.MinHeightDp
		}
		if d.HeightDp > d.MaxHeightDp {
			d.HeightDp = d.MaxHeightDp
		}
	}
	return dims
}

func drawerTabLabels(data DrawerData, compact bool) []string {
	tabs := make([]string, 0, 3+len(data.ExtraTabs))
	if compact {
		tabs = append(tabs,
			fmt.Sprintf("Prob (%d)", len(data.Problems)),
			fmt.Sprintf("Telem (%d)", len(data.Telemetry)),
			fmt.Sprintf("Logs (%d)", len(data.Logs)),
		)
	} else {
		tabs = append(tabs,
			fmt.Sprintf("Problems (%d)", len(data.Problems)),
			fmt.Sprintf("Telemetry (%d)", len(data.Telemetry)),
			fmt.Sprintf("Console Log (%d)", len(data.Logs)),
		)
	}
	for i := 0; i < len(data.ExtraTabs); i++ {
		et := data.ExtraTabs[i]
		title := et.Title
		if compact && strings.TrimSpace(et.CompactTitle) != "" {
			title = et.CompactTitle
		}
		tabs = append(tabs, title)
	}
	return tabs
}

func (d *BottomDrawer) layoutHeader(
	gtx layout.Context,
	th *theme.Theme,
	tabs []string,
	activeIdx int,
	open bool,
	compact bool,
	onTab func(int),
	onToggle func(),
) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(drawerCollapsedDp))
	w := gtx.Constraints.Max.X
	if w < 0 {
		w = 0
	}

	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(w, 1)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, max(0, barH-1)),
		Max: image.Pt(w, barH),
	}.Op())

	padH := unit.Dp(10)
	if compact {
		padH = unit.Dp(7)
	}

	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(w, barH))
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(hgtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			cl := clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, barH)}.Push(gtx.Ops)
			defer cl.Pop()
			d.tabList.Axis = layout.Horizontal
			d.tabList.Layout(gtx, len(tabs), func(gtx layout.Context, idx int) layout.Dimensions {
				for d.tabClicks[idx].Clicked(gtx) {
					if onTab != nil {
						onTab(idx)
					}
				}
				return d.tabClicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					isActive := idx == activeIdx
					hovered := d.tabClicks[idx].Hovered()
					innerMacro := op.Record(gtx.Ops)
					innerDims := layout.Inset{Left: padH, Right: padH}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, tabs[idx])
						lbl.TextSize = ideMinTextSp
						lbl.MaxLines = 1
						if isActive {
							lbl.Font.Weight = font.SemiBold
							lbl.Color = th.Pal.TextPrimary
						} else {
							lbl.Color = th.Pal.TextSecondary
						}
						return components.CenteredLabel(gtx, barH, layout.Center, lbl)
					})
					innerCall := innerMacro.Stop()

					tabW := innerDims.Size.X
					fillW := max(0, tabW-1)
					fillRect := clip.Rect{Min: image.Pt(0, 1), Max: image.Pt(fillW, max(1, barH-1))}
					if isActive {
						paint.FillShape(gtx.Ops, th.Pal.BgSelection, fillRect.Op())
						paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{
							Min: image.Pt(0, max(1, barH-2)),
							Max: image.Pt(fillW, max(1, barH-1)),
						}.Op())
					} else if hovered {
						paint.FillShape(gtx.Ops, th.Pal.BgHover, fillRect.Op())
					}
					if tabW > 0 {
						paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
							Min: image.Pt(tabW-1, 1),
							Max: image.Pt(tabW, max(1, barH-1)),
						}.Op())
					}
					innerCall.Add(gtx.Ops)
					return layout.Dimensions{Size: image.Pt(tabW, barH)}
				})
			})
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, barH)}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			for d.toggleClk.Clicked(gtx) {
				if onToggle != nil {
					onToggle()
				}
			}
			toggleLabel := "Expand"
			if open {
				toggleLabel = "Collapse"
			}
			return d.toggleClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				innerMacro := op.Record(gtx.Ops)
				innerDims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, toggleLabel)
					lbl.TextSize = ideMinTextSp
					lbl.MaxLines = 1
					if d.toggleClk.Hovered() {
						lbl.Color = th.Pal.TextPrimary
					} else {
						lbl.Color = th.Pal.TextSecondary
					}
					return components.CenteredLabel(gtx, barH, layout.Center, lbl)
				})
				innerCall := innerMacro.Stop()
				bw := innerDims.Size.X
				if d.toggleClk.Hovered() {
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Min: image.Pt(1, 1), Max: image.Pt(max(1, bw), max(1, barH-1))}.Op())
				}
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, 1), Max: image.Pt(1, max(1, barH-1))}.Op())
				innerCall.Add(gtx.Ops)
				return layout.Dimensions{Size: image.Pt(bw, barH)}
			})
		}),
	)
}

func (d *BottomDrawer) layoutProblemsPane(gtx layout.Context, th *theme.Theme, data DrawerData) layout.Dimensions {
	filtered := d.FilteredProblems(data.Problems)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.layoutProblemFilterBar(gtx, th, len(filtered), len(data.Problems), data.OnRescan)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(filtered) == 0 {
				return layout.Inset{Top: unit.Dp(10), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, "0 active findings matching current filter.")
					lbl.TextSize = ideMinTextSp
					lbl.Color = th.Pal.TextMuted
					return lbl.Layout(gtx)
				})
			}
			d.problemsList.Axis = layout.Vertical
			return material.List(th.Mat, &d.problemsList).Layout(gtx, len(filtered), func(gtx layout.Context, i int) layout.Dimensions {
				return d.layoutProblemRow(gtx, th, filtered[i], data.OnSelectProblem, data.OnAutoFix)
			})
		}),
	)
}

func (d *BottomDrawer) layoutProblemFilterBar(
	gtx layout.Context,
	th *theme.Theme,
	shown, total int,
	onRescan func(),
) layout.Dimensions {
	barH := gtx.Dp(unit.Dp(26))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgElevated, clip.Rect{Max: image.Pt(w, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(w, barH)}.Op())

	filters := [4]struct {
		label string
		val   string
	}{
		{"All", ""},
		{"Errors", "ERROR"},
		{"Warnings", "WARN"},
		{"Info", "INFO"},
	}

	children := make([]layout.FlexChild, 0, 7)
	for i := 0; i < len(filters); i++ {
		idx := i
		val := filters[i].val
		lbl := filters[i].label
		active := strings.EqualFold(d.SeverityFilter, val)
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &d.filterClks[idx], lbl, active, func() {
					d.SeverityFilter = val
				})
			})
		}))
	}
	children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, fmt.Sprintf("Showing %d of %d", shown, total))
		lbl.TextSize = ideMinTextSp
		lbl.Color = th.Pal.TextMuted
		lbl.MaxLines = 1
		return components.CenteredLabel(gtx, barH, layout.E, lbl)
	}))
	if onRescan != nil {
		children = append(children,
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &d.rescanClk, "Rescan", false, onRescan)
			}),
		)
	}
	return components.HRow(gtx, barH, unit.Dp(8), children...)
}

func (d *BottomDrawer) layoutProblemRow(
	gtx layout.Context,
	th *theme.Theme,
	pr ProblemItem,
	onSelect func(ProblemItem),
	onAutoFix func(ProblemItem),
) layout.Dimensions {
	key := pr.ID
	if key == "" {
		key = pr.Source + ":" + pr.Code + ":" + pr.Target
	}
	rowClk := d.clickFor(d.rowClicks, key)
	if rowClk.Clicked(gtx) && onSelect != nil {
		onSelect(pr)
	}

	rowH := gtx.Dp(unit.Dp(26))
	w := gtx.Constraints.Max.X
	if rowClk.Hovered() {
		paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Max: image.Pt(w, rowH)}.Op())
	}
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

	sevCol := severityTextColor(th, pr.Severity)
	sevText := strings.ToUpper(strings.TrimSpace(pr.Severity))
	if sevText == "" {
		sevText = "INFO"
	}

	children := []layout.FlexChild{
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return rowClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.HRow(gtx, rowH, unit.Dp(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						sw := gtx.Dp(unit.Dp(66))
						sgtx := gtx
						sgtx.Constraints.Min.X = sw
						sgtx.Constraints.Max.X = sw
						l := material.Body2(th.Mat, sevText)
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Font.Weight = font.Bold
						l.Color = sevCol
						l.MaxLines = 1
						return components.CenteredLabel(sgtx, rowH, layout.W, l)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if pr.Source == "" {
							return layout.Dimensions{}
						}
						sw := gtx.Dp(unit.Dp(64))
						sgtx := gtx
						sgtx.Constraints.Min.X = sw
						sgtx.Constraints.Max.X = sw
						l := material.Body2(th.Mat, strings.ToUpper(pr.Source))
						l.TextSize = ideMinTextSp
						l.Color = th.Pal.TextMuted
						l.MaxLines = 1
						return components.CenteredLabel(sgtx, rowH, layout.W, l)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if pr.Target == "" {
							return layout.Dimensions{}
						}
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							l := material.Body2(th.Mat, pr.Target)
							l.TextSize = ideMinTextSp
							l.Font.Typeface = font.Typeface("monospace")
							l.Font.Weight = font.SemiBold
							l.Color = th.Pal.TextSecondary
							l.MaxLines = 1
							return components.CenteredLabel(gtx, rowH, layout.W, l)
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, pr.Message)
						l.TextSize = ideMinTextSp
						l.Color = th.Pal.TextPrimary
						l.MaxLines = 1
						return components.CenteredLabel(gtx, rowH, layout.W, l)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if pr.Location == "" {
							return layout.Dimensions{}
						}
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							l := material.Body2(th.Mat, pr.Location)
							l.TextSize = ideMinTextSp
							l.Font.Typeface = font.Typeface("monospace")
							l.Color = th.Pal.TextMuted
							l.MaxLines = 1
							return components.CenteredLabel(gtx, rowH, layout.E, l)
						})
					}),
				)
			})
		}),
	}

	if pr.Fixable && onAutoFix != nil {
		fixClk := d.clickFor(d.fixClicks, key)
		fixLbl := pr.FixLabel
		if fixLbl == "" {
			fixLbl = "Auto-Fix"
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, fixClk, fixLbl, false, func() {
					onAutoFix(pr)
				})
			})
		}))
	}

	return components.HRow(gtx, rowH, 0, children...)
}

func (d *BottomDrawer) layoutTelemetryPane(gtx layout.Context, th *theme.Theme, data DrawerData) layout.Dimensions {
	if len(data.Telemetry) == 0 {
		return layout.Inset{Top: unit.Dp(10), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, "No live telemetry signals reported.")
			lbl.TextSize = ideMinTextSp
			lbl.Color = th.Pal.TextMuted
			return lbl.Layout(gtx)
		})
	}
	d.telemetryList.Axis = layout.Vertical
	return material.List(th.Mat, &d.telemetryList).Layout(gtx, len(data.Telemetry), func(gtx layout.Context, idx int) layout.Dimensions {
		row := data.Telemetry[idx]
		rowH := gtx.Dp(unit.Dp(25))
		w := gtx.Constraints.Max.X
		if idx%2 == 1 {
			paint.FillShape(gtx.Ops, th.Pal.BgRowAlt, clip.Rect{Max: image.Pt(w, rowH)}.Op())
		}
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

		return components.HRow(gtx, rowH, unit.Dp(10),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				cw := gtx.Dp(unit.Dp(96))
				cgtx := gtx
				cgtx.Constraints.Min.X = cw
				cgtx.Constraints.Max.X = cw
				l := material.Body2(th.Mat, strings.ToUpper(row.Category))
				l.TextSize = ideMinTextSp
				l.Color = th.Pal.TextMuted
				l.MaxLines = 1
				return components.CenteredLabel(cgtx, rowH, layout.W, l)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lw := gtx.Dp(unit.Dp(180))
				lgtx := gtx
				lgtx.Constraints.Min.X = lw
				lgtx.Constraints.Max.X = lw
				l := material.Body2(th.Mat, row.Label)
				l.TextSize = ideMinTextSp
				l.Font.Weight = font.SemiBold
				l.Color = th.Pal.TextSecondary
				l.MaxLines = 1
				return components.CenteredLabel(lgtx, rowH, layout.W, l)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th.Mat, row.Value)
				l.TextSize = ideMinTextSp
				l.Font.Typeface = font.Typeface("monospace")
				l.Color = th.Pal.TextPrimary
				l.MaxLines = 1
				return components.CenteredLabel(gtx, rowH, layout.W, l)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if row.Hint == "" {
					return layout.Dimensions{}
				}
				l := material.Body2(th.Mat, row.Hint)
				l.TextSize = ideMinTextSp
				l.Color = th.Pal.TextMuted
				l.MaxLines = 1
				return components.CenteredLabel(gtx, rowH, layout.E, l)
			}),
		)
	})
}

func (d *BottomDrawer) layoutLogPane(gtx layout.Context, th *theme.Theme, data DrawerData) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if data.OnClearLogs == nil {
				return layout.Dimensions{}
			}
			barH := gtx.Dp(unit.Dp(26))
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, th.Pal.BgElevated, clip.Rect{Max: image.Pt(w, barH)}.Op())
			paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(w, barH)}.Op())
			return components.HRow(gtx, barH, unit.Dp(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, fmt.Sprintf("%d log entries (newest first)", len(data.Logs)))
					l.TextSize = ideMinTextSp
					l.Color = th.Pal.TextMuted
					l.MaxLines = 1
					return components.CenteredLabel(gtx, barH, layout.W, l)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &d.clearClk, "Clear", false, data.OnClearLogs)
				}),
			)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(data.Logs) == 0 {
				return layout.Inset{Top: unit.Dp(10), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th.Mat, "Console log is empty.")
					l.TextSize = ideMinTextSp
					l.Color = th.Pal.TextMuted
					return l.Layout(gtx)
				})
			}
			d.logList.Axis = layout.Vertical
			return material.List(th.Mat, &d.logList).Layout(gtx, len(data.Logs), func(gtx layout.Context, idx int) layout.Dimensions {
				entry := data.Logs[len(data.Logs)-1-idx]
				rowH := gtx.Dp(unit.Dp(24))
				w := gtx.Constraints.Max.X
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, rowH-1), Max: image.Pt(w, rowH)}.Op())

				lvlCol := severityTextColor(th, entry.Level)
				if strings.EqualFold(entry.Level, "OK") {
					lvlCol = th.Pal.AccentPrimary
				}

				return components.HRow(gtx, rowH, unit.Dp(10),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						tw := gtx.Dp(unit.Dp(72))
						tgtx := gtx
						tgtx.Constraints.Min.X = tw
						tgtx.Constraints.Max.X = tw
						l := material.Body2(th.Mat, entry.Timestamp)
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Color = th.Pal.TextMuted
						l.MaxLines = 1
						return components.CenteredLabel(tgtx, rowH, layout.W, l)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						sw := gtx.Dp(unit.Dp(84))
						sgtx := gtx
						sgtx.Constraints.Min.X = sw
						sgtx.Constraints.Max.X = sw
						l := material.Body2(th.Mat, strings.ToUpper(entry.Source))
						l.TextSize = ideMinTextSp
						l.Font.Typeface = font.Typeface("monospace")
						l.Font.Weight = font.SemiBold
						l.Color = lvlCol
						l.MaxLines = 1
						return components.CenteredLabel(sgtx, rowH, layout.W, l)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, entry.Message)
						l.TextSize = ideMinTextSp
						l.Color = th.Pal.TextPrimary
						l.MaxLines = 1
						return components.CenteredLabel(gtx, rowH, layout.W, l)
					}),
				)
			})
		}),
	)
}

func severityTextColor(th *theme.Theme, sev string) color.NRGBA {
	switch normalizeSeverityBucket(sev) {
	case "ERROR":
		return th.Pal.StatusCritical
	case "WARN":
		return th.Pal.StatusCaution
	default:
		return th.Pal.TextSecondary
	}
}
