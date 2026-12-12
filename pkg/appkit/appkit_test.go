package appkit_test

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/appkit"
	"github.com/NullPunktsystems/Gongjang-core/pkg/discordrpc"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
)

func TestCommandBus_BasicReentrantAndConcurrent(t *testing.T) {
	var bus appkit.CommandBus // zero value must work
	toggled := false
	hits := 0

	bus.Register("file.save", func() {
		hits++
	})
	bus.RegisterToggle("view.grid", func() {
		toggled = !toggled
		// Re-entrant dispatch must not deadlock.
		bus.Dispatch("file.save")
	}, func() bool {
		return toggled
	})

	if !bus.Has("file.save") || !bus.Has("view.grid") || bus.Has("unknown") {
		t.Fatal("unexpected Has() results")
	}
	if bus.IsChecked("view.grid") {
		t.Fatal("expected view.grid unchecked initially")
	}
	if !bus.Dispatch("view.grid") {
		t.Fatal("Dispatch(view.grid) returned false")
	}
	if !bus.IsChecked("view.grid") || hits != 1 {
		t.Fatalf("expected toggled=true and hits=1, got toggled=%v hits=%d", toggled, hits)
	}
	if bus.Dispatch("unknown") {
		t.Fatal("Dispatch(unknown) should return false")
	}

	ids := bus.ListIDs()
	if len(ids) != 2 || ids[0] != "file.save" || ids[1] != "view.grid" {
		t.Fatalf("unexpected ListIDs: %v", ids)
	}

	// Concurrent safety check under -race.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			bus.Register("concurrent.cmd", func() {})
			_ = bus.Has("concurrent.cmd")
			_ = bus.IsChecked("view.grid")
			_ = bus.ListIDs()
			_ = idx
		}(i)
	}
	wg.Wait()
}

func TestKeymap_ParseAndResolve(t *testing.T) {
	km := appkit.NewKeymap()

	cases := []struct {
		shortcut string
		cmd      string
		ctrl     bool
		shift    bool
		alt      bool
		key      string
	}{
		{"Ctrl+K", "ui.palette", true, false, false, "K"},
		{"Ctrl+Shift+Z", "edit.redo", true, true, false, "z"},
		{"Tab", "ui.toggle_docks", false, false, false, "Tab"},
		{"B", "tool.box", false, false, false, "b"},
		{"X", "tool.route", false, false, false, "X"},
		{"Shift+W", "view.wireframe", false, true, false, "W"},
		{"Ctrl++", "view.zoom_in", true, false, false, "+"},
	}

	for _, tc := range cases {
		if err := km.Bind(tc.shortcut, tc.cmd); err != nil {
			t.Fatalf("Bind(%q) failed: %v", tc.shortcut, err)
		}
		got, ok := km.Resolve(tc.ctrl, tc.shift, tc.alt, tc.key)
		if !ok || got != tc.cmd {
			t.Errorf("Resolve(%q) = (%q, %v), want (%q, true)", tc.shortcut, got, ok, tc.cmd)
		}
	}

	if _, err := appkit.ParseShortcut(""); err == nil {
		t.Error("expected error for empty shortcut")
	}
	if _, err := appkit.ParseShortcut("Bogus+K"); err == nil {
		t.Error("expected error for unknown modifier")
	}
}

func TestRuntime_ChromeLaw10PaletteAndDiscord(t *testing.T) {
	manifest := &schema.AppManifest{
		AppID:                "aperture",
		DisplayName:          "Aperture",
		DefaultWorkspaceMode: "standard",
		Discord: &schema.DiscordManifestDef{
			AppID:            discordrpc.AppIDAperture,
			SuiteClientID:    discordrpc.AppIDNullpunktSuite,
			AppName:          "Aperture",
			EnabledByDefault: false,
		},
		Workspaces: []schema.WorkspaceTabDef{
			{
				ID:                "model",
				Label:             "3D Model",
				IsCanvas:          true,
				ShowToolRail:      true,
				ShowSplitSwitcher: true,
				ShowExplorer:      true,
				ShowInspector:     true,
				ShowBottomDrawer:  true,
			},
			{
				ID:                "aero",
				Label:             "Aero Lab",
				IsCanvas:          false,
				ShowToolRail:      true, // Law 10 must suppress on non-canvas tab
				ShowSplitSwitcher: true, // Law 10 must suppress on non-canvas tab
				ShowExplorer:      false,
				ShowInspector:     false,
				ShowBottomDrawer:  false,
			},
		},
		Commands: []schema.CommandDef{
			{ID: "file.open", Category: "File", Title: "Open", Shortcut: "Ctrl+O"},
			{ID: "view.reset", Category: "View", Title: "Reset Camera", Shortcut: "R"},
		},
		Exports: []schema.ExportFormatDef{
			{ID: "step", Label: "STEP", CommandID: "export.step"},
			{ID: "stl", Label: "STL", CommandID: "export.stl", Primary: true},
		},
	}

	rt := appkit.NewRuntime(
		manifest,
		appkit.WithDiscordOptions(
			discordrpc.WithSocketPath(filepath.Join(t.TempDir(), "nonexistent.sock")),
			discordrpc.WithPresenceDir(t.TempDir()),
		),
	)
	defer func() {
		if err := rt.Close(); err != nil {
			t.Errorf("Close failed: %v", err)
		}
	}()

	// Primary export selected by default.
	if rt.SelectedExportID != "stl" {
		t.Fatalf("SelectedExportID = %q, want stl", rt.SelectedExportID)
	}
	// Manifest shortcuts auto-bound into Keymap.
	if cmd, ok := rt.Keymap.Resolve(true, false, false, "O"); !ok || cmd != "file.open" {
		t.Fatalf("expected Ctrl+O -> file.open, got (%q, %v)", cmd, ok)
	}

	// Standard mode on canvas tab: bottom drawer MUST be collapsed (Law 10).
	ch := rt.ChromeForActiveTab()
	if !ch.ShowToolRail || !ch.ShowExplorer || !ch.ShowInspector || ch.ShowBottomDrawer {
		t.Fatalf("unexpected Standard canvas chrome: %+v", ch)
	}

	// Switch to Expert mode: bottom drawer opens per manifest.
	rt.SetWorkspaceMode(appkit.WorkspaceModeExpert)
	ch = rt.ChromeForActiveTab()
	if !ch.ShowBottomDrawer {
		t.Fatalf("expected ShowBottomDrawer=true in Expert mode, got %+v", ch)
	}

	// Switch to non-canvas tab: tool rail and split switcher MUST be hidden (Law 10).
	if !rt.SetActiveTab("aero") {
		t.Fatal("SetActiveTab(aero) failed")
	}
	ch = rt.ChromeForActiveTab()
	if ch.ShowToolRail || ch.ShowSplitSwitcher || ch.ShowExplorer || ch.ShowInspector {
		t.Fatalf("expected non-canvas chrome hidden, got %+v", ch)
	}

	// User override toggles drawer explicitly.
	rt.SetBottomDrawerVisible(true)
	if !rt.ChromeForActiveTab().ShowBottomDrawer {
		t.Fatal("expected user override ShowBottomDrawer=true")
	}
	rt.ClearChromeOverrides()

	// Palette merging & in-place override by ID.
	items := rt.BuildPaletteItems(
		schema.CommandDef{ID: "view.reset", Category: "View", Title: "Reset 3D Viewport"},
		schema.CommandDef{ID: "dyn.part", Category: "Part", Title: "Select Wing"},
	)
	if len(items) != 3 || items[1].Title != "Reset 3D Viewport" || items[2].ID != "dyn.part" {
		t.Fatalf("unexpected merged palette items: %+v", items)
	}

	// Discord auto-wired (disabled by default per manifest, toggleable).
	if rt.DiscordEnabled() {
		t.Fatal("expected Discord disabled by default per manifest")
	}
	rt.UpdatePresence("Editing X-68", "3D Model", "x68.aperture")
	rt.SetDiscordEnabled(true)
	if !rt.DiscordEnabled() {
		t.Fatal("expected Discord enabled after SetDiscordEnabled(true)")
	}
	rt.SetDiscordEnabled(false)
}

func TestRuntime_DisableDiscordOption(t *testing.T) {
	rt := appkit.NewRuntime(&schema.AppManifest{
		AppID:       "marine",
		DisplayName: "Marine",
		Discord: &schema.DiscordManifestDef{
			AppID:            "1234567890",
			AppName:          "Marine",
			EnabledByDefault: true,
		},
	}, appkit.WithDisableDiscordRPC(true))
	defer func() { _ = rt.Close() }()

	if rt.DiscordEnabled() {
		t.Fatal("expected Discord disabled when WithDisableDiscordRPC(true)")
	}
}
