package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/plan"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/sandbox"
)

func (s *Server) codeModeToolsList() []mcpTool {
	tools := []mcpTool{
		{
			Name:        "search",
			Description: "Query frozen `spec` and `tools` catalogs with JavaScript to discover tool names, CLI usage, and input/output schemas.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code": map[string]any{
						"type":        "string",
						"description": "JavaScript expression or function inspecting `spec` or `tools`.",
					},
				},
				"required":             []string{"code"},
				"additionalProperties": false,
			},
			Annotations: map[string]any{"readOnlyHint": true},
		},
		{
			Name:        "execute",
			Description: "Run sandboxed JavaScript chaining `app.call(toolName, args)` invocations against registered tools.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code": map[string]any{
						"type":        "string",
						"description": "JavaScript expression or function calling `app.call(name, args)`.",
					},
				},
				"required":             []string{"code"},
				"additionalProperties": false,
			},
			Annotations: map[string]any{"readOnlyHint": s.cfg.ReadOnly},
		},
		{
			Name:        "info",
			Description: "Return server metadata, mode, read-only state, tier label, tool count, and categories.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
			Annotations: map[string]any{"readOnlyHint": true},
		},
	}
	if s.cfg.EnablePlanTool {
		tools = append(tools, mcpTool{
			Name:        "plan",
			Description: "Execute a JS-free JSON action plan with step bindings and guards against registered tools.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"steps": map[string]any{
						"type":        "array",
						"description": "Ordered list of tool steps.",
					},
					"max_calls": map[string]any{
						"type":        "integer",
						"description": "Optional maximum tool calls (default 32, max 128).",
					},
					"stop_on_error": map[string]any{
						"type":        "boolean",
						"description": "Stop executing subsequent steps on first error.",
					},
				},
				"required":             []string{"steps"},
				"additionalProperties": false,
			},
			Annotations: map[string]any{"readOnlyHint": s.cfg.ReadOnly},
		})
	}
	return tools
}

func (s *Server) callCodeModeTool(ctx context.Context, p toolCallParams) (any, *rpcError) {
	switch p.Name {
	case "search":
		return s.callSearch(ctx, p.Arguments), nil
	case "execute":
		return s.callExecute(ctx, p.Arguments), nil
	case "info":
		return s.callInfo(), nil
	case "plan":
		if !s.cfg.EnablePlanTool {
			return nil, &rpcError{
				Code:    codeInvalidParams,
				Message: fmt.Sprintf("unknown tool %q", p.Name),
			}
		}
		return s.callPlan(ctx, p.Arguments), nil
	default:
		return nil, &rpcError{
			Code:    codeInvalidParams,
			Message: fmt.Sprintf("unknown tool %q", p.Name),
		}
	}
}

type codeArg struct {
	Code string `json:"code"`
}

func decodeCodeArg(raw json.RawMessage) (string, error) {
	var arg codeArg
	if err := json.Unmarshal(raw, &arg); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	if strings.TrimSpace(arg.Code) == "" {
		return "", fmt.Errorf("missing required parameter \"code\"")
	}
	return arg.Code, nil
}

func (s *Server) preparedSearchSpec() (*sandbox.PreparedSpec, error) {
	ver := s.reg.Version()
	s.specMu.RLock()
	if s.cachedSpec != nil && s.cachedSpecVer == ver {
		ps := s.cachedSpec
		s.specMu.RUnlock()
		return ps, nil
	}
	s.specMu.RUnlock()

	ps, err := sandbox.NewPreparedSpec(s.reg.Spec(s.cfg.AppName).ToMap())
	if err != nil {
		return nil, err
	}
	s.specMu.Lock()
	if s.cachedSpec == nil || s.cachedSpecVer < ver {
		s.cachedSpec = ps
		s.cachedSpecVer = ver
	} else {
		ps = s.cachedSpec
	}
	s.specMu.Unlock()
	return ps, nil
}

func (s *Server) callSearch(ctx context.Context, rawArgs json.RawMessage) *callToolResult {
	code, err := decodeCodeArg(rawArgs)
	if err != nil {
		return errorToolResult("invalid_input", err.Error())
	}
	spec, err := s.preparedSearchSpec()
	if err != nil {
		return errorToolResult(classifyCallError(err), err.Error())
	}
	res, err := sandbox.EvalSearch(ctx, spec, code, s.cfg.Limits)
	if err != nil {
		return errorToolResult(classifyCallError(err), err.Error())
	}
	payload := map[string]any{
		"result": res.Value,
	}
	if len(res.Logs) > 0 {
		payload["logs"] = res.Logs
	}
	return jsonTextResult(payload)
}

func (s *Server) callExecute(ctx context.Context, rawArgs json.RawMessage) *callToolResult {
	code, err := decodeCodeArg(rawArgs)
	if err != nil {
		return errorToolResult("invalid_input", err.Error())
	}
	opts := codemode.CallOptions{
		ReadOnly:    s.cfg.ReadOnly,
		GateChecker: s.cfg.GateChecker,
	}
	callFn := func(callCtx context.Context, name string, args json.RawMessage) (any, error) {
		return s.reg.Call(callCtx, opts, name, args)
	}
	res, err := sandbox.EvalExecute(ctx, callFn, code, s.cfg.Limits)
	if err != nil {
		return errorToolResult(classifyCallError(err), err.Error())
	}
	payload := map[string]any{
		"result":     res.Value,
		"call_count": res.CallCount,
	}
	if len(res.Logs) > 0 {
		payload["logs"] = res.Logs
	}
	return jsonTextResult(payload)
}

func (s *Server) callInfo() *callToolResult {
	cats := s.reg.Categories()
	if cats == nil {
		cats = []string{}
	}
	return jsonTextResult(map[string]any{
		"app":        s.cfg.AppName,
		"version":    s.cfg.Version,
		"mode":       string(s.cfg.Mode),
		"read_only":  s.cfg.ReadOnly,
		"tier_label": s.cfg.TierLabel,
		"tool_count": s.reg.Len(),
		"categories": cats,
	})
}

func (s *Server) callPlan(ctx context.Context, rawArgs json.RawMessage) *callToolResult {
	var p plan.Plan
	if err := json.Unmarshal(rawArgs, &p); err != nil {
		return errorToolResult("invalid_input", fmt.Sprintf("invalid plan arguments: %v", err))
	}
	opts := codemode.CallOptions{
		ReadOnly:    s.cfg.ReadOnly,
		GateChecker: s.cfg.GateChecker,
	}
	res, err := plan.Execute(ctx, s.reg, opts, p)
	if err != nil {
		return errorToolResult(classifyCallError(err), err.Error())
	}
	return jsonTextResult(res)
}
