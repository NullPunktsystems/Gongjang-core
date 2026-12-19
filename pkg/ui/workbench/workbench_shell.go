package workbench

import (
	"fmt"
	"image"
	"math"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// LeftDockModeSpec defines responsive default widths (dp) for a named left-dock
// mode (for example "explorer" vs. a wider secondary editor mode).
type LeftDockModeSpec struct {
	DefaultDp          int
	NarrowDefaultDp    int
	NarrowBreakpointDp float32
}

// FloatingInsetSpec describes active floating chrome around a full-bleed center
// canvas so the viewport can keep its HUD clear of floating rails and docks.
type FloatingInsetSpec struct {
	Enabled         bool
	ShowToolRail    bool
	LeftDockOpen    bool
	RightDockOpen   bool
	MarginDp        float32 // Default: 12
	ToolRailWidthDp float32 // Default: 42
	GapDp           float32 // Default: 8
}

// WorkspaceTabState is the resolved workspace/sub-tab selection for a frame.
type WorkspaceTabState struct {
	Visible      []schema.WorkspaceDef
	Tabs         []TabSpec
	ActiveTab    int
	ActiveWS     schema.WorkspaceDef
	ActiveSubIdx int
	ActiveLeafID string
}

// HeaderActionItem declaratively describes a compact ghost button rendered in
// either the responsive tab-strip header bar or a floating top-right toolbar.
type HeaderActionItem struct {
	Key            string
	Label          string
	ShortLabel     string
	CompactWidthDp float32 // When > 0 and winWidthDp < CompactWidthDp, ShortLabel is used.
	Priority       int
	MinWidthDp     int
	Active         bool
	OnClick        func()
}

// CenterWorkspaceSpec configures the generic center region inside a workbench:
// optional top banner overlay, sub-tab strip, left tool rail, responsive
// wide/narrow dock workspace tree, and collapsed bottom drawer bar.
type CenterWorkspaceSpec struct {
	FloatingOverlay     bool
	TopOverlay          SlotFunc
	SubTabLabels        []string
	ActiveSubIdx        int
	OnSelectSubTab      func(idx int)
	ShowToolRail        bool
	ToolRail            SlotFunc
	NarrowBreakpointDp  float32 // Default: 680
	WideLayout          *dock.WorkspaceLayout
	NarrowLayout        *dock.WorkspaceLayout
	FallbackLayout      *dock.WorkspaceLayout
	LayoutNode          func(gtx layout.Context, node *dock.Node) layout.Dimensions
	ShowCollapsedBottom bool
	BottomCollapsed     SlotFunc
}

// WorkbenchShell wraps Shell with reusable, domain-agnostic IDE layout chrome:
// multi-mode left-dock width memory, schema menu/workspace resolution,
// responsive header/floating action bars, sub-tab + dock center composition,
// cached app icon rendering, floating safe-inset calculation, and full overlay
// stacking with automatic theme-change invalidation.
type WorkbenchShell struct {
	shell *Shell

	leftMode        string
	leftModeWidths  map[string]int
	leftModeDefault map[string]LeftDockModeSpec

	clicks       map[string]*widget.Clickable
	subTabClicks []widget.Clickable
	tabsBuf      []TabSpec

	appIconOp   paint.ImageOp
	appIconSize image.Point
}

// NewWorkbenchShell creates a WorkbenchShell wrapping a new Shell configured
// with cfg.
func NewWorkbenchShell(cfg ShellConfig) *WorkbenchShell {
	return &WorkbenchShell{
		shell:           New(cfg),
		leftModeWidths:  make(map[string]int),
		leftModeDefault: make(map[string]LeftDockModeSpec),
		clicks:          make(map[string]*widget.Clickable),
	}
}

// Shell returns the underlying Shell for direct dock/menu/metrics access.
func (w *WorkbenchShell) Shell() *Shell {
	if w == nil {
		return nil
	}
	return w.shell
}

// Click returns a persistent widget.Clickable keyed by name.
func (w *WorkbenchShell) Click(key string) *widget.Clickable {
	if w.clicks == nil {
		w.clicks = make(map[string]*widget.Clickable)
	}
	c := w.clicks[key]
	if c == nil {
		c = &widget.Clickable{}
		w.clicks[key] = c
	}
	return c
}

// SetLeftDockModeDefaults registers default responsive widths for named
// left-dock modes.
func (w *WorkbenchShell) SetLeftDockModeDefaults(modes map[string]LeftDockModeSpec) {
	if w.leftModeDefault == nil {
		w.leftModeDefault = make(map[string]LeftDockModeSpec, len(modes))
	}
	for k, v := range modes {
		w.leftModeDefault[k] = v
	}
}

// LeftDockModeWidthDp returns the stored width (dp) for a named left-dock mode.
func (w *WorkbenchShell) LeftDockModeWidthDp(mode string) int {
	if w == nil || w.leftModeWidths == nil {
		return 0
	}
	return w.leftModeWidths[mode]
}

// SetLeftDockModeWidthDp seeds or overrides the stored width (dp) for a named
// left-dock mode.
func (w *WorkbenchShell) SetLeftDockModeWidthDp(mode string, dp int) {
	if w == nil || mode == "" || dp <= 0 {
		return
	}
	if w.leftModeWidths == nil {
		w.leftModeWidths = make(map[string]int)
	}
	w.leftModeWidths[mode] = dp
	if w.leftMode == mode && w.shell != nil {
		w.shell.SetLeftWidthDp(dp)
	}
}

// SyncDocks synchronizes left/right/bottom dock open flags on the underlying
// Shell while preserving independent widths per left-dock mode across switches.
func (w *WorkbenchShell) SyncDocks(leftMode string, leftOpen, rightOpen, bottomOpen bool, winWidthDp float32) {
	if w == nil || w.shell == nil {
		return
	}
	if w.leftModeWidths == nil {
		w.leftModeWidths = make(map[string]int)
	}
	for mode, spec := range w.leftModeDefault {
		if w.leftModeWidths[mode] <= 0 {
			def := spec.DefaultDp
			if spec.NarrowDefaultDp > 0 && spec.NarrowBreakpointDp > 0 && winWidthDp < spec.NarrowBreakpointDp {
				def = spec.NarrowDefaultDp
			}
			if def > 0 {
				w.leftModeWidths[mode] = def
			}
		}
	}

	if leftOpen && leftMode != "" {
		if leftMode != w.leftMode {
			if w.leftMode != "" {
				w.leftModeWidths[w.leftMode] = w.shell.LeftWidthDp()
			}
			if targetW := w.leftModeWidths[leftMode]; targetW > 0 {
				w.shell.SetLeftWidthDp(targetW)
			}
			w.leftMode = leftMode
		} else {
			w.leftModeWidths[leftMode] = w.shell.LeftWidthDp()
		}
	}

	w.shell.SetLeftOpen(leftOpen)
	w.shell.SetRightOpen(rightOpen)
	w.shell.SetBottomOpen(bottomOpen)
}

// FloatingOverlayInsets computes left and right pixel insets that keep viewport
// HUD overlays clear of the floating tool rail and open left/right glass docks.
func (w *WorkbenchShell) FloatingOverlayInsets(gtx layout.Context, spec FloatingInsetSpec) (leftInsetPx, rightInsetPx int) {
	if !spec.Enabled {
		return 0, 0
	}
	marginDp := spec.MarginDp
	if marginDp <= 0 {
		marginDp = 12
	}
	railDp := spec.ToolRailWidthDp
	if railDp <= 0 {
		railDp = 42
	}
	gapDp := spec.GapDp
	if gapDp <= 0 {
		gapDp = 8
	}

	marginPx := gtx.Dp(unit.Dp(marginDp))
	railPx := gtx.Dp(unit.Dp(railDp))
	gapPx := gtx.Dp(unit.Dp(gapDp))

	if spec.ShowToolRail {
		leftInsetPx = marginPx + railPx + gapPx
	}
	if spec.LeftDockOpen && w != nil && w.shell != nil {
		leftInsetPx = max(leftInsetPx, marginPx+railPx+gapPx) + gtx.Dp(unit.Dp(w.shell.LeftWidthDp())) + gapPx
	}
	if spec.RightDockOpen && w != nil && w.shell != nil {
		rightInsetPx = marginPx + gtx.Dp(unit.Dp(w.shell.RightWidthDp())) + gapPx
	}
	return leftInsetPx, rightInsetPx
}

// ResolveWorkspaceTabs filters workspaces by plugin availability, clamps
// activeTab, resolves the active sub-tab leaf ID (updating activeSubTab when
// non-nil), and builds the corresponding []TabSpec slice.
func (w *WorkbenchShell) ResolveWorkspaceTabs(
	all []schema.WorkspaceDef,
	isEnabled func(pluginID string) bool,
	activeTab int,
	activeSubTab map[string]string,
) WorkspaceTabState {
	visible := schema.VisibleWorkspaces(all, isEnabled)
	if len(visible) == 0 {
		visible = all
	}
	if len(visible) == 0 {
		return WorkspaceTabState{}
	}
	if activeTab < 0 || activeTab >= len(visible) {
		activeTab = 0
	}
	cur := visible[activeTab]

	activeLeafID := cur.ID
	activeSubIdx := 0
	if len(cur.SubTabs) > 0 {
		wantSub := ""
		if activeSubTab != nil {
			wantSub = activeSubTab[cur.ID]
		}
		found := false
		for i := range cur.SubTabs {
			if cur.SubTabs[i].ID == wantSub {
				activeSubIdx = i
				found = true
				break
			}
		}
		if !found {
			activeSubIdx = 0
			if activeSubTab != nil {
				activeSubTab[cur.ID] = cur.SubTabs[0].ID
			}
		}
		activeLeafID = cur.SubTabs[activeSubIdx].ID
	}

	if cap(w.tabsBuf) < len(visible) {
		w.tabsBuf = make([]TabSpec, len(visible))
	} else {
		w.tabsBuf = w.tabsBuf[:len(visible)]
	}
	for i, ws := range visible {
		w.tabsBuf[i] = TabSpec{
			ID:         ws.ID,
			Label:      ws.Label,
			ShortLabel: ws.Label,
		}
	}

	return WorkspaceTabState{
		Visible:      visible,
		Tabs:         w.tabsBuf,
		ActiveTab:    activeTab,
		ActiveWS:     cur,
		ActiveSubIdx: activeSubIdx,
		ActiveLeafID: activeLeafID,
	}
}

// BuildMenusFromSchema converts declarative schema.MenuDef definitions into
// workbench.MenuSpec entries wired to isChecked and dispatch callbacks.
func BuildMenusFromSchema(
	topMenus []schema.MenuDef,
	isChecked func(commandID string) bool,
	dispatch func(commandID string),
) []MenuSpec {
	menus := make([]MenuSpec, 0, len(topMenus))
	for _, mDef := range topMenus {
		items := make([]MenuItemSpec, 0, len(mDef.Items))
		for _, it := range mDef.Items {
			if it.Divider {
				items = append(items, MenuItemSpec{Separator: true})
				continue
			}
			cid := it.CommandID
			checked := false
			if isChecked != nil {
				checked = isChecked(cid)
			}
			items = append(items, MenuItemSpec{
				Label:    it.Label,
				Shortcut: it.Shortcut,
				Checked:  checked,
				OnClick: func() {
					if dispatch != nil {
						dispatch(cid)
					}
				},
			})
		}
		menus = append(menus, MenuSpec{
			Label:   mDef.Label,
			WidthDp: 256,
			Items:   items,
		})
	}
	return menus
}

// BuildHeaderActions converts declarative HeaderActionItems into responsive
// HeaderActionSpec widgets using the shell's pooled clickables.
func (w *WorkbenchShell) BuildHeaderActions(
	winWidthDp float32,
	items []HeaderActionItem,
	extra ...HeaderActionSpec,
) []HeaderActionSpec {
	out := make([]HeaderActionSpec, 0, len(items)+len(extra))
	for _, item := range items {
		it := item
		lbl := it.Label
		if it.ShortLabel != "" && it.CompactWidthDp > 0 && winWidthDp < it.CompactWidthDp {
			lbl = it.ShortLabel
		}
		clk := w.Click(it.Key)
		out = append(out, HeaderActionSpec{
			Priority:   it.Priority,
			MinWidthDp: it.MinWidthDp,
			Widget: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
				return components.Button(gtx, th, clk, lbl, components.ButtonGhost, components.ButtonCompact, it.Active, it.OnClick)
			},
		})
	}
	out = append(out, extra...)
	return out
}

// LayoutFloatingToolbar renders a compact horizontal row of ghost buttons
// suitable for the TopRightSlot or TopLeftSlot of a FloatingOverlay workbench.
func (w *WorkbenchShell) LayoutFloatingToolbar(
	gtx layout.Context,
	th *theme.Theme,
	items []HeaderActionItem,
) layout.Dimensions {
	if th == nil || len(items) == 0 {
		return layout.Dimensions{}
	}
	return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(items)*2)
		for i := 0; i < len(items); i++ {
			if i > 0 {
				children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout))
			}
			it := items[i]
			clk := w.Click(it.Key)
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Button(gtx, th, clk, it.Label, components.ButtonGhost, components.ButtonCompact, it.Active, it.OnClick)
			}))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

// LayoutCenterWorkspace renders the standard center workspace layout:
// optional top overlay, optional sub-tab strip, optional left tool rail,
// responsive wide/narrow dock.WorkspaceLayout, and optional collapsed bottom
// drawer strip.
func (w *WorkbenchShell) LayoutCenterWorkspace(
	gtx layout.Context,
	th *theme.Theme,
	spec CenterWorkspaceSpec,
) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	pickLayout := func(centerWidthDp float32) *dock.WorkspaceLayout {
		bp := spec.NarrowBreakpointDp
		if bp <= 0 {
			bp = 680
		}
		if !spec.FloatingOverlay && centerWidthDp < bp && spec.NarrowLayout != nil {
			return spec.NarrowLayout
		}
		if spec.WideLayout != nil {
			return spec.WideLayout
		}
		return spec.FallbackLayout
	}
	renderTree := func(gtx layout.Context, wl *dock.WorkspaceLayout) layout.Dimensions {
		if wl == nil || wl.Root == nil || spec.LayoutNode == nil {
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}
		return spec.LayoutNode(gtx, wl.Root)
	}

	if spec.FloatingOverlay {
		var rows []layout.FlexChild
		if spec.TopOverlay != nil {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return spec.TopOverlay(gtx, th)
			}))
		}
		rows = append(rows, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return renderTree(gtx, pickLayout(0))
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	}

	var rows []layout.FlexChild
	if spec.TopOverlay != nil {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return spec.TopOverlay(gtx, th)
		}))
	}
	if len(spec.SubTabLabels) > 1 {
		if len(w.subTabClicks) < len(spec.SubTabLabels) {
			w.subTabClicks = make([]widget.Clickable, len(spec.SubTabLabels))
		}
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.SubTabStrip(gtx, th, w.subTabClicks[:len(spec.SubTabLabels)], spec.SubTabLabels, spec.ActiveSubIdx, spec.OnSelectSubTab)
		}))
	}

	rows = append(rows, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		var cols []layout.FlexChild
		if spec.ShowToolRail && spec.ToolRail != nil {
			cols = append(cols,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return spec.ToolRail(gtx, th)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			)
		}
		cols = append(cols, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			centerWidthDp := float32(gtx.Constraints.Max.X) / max(gtx.Metric.PxPerDp, 1)
			return renderTree(gtx, pickLayout(centerWidthDp))
		}))
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, cols...)
	}))

	if spec.ShowCollapsedBottom && spec.BottomCollapsed != nil {
		rows = append(rows,
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return spec.BottomCollapsed(gtx, th)
			}),
		)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// CachedAppIcon returns a Frame.AppIcon callback that lazily caches the decoded
// image.Image as a paint.ImageOp and renders it contained within sizePx x sizePx.
func (w *WorkbenchShell) CachedAppIcon(loader func() image.Image) func(gtx layout.Context, sizePx int) layout.Dimensions {
	return func(gtx layout.Context, sizePx int) layout.Dimensions {
		if sizePx <= 0 || loader == nil {
			return layout.Dimensions{}
		}
		if w.appIconSize.X <= 0 || w.appIconSize.Y <= 0 {
			if img := loader(); img != nil {
				w.appIconOp = paint.NewImageOp(img)
				w.appIconSize = img.Bounds().Size()
			}
		}
		if w.appIconSize.X <= 0 || w.appIconSize.Y <= 0 {
			return layout.Dimensions{}
		}
		igtx := gtx
		igtx.Constraints = layout.Exact(image.Pt(sizePx, sizePx))
		return widget.Image{Src: w.appIconOp, Fit: widget.Contain}.Layout(igtx)
	}
}

// LayoutFull renders the underlying Shell.Layout stacked beneath any expanded
// top-level overlays (such as an intent bar or toast stack), automatically
// scheduling a frame invalidation if th.Dark toggled during the layout pass.
func (w *WorkbenchShell) LayoutFull(
	gtx layout.Context,
	th *theme.Theme,
	frame Frame,
	overlays ...SlotFunc,
) layout.Dimensions {
	if w == nil || w.shell == nil || th == nil {
		return layout.Dimensions{}
	}
	darkBefore := th.Dark
	children := make([]layout.StackChild, 0, 1+len(overlays))
	children = append(children, layout.Stacked(func(gtx layout.Context) layout.Dimensions {
		return w.shell.Layout(gtx, th, frame)
	}))
	for _, ov := range overlays {
		if ov == nil {
			continue
		}
		slot := ov
		children = append(children, layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return slot(gtx, th)
		}))
	}
	dims := layout.Stack{}.Layout(gtx, children...)
	if th.Dark != darkBefore {
		gtx.Execute(op.InvalidateCmd{})
	}
	return dims
}

// FormatPerfStatusLabel formats frame time and smoothed FPS for a status bar
// cell, returning "Idle" when smoothedFPS < 1.
func FormatPerfStatusLabel(frameMs, smoothedFPS float64) string {
	if smoothedFPS >= 1.0 {
		return fmt.Sprintf("%.1f ms · %.0f fps", frameMs, math.Round(smoothedFPS))
	}
	return "Idle"
}
