package workbench

import (
	"image"
	"math"
	"sync/atomic"
	"time"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Shell owns persistent interactive workbench state across frames: open menu
// index, menu/tab/status clickables, dock sizes and collapse memory,
// DragSplitter instances, and modal z-order gating.
type Shell struct {
	cfg               ShellConfig
	minCenterWidthDp  int
	minCenterHeightDp int

	openMenu      int
	menuClicks    []widget.Clickable
	menuOffsets   []int
	menuOpenFns   []func()
	menuCloseFn   func()
	dropClicks    []widget.Clickable
	dropTargets   []func()
	dropOnClicks  []func()
	dropItemsPool []components.MenuItem
	menuDropState components.MenuDropdownState
	backdropClick widget.Clickable
	layerOrderBuf [3]string

	tabClicks         []widget.Clickable
	tabHovered        []bool
	tabWidths         []int
	tabLabels         []string
	tabVisOffsets     []int
	tabVisWidths      []int
	tabScratchOps     op.Ops
	tabAnimFromIdx    int
	tabAnimToIdx      int
	tabAnimStart      time.Time
	tabAnimInit       bool
	tabOverflow       components.TabOverflowState
	tabOverflowDrop   widget.Clickable
	tabOverflowItems  []components.MenuItem
	tabOverflowAnchor int
	tabOverflowActive bool

	statusClicks  []widget.Clickable
	statusHovered []bool

	left   dockState
	right  dockState
	bottom dockState

	modalOpen           bool
	anyTextInputFocused atomic.Bool
	lastMetrics         LayoutMetrics
}

// New constructs a Shell initialized from cfg with normalized dock bounds.
func New(cfg ShellConfig) *Shell {
	minCW := cfg.MinCenterWidthDp
	if minCW <= 0 {
		minCW = DefaultMinCenterWidthDp
	}
	minCH := cfg.MinCenterHeightDp
	if minCH <= 0 {
		minCH = DefaultMinCenterHeightDp
	}
	return &Shell{
		cfg:               cfg,
		minCenterWidthDp:  minCW,
		minCenterHeightDp: minCH,
		openMenu:          -1,
		left:              newDockState(cfg.Left, 240, 160, 480),
		right:             newDockState(cfg.Right, 280, 180, 520),
		bottom:            newDockState(cfg.Bottom, 200, 100, 460),
	}
}

// IsModalOpen reports whether a modal overlay is currently active.
func (s *Shell) IsModalOpen() bool {
	return s.modalOpen
}

// AnyTextInputFocused reports whether any tracked text input held keyboard
// focus during the most recent Layout pass.
func (s *Shell) AnyTextInputFocused() bool {
	if s == nil {
		return false
	}
	return s.anyTextInputFocused.Load()
}

// OpenMenu returns the currently open top-level menu index, or -1 if none.
func (s *Shell) OpenMenu() int {
	return s.openMenu
}

// SetOpenMenu sets the active top-level menu index (-1 closes all menus).
func (s *Shell) SetOpenMenu(idx int) {
	if idx < 0 {
		idx = -1
	}
	if s.openMenu == idx {
		return
	}
	s.openMenu = idx
	s.menuDropState.Reset()
	if s.cfg.OnMenuStateChange != nil {
		s.cfg.OnMenuStateChange(s.openMenu)
	}
}

// CloseMenu closes any open top-level menu dropdown.
func (s *Shell) CloseMenu() {
	s.SetOpenMenu(-1)
}

// LastMetrics returns the geometry and z-order diagnostics from the last Layout.
func (s *Shell) LastMetrics() LayoutMetrics {
	return s.lastMetrics
}

// Layout renders the full workbench shell in canonical 3-layer z-order:
//  1. Workspace (Menu Bar + Tab Strip + Resizable Docks / Center + Status Bar)
//  2. Dropdowns / Popovers (active menu dropdown + dismiss backdrop, popover)
//  3. Modals (strictly above dropdowns and popovers; closes open menus)
func (s *Shell) Layout(gtx layout.Context, th *theme.Theme, frame Frame) layout.Dimensions {
	components.ResetTextInputFocus()
	defer func() {
		s.anyTextInputFocused.Store(components.AnyTextInputFocused())
	}()

	full := gtx.Constraints.Max
	if th == nil || full.X <= 0 || full.Y <= 0 {
		return layout.Dimensions{Size: image.Pt(max(0, full.X), max(0, full.Y))}
	}

	// Canonical modal gating: activating a modal immediately closes any open
	// menu dropdown so dropdowns never bleed over or intercept modal input.
	s.modalOpen = frame.Modal != nil
	if s.modalOpen && s.openMenu >= 0 {
		s.CloseMenu()
	}
	if s.modalOpen && s.tabOverflow.Open {
		s.tabOverflow.Close()
	}
	if s.openMenu >= len(frame.Menus) {
		s.CloseMenu()
	}

	metrics := LayoutMetrics{
		Window:     full,
		LayerOrder: s.layerOrderBuf[:0],
	}

	menuH := 0
	if len(frame.Menus) > 0 {
		menuH = gtx.Dp(MenuBarHeightDp)
	}
	tabH := 0
	if !frame.FloatingOverlay && (len(frame.Tabs) > 0 || len(frame.HeaderActions) > 0 || frame.HeaderRight != nil) {
		tabH = gtx.Dp(TabStripHeightDp)
	}
	statusH := 0
	if len(frame.StatusItems) > 0 {
		if frame.FloatingOverlay {
			statusH = gtx.Dp(MicroStatusBarHeightDp)
		} else {
			statusH = gtx.Dp(StatusBarHeightDp)
		}
	}

	// Guard against tiny windows where fixed chrome exceeds total height.
	if menuH+tabH+statusH > full.Y {
		avail := full.Y
		if menuH > avail {
			menuH = avail
		}
		avail -= menuH
		if tabH > avail {
			tabH = avail
		}
		avail -= tabH
		if statusH > avail {
			statusH = avail
		}
	}
	workH := max(0, full.Y-menuH-tabH-statusH)

	// Layer 1: Workspace (Menu Bar + Tab Strip + Docks/Center + Status Bar).
	metrics.LayerOrder = append(metrics.LayerOrder, "workspace")
	paint.FillShape(gtx.Ops, th.Pal.BgWindow, clip.Rect{Max: full}.Op())

	curY := 0
	if menuH > 0 {
		metrics.MenuBar = image.Rect(0, curY, full.X, curY+menuH)
		mgtx := gtx
		mgtx.Constraints = layout.Exact(image.Pt(full.X, menuH))
		s.layoutMenuBar(mgtx, th, frame.AppIcon, frame.Menus, !s.modalOpen)
		curY += menuH
	}

	if tabH > 0 {
		metrics.TabStrip = image.Rect(0, curY, full.X, curY+tabH)
		off := op.Offset(image.Pt(0, curY)).Push(gtx.Ops)
		tgtx := gtx
		tgtx.Constraints = layout.Exact(image.Pt(full.X, tabH))
		s.layoutTabStrip(tgtx, th, frame)
		off.Pop()
		curY += tabH
	}

	if workH > 0 {
		off := op.Offset(image.Pt(0, curY)).Push(gtx.Ops)
		wgtx := gtx
		wgtx.Constraints = layout.Exact(image.Pt(full.X, workH))
		if frame.FloatingOverlay {
			s.layoutFloatingOverlayWorkspace(wgtx, th, frame, curY, &metrics)
		} else {
			s.layoutDockWorkspace(wgtx, th, frame, curY, &metrics)
		}
		off.Pop()
		curY += workH
	}

	if statusH > 0 {
		metrics.StatusBar = image.Rect(0, curY, full.X, curY+statusH)
		off := op.Offset(image.Pt(0, curY)).Push(gtx.Ops)
		sgtx := gtx
		sgtx.Constraints = layout.Exact(image.Pt(full.X, statusH))
		s.layoutStatusBar(sgtx, th, frame.StatusItems)
		off.Pop()
	}

	// Layer 2: Dropdowns / Popovers (strictly suppressed while modal is open).
	if !s.modalOpen {
		if len(frame.Menus) > 0 {
			s.handleMenuBarGlobalKeys(gtx, frame.Menus)
		}
		hasDropdown := s.openMenu >= 0 && s.openMenu < len(frame.Menus)
		hasTabOverflow := !hasDropdown && s.tabOverflow.Open && s.tabOverflowActive && len(s.tabOverflowItems) > 0
		if hasDropdown || hasTabOverflow || frame.Popover != nil {
			metrics.LayerOrder = append(metrics.LayerOrder, "overlay")
		}
		if hasDropdown {
			s.tabOverflow.Close()
			metrics.MenuDropdownOpen = true
			s.layoutMenuOverlay(gtx, th, menuH, frame.Menus, s.openMenu)
		} else if hasTabOverflow {
			overflowY := menuH + tabH
			if frame.FloatingOverlay && metrics.TabStrip.Max.Y > 0 {
				overflowY = metrics.TabStrip.Max.Y
			}
			s.layoutTabOverflowOverlay(gtx, th, overflowY)
		}
		if frame.Popover != nil {
			metrics.PopoverRendered = true
			pgtx := gtx
			pgtx.Constraints = layout.Constraints{Min: image.Point{}, Max: full}
			frame.Popover(pgtx, th)
		}
	}

	// Layer 3: Modals (strictly above workspace, dropdowns, and popovers).
	if s.modalOpen && frame.Modal != nil {
		metrics.ModalRendered = true
		metrics.LayerOrder = append(metrics.LayerOrder, "modal")
		mgtx := gtx
		mgtx.Constraints = layout.Exact(full)
		frame.Modal(mgtx, th)
	}

	s.lastMetrics = metrics
	return layout.Dimensions{Size: full}
}

func (s *Shell) layoutTabStrip(gtx layout.Context, th *theme.Theme, frame Frame) layout.Dimensions {
	totalW := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y
	if totalW <= 0 || h <= 0 {
		return layout.Dimensions{Size: image.Pt(max(0, totalW), max(0, h))}
	}

	paint.FillShape(gtx.Ops, th.Pal.BgWindow, clip.Rect{Max: image.Pt(totalW, h)}.Op())

	windowWidthDp := pxToDp(gtx, totalW)
	narrow := windowWidthDp < StatusNarrowWidthDp
	padRight := gtx.Dp(unit.Dp(8))
	actionGap := gtx.Dp(unit.Dp(6))

	// Measure tabs first so progressive compression knows how much space to preserve.
	s.ensureTabState(len(frame.Tabs))
	tabWidths := make([]int, len(frame.Tabs))
	tabLabels := make([]string, len(frame.Tabs))
	tabPadX := gtx.Dp(unit.Dp(12))
	tabsTotalW := 0
	var scratch op.Ops
	for i, tab := range frame.Tabs {
		txt := tab.Label
		if narrow && tab.ShortLabel != "" {
			txt = tab.ShortLabel
		}
		tabLabels[i] = txt
		sgtx := gtx
		sgtx.Ops = &scratch
		sgtx.Constraints.Min = image.Point{}
		sgtx.Constraints.Max = image.Pt(totalW, h)
		lbl := components.Label(th, txt)
		lbl.TextSize = unit.Sp(12)
		lbl.MaxLines = 1
		if i == frame.ActiveTab {
			lbl.Font.Weight = font.SemiBold
		}
		d := lbl.Layout(sgtx, th)
		tw := d.Size.X + tabPadX*2
		tabWidths[i] = tw
		tabsTotalW += tw
	}

	// Record HeaderRight (always kept if it fits).
	var rightCall op.CallOp
	rightW, rightH := 0, 0
	if frame.HeaderRight != nil {
		m := op.Record(gtx.Ops)
		rgtx := gtx
		rgtx.Constraints.Min = image.Point{}
		rgtx.Constraints.Max = image.Pt(totalW, h)
		rd := frame.HeaderRight(rgtx, th)
		rightCall = m.Stop()
		rightW = max(0, rd.Size.X)
		rightH = max(0, rd.Size.Y)
	}

	// Budget remaining width for progressive-compression HeaderActions while
	// preserving tab legibility.
	minTabsReserve := min(tabsTotalW, max(gtx.Dp(unit.Dp(220)), totalW/2))
	rightBudget := max(0, totalW-minTabsReserve-padRight)
	availForActions := max(0, rightBudget-rightW)
	if rightW > 0 && availForActions > actionGap {
		availForActions -= actionGap
	} else if rightW > 0 {
		availForActions = 0
	}

	// Evaluate HeaderActions in priority order (lowest Priority number first),
	// keeping original declaration order when rendering.
	type measuredAction struct {
		idx  int
		w    int
		h    int
		call op.CallOp
	}
	order := sortedActionIndices(frame.HeaderActions)
	selected := make([]bool, len(frame.HeaderActions))
	recorded := make([]measuredAction, len(frame.HeaderActions))
	usedActionsW := 0
	selectedCount := 0
	for _, idx := range order {
		act := frame.HeaderActions[idx]
		if act.Widget == nil {
			continue
		}
		if act.MinWidthDp > 0 && windowWidthDp < act.MinWidthDp {
			continue
		}
		gap := 0
		if selectedCount > 0 {
			gap = actionGap
		}
		rem := availForActions - usedActionsW - gap
		if rem <= 0 {
			continue
		}
		m := op.Record(gtx.Ops)
		agtx := gtx
		agtx.Constraints.Min = image.Point{}
		agtx.Constraints.Max = image.Pt(rem, h)
		ad := act.Widget(agtx, th)
		call := m.Stop()
		if ad.Size.X <= 0 || ad.Size.X > rem {
			continue
		}
		selected[idx] = true
		recorded[idx] = measuredAction{idx: idx, w: ad.Size.X, h: ad.Size.Y, call: call}
		usedActionsW += gap + ad.Size.X
		selectedCount++
	}

	// Compute total right-side cluster width and exact left-side tab budget.
	rightClusterW := rightW
	if selectedCount > 0 {
		if rightW > 0 {
			rightClusterW += actionGap
		}
		rightClusterW += usedActionsW
	}
	if rightClusterW > 0 {
		rightClusterW += padRight
	}
	tabsMaxW := max(0, totalW-rightClusterW)

	// Window tabs around active tab if tabs exceed tabsMaxW, reserving room for
	// the "..." overflow trigger button when tabs clip horizontally.
	overflowBtnW := gtx.Dp(components.TabOverflowButtonWidthDp)
	hasOverflow := tabsTotalW > tabsMaxW && tabsMaxW > overflowBtnW
	tabAreaW := tabsMaxW
	if hasOverflow {
		tabAreaW = max(0, tabsMaxW-overflowBtnW)
	}
	startIdx, endIdx := visibleTabWindow(tabWidths, frame.ActiveTab, tabAreaW)
	hasOverflow = hasOverflow && (startIdx > 0 || endIdx < len(frame.Tabs))
	s.tabOverflowActive = hasOverflow
	s.tabOverflowItems = nil
	if !hasOverflow {
		s.tabOverflow.Close()
	}

	// Render tabs inside a centered 34dp floating liquid-glass capsule switcher
	// pinned at Y = 10dp (matching FloatingOverlay == true pixel-for-pixel).
	curX := 0
	if tabsMaxW > 0 && startIdx < endIdx {
		visW := 0
		for i := startIdx; i < endIdx; i++ {
			visW += tabWidths[i]
		}
		capPadX := gtx.Dp(unit.Dp(4))
		wantCapH := gtx.Dp(unit.Dp(34))
		capH := min(wantCapH, h)
		capY := gtx.Dp(unit.Dp(10))
		if capY+capH > h {
			capY = max(0, (h-capH)/2)
		}
		capW := min(visW+capPadX*2, tabAreaW)
		padLeft := gtx.Dp(unit.Dp(8))
		capX := (totalW - capW) / 2
		maxCapX := max(0, tabAreaW-capW)
		if capX > maxCapX {
			capX = maxCapX
		}
		if capX < padLeft && padLeft <= maxCapX {
			capX = padLeft
		}
		if capX < 0 {
			capX = 0
		}

		cl := clip.Rect{Max: image.Pt(tabAreaW, h)}.Push(gtx.Ops)
		capOff := op.Offset(image.Pt(capX, capY)).Push(gtx.Ops)
		cgtx := gtx
		cgtx.Constraints = layout.Exact(image.Pt(capW, capH))
		components.GlassSurface(cgtx, th, components.GlassOpts{
			Radius:   th.RadiusPill,
			Clear:    true,
			NoShadow: true,
		}, func(gtx layout.Context) layout.Dimensions {
			innerW := max(0, capW-capPadX*2)
			pillPadY := gtx.Dp(unit.Dp(4))
			pillH := max(1, capH-pillPadY*2)
			pillRad := min(gtx.Dp(th.RadiusPill), pillH/2)

			visCount := endIdx - startIdx
			visOffsets := make([]int, visCount)
			visWidths := make([]int, visCount)
			usedX := 0
			activeVis := -1
			for j := 0; j < visCount; j++ {
				idx := startIdx + j
				tw := min(tabWidths[idx], max(0, innerW-usedX))
				visOffsets[j] = capPadX + usedX
				visWidths[j] = tw
				if idx == frame.ActiveTab {
					activeVis = j
				}
				usedX += tw
			}
			if activeVis >= 0 {
				ax, aw := s.updateTabAnim(gtx, frame.ActiveTab, startIdx, visOffsets, visWidths)
				if aw > 0 {
					aRect := image.Rect(ax, pillPadY, ax+aw, pillPadY+pillH)
					aRR := clip.UniformRRect(aRect, pillRad)
					paint.FillShape(gtx.Ops, th.Pal.BgActive, aRR.Op(gtx.Ops))
					topEdge := clip.Rect{Min: image.Pt(aRect.Min.X, aRect.Min.Y), Max: image.Pt(aRect.Max.X, aRect.Min.Y+max(2, aRect.Dy()/3))}.Push(gtx.Ops)
					paint.FillShape(gtx.Ops, th.Pal.GlassRimTop, clip.Stroke{Path: aRR.Path(gtx.Ops), Width: 1}.Op())
					topEdge.Pop()
					botEdge := clip.Rect{Min: image.Pt(aRect.Min.X, aRect.Max.Y-max(2, aRect.Dy()/4)), Max: aRect.Max}.Push(gtx.Ops)
					paint.FillShape(gtx.Ops, th.Pal.GlassInnerHighlight, clip.Stroke{Path: aRR.Path(gtx.Ops), Width: 1}.Op())
					botEdge.Pop()
				}
			}

			for j := 0; j < visCount; j++ {
				i := startIdx + j
				tw := visWidths[j]
				if tw <= 0 {
					break
				}
				tab := frame.Tabs[i]
				clk := &s.tabClicks[i]
				if !tab.Disabled {
					for clk.Clicked(gtx) {
						if frame.OnSelectTab != nil {
							frame.OnSelectTab(i)
						}
					}
				}
				isActive := i == frame.ActiveTab
				off := op.Offset(image.Pt(visOffsets[j], 0)).Push(gtx.Ops)
				tgtx := gtx
				tgtx.Constraints = layout.Exact(image.Pt(tw, capH))
				drawTab := func(gtx layout.Context) layout.Dimensions {
					hovered := false
					if !tab.Disabled {
						hovered = updateHover(gtx, clk, &s.tabHovered[i])
					}
					if !isActive && hovered {
						pillRect := image.Rect(0, pillPadY, tw, pillPadY+pillH)
						rr := clip.UniformRRect(pillRect, pillRad)
						paint.FillShape(gtx.Ops, th.Pal.BgHover, rr.Op(gtx.Ops))
					}
					if !tab.Disabled {
						addPointerCursor(gtx, image.Rect(0, 0, tw, capH))
					}
					igtx := gtx
					igtx.Constraints.Min = image.Point{}
					igtx.Constraints.Max = image.Pt(tw, capH)
					layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
						lbl := components.Label(th, tabLabels[i])
						lbl.TextSize = unit.Sp(12)
						lbl.MaxLines = 1
						switch {
						case tab.Disabled:
							lbl.Color = th.Pal.TextMuted
						case isActive:
							lbl.Font.Weight = font.SemiBold
							lbl.Color = th.Pal.TextPrimary
						case hovered:
							lbl.Color = th.Pal.TextPrimary
						default:
							lbl.Color = th.Pal.TextSecondary
						}
						return components.CenteredText(gtx, th, capH, layout.Center, lbl)
					})
					return layout.Dimensions{Size: image.Pt(tw, capH)}
				}
				if tab.Disabled {
					drawTab(tgtx)
				} else {
					clk.Layout(tgtx, drawTab)
				}
				off.Pop()
			}
			return layout.Dimensions{Size: image.Pt(capW, capH)}
		})
		capOff.Pop()
		cl.Pop()
		curX = capX + capW
	}

	if hasOverflow {
		btnX := min(curX, max(0, tabsMaxW-overflowBtnW))
		s.tabOverflowAnchor = btnX
		off := op.Offset(image.Pt(btnX, 0)).Push(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints = layout.Exact(image.Pt(overflowBtnW, h))
		components.LayoutTabOverflowButton(bgtx, th, &s.tabOverflow, h)
		off.Pop()

		disabled := make([]bool, len(frame.Tabs))
		for i, tab := range frame.Tabs {
			disabled[i] = tab.Disabled
		}
		s.tabOverflowItems = components.BuildTabOverflowItems(
			&s.tabOverflow, tabLabels, frame.ActiveTab, startIdx, endIdx, disabled, frame.OnSelectTab,
		)
	}

	// Render right-aligned HeaderActions (in declaration order) + HeaderRight.
	if rightClusterW > 0 {
		startX := max(tabsMaxW, totalW-rightClusterW)
		cl := clip.Rect{Min: image.Pt(startX, 0), Max: image.Pt(totalW, h)}.Push(gtx.Ops)
		curX := startX
		first := true
		for i := range frame.HeaderActions {
			if !selected[i] {
				continue
			}
			if !first {
				curX += actionGap
			}
			first = false
			rec := recorded[i]
			offY := max(0, (h-rec.h)/2)
			off := op.Offset(image.Pt(curX, offY)).Push(gtx.Ops)
			rec.call.Add(gtx.Ops)
			off.Pop()
			curX += rec.w
		}
		if rightW > 0 {
			if !first {
				curX += actionGap
			}
			offY := max(0, (h-rightH)/2)
			off := op.Offset(image.Pt(curX, offY)).Push(gtx.Ops)
			rightCall.Add(gtx.Ops)
			off.Pop()
		}
		cl.Pop()
	}

	return layout.Dimensions{Size: image.Pt(totalW, h)}
}

func (s *Shell) updateTabAnim(gtx layout.Context, activeIdx, startIdx int, visOffsets, visWidths []int) (int, int) {
	const animDur = 160 * time.Millisecond
	if !s.tabAnimInit {
		s.tabAnimFromIdx = activeIdx
		s.tabAnimToIdx = activeIdx
		s.tabAnimInit = true
	}
	if activeIdx != s.tabAnimToIdx {
		if !gtx.Now.IsZero() {
			s.tabAnimFromIdx = s.tabAnimToIdx
			s.tabAnimToIdx = activeIdx
			s.tabAnimStart = gtx.Now
		} else {
			s.tabAnimFromIdx = activeIdx
			s.tabAnimToIdx = activeIdx
		}
	}
	toJ := activeIdx - startIdx
	if toJ < 0 || toJ >= len(visOffsets) {
		return 0, 0
	}
	toX, toW := visOffsets[toJ], visWidths[toJ]
	if s.tabAnimFromIdx == s.tabAnimToIdx || gtx.Now.IsZero() {
		return toX, toW
	}
	fromJ := s.tabAnimFromIdx - startIdx
	if fromJ < 0 || fromJ >= len(visOffsets) {
		s.tabAnimFromIdx = s.tabAnimToIdx
		return toX, toW
	}
	elapsed := gtx.Now.Sub(s.tabAnimStart)
	if elapsed <= 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
		return visOffsets[fromJ], visWidths[fromJ]
	}
	if elapsed >= animDur {
		s.tabAnimFromIdx = s.tabAnimToIdx
		return toX, toW
	}
	t := float64(elapsed) / float64(animDur)
	inv := 1.0 - t
	ease := 1.0 - inv*inv*inv // easeOutCubic
	fromX, fromW := visOffsets[fromJ], visWidths[fromJ]
	curX := int(math.Round(float64(fromX) + (float64(toX)-float64(fromX))*ease))
	curW := int(math.Round(float64(fromW) + (float64(toW)-float64(fromW))*ease))
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
	return curX, curW
}

func (s *Shell) ensureTabState(n int) {
	if len(s.tabClicks) < n {
		grown := make([]widget.Clickable, n)
		copy(grown, s.tabClicks)
		s.tabClicks = grown
	}
	if len(s.tabHovered) < n {
		grown := make([]bool, n)
		copy(grown, s.tabHovered)
		s.tabHovered = grown
	}
}

func sortedActionIndices(actions []HeaderActionSpec) []int {
	order := make([]int, len(actions))
	for i := range actions {
		order[i] = i
	}
	// Stable insertion sort by Priority ascending (typically <= 8 actions).
	for i := 1; i < len(order); i++ {
		cur := order[i]
		j := i - 1
		for j >= 0 && actions[order[j]].Priority > actions[cur].Priority {
			order[j+1] = order[j]
			j--
		}
		order[j+1] = cur
	}
	return order
}

func visibleTabWindow(tabWidths []int, activeIdx, maxW int) (int, int) {
	n := len(tabWidths)
	if n == 0 || maxW <= 0 {
		return 0, 0
	}
	sumW := 0
	for _, tw := range tabWidths {
		sumW += tw
	}
	if sumW <= maxW {
		return 0, n
	}
	if activeIdx < 0 || activeIdx >= n {
		activeIdx = 0
	}
	startIdx := activeIdx
	endIdx := activeIdx + 1
	used := tabWidths[activeIdx]
	for {
		progressed := false
		if endIdx < n && used+tabWidths[endIdx] <= maxW {
			used += tabWidths[endIdx]
			endIdx++
			progressed = true
		}
		if startIdx > 0 && used+tabWidths[startIdx-1] <= maxW {
			startIdx--
			used += tabWidths[startIdx]
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return startIdx, endIdx
}

func updateHover(gtx layout.Context, clk *widget.Clickable, prev *bool) bool {
	if clk == nil {
		return false
	}
	clk.Update(gtx)
	hovered := clk.Hovered()
	if prev != nil && *prev != hovered {
		*prev = hovered
		gtx.Execute(op.InvalidateCmd{})
	}
	return hovered
}

func addPointerCursor(gtx layout.Context, rect image.Rectangle) {
	if rect.Empty() {
		return
	}
	st := clip.Rect(rect).Push(gtx.Ops)
	pointer.CursorPointer.Add(gtx.Ops)
	st.Pop()
}

func pxToDp(gtx layout.Context, px int) int {
	scale := gtx.Metric.PxPerDp
	if scale <= 0 {
		return px
	}
	return int(float32(px) / scale)
}
