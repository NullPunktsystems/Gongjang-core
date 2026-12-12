// Package schema provides Aperture's declarative, data-driven desktop IDE
// workbench configuration (menus, docked toolbar, aerospace primitive catalog,
// 2-column property grid definitions, and workspace document tabs) with
// embedded JSON defaults and live user override merging.
package schema

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const maxSchemaOverrideBytes = 4 << 20 // 4 MiB cap on user UI schema override files

//go:embed defaults/*.json
var defaultFS embed.FS

// MenuItemDef describes a single command, submenu, or divider inside a top-level menu.
type MenuItemDef struct {
	Label     string        `json:"label,omitempty"`
	Shortcut  string        `json:"shortcut,omitempty"`
	CommandID string        `json:"command_id,omitempty"`
	CheckKey  string        `json:"check_key,omitempty"`
	Divider   bool          `json:"divider,omitempty"`
	Submenu   []MenuItemDef `json:"submenu,omitempty"`
}

// MenuDef describes one top-level menu bar entry (File, Edit, View, ...).
type MenuDef struct {
	Label string        `json:"label"`
	Items []MenuItemDef `json:"items"`
}

// ToolbarItem describes one compact docked engineering toolbar button or picker.
type ToolbarItem struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	CommandID string `json:"command_id"`
	Kind      string `json:"kind"` // "button" | "toggle" | "aircraft_picker"
}

// ToolbarGroup groups toolbar items separated from adjacent groups by ToolSep.
type ToolbarGroup struct {
	ID    string        `json:"id"`
	Items []ToolbarItem `json:"items"`
}

// ToolbarSchema defines the ordered groups of the 28dp docked tool ribbon.
type ToolbarSchema struct {
	Groups []ToolbarGroup `json:"groups"`
}

// PrimitiveItem describes one part or mechanism in the Part Library.
type PrimitiveItem struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	CommandID string   `json:"command_id"`
	Role      string   `json:"role"`
	Meta      string   `json:"meta,omitempty"`
	Tags      []string `json:"tags,omitempty"`
}

// PrimitiveCategory groups aerospace primitives under a collapsible category.
type PrimitiveCategory struct {
	Category string          `json:"category"`
	Items    []PrimitiveItem `json:"items"`
}

// PropRowDef defines one 2-column Property | Value row in the Property Grid.
type PropRowDef struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	Unit   string  `json:"unit,omitempty"`
	Editor string  `json:"editor"` // "stepper" | "slider" | "toggle" | "readonly"
	Min    float64 `json:"min,omitempty"`
	Max    float64 `json:"max,omitempty"`
	Step   float64 `json:"step,omitempty"`
}

// PropCategoryDef groups property grid rows under a collapsible category bar.
type PropCategoryDef struct {
	Title    string       `json:"title"`
	Expanded bool         `json:"expanded"`
	Rows     []PropRowDef `json:"rows"`
}

// PropertyGridSchema defines categorized property grids for wing, fuselage, and aircraft.
type PropertyGridSchema struct {
	Wing     []PropCategoryDef `json:"wing,omitempty"`
	Fuselage []PropCategoryDef `json:"fuselage,omitempty"`
	Aircraft []PropCategoryDef `json:"aircraft,omitempty"`
}

// SubTabDef describes an optional secondary sub-tab inside a workspace tab.
type SubTabDef struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	CommandID string `json:"command_id"`
	PluginID  string `json:"plugin_id,omitempty"`
}

// DocTabDef describes one center document tab (workspace) in the IDE DocTabBar.
type DocTabDef struct {
	ID        string      `json:"id"`
	Label     string      `json:"label"`
	CommandID string      `json:"command_id"`
	LayoutKey string      `json:"layout_key"`
	PluginID  string      `json:"plugin_id,omitempty"`
	SubTabs   []SubTabDef `json:"sub_tabs,omitempty"`
}

// WorkspaceDef is an alias for DocTabDef for workspace-oriented callers.
type WorkspaceDef = DocTabDef

// VisibleWorkspaces filters workspaces and their sub-tabs, omitting any entry
// whose non-empty PluginID is not enabled according to isEnabled.
func VisibleWorkspaces(all []WorkspaceDef, isEnabled func(id string) bool) []WorkspaceDef {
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
	out := make([]WorkspaceDef, 0, len(all))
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

// DockDefaults defines initial dock visibility and sizing in dp.
type DockDefaults struct {
	ShowLeft       bool `json:"show_left"`
	ShowBottom     bool `json:"show_bottom"`
	ShowRight      bool `json:"show_right"`
	LeftWidthDp    int  `json:"left_width_dp,omitempty"`
	RightWidthDp   int  `json:"right_width_dp,omitempty"`
	BottomHeightDp int  `json:"bottom_height_dp,omitempty"`
}

// WorkspaceSchema defines document tabs and dock visibility defaults.
type WorkspaceSchema struct {
	DocTabs []DocTabDef   `json:"doc_tabs,omitempty"`
	Docks   *DockDefaults `json:"docks,omitempty"`
}

// UISchema is the complete declarative specification for Aperture's desktop IDE.
type UISchema struct {
	Menus        []MenuDef           `json:"menus,omitempty"`
	Toolbar      ToolbarSchema       `json:"toolbar,omitempty"`
	Primitives   []PrimitiveCategory `json:"primitives,omitempty"`
	PropertyGrid PropertyGridSchema  `json:"property_grid,omitempty"`
	Workspaces   WorkspaceSchema     `json:"workspaces,omitempty"`

	overridePath string
	sourceLabel  string
}

// SourceLabel returns a human-readable description of where this schema was loaded from.
func (s *UISchema) SourceLabel() string {
	if s == nil || s.sourceLabel == "" {
		return "embedded defaults"
	}
	return s.sourceLabel
}

// LoadDefault decodes all embedded default JSON schemas.
func LoadDefault() (*UISchema, error) {
	s := &UISchema{sourceLabel: "embedded defaults"}
	if err := loadEmbedded("defaults/menus.json", &s.Menus); err != nil {
		return nil, fmt.Errorf("load menus.json: %w", err)
	}
	if err := loadEmbedded("defaults/toolbar.json", &s.Toolbar); err != nil {
		return nil, fmt.Errorf("load toolbar.json: %w", err)
	}
	if err := loadEmbedded("defaults/primitives.json", &s.Primitives); err != nil {
		return nil, fmt.Errorf("load primitives.json: %w", err)
	}
	if err := loadEmbedded("defaults/property_grid.json", &s.PropertyGrid); err != nil {
		return nil, fmt.Errorf("load property_grid.json: %w", err)
	}
	if err := loadEmbedded("defaults/workspaces.json", &s.Workspaces); err != nil {
		return nil, fmt.Errorf("load workspaces.json: %w", err)
	}
	if s.Workspaces.Docks == nil {
		s.Workspaces.Docks = &DockDefaults{
			ShowLeft: true, ShowBottom: true, ShowRight: true,
			LeftWidthDp: 224, RightWidthDp: 276, BottomHeightDp: 148,
		}
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}

func loadEmbedded(path string, dst any) error {
	data, err := defaultFS.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

// ResolveOverridePath determines the override file path from an explicit argument,
// $APERTURE_UI_SCHEMA, or ~/.config/aperture/ui_schema.json.
func ResolveOverridePath(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if env := os.Getenv("APERTURE_UI_SCHEMA"); env != "" {
		return env
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "aperture", "ui_schema.json")
	}
	return ""
}

// LoadWithOverride loads embedded defaults and merges any JSON override found at
// path (or $APERTURE_UI_SCHEMA / ~/.config/aperture/ui_schema.json when path is empty).
// When path is explicitly provided and missing, an error is returned; when path is
// empty and default override files do not exist, embedded defaults are returned.
func LoadWithOverride(path string) (*UISchema, error) {
	base, err := LoadDefault()
	if err != nil {
		return nil, err
	}
	base.overridePath = path

	resolved := ResolveOverridePath(path)
	if resolved == "" {
		return base, nil
	}
	raw, err := readBoundedSchemaFile(resolved, maxSchemaOverrideBytes)
	if err != nil {
		if path == "" && errors.Is(err, os.ErrNotExist) {
			return base, nil
		}
		return nil, fmt.Errorf("read ui schema override %q: %w", resolved, err)
	}

	var over UISchema
	if err := json.Unmarshal(raw, &over); err != nil {
		return nil, fmt.Errorf("parse ui schema override %q: %w", resolved, err)
	}
	mergeSchema(base, &over)
	base.sourceLabel = "override:" + resolved
	if err := base.Validate(); err != nil {
		return nil, fmt.Errorf("validate merged schema %q: %w", resolved, err)
	}
	return base, nil
}

// Reload reloads the schema from disk using the same override path.
func (s *UISchema) Reload() (*UISchema, error) {
	if s == nil {
		return LoadWithOverride("")
	}
	return LoadWithOverride(s.overridePath)
}

func mergeSchema(base, over *UISchema) {
	if len(over.Menus) > 0 {
		base.Menus = over.Menus
	}
	if len(over.Toolbar.Groups) > 0 {
		base.Toolbar = over.Toolbar
	}
	if len(over.Primitives) > 0 {
		base.Primitives = over.Primitives
	}
	if len(over.PropertyGrid.Wing) > 0 {
		base.PropertyGrid.Wing = over.PropertyGrid.Wing
	}
	if len(over.PropertyGrid.Fuselage) > 0 {
		base.PropertyGrid.Fuselage = over.PropertyGrid.Fuselage
	}
	if len(over.PropertyGrid.Aircraft) > 0 {
		base.PropertyGrid.Aircraft = over.PropertyGrid.Aircraft
	}
	if len(over.Workspaces.DocTabs) > 0 {
		base.Workspaces.DocTabs = over.Workspaces.DocTabs
	}
	if over.Workspaces.Docks != nil {
		d := *over.Workspaces.Docks
		if d.LeftWidthDp <= 0 && base.Workspaces.Docks != nil {
			d.LeftWidthDp = base.Workspaces.Docks.LeftWidthDp
		}
		if d.RightWidthDp <= 0 && base.Workspaces.Docks != nil {
			d.RightWidthDp = base.Workspaces.Docks.RightWidthDp
		}
		if d.BottomHeightDp <= 0 && base.Workspaces.Docks != nil {
			d.BottomHeightDp = base.Workspaces.Docks.BottomHeightDp
		}
		base.Workspaces.Docks = &d
	}
}

// Validate checks structural integrity and unique identifiers across all sections.
func (s *UISchema) Validate() error {
	if s == nil {
		return errors.New("schema: nil UISchema")
	}
	if len(s.Menus) == 0 {
		return errors.New("schema: menus must not be empty")
	}
	if err := validateMenus(s.Menus); err != nil {
		return err
	}

	if len(s.Toolbar.Groups) == 0 {
		return errors.New("schema: toolbar groups must not be empty")
	}
	tbIDs := make(map[string]bool)
	for _, g := range s.Toolbar.Groups {
		for _, it := range g.Items {
			if it.ID == "" || it.CommandID == "" {
				return fmt.Errorf("schema: toolbar group %q has item missing id or command_id", g.ID)
			}
			if tbIDs[it.ID] {
				return fmt.Errorf("schema: duplicate toolbar item id %q", it.ID)
			}
			switch it.Kind {
			case "button", "toggle", "aircraft_picker":
			default:
				return fmt.Errorf("schema: invalid toolbar item kind %q for %q", it.Kind, it.ID)
			}
			tbIDs[it.ID] = true
		}
	}

	if len(s.Primitives) == 0 {
		return errors.New("schema: primitives must not be empty")
	}
	primIDs := make(map[string]bool)
	for _, cat := range s.Primitives {
		if cat.Category == "" {
			return errors.New("schema: primitive category with empty name")
		}
		for _, it := range cat.Items {
			if it.ID == "" || it.CommandID == "" {
				return fmt.Errorf("schema: primitive in %q missing id or command_id", cat.Category)
			}
			if primIDs[it.ID] {
				return fmt.Errorf("schema: duplicate primitive id %q", it.ID)
			}
			primIDs[it.ID] = true
		}
	}

	if err := validatePropCategories("wing", s.PropertyGrid.Wing, true); err != nil {
		return err
	}
	if err := validatePropCategories("fuselage", s.PropertyGrid.Fuselage, true); err != nil {
		return err
	}
	if err := validatePropCategories("aircraft", s.PropertyGrid.Aircraft, true); err != nil {
		return err
	}

	if len(s.Workspaces.DocTabs) == 0 {
		return errors.New("schema: workspaces.doc_tabs must not be empty")
	}
	tabIDs := make(map[string]bool)
	for _, t := range s.Workspaces.DocTabs {
		if t.ID == "" || t.Label == "" || t.CommandID == "" {
			return errors.New("schema: doc_tab missing id, label, or command_id")
		}
		if tabIDs[t.ID] {
			return fmt.Errorf("schema: duplicate doc_tab id %q", t.ID)
		}
		tabIDs[t.ID] = true
		subIDs := make(map[string]bool, len(t.SubTabs))
		for _, st := range t.SubTabs {
			if st.ID == "" || st.Label == "" || st.CommandID == "" {
				return fmt.Errorf("schema: doc_tab %q has sub_tab missing id, label, or command_id", t.ID)
			}
			if subIDs[st.ID] {
				return fmt.Errorf("schema: doc_tab %q has duplicate sub_tab id %q", t.ID, st.ID)
			}
			subIDs[st.ID] = true
		}
	}
	return nil
}

func readBoundedSchemaFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("schema override exceeds %d bytes", maxBytes)
	}
	return data, nil
}
