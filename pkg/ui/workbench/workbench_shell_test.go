package workbench

import (
	"image"
	"image/color"
	"testing"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func testWorkbenchContext(w, h int) layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Constraints: layout.Exact(image.Pt(w, h)),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
}

func TestWorkbenchShellDockModeMemoryAndInsets(t *testing.T) {
	ws := NewWorkbenchShell(ShellConfig{
		Left:   DockSpec{DefaultDp: 240, MinDp: 160, MaxDp: 480, Open: true},
		Right:  DockSpec{DefaultDp: 280, MinDp: 180, MaxDp: 520, Open: true},
		Bottom: DockSpec{DefaultDp: 200, MinDp: 100, MaxDp: 460, Open: false},
	})
	ws.SetLeftDockModeDefaults(map[string]LeftDockModeSpec{
		"explorer": {DefaultDp: 240, NarrowDefaultDp: 210, NarrowBreakpointDp: 1080},
		"editor":   {DefaultDp: 310, NarrowDefaultDp: 280, NarrowBreakpointDp: 1280},
	})

	ws.SyncDocks("explorer", true, true, false, 1440)
	if got := ws.Shell().LeftWidthDp(); got != 240 {
		t.Fatalf("explorer LeftWidthDp = %d, want 240", got)
	}
	ws.Shell().SetLeftWidthDp(265)
	ws.SyncDocks("editor", true, true, false, 1440)
	if got := ws.Shell().LeftWidthDp(); got != 310 {
		t.Fatalf("editor LeftWidthDp = %d, want 310", got)
	}
	if got := ws.LeftDockModeWidthDp("explorer"); got != 265 {
		t.Fatalf("saved explorer width = %d, want 265", got)
	}
	ws.SyncDocks("explorer", true, false, true, 1440)
	if got := ws.Shell().LeftWidthDp(); got != 265 {
		t.Fatalf("restored explorer width = %d, want 265", got)
	}

	gtx := testWorkbenchContext(1600, 900)
	leftPx, rightPx := ws.FloatingOverlayInsets(gtx, FloatingInsetSpec{
		Enabled:       true,
		ShowToolRail:  true,
		LeftDockOpen:  true,
		RightDockOpen: true,
	})
	// margin(12) + rail(42) + gap(8) + leftDock(265) + gap(8) = 335
	if leftPx != 335 {
		t.Fatalf("leftInsetPx = %d, want 335", leftPx)
	}
	// margin(12) + rightDock(280) + gap(8) = 300
	if rightPx != 300 {
		t.Fatalf("rightInsetPx = %d, want 300", rightPx)
	}
}

func TestWorkbenchShellResolveWorkspacesAndMenus(t *testing.T) {
	ws := NewWorkbenchShell(ShellConfig{})
	defs := []schema.WorkspaceDef{
		{ID: "design", Label: "Design", SubTabs: []schema.SubTabDef{
			{ID: "cad", Label: "CAD"},
			{ID: "sim", Label: "Sim"},
		}},
		{ID: "report", Label: "Report"},
	}
	subMap := map[string]string{"design": "sim"}
	st := ws.ResolveWorkspaceTabs(defs, nil, 0, subMap)
	if st.ActiveLeafID != "sim" || st.ActiveSubIdx != 1 || len(st.Tabs) != 2 {
		t.Fatalf("unexpected resolved workspace state: %+v", st)
	}
	// Out-of-bounds activeTab clamps to 0.
	stClamp := ws.ResolveWorkspaceTabs(defs, nil, 99, subMap)
	if stClamp.ActiveTab != 0 {
		t.Fatalf("clamped ActiveTab = %d, want 0", stClamp.ActiveTab)
	}

	var dispatched string
	menus := BuildMenusFromSchema([]schema.MenuDef{
		{
			Label: "File",
			Items: []schema.MenuItemDef{
				{Label: "New", CommandID: "file_new", Shortcut: "Ctrl+N"},
				{Divider: true},
				{Label: "Grid", CommandID: "toggle_grid"},
			},
		},
	}, func(id string) bool { return id == "toggle_grid" }, func(id string) { dispatched = id })
	if len(menus) != 1 || len(menus[0].Items) != 3 {
		t.Fatalf("unexpected menus: %+v", menus)
	}
	if !menus[0].Items[1].Separator || !menus[0].Items[2].Checked {
		t.Fatalf("expected separator and checked state in menu items")
	}
	menus[0].Items[0].OnClick()
	if dispatched != "file_new" {
		t.Fatalf("dispatched = %q, want file_new", dispatched)
	}
}

func TestWorkbenchShellLayoutFullAndModals(t *testing.T) {
	th := theme.New()
	ws := NewWorkbenchShell(ShellConfig{
		Left:  DockSpec{DefaultDp: 220, Open: true},
		Right: DockSpec{DefaultDp: 240, Open: true},
	})
	gtx := testWorkbenchContext(1440, 900)

	actions := ws.BuildHeaderActions(1440, []HeaderActionItem{
		{Key: "exp", Label: "Explorer", ShortLabel: "Exp", CompactWidthDp: 1280, Priority: 0},
		{Key: "insp", Label: "Inspector", ShortLabel: "Insp", CompactWidthDp: 1280, Priority: 0},
	})
	if len(actions) != 2 {
		t.Fatalf("expected 2 header actions, got %d", len(actions))
	}

	// Render full layout with cached app icon, center workspace, and floating toolbar.
	iconFn := ws.CachedAppIcon(func() image.Image {
		img := image.NewRGBA(image.Rect(0, 0, 16, 16))
		img.SetRGBA(0, 0, color.RGBA{R: 255, G: 100, B: 20, A: 255})
		return img
	})
	wide := &dock.WorkspaceLayout{Root: &dock.Node{ID: "viewport"}}
	dims := ws.LayoutFull(gtx, th, Frame{
		AppIcon:       iconFn,
		Menus:         []MenuSpec{{Label: "File", WidthDp: 200}},
		Tabs:          []TabSpec{{ID: "cad", Label: "CAD"}},
		HeaderActions: actions,
		Center: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
			return ws.LayoutCenterWorkspace(gtx, th, CenterWorkspaceSpec{
				SubTabLabels: []string{"Model", "Inspect"},
				ActiveSubIdx: 0,
				WideLayout:   wide,
				LayoutNode: func(gtx layout.Context, _ *dock.Node) layout.Dimensions {
					return layout.Dimensions{Size: gtx.Constraints.Max}
				},
			})
		},
		TopRightSlot: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
			return ws.LayoutFloatingToolbar(gtx, th, []HeaderActionItem{
				{Key: "search", Label: "Ctrl+K"},
			})
		},
		StatusItems: []StatusItem{
			{Label: FormatPerfStatusLabel(8.2, 60.0), Priority: 0},
		},
	})
	if dims.Size != image.Pt(1440, 900) {
		t.Fatalf("LayoutFull size = %v, want (1440, 900)", dims.Size)
	}

	// Exercise FilePathModal, GlassModal, and HeaderPickerPopover.
	var fpModal FilePathModal
	fpModal.Open()
	fpModal.DeliverAsyncPath("/tmp/test_file.json")
	if !fpModal.IsOpen() {
		t.Fatalf("expected FilePathModal open")
	}
	_ = fpModal.Layout(gtx, th, FilePathModalSpec{
		Title:       "IMPORT FILE",
		Description: "Select a file path:",
		Placeholder: "/path/to/file.json",
		ApplyLabel:  "Import",
		OnBrowse:    func() {},
	})

	var gModal GlassModal
	gModal.Open()
	_ = gModal.Layout(gtx, th, "MODULES MANAGER", unit.Dp(720), unit.Dp(480), func(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	})

	var picker HeaderPickerPopover
	picker.Toggle()
	_ = picker.Layout(gtx, th, unit.Dp(56), 240, []HeaderPickerItem{
		{Label: "Preset A", Checked: true},
		{Label: "Preset B"},
	})

	if FormatPerfStatusLabel(16.6, 60.0) != "16.6 ms · 60 fps" {
		t.Fatalf("unexpected perf label: %q", FormatPerfStatusLabel(16.6, 60.0))
	}
	if FormatPerfStatusLabel(0, 0) != "Idle" {
		t.Fatalf("expected Idle label")
	}
}
