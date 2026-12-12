package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
)

// Args wraps a decoded JSON object of MCP tool arguments with strict typed
// extractors that return structured *mcpcore.DomainError on type or range errors.
type Args struct {
	raw map[string]any
}

// ParseArgs decodes raw JSON tool arguments into Args. Empty or null input
// produces an empty Args map; non-object JSON returns an INVALID_PARAMETER error.
func ParseArgs(raw json.RawMessage) (Args, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return Args{raw: map[string]any{}}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return Args{}, InvalidParam(fmt.Sprintf("invalid JSON arguments: %v", err))
	}
	if m == nil {
		m = map[string]any{}
	}
	return Args{raw: m}, nil
}

// Decode unmarshals raw JSON arguments directly into T and verifies that all
// numeric fields are finite.
func Decode[T any](raw json.RawMessage) (T, error) {
	var out T
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return out, nil
	}
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return out, InvalidParam(fmt.Sprintf("decode arguments: %v", err))
	}
	if err := mcpcore.CheckFinite(out); err != nil {
		return out, InvalidParam(fmt.Sprintf("non-finite argument: %v", err))
	}
	return out, nil
}

// Has reports whether key is present and non-null.
func (a Args) Has(key string) bool {
	if a.raw == nil {
		return false
	}
	v, ok := a.raw[key]
	return ok && v != nil
}

// RequireString extracts a required non-empty string argument.
func (a Args) RequireString(key string) (string, error) {
	if !a.Has(key) {
		return "", InvalidParam(fmt.Sprintf("missing required parameter %q", key))
	}
	s, ok := a.raw[key].(string)
	if !ok {
		return "", InvalidParam(fmt.Sprintf("parameter %q must be a string", key))
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", InvalidParam(fmt.Sprintf("parameter %q must not be empty", key))
	}
	return s, nil
}

// String extracts an optional string argument, returning def if absent.
func (a Args) String(key, def string) (string, error) {
	if !a.Has(key) {
		return def, nil
	}
	s, ok := a.raw[key].(string)
	if !ok {
		return "", InvalidParam(fmt.Sprintf("parameter %q must be a string", key))
	}
	return s, nil
}

// EnumString extracts a string argument and validates it against allowed values.
func (a Args) EnumString(key, def string, allowed ...string) (string, error) {
	s, err := a.String(key, def)
	if err != nil {
		return "", err
	}
	if !slices.Contains(allowed, s) {
		return "", InvalidParam(fmt.Sprintf("parameter %q=%q must be one of %v", key, s, allowed))
	}
	return s, nil
}

// RequireFloat extracts a required finite float64 argument.
func (a Args) RequireFloat(key string) (float64, error) {
	if !a.Has(key) {
		return 0, InvalidParam(fmt.Sprintf("missing required parameter %q", key))
	}
	v, ok := a.raw[key].(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, InvalidParam(fmt.Sprintf("parameter %q must be a finite number", key))
	}
	return v, nil
}

// Float extracts an optional finite float64 argument, returning def if absent.
func (a Args) Float(key string, def float64) (float64, error) {
	if !a.Has(key) {
		return def, nil
	}
	return a.RequireFloat(key)
}

// FloatRange extracts an optional float64 argument and checks [minV, maxV].
func (a Args) FloatRange(key string, def, minV, maxV float64) (float64, error) {
	v, err := a.Float(key, def)
	if err != nil {
		return 0, err
	}
	if v < minV || v > maxV {
		return 0, InvalidParam(fmt.Sprintf("parameter %q=%.6g out of range [%.6g, %.6g]", key, v, minV, maxV))
	}
	return v, nil
}

// RequireInt extracts a required integer argument, rejecting fractional numbers.
func (a Args) RequireInt(key string) (int, error) {
	if !a.Has(key) {
		return 0, InvalidParam(fmt.Sprintf("missing required parameter %q", key))
	}
	v, ok := a.raw[key].(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
		return 0, InvalidParam(fmt.Sprintf("parameter %q must be an integer", key))
	}
	return int(v), nil
}

// Int extracts an optional integer argument, returning def if absent.
func (a Args) Int(key string, def int) (int, error) {
	if !a.Has(key) {
		return def, nil
	}
	return a.RequireInt(key)
}

// IntRange extracts an optional integer argument and checks [minV, maxV].
func (a Args) IntRange(key string, def, minV, maxV int) (int, error) {
	v, err := a.Int(key, def)
	if err != nil {
		return 0, err
	}
	if v < minV || v > maxV {
		return 0, InvalidParam(fmt.Sprintf("parameter %q=%d out of range [%d, %d]", key, v, minV, maxV))
	}
	return v, nil
}

// Bool extracts an optional boolean argument, returning def if absent.
func (a Args) Bool(key string, def bool) (bool, error) {
	if !a.Has(key) {
		return def, nil
	}
	v, ok := a.raw[key].(bool)
	if !ok {
		return false, InvalidParam(fmt.Sprintf("parameter %q must be a boolean", key))
	}
	return v, nil
}

// StringSlice extracts an optional array of strings.
func (a Args) StringSlice(key string) ([]string, error) {
	if !a.Has(key) {
		return nil, nil
	}
	arr, ok := a.raw[key].([]any)
	if !ok {
		return nil, InvalidParam(fmt.Sprintf("parameter %q must be an array of strings", key))
	}
	out := make([]string, len(arr))
	for i, item := range arr {
		s, ok := item.(string)
		if !ok {
			return nil, InvalidParam(fmt.Sprintf("parameter %q[%d] must be a string", key, i))
		}
		out[i] = s
	}
	return out, nil
}

// FloatSlice extracts an optional array of finite float64 numbers.
func (a Args) FloatSlice(key string) ([]float64, error) {
	if !a.Has(key) {
		return nil, nil
	}
	arr, ok := a.raw[key].([]any)
	if !ok {
		return nil, InvalidParam(fmt.Sprintf("parameter %q must be an array of numbers", key))
	}
	out := make([]float64, len(arr))
	for i, item := range arr {
		f, ok := item.(float64)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, InvalidParam(fmt.Sprintf("parameter %q[%d] must be a finite number", key, i))
		}
		out[i] = f
	}
	return out, nil
}

// SubObject extracts a nested JSON object as Args.
func (a Args) SubObject(key string) (Args, bool, error) {
	if !a.Has(key) {
		return Args{}, false, nil
	}
	m, ok := a.raw[key].(map[string]any)
	if !ok {
		return Args{}, false, InvalidParam(fmt.Sprintf("parameter %q must be an object", key))
	}
	return Args{raw: m}, true, nil
}

// InvalidParam constructs a structured INVALID_PARAMETER DomainError.
func InvalidParam(msg string, details ...map[string]any) *mcpcore.DomainError {
	de := &mcpcore.DomainError{
		Code:    mcpcore.ErrInvalidParameter,
		Message: msg,
	}
	if len(details) > 0 && details[0] != nil {
		de.Details = details[0]
	}
	return de
}

// NotFound constructs a structured NOT_FOUND DomainError.
func NotFound(msg string) *mcpcore.DomainError {
	return &mcpcore.DomainError{
		Code:    mcpcore.ErrNotFound,
		Message: msg,
	}
}

// BackendUnavailable constructs a structured BACKEND_UNAVAILABLE DomainError.
func BackendUnavailable(msg string) *mcpcore.DomainError {
	return &mcpcore.DomainError{
		Code:    mcpcore.ErrBackendUnavailable,
		Message: msg,
	}
}

// InternalErr constructs a structured INTERNAL_ERROR DomainError.
func InternalErr(msg string) *mcpcore.DomainError {
	return &mcpcore.DomainError{
		Code:    mcpcore.ErrInternal,
		Message: msg,
	}
}

// JSONResult encodes payload into a validated MCP text result.
func JSONResult(payload any) (*mcpcore.CallToolResult, error) {
	return mcpcore.TextResult(payload)
}
