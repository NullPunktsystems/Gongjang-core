// Package mcpcore provides a reusable, domain-agnostic Model Context Protocol
// (MCP) JSON-RPC 2.0 tool registry so any Gongjang Core IndustryPlugin can
// expose typed engineering tools over stdio or HTTP alongside Core's universal
// manifest, viewport, and blueprint tools.
package mcpcore

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

// ToolSpec describes an MCP tool exposed by Core or a domain plugin.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// ToolHandler executes a registered MCP tool with JSON arguments.
type ToolHandler func(ctx context.Context, args json.RawMessage) (any, error)

// Registry is a concurrency-safe MCP tool registry shared across Core and plugins.
type Registry struct {
	mu       sync.RWMutex
	specs    map[string]ToolSpec
	handlers map[string]ToolHandler
}

// NewRegistry creates an empty MCP tool registry.
func NewRegistry() *Registry {
	return &Registry{
		specs:    make(map[string]ToolSpec),
		handlers: make(map[string]ToolHandler),
	}
}

// Register adds or replaces a tool specification and its handler.
func (r *Registry) Register(spec ToolSpec, fn ToolHandler) error {
	if spec.Name == "" {
		return fmt.Errorf("mcpcore: empty tool name")
	}
	if fn == nil {
		return fmt.Errorf("mcpcore: nil handler for tool %q", spec.Name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(spec.InputSchema) == 0 {
		spec.InputSchema = json.RawMessage(`{"type":"object","properties":{}}`)
	}
	r.specs[spec.Name] = spec
	r.handlers[spec.Name] = fn
	return nil
}

// List returns all registered tools sorted deterministically by name.
func (r *Registry) List() []ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolSpec, 0, len(r.specs))
	for _, s := range r.specs {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Call invokes a registered tool by name.
func (r *Registry) Call(ctx context.Context, name string, args json.RawMessage) (any, error) {
	r.mu.RLock()
	fn, ok := r.handlers[name]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("mcpcore: unknown tool %q", name)
	}
	return fn(ctx, args)
}
