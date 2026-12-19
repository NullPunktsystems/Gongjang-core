package mcpcore

import (
	"context"
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	codemodemcp "github.com/NullPunktsystems/Gongjang-core/pkg/codemode/mcp"
)

// CodeModeOption customizes how an mcpcore.Server is projected into a
// codemode.Registry.
type CodeModeOption func(*codeModeOptions)

type codeModeOptions struct {
	nameMapper  func(string) string
	readOnlyFn  func(ToolSpec) bool
	gateFeature func(ToolSpec) string
}

// WithCodeModeNameMapper overrides the legacy-to-dotted tool name normalizer.
func WithCodeModeNameMapper(fn func(string) string) CodeModeOption {
	return func(o *codeModeOptions) {
		if fn != nil {
			o.nameMapper = fn
		}
	}
}

// WithCodeModeReadOnly overrides how read-only status is inferred for tools.
func WithCodeModeReadOnly(fn func(ToolSpec) bool) CodeModeOption {
	return func(o *codeModeOptions) {
		if fn != nil {
			o.readOnlyFn = fn
		}
	}
}

// WithCodeModeGateFeature overrides the gate feature string passed to GateChecker.
func WithCodeModeGateFeature(fn func(ToolSpec) string) CodeModeOption {
	return func(o *codeModeOptions) {
		if fn != nil {
			o.gateFeature = fn
		}
	}
}

// ToCodeModeRegistry exports all tools registered on s into a codemode.Registry
// so they can be served via pkg/codemode/mcp or pkg/codemode/cli.
func (s *Server) ToCodeModeRegistry(opts ...CodeModeOption) (*codemode.Registry, error) {
	if s == nil {
		return nil, errors.New("mcpcore: nil server")
	}
	cfg := codeModeOptions{
		nameMapper: codemode.NormalizeLegacyName,
		gateFeature: func(spec ToolSpec) string {
			return spec.Name
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	reg := codemode.NewRegistry()
	specs := s.tools.List()
	for _, spec := range specs {
		canonical := strings.TrimSpace(cfg.nameMapper(spec.Name))
		if canonical == "" {
			return nil, fmt.Errorf("mcpcore: cannot normalize tool name %q", spec.Name)
		}

		var aliases []string
		if spec.Name != canonical {
			aliases = []string{spec.Name}
		}

		inSchema := map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
		if len(spec.InputSchema) > 0 {
			var parsed map[string]any
			if err := fastjson.Unmarshal(spec.InputSchema, &parsed); err != nil {
				return nil, fmt.Errorf("mcpcore: decode inputSchema for %q: %w", spec.Name, err)
			}
			if parsed != nil {
				inSchema = parsed
			}
		}

		readOnly := s.inferReadOnly(spec)
		if cfg.readOnlyFn != nil {
			readOnly = cfg.readOnlyFn(spec)
		}

		origName := spec.Name
		handler := func(ctx context.Context, input json.RawMessage) (any, error) {
			s.mu.RLock()
			before := s.beforeToolCall
			s.mu.RUnlock()
			if before != nil {
				if rpcErr := before(ctx, origName, input); rpcErr != nil {
					return nil, fmt.Errorf("%w: %w", codemode.ErrGateDenied, rpcErr)
				}
			}
			if s.human != nil && !s.human.Allowed(origName, HumanModeRequested(input)) {
				return nil, fmt.Errorf("%w: %w", codemode.ErrGateDenied, s.human.DisabledError(s.name))
			}
			res, rpcErr := s.invokeTool(ctx, origName, input)
			if rpcErr != nil {
				return nil, rpcErr
			}
			return unwrapCallToolResult(res)
		}

		def := codemode.ToolDef{
			Name:        canonical,
			Aliases:     aliases,
			Summary:     summarizeDescription(spec.Description),
			Description: spec.Description,
			InputSchema: inSchema,
			ReadOnly:    readOnly,
			GateFeature: cfg.gateFeature(spec),
			Handler:     handler,
		}
		if err := reg.Register(def); err != nil {
			return nil, fmt.Errorf("mcpcore: register %q as %q: %w", spec.Name, canonical, err)
		}
	}

	return reg, nil
}

// NewCodeModeMCPServer builds a Code-Mode (or Classic) MCP server directly from s.
// Server-level BeforeToolCall and HumanMode policies are enforced inside the
// bridged tool handlers returned by ToCodeModeRegistry; any caller-supplied
// cfg.GateChecker is preserved intact.
func (s *Server) NewCodeModeMCPServer(cfg codemodemcp.ServerConfig, opts ...CodeModeOption) (*codemodemcp.Server, error) {
	reg, err := s.ToCodeModeRegistry(opts...)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.AppName) == "" {
		cfg.AppName = s.name
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = s.version
	}

	return codemodemcp.NewServer(reg, cfg), nil
}

func (s *Server) inferReadOnly(spec ToolSpec) bool {
	if spec.Annotations != nil {
		if v, ok := spec.Annotations["readOnlyHint"].(bool); ok {
			return v
		}
	}
	return s.toolOptions(spec.Name).cacheable
}

func summarizeDescription(desc string) string {
	s := strings.TrimSpace(desc)
	if s == "" {
		return ""
	}
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if len(s) > 120 {
		return strings.TrimSpace(s[:117]) + "..."
	}
	return s
}

func unwrapCallToolResult(res *CallToolResult) (any, error) {
	if res == nil {
		return nil, nil
	}
	if res.IsError {
		if len(res.Content) > 0 && strings.TrimSpace(res.Content[0].Text) != "" {
			return nil, errors.New(res.Content[0].Text)
		}
		return nil, errors.New("tool returned error")
	}
	if len(res.Content) == 1 && res.Content[0].Type == "text" {
		txt := strings.TrimSpace(res.Content[0].Text)
		if txt != "" {
			var decoded any
			if err := fastjson.Unmarshal([]byte(txt), &decoded); err == nil {
				return decoded, nil
			}
		}
		return res.Content[0].Text, nil
	}
	return res, nil
}
