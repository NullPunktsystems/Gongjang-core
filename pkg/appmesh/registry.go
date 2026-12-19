// Package appmesh provides zero-daemon live cross-app synchronization,
// cross-app menu contribution discovery, and one-click deep-link launching
// across Nullpunkt engineering applications.
//
// Whichever application opens first automatically bootstraps an embedded local
// Unix-socket broker silently in the background; if that host app closes, any
// remaining peer app automatically elects itself as the new broker and restores
// all live-sync subscriptions without user intervention.
package appmesh

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// MenuContribution declares a menu item or context-menu action that one app
// contributes into other Nullpunkt applications (for example, "Edit PCB in Trace…"
// appearing inside Aperture's top Apps menu and on any .np-board hardware item).
type MenuContribution struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	MenuPath     string   `json:"menu_path"`     // e.g. "Apps", "Tools/Electronics", "Context/np-board"
	TargetAppID  string   `json:"target_app_id"` // e.g. "trace", "aperture"
	Action       string   `json:"action"`        // e.g. "open_board", "run_iron_bird", "focus"
	AcceptsTypes []string `json:"accepts_types,omitempty"`
	IconHint     string   `json:"icon_hint,omitempty"`
	Shortcut     string   `json:"shortcut,omitempty"`
	Description  string   `json:"description,omitempty"`
}

// Accepts reports whether this contribution applies to entityType (empty or "*" matches all).
func (m MenuContribution) Accepts(entityType string) bool {
	want := strings.ToLower(strings.TrimSpace(entityType))
	if want == "" || want == "*" {
		return true
	}
	if len(m.AcceptsTypes) == 0 {
		return true
	}
	for _, t := range m.AcceptsTypes {
		lt := strings.ToLower(strings.TrimSpace(t))
		if lt == "*" || lt == want {
			return true
		}
	}
	return false
}

// AppManifest describes an installed Nullpunkt app and the cross-app menus it
// registers for discovery by sibling applications.
type AppManifest struct {
	AppID       string             `json:"app_id"`
	DisplayName string             `json:"display_name"`
	Version     string             `json:"version"`
	Executable  string             `json:"executable"`
	Args        []string           `json:"args,omitempty"`
	Domain      string             `json:"domain,omitempty"`
	Menus       []MenuContribution `json:"menus,omitempty"`
	UpdatedAt   time.Time          `json:"updated_at"`
}

// ResolvedMenu pairs a foreign MenuContribution with live process state so UI
// toolbars and context menus can show whether the target app is already live
// (instant focus/sync) or will be launched on demand.
type ResolvedMenu struct {
	MenuContribution
	AppDisplayName string   `json:"app_display_name"`
	Executable     string   `json:"executable"`
	Args           []string `json:"args,omitempty"`
	Running        bool     `json:"running"`
	PID            int      `json:"pid,omitempty"`
}

// DefaultRegistryDir returns the per-user app manifest registry directory.
func DefaultRegistryDir() string {
	if env := strings.TrimSpace(os.Getenv("NULLPUNKT_APP_REGISTRY")); env != "" {
		return env
	}
	if cfg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); cfg != "" {
		return filepath.Join(cfg, "nullpunkt", "apps")
	}
	if cfg, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfg) != "" {
		return filepath.Join(cfg, "nullpunkt", "apps")
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return filepath.Join(os.TempDir(), "nullpunkt-apps")
	}
	return filepath.Join(home, ".config", "nullpunkt", "apps")
}

// ManifestStore persists per-app manifests atomically so apps can expose menu
// actions to sibling apps even when not currently running.
type ManifestStore struct {
	dir string
}

// NewManifestStore creates a ManifestStore rooted at dir (or DefaultRegistryDir).
func NewManifestStore(dir string) *ManifestStore {
	if strings.TrimSpace(dir) == "" {
		dir = DefaultRegistryDir()
	}
	return &ManifestStore{dir: dir}
}

// Dir returns the manifest store directory path.
func (s *ManifestStore) Dir() string {
	return s.dir
}

func sanitizeAppID(id string) (string, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" || len(id) > 64 {
		return "", errors.New("appmesh: invalid app_id")
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return "", fmt.Errorf("appmesh: app_id %q contains invalid character %q", id, r)
		}
	}
	return id, nil
}

// Save atomically writes m to <dir>/<app_id>.json with user-only permissions.
func (s *ManifestStore) Save(m AppManifest) error {
	appID, err := sanitizeAppID(m.AppID)
	if err != nil {
		return err
	}
	m.AppID = appID
	if strings.TrimSpace(m.DisplayName) == "" {
		m.DisplayName = appID
	}
	if m.UpdatedAt.IsZero() {
		m.UpdatedAt = time.Now().UTC()
	}
	for i := range m.Menus {
		if strings.TrimSpace(m.Menus[i].TargetAppID) == "" {
			m.Menus[i].TargetAppID = appID
		}
		if strings.TrimSpace(m.Menus[i].MenuPath) == "" {
			m.Menus[i].MenuPath = "Apps"
		}
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("appmesh: create registry dir: %w", err)
	}
	raw, err := fastjson.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dst := filepath.Join(s.dir, appID+".json")
	tmp, err := os.CreateTemp(s.dir, appID+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// LoadAll returns all valid app manifests sorted by AppID.
func (s *ManifestStore) LoadAll() ([]AppManifest, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]AppManifest, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, err := safeio.ReadFileBounded(filepath.Join(s.dir, ent.Name()), 4<<20)
		if err != nil {
			continue
		}
		var m AppManifest
		if err := fastjson.Unmarshal(raw, &m); err != nil || strings.TrimSpace(m.AppID) == "" {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AppID < out[j].AppID })
	return out, nil
}
