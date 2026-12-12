package userplugin

import (
	"strings"
	"time"
)

// BuiltinSpec describes a first-party preinstalled opt-in plugin module
// (like Blender add-ons) that ships inside the host binary without an
// external entrypoint file.
type BuiltinSpec struct {
	Manifest       Manifest
	DefaultEnabled bool
	Contributes    []string
}

// RegisterBuiltin registers one or more first-party preinstalled built-in
// plugin modules on the Manager. Built-ins appear in List()/Get(), start
// disabled when DefaultEnabled is false, and preserve their enabled/disabled
// state across Reload().
func (m *Manager) RegisterBuiltin(specs ...BuiltinSpec) {
	if m == nil || len(specs) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.builtins == nil {
		m.builtins = make(map[string]BuiltinSpec)
	}
	if m.plugins == nil {
		m.plugins = make(map[string]*PluginRecord)
	}
	if m.disabled == nil {
		m.disabled = make(map[string]bool)
	}
	m.loadPersistedStateLocked()

	now := time.Now().UTC().Format(time.RFC3339)
	for _, spec := range specs {
		norm := m.normalizeBuiltinSpec(spec)
		if !norm.Manifest.SupportsApp(m.cfg.AppID) {
			continue
		}
		if norm.Manifest.ID == "" {
			continue
		}
		m.builtins[norm.Manifest.ID] = norm
		if _, hasState := m.disabled[norm.Manifest.ID]; !hasState {
			m.disabled[norm.Manifest.ID] = !norm.DefaultEnabled
		}
		m.plugins[norm.Manifest.ID] = m.buildBuiltinRecordLocked(norm, now)
	}
}

// IsEnabled reports whether plugin id is registered and currently enabled.
func (m *Manager) IsEnabled(id string) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.plugins[id]
	return ok && rec.Enabled
}

// SetOnChange registers a callback invoked immediately after Enable or Disable
// succeeds. The callback is invoked outside the Manager lock.
func (m *Manager) SetOnChange(fn func(id string, enabled bool)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = fn
}

func (m *Manager) normalizeBuiltinSpec(spec BuiltinSpec) BuiltinSpec {
	man := spec.Manifest
	if man.SchemaVersion <= 0 {
		man.SchemaVersion = 1
	}
	if man.Runtime == "" {
		man.Runtime = RuntimeBuiltin
	}
	if strings.TrimSpace(man.Version) == "" {
		man.Version = "1.0.0"
	}
	if len(man.Apps) == 0 {
		if strings.TrimSpace(m.cfg.AppID) != "" {
			man.Apps = []string{m.cfg.AppID}
		} else {
			man.Apps = []string{"*"}
		}
	}
	cp := BuiltinSpec{
		Manifest:       man,
		DefaultEnabled: spec.DefaultEnabled,
	}
	if len(spec.Contributes) > 0 {
		cp.Contributes = append([]string(nil), spec.Contributes...)
	}
	return cp
}

func (m *Manager) buildBuiltinRecordLocked(spec BuiltinSpec, loadedAt string) *PluginRecord {
	rec := &PluginRecord{
		Manifest:    spec.Manifest,
		Contributes: append([]string(nil), spec.Contributes...),
		LoadedAt:    loadedAt,
	}
	if err := spec.Manifest.Validate(); err != nil {
		rec.LoadError = err.Error()
		rec.Verified = false
		rec.Enabled = false
		return rec
	}
	rec.Verified = true
	rec.Enabled = !m.disabled[spec.Manifest.ID]
	return rec
}

func (m *Manager) applyBuiltinsLocked(target map[string]*PluginRecord, loadedAt string) {
	for id, spec := range m.builtins {
		if _, exists := target[id]; exists {
			continue
		}
		target[id] = m.buildBuiltinRecordLocked(spec, loadedAt)
	}
}
