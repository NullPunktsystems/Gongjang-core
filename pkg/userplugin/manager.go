package userplugin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

const maxPluginErrors = 8

// ManagerConfig configures a user plugin Manager.
type ManagerConfig struct {
	AppID        string   // e.g. "aperture", "trace", "keel", "camber"
	Roots        []string // Plugin root directories to scan
	StateFile    string   // Optional JSON file for persisted enable/disable state ("-" disables persistence)
	AllowExecRPC bool     // Explicit opt-in for exec-rpc subprocess plugins
	MaxSteps     int      // Script runtime step budget (default 10,000)
	RPCTimeout   time.Duration
}

// DefaultPluginRoots returns standard user & workspace plugin directories.
func DefaultPluginRoots(workspaceDir string) []string {
	var roots []string
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		roots = append(roots, filepath.Join(cfgDir, "nullpunkt", "plugins"))
	}
	if strings.TrimSpace(workspaceDir) != "" {
		roots = append(roots, filepath.Join(workspaceDir, ".nullpunkt", "plugins"))
	}
	return roots
}

// PluginRecord represents a discovered plugin, its runtime status, and fault history.
type PluginRecord struct {
	Manifest    Manifest `json:"manifest"`
	Dir         string   `json:"dir"`
	EntryPath   string   `json:"entry_path"`
	Contributes []string `json:"contributes,omitempty"`
	Enabled     bool     `json:"enabled"`
	Verified    bool     `json:"verified"`
	LoadError   string   `json:"load_error,omitempty"`
	LastErrors  []string `json:"last_errors,omitempty"`
	LoadedAt    string   `json:"loaded_at"`
}

// RegisteredCommand pairs a CommandContrib with its owning plugin ID.
type RegisteredCommand struct {
	PluginID string `json:"plugin_id"`
	CommandContrib
}

// RegisteredPanel pairs a PanelContrib with its owning plugin ID.
type RegisteredPanel struct {
	PluginID string `json:"plugin_id"`
	PanelContrib
}

// RegisteredExporter pairs an ExporterContrib with its owning plugin ID.
type RegisteredExporter struct {
	PluginID string `json:"plugin_id"`
	ExporterContrib
}

// RegisteredRule pairs a RuleContrib with its owning plugin ID.
type RegisteredRule struct {
	PluginID string `json:"plugin_id"`
	RuleContrib
}

// RegisteredMCPTool pairs an MCPToolContrib with its owning plugin ID.
type RegisteredMCPTool struct {
	PluginID string `json:"plugin_id"`
	MCPToolContrib
}

// PermissionAudit summarizes a plugin's requested permissions and safety posture.
type PermissionAudit struct {
	PluginID         string       `json:"plugin_id"`
	Runtime          RuntimeKind  `json:"runtime"`
	Permissions      []Permission `json:"permissions"`
	ExecRPCAllowed   bool         `json:"exec_rpc_allowed"`
	SHA256Configured bool         `json:"sha256_configured"`
	Verified         bool         `json:"verified"`
	Warnings         []string     `json:"warnings,omitempty"`
}

// ScaffoldSpec configures a generated starter user plugin.
type ScaffoldSpec struct {
	ID          string
	Name        string
	Author      string
	Description string
	Apps        []string
	Runtime     RuntimeKind
}

// Manager discovers, validates, enables/disables, hot-reloads, and safely executes user plugins.
type Manager struct {
	mu          sync.RWMutex
	persistMu   sync.Mutex
	cfg         ManagerConfig
	plugins     map[string]*PluginRecord
	builtins    map[string]BuiltinSpec
	disabled    map[string]bool
	stateLoaded bool
	onChange    func(id string, enabled bool)
	scriptRT    *ScriptRuntime
	rpcRT       *ExecRPCRuntime
}

// NewManager creates a Manager with cfg. Call Discover() to load plugins from cfg.Roots.
func NewManager(cfg ManagerConfig) *Manager {
	sr := DefaultScriptRuntime()
	if cfg.MaxSteps > 0 {
		sr.MaxSteps = cfg.MaxSteps
	}
	rr := DefaultExecRPCRuntime()
	if cfg.RPCTimeout > 0 {
		rr.Timeout = cfg.RPCTimeout
	}
	m := &Manager{
		cfg:      cfg,
		plugins:  make(map[string]*PluginRecord),
		builtins: make(map[string]BuiltinSpec),
		disabled: make(map[string]bool),
		scriptRT: sr,
		rpcRT:    rr,
	}
	m.loadPersistedStateLocked()
	return m
}

// AppID returns the host application identifier configured on this Manager.
func (m *Manager) AppID() string {
	if m == nil {
		return ""
	}
	return m.cfg.AppID
}

// Discover scans all configured roots for <dir>/plugin.json descriptors, validates
// manifests and SHA-256 digests, and registers matching plugins.
func (m *Manager) Discover() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadPersistedStateLocked()

	fresh := make(map[string]*PluginRecord)
	now := time.Now().UTC().Format(time.RFC3339)

	for _, root := range m.cfg.Roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("userplugin: read root %q: %w", root, err)
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			pDir := filepath.Join(root, ent.Name())
			manifestPath := filepath.Join(pDir, "plugin.json")
			raw, err := safeio.ReadFileBounded(manifestPath, 1<<20)
			if err != nil {
				continue
			}
			var man Manifest
			if err := json.Unmarshal(raw, &man); err != nil {
				continue
			}
			if !man.SupportsApp(m.cfg.AppID) {
				continue
			}
			rec := &PluginRecord{
				Manifest: man,
				Dir:      pDir,
				LoadedAt: now,
			}
			if err := man.Validate(); err != nil {
				rec.LoadError = err.Error()
				rec.Enabled = false
				if man.ID != "" {
					fresh[man.ID] = rec
				}
				continue
			}
			entryPath, err := ResolveEntrypoint(pDir, man.Entrypoint)
			if err != nil {
				rec.LoadError = err.Error()
				rec.Enabled = false
				fresh[man.ID] = rec
				continue
			}
			rec.EntryPath = entryPath
			if err := VerifyEntrypointSHA256(entryPath, man.SHA256); err != nil {
				rec.LoadError = err.Error()
				rec.Enabled = false
				fresh[man.ID] = rec
				continue
			}
			rec.Verified = true
			if man.Runtime == RuntimeExecRPC && !m.cfg.AllowExecRPC {
				rec.Enabled = false
				rec.LoadError = "exec-rpc runtime requires AllowExecRPC opt-in"
			} else {
				rec.Enabled = !m.disabled[man.ID]
			}
			fresh[man.ID] = rec
		}
	}
	m.applyBuiltinsLocked(fresh, now)
	m.plugins = fresh
	return nil
}

// Reload re-scans all configured roots while preserving user enable/disable state.
func (m *Manager) Reload() error {
	return m.Discover()
}

// List returns all discovered PluginRecords sorted deterministically by ID.
func (m *Manager) List() []PluginRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PluginRecord, 0, len(m.plugins))
	for _, rec := range m.plugins {
		out = append(out, cloneRecord(rec))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.ID < out[j].Manifest.ID })
	return out
}

// Get returns a copy of the PluginRecord for id.
func (m *Manager) Get(id string) (PluginRecord, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.plugins[id]
	if !ok {
		return PluginRecord{}, false
	}
	return cloneRecord(rec), true
}

// Enable enables a verified plugin and notifies any registered onChange callback.
func (m *Manager) Enable(id string) error {
	m.mu.Lock()
	rec, ok := m.plugins[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	if !rec.Verified {
		msg := rec.LoadError
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrInvalidManifest, msg)
	}
	if rec.Manifest.Runtime == RuntimeExecRPC && !m.cfg.AllowExecRPC {
		m.mu.Unlock()
		return fmt.Errorf("%w: exec-rpc disabled in host config", ErrPermissionDenied)
	}
	m.disabled[id] = false
	rec.Enabled = true
	cb := m.onChange
	m.mu.Unlock()
	m.persistState()
	if cb != nil {
		cb(id, true)
	}
	return nil
}

// Disable disables plugin id without uninstalling it and notifies any registered onChange callback.
func (m *Manager) Disable(id string) error {
	m.mu.Lock()
	rec, ok := m.plugins[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	m.disabled[id] = true
	rec.Enabled = false
	cb := m.onChange
	m.mu.Unlock()
	m.persistState()
	if cb != nil {
		cb(id, false)
	}
	return nil
}

// AuditPermissions returns a structured security audit for plugin id.
func (m *Manager) AuditPermissions(id string) (PermissionAudit, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.plugins[id]
	if !ok {
		return PermissionAudit{}, fmt.Errorf("%w: %q", ErrPluginNotFound, id)
	}
	aud := PermissionAudit{
		PluginID:         id,
		Runtime:          rec.Manifest.Runtime,
		Permissions:      append([]Permission(nil), rec.Manifest.Permissions...),
		ExecRPCAllowed:   m.cfg.AllowExecRPC,
		SHA256Configured: rec.Manifest.SHA256 != "",
		Verified:         rec.Verified,
	}
	if rec.Manifest.SHA256 == "" && rec.Manifest.Runtime != RuntimeBuiltin {
		aud.Warnings = append(aud.Warnings, "no sha256 digest pinned in plugin.json")
	}
	if rec.Manifest.Runtime == RuntimeExecRPC {
		aud.Warnings = append(aud.Warnings, "exec-rpc runs out-of-process subprocess")
	}
	if rec.LoadError != "" {
		aud.Warnings = append(aud.Warnings, rec.LoadError)
	}
	return aud, nil
}

// Commands returns all CommandContribs from enabled plugins.
func (m *Manager) Commands() []RegisteredCommand {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []RegisteredCommand
	for _, rec := range m.sortedEnabledLocked() {
		for _, c := range rec.Manifest.Commands {
			out = append(out, RegisteredCommand{PluginID: rec.Manifest.ID, CommandContrib: c})
		}
	}
	return out
}

// Panels returns all PanelContribs from enabled plugins.
func (m *Manager) Panels() []RegisteredPanel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []RegisteredPanel
	for _, rec := range m.sortedEnabledLocked() {
		for _, p := range rec.Manifest.Panels {
			out = append(out, RegisteredPanel{PluginID: rec.Manifest.ID, PanelContrib: p})
		}
	}
	return out
}

// Exporters returns all ExporterContribs from enabled plugins.
func (m *Manager) Exporters() []RegisteredExporter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []RegisteredExporter
	for _, rec := range m.sortedEnabledLocked() {
		for _, e := range rec.Manifest.Exporters {
			out = append(out, RegisteredExporter{PluginID: rec.Manifest.ID, ExporterContrib: e})
		}
	}
	return out
}

// Rules returns all RuleContribs from enabled plugins.
func (m *Manager) Rules() []RegisteredRule {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []RegisteredRule
	for _, rec := range m.sortedEnabledLocked() {
		for _, r := range rec.Manifest.Rules {
			out = append(out, RegisteredRule{PluginID: rec.Manifest.ID, RuleContrib: r})
		}
	}
	return out
}

// MCPTools returns all MCPToolContribs from enabled plugins.
func (m *Manager) MCPTools() []RegisteredMCPTool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []RegisteredMCPTool
	for _, rec := range m.sortedEnabledLocked() {
		for _, t := range rec.Manifest.MCPTools {
			out = append(out, RegisteredMCPTool{PluginID: rec.Manifest.ID, MCPToolContrib: t})
		}
	}
	return out
}

// RunCommand executes cmdID on pluginID with fault isolation and error recording.
func (m *Manager) RunCommand(ctx context.Context, pluginID, cmdID string, modelJSON json.RawMessage, args map[string]any) (*HookResult, error) {
	rec, err := m.requireEnabled(pluginID)
	if err != nil {
		return nil, err
	}
	var hook string
	for _, c := range rec.Manifest.Commands {
		if c.ID == cmdID {
			hook = c.Hook
			break
		}
	}
	if hook == "" {
		return nil, fmt.Errorf("userplugin: command %q not found in %q", cmdID, pluginID)
	}
	return m.execHook(ctx, rec, hook, modelJSON, args)
}

// RunRule executes ruleID on pluginID and returns emitted RuleFindings.
func (m *Manager) RunRule(ctx context.Context, pluginID, ruleID string, modelJSON json.RawMessage) ([]RuleFinding, error) {
	rec, err := m.requireEnabled(pluginID)
	if err != nil {
		return nil, err
	}
	var hook string
	for _, r := range rec.Manifest.Rules {
		if r.ID == ruleID {
			hook = r.Hook
			break
		}
	}
	if hook == "" {
		return nil, fmt.Errorf("userplugin: rule %q not found in %q", ruleID, pluginID)
	}
	res, err := m.execHook(ctx, rec, hook, modelJSON, nil)
	if err != nil {
		return nil, err
	}
	return res.Findings, nil
}

// RunExport executes exporterID on pluginID and returns the ExportArtifact.
func (m *Manager) RunExport(ctx context.Context, pluginID, exporterID string, modelJSON json.RawMessage, args map[string]any) (*ExportArtifact, error) {
	rec, err := m.requireEnabled(pluginID)
	if err != nil {
		return nil, err
	}
	var hook string
	for _, e := range rec.Manifest.Exporters {
		if e.ID == exporterID {
			hook = e.Hook
			break
		}
	}
	if hook == "" {
		return nil, fmt.Errorf("userplugin: exporter %q not found in %q", exporterID, pluginID)
	}
	res, err := m.execHook(ctx, rec, hook, modelJSON, args)
	if err != nil {
		return nil, err
	}
	if res.Export == nil {
		return nil, fmt.Errorf("userplugin: exporter %q produced no artifact", exporterID)
	}
	return res.Export, nil
}

// Scaffold generates a ready-to-use starter plugin in parentDir/<spec.ID>/ with
// computed SHA-256 integrity hash, working entrypoint, and README.md.
func (m *Manager) Scaffold(parentDir string, spec ScaffoldSpec) (string, error) {
	if !idSlugRE.MatchString(spec.ID) {
		return "", fmt.Errorf("%w: invalid scaffold id %q", ErrInvalidManifest, spec.ID)
	}
	if spec.Name == "" {
		spec.Name = spec.ID
	}
	if spec.Author == "" {
		spec.Author = "Nullpunkt User"
	}
	if len(spec.Apps) == 0 {
		if m.cfg.AppID != "" {
			spec.Apps = []string{m.cfg.AppID}
		} else {
			spec.Apps = []string{"*"}
		}
	}
	if spec.Runtime == "" {
		spec.Runtime = RuntimeScript
	}

	pluginDir := filepath.Join(parentDir, spec.ID)
	if _, err := safeio.EnsureSafeDir(pluginDir); err != nil {
		return "", fmt.Errorf("userplugin scaffold dir: %w", err)
	}

	var entryName, entryBody string
	perms := []Permission{PermReadModel, PermRegisterCommands, PermRegisterRule}
	switch spec.Runtime {
	case RuntimeJSONPack:
		entryName = "main.json"
		entryBody = "{\n  \"hooks\": {\n    \"run_check\": {\n      \"props\": {\"checked_by\": \"" + spec.ID + "\"},\n      \"metrics\": {\"score\": 100},\n      \"logs\": [\"json-pack hook executed\"]\n    }\n  }\n}\n"
	case RuntimeExecRPC:
		entryName = "plugin.py"
		perms = append(perms, PermExecSubprocess)
		entryBody = "#!/usr/bin/env python3\nimport json, sys\nreq = json.loads(sys.stdin.readline())\nprint(json.dumps({\"jsonrpc\": \"2.0\", \"id\": req.get(\"id\", 1), \"result\": {\"ok\": True, \"logs\": [\"exec-rpc ok\"]}}))\n"
	default:
		spec.Runtime = RuntimeScript
		entryName = "hook.npscript"
		entryBody = "hook run_check:\n  set_prop checked_by " + spec.ID + "\n  compute_metric score 100\n  log starter script executed\n"
	}

	entryPath := filepath.Join(pluginDir, entryName)
	if err := safeio.WriteFileAtomic(entryPath, []byte(entryBody), 0o600); err != nil {
		return "", err
	}
	digest, err := ComputeFileSHA256(entryPath)
	if err != nil {
		return "", err
	}

	man := Manifest{
		SchemaVersion: 1,
		ID:            spec.ID,
		Name:          spec.Name,
		Version:       "0.1.0",
		Author:        spec.Author,
		Description:   spec.Description,
		Apps:          spec.Apps,
		Runtime:       spec.Runtime,
		Entrypoint:    entryName,
		SHA256:        digest,
		Permissions:   perms,
		Commands: []CommandContrib{
			{ID: "run_check", Title: spec.Name + ": Run Check", Category: "Plugins", Hook: "run_check"},
		},
		Rules: []RuleContrib{
			{ID: "check_rule", Severity: "warning", Category: "Custom", Description: "Starter audit rule", Hook: "run_check"},
		},
	}
	manBytes, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return "", err
	}
	manBytes = append(manBytes, '\n')
	if err := safeio.WriteFileAtomic(filepath.Join(pluginDir, "plugin.json"), manBytes, 0o600); err != nil {
		return "", err
	}
	readme := fmt.Sprintf("# %s (%s)\n\nRuntime: `%s`\nEntrypoint: `%s`\n", spec.Name, spec.ID, spec.Runtime, entryName)
	if err := safeio.WriteFileAtomic(filepath.Join(pluginDir, "README.md"), []byte(readme), 0o600); err != nil {
		return "", err
	}
	return pluginDir, nil
}

func (m *Manager) requireEnabled(pluginID string) (PluginRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.plugins[pluginID]
	if !ok {
		return PluginRecord{}, fmt.Errorf("%w: %q", ErrPluginNotFound, pluginID)
	}
	if !rec.Enabled {
		return PluginRecord{}, fmt.Errorf("%w: %q", ErrPluginDisabled, pluginID)
	}
	return cloneRecord(rec), nil
}

func (m *Manager) execHook(ctx context.Context, rec PluginRecord, hook string, modelJSON json.RawMessage, args map[string]any) (*HookResult, error) {
	params, _ := m.GetParams(rec.Manifest.ID)
	hctx := HookContext{
		AppID:     m.cfg.AppID,
		PluginID:  rec.Manifest.ID,
		Hook:      hook,
		ModelJSON: modelJSON,
		Args:      args,
		Params:    params,
	}
	var res *HookResult
	var err error
	switch rec.Manifest.Runtime {
	case RuntimeJSONPack:
		raw, rErr := safeio.ReadFileBounded(rec.EntryPath, maxEntrypointBytes)
		if rErr != nil {
			err = rErr
		} else {
			res, err = RunJSONPack(raw, hctx)
		}
	case RuntimeScript:
		raw, rErr := safeio.ReadFileBounded(rec.EntryPath, maxEntrypointBytes)
		if rErr != nil {
			err = rErr
		} else {
			res, err = m.scriptRT.Run(string(raw), hctx)
		}
	case RuntimeExecRPC:
		if !m.cfg.AllowExecRPC {
			err = fmt.Errorf("%w: exec-rpc disabled", ErrPermissionDenied)
		} else {
			res, err = m.rpcRT.Run(ctx, rec.Dir, rec.EntryPath, hctx)
		}
	default:
		err = fmt.Errorf("unsupported runtime %q", rec.Manifest.Runtime)
	}
	if err != nil {
		m.recordError(rec.Manifest.ID, err.Error())
		return nil, err
	}
	return res, nil
}

func (m *Manager) recordError(pluginID, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.plugins[pluginID]
	if !ok {
		return
	}
	rec.LastErrors = append(rec.LastErrors, msg)
	if len(rec.LastErrors) > maxPluginErrors {
		rec.LastErrors = append([]string(nil), rec.LastErrors[len(rec.LastErrors)-maxPluginErrors:]...)
	}
}

func (m *Manager) sortedEnabledLocked() []*PluginRecord {
	out := make([]*PluginRecord, 0, len(m.plugins))
	for _, rec := range m.plugins {
		if rec.Enabled {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.ID < out[j].Manifest.ID })
	return out
}

func cloneRecord(r *PluginRecord) PluginRecord {
	cp := *r
	if len(r.Contributes) > 0 {
		cp.Contributes = append([]string(nil), r.Contributes...)
	}
	if len(r.LastErrors) > 0 {
		cp.LastErrors = append([]string(nil), r.LastErrors...)
	}
	return cp
}
