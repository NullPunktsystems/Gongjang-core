package mcpcore

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
)

// Supported MCP protocol versions, newest first.
const (
	ProtocolVersionLatest = "2025-03-26"
	ProtocolVersionCompat = "2024-11-05"
)

// JSON-RPC 2.0 error codes, plus application and MCP resource-not-found codes.
const (
	CodeParseError       = -32700
	CodeInvalidRequest   = -32600
	CodeMethodNotFound   = -32601
	CodeInvalidParams    = -32602
	CodeInternalError    = -32603
	CodeLicenseRequired  = -32001
	CodeResourceNotFound = -32002
)

// Domain error codes shared by Core tools. Applications may define more.
const (
	ErrInvalidParameter   = "INVALID_PARAMETER"
	ErrNotFound           = "NOT_FOUND"
	ErrNotImplemented     = "NOT_IMPLEMENTED"
	ErrInternal           = "INTERNAL_ERROR"
	ErrSolverNonFinite    = "SOLVER_NONFINITE"
	ErrBudgetExceeded     = "BUDGET_EXCEEDED"
	ErrJobNotFound        = "JOB_NOT_FOUND"
	ErrJobCancelled       = "JOB_CANCELLED"
	ErrBackendUnavailable = "BACKEND_UNAVAILABLE"
)

// Request is a JSON-RPC 2.0 request, or a notification when ID is absent.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// IsNotification reports whether the request carries no ID.
func (r *Request) IsNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
}

// Response is a JSON-RPC 2.0 response.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Notification is a server-to-client JSON-RPC 2.0 notification.
type Notification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// RPCError is a protocol-level JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

// DomainError is a structured tool-level error returned inside a
// CallToolResult with IsError set, so agents can inspect and self-correct.
type DomainError struct {
	Code        string         `json:"code"`
	Message     string         `json:"message"`
	Details     map[string]any `json:"details,omitempty"`
	Remediation string         `json:"remediation,omitempty"`
}

func (e *DomainError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// ContentBlock is an MCP content item ("text", "image", or "resource").
type ContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

// CallToolResult is the MCP tools/call result envelope.
type CallToolResult struct {
	Content []ContentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

// TextResult encodes payload as JSON text content. Non-finite floats yield
// an ErrSolverNonFinite error result rather than an encoding failure.
func TextResult(payload any) (*CallToolResult, error) {
	if err := CheckFinite(payload); err != nil {
		return ErrorResult(&DomainError{Code: ErrSolverNonFinite, Message: err.Error()}), nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("mcpcore: marshal tool result: %w", err)
	}
	return &CallToolResult{Content: []ContentBlock{{Type: "text", Text: string(raw)}}}, nil
}

// ErrorResult wraps derr into a CallToolResult with IsError set.
func ErrorResult(derr *DomainError) *CallToolResult {
	raw, err := json.Marshal(map[string]any{"error": derr})
	if err != nil {
		raw = []byte(`{"error":{"code":"INTERNAL_ERROR","message":"failed to encode error"}}`)
	}
	return &CallToolResult{
		Content: []ContentBlock{{Type: "text", Text: string(raw)}},
		IsError: true,
	}
}

// CheckFinite reports the first NaN or Inf found in v, descending into
// generic JSON containers, float slices/maps, and exported struct fields.
func CheckFinite(v any) error {
	switch x := v.(type) {
	case nil, string, bool, int, int64, uint64, json.RawMessage, []byte:
		return nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Errorf("non-finite float64 value %v", x)
		}
		return nil
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return fmt.Errorf("non-finite float32 value %v", x)
		}
		return nil
	case []float64:
		for _, f := range x {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return fmt.Errorf("non-finite float64 value %v", f)
			}
		}
		return nil
	case map[string]float64:
		for _, f := range x {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return fmt.Errorf("non-finite float64 value %v", f)
			}
		}
		return nil
	case []any:
		for _, item := range x {
			if err := CheckFinite(item); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		for _, val := range x {
			if err := CheckFinite(val); err != nil {
				return err
			}
		}
		return nil
	default:
		return checkFiniteReflect(reflect.ValueOf(v), nil)
	}
}

func checkFiniteReflect(rv reflect.Value, seen map[uintptr]struct{}) error {
	if !rv.IsValid() {
		return nil
	}
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("non-finite %s value %v", rv.Kind(), f)
		}
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		ptr := rv.Pointer()
		if seen == nil {
			seen = make(map[uintptr]struct{})
		}
		if _, ok := seen[ptr]; ok {
			return nil
		}
		seen[ptr] = struct{}{}
		return checkFiniteReflect(rv.Elem(), seen)
	case reflect.Interface:
		if rv.IsNil() {
			return nil
		}
		return checkFiniteReflect(rv.Elem(), seen)
	case reflect.Struct:
		rt := rv.Type()
		for i := range rv.NumField() {
			if !rt.Field(i).IsExported() {
				continue
			}
			if err := checkFiniteReflect(rv.Field(i), seen); err != nil {
				return err
			}
		}
	case reflect.Slice:
		if rv.IsNil() || rv.Type().Elem().Kind() == reflect.Uint8 {
			return nil
		}
		for i := range rv.Len() {
			if err := checkFiniteReflect(rv.Index(i), seen); err != nil {
				return err
			}
		}
	case reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return nil
		}
		for i := range rv.Len() {
			if err := checkFiniteReflect(rv.Index(i), seen); err != nil {
				return err
			}
		}
	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		iter := rv.MapRange()
		for iter.Next() {
			if err := checkFiniteReflect(iter.Value(), seen); err != nil {
				return err
			}
		}
	}
	return nil
}

// marshalFrame encodes v; an unencodable *Response (e.g. a NaN result) is
// replaced by an internal-error response with the same ID.
func marshalFrame(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err == nil {
		return raw, nil
	}
	resp, ok := v.(*Response)
	if !ok {
		return nil, err
	}
	return json.Marshal(&Response{
		JSONRPC: "2.0",
		ID:      resp.ID,
		Error:   &RPCError{Code: CodeInternalError, Message: "encode response: " + err.Error()},
	})
}

// ParseRequest decodes and validates one JSON-RPC 2.0 frame. On failure it
// returns a ready-to-send error response instead of a request.
func ParseRequest(raw []byte) (*Request, *Response) {
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, &Response{
			JSONRPC: "2.0",
			Error:   &RPCError{Code: CodeParseError, Message: "parse error: " + err.Error()},
		}
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return nil, &Response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: CodeInvalidRequest, Message: "invalid JSON-RPC 2.0 request"},
		}
	}
	return &req, nil
}
