package mcpcore

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ServerConfig configures a Server.
type ServerConfig struct {
	Name         string
	Version      string
	Instructions string
	// ServerInfo holds extra serverInfo fields returned by initialize
	// (e.g. "mode"). name and version always come from Name and Version.
	ServerInfo map[string]any
	Budget     BudgetConfig
	// HumanMode mirrors a --human-mode flag; see HumanModePolicy.
	HumanMode bool
	// CacheCapacity and CacheTTL size the response cache used by tools
	// registered with Cacheable. Zero values take cache defaults.
	CacheCapacity int
	CacheTTL      time.Duration
	// BeforeToolCall is an optional gate invoked before tools/call executes
	// (e.g. license or authorization enforcement). Returning a non-nil *RPCError
	// aborts the call with that protocol error.
	BeforeToolCall func(ctx context.Context, toolName string, args json.RawMessage) *RPCError
	// ProgressURIPrefix, when non-empty (e.g. "app://runs/"), causes async
	// tools/call responses to include "progress_uri": prefix + run_id + "/summary".
	ProgressURIPrefix string
	// ValidateInputSchema enables automatic validation of tools/call arguments
	// against the tool's declared InputSchema (required fields, string enums,
	// and finite numeric values) before invoking the handler.
	ValidateInputSchema bool
}

// ToolOption adjusts how the server runs a tool.
type ToolOption func(*toolOptions)

type toolOptions struct {
	async     bool
	cacheable bool
	human     bool
}

func (o toolOptions) merge(other toolOptions) toolOptions {
	return toolOptions{
		async:     o.async || other.async,
		cacheable: o.cacheable || other.cacheable,
		human:     o.human || other.human,
	}
}

// Async lets callers run the tool as a background job by passing
// "execution": {"mode": "async"} in its arguments.
func Async() ToolOption { return func(o *toolOptions) { o.async = true } }

// Cacheable caches successful results keyed by tool name and arguments.
// Use only for deterministic, side-effect-free tools.
func Cacheable() ToolOption { return func(o *toolOptions) { o.cacheable = true } }

// HumanOnly gates the tool behind human mode (see HumanModePolicy).
func HumanOnly() ToolOption { return func(o *toolOptions) { o.human = true } }

// PromptArgument describes one prompt template argument.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// PromptSpec describes a prompt template listed by prompts/list.
type PromptSpec struct {
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// PromptMessage is one rendered prompt message.
type PromptMessage struct {
	Role    string       `json:"role"`
	Content ContentBlock `json:"content"`
}

// PromptResult is the prompts/get result.
type PromptResult struct {
	Description string          `json:"description,omitempty"`
	Messages    []PromptMessage `json:"messages"`
}

// PromptHandler renders a prompt. Required arguments are checked before
// it is called.
type PromptHandler func(ctx context.Context, args map[string]string) (*PromptResult, error)

// ResourceSpec describes a concrete resource listed by resources/list.
type ResourceSpec struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ResourceTemplate describes a parameterized resource such as
// "app://runs/{run_id}/summary". Variables match one non-empty path segment.
type ResourceTemplate struct {
	URITemplate string `json:"uriTemplate"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ResourceContents is one item of a resources/read result.
type ResourceContents struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

// ResourceHandler reads a concrete resource.
type ResourceHandler func(ctx context.Context, uri string) ([]ResourceContents, error)

// ResourceTemplateHandler reads a templated resource; vars holds the
// matched template variables.
type ResourceTemplateHandler func(ctx context.Context, uri string, vars map[string]string) ([]ResourceContents, error)

// MethodHandler serves a custom JSON-RPC method.
type MethodHandler func(ctx context.Context, params json.RawMessage) (any, error)

type promptEntry struct {
	spec PromptSpec
	fn   PromptHandler
}

type resourceEntry struct {
	spec ResourceSpec
	fn   ResourceHandler
}

type templateEntry struct {
	spec ResourceTemplate
	tmpl *uriTemplate
	fn   ResourceTemplateHandler
}

type inFlightKey struct {
	sessionID string
	reqID     string
}

var builtinMethods = map[string]bool{
	"initialize": true, "ping": true,
	"tools/list": true, "tools/call": true,
	"resources/list": true, "resources/templates/list": true, "resources/read": true,
	"resources/subscribe": true, "resources/unsubscribe": true,
	"prompts/list": true, "prompts/get": true,
}

// Server is a domain-agnostic MCP JSON-RPC 2.0 engine. Applications register
// tools (or load their schemas from an embedded tools.json and bind
// handlers), prompts, resources, and custom methods, then attach a transport.
type Server struct {
	name         string
	version      string
	instructions string
	serverInfo   map[string]any
	tools        *Registry
	jobs         *JobManager
	cache        *Cache[*CallToolResult]
	human        *HumanModePolicy

	mu                  sync.RWMutex
	toolOpts            map[string]toolOptions
	prompts             map[string]promptEntry
	resources           map[string]resourceEntry
	templates           []templateEntry
	methods             map[string]MethodHandler
	subs                map[string]bool
	inFlight            map[inFlightKey]map[uint64]context.CancelFunc
	notifyFn            func(Notification)
	beforeToolCall      func(ctx context.Context, toolName string, args json.RawMessage) *RPCError
	progressURIPrefix   string
	validateInputSchema bool

	inFlightSeq atomic.Uint64
	initialized atomic.Bool
}

// NewServer creates an empty server.
func NewServer(cfg ServerConfig) *Server {
	if cfg.Name == "" {
		cfg.Name = "gongjang-mcp"
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	return &Server{
		name:         cfg.Name,
		version:      cfg.Version,
		instructions: cfg.Instructions,
		serverInfo:   cfg.ServerInfo,
		tools:        NewRegistry(),
		jobs:         NewJobManager(cfg.Budget),
		cache:        NewCache[*CallToolResult](cfg.CacheCapacity, cfg.CacheTTL),
		human:        NewHumanModePolicy(cfg.HumanMode),
		toolOpts:     make(map[string]toolOptions),
		prompts:      make(map[string]promptEntry),
		resources:    make(map[string]resourceEntry),
		methods:      make(map[string]MethodHandler),
		subs:                make(map[string]bool),
		inFlight:            make(map[inFlightKey]map[uint64]context.CancelFunc),
		beforeToolCall:      cfg.BeforeToolCall,
		progressURIPrefix:   cfg.ProgressURIPrefix,
		validateInputSchema: cfg.ValidateInputSchema,
	}
}

// SetBeforeToolCall sets or clears the optional pre-execution gate for tools/call.
func (s *Server) SetBeforeToolCall(fn func(ctx context.Context, toolName string, args json.RawMessage) *RPCError) {
	s.mu.Lock()
	s.beforeToolCall = fn
	s.mu.Unlock()
}

// SetServerInfo sets an extra serverInfo field returned by initialize.
func (s *Server) SetServerInfo(key string, val any) {
	if key == "" {
		return
	}
	s.mu.Lock()
	if s.serverInfo == nil {
		s.serverInfo = make(map[string]any)
	}
	s.serverInfo[key] = val
	s.mu.Unlock()
}

// Name returns the server name reported by initialize.
func (s *Server) Name() string { return s.name }

// Registry returns the underlying tool registry.
func (s *Server) Registry() *Registry { return s.tools }

// Jobs returns the async job manager.
func (s *Server) Jobs() *JobManager { return s.jobs }

// Cache returns the tool response cache.
func (s *Server) Cache() *Cache[*CallToolResult] { return s.cache }

// HumanMode returns the human-mode policy.
func (s *Server) HumanMode() *HumanModePolicy { return s.human }

// Initialized reports whether the client sent notifications/initialized.
func (s *Server) Initialized() bool { return s.initialized.Load() }

func buildToolOptions(opts []ToolOption) toolOptions {
	var o toolOptions
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

func (s *Server) setToolOptions(name string, o toolOptions, merge bool) {
	s.mu.Lock()
	if merge {
		o = s.toolOpts[name].merge(o)
	}
	s.toolOpts[name] = o
	s.mu.Unlock()
	if o.human {
		s.human.Mark(name)
	}
}

func (s *Server) toolOptions(name string) toolOptions {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.toolOpts[name]
}

// RegisterTool adds or replaces a tool with its handler. Handlers may
// return a *CallToolResult verbatim, any JSON-encodable payload (wrapped
// with TextResult), a *DomainError (sent as an error result), or an
// *RPCError (sent as a protocol error).
func (s *Server) RegisterTool(spec ToolSpec, fn ToolHandler, opts ...ToolOption) error {
	if err := s.tools.Register(spec, fn); err != nil {
		return err
	}
	s.setToolOptions(spec.Name, buildToolOptions(opts), false)
	return nil
}

// toolFileEntry is one tools.json element: a ToolSpec plus optional
// server-side options that are not sent to clients.
type toolFileEntry struct {
	ToolSpec
	Options struct {
		Async     bool `json:"async"`
		Cacheable bool `json:"cacheable"`
		Human     bool `json:"human"`
	} `json:"x-options"`
}

// LoadToolsJSON declares tools from a JSON array of tool specs, or an object
// {"tools": [...]}, typically embedded with //go:embed tools.json. Each entry
// may carry "x-options": {"async", "cacheable", "human"}. Tools without a
// handler yet answer NOT_IMPLEMENTED until bound with HandleTool; existing
// handlers are kept. The whole file is validated before anything is
// registered.
func (s *Server) LoadToolsJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	var entries []toolFileEntry
	var err error
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var wrap struct {
			Tools []toolFileEntry `json:"tools"`
		}
		err = fastjson.Unmarshal(trimmed, &wrap)
		entries = wrap.Tools
	} else {
		err = fastjson.Unmarshal(trimmed, &entries)
	}
	if err != nil {
		return fmt.Errorf("mcpcore: parse tools JSON: %w", err)
	}
	if len(entries) == 0 {
		return errors.New("mcpcore: tools JSON declares no tools")
	}
	seen := make(map[string]bool, len(entries))
	for i, e := range entries {
		if e.Name == "" {
			return fmt.Errorf("mcpcore: tools JSON entry %d has no name", i)
		}
		if seen[e.Name] {
			return fmt.Errorf("mcpcore: tools JSON declares %q twice", e.Name)
		}
		seen[e.Name] = true
		if len(e.InputSchema) > 0 {
			var obj map[string]any
			if err := fastjson.Unmarshal(e.InputSchema, &obj); err != nil || obj == nil {
				return fmt.Errorf("mcpcore: tool %q inputSchema must be a JSON object", e.Name)
			}
		}
	}
	for _, e := range entries {
		fn, ok := s.tools.handler(e.Name)
		if !ok {
			fn = notImplemented(e.Name)
		}
		if err := s.tools.Register(e.ToolSpec, fn); err != nil {
			return err
		}
		s.setToolOptions(e.Name, toolOptions{
			async:     e.Options.Async,
			cacheable: e.Options.Cacheable,
			human:     e.Options.Human,
		}, true)
	}
	return nil
}

func notImplemented(name string) ToolHandler {
	return func(context.Context, json.RawMessage) (any, error) {
		return nil, &DomainError{Code: ErrNotImplemented, Message: fmt.Sprintf("tool %q is declared but has no handler", name)}
	}
}

// HandleTool binds fn to a tool previously declared via LoadToolsJSON or
// RegisterTool. opts are merged with options declared in tools.json.
func (s *Server) HandleTool(name string, fn ToolHandler, opts ...ToolOption) error {
	spec, ok := s.tools.Spec(name)
	if !ok {
		return fmt.Errorf("mcpcore: tool %q is not declared", name)
	}
	if err := s.tools.Register(spec, fn); err != nil {
		return err
	}
	s.setToolOptions(name, buildToolOptions(opts), true)
	return nil
}

// RegisterPrompt adds or replaces a prompt template.
func (s *Server) RegisterPrompt(spec PromptSpec, fn PromptHandler) error {
	if spec.Name == "" {
		return errors.New("mcpcore: empty prompt name")
	}
	if fn == nil {
		return fmt.Errorf("mcpcore: nil handler for prompt %q", spec.Name)
	}
	s.mu.Lock()
	s.prompts[spec.Name] = promptEntry{spec: spec, fn: fn}
	s.mu.Unlock()
	return nil
}

// RegisterResource adds or replaces a concrete resource.
func (s *Server) RegisterResource(spec ResourceSpec, fn ResourceHandler) error {
	if spec.URI == "" {
		return errors.New("mcpcore: empty resource URI")
	}
	if fn == nil {
		return fmt.Errorf("mcpcore: nil handler for resource %q", spec.URI)
	}
	if spec.Name == "" {
		spec.Name = spec.URI
	}
	s.mu.Lock()
	s.resources[spec.URI] = resourceEntry{spec: spec, fn: fn}
	s.mu.Unlock()
	return nil
}

// RegisterResourceTemplate adds a templated resource. Templates are matched
// in registration order after concrete resources.
func (s *Server) RegisterResourceTemplate(spec ResourceTemplate, fn ResourceTemplateHandler) error {
	if fn == nil {
		return fmt.Errorf("mcpcore: nil handler for resource template %q", spec.URITemplate)
	}
	tmpl, err := compileTemplate(spec.URITemplate)
	if err != nil {
		return err
	}
	if spec.Name == "" {
		spec.Name = spec.URITemplate
	}
	s.mu.Lock()
	s.templates = append(s.templates, templateEntry{spec: spec, tmpl: tmpl, fn: fn})
	s.mu.Unlock()
	return nil
}

// RegisterMethod adds a custom JSON-RPC method or notification handler.
// Built-in MCP methods cannot be overridden.
func (s *Server) RegisterMethod(method string, fn MethodHandler) error {
	if method == "" || fn == nil {
		return errors.New("mcpcore: RegisterMethod needs a method name and handler")
	}
	if builtinMethods[method] {
		return fmt.Errorf("mcpcore: cannot override built-in method %q", method)
	}
	s.mu.Lock()
	s.methods[method] = fn
	s.mu.Unlock()
	return nil
}

var jobIDSchema = json.RawMessage(`{"type":"object","properties":{"job_id":{"type":"string"}},"required":["job_id"]}`)

// RegisterJobTools adds the job_status and job_cancel tools backed by Jobs().
func (s *Server) RegisterJobTools() error {
	parse := func(args json.RawMessage) (string, error) {
		var p struct {
			JobID string `json:"job_id"`
		}
		if err := fastjson.Unmarshal(args, &p); err != nil || p.JobID == "" {
			return "", &DomainError{Code: ErrInvalidParameter, Message: "job_id is required"}
		}
		return p.JobID, nil
	}
	err := s.RegisterTool(ToolSpec{
		Name:        "job_status",
		Description: "Return status, progress, and result of an async job.",
		InputSchema: jobIDSchema,
	}, func(_ context.Context, args json.RawMessage) (any, error) {
		id, err := parse(args)
		if err != nil {
			return nil, err
		}
		rec, ok := s.jobs.Get(id)
		if !ok {
			return nil, &DomainError{Code: ErrJobNotFound, Message: fmt.Sprintf("job %q not found", id)}
		}
		return rec, nil
	})
	if err != nil {
		return err
	}
	return s.RegisterTool(ToolSpec{
		Name:        "job_cancel",
		Description: "Cooperatively cancel an async job.",
		InputSchema: jobIDSchema,
	}, func(_ context.Context, args json.RawMessage) (any, error) {
		id, err := parse(args)
		if err != nil {
			return nil, err
		}
		if !s.jobs.Cancel(id) {
			return nil, &DomainError{Code: ErrJobNotFound, Message: fmt.Sprintf("job %q not found", id)}
		}
		return map[string]any{"job_id": id, "cancelled": true}, nil
	})
}

// SetNotifier binds the transport callback for server-to-client
// notifications.
func (s *Server) SetNotifier(fn func(Notification)) {
	s.mu.Lock()
	s.notifyFn = fn
	s.mu.Unlock()
}

// Notify sends a notification through the bound transport, if any.
func (s *Server) Notify(method string, params any) {
	s.mu.RLock()
	fn := s.notifyFn
	s.mu.RUnlock()
	if fn != nil {
		fn(Notification{JSONRPC: "2.0", Method: method, Params: params})
	}
}

// NotifyResourceUpdated emits notifications/resources/updated when a client
// subscribed to uri.
func (s *Server) NotifyResourceUpdated(uri string) {
	s.mu.RLock()
	subscribed := s.subs[uri]
	s.mu.RUnlock()
	if subscribed {
		s.Notify("notifications/resources/updated", map[string]any{"uri": uri})
	}
}

func (s *Server) emitProgress(token any, progress, total float64, msg string) {
	s.Notify("notifications/progress", map[string]any{
		"progressToken": token,
		"progress":      progress,
		"total":         total,
		"message":       msg,
	})
}

// Shutdown cancels all in-flight requests and async jobs.
func (s *Server) Shutdown() {
	s.jobs.CancelAll()
	s.mu.Lock()
	for _, entries := range s.inFlight {
		for _, cancel := range entries {
			cancel()
		}
	}
	clear(s.inFlight)
	s.mu.Unlock()
}

type sessionIDKey struct{}

// WithSessionID scopes requests (and their cancellation) to a transport
// session.
func WithSessionID(ctx context.Context, sessionID string) context.Context {
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, sessionIDKey{}, sessionID)
}

// SessionIDFromContext returns the session set by WithSessionID, or "".
func SessionIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(sessionIDKey{}).(string)
	return id
}

// HandleRaw parses and dispatches one frame, returning nil for
// notifications.
func (s *Server) HandleRaw(ctx context.Context, raw []byte) *Response {
	req, errResp := ParseRequest(raw)
	if errResp != nil {
		return errResp
	}
	return s.Dispatch(ctx, req)
}

// HandleRequest dispatches a parsed JSON-RPC 2.0 request or notification.
// It is a nil-safe alias for Dispatch.
func (s *Server) HandleRequest(ctx context.Context, req *Request) *Response {
	if req == nil {
		return &Response{
			JSONRPC: "2.0",
			Error:   &RPCError{Code: CodeInvalidRequest, Message: "invalid JSON-RPC 2.0 request: nil request"},
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return s.Dispatch(ctx, req)
}

// Dispatch handles a parsed request and returns its response, or nil for a
// notification. Requests can be cancelled with notifications/cancelled from
// the same session.
func (s *Server) Dispatch(ctx context.Context, req *Request) *Response {
	if req.IsNotification() {
		s.handleNotification(ctx, req)
		return nil
	}
	key := inFlightKey{sessionID: SessionIDFromContext(ctx), reqID: strings.TrimSpace(string(req.ID))}
	seq := s.inFlightSeq.Add(1)
	reqCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	if s.inFlight[key] == nil {
		s.inFlight[key] = make(map[uint64]context.CancelFunc)
	}
	s.inFlight[key][seq] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		if entries := s.inFlight[key]; entries != nil {
			delete(entries, seq)
			if len(entries) == 0 {
				delete(s.inFlight, key)
			}
		}
		s.mu.Unlock()
	}()

	res, rpcErr := s.dispatch(reqCtx, req)
	if rpcErr != nil {
		return &Response{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}
	}
	return &Response{JSONRPC: "2.0", ID: req.ID, Result: res}
}

func (s *Server) handleNotification(ctx context.Context, req *Request) {
	switch req.Method {
	case "notifications/initialized":
		s.initialized.Store(true)
	case "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if err := fastjson.Unmarshal(req.Params, &p); err != nil {
			return
		}
		reqID := strings.TrimSpace(string(p.RequestID))
		if reqID == "" || reqID == "null" {
			return
		}
		key := inFlightKey{sessionID: SessionIDFromContext(ctx), reqID: reqID}
		s.mu.RLock()
		cancels := make([]context.CancelFunc, 0, len(s.inFlight[key]))
		for _, cancel := range s.inFlight[key] {
			cancels = append(cancels, cancel)
		}
		s.mu.RUnlock()
		for _, cancel := range cancels {
			cancel()
		}
	default:
		s.mu.RLock()
		fn := s.methods[req.Method]
		s.mu.RUnlock()
		if fn != nil {
			_, _ = invokeMethodSafe(ctx, fn, req.Params)
		}
	}
}

func invokeMethodSafe(ctx context.Context, fn MethodHandler, params json.RawMessage) (res any, err error) {
	defer func() {
		if r := recover(); r != nil {
			res = nil
			err = &RPCError{Code: CodeInternalError, Message: fmt.Sprintf("method handler panic: %v", r)}
		}
	}()
	return fn(ctx, params)
}

func (s *Server) dispatch(ctx context.Context, req *Request) (any, *RPCError) {
	switch req.Method {
	case "initialize":
		return s.initialize(req.Params), nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.human.FilterTools(s.tools.List())}, nil
	case "tools/call":
		return s.callTool(ctx, req.Params)
	case "resources/list":
		return map[string]any{"resources": s.listResources()}, nil
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": s.listTemplates()}, nil
	case "resources/read":
		return s.readResource(ctx, req.Params)
	case "resources/subscribe", "resources/unsubscribe":
		var p struct {
			URI string `json:"uri"`
		}
		if err := fastjson.Unmarshal(req.Params, &p); err != nil || p.URI == "" {
			return nil, &RPCError{Code: CodeInvalidParams, Message: req.Method + " requires uri"}
		}
		s.mu.Lock()
		if req.Method == "resources/subscribe" {
			s.subs[p.URI] = true
		} else {
			delete(s.subs, p.URI)
		}
		s.mu.Unlock()
		return map[string]any{}, nil
	case "prompts/list":
		return map[string]any{"prompts": s.listPrompts()}, nil
	case "prompts/get":
		return s.getPrompt(ctx, req.Params)
	}
	s.mu.RLock()
	fn := s.methods[req.Method]
	s.mu.RUnlock()
	if fn == nil {
		return nil, &RPCError{Code: CodeMethodNotFound, Message: fmt.Sprintf("method %q not found", req.Method)}
	}
	res, err := invokeMethodSafe(ctx, fn, req.Params)
	if err != nil {
		return nil, toRPCError(err)
	}
	if res == nil {
		res = map[string]any{}
	}
	return res, nil
}

func (s *Server) initialize(params json.RawMessage) map[string]any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = fastjson.Unmarshal(params, &p)
	ver := ProtocolVersionLatest
	if p.ProtocolVersion == ProtocolVersionCompat {
		ver = ProtocolVersionCompat
	}
	s.mu.RLock()
	info := make(map[string]any, len(s.serverInfo)+2)
	for k, v := range s.serverInfo {
		info[k] = v
	}
	s.mu.RUnlock()
	info["name"] = s.name
	info["version"] = s.version
	out := map[string]any{
		"protocolVersion": ver,
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": false},
			"resources": map[string]any{"subscribe": true, "listChanged": false},
			"prompts":   map[string]any{"listChanged": false},
			"logging":   map[string]any{},
		},
		"serverInfo": info,
	}
	if s.instructions != "" {
		out["instructions"] = s.instructions
	}
	return out
}
