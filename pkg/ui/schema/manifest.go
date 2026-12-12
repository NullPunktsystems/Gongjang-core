package schema

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// DiscordManifestDef configures automatic Discord Rich Presence wiring for an app.
type DiscordManifestDef struct {
	AppID            string `json:"app_id"`
	SuiteClientID    string `json:"suite_client_id,omitempty"`
	AppName          string `json:"app_name"`
	EnabledByDefault bool   `json:"enabled_by_default"`
}

// WorkspaceTabDef describes one top-level workspace tab and its context-aware
// chrome visibility rules (Nullpunkt Law 10).
type WorkspaceTabDef struct {
	ID                string      `json:"id"`
	Label             string      `json:"label"`
	CommandID         string      `json:"command_id,omitempty"`
	PluginID          string      `json:"plugin_id,omitempty"`
	SubTabs           []SubTabDef `json:"sub_tabs,omitempty"`
	IsCanvas          bool        `json:"is_canvas"`
	ShowToolRail      bool        `json:"show_tool_rail"`
	ShowSplitSwitcher bool        `json:"show_split_switcher"`
	ShowExplorer      bool        `json:"show_explorer"`
	ShowInspector     bool        `json:"show_inspector"`
	ShowBottomDrawer  bool        `json:"show_bottom_drawer"`
	ShowLayerStrip    bool        `json:"show_layer_strip,omitempty"`
}

// WorkspaceDef is an alias for WorkspaceTabDef (AppManifest.Workspaces entry).
type WorkspaceDef = WorkspaceTabDef

// VisibleWorkspaces filters AppManifest workspaces and their sub-tabs, omitting
// any entry whose non-empty PluginID is not enabled according to isEnabled.
func VisibleWorkspaces(all []WorkspaceTabDef, isEnabled func(id string) bool) []WorkspaceTabDef {
	if len(all) == 0 {
		return nil
	}
	enabled := func(pluginID string) bool {
		if pluginID == "" {
			return true
		}
		if isEnabled == nil {
			return false
		}
		return isEnabled(pluginID)
	}
	out := make([]WorkspaceTabDef, 0, len(all))
	for _, ws := range all {
		if !enabled(ws.PluginID) {
			continue
		}
		cp := ws
		if len(ws.SubTabs) > 0 {
			subs := make([]SubTabDef, 0, len(ws.SubTabs))
			for _, st := range ws.SubTabs {
				if enabled(st.PluginID) {
					subs = append(subs, st)
				}
			}
			cp.SubTabs = subs
		}
		out = append(out, cp)
	}
	return out
}

// ToolRailItemDef describes one icon button in the 36dp vertical Left Tool Rail.
type ToolRailItemDef struct {
	ID              string `json:"id"`
	Icon            string `json:"icon"`
	Label           string `json:"label"`
	Tooltip         string `json:"tooltip,omitempty"`
	Shortcut        string `json:"shortcut,omitempty"`
	CommandID       string `json:"command_id"`
	SeparatorBefore bool   `json:"separator_before,omitempty"`
	PinBottom       bool   `json:"pin_bottom,omitempty"`
}

// CommandDef describes one searchable command palette entry.
type CommandDef struct {
	ID       string   `json:"id"`
	Category string   `json:"category,omitempty"`
	Title    string   `json:"title"`
	Subtitle string   `json:"subtitle,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
	Shortcut string   `json:"shortcut,omitempty"`
}

// ExportFormatDef describes one export format in the unified ExportFormatBar.
type ExportFormatDef struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Extension   string `json:"extension,omitempty"`
	Description string `json:"description,omitempty"`
	CommandID   string `json:"command_id"`
	Primary     bool   `json:"primary,omitempty"`
}

// AppManifest is the domain-agnostic, JSON-driven application manifest for any
// Nullpunkt / Gongjang desktop application (Aperture, Trace, Marine, Robotics, etc.).
type AppManifest struct {
	AppID                string                       `json:"app_id"`
	DisplayName          string                       `json:"display_name"`
	WindowTitle          string                       `json:"window_title,omitempty"`
	DefaultWidthDp       int                          `json:"default_width_dp,omitempty"`
	DefaultHeightDp      int                          `json:"default_height_dp,omitempty"`
	MinWidthDp           int                          `json:"min_width_dp,omitempty"`
	MinHeightDp          int                          `json:"min_height_dp,omitempty"`
	Discord              *DiscordManifestDef          `json:"discord,omitempty"`
	FirstRunHint         string                       `json:"first_run_hint,omitempty"`
	DefaultWorkspaceMode string                       `json:"default_workspace_mode,omitempty"`
	Menus                []MenuDef                    `json:"menus,omitempty"`
	Workspaces           []WorkspaceTabDef            `json:"workspaces,omitempty"`
	ToolRail             []ToolRailItemDef            `json:"tool_rail,omitempty"`
	Commands             []CommandDef                 `json:"commands,omitempty"`
	Exports              []ExportFormatDef            `json:"exports,omitempty"`
	Inspector            map[string][]PropCategoryDef `json:"inspector,omitempty"`
	Parts                []PrimitiveCategory          `json:"parts,omitempty"`

	sourceLabel string
}

// SourceLabel returns a human-readable description of where this manifest was loaded from.
func (m *AppManifest) SourceLabel() string {
	if m == nil || m.sourceLabel == "" {
		return "embedded manifest"
	}
	return m.sourceLabel
}

// LoadManifestFS loads app.json plus optional modular files (menus.json,
// workspaces.json, tool_rail.json, commands.json, exports.json, inspector.json,
// parts.json) from any app's fs.FS (typically //go:embed).
func LoadManifestFS(fsys fs.FS, dir string) (*AppManifest, error) {
	if fsys == nil {
		return nil, errors.New("schema: nil manifest fs")
	}

	m := &AppManifest{sourceLabel: "embedded manifest"}
	appPath := joinFSPath(dir, "app.json")
	rawApp, err := fs.ReadFile(fsys, appPath)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", appPath, err)
	}
	if err := json.Unmarshal(rawApp, m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", appPath, err)
	}

	optionalFiles := []struct {
		name string
		dst  any
	}{
		{"menus.json", &m.Menus},
		{"workspaces.json", &m.Workspaces},
		{"tool_rail.json", &m.ToolRail},
		{"commands.json", &m.Commands},
		{"exports.json", &m.Exports},
		{"inspector.json", &m.Inspector},
		{"parts.json", &m.Parts},
	}
	for _, opt := range optionalFiles {
		filePath := joinFSPath(dir, opt.name)
		data, err := fs.ReadFile(fsys, filePath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("load %s: %w", filePath, err)
		}
		if err := json.Unmarshal(data, opt.dst); err != nil {
			return nil, fmt.Errorf("parse %s: %w", filePath, err)
		}
	}

	applyManifestDefaults(m)
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// ResolveOverridePathForApp resolves the user override manifest path from:
// 1. explicit argument (when non-empty),
// 2. $<APPID>_UI_SCHEMA environment variable, or
// 3. ~/.config/<appID>/manifest.json.
func ResolveOverridePathForApp(appID, explicit string) string {
	if explicit != "" {
		return explicit
	}
	cleanID := strings.TrimSpace(appID)
	if cleanID != "" {
		envName := sanitizeEnvToken(cleanID) + "_UI_SCHEMA"
		if env := os.Getenv(envName); env != "" {
			return env
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, ".config", strings.ToLower(cleanID), "manifest.json")
		}
	}
	return ""
}

// LoadManifestWithOverride loads the base manifest from fsys/dir and merges any
// user override JSON found at explicitOverridePath, $<APPID>_UI_SCHEMA, or
// ~/.config/<appID>/manifest.json (enforcing a 4 MiB file cap and full validation).
func LoadManifestWithOverride(fsys fs.FS, dir, appID, explicitOverridePath string) (*AppManifest, error) {
	base, err := LoadManifestFS(fsys, dir)
	if err != nil {
		return nil, err
	}

	targetAppID := strings.TrimSpace(appID)
	if targetAppID == "" {
		targetAppID = base.AppID
	}

	resolved := ResolveOverridePathForApp(targetAppID, explicitOverridePath)
	if resolved == "" {
		return base, nil
	}

	raw, err := readBoundedSchemaFile(resolved, maxSchemaOverrideBytes)
	if err != nil {
		if explicitOverridePath == "" && errors.Is(err, os.ErrNotExist) {
			return base, nil
		}
		return nil, fmt.Errorf("read manifest override %q: %w", resolved, err)
	}

	var over AppManifest
	if err := json.Unmarshal(raw, &over); err != nil {
		return nil, fmt.Errorf("parse manifest override %q: %w", resolved, err)
	}
	mergeManifest(base, &over)
	applyManifestDefaults(base)
	base.sourceLabel = "override:" + resolved

	if err := base.Validate(); err != nil {
		return nil, fmt.Errorf("validate merged manifest %q: %w", resolved, err)
	}
	return base, nil
}

// Validate checks structural integrity, unique identifiers, and finite numeric
// ranges across all populated sections of the AppManifest.
func (m *AppManifest) Validate() error {
	if m == nil {
		return errors.New("schema: nil AppManifest")
	}
	if strings.TrimSpace(m.AppID) == "" {
		return errors.New("schema: manifest app_id must not be empty")
	}
	if strings.TrimSpace(m.DisplayName) == "" {
		return errors.New("schema: manifest display_name must not be empty")
	}
	switch m.DefaultWorkspaceMode {
	case "", "standard", "expert":
	default:
		return fmt.Errorf("schema: invalid default_workspace_mode %q (expected standard or expert)", m.DefaultWorkspaceMode)
	}
	if m.DefaultWidthDp < 0 || m.DefaultHeightDp < 0 || m.MinWidthDp < 0 || m.MinHeightDp < 0 {
		return errors.New("schema: window dimensions must be non-negative")
	}
	if m.DefaultWidthDp > 0 && m.MinWidthDp > m.DefaultWidthDp {
		return fmt.Errorf("schema: min_width_dp %d exceeds default_width_dp %d", m.MinWidthDp, m.DefaultWidthDp)
	}
	if m.DefaultHeightDp > 0 && m.MinHeightDp > m.DefaultHeightDp {
		return fmt.Errorf("schema: min_height_dp %d exceeds default_height_dp %d", m.MinHeightDp, m.DefaultHeightDp)
	}

	if len(m.Menus) > 0 {
		if err := validateMenus(m.Menus); err != nil {
			return err
		}
	}

	wsIDs := make(map[string]bool, len(m.Workspaces))
	for _, ws := range m.Workspaces {
		if ws.ID == "" || ws.Label == "" {
			return errors.New("schema: workspace tab missing id or label")
		}
		if wsIDs[ws.ID] {
			return fmt.Errorf("schema: duplicate workspace id %q", ws.ID)
		}
		wsIDs[ws.ID] = true
	}

	railIDs := make(map[string]bool, len(m.ToolRail))
	for _, it := range m.ToolRail {
		if it.ID == "" || it.CommandID == "" {
			return fmt.Errorf("schema: tool_rail item %q missing id or command_id", it.ID)
		}
		if railIDs[it.ID] {
			return fmt.Errorf("schema: duplicate tool_rail id %q", it.ID)
		}
		railIDs[it.ID] = true
	}

	cmdIDs := make(map[string]bool, len(m.Commands))
	for _, c := range m.Commands {
		if c.ID == "" || c.Title == "" {
			return fmt.Errorf("schema: command %q missing id or title", c.ID)
		}
		if cmdIDs[c.ID] {
			return fmt.Errorf("schema: duplicate command id %q", c.ID)
		}
		cmdIDs[c.ID] = true
	}

	expIDs := make(map[string]bool, len(m.Exports))
	for _, ex := range m.Exports {
		if ex.ID == "" || ex.Label == "" || ex.CommandID == "" {
			return fmt.Errorf("schema: export format %q missing id, label, or command_id", ex.ID)
		}
		if expIDs[ex.ID] {
			return fmt.Errorf("schema: duplicate export format id %q", ex.ID)
		}
		expIDs[ex.ID] = true
	}

	for objType, cats := range m.Inspector {
		if strings.TrimSpace(objType) == "" {
			return errors.New("schema: inspector map contains empty object type key")
		}
		if err := validatePropCategories(objType, cats, false); err != nil {
			return err
		}
	}

	partIDs := make(map[string]bool)
	for _, cat := range m.Parts {
		if cat.Category == "" {
			return errors.New("schema: part category with empty name")
		}
		for _, it := range cat.Items {
			if it.ID == "" || it.CommandID == "" {
				return fmt.Errorf("schema: part in %q missing id or command_id", cat.Category)
			}
			if partIDs[it.ID] {
				return fmt.Errorf("schema: duplicate part id %q", it.ID)
			}
			partIDs[it.ID] = true
		}
	}

	return nil
}

func applyManifestDefaults(m *AppManifest) {
	if m.WindowTitle == "" {
		m.WindowTitle = m.DisplayName
	}
	if m.DefaultWorkspaceMode == "" {
		m.DefaultWorkspaceMode = "standard"
	}
	if m.DefaultWidthDp == 0 {
		m.DefaultWidthDp = 1440
	}
	if m.DefaultHeightDp == 0 {
		m.DefaultHeightDp = 900
	}
	if m.MinWidthDp == 0 {
		m.MinWidthDp = 1024
	}
	if m.MinHeightDp == 0 {
		m.MinHeightDp = 700
	}
}

func mergeManifest(base, over *AppManifest) {
	if over.AppID != "" {
		base.AppID = over.AppID
	}
	if over.DisplayName != "" {
		base.DisplayName = over.DisplayName
	}
	if over.WindowTitle != "" {
		base.WindowTitle = over.WindowTitle
	}
	if over.DefaultWidthDp > 0 {
		base.DefaultWidthDp = over.DefaultWidthDp
	}
	if over.DefaultHeightDp > 0 {
		base.DefaultHeightDp = over.DefaultHeightDp
	}
	if over.MinWidthDp > 0 {
		base.MinWidthDp = over.MinWidthDp
	}
	if over.MinHeightDp > 0 {
		base.MinHeightDp = over.MinHeightDp
	}
	if over.Discord != nil {
		cp := *over.Discord
		base.Discord = &cp
	}
	if over.FirstRunHint != "" {
		base.FirstRunHint = over.FirstRunHint
	}
	if over.DefaultWorkspaceMode != "" {
		base.DefaultWorkspaceMode = over.DefaultWorkspaceMode
	}
	if len(over.Menus) > 0 {
		base.Menus = over.Menus
	}
	if len(over.Workspaces) > 0 {
		base.Workspaces = over.Workspaces
	}
	if len(over.ToolRail) > 0 {
		base.ToolRail = over.ToolRail
	}
	if len(over.Commands) > 0 {
		base.Commands = over.Commands
	}
	if len(over.Exports) > 0 {
		base.Exports = over.Exports
	}
	if len(over.Inspector) > 0 {
		if base.Inspector == nil {
			base.Inspector = make(map[string][]PropCategoryDef, len(over.Inspector))
		}
		for k, v := range over.Inspector {
			base.Inspector[k] = v
		}
	}
	if len(over.Parts) > 0 {
		base.Parts = over.Parts
	}
}

func validateMenus(menus []MenuDef) error {
	menuCmds := make(map[string]string)
	var walkItems func(menuLabel string, items []MenuItemDef) error
	walkItems = func(menuLabel string, items []MenuItemDef) error {
		for _, it := range items {
			if it.Divider {
				continue
			}
			if it.Label == "" {
				return fmt.Errorf("schema: menu %q has item missing label", menuLabel)
			}
			if len(it.Submenu) > 0 {
				if err := walkItems(menuLabel+"/"+it.Label, it.Submenu); err != nil {
					return err
				}
				continue
			}
			if it.CommandID == "" {
				return fmt.Errorf("schema: menu %q item %q missing command_id", menuLabel, it.Label)
			}
			if prev, dup := menuCmds[it.CommandID]; dup {
				return fmt.Errorf("schema: duplicate menu command_id %q (in %q and %q)", it.CommandID, prev, menuLabel)
			}
			menuCmds[it.CommandID] = menuLabel
		}
		return nil
	}

	for _, m := range menus {
		if m.Label == "" {
			return errors.New("schema: menu with empty label")
		}
		if err := walkItems(m.Label, m.Items); err != nil {
			return err
		}
	}
	return nil
}

func validatePropCategories(name string, cats []PropCategoryDef, requireNonEmpty bool) error {
	if requireNonEmpty && len(cats) == 0 {
		return fmt.Errorf("schema: property_grid.%s must not be empty", name)
	}
	keys := make(map[string]bool)
	for _, c := range cats {
		for _, r := range c.Rows {
			if r.Key == "" || r.Label == "" {
				return fmt.Errorf("schema: property_grid.%s.%s has row missing key or label", name, c.Title)
			}
			if keys[r.Key] {
				return fmt.Errorf("schema: duplicate property_grid.%s key %q", name, r.Key)
			}
			keys[r.Key] = true
			switch r.Editor {
			case "stepper", "slider":
				if math.IsNaN(r.Min) || math.IsInf(r.Min, 0) ||
					math.IsNaN(r.Max) || math.IsInf(r.Max, 0) ||
					math.IsNaN(r.Step) || math.IsInf(r.Step, 0) {
					return fmt.Errorf("schema: non-finite range/step for %s", r.Key)
				}
				if r.Min > r.Max {
					return fmt.Errorf("schema: min %.4g > max %.4g for %s", r.Min, r.Max, r.Key)
				}
				if r.Step <= 0 {
					return fmt.Errorf("schema: step must be > 0 for %s", r.Key)
				}
			case "toggle", "readonly", "action":
				if math.IsNaN(r.Min) || math.IsInf(r.Min, 0) ||
					math.IsNaN(r.Max) || math.IsInf(r.Max, 0) ||
					math.IsNaN(r.Step) || math.IsInf(r.Step, 0) {
					return fmt.Errorf("schema: non-finite numeric field for %s", r.Key)
				}
			default:
				return fmt.Errorf("schema: invalid editor %q for %s", r.Editor, r.Key)
			}
		}
	}
	return nil
}

func joinFSPath(dir, file string) string {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" || cleanDir == "." {
		return file
	}
	return path.Join(cleanDir, file)
}

func sanitizeEnvToken(appID string) string {
	var b strings.Builder
	b.Grow(len(appID))
	for _, r := range strings.ToUpper(appID) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
