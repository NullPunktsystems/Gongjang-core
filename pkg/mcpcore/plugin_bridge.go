package mcpcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/userplugin"
)

// PluginPackRegistrar registers Gongjang-core's management tools (e.g.
// packs.RegisterPlugins) onto a bridge's internal mcpcore.Server. Passing it as
// a callback avoids any import cycle between pkg/mcpcore and pkg/mcpcore/packs.
type PluginPackRegistrar func(srv *Server, mgr *userplugin.Manager) error

// PluginToolBridge exposes both the User Plugin Platform management tools and
// any MCPToolContribs declared by enabled user plugins through a single
// deterministic, thread-safe MCP tool registry.
type PluginToolBridge struct {
	mu           sync.RWMutex
	name         string
	version      string
	mgr          *userplugin.Manager
	registerPack PluginPackRegistrar
	srv          *Server
	toolNames    map[string]bool
}

// NewPluginToolBridge constructs a PluginToolBridge backed by mgr and performs
// an initial deterministic registration pass.
func NewPluginToolBridge(name, version string, mgr *userplugin.Manager, registerPack PluginPackRegistrar) (*PluginToolBridge, error) {
	if mgr == nil {
		return nil, errors.New("mcpcore: nil userplugin.Manager")
	}
	b := &PluginToolBridge{
		name:         name,
		version:      version,
		mgr:          mgr,
		registerPack: registerPack,
		toolNames:    make(map[string]bool),
	}
	if err := b.Refresh(); err != nil {
		return nil, err
	}
	return b, nil
}

// Refresh rebuilds the bridged MCP tool registry from the current plugin manager
// state (optional management pack + all enabled plugin MCPToolContribs).
func (b *PluginToolBridge) Refresh() error {
	if b == nil || b.mgr == nil {
		return errors.New("mcpcore: nil PluginToolBridge")
	}
	srv := NewServer(ServerConfig{
		Name:    b.name,
		Version: b.version,
	})
	if b.registerPack != nil {
		if err := b.registerPack(srv, b.mgr); err != nil {
			return fmt.Errorf("mcpcore: register plugin pack: %w", err)
		}
	}

	contribs := b.mgr.MCPTools()
	sort.Slice(contribs, func(i, j int) bool {
		if contribs[i].Name != contribs[j].Name {
			return contribs[i].Name < contribs[j].Name
		}
		return contribs[i].PluginID < contribs[j].PluginID
	})

	existing := make(map[string]bool)
	for _, sp := range srv.Registry().List() {
		existing[sp.Name] = true
	}

	for _, ct := range contribs {
		toolName := strings.TrimSpace(ct.Name)
		if toolName == "" || existing[toolName] {
			continue
		}
		schemaRaw := ct.InputSchema
		if len(schemaRaw) == 0 {
			schemaRaw = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		pluginID := ct.PluginID
		hookName := ct.Hook
		if err := srv.RegisterTool(ToolSpec{
			Name:        toolName,
			Description: ct.Description,
			InputSchema: schemaRaw,
		}, func(ctx context.Context, rawArgs json.RawMessage) (any, error) {
			var args map[string]any
			if len(rawArgs) > 0 {
				if err := json.Unmarshal(rawArgs, &args); err != nil {
					return nil, fmt.Errorf("decode args for %s: %w", toolName, err)
				}
			}
			return b.mgr.RunCommand(ctx, pluginID, hookName, nil, args)
		}); err != nil {
			return fmt.Errorf("mcpcore: register plugin tool %q: %w", toolName, err)
		}
		existing[toolName] = true
	}

	names := make(map[string]bool, len(existing))
	for _, sp := range srv.Registry().List() {
		names[sp.Name] = true
	}

	b.mu.Lock()
	b.srv = srv
	b.toolNames = names
	b.mu.Unlock()
	return nil
}

// Specs returns all bridged tool specifications sorted deterministically by Name.
func (b *PluginToolBridge) Specs() []ToolSpec {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	srv := b.srv
	b.mu.RUnlock()
	if srv == nil {
		return nil
	}
	specs := srv.Registry().List()
	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	return specs
}

// HasTool reports whether name is handled by this PluginToolBridge.
func (b *PluginToolBridge) HasTool(name string) bool {
	if b == nil {
		return false
	}
	b.mu.RLock()
	ok := b.toolNames[name]
	b.mu.RUnlock()
	return ok
}

// Call dispatches a JSON-encoded MCP tool invocation to the bridged server.
func (b *PluginToolBridge) Call(ctx context.Context, name string, rawArgs json.RawMessage) (any, error) {
	if b == nil {
		return nil, errors.New("mcpcore: nil PluginToolBridge")
	}
	b.mu.RLock()
	srv := b.srv
	b.mu.RUnlock()
	if srv == nil {
		return nil, errors.New("mcpcore: plugin bridge not initialized")
	}
	return srv.Registry().Call(ctx, name, rawArgs)
}

// CallMap marshals args to JSON and dispatches the tool invocation via Call.
func (b *PluginToolBridge) CallMap(ctx context.Context, name string, args map[string]any) (any, error) {
	var raw json.RawMessage
	if args != nil {
		bArgs, err := json.Marshal(args)
		if err != nil {
			return nil, fmt.Errorf("mcpcore: marshal args for %q: %w", name, err)
		}
		raw = bArgs
	} else {
		raw = json.RawMessage(`{}`)
	}
	return b.Call(ctx, name, raw)
}
