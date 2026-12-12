// Package userplugin implements Gongjang-core's sandboxed, cross-app User Plugin
// Platform shared across Aperture, Trace, Keel, and Camber. It supports three
// runtime modes (declarative json-pack, step-budgeted sandboxed script, and
// explicit opt-in out-of-process exec-rpc), SHA-256 integrity verification,
// path-traversal protection, fault isolation, hot-reload, and plugin scaffolding.
package userplugin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// RuntimeKind selects how a user plugin executes hooks.
type RuntimeKind string

const (
	RuntimeJSONPack RuntimeKind = "json-pack"
	RuntimeScript   RuntimeKind = "script"
	RuntimeExecRPC  RuntimeKind = "exec-rpc"
	RuntimeBuiltin  RuntimeKind = "builtin"
)

// Permission declares a capability requested by a user plugin.
type Permission string

const (
	PermReadModel        Permission = "read_model"
	PermWriteModel       Permission = "write_model"
	PermRegisterCommands Permission = "register_commands"
	PermRegisterPanel    Permission = "register_panel"
	PermRegisterExporter Permission = "register_exporter"
	PermRegisterRule     Permission = "register_rule"
	PermRegisterMCPTool  Permission = "register_mcp_tool"
	PermReadMaterials    Permission = "read_materials"
	PermExecSubprocess   Permission = "exec_subprocess"
)

var validPermissions = map[Permission]bool{
	PermReadModel:        true,
	PermWriteModel:       true,
	PermRegisterCommands: true,
	PermRegisterPanel:    true,
	PermRegisterExporter: true,
	PermRegisterRule:     true,
	PermRegisterMCPTool:  true,
	PermReadMaterials:    true,
	PermExecSubprocess:   true,
}

// Sentinel errors returned by validation and runtime operations.
var (
	ErrInvalidManifest  = errors.New("userplugin: invalid manifest")
	ErrPluginNotFound   = errors.New("userplugin: plugin not found")
	ErrPluginDisabled   = errors.New("userplugin: plugin disabled")
	ErrPermissionDenied = errors.New("userplugin: permission denied")
	ErrIntegrityFailed  = errors.New("userplugin: sha256 integrity mismatch")
	ErrStepBudget       = errors.New("userplugin: script step budget exceeded")
)

var (
	idSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)
	semverRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([\-+][A-Za-z0-9.\-]+)?$`)
	sha256RE = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
)

// CommandContrib declares a command contributed to the host command palette / toolbar.
type CommandContrib struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Category string `json:"category,omitempty"`
	Shortcut string `json:"shortcut,omitempty"`
	Hook     string `json:"hook"`
}

// PanelContrib declares a declarative inspector/dock panel contributed by a plugin.
type PanelContrib struct {
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	Dock       string          `json:"dock,omitempty"` // left, right, bottom
	SchemaJSON json.RawMessage `json:"schema_json,omitempty"`
}

// ExporterContrib declares a custom export format handler.
type ExporterContrib struct {
	ID        string `json:"id"`
	Format    string `json:"format"`
	Extension string `json:"extension"`
	Hook      string `json:"hook"`
}

// RuleContrib declares a custom DFM/DRC/audit rule executed against model JSON.
type RuleContrib struct {
	ID          string `json:"id"`
	Severity    string `json:"severity"` // info, warning, error
	Category    string `json:"category,omitempty"`
	Description string `json:"description,omitempty"`
	Hook        string `json:"hook"`
}

// MCPToolContrib declares a custom MCP tool contributed by the plugin.
type MCPToolContrib struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema,omitempty"`
	Hook        string          `json:"hook"`
}

// Manifest is the canonical plugin.json descriptor for a Nullpunkt user plugin.
type Manifest struct {
	SchemaVersion  int               `json:"schema_version"`
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Version        string            `json:"version"`
	Author         string            `json:"author,omitempty"`
	Description    string            `json:"description,omitempty"`
	Apps           []string          `json:"apps"` // e.g. ["aperture"], ["trace"], ["*"]
	Runtime        RuntimeKind       `json:"runtime"`
	Entrypoint     string            `json:"entrypoint"`
	SHA256         string            `json:"sha256,omitempty"`
	MinCoreVersion string            `json:"min_core_version,omitempty"`
	Permissions    []Permission      `json:"permissions,omitempty"`
	Commands       []CommandContrib  `json:"commands,omitempty"`
	Panels         []PanelContrib    `json:"panels,omitempty"`
	Exporters      []ExporterContrib `json:"exporters,omitempty"`
	Rules          []RuleContrib     `json:"rules,omitempty"`
	MCPTools       []MCPToolContrib  `json:"mcp_tools,omitempty"`
	Hooks          []HookSpec        `json:"hooks,omitempty"`
	Params         []ParamSpec       `json:"params,omitempty"`
}

// Validate checks manifest schema fields, ID/semver format, entrypoint path safety,
// and permission declarations.
func (m Manifest) Validate() error {
	if m.SchemaVersion <= 0 {
		return fmt.Errorf("%w: schema_version must be >= 1", ErrInvalidManifest)
	}
	if !idSlugRE.MatchString(m.ID) {
		return fmt.Errorf("%w: invalid id %q", ErrInvalidManifest, m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidManifest)
	}
	if !semverRE.MatchString(m.Version) {
		return fmt.Errorf("%w: invalid semver %q", ErrInvalidManifest, m.Version)
	}
	if len(m.Apps) == 0 {
		return fmt.Errorf("%w: apps must list at least one app or '*'", ErrInvalidManifest)
	}
	switch m.Runtime {
	case RuntimeJSONPack, RuntimeScript, RuntimeExecRPC, RuntimeBuiltin:
	default:
		return fmt.Errorf("%w: unknown runtime %q", ErrInvalidManifest, m.Runtime)
	}
	if m.Runtime != RuntimeBuiltin {
		if strings.TrimSpace(m.Entrypoint) == "" {
			return fmt.Errorf("%w: entrypoint is required", ErrInvalidManifest)
		}
		if filepath.IsAbs(m.Entrypoint) {
			return fmt.Errorf("%w: entrypoint must be relative: %q", ErrInvalidManifest, m.Entrypoint)
		}
		if err := safeio.ValidateSafePath(m.Entrypoint); err != nil {
			return fmt.Errorf("%w: unsafe entrypoint: %v", ErrInvalidManifest, err)
		}
	} else if strings.TrimSpace(m.Entrypoint) != "" {
		if filepath.IsAbs(m.Entrypoint) {
			return fmt.Errorf("%w: entrypoint must be relative: %q", ErrInvalidManifest, m.Entrypoint)
		}
		if err := safeio.ValidateSafePath(m.Entrypoint); err != nil {
			return fmt.Errorf("%w: unsafe entrypoint: %v", ErrInvalidManifest, err)
		}
	}
	if m.SHA256 != "" && !sha256RE.MatchString(m.SHA256) {
		return fmt.Errorf("%w: invalid sha256 hex %q", ErrInvalidManifest, m.SHA256)
	}
	for _, p := range m.Permissions {
		if !validPermissions[p] {
			return fmt.Errorf("%w: unknown permission %q", ErrInvalidManifest, p)
		}
	}
	if m.Runtime == RuntimeExecRPC && !m.HasPermission(PermExecSubprocess) {
		return fmt.Errorf("%w: exec-rpc runtime requires %q permission", ErrInvalidManifest, PermExecSubprocess)
	}
	for _, h := range m.Hooks {
		if err := h.Validate(); err != nil {
			return err
		}
	}
	for _, p := range m.Params {
		if err := p.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// SupportsApp reports whether m applies to appID (case-insensitive, or "*" wildcard).
func (m Manifest) SupportsApp(appID string) bool {
	if strings.TrimSpace(appID) == "" {
		return true
	}
	want := strings.ToLower(strings.TrimSpace(appID))
	for _, a := range m.Apps {
		norm := strings.ToLower(strings.TrimSpace(a))
		if norm == "*" || norm == want {
			return true
		}
	}
	return false
}

// HasPermission reports whether perm is declared in m.Permissions.
func (m Manifest) HasPermission(perm Permission) bool {
	for _, p := range m.Permissions {
		if p == perm {
			return true
		}
	}
	return false
}

// ResolveEntrypoint resolves entrypoint relative to pluginDir, rejecting path traversal,
// symlinks, and any path escaping pluginDir.
func ResolveEntrypoint(pluginDir, entrypoint string) (string, error) {
	if err := safeio.ValidateSafePath(pluginDir); err != nil {
		return "", err
	}
	if filepath.IsAbs(entrypoint) {
		return "", fmt.Errorf("%w: absolute entrypoint %q", ErrInvalidManifest, entrypoint)
	}
	if err := safeio.ValidateSafePath(entrypoint); err != nil {
		return "", err
	}
	absDir, err := filepath.Abs(pluginDir)
	if err != nil {
		return "", err
	}
	target := filepath.Clean(filepath.Join(absDir, entrypoint))
	rel, err := filepath.Rel(absDir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: entrypoint escapes plugin directory", ErrInvalidManifest)
	}
	if err := safeio.RejectSymlinkAncestors(target); err != nil {
		return "", err
	}
	return target, nil
}

const maxEntrypointBytes = 8 << 20 // 8 MiB

// ComputeFileSHA256 computes the lowercase hex SHA-256 digest of a regular file.
func ComputeFileSHA256(path string) (string, error) {
	data, err := safeio.ReadFileBounded(path, maxEntrypointBytes)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// VerifyEntrypointSHA256 checks that path matches expectedHex when expectedHex is non-empty.
func VerifyEntrypointSHA256(path, expectedHex string) error {
	if strings.TrimSpace(expectedHex) == "" {
		return nil
	}
	got, err := ComputeFileSHA256(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, strings.TrimSpace(expectedHex)) {
		return fmt.Errorf("%w: got %s, want %s", ErrIntegrityFailed, got, expectedHex)
	}
	return nil
}
