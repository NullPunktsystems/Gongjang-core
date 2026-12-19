package workbench_test

import (
	"image"
	"reflect"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/workbench"
)

func newTestContext(ops *op.Ops, router *input.Router, w, h int) layout.Context {
	return layout.Context{
		Ops:    ops,
		Source: router.Source(),
		Metric: unit.Metric{
			PxPerDp: 1,
			PxPerSp: 1,
		},
		Constraints: layout.Exact(image.Pt(w, h)),
	}
}

func noopSlot(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func TestMenuBarToggleHoverSwitchAndDismiss(t *testing.T) {
	t.Parallel()

	th := theme.New()
	sh := workbench.New(workbench.ShellConfig{})
	var router input.Router
	var ops op.Ops

	actionHits := 0
	disabledHits := 0
	menus := []workbench.MenuSpec{
		{
			Label: "File",
			Items: []workbench.MenuItemSpec{
				{Label: "New Project", Shortcut: "Ctrl+N", OnClick: func() { actionHits++ }},
				{Separator: true},
				{Label: "Disabled Entry", Disabled: true, OnClick: func() { disabledHits++ }},
			},
		},
		{
			Label: "Edit",
			Items: []workbench.MenuItemSpec{
				{Label: "Undo", Shortcut: "Ctrl+Z"},
			},
		},
		{
			Label: "View",
			Items: []workbench.MenuItemSpec{
				{Label: "Show Grid", Checked: true},
			},
		},
	}

	render := func() {
		ops.Reset()
		gtx := newTestContext(&ops, &router, 800, 600)
		sh.Layout(gtx, th, workbench.Frame{
			Menus:  menus,
			Center: noopSlot,
		})
		router.Frame(&ops)
	}

	ts := time.Millisecond
	clickAt := func(x, y float32) {
		ts += 10 * time.Millisecond
		router.Queue(
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, y), Time: ts},
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y), Time: ts + time.Millisecond},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Buttons: 0, Position: f32.Pt(x, y), Time: ts + 2*time.Millisecond},
		)
		render()
	}
	moveTo := func(x, y float32) {
		ts += 10 * time.Millisecond
		router.Queue(
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, y), Time: ts},
		)
		render()
	}

	// Initial frame registers hit areas.
	render()
	if sh.OpenMenu() != -1 {
		t.Fatalf("initial OpenMenu = %d, want -1", sh.OpenMenu())
	}

	// 1-click opens File menu.
	clickAt(18, 12)
	if sh.OpenMenu() != 0 {
		t.Fatalf("after clicking File, OpenMenu = %d, want 0", sh.OpenMenu())
	}
	if !sh.LastMetrics().MenuDropdownOpen {
		t.Fatalf("expected MenuDropdownOpen=true after clicking File")
	}

	// Hover over adjacent Edit menu switches immediately without clicking.
	moveTo(60, 12)
	if sh.OpenMenu() != 1 {
		t.Fatalf("after hovering Edit, OpenMenu = %d, want 1", sh.OpenMenu())
	}

	// Hover over View menu switches immediately.
	moveTo(108, 12)
	if sh.OpenMenu() != 2 {
		t.Fatalf("after hovering View, OpenMenu = %d, want 2", sh.OpenMenu())
	}

	// Outside click below menu bar dismisses via MenuDismissBackdrop.
	clickAt(500, 300)
	if sh.OpenMenu() != -1 {
		t.Fatalf("after outside click, OpenMenu = %d, want -1", sh.OpenMenu())
	}

	// 1-click reopens File, then 1-click same menu toggles closed.
	clickAt(18, 12)
	if sh.OpenMenu() != 0 {
		t.Fatalf("expected File to reopen, got %d", sh.OpenMenu())
	}
	clickAt(18, 12)
	if sh.OpenMenu() != -1 {
		t.Fatalf("expected second click on File to close, got %d", sh.OpenMenu())
	}

	// Open File again and dismiss via Escape key.
	clickAt(18, 12)
	if sh.OpenMenu() != 0 {
		t.Fatalf("expected File open before Escape, got %d", sh.OpenMenu())
	}
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	render()
	if sh.OpenMenu() != -1 {
		t.Fatalf("expected Escape to dismiss menu, got %d", sh.OpenMenu())
	}

	// Open File and click first item -> fires OnClick and closes menu.
	clickAt(18, 12)
	clickAt(40, 40)
	if actionHits != 1 {
		t.Fatalf("expected menu item OnClick to fire once, got %d", actionHits)
	}
	if sh.OpenMenu() != -1 {
		t.Fatalf("expected clicking menu item to close menu, got %d", sh.OpenMenu())
	}
	if disabledHits != 0 {
		t.Fatalf("disabled menu item should never fire, got %d", disabledHits)
	}
}

func TestDockSplitterDragClampingAndCollapseMemory(t *testing.T) {
	t.Parallel()

	th := theme.New()
	sh := workbench.New(workbench.ShellConfig{
		Left:              workbench.DockSpec{DefaultDp: 240, MinDp: 160, MaxDp: 360, Open: true},
		Right:             workbench.DockSpec{DefaultDp: 260, MinDp: 180, MaxDp: 380, Open: true},
		Bottom:            workbench.DockSpec{DefaultDp: 180, MinDp: 100, MaxDp: 320, Open: true},
		MinCenterWidthDp:  320,
		MinCenterHeightDp: 180,
	})

	var router input.Router
	var ops op.Ops

	render := func(w, h int) workbench.LayoutMetrics {
		ops.Reset()
		gtx := newTestContext(&ops, &router, w, h)
		sh.Layout(gtx, th, workbench.Frame{
			Left:   noopSlot,
			Right:  noopSlot,
			Bottom: noopSlot,
			Center: noopSlot,
		})
		router.Frame(&ops)
		return sh.LastMetrics()
	}

	// Frame 1 at 1280x800 registers splitters.
	m := render(1280, 800)
	if m.LeftDock.Dx() != 240 || m.RightDock.Dx() != 260 || m.BottomDock.Dy() != 180 {
		t.Fatalf("initial dock sizes = left:%d right:%d bottom:%d, want 240/260/180",
			m.LeftDock.Dx(), m.RightDock.Dx(), m.BottomDock.Dy())
	}

	// Drag Left splitter right by +400px (should clamp to MaxDp=360).
	leftSplitX := float32(m.LeftDock.Max.X + 2)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(leftSplitX, 200)},
	)
	render(1280, 800)
	router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(leftSplitX+400, 200)},
	)
	render(1280, 800)
	router.Queue(
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(leftSplitX+400, 200)},
	)
	m = render(1280, 800)
	if sh.LeftWidthDp() != 360 || m.LeftDock.Dx() != 360 {
		t.Fatalf("left dock after +400px drag = dp:%d px:%d, want 360", sh.LeftWidthDp(), m.LeftDock.Dx())
	}

	// Drag Left splitter left by -500px (should clamp to MinDp=160).
	leftSplitX = float32(m.LeftDock.Max.X + 2)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(leftSplitX, 200)},
	)
	render(1280, 800)
	router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(leftSplitX-500, 200)},
	)
	render(1280, 800)
	router.Queue(
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(leftSplitX-500, 200)},
	)
	m = render(1280, 800)
	if sh.LeftWidthDp() != 160 || m.LeftDock.Dx() != 160 {
		t.Fatalf("left dock after -500px drag = dp:%d px:%d, want 160", sh.LeftWidthDp(), m.LeftDock.Dx())
	}

	// Drag Right splitter left by -60px (should grow right dock from 260 -> 320).
	rightSplitX := float32(m.RightDock.Min.X - 3)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(rightSplitX, 200)},
	)
	render(1280, 800)
	router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(rightSplitX-60, 200)},
	)
	render(1280, 800)
	router.Queue(
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(rightSplitX-60, 200)},
	)
	m = render(1280, 800)
	if sh.RightWidthDp() != 320 || m.RightDock.Dx() != 320 {
		t.Fatalf("right dock after -60px drag = dp:%d px:%d, want 320", sh.RightWidthDp(), m.RightDock.Dx())
	}

	// Drag Bottom splitter up by -70px (should grow bottom dock from 180 -> 250).
	botSplitY := float32(m.BottomDock.Min.Y - 3)
	botSplitX := float32(m.Center.Min.X + 40)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(botSplitX, botSplitY)},
	)
	render(1280, 800)
	router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(botSplitX, botSplitY-70)},
	)
	render(1280, 800)
	router.Queue(
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(botSplitX, botSplitY-70)},
	)
	m = render(1280, 800)
	if sh.BottomHeightDp() != 250 || m.BottomDock.Dy() != 250 {
		t.Fatalf("bottom dock after -70px drag = dp:%d px:%d, want 250", sh.BottomHeightDp(), m.BottomDock.Dy())
	}

	// Collapse/expand remembers last expanded size.
	sh.SetLeftWidthDp(275)
	sh.ToggleLeft()
	m = render(1280, 800)
	if sh.LeftOpen() || !m.LeftDock.Empty() {
		t.Fatalf("expected collapsed left dock, open=%v rect=%v", sh.LeftOpen(), m.LeftDock)
	}
	sh.ToggleLeft()
	m = render(1280, 800)
	if !sh.LeftOpen() || m.LeftDock.Dx() != 275 {
		t.Fatalf("expected restored left dock width 275, open=%v rect=%v", sh.LeftOpen(), m.LeftDock)
	}

	// Narrow window center-preservation clamp (e.g., 640x400 with large desired docks).
	sh.SetLeftWidthDp(360)
	sh.SetRightWidthDp(380)
	sh.SetBottomHeightDp(320)
	m = render(640, 400)
	if m.Center.Dx() < 320 {
		t.Fatalf("narrow window crushed center width: got %d, want >= 320", m.Center.Dx())
	}
	if m.Center.Dy() < 180 {
		t.Fatalf("narrow window crushed center height: got %d, want >= 180", m.Center.Dy())
	}

	// Nil callback hides dock automatically even when Open=true.
	ops.Reset()
	gtx := newTestContext(&ops, &router, 1280, 800)
	sh.Layout(gtx, th, workbench.Frame{Center: noopSlot})
	m = sh.LastMetrics()
	if !m.LeftDock.Empty() || !m.RightDock.Empty() || !m.BottomDock.Empty() {
		t.Fatalf("nil dock callbacks should hide docks, got left=%v right=%v bottom=%v",
			m.LeftDock, m.RightDock, m.BottomDock)
	}
	if m.Center.Dx() != 1280 {
		t.Fatalf("center width with all nil docks = %d, want 1280", m.Center.Dx())
	}
}

func TestResponsiveStatusBarShorteningAndDropping(t *testing.T) {
	t.Parallel()

	items := []workbench.StatusItem{
		{Label: "SOLVER: READY", ShortLabel: "READY", Priority: 0},
		{Label: "MESH: 124,800 CELLS", ShortLabel: "124.8K", Priority: 1},
		{Label: "BUILD: RELEASE", ShortLabel: "REL", Priority: 2},
		{Label: "GPU: VULKAN 4X MSAA", ShortLabel: "VK 4X", Priority: 0, MinWidthDp: 1200, AlignRight: true},
		{Label: "UNITS: SI (M, KG, S)", ShortLabel: "SI", Priority: 0, AlignRight: true},
	}

	texts := func(w int) []string {
		res := workbench.ResolveStatusItems(items, w)
		out := make([]string, len(res))
		for i, r := range res {
			out[i] = r.Text
		}
		return out
	}

	got1920 := texts(1920)
	want1920 := []string{
		"SOLVER: READY",
		"MESH: 124,800 CELLS",
		"BUILD: RELEASE",
		"GPU: VULKAN 4X MSAA",
		"UNITS: SI (M, KG, S)",
	}
	if !reflect.DeepEqual(got1920, want1920) {
		t.Fatalf("1920px status items = %v, want %v", got1920, want1920)
	}

	got1280 := texts(1280)
	want1280 := []string{
		"READY",
		"124.8K",
		"VK 4X",
		"SI",
	}
	if !reflect.DeepEqual(got1280, want1280) {
		t.Fatalf("1280px status items = %v, want %v", got1280, want1280)
	}

	got1024 := texts(1024)
	want1024 := []string{
		"READY",
		"SI",
	}
	if !reflect.DeepEqual(got1024, want1024) {
		t.Fatalf("1024px status items = %v, want %v", got1024, want1024)
	}
}

func TestModalZOrderGatingAndMenuAutoClose(t *testing.T) {
	t.Parallel()

	th := theme.New()
	sh := workbench.New(workbench.ShellConfig{})
	var router input.Router
	var ops op.Ops

	menus := []workbench.MenuSpec{
		{
			Label: "File",
			Items: []workbench.MenuItemSpec{{Label: "Open"}},
		},
	}

	// Open a menu first while no modal is active.
	sh.SetOpenMenu(0)
	popoverCalls := 0
	modalCalls := 0

	ops.Reset()
	gtx := newTestContext(&ops, &router, 1280, 800)
	sh.Layout(gtx, th, workbench.Frame{
		Menus:   menus,
		Center:  noopSlot,
		Popover: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions { popoverCalls++; return layout.Dimensions{} },
	})
	router.Frame(&ops)

	if sh.IsModalOpen() {
		t.Fatalf("IsModalOpen should be false without modal")
	}
	if !sh.LastMetrics().MenuDropdownOpen || !sh.LastMetrics().PopoverRendered {
		t.Fatalf("expected dropdown and popover rendered without modal: %+v", sh.LastMetrics())
	}
	if !reflect.DeepEqual(sh.LastMetrics().LayerOrder, []string{"workspace", "overlay"}) {
		t.Fatalf("layer order without modal = %v, want [workspace overlay]", sh.LastMetrics().LayerOrder)
	}

	// Now activate a modal while menu was open: menu must auto-close,
	// dropdown & popover must be suppressed, and modal renders strictly on top.
	popoverCallsBefore := popoverCalls
	ops.Reset()
	gtx = newTestContext(&ops, &router, 1280, 800)
	sh.Layout(gtx, th, workbench.Frame{
		Menus:   menus,
		Center:  noopSlot,
		Popover: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions { popoverCalls++; return layout.Dimensions{} },
		Modal:   func(gtx layout.Context, _ *theme.Theme) layout.Dimensions { modalCalls++; return layout.Dimensions{Size: gtx.Constraints.Max} },
	})
	router.Frame(&ops)

	if !sh.IsModalOpen() {
		t.Fatalf("IsModalOpen should be true when Modal is non-nil")
	}
	if sh.OpenMenu() != -1 {
		t.Fatalf("OpenMenu should auto-close to -1 when modal opens, got %d", sh.OpenMenu())
	}
	if sh.LastMetrics().MenuDropdownOpen {
		t.Fatalf("MenuDropdownOpen must be false when modal is active")
	}
	if popoverCalls != popoverCallsBefore {
		t.Fatalf("popover should be suppressed while modal is active")
	}
	if modalCalls != 1 {
		t.Fatalf("expected modal to render once, got %d", modalCalls)
	}
	if !reflect.DeepEqual(sh.LastMetrics().LayerOrder, []string{"workspace", "modal"}) {
		t.Fatalf("layer order with modal = %v, want [workspace modal]", sh.LastMetrics().LayerOrder)
	}

	// Closing modal clears IsModalOpen().
	ops.Reset()
	gtx = newTestContext(&ops, &router, 1280, 800)
	sh.Layout(gtx, th, workbench.Frame{
		Menus:  menus,
		Center: noopSlot,
	})
	router.Frame(&ops)
	if sh.IsModalOpen() {
		t.Fatalf("IsModalOpen should return to false after modal closes")
	}
}

func TestWorkbenchSmokeDarkAndDaylightViewports(t *testing.T) {
	t.Parallel()

	sizes := []image.Point{
		image.Pt(1024, 700),
		image.Pt(1280, 800),
		image.Pt(1920, 1080),
	}

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		sh := workbench.New(workbench.ShellConfig{
			Left:   workbench.DockSpec{DefaultDp: 240, MinDp: 160, MaxDp: 420, Open: true},
			Right:  workbench.DockSpec{DefaultDp: 280, MinDp: 180, MaxDp: 440, Open: true},
			Bottom: workbench.DockSpec{DefaultDp: 160, MinDp: 100, MaxDp: 320, Open: true},
		})
		var router input.Router
		var ops op.Ops
		var btn1, btn2, btn3 widget.Clickable

		frame := workbench.Frame{
			Menus: []workbench.MenuSpec{
				{Label: "File", Items: []workbench.MenuItemSpec{{Label: "New"}, {Label: "Save"}}},
				{Label: "Edit", Items: []workbench.MenuItemSpec{{Label: "Undo"}}},
				{Label: "View", Items: []workbench.MenuItemSpec{{Label: "Reset Layout"}}},
			},
			Tabs: []workbench.TabSpec{
				{ID: "design", Label: "Design Workspace", ShortLabel: "Design"},
				{ID: "analysis", Label: "Analysis Studio", ShortLabel: "Analysis"},
				{ID: "export", Label: "Documentation", ShortLabel: "Docs"},
			},
			ActiveTab: 0,
			HeaderActions: []workbench.HeaderActionSpec{
				{Priority: 2, MinWidthDp: 1200, Widget: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
					return components.Button(gtx, th, &btn1, "Secondary", components.ButtonSecondary, components.ButtonCompact, false, nil)
				}},
				{Priority: 0, Widget: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
					return components.Button(gtx, th, &btn2, "Run", components.ButtonPrimary, components.ButtonCompact, false, nil)
				}},
			},
			HeaderRight: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
				return components.Button(gtx, th, &btn3, "PRO", components.ButtonGhost, components.ButtonCompact, false, nil)
			},
			Left:   noopSlot,
			Right:  noopSlot,
			Bottom: noopSlot,
			Center: noopSlot,
			StatusItems: []workbench.StatusItem{
				{Label: "ENGINE: READY", ShortLabel: "READY", Priority: 0},
				{Label: "WARNINGS: 1", ShortLabel: "1 WARN", Priority: 1, Tone: components.ToneCaution},
				{Label: "UNITS: SI", ShortLabel: "SI", Priority: 0, AlignRight: true},
			},
		}

		for _, sz := range sizes {
			ops.Reset()
			gtx := newTestContext(&ops, &router, sz.X, sz.Y)
			dims := sh.Layout(gtx, th, frame)
			router.Frame(&ops)
			if dims.Size != sz {
				t.Fatalf("dark=%v size=%v: dims=%v, want %v", dark, sz, dims.Size, sz)
			}
			m := sh.LastMetrics()
			if m.Center.Dx() <= 0 || m.Center.Dy() <= 0 {
				t.Fatalf("dark=%v size=%v: invalid center rect %v", dark, sz, m.Center)
			}
			if m.MenuBar.Dy() != 26 || m.TabStrip.Dy() != 54 || m.StatusBar.Dy() != 24 {
				t.Fatalf("dark=%v size=%v: chrome heights menu=%d tab=%d status=%d, want 26/54/24",
					dark, sz, m.MenuBar.Dy(), m.TabStrip.Dy(), m.StatusBar.Dy())
			}
		}
	}
}

func TestHeaderRightVerticallyCenteredInTabStrip(t *testing.T) {
	t.Parallel()

	th := theme.New()
	sh := workbench.New(workbench.ShellConfig{})
	var router input.Router
	var ops op.Ops
	var pillClk widget.Clickable
	hits := 0

	render := func() {
		ops.Reset()
		gtx := newTestContext(&ops, &router, 800, 400)
		sh.Layout(gtx, th, workbench.Frame{
			Tabs: []workbench.TabSpec{{ID: "main", Label: "Workspace"}},
			HeaderRight: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
				return components.Button(gtx, th, &pillClk, "PRO", components.ButtonGhost, components.ButtonCompact, false, func() {
					hits++
				})
			},
			Center: noopSlot,
		})
		router.Frame(&ops)
	}

	ts := time.Millisecond
	clickAt := func(x, y float32) {
		ts += 10 * time.Millisecond
		router.Queue(
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, y), Time: ts},
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y), Time: ts + time.Millisecond},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Buttons: 0, Position: f32.Pt(x, y), Time: ts + 2*time.Millisecond},
		)
		render()
	}

	// Register hit area: 54dp tab strip, 22dp ButtonCompact centered at y = 16..38.
	render()

	// Clicking y=1 (top margin above centered 22dp pill) must miss.
	clickAt(780, 1)
	if hits != 0 {
		t.Fatalf("expected click at y=1 above centered HeaderRight to miss, got %d hits", hits)
	}

	// Clicking y=27 (vertical center of 54dp strip) must hit.
	clickAt(780, 27)
	if hits != 1 {
		t.Fatalf("expected click at y=27 in centered HeaderRight to hit once, got %d", hits)
	}
}
