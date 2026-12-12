package ide

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const topBarHeightDp = 32

// WorkbenchTab defines one top-level mode/workbench tab in the top strip.
type WorkbenchTab struct {
	ID    string
	Label string
}

// PrimaryAction defines the single optional Signal Orange primary CTA in the
// top strip (enforcing max 1 orange CTA per view).
type PrimaryAction struct {
	Label   string
	OnClick func()
}

// ShellConfig supplies per-frame data and child widgets to WorkbenchShell.Layout.
type ShellConfig struct {
	AppName         string
	DocumentTitle   string
	Tabs            []WorkbenchTab
	ActiveTabID     string
	OnSelectTab     func(id string)
	PrimaryCTA      *PrimaryAction
	OnOpenPalette   func()
	OnToggleTheme   func()
	Tools           []ToolDef
	ExplorerBody    layout.Widget
	InspectorBody   layout.Widget
	PrimaryViewport layout.Widget
	SecondViewport  layout.Widget
	DrawerData      DrawerData
	StatusCells     []StatusCell
	Overlay         layout.Widget // Optional modal overlay (e.g., CommandPalette)
}

// WorkbenchShell implements the unified 4-zone Industrial CAD IDE chrome:
//   - Zone 1: Top title & workbench tab strip (max 1 Signal Orange CTA)
//   - Zone 2: Collapsible left tool rail + resizable Explorer & Inspector docks
//     framing a single/split viewport with a dismissible orientation hint
//   - Zone 3: Collapsible, drag-resizable bottom engineering console drawer
//   - Zone 4: 1px hairline bottom status bar with monochrome telemetry cells
type WorkbenchShell struct {
	ToolRail  *ToolRailState
	Explorer  *DockPane
	Inspector *DockPane
	Viewport  *SplitViewport
	Hint      OrientationHint
	Drawer    *BottomDrawer

	tabClicks  map[string]*widget.Clickable
	ctaClk     widget.Clickable
	paletteClk widget.Clickable
	themeClk   widget.Clickable
}

// NewWorkbenchShell constructs a retained 4-zone WorkbenchShell with standard
// industrial CAD defaults (collapsed bottom drawer, 240dp Explorer, 280dp Inspector).
func NewWorkbenchShell(firstRunHint string) *WorkbenchShell {
	return &WorkbenchShell{
		ToolRail:  NewToolRailState(),
		Explorer:  NewDockPane("Explorer", DockLeft, 240),
		Inspector: NewDockPane("Inspector", DockRight, 280),
		Viewport:  NewSplitViewport(),
		Hint:      OrientationHint{Text: firstRunHint},
		Drawer:    NewBottomDrawer(),
		tabClicks: make(map[string]*widget.Clickable),
	}
}

func (s *WorkbenchShell) tabClickFor(id string) *widget.Clickable {
	if s.tabClicks == nil {
		s.tabClicks = make(map[string]*widget.Clickable)
	}
	c, ok := s.tabClicks[id]
	if !ok {
		c = &widget.Clickable{}
		s.tabClicks[id] = c
	}
	return c
}

// Layout renders all 4 zones plus any optional top-level overlay (such as CommandPalette).
func (s *WorkbenchShell) Layout(gtx layout.Context, th *theme.Theme, cfg ShellConfig) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	if s.ToolRail == nil {
		s.ToolRail = NewToolRailState()
	}
	if s.Explorer == nil {
		s.Explorer = NewDockPane("Explorer", DockLeft, 240)
	}
	if s.Inspector == nil {
		s.Inspector = NewDockPane("Inspector", DockRight, 280)
	}
	if s.Viewport == nil {
		s.Viewport = NewSplitViewport()
	}
	if s.Drawer == nil {
		s.Drawer = NewBottomDrawer()
	}

	fullSz := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect{Max: fullSz}.Op())

	var (
		tipText string
		tipX    int
		tipY    int
	)

	base := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Zone 1: Top bar
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutTopBar(gtx, th, cfg)
		}),
		// Zone 2: Tool rail + Explorer + Split Viewport + Inspector
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			topOff := gtx.Dp(unit.Dp(topBarHeightDp))
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if len(cfg.Tools) == 0 {
						return layout.Dimensions{}
					}
					dims, txt, y := s.ToolRail.Layout(gtx, th, cfg.Tools)
					if txt != "" {
						tipText = txt
						tipX = dims.Size.X + gtx.Dp(unit.Dp(6))
						tipY = topOff + y + gtx.Dp(unit.Dp(4))
					}
					return dims
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if cfg.ExplorerBody == nil {
						return layout.Dimensions{}
					}
					return s.Explorer.Layout(gtx, th, cfg.ExplorerBody)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.Hint.Layout(gtx, th)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return s.Viewport.Layout(gtx, th, cfg.PrimaryViewport, cfg.SecondViewport)
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if cfg.InspectorBody == nil {
						return layout.Dimensions{}
					}
					return s.Inspector.Layout(gtx, th, cfg.InspectorBody)
				}),
			)
		}),
		// Zone 3: Resizable bottom engineering drawer
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.Drawer.Layout(gtx, th, cfg.DrawerData)
		}),
		// Zone 4: 1px hairline status bar
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return LayoutStatusBar(gtx, th, cfg.StatusCells)
		}),
	)

	if tipText != "" {
		paintTooltip(gtx, th, tipText, tipX, tipY)
	}
	if cfg.Overlay != nil {
		cfg.Overlay(gtx)
	}
	return base
}

func (s *WorkbenchShell) layoutTopBar(gtx layout.Context, th *theme.Theme, cfg ShellConfig) layout.Dimensions {
	h := gtx.Dp(unit.Dp(topBarHeightDp))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, h-1), Max: image.Pt(w, h)}.Op())

	children := make([]layout.FlexChild, 0, len(cfg.Tabs)+8)
	if cfg.AppName != "" {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, cfg.AppName)
			lbl.TextSize = ideMinTextSp
			lbl.Font.Weight = font.Bold
			lbl.Color = th.Pal.TextPrimary
			lbl.MaxLines = 1
			return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.CenteredLabel(gtx, h, layout.W, lbl)
			})
		}))
	}

	for i := 0; i < len(cfg.Tabs); i++ {
		tab := cfg.Tabs[i]
		active := tab.ID == cfg.ActiveTabID
		clk := s.tabClickFor(tab.ID)
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutTopTab(gtx, th, clk, tab.Label, active, h, func() {
				if cfg.OnSelectTab != nil {
					cfg.OnSelectTab(tab.ID)
				}
			})
		}))
	}

	children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		if cfg.DocumentTitle == "" {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
		}
		lbl := material.Body2(th.Mat, cfg.DocumentTitle)
		lbl.TextSize = ideMinTextSp
		lbl.Color = th.Pal.TextMuted
		lbl.MaxLines = 1
		return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return components.CenteredLabel(gtx, h, layout.Center, lbl)
		})
	}))

	if cfg.OnOpenPalette != nil {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &s.paletteClk, "Ctrl+K", false, cfg.OnOpenPalette)
			})
		}))
	}
	if cfg.OnToggleTheme != nil {
		themeLbl := "Daylight"
		if !th.Dark {
			themeLbl = "Dark"
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &s.themeClk, themeLbl, false, cfg.OnToggleTheme)
			})
		}))
	}
	if cfg.PrimaryCTA != nil && cfg.PrimaryCTA.Label != "" {
		cta := cfg.PrimaryCTA
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.ActionButton(gtx, th, &s.ctaClk, cta.Label, true, color.NRGBA{}, cta.OnClick)
		}))
	}

	return components.HRow(gtx, h, unit.Dp(8), children...)
}

func (s *WorkbenchShell) layoutTopTab(
	gtx layout.Context,
	th *theme.Theme,
	clk *widget.Clickable,
	label string,
	active bool,
	h int,
	onClick func(),
) layout.Dimensions {
	for clk.Clicked(gtx) {
		if onClick != nil {
			onClick()
		}
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{Alignment: layout.W}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				w := gtx.Constraints.Min.X
				if active {
					paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect{Max: image.Pt(w, h)}.Op())
					paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Min: image.Pt(0, h-2), Max: image.Pt(w, h)}.Op())
				} else if clk.Hovered() {
					paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect{Max: image.Pt(w, h)}.Op())
				}
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(w-1, 4), Max: image.Pt(w, h-4)}.Op())
				return layout.Dimensions{Size: image.Pt(w, h)}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, label)
					lbl.TextSize = ideMinTextSp
					lbl.MaxLines = 1
					if active {
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
					} else {
						lbl.Color = th.Pal.TextSecondary
					}
					return components.CenteredLabel(gtx, h, layout.Center, lbl)
				})
			}),
		)
	})
}
