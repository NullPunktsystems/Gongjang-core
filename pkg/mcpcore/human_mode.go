package mcpcore

import (
	"encoding/json"
	"fmt"
	"sync"
)

// Argument names reserved by the human-mode bridge. They are consumed by
// the MCP server and never forwarded to the IDE.
const (
	HumanModeArg  = "human_mode"
	SocketPathArg = "socket_path"
)

// HumanModePolicy gates tools that drive a live desktop IDE the way a human
// would (clicks, keystrokes, usability audits). Such tools run only when the
// server was started with --human-mode or the call passes human_mode: true.
type HumanModePolicy struct {
	mu      sync.RWMutex
	enabled bool
	hide    bool
	tools   map[string]struct{}
}

// NewHumanModePolicy returns a policy; enabled mirrors a --human-mode flag.
func NewHumanModePolicy(enabled bool) *HumanModePolicy {
	return &HumanModePolicy{enabled: enabled, tools: make(map[string]struct{})}
}

// Enabled reports whether human mode is on server-wide.
func (p *HumanModePolicy) Enabled() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.enabled
}

// SetEnabled toggles server-wide human mode.
func (p *HumanModePolicy) SetEnabled(on bool) {
	p.mu.Lock()
	p.enabled = on
	p.mu.Unlock()
}

// SetHideWhenDisabled makes FilterTools omit human tools while disabled.
// By default they stay listed so clients can opt in per call.
func (p *HumanModePolicy) SetHideWhenDisabled(hide bool) {
	p.mu.Lock()
	p.hide = hide
	p.mu.Unlock()
}

// Mark declares tool names as human-interaction tools.
func (p *HumanModePolicy) Mark(names ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, n := range names {
		p.tools[n] = struct{}{}
	}
}

// IsHumanTool reports whether name was marked.
func (p *HumanModePolicy) IsHumanTool(name string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	_, ok := p.tools[name]
	return ok
}

// Allowed reports whether a call to name may run. Unmarked tools are always
// allowed; marked tools need server-wide human mode or a per-call override.
func (p *HumanModePolicy) Allowed(name string, override bool) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if _, human := p.tools[name]; !human {
		return true
	}
	return p.enabled || override
}

// FilterTools returns specs minus human tools when human mode is disabled
// and hiding is on; otherwise it returns specs unchanged.
func (p *HumanModePolicy) FilterTools(specs []ToolSpec) []ToolSpec {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.enabled || !p.hide || len(p.tools) == 0 {
		return specs
	}
	out := make([]ToolSpec, 0, len(specs))
	for _, s := range specs {
		if _, human := p.tools[s.Name]; !human {
			out = append(out, s)
		}
	}
	return out
}

// DisabledError explains how to enable human mode for appName.
func (p *HumanModePolicy) DisabledError(appName string) *DomainError {
	return &DomainError{
		Code:    ErrInvalidParameter,
		Message: fmt.Sprintf("human-interaction MCP mode is disabled; start %s with --human-mode or pass human_mode: true", appName),
		Details: map[string]any{"rpc_code": CodeInvalidParams},
		Remediation: fmt.Sprintf("Launch %s --human-mode (with the desktop IDE started with --allow-human-mcp) "+
			"or include \"human_mode\": true in tool arguments.", appName),
	}
}

// HumanModeRequested reports whether raw tool arguments set human_mode: true.
func HumanModeRequested(args json.RawMessage) bool {
	var peek struct {
		HumanMode bool `json:"human_mode"`
	}
	return json.Unmarshal(args, &peek) == nil && peek.HumanMode
}

// StripHumanArgs returns a copy of args without the reserved human-mode
// bridge arguments.
func StripHumanArgs(args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for k, v := range args {
		if k == HumanModeArg || k == SocketPathArg {
			continue
		}
		out[k] = v
	}
	return out
}
