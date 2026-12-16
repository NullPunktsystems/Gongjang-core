package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
)

func (s *Server) classicToolsList() []mcpTool {
	defs := s.reg.List()
	tools := make([]mcpTool, 0, len(defs))
	for _, def := range defs {
		name := def.Name
		if s.cfg.ClassicUseAliases && len(def.Aliases) > 0 {
			name = def.Aliases[0]
		}
		desc := def.Description
		if desc == "" {
			desc = def.Summary
		}
		tools = append(tools, mcpTool{
			Name:        name,
			Description: desc,
			InputSchema: def.InputSchema,
			Annotations: map[string]any{
				"readOnlyHint": def.ReadOnly,
			},
		})
	}
	return tools
}

func (s *Server) callClassicTool(ctx context.Context, p toolCallParams) (any, *rpcError) {
	opts := codemode.CallOptions{
		ReadOnly:    s.cfg.ReadOnly,
		GateChecker: s.cfg.GateChecker,
	}
	out, err := s.reg.Call(ctx, opts, p.Name, p.Arguments)
	if err != nil {
		if errors.Is(err, codemode.ErrNotFound) {
			return nil, &rpcError{
				Code:    codeInvalidParams,
				Message: fmt.Sprintf("unknown tool %q", p.Name),
			}
		}
		return errorToolResult(classifyCallError(err), err.Error()), nil
	}
	return jsonTextResult(out), nil
}
