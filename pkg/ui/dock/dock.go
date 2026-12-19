// Package dock implements Nullpunkt's custom immediate-mode binary-tree
// split-pane and tabbed workspace docking manager for Gio.
package dock

import (
	"encoding/json"
	"image"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Axis defines split orientation.
type Axis uint8

const (
	AxisHorizontal Axis = iota // Left | Right
	AxisVertical               // Top / Bottom
)

// PanelID uniquely identifies a registered IDE panel.
type PanelID string

// Panel is implemented by every dockable workbench panel.
type Panel interface {
	ID() PanelID
	Title() string
	Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions
}

// Node is either a binary split branch or a leaf tab group.
type Node struct {
	ID            string    `json:"id"`
	IsSplit       bool      `json:"is_split"`
	Axis          Axis      `json:"axis,omitempty"`
	Ratio         float32   `json:"ratio,omitempty"`
	FixedFirstDp  float32   `json:"fixed_first_dp,omitempty"`
	FixedSecondDp float32   `json:"fixed_second_dp,omitempty"`
	HideTabBar    bool      `json:"hide_tab_bar,omitempty"`
	First         *Node     `json:"first,omitempty"`
	Second        *Node     `json:"second,omitempty"`
	Tabs          []PanelID `json:"tabs,omitempty"`
	Active        int       `json:"active_tab,omitempty"`

	tabClicks        []widget.Clickable          `json:"-"`
	tabList          widget.List                 `json:"-"`
	tabListInit      bool                        `json:"-"`
	tabOverflow      components.TabOverflowState `json:"-"`
	tabOverflowShown bool                        `json:"-"`
	lastActiveTab    int                         `json:"-"`
	lastActiveSet    bool                        `json:"-"`
	splitter         components.DragSplitter     `json:"-"`
	defaultRatio     float32                     `json:"-"`
	defaultFirstDp   float32                     `json:"-"`
	defaultSecondDp  float32                     `json:"-"`
	defaultsCaptured bool                        `json:"-"`
}

// WorkspaceLayout is a serializable docking tree for one engineering mode.
type WorkspaceLayout struct {
	Mode string `json:"mode"`
	Root *Node  `json:"root"`
}

// MarshalJSON encodes the docking layout to JSON for persistence.
func (w *WorkspaceLayout) Serialize() ([]byte, error) {
	return json.MarshalIndent(w, "", "  ")
}

// Deserialize restores a saved docking layout from JSON.
func Deserialize(data []byte) (*WorkspaceLayout, error) {
	var wl WorkspaceLayout
	if err := json.Unmarshal(data, &wl); err != nil {
		return nil, err
	}
	return &wl, nil
}

// DefaultLayout returns the canonical engineering layout for each of the 6 modes.
func DefaultLayout(mode string) *WorkspaceLayout {
	switch mode {
	case "aero":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.27,
				First: &Node{ID: "left", Tabs: []PanelID{"aero_deck"}},
				Second: &Node{
					ID: "center_right", IsSplit: true, Axis: AxisVertical, Ratio: 0.58,
					First:  &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
					Second: &Node{ID: "bottom", Tabs: []PanelID{"aero_polars"}},
				},
			},
		}
	case "prop":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.50,
				First:  &Node{ID: "prop", Tabs: []PanelID{"prop_schematic"}},
				Second: &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
			},
		}
	case "struct_only":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.56,
				First:  &Node{ID: "struct", Tabs: []PanelID{"struct_vn"}},
				Second: &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
			},
		}
	case "struct_prop":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.45,
				First:  &Node{ID: "prop", Tabs: []PanelID{"prop_schematic"}},
				Second: &Node{ID: "struct", Tabs: []PanelID{"struct_vn"}},
			},
		}
	case "flight_fbw":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisVertical, Ratio: 0.58,
				First: &Node{
					ID: "top", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.48,
					First:  &Node{ID: "pfd", Tabs: []PanelID{"flight_pfd", "fcs_graph"}},
					Second: &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
				},
				Second: &Node{ID: "bottom", Tabs: []PanelID{"flight_telemetry", "flight_splane"}},
			},
		}
	case "blueprint":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.70,
				First:  &Node{ID: "sheet", Tabs: []PanelID{"blueprint_sheet"}},
				Second: &Node{ID: "dfm", Tabs: []PanelID{"blueprint_dfm", "viewport"}},
			},
		}
	case "export_dfm":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.52,
				First:  &Node{ID: "dfm", Tabs: []PanelID{"blueprint_dfm"}},
				Second: &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
			},
		}
	case "export_plm":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.60,
				First:  &Node{ID: "plm", Tabs: []PanelID{"plm_requirements"}},
				Second: &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
			},
		}
	case "ai_mcp":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.58,
				First:  &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
				Second: &Node{ID: "mcp", Tabs: []PanelID{"mcp_review"}},
			},
		}
	case "stealth_radar":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.56,
				First: &Node{
					ID: "left_vp_rcs", IsSplit: true, Axis: AxisVertical, Ratio: 0.56,
					First:  &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
					Second: &Node{ID: "rcs_polar", Tabs: []PanelID{"radar_rcs_polar"}},
				},
				Second: &Node{ID: "bvr_audit", Tabs: []PanelID{"radar_bvr_audit"}},
			},
		}
	case "evo":
		return &WorkspaceLayout{
			Mode: mode,
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, Ratio: 0.54,
				First:  &Node{ID: "evo", Tabs: []PanelID{"evo_studio"}},
				Second: &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
			},
		}
	case "cad_compact":
		return &WorkspaceLayout{
			Mode: "cad_compact",
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, FixedSecondDp: 300,
				First:  &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
				Second: &Node{ID: "insp", Tabs: []PanelID{"property_inspector"}},
			},
		}
	case "cad_viewport_only":
		return &WorkspaceLayout{
			Mode: "cad_viewport_only",
			Root: &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
		}
	default: // "cad" -> Hero 3D Viewport with generous fixed-dp sidebars (236dp | Hero | 296dp)
		return &WorkspaceLayout{
			Mode: "cad",
			Root: &Node{
				ID: "root", IsSplit: true, Axis: AxisHorizontal, FixedFirstDp: 236,
				First: &Node{ID: "left", Tabs: []PanelID{"component_tree"}},
				Second: &Node{
					ID: "mid_right", IsSplit: true, Axis: AxisHorizontal, FixedSecondDp: 296,
					First:  &Node{ID: "vp", Tabs: []PanelID{"viewport"}},
					Second: &Node{ID: "insp", Tabs: []PanelID{"property_inspector"}},
				},
			},
		}
	}
}

// Layout renders the docking tree recursively with 1px physical hairlines.
func (n *Node) Layout(gtx layout.Context, th *theme.Theme, registry map[PanelID]Panel) layout.Dimensions {
	if n == nil {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	if n.IsSplit && n.First != nil && n.Second != nil {
		if gtx.Constraints.Max.X <= 0 || gtx.Constraints.Max.Y <= 0 {
			return layout.Dimensions{Size: image.Pt(max(0, gtx.Constraints.Max.X), max(0, gtx.Constraints.Max.Y))}
		}
		if !n.defaultsCaptured {
			n.defaultRatio = n.Ratio
			n.defaultFirstDp = n.FixedFirstDp
			n.defaultSecondDp = n.FixedSecondDp
			n.defaultsCaptured = true
		}
		flexAxis := layout.Horizontal
		avail := gtx.Constraints.Max.X
		if n.Axis == AxisVertical {
			flexAxis = layout.Vertical
			avail = gtx.Constraints.Max.Y
		}
		var deltaPx int
		divider := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if avail <= 6 {
				sz := image.Pt(min(1, gtx.Constraints.Max.X), gtx.Constraints.Max.Y)
				if n.Axis == AxisVertical {
					sz = image.Pt(gtx.Constraints.Max.X, min(1, gtx.Constraints.Max.Y))
				}
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			}
			if n.Axis == AxisVertical {
				return n.splitter.LayoutHorizontal(gtx, th, &deltaPx)
			}
			return n.splitter.LayoutVertical(gtx, th, &deltaPx)
		})
		var dims layout.Dimensions
		if n.FixedFirstDp > 0 {
			sizePx := clampFixedPx(gtx.Dp(unit.Dp(n.FixedFirstDp)), avail)
			dims = layout.Flex{Axis: flexAxis}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if n.Axis == AxisVertical {
						gtx.Constraints.Min.Y = sizePx
						gtx.Constraints.Max.Y = sizePx
					} else {
						gtx.Constraints.Min.X = sizePx
						gtx.Constraints.Max.X = sizePx
					}
					return n.First.Layout(gtx, th, registry)
				}),
				divider,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return n.Second.Layout(gtx, th, registry)
				}),
			)
		} else if n.FixedSecondDp > 0 {
			sizePx := clampFixedPx(gtx.Dp(unit.Dp(n.FixedSecondDp)), avail)
			dims = layout.Flex{Axis: flexAxis}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return n.First.Layout(gtx, th, registry)
				}),
				divider,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if n.Axis == AxisVertical {
						gtx.Constraints.Min.Y = sizePx
						gtx.Constraints.Max.Y = sizePx
					} else {
						gtx.Constraints.Min.X = sizePx
						gtx.Constraints.Max.X = sizePx
					}
					return n.Second.Layout(gtx, th, registry)
				}),
			)
		} else {
			ratio := n.Ratio
			if ratio < 0.08 {
				ratio = 0.08
			}
			if ratio > 0.92 {
				ratio = 0.92
			}
			dims = layout.Flex{Axis: flexAxis}.Layout(gtx,
				layout.Flexed(ratio, func(gtx layout.Context) layout.Dimensions {
					return n.First.Layout(gtx, th, registry)
				}),
				divider,
				layout.Flexed(1.0-ratio, func(gtx layout.Context) layout.Dimensions {
					return n.Second.Layout(gtx, th, registry)
				}),
			)
		}
		if n.splitter.ResetRequested() {
			n.Ratio = n.defaultRatio
			n.FixedFirstDp = n.defaultFirstDp
			n.FixedSecondDp = n.defaultSecondDp
			gtx.Execute(op.InvalidateCmd{})
		} else if deltaPx != 0 && avail > 6 {
			n.applySplitDrag(gtx, deltaPx, avail)
			gtx.Execute(op.InvalidateCmd{})
		}
		return dims
	}

	// Leaf TabGroupNode
	if len(n.tabClicks) != len(n.Tabs) {
		n.tabClicks = make([]widget.Clickable, len(n.Tabs))
	}
	if n.Active < 0 || n.Active >= len(n.Tabs) {
		n.Active = 0
	}
	// Edge-to-edge pure 3D studio canvas when the leaf is a standalone viewport
	if len(n.Tabs) == 1 && n.Tabs[0] == "viewport" {
		paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect{Max: gtx.Constraints.Max}.Op())
		if p, ok := registry["viewport"]; ok && p != nil {
			return p.Layout(gtx, th)
		}
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	// Single-pane docks that render their own DockHeader or DocTabBar
	if n.HideTabBar {
		return layoutFloatingDockLeaf(gtx, th, func(gtx layout.Context) layout.Dimensions {
			if len(n.Tabs) == 0 {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}
			if p, ok := registry[n.Tabs[n.Active]]; ok && p != nil {
				return p.Layout(gtx, th)
			}
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
	}
	return layoutFloatingDockLeaf(gtx, th, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return n.layoutTabBar(gtx, th, registry)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if len(n.Tabs) == 0 {
					return layout.Dimensions{Size: gtx.Constraints.Max}
				}
				if p, ok := registry[n.Tabs[n.Active]]; ok && p != nil {
					return p.Layout(gtx, th)
				}
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}),
		)
	})
}

func layoutFloatingDockLeaf(gtx layout.Context, th *theme.Theme, body layout.Widget) layout.Dimensions {
	sz := gtx.Constraints.Max
	if sz.X <= 0 || sz.Y <= 0 {
		return layout.Dimensions{Size: image.Pt(max(0, sz.X), max(0, sz.Y))}
	}
	paint.FillShape(gtx.Ops, th.Pal.BgWindow, clip.Rect{Max: sz}.Op())
	pgtx := gtx
	pgtx.Constraints = layout.Exact(sz)
	return components.GlassSurface(pgtx, th, components.GlassOpts{
		Radius:   th.RadiusDock,
		NoShadow: true,
	}, func(gtx layout.Context) layout.Dimensions {
		bgtx := gtx
		bgtx.Constraints = layout.Exact(sz)
		body(bgtx)
		return layout.Dimensions{Size: sz}
	})
}

func (n *Node) applySplitDrag(gtx layout.Context, deltaPx, avail int) {
	scale := gtx.Metric.PxPerDp
	if scale <= 0 {
		scale = 1
	}
	availDp := float32(avail) / scale
	minPaneDp := float32(80)
	maxPaneDp := max(minPaneDp, availDp*0.75)
	deltaDp := float32(deltaPx) / scale

	if n.FixedFirstDp > 0 {
		next := n.FixedFirstDp + deltaDp
		if next < minPaneDp {
			next = minPaneDp
		}
		if next > maxPaneDp {
			next = maxPaneDp
		}
		n.FixedFirstDp = next
		return
	}
	if n.FixedSecondDp > 0 {
		next := n.FixedSecondDp - deltaDp
		if next < minPaneDp {
			next = minPaneDp
		}
		if next > maxPaneDp {
			next = maxPaneDp
		}
		n.FixedSecondDp = next
		return
	}
	ratio := n.Ratio + float32(deltaPx)/float32(avail)
	if ratio < 0.08 {
		ratio = 0.08
	}
	if ratio > 0.92 {
		ratio = 0.92
	}
	n.Ratio = ratio
}

func clampFixedPx(desired, avail int) int {
	if avail <= 1 || desired <= 0 {
		return 0
	}
	maxAllowed := avail - 1
	cap45 := int(float32(avail) * 0.45)
	if cap45 < 1 {
		cap45 = maxAllowed / 2
	}
	sz := min(desired, cap45)
	if sz > maxAllowed {
		sz = maxAllowed
	}
	if sz < 0 {
		return 0
	}
	return sz
}

// TabScrollPosition returns the current persistent horizontal scroll position
// of this leaf node's tab bar.
func (n *Node) TabScrollPosition() layout.Position {
	if n == nil {
		return layout.Position{}
	}
	return n.tabList.Position
}

// TabOverflowOpen reports whether the leaf tab bar overflow dropdown is open.
func (n *Node) TabOverflowOpen() bool {
	return n != nil && n.tabOverflow.Open
}

func (n *Node) layoutTabBar(gtx layout.Context, th *theme.Theme, registry map[PanelID]Panel) layout.Dimensions {
	if gtx.Constraints.Max.X <= 0 || gtx.Constraints.Max.Y <= 0 {
		return layout.Dimensions{}
	}
	// Single-tab non-viewport leaf: delegate directly to canonical 26dp DockHeader.
	if len(n.Tabs) == 1 {
		title := string(n.Tabs[0])
		if p, ok := registry[n.Tabs[0]]; ok && p != nil {
			title = p.Title()
		}
		return components.DockHeader(gtx, th, title, nil)
	}

	if !n.tabListInit {
		n.tabList.Axis = layout.Horizontal
		n.tabListInit = true
	}

	if !n.lastActiveSet || n.lastActiveTab != n.Active {
		pos := n.tabList.Position
		if pos.Count > 0 && (n.Active < pos.First || n.Active >= pos.First+pos.Count) {
			n.tabList.ScrollTo(n.Active)
		}
		n.lastActiveTab = n.Active
		n.lastActiveSet = true
	}

	totalW := gtx.Constraints.Max.X
	barH := min(gtx.Dp(unit.Dp(28)), gtx.Constraints.Max.Y)
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{
		Min: image.Pt(0, max(0, barH-1)),
		Max: image.Pt(totalW, barH),
	}.Op())

	tabTitle := func(id PanelID) string {
		if p, ok := registry[id]; ok && p != nil {
			return p.Title()
		}
		return string(id)
	}

	overflowBtnW := gtx.Dp(components.TabOverflowButtonWidthDp)
	showOverflow := n.tabOverflowShown || n.tabOverflow.Open ||
		n.tabList.Position.BeforeEnd || n.tabList.Position.First > 0 || n.tabList.Position.Offset > 0 ||
		(n.tabList.Position.Count > 0 && n.tabList.Position.Count < len(n.Tabs))

	bgtx := gtx
	bgtx.Constraints = layout.Exact(image.Pt(totalW, barH))

	dims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(bgtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lgtx := gtx
				lgtx.Constraints.Min.Y = barH
				lgtx.Constraints.Max.Y = barH
				return n.tabList.Layout(lgtx, len(n.Tabs), func(gtx layout.Context, idx int) layout.Dimensions {
					id := n.Tabs[idx]
					tabClicked := false
					for n.tabClicks[idx].Clicked(gtx) {
						n.Active = idx
						n.lastActiveTab = idx
						n.lastActiveSet = true
						n.tabOverflow.Close()
						tabClicked = true
					}
					if tabClicked {
						gtx.Execute(op.InvalidateCmd{})
					}
					title := tabTitle(id)
					return layout.Inset{Right: unit.Dp(4), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						pillH := max(1, barH-gtx.Dp(unit.Dp(6)))
						return n.tabClicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							macro := op.Record(gtx.Ops)
							tgtx := gtx
							tgtx.Constraints.Min = image.Point{}
							tgtx.Constraints.Max.Y = pillH
							inner := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
								lbl := components.Label(th, title)
								lbl.TextSize = unit.Sp(12)
								lbl.MaxLines = 1
								if idx == n.Active {
									lbl.Font.Weight = font.SemiBold
									lbl.Color = th.Pal.TextPrimary
								} else {
									lbl.Color = th.Pal.TextSecondary
								}
								return components.CenteredText(gtx, th, pillH, layout.Center, lbl)
							})
							call := macro.Stop()
							rect := image.Rect(0, 0, inner.Size.X, pillH)
							rad := min(gtx.Dp(unit.Dp(2)), pillH/2)
							rr := clip.UniformRRect(rect, rad)
							if idx == n.Active {
								paint.FillShape(gtx.Ops, th.Pal.BgActive, rr.Op(gtx.Ops))
							} else if n.tabClicks[idx].Hovered() {
								paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
							}
							call.Add(gtx.Ops)
							return layout.Dimensions{Size: rect.Max}
						})
					})
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !showOverflow || overflowBtnW <= 0 || totalW <= overflowBtnW {
				return layout.Dimensions{}
			}
			return components.LayoutTabOverflowButton(gtx, th, &n.tabOverflow, barH)
		}),
	)

	nowOverflows := n.tabList.Position.BeforeEnd || n.tabList.Position.First > 0 || n.tabList.Position.Offset > 0 ||
		(n.tabList.Position.Count > 0 && n.tabList.Position.Count < len(n.Tabs))
	if nowOverflows != n.tabOverflowShown {
		n.tabOverflowShown = nowOverflows
		if !nowOverflows {
			n.tabOverflow.Close()
		}
		gtx.Execute(op.InvalidateCmd{})
	}

	if n.tabOverflow.Open && len(n.Tabs) > 0 {
		escClosed := false
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
				escClosed = true
			}
		}
		if escClosed {
			n.tabOverflow.Close()
			gtx.Execute(op.InvalidateCmd{})
		} else {
			n.tabOverflow.EnsureClicks(len(n.Tabs))
			items := make([]components.MenuItem, len(n.Tabs))
			for i, id := range n.Tabs {
				idx := i
				items[i] = components.MenuItem{
					Label:   tabTitle(id),
					Checked: i == n.Active,
					Click:   &n.tabOverflow.ItemClicks[i],
					OnClick: func() {
						n.Active = idx
						n.lastActiveTab = idx
						n.lastActiveSet = true
						n.tabList.ScrollTo(idx)
						n.tabOverflow.Close()
					},
				}
			}
			const dropWidthDp = 190
			dropW := gtx.Dp(unit.Dp(dropWidthDp))
			dropX := max(0, totalW-dropW)
			m := op.Record(gtx.Ops)
			st := op.Offset(image.Pt(dropX, barH)).Push(gtx.Ops)
			dgtx := gtx
			dgtx.Constraints.Min = image.Point{}
			dgtx.Constraints.Max = image.Pt(max(dropW, totalW-dropX), gtx.Dp(unit.Dp(280)))
			components.MenuDropdownWithState(dgtx, th, dropWidthDp, items, &n.tabOverflow.DropState)
			st.Pop()
			op.Defer(gtx.Ops, m.Stop())
		}
	}

	return dims
}
