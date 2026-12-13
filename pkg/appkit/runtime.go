package appkit

import (
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
)

const (
	// WorkspaceModeStandard is the calm first-run layout mode (Law 10).
	WorkspaceModeStandard = "standard"
	// WorkspaceModeExpert exposes all power-user docks and bottom drawers.
	WorkspaceModeExpert = "expert"

	defaultExplorerWidthDp  float32 = 240
	defaultInspectorWidthDp float32 = 304
	defaultDrawerHeightDp   float32 = 180
	defaultSplitRatio       float32 = 0.5
)

// TabChrome describes the resolved context-aware chrome visibility for the
// active workspace tab (enforcing Nullpunkt Industrial UI Law 10).
type TabChrome struct {
	IsCanvas          bool
	ShowToolRail      bool
	ShowSplitSwitcher bool
	ShowExplorer      bool
	ShowInspector     bool
	ShowBottomDrawer  bool
	ShowLayerStrip    bool
}

type runtimeConfig struct {
	workspaceMode string
}

// RuntimeOption configures a Runtime created by NewRuntime.
type RuntimeOption func(*runtimeConfig)

// WithWorkspaceMode overrides the initial workspace mode ("standard" or "expert").
func WithWorkspaceMode(mode string) RuntimeOption {
	return func(c *runtimeConfig) {
		c.workspaceMode = strings.ToLower(strings.TrimSpace(mode))
	}
}

// Runtime owns the data-driven application state shared by every Nullpunkt app:
// manifest, command bus, keymap, workspace mode, active tab, export selection,
// and resizable dock dimensions.
type Runtime struct {
	Manifest         *schema.AppManifest
	Commands         *CommandBus
	Keymap           *Keymap
	WorkspaceMode    string
	ActiveTabID      string
	SelectedExportID string

	ExplorerW  float32
	InspectorW float32
	DrawerH    float32
	SplitRatio float32

	mu                sync.RWMutex
	explorerOverride  *bool
	inspectorOverride *bool
	drawerOverride    *bool
}

// NewRuntime constructs a Runtime from manifest, binding manifest shortcuts into
// Keymap.
func NewRuntime(manifest *schema.AppManifest, opts ...RuntimeOption) *Runtime {
	if manifest == nil {
		manifest = &schema.AppManifest{
			AppID:                "nullpunkt",
			DisplayName:          "Nullpunkt",
			DefaultWorkspaceMode: WorkspaceModeStandard,
		}
	}

	var cfg runtimeConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	mode := strings.ToLower(strings.TrimSpace(manifest.DefaultWorkspaceMode))
	if cfg.workspaceMode == WorkspaceModeStandard || cfg.workspaceMode == WorkspaceModeExpert {
		mode = cfg.workspaceMode
	}
	if mode != WorkspaceModeExpert {
		mode = WorkspaceModeStandard
	}

	activeTab := ""
	if len(manifest.Workspaces) > 0 {
		activeTab = manifest.Workspaces[0].ID
	}

	selectedExport := ""
	for _, ex := range manifest.Exports {
		if ex.Primary {
			selectedExport = ex.ID
			break
		}
	}
	if selectedExport == "" && len(manifest.Exports) > 0 {
		selectedExport = manifest.Exports[0].ID
	}

	km := NewKeymap()
	km.BindFromManifest(manifest)

	r := &Runtime{
		Manifest:         manifest,
		Commands:         NewCommandBus(),
		Keymap:           km,
		WorkspaceMode:    mode,
		ActiveTabID:      activeTab,
		SelectedExportID: selectedExport,
		ExplorerW:        defaultExplorerWidthDp,
		InspectorW:       defaultInspectorWidthDp,
		DrawerH:          defaultDrawerHeightDp,
		SplitRatio:       defaultSplitRatio,
	}

	return r
}

// SetActiveTab switches the active workspace tab by ID if present in Manifest.
func (r *Runtime) SetActiveTab(tabID string) bool {
	if r == nil || r.Manifest == nil {
		return false
	}
	for _, ws := range r.Manifest.Workspaces {
		if ws.ID == tabID {
			r.mu.Lock()
			r.ActiveTabID = tabID
			r.mu.Unlock()
			return true
		}
	}
	return false
}

// SetWorkspaceMode switches between "standard" and "expert" workspace modes
// and clears temporary bottom-drawer overrides so the new mode takes effect immediately.
func (r *Runtime) SetWorkspaceMode(mode string) {
	if r == nil {
		return
	}
	norm := strings.ToLower(strings.TrimSpace(mode))
	if norm != WorkspaceModeExpert {
		norm = WorkspaceModeStandard
	}
	r.mu.Lock()
	r.WorkspaceMode = norm
	r.drawerOverride = nil
	r.mu.Unlock()
}

// SetExplorerVisible explicitly overrides Left Explorer visibility for the user.
func (r *Runtime) SetExplorerVisible(visible bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	v := visible
	r.explorerOverride = &v
	r.mu.Unlock()
}

// SetInspectorVisible explicitly overrides Right Inspector visibility for the user.
func (r *Runtime) SetInspectorVisible(visible bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	v := visible
	r.inspectorOverride = &v
	r.mu.Unlock()
}

// SetBottomDrawerVisible explicitly overrides Bottom Drawer visibility for the user.
func (r *Runtime) SetBottomDrawerVisible(visible bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	v := visible
	r.drawerOverride = &v
	r.mu.Unlock()
}

// ClearChromeOverrides resets all user visibility overrides back to manifest defaults.
func (r *Runtime) ClearChromeOverrides() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.explorerOverride = nil
	r.inspectorOverride = nil
	r.drawerOverride = nil
	r.mu.Unlock()
}

// ChromeForActiveTab computes the context-aware chrome visibility for the active
// tab from Manifest.Workspaces, WorkspaceMode, and any user overrides,
// automatically enforcing Nullpunkt Industrial UI Law 10.
func (r *Runtime) ChromeForActiveTab() TabChrome {
	if r == nil {
		return TabChrome{}
	}

	r.mu.RLock()
	activeID := r.ActiveTabID
	mode := r.WorkspaceMode
	expOver := r.explorerOverride
	inspOver := r.inspectorOverride
	drawOver := r.drawerOverride
	r.mu.RUnlock()

	var tab *schema.WorkspaceTabDef
	if r.Manifest != nil && len(r.Manifest.Workspaces) > 0 {
		for i := range r.Manifest.Workspaces {
			if r.Manifest.Workspaces[i].ID == activeID {
				tab = &r.Manifest.Workspaces[i]
				break
			}
		}
		if tab == nil {
			tab = &r.Manifest.Workspaces[0]
		}
	}

	if tab == nil {
		chrome := TabChrome{
			IsCanvas:          true,
			ShowToolRail:      true,
			ShowSplitSwitcher: true,
			ShowExplorer:      true,
			ShowInspector:     true,
			ShowBottomDrawer:  mode == WorkspaceModeExpert,
		}
		applyChromeOverrides(&chrome, expOver, inspOver, drawOver)
		return chrome
	}

	chrome := TabChrome{
		IsCanvas:          tab.IsCanvas,
		ShowToolRail:      tab.IsCanvas && tab.ShowToolRail,
		ShowSplitSwitcher: tab.IsCanvas && tab.ShowSplitSwitcher,
		ShowExplorer:      tab.ShowExplorer,
		ShowInspector:     tab.ShowInspector,
		ShowBottomDrawer:  tab.ShowBottomDrawer,
		ShowLayerStrip:    tab.IsCanvas && tab.ShowLayerStrip,
	}

	// Law 10: Standard mode always starts with bottom drawer collapsed unless
	// the user explicitly opened it.
	if mode != WorkspaceModeExpert {
		chrome.ShowBottomDrawer = false
	}

	applyChromeOverrides(&chrome, expOver, inspOver, drawOver)
	return chrome
}

func applyChromeOverrides(chrome *TabChrome, expOver, inspOver, drawOver *bool) {
	if expOver != nil {
		chrome.ShowExplorer = *expOver
	}
	if inspOver != nil {
		chrome.ShowInspector = *inspOver
	}
	if drawOver != nil {
		chrome.ShowBottomDrawer = *drawOver
	}
}

// BuildPaletteItems merges Manifest.Commands with app-supplied dynamic commands,
// preserving manifest ordering and replacing matching IDs in place.
func (r *Runtime) BuildPaletteItems(dynamicItems ...schema.CommandDef) []schema.CommandDef {
	var base []schema.CommandDef
	if r != nil && r.Manifest != nil {
		base = r.Manifest.Commands
	}
	out := make([]schema.CommandDef, 0, len(base)+len(dynamicItems))
	indexByID := make(map[string]int, len(base)+len(dynamicItems))

	for _, cmd := range base {
		if cmd.ID != "" {
			indexByID[cmd.ID] = len(out)
		}
		out = append(out, cmd)
	}
	for _, dyn := range dynamicItems {
		if dyn.ID != "" {
			if idx, exists := indexByID[dyn.ID]; exists {
				out[idx] = dyn
				continue
			}
			indexByID[dyn.ID] = len(out)
		}
		out = append(out, dyn)
	}
	return out
}

// Close releases any runtime resources.
func (r *Runtime) Close() error {
	return nil
}
