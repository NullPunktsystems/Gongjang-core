// Package mcp serves a codemode.Registry over MCP JSON-RPC 2.0 in either
// 3-tool Code-Mode (search, execute, info) or Classic full-catalog mode.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/sandbox"
)

// Mode selects how tools are exposed over MCP.
type Mode string

const (
	ModeCodeMode Mode = "codemode"
	ModeClassic  Mode = "classic"
)

const (
	protocolVersionLatest = "2025-03-26"
	protocolVersionCompat = "2024-11-05"

	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603

	maxFrameBytes = 8 * 1024 * 1024
)

// ServerConfig configures a Code-Mode or Classic MCP server.
type ServerConfig struct {
	AppName           string
	Version           string
	Mode              Mode
	ReadOnly          bool
	TierLabel         string
	GateChecker       codemode.GateChecker
	Limits            sandbox.Limits
	ClassicUseAliases bool
	EnablePlanTool    bool
}

// Server dispatches MCP JSON-RPC 2.0 requests against a codemode.Registry.
type Server struct {
	reg *codemode.Registry
	cfg ServerConfig

	specMu        sync.RWMutex
	cachedSpecVer uint64
	cachedSpec    *sandbox.PreparedSpec
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (r *rpcRequest) isNotification() bool {
	trimmed := bytes.TrimSpace(r.ID)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callToolResult struct {
	Content []contentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// NewServer constructs an MCP Server backed by reg.
func NewServer(reg *codemode.Registry, cfg ServerConfig) *Server {
	if reg == nil {
		reg = codemode.NewRegistry()
	}
	if strings.TrimSpace(cfg.AppName) == "" {
		cfg.AppName = "gongjang-mcp"
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = "dev"
	}
	if cfg.Mode == "" {
		cfg.Mode = ModeCodeMode
	}
	return &Server{
		reg: reg,
		cfg: cfg,
	}
}

// HandleRaw parses and dispatches one JSON-RPC 2.0 frame.
// Returns nil for notifications.
func (s *Server) HandleRaw(ctx context.Context, raw []byte) []byte {
	if ctx == nil {
		ctx = context.Background()
	}
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return marshalResponse(&rpcResponse{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: codeParseError, Message: "parse error: " + err.Error()},
		})
	}
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		return marshalResponse(&rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: codeInvalidRequest, Message: "invalid JSON-RPC 2.0 request"},
		})
	}
	if req.isNotification() {
		return nil
	}

	res, rpcErr := s.dispatch(ctx, &req)
	if rpcErr != nil {
		return marshalResponse(&rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   rpcErr,
		})
	}
	return marshalResponse(&rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  res,
	})
}

func (s *Server) dispatch(ctx context.Context, req *rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req.Params), nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return s.handleToolsList(), nil
	case "tools/call":
		return s.handleToolsCall(ctx, req.Params)
	default:
		return nil, &rpcError{
			Code:    codeMethodNotFound,
			Message: fmt.Sprintf("method not found: %s", req.Method),
		}
	}
}

func (s *Server) handleInitialize(params json.RawMessage) map[string]any {
	proto := protocolVersionLatest
	if len(bytes.TrimSpace(params)) > 0 {
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(params, &p) == nil && p.ProtocolVersion == protocolVersionCompat {
			proto = protocolVersionCompat
		}
	}
	return map[string]any{
		"protocolVersion": proto,
		"capabilities": map[string]any{
			"tools": map[string]any{
				"listChanged": false,
			},
		},
		"serverInfo": map[string]any{
			"name":    s.cfg.AppName,
			"version": s.cfg.Version,
			"mode":    string(s.cfg.Mode),
		},
	}
}

func (s *Server) handleToolsList() map[string]any {
	if s.cfg.Mode == ModeClassic {
		return map[string]any{"tools": s.classicToolsList()}
	}
	return map[string]any{"tools": s.codeModeToolsList()}
}

func (s *Server) handleToolsCall(ctx context.Context, params json.RawMessage) (any, *rpcError) {
	var p toolCallParams
	if err := json.Unmarshal(params, &p); err != nil || strings.TrimSpace(p.Name) == "" {
		return nil, &rpcError{
			Code:    codeInvalidParams,
			Message: "tools/call requires a non-empty tool name",
		}
	}
	if s.cfg.Mode == ModeClassic {
		return s.callClassicTool(ctx, p)
	}
	return s.callCodeModeTool(ctx, p)
}

// ServeStdio serves newline-delimited JSON-RPC 2.0 frames from r to w until
// EOF, context cancellation, or I/O error.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := readLineLimited(br, maxFrameBytes)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			if resp := s.HandleRaw(ctx, trimmed); len(resp) > 0 {
				if _, werr := w.Write(append(resp, '\n')); werr != nil {
					return werr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

// HTTPHandler returns an http.Handler serving JSON-RPC 2.0 requests over POST.
func (s *Server) HTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !isLoopbackOrigin(origin) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxFrameBytes)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		resp := s.HandleRaw(r.Context(), body)
		if len(resp) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(resp)
	})
}

func isLoopbackOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func readLineLimited(r *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		frag, isPrefix, err := r.ReadLine()
		if len(frag) > 0 {
			if len(buf)+len(frag) > limit {
				return nil, fmt.Errorf("mcp: frame exceeds %d bytes", limit)
			}
			buf = append(buf, frag...)
		}
		if err != nil {
			return buf, err
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

func marshalResponse(resp *rpcResponse) []byte {
	raw, err := json.Marshal(resp)
	if err == nil {
		return raw
	}
	fallback, _ := json.Marshal(&rpcResponse{
		JSONRPC: "2.0",
		ID:      resp.ID,
		Error:   &rpcError{Code: codeInternalError, Message: "encode response: " + err.Error()},
	})
	return fallback
}

func jsonTextResult(payload any) *callToolResult {
	raw, err := json.Marshal(payload)
	if err != nil {
		return errorToolResult("internal_error", fmt.Sprintf("marshal result: %v", err))
	}
	return &callToolResult{
		Content: []contentBlock{{Type: "text", Text: string(raw)}},
	}
}

func errorToolResult(code, message string) *callToolResult {
	raw, err := json.Marshal(map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
	if err != nil {
		raw = []byte(`{"error":{"code":"internal_error","message":"failed to encode error"}}`)
	}
	return &callToolResult{
		Content: []contentBlock{{Type: "text", Text: string(raw)}},
		IsError: true,
	}
}

func classifyCallError(err error) string {
	switch {
	case errors.Is(err, codemode.ErrNotFound):
		return "not_found"
	case errors.Is(err, codemode.ErrValidation):
		return "invalid_input"
	case errors.Is(err, codemode.ErrReadOnly):
		return "read_only"
	case errors.Is(err, codemode.ErrGateDenied):
		return "gate_denied"
	case errors.Is(err, sandbox.ErrTimeout):
		return "timeout"
	case errors.Is(err, sandbox.ErrCallLimit):
		return "call_limit"
	case errors.Is(err, sandbox.ErrOutputTooLarge):
		return "output_too_large"
	case errors.Is(err, sandbox.ErrScriptError):
		return "script_error"
	default:
		return "tool_error"
	}
}
