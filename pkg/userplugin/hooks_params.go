package userplugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// HookEvent identifies a host application lifecycle event a plugin can subscribe to.
type HookEvent string

const (
	EventOnLoad    HookEvent = "on_load"
	EventOnSave    HookEvent = "on_save"
	EventOnExport  HookEvent = "on_export"
	EventOnDRC     HookEvent = "on_drc"
	EventOnSolve   HookEvent = "on_solve"
	EventOnPartAdd HookEvent = "on_part_add"
	EventOnRoute   HookEvent = "on_route"
)

var validHookEvents = map[HookEvent]bool{
	EventOnLoad:    true,
	EventOnSave:    true,
	EventOnExport:  true,
	EventOnDRC:     true,
	EventOnSolve:   true,
	EventOnPartAdd: true,
	EventOnRoute:   true,
}

// HookSpec binds a lifecycle Event to a plugin Command/hook with deterministic Priority.
type HookSpec struct {
	Event    HookEvent `json:"event"`
	Command  string    `json:"command"`
	Priority int       `json:"priority,omitempty"` // Lower runs first (default 100)
}

// Validate checks HookSpec fields.
func (h HookSpec) Validate() error {
	if !validHookEvents[h.Event] {
		return fmt.Errorf("%w: unknown hook event %q", ErrInvalidManifest, h.Event)
	}
	if strings.TrimSpace(h.Command) == "" {
		return fmt.Errorf("%w: hook command is required for event %q", ErrInvalidManifest, h.Event)
	}
	return nil
}

// ParamType classifies a typed plugin configuration parameter.
type ParamType string

const (
	ParamNumber ParamType = "number"
	ParamBool   ParamType = "bool"
	ParamString ParamType = "string"
	ParamEnum   ParamType = "enum"
)

// ParamSpec declares a user-configurable typed parameter on a plugin Manifest.
type ParamSpec struct {
	Key     string    `json:"key"`
	Label   string    `json:"label"`
	Type    ParamType `json:"type"` // number | bool | string | enum
	Default any       `json:"default"`
	Min     *float64  `json:"min,omitempty"`
	Max     *float64  `json:"max,omitempty"`
	Options []string  `json:"options,omitempty"` // required when Type == enum
}

// Validate checks ParamSpec schema integrity.
func (p ParamSpec) Validate() error {
	if strings.TrimSpace(p.Key) == "" {
		return fmt.Errorf("%w: param key is required", ErrInvalidManifest)
	}
	switch p.Type {
	case ParamNumber, ParamBool, ParamString:
	case ParamEnum:
		if len(p.Options) == 0 {
			return fmt.Errorf("%w: enum param %q requires non-empty options", ErrInvalidManifest, p.Key)
		}
	default:
		return fmt.Errorf("%w: unknown param type %q on %q", ErrInvalidManifest, p.Type, p.Key)
	}
	return nil
}

func (p ParamSpec) coerceAndValidate(val any) (any, error) {
	switch p.Type {
	case ParamNumber:
		var f float64
		switch v := val.(type) {
		case float64:
			f = v
		case float32:
			f = float64(v)
		case int:
			f = float64(v)
		case int64:
			f = float64(v)
		case json.Number:
			var err error
			f, err = v.Float64()
			if err != nil {
				return nil, fmt.Errorf("param %q expects number: %w", p.Key, err)
			}
		default:
			return nil, fmt.Errorf("param %q expects number, got %T", p.Key, val)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("param %q must be finite", p.Key)
		}
		if p.Min != nil && f < *p.Min {
			f = *p.Min
		}
		if p.Max != nil && f > *p.Max {
			f = *p.Max
		}
		return f, nil
	case ParamBool:
		b, ok := val.(bool)
		if !ok {
			return nil, fmt.Errorf("param %q expects bool, got %T", p.Key, val)
		}
		return b, nil
	case ParamString:
		s, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("param %q expects string, got %T", p.Key, val)
		}
		return s, nil
	case ParamEnum:
		s, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("param %q expects enum string, got %T", p.Key, val)
		}
		for _, opt := range p.Options {
			if opt == s {
				return s, nil
			}
		}
		return nil, fmt.Errorf("param %q value %q not in allowed options %v", p.Key, s, p.Options)
	default:
		return val, nil
	}
}

// DispatchHook invokes all enabled plugins subscribing to event in deterministic
// priority order with per-plugin fault isolation.
func (m *Manager) DispatchHook(ctx context.Context, event HookEvent, payloadJSON json.RawMessage) ([]HookResult, error) {
	if !validHookEvents[event] {
		return nil, fmt.Errorf("userplugin: unknown lifecycle event %q", event)
	}
	type hookBinding struct {
		rec      PluginRecord
		command  string
		priority int
	}

	m.mu.RLock()
	var bindings []hookBinding
	for _, rec := range m.plugins {
		if !rec.Enabled {
			continue
		}
		for _, h := range rec.Manifest.Hooks {
			if h.Event == event {
				prio := h.Priority
				if prio == 0 {
					prio = 100
				}
				bindings = append(bindings, hookBinding{
					rec:      cloneRecord(rec),
					command:  h.Command,
					priority: prio,
				})
			}
		}
	}
	m.mu.RUnlock()

	sort.Slice(bindings, func(i, j int) bool {
		if bindings[i].priority != bindings[j].priority {
			return bindings[i].priority < bindings[j].priority
		}
		if bindings[i].rec.Manifest.ID != bindings[j].rec.Manifest.ID {
			return bindings[i].rec.Manifest.ID < bindings[j].rec.Manifest.ID
		}
		return bindings[i].command < bindings[j].command
	})

	results := make([]HookResult, 0, len(bindings))
	for _, b := range bindings {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		hookName := b.command
		for _, c := range b.rec.Manifest.Commands {
			if c.ID == b.command && c.Hook != "" {
				hookName = c.Hook
				break
			}
		}
		res, err := m.execHook(ctx, b.rec, hookName, payloadJSON, nil)
		if err != nil {
			// Fault isolation: record error on failing plugin and continue sibling hooks.
			results = append(results, HookResult{
				OK:   false,
				Logs: []string{fmt.Sprintf("plugin %s hook %s failed: %v", b.rec.Manifest.ID, b.command, err)},
			})
			continue
		}
		if res != nil {
			results = append(results, *res)
		}
	}
	return results, nil
}

func configFilePath(pluginDir string) string {
	return filepath.Join(pluginDir, ".config.json")
}

// GetParams returns the resolved parameter map for plugin id (Manifest defaults
// overlaid with persisted <pluginDir>/.config.json overrides).
func (m *Manager) GetParams(id string) (map[string]any, error) {
	m.mu.RLock()
	rec, ok := m.plugins[id]
	if !ok {
		m.mu.RUnlock()
		return nil, fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	dir := rec.Dir
	specs := append([]ParamSpec(nil), rec.Manifest.Params...)
	m.mu.RUnlock()

	out := make(map[string]any, len(specs))
	specByKey := make(map[string]ParamSpec, len(specs))
	for _, sp := range specs {
		out[sp.Key] = sp.Default
		specByKey[sp.Key] = sp
	}
	if strings.TrimSpace(dir) == "" {
		return out, nil
	}

	raw, err := safeio.ReadFileBounded(configFilePath(dir), 256<<10)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return out, fmt.Errorf("userplugin: read config for %q: %w", id, err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		return out, nil
	}
	for k, v := range saved {
		if sp, exists := specByKey[k]; exists {
			if coerced, err := sp.coerceAndValidate(v); err == nil {
				out[k] = coerced
			}
		}
	}
	return out, nil
}

// SetParam validates and persists a single parameter override to <pluginDir>/.config.json.
func (m *Manager) SetParam(id, key string, val any) error {
	m.mu.RLock()
	rec, ok := m.plugins[id]
	if !ok {
		m.mu.RUnlock()
		return fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	dir := rec.Dir
	var target *ParamSpec
	for i := range rec.Manifest.Params {
		if rec.Manifest.Params[i].Key == key {
			cp := rec.Manifest.Params[i]
			target = &cp
			break
		}
	}
	m.mu.RUnlock()

	if target == nil {
		return fmt.Errorf("userplugin: unknown parameter %q on plugin %q", key, id)
	}
	coerced, err := target.coerceAndValidate(val)
	if err != nil {
		return err
	}

	cur, err := m.GetParams(id)
	if err != nil {
		return err
	}
	cur[key] = coerced
	return writeParamsFile(dir, cur)
}

// ResetParams resets all parameters on plugin id back to their manifest defaults.
func (m *Manager) ResetParams(id string) error {
	m.mu.RLock()
	rec, ok := m.plugins[id]
	if !ok {
		m.mu.RUnlock()
		return fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	dir := rec.Dir
	defaults := make(map[string]any, len(rec.Manifest.Params))
	for _, sp := range rec.Manifest.Params {
		defaults[sp.Key] = sp.Default
	}
	m.mu.RUnlock()
	return writeParamsFile(dir, defaults)
}

func writeParamsFile(pluginDir string, vals map[string]any) error {
	if strings.TrimSpace(pluginDir) == "" {
		return nil
	}
	raw, err := json.MarshalIndent(vals, "", "  ")
	if err != nil {
		return fmt.Errorf("userplugin: encode params: %w", err)
	}
	raw = append(raw, '\n')
	if err := safeio.WriteFileAtomic(configFilePath(pluginDir), raw, 0o600); err != nil {
		return fmt.Errorf("userplugin: write params: %w", err)
	}
	return nil
}
