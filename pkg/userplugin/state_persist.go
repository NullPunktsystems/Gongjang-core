package userplugin

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

const maxPluginStateBytes = 256 << 10 // 256 KiB

// resolveStateFile returns the path to the JSON file storing plugin enable/disable
// overrides, or "" when persistence is disabled (StateFile == "-" or no roots).
func (m *Manager) resolveStateFile() string {
	if m == nil {
		return ""
	}
	sf := strings.TrimSpace(m.cfg.StateFile)
	if sf == "-" {
		return ""
	}
	if sf != "" {
		return sf
	}
	if len(m.cfg.Roots) == 0 {
		return ""
	}
	root0 := strings.TrimSpace(m.cfg.Roots[0])
	if root0 == "" {
		return ""
	}
	appID := strings.ToLower(strings.TrimSpace(m.cfg.AppID))
	if appID == "" {
		appID = "nullpunkt"
	}
	return filepath.Join(root0, appID+"-plugin-state.json")
}

// loadPersistedStateLocked loads persisted plugin enable/disable overrides once
// per Manager lifecycle. Caller must hold m.mu.Lock() (or be in NewManager).
func (m *Manager) loadPersistedStateLocked() {
	if m == nil || m.stateLoaded {
		return
	}
	m.stateLoaded = true
	path := m.resolveStateFile()
	if path == "" {
		return
	}
	raw, err := safeio.ReadFileBounded(path, maxPluginStateBytes)
	if err != nil {
		return
	}
	var states map[string]bool
	if err := json.Unmarshal(raw, &states); err != nil {
		return
	}
	if m.disabled == nil {
		m.disabled = make(map[string]bool, len(states))
	}
	for id, enabled := range states {
		if _, alreadySet := m.disabled[id]; !alreadySet {
			m.disabled[id] = !enabled
		}
	}
}

func (m *Manager) snapshotStateLocked() (string, map[string]bool) {
	path := m.resolveStateFile()
	if path == "" {
		return "", nil
	}
	out := make(map[string]bool, len(m.disabled))
	for id, isDisabled := range m.disabled {
		out[id] = !isDisabled
	}
	return path, out
}

// persistState atomically writes the current enable/disable overrides to disk.
// Must be called without holding m.mu.
func (m *Manager) persistState() {
	if m == nil {
		return
	}
	m.persistMu.Lock()
	defer m.persistMu.Unlock()

	m.mu.RLock()
	path, states := m.snapshotStateLocked()
	m.mu.RUnlock()
	if path == "" {
		return
	}
	if _, err := safeio.EnsureSafeDir(filepath.Dir(path)); err != nil {
		return
	}
	raw, err := json.MarshalIndent(states, "", "  ")
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	_ = safeio.WriteFileAtomic(path, raw, 0o600)
}
