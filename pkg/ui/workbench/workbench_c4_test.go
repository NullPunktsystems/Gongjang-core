package workbench

import (
	"image"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestWorkbenchKeyboardMenuNavAndSubmenu(t *testing.T) {
	t.Parallel()

	th := theme.New()
	sh := New(ShellConfig{})
	subTriggered := false
	editTriggered := false

	frame := Frame{
		Menus: []MenuSpec{
			{
				Label: "File",
				Items: []MenuItemSpec{
					{Label: "SECTION", IsHeader: true},
					{Label: "Export", Submenu: []MenuItemSpec{
						{Label: "STEP AP242", OnClick: func() { subTriggered = true }},
					}},
					{Separator: true},
					{Label: "Disabled", Disabled: true},
					{Label: "Close"},
				},
			},
			{
				Label: "Edit",
				Items: []MenuItemSpec{
					{Label: "Undo", OnClick: func() { editTriggered = true }},
				},
			},
		},
		Center: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
	}

	var r input.Router
	step := func(evs ...event.Event) {
		for _, e := range evs {
			r.Queue(e)
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 720)),
		}
		sh.Layout(gtx, th, frame)
		r.Frame(&ops)
	}

	step()
	// Alt opens menu 0 (File) and focuses first selectable item ("Export").
	step(key.Event{Name: key.NameAlt, State: key.Press})
	if sh.OpenMenu() != 0 {
		t.Fatalf("Alt press should open menu 0, got %d", sh.OpenMenu())
	}

	// RightArrow opens "Export" submenu.
	step(key.Event{Name: key.NameRightArrow, State: key.Press})
	if sh.menuDropState.OpenSubmenuIdx != 1 {
		t.Fatalf("RightArrow on submenu item should open submenu, got %d", sh.menuDropState.OpenSubmenuIdx)
	}

	// Esc closes submenu first, keeping menu 0 open.
	step(key.Event{Name: key.NameEscape, State: key.Press})
	if sh.OpenMenu() != 0 || sh.menuDropState.OpenSubmenuIdx != -1 {
		t.Fatalf("Esc with submenu open must close submenu only: openMenu=%d sub=%d", sh.OpenMenu(), sh.menuDropState.OpenSubmenuIdx)
	}

	// Reopen submenu and press Enter to execute "STEP AP242".
	step(key.Event{Name: key.NameRightArrow, State: key.Press})
	step(key.Event{Name: key.NameReturn, State: key.Press})
	if !subTriggered || sh.OpenMenu() != -1 {
		t.Fatalf("Enter on submenu leaf must execute and close menu: subTriggered=%v openMenu=%d", subTriggered, sh.OpenMenu())
	}

	// Open File menu, move down to Close (no submenu), RightArrow switches to Edit menu, Enter executes Undo.
	sh.SetOpenMenu(0)
	step()
	step(key.Event{Name: key.NameDownArrow, State: key.Press}) // Export (idx 1)
	step(key.Event{Name: key.NameDownArrow, State: key.Press}) // Close (idx 4)
	step(key.Event{Name: key.NameRightArrow, State: key.Press})
	if sh.OpenMenu() != 1 {
		t.Fatalf("RightArrow on non-submenu item must switch to Edit menu (1), got %d", sh.OpenMenu())
	}
	step(key.Event{Name: key.NameEnter, State: key.Press})
	if !editTriggered || sh.OpenMenu() != -1 {
		t.Fatalf("Enter on Edit->Undo must execute and close menu: editTriggered=%v openMenu=%d", editTriggered, sh.OpenMenu())
	}
}

func TestWorkbenchSplitterDoubleClickResetAndTabOverflow(t *testing.T) {
	t.Parallel()

	th := theme.New()
	sh := New(ShellConfig{
		Left:   DockSpec{DefaultDp: 240, MinDp: 160, MaxDp: 420, Open: true},
		Right:  DockSpec{DefaultDp: 280, MinDp: 180, MaxDp: 480, Open: true},
		Bottom: DockSpec{DefaultDp: 180, MinDp: 100, MaxDp: 360, Open: true},
	})
	sh.SetLeftWidthDp(340)

	activeTab := 0
	tabs := []TabSpec{
		{ID: "cad", Label: "CAD Studio"},
		{ID: "aero", Label: "Aerodynamics"},
		{ID: "prop", Label: "Propulsion"},
		{ID: "struct", Label: "Structures"},
		{ID: "flight", Label: "Flight Control"},
		{ID: "stealth", Label: "Observables"},
		{ID: "export", Label: "Blueprints"},
	}
	frame := Frame{
		Tabs:        tabs,
		ActiveTab:   activeTab,
		OnSelectTab: func(idx int) { activeTab = idx },
		Left:        func(gtx layout.Context, _ *theme.Theme) layout.Dimensions { return layout.Dimensions{Size: gtx.Constraints.Max} },
		Center:      func(gtx layout.Context, _ *theme.Theme) layout.Dimensions { return layout.Dimensions{Size: gtx.Constraints.Max} },
		Right:       func(gtx layout.Context, _ *theme.Theme) layout.Dimensions { return layout.Dimensions{Size: gtx.Constraints.Max} },
		Bottom:      func(gtx layout.Context, _ *theme.Theme) layout.Dimensions { return layout.Dimensions{Size: gtx.Constraints.Max} },
	}

	var r input.Router
	step := func(sz image.Point, evs ...event.Event) {
		for _, e := range evs {
			r.Queue(e)
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
		}
		frame.ActiveTab = activeTab
		sh.Layout(gtx, th, frame)
		r.Frame(&ops)
	}

	// Double-click left splitter -> resets LeftWidthDp from 340 back to DefaultDp (240).
	step(image.Pt(1280, 720))
	m := sh.LastMetrics()
	splitPt := f32.Pt(float32(m.LeftDock.Max.X+3), float32(m.LeftDock.Min.Y+40))
	step(image.Pt(1280, 720),
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: splitPt, Time: 100 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: splitPt, Time: 120 * time.Millisecond},
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: splitPt, Time: 240 * time.Millisecond},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: splitPt, Time: 260 * time.Millisecond},
	)
	if sh.LeftWidthDp() != 240 {
		t.Fatalf("double-clicking left splitter must reset to DefaultDp=240, got %d", sh.LeftWidthDp())
	}

	// Narrow window (360px) triggers tab strip overflow "..." dropdown.
	step(image.Pt(360, 720))
	if !sh.tabOverflowActive || len(sh.tabOverflowItems) == 0 {
		t.Fatalf("expected workbench tab overflow at 360px width: active=%v hidden=%d", sh.tabOverflowActive, len(sh.tabOverflowItems))
	}
	sh.tabOverflow.Open = true
	step(image.Pt(360, 720))
	sh.tabOverflowItems[len(sh.tabOverflowItems)-1].OnClick()
	if activeTab == 0 || sh.tabOverflow.Open {
		t.Fatalf("selecting overflow tab must update activeTab and close dropdown: activeTab=%d open=%v", activeTab, sh.tabOverflow.Open)
	}
}
