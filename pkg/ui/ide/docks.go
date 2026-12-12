package ide

import (
	"image"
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
	dockHeaderHeightDp  = 26
	dockCollapsedRailDp = 26
	toolRailDefaultDp   = 44
)

// DockSide identifies whether a DockPane is anchored to the left or right edge.
type DockSide uint8

const (
	DockLeft DockSide = iota
	DockRight
)

// DockPane holds retained state for a collapsible, drag-resizable side dock
// (such as a Left Explorer tree or Right Inspector).
type DockPane struct {
	Title      string
	Side       DockSide
	Open       bool
	WidthDp    int
	MinWidthDp int
	MaxWidthDp int

	splitter    components.DragSplitter
	collapseClk widget.Clickable
	expandClk   widget.Clickable
}

// NewDockPane constructs a DockPane with sensible industrial CAD width bounds.
func NewDockPane(title string, side DockSide, widthDp int) *DockPane {
	if widthDp <= 0 {
		widthDp = 240
	}
	return &DockPane{
		Title:      title,
		Side:       side,
		Open:       true,
		WidthDp:    widthDp,
		MinWidthDp: 160,
		MaxWidthDp: 480,
	}
}

// ClampWidth ensures WidthDp stays inside [MinWidthDp, MaxWidthDp].
func (d *DockPane) ClampWidth() {
	if d.MinWidthDp <= 0 {
		d.MinWidthDp = 160
	}
	if d.MaxWidthDp <= d.MinWidthDp {
		d.MaxWidthDp = max(d.MinWidthDp+120, 480)
	}
	if d.WidthDp < d.MinWidthDp {
		d.WidthDp = d.MinWidthDp
	}
	if d.WidthDp > d.MaxWidthDp {
		d.WidthDp = d.MaxWidthDp
	}
}

// Toggle opens or closes the dock pane.
func (d *DockPane) Toggle() {
	d.Open = !d.Open
}

// Layout renders the dock pane (or a compact 26dp expand strip when collapsed)
// along with its adjacent vertical DragSplitter.
func (d *DockPane) Layout(gtx layout.Context, th *theme.Theme, body layout.Widget) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	d.ClampWidth()

	if !d.Open {
		return d.layoutCollapsedStrip(gtx, th)
	}

	paneW := gtx.Dp(unit.Dp(d.WidthDp))
	if maxW := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(80)); maxW > 0 && paneW > maxW {
		paneW = maxW
	}
	if paneW < gtx.Dp(unit.Dp(100)) {
		paneW = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(100)))
	}

	var deltaPx int
	paneWidget := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		h := gtx.Constraints.Max.Y
		pgtx := gtx
		pgtx.Constraints = layout.Exact(image.Pt(paneW, h))

		paint.FillShape(pgtx.Ops, th.Pal.BgPanel, clip.Rect{Max: image.Pt(paneW, h)}.Op())
		return layout.Flex{Axis: layout.Vertical}.Layout(pgtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return d.layoutHeader(gtx, th)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if body == nil {
					return layout.Dimensions{Size: gtx.Constraints.Max}
				}
				return body(gtx)
			}),
		)
	})
	splitWidget := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return d.splitter.LayoutVertical(gtx, th, &deltaPx)
	})

	var dims layout.Dimensions
	if d.Side == DockLeft {
		dims = layout.Flex{Axis: layout.Horizontal}.Layout(gtx, paneWidget, splitWidget)
	} else {
		dims = layout.Flex{Axis: layout.Horizontal}.Layout(gtx, splitWidget, paneWidget)
	}

	if deltaPx != 0 {
		scale := gtx.Metric.PxPerDp
		if scale <= 0 {
			scale = 1
		}
		dDp := int(float32(deltaPx) / scale)
		if d.Side == DockLeft {
			d.WidthDp += dDp
		} else {
			d.WidthDp -= dDp
		}
		d.ClampWidth()
	}
	return dims
}

func (d *DockPane) layoutHeader(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	h := gtx.Dp(unit.Dp(dockHeaderHeightDp))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())

	hideLbl := "<"
	if d.Side == DockRight {
		hideLbl = ">"
	}

	return components.HRow(gtx, h, unit.Dp(8),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, strings.ToUpper(d.Title))
			lbl.TextSize = ideMinTextSp
			lbl.Font.Weight = font.SemiBold
			lbl.Color = th.Pal.TextSecondary
			lbl.MaxLines = 1
			return components.CenteredLabel(gtx, h, layout.W, lbl)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.ToolButton(gtx, th, &d.collapseClk, hideLbl, false, func() {
				d.Open = false
			})
		}),
	)
}

func (d *DockPane) layoutCollapsedStrip(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	w := gtx.Dp(unit.Dp(dockCollapsedRailDp))
	h := gtx.Constraints.Max.Y
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	if d.Side == DockLeft {
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(w-1, 0), Max: image.Pt(w, h)}.Op())
	} else {
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: image.Pt(1, h)}.Op())
	}

	for d.expandClk.Clicked(gtx) {
		d.Open = true
	}

	glyph := ">"
	if d.Side == DockRight {
		glyph = "<"
	}
	return d.expandClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if d.expandClk.Hovered() {
			paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Max: image.Pt(w, h)}.Op())
		}
		cgtx := gtx
		cgtx.Constraints = layout.Exact(image.Pt(w, gtx.Dp(unit.Dp(dockHeaderHeightDp))))
		lbl := material.Body2(th.Mat, glyph)
		lbl.TextSize = ideMinTextSp
		lbl.Font.Weight = font.SemiBold
		lbl.Color = th.Pal.TextSecondary
		components.CenteredLabel(cgtx, cgtx.Constraints.Max.Y, layout.Center, lbl)
		return layout.Dimensions{Size: image.Pt(w, h)}
	})
}

// ToolRailState manages a collapsible left tool rail with hover tooltips.
type ToolRailState struct {
	Open     bool
	WidthDp  unit.Dp
	ActiveID string

	toggleClk widget.Clickable
	itemClks  map[string]*widget.Clickable
}

// NewToolRailState constructs an expanded ToolRailState.
func NewToolRailState() *ToolRailState {
	return &ToolRailState{
		Open:     true,
		WidthDp:  unit.Dp(toolRailDefaultDp),
		itemClks: make(map[string]*widget.Clickable),
	}
}

// ToolDef describes one button in the collapsible left tool rail.
type ToolDef struct {
	ID       string
	Label    string
	Tooltip  string
	Shortcut string
	OnSelect func()
}

func (r *ToolRailState) clickFor(id string) *widget.Clickable {
	if r.itemClks == nil {
		r.itemClks = make(map[string]*widget.Clickable)
	}
	c, ok := r.itemClks[id]
	if !ok {
		c = &widget.Clickable{}
		r.itemClks[id] = c
	}
	return c
}

// Layout renders the collapsible tool rail and returns any active hover tooltip
// label and Y offset so the shell can paint the tooltip cleanly above sibling panes.
func (r *ToolRailState) Layout(gtx layout.Context, th *theme.Theme, tools []ToolDef) (dims layout.Dimensions, tipText string, tipY int) {
	if th == nil {
		return layout.Dimensions{}, "", 0
	}
	if !r.Open {
		w := gtx.Dp(unit.Dp(dockCollapsedRailDp))
		h := gtx.Constraints.Max.Y
		paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
		paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(w-1, 0), Max: image.Pt(w, h)}.Op())
		for r.toggleClk.Clicked(gtx) {
			r.Open = true
		}
		d := r.toggleClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if r.toggleClk.Hovered() {
				paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Max: image.Pt(w, h)}.Op())
			}
			cgtx := gtx
			cgtx.Constraints = layout.Exact(image.Pt(w, gtx.Dp(unit.Dp(dockHeaderHeightDp))))
			lbl := material.Body2(th.Mat, "T>")
			lbl.TextSize = ideMinTextSp
			lbl.Color = th.Pal.TextSecondary
			components.CenteredLabel(cgtx, cgtx.Constraints.Max.Y, layout.Center, lbl)
			return layout.Dimensions{Size: image.Pt(w, h)}
		})
		return d, "", 0
	}

	items := make([]components.ToolRailItem, 0, len(tools)+1)
	itemH := gtx.Dp(unit.Dp(32))
	for i, td := range tools {
		def := td
		clk := r.clickFor(def.ID)
		if clk.Hovered() {
			tipText = def.Tooltip
			if tipText == "" {
				tipText = def.Label
			}
			if def.Shortcut != "" {
				tipText += " (" + def.Shortcut + ")"
			}
			tipY = i * itemH
		}
		items = append(items, components.ToolRailItem{
			ID:       def.ID,
			Label:    def.Label,
			Tooltip:  def.Tooltip,
			Shortcut: def.Shortcut,
			Active:   r.ActiveID == def.ID,
			Click:    clk,
			OnClick: func() {
				r.ActiveID = def.ID
				if def.OnSelect != nil {
					def.OnSelect()
				}
			},
		})
	}
	items = append(items, components.ToolRailItem{
		ID:      "__collapse_rail",
		Label:   "<<",
		Tooltip: "Collapse Tool Rail",
		Click:   &r.toggleClk,
		OnClick: func() {
			r.Open = false
		},
	})

	wDp := r.WidthDp
	if wDp <= 0 {
		wDp = unit.Dp(toolRailDefaultDp)
	}
	return components.ToolRail(gtx, th, wDp, items), tipText, tipY
}

// paintTooltip draws a crisp 1dp machined tooltip plate at (x, y).
func paintTooltip(gtx layout.Context, th *theme.Theme, text string, x, y int) {
	if strings.TrimSpace(text) == "" || th == nil {
		return
	}
	macro := op.Record(gtx.Ops)
	tgtx := gtx
	tgtx.Constraints.Min = image.Point{}
	dims := layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, text)
		lbl.TextSize = ideMinTextSp
		lbl.Color = th.Pal.TextPrimary
		lbl.MaxLines = 1
		return lbl.Layout(gtx)
	})
	call := macro.Stop()

	maxX := max(0, gtx.Constraints.Max.X-dims.Size.X-4)
	maxY := max(0, gtx.Constraints.Max.Y-dims.Size.Y-4)
	px := min(max(0, x), maxX)
	py := min(max(0, y), maxY)

	st := op.Offset(image.Pt(px, py)).Push(gtx.Ops)
	defer st.Pop()
	rect := image.Rectangle{Max: dims.Size}
	rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(1)))
	paint.FillShape(gtx.Ops, th.Pal.BgElevated, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
}
