package mcpcore

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

func (s *Server) callTool(ctx context.Context, params json.RawMessage) (any, *RPCError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      struct {
			ProgressToken any `json:"progressToken"`
		} `json:"_meta"`
	}
	if err := fastjson.Unmarshal(params, &p); err != nil || p.Name == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "tools/call requires a tool name"}
	}
	args := p.Arguments
	if t := bytes.TrimSpace(args); len(t) == 0 || string(t) == "null" {
		args = json.RawMessage("{}")
	}
	s.mu.RLock()
	before := s.beforeToolCall
	validate := s.validateInputSchema
	progressPrefix := s.progressURIPrefix
	s.mu.RUnlock()
	if before != nil {
		if rpcErr := before(ctx, p.Name, args); rpcErr != nil {
			return nil, rpcErr
		}
	}
	spec, ok := s.tools.Spec(p.Name)
	if !ok {
		return nil, &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", p.Name)}
	}
	if validate {
		if err := ValidateToolArgsJSON(spec.InputSchema, args); err != nil {
			return ErrorResult(&DomainError{Code: ErrInvalidParameter, Message: err.Error()}), nil
		}
	}
	if !s.human.Allowed(p.Name, HumanModeRequested(args)) {
		return ErrorResult(s.human.DisabledError(s.name)), nil
	}
	if token := p.Meta.ProgressToken; token != nil {
		ctx = WithProgress(ctx, func(progress, total float64, msg string) {
			s.emitProgress(token, progress, total, msg)
		})
	}
	opts := s.toolOptions(p.Name)

	if opts.async && asyncRequested(args) {
		rec, err := s.jobs.Submit(ctx, p.Name, 0, func(jctx context.Context) (*CallToolResult, error) {
			res, rpcErr := s.invokeTool(jctx, p.Name, args)
			if rpcErr != nil {
				return nil, rpcErr
			}
			return res, nil
		})
		if err != nil {
			var de *DomainError
			if !errors.As(err, &de) {
				de = &DomainError{Code: ErrBudgetExceeded, Message: err.Error()}
			}
			return ErrorResult(de), nil
		}
		payload := map[string]any{
			"status": rec.Status,
			"job_id": rec.JobID,
			"run_id": rec.RunID,
		}
		if progressPrefix != "" {
			payload["progress_uri"] = progressPrefix + rec.RunID + "/summary"
		}
		return mustText(payload), nil
	}

	var key string
	if opts.cacheable {
		if k, err := toolCacheKey(p.Name, args); err == nil {
			key = k
			if hit, ok := s.cache.Get(key); ok {
				return cloneToolResult(hit), nil
			}
		}
	}
	res, rpcErr := s.invokeTool(ctx, p.Name, args)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if key != "" && !res.IsError {
		s.cache.Put(key, cloneToolResult(res))
	}
	return res, nil
}

func cloneToolResult(r *CallToolResult) *CallToolResult {
	if r == nil {
		return nil
	}
	return &CallToolResult{
		Content: slices.Clone(r.Content),
		IsError: r.IsError,
	}
}

func asyncRequested(args json.RawMessage) bool {
	var peek struct {
		Execution struct {
			Mode string `json:"mode"`
		} `json:"execution"`
	}
	return fastjson.Unmarshal(args, &peek) == nil && peek.Execution.Mode == "async"
}

func toolCacheKey(name string, args json.RawMessage) (string, error) {
	var v any
	if err := fastjson.Unmarshal(args, &v); err != nil {
		return "", err
	}
	return CacheKey(name, v)
}

func (s *Server) invokeTool(ctx context.Context, name string, args json.RawMessage) (res *CallToolResult, rpcErr *RPCError) {
	defer func() {
		if r := recover(); r != nil {
			res = ErrorResult(&DomainError{Code: ErrInternal, Message: fmt.Sprintf("tool %q panicked: %v", name, r)})
			rpcErr = nil
		}
	}()
	return toolOutcome(s.tools.Call(ctx, name, args))
}

func toolOutcome(out any, err error) (*CallToolResult, *RPCError) {
	if err != nil {
		var re *RPCError
		if errors.As(err, &re) {
			return nil, re
		}
		var de *DomainError
		switch {
		case errors.As(err, &de):
		case errors.Is(err, context.Canceled):
			de = &DomainError{Code: ErrJobCancelled, Message: err.Error()}
		case errors.Is(err, context.DeadlineExceeded):
			de = &DomainError{Code: ErrBudgetExceeded, Message: err.Error()}
		default:
			de = &DomainError{Code: ErrInternal, Message: err.Error()}
		}
		return ErrorResult(de), nil
	}
	switch v := out.(type) {
	case *CallToolResult:
		if v != nil {
			return v, nil
		}
		return &CallToolResult{Content: []ContentBlock{}}, nil
	case CallToolResult:
		return &v, nil
	}
	return mustText(out), nil
}

func mustText(payload any) *CallToolResult {
	res, err := TextResult(payload)
	if err != nil {
		return ErrorResult(&DomainError{Code: ErrInternal, Message: err.Error()})
	}
	return res
}

func toRPCError(err error) *RPCError {
	var re *RPCError
	if errors.As(err, &re) {
		return re
	}
	var de *DomainError
	if errors.As(err, &de) {
		return &RPCError{Code: CodeInvalidParams, Message: de.Message, Data: de}
	}
	return &RPCError{Code: CodeInternalError, Message: err.Error()}
}

func (s *Server) listResources() []ResourceSpec {
	s.mu.RLock()
	out := make([]ResourceSpec, 0, len(s.resources))
	for _, r := range s.resources {
		out = append(out, r.spec)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].URI < out[j].URI })
	return out
}

func (s *Server) listTemplates() []ResourceTemplate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ResourceTemplate, 0, len(s.templates))
	for _, t := range s.templates {
		out = append(out, t.spec)
	}
	return out
}

func (s *Server) listPrompts() []PromptSpec {
	s.mu.RLock()
	out := make([]PromptSpec, 0, len(s.prompts))
	for _, p := range s.prompts {
		out = append(out, p.spec)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Server) readResource(ctx context.Context, params json.RawMessage) (any, *RPCError) {
	var p struct {
		URI string `json:"uri"`
	}
	if err := fastjson.Unmarshal(params, &p); err != nil || p.URI == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "resources/read requires uri"}
	}
	s.mu.RLock()
	entry, exact := s.resources[p.URI]
	templates := slices.Clone(s.templates)
	s.mu.RUnlock()

	var contents []ResourceContents
	var err error
	switch {
	case exact:
		contents, err = invokeResourceSafe(p.URI, func() ([]ResourceContents, error) {
			return entry.fn(ctx, p.URI)
		})
	default:
		matched := false
		for _, t := range templates {
			if vars, ok := t.tmpl.match(p.URI); ok {
				contents, err = invokeResourceSafe(p.URI, func() ([]ResourceContents, error) {
					return t.fn(ctx, p.URI, vars)
				})
				matched = true
				break
			}
		}
		if !matched {
			return nil, &RPCError{Code: CodeResourceNotFound, Message: "resource not found: " + p.URI, Data: map[string]any{"uri": p.URI}}
		}
	}
	if err != nil {
		return nil, toRPCError(err)
	}
	if contents == nil {
		contents = []ResourceContents{}
	}
	for i := range contents {
		if contents[i].URI == "" {
			contents[i].URI = p.URI
		}
	}
	return map[string]any{"contents": contents}, nil
}

func (s *Server) getPrompt(ctx context.Context, params json.RawMessage) (any, *RPCError) {
	var p struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if err := fastjson.Unmarshal(params, &p); err != nil || p.Name == "" {
		return nil, &RPCError{Code: CodeInvalidParams, Message: "prompts/get requires name"}
	}
	s.mu.RLock()
	entry, ok := s.prompts[p.Name]
	s.mu.RUnlock()
	if !ok {
		return nil, &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("unknown prompt %q", p.Name)}
	}
	if p.Arguments == nil {
		p.Arguments = map[string]string{}
	}
	for _, a := range entry.spec.Arguments {
		if a.Required && strings.TrimSpace(p.Arguments[a.Name]) == "" {
			return nil, &RPCError{Code: CodeInvalidParams, Message: fmt.Sprintf("prompt %q requires argument %q", p.Name, a.Name)}
		}
	}
	res, err := invokePromptSafe(p.Name, func() (*PromptResult, error) {
		return entry.fn(ctx, p.Arguments)
	})
	if err != nil {
		return nil, toRPCError(err)
	}
	if res == nil {
		res = &PromptResult{}
	}
	if res.Messages == nil {
		res.Messages = []PromptMessage{}
	}
	if res.Description == "" {
		res.Description = entry.spec.Description
	}
	return res, nil
}

func invokeResourceSafe(uri string, fn func() ([]ResourceContents, error)) (out []ResourceContents, err error) {
	defer func() {
		if r := recover(); r != nil {
			out = nil
			err = &RPCError{Code: CodeInternalError, Message: fmt.Sprintf("resource %q handler panic: %v", uri, r)}
		}
	}()
	return fn()
}

func invokePromptSafe(name string, fn func() (*PromptResult, error)) (out *PromptResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			out = nil
			err = &RPCError{Code: CodeInternalError, Message: fmt.Sprintf("prompt %q handler panic: %v", name, r)}
		}
	}()
	return fn()
}

// uriTemplate is a minimal RFC 6570 level-1 matcher: literal text and
// {name} variables, each variable matching one non-empty segment without "/".
type uriTemplate struct {
	parts []tmplPart
}

type tmplPart struct {
	lit  string
	name string
}

func compileTemplate(raw string) (*uriTemplate, error) {
	if raw == "" {
		return nil, errors.New("mcpcore: empty resource URI template")
	}
	t := &uriTemplate{}
	rest := raw
	for rest != "" {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			if strings.ContainsRune(rest, '}') {
				return nil, fmt.Errorf("mcpcore: unbalanced '}' in template %q", raw)
			}
			t.parts = append(t.parts, tmplPart{lit: rest})
			break
		}
		if open > 0 {
			lit := rest[:open]
			if strings.ContainsRune(lit, '}') {
				return nil, fmt.Errorf("mcpcore: unbalanced '}' in template %q", raw)
			}
			t.parts = append(t.parts, tmplPart{lit: lit})
		}
		end := strings.IndexByte(rest[open:], '}')
		if end < 0 {
			return nil, fmt.Errorf("mcpcore: unbalanced '{' in template %q", raw)
		}
		name := rest[open+1 : open+end]
		if name == "" || strings.ContainsAny(name, "{/") {
			return nil, fmt.Errorf("mcpcore: invalid variable %q in template %q", name, raw)
		}
		if n := len(t.parts); n > 0 && t.parts[n-1].name != "" {
			return nil, fmt.Errorf("mcpcore: adjacent variables in template %q", raw)
		}
		t.parts = append(t.parts, tmplPart{name: name})
		rest = rest[open+end+1:]
	}
	return t, nil
}

func (t *uriTemplate) match(uri string) (map[string]string, bool) {
	vars := make(map[string]string)
	rest := uri
	for i, p := range t.parts {
		if p.name == "" {
			if !strings.HasPrefix(rest, p.lit) {
				return nil, false
			}
			rest = rest[len(p.lit):]
			continue
		}
		val := rest
		if i+1 < len(t.parts) {
			k := strings.Index(rest, t.parts[i+1].lit)
			if k < 0 {
				return nil, false
			}
			val = rest[:k]
		}
		if val == "" || strings.ContainsRune(val, '/') {
			return nil, false
		}
		vars[p.name] = val
		rest = rest[len(val):]
	}
	if rest != "" {
		return nil, false
	}
	return vars, true
}
