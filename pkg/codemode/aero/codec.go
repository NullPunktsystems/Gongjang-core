// Package aero bridges neural.AeroModel policies and gradients directly to
// codemode.Registry without any JavaScript runtime dependency.
package aero

import (
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

// ErrInvalidArgs is returned when predicted arguments are missing or non-finite.
var ErrInvalidArgs = errors.New("codemode/aero: invalid policy arguments")

// ToolCodec encodes neural policy argument vectors into schema-validated JSON payloads.
type ToolCodec struct{}

// EncodeArgs encodes argMean into a JSON object matching toolSpec and schema,
// clamping numeric values, rounding integers, thresholding booleans, mapping enums,
// rejecting NaN/Inf, and validating with codemode.ValidateAgainstSchema.
func (ToolCodec) EncodeArgs(toolSpec neural.AeroPolicyToolSpec, schema map[string]any, argMean []float64) (json.RawMessage, error) {
	return EncodeArgs(toolSpec, schema, argMean)
}

// EncodeArgs encodes argMean into a schema-validated JSON object for toolSpec.
func EncodeArgs(toolSpec neural.AeroPolicyToolSpec, schema map[string]any, argMean []float64) (json.RawMessage, error) {
	nArgs := len(toolSpec.ArgNames)
	if nArgs == 0 {
		raw := json.RawMessage(`{}`)
		if len(schema) > 0 {
			if err := codemode.ValidateAgainstSchema(schema, raw); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrInvalidArgs, err)
			}
		}
		return raw, nil
	}
	if len(argMean) < nArgs {
		return nil, fmt.Errorf("%w: got %d args for tool %q, want %d", ErrInvalidArgs, len(argMean), toolSpec.ToolName, nArgs)
	}

	props, _ := schema["properties"].(map[string]any)
	obj := make(map[string]any, nArgs)

	for i, name := range toolSpec.ArgNames {
		v := argMean[i]
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("%w: tool %q arg %q is non-finite", ErrInvalidArgs, toolSpec.ToolName, name)
		}

		var propSchema map[string]any
		if props != nil {
			propSchema, _ = props[name].(map[string]any)
		}

		// 1. Enum mapping (prefer schema enum if present, else toolSpec.ArgEnumValues).
		if enumVals := resolveEnumValues(toolSpec, i, propSchema); len(enumVals) > 0 {
			idx := int(math.Round(v))
			if idx < 0 {
				idx = 0
			} else if idx >= len(enumVals) {
				idx = len(enumVals) - 1
			}
			obj[name] = enumVals[idx]
			continue
		}

		// 2. Boolean thresholding.
		if isBoolArg(toolSpec, i, propSchema) {
			obj[name] = v >= 0.5
			continue
		}

		// 3. Numeric / Integer clamping to the intersection of toolSpec and schema bounds.
		clamped := clampNumericArg(v, toolSpec, i, propSchema)
		if isIntArg(toolSpec, i, propSchema) {
			iv := int64(math.Round(clamped))
			lo, hasLo, hi, hasHi := effectiveBounds(toolSpec, i, propSchema)
			if hasLo {
				minI := int64(math.Ceil(lo))
				if iv < minI {
					iv = minI
				}
			}
			if hasHi {
				maxI := int64(math.Floor(hi))
				if iv > maxI {
					iv = maxI
				}
			}
			obj[name] = iv
			continue
		}
		obj[name] = clamped
	}

	raw, err := fastjson.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal args: %v", ErrInvalidArgs, err)
	}
	if len(schema) > 0 {
		if err := codemode.ValidateAgainstSchema(schema, raw); err != nil {
			return nil, fmt.Errorf("%w: schema validation failed for %q: %v", ErrInvalidArgs, toolSpec.ToolName, err)
		}
	}
	return raw, nil
}

func resolveEnumValues(spec neural.AeroPolicyToolSpec, idx int, propSchema map[string]any) []any {
	if propSchema != nil {
		if rawEnum, ok := propSchema["enum"]; ok {
			switch e := rawEnum.(type) {
			case []any:
				if len(e) > 0 {
					return e
				}
			case []string:
				if len(e) > 0 {
					out := make([]any, len(e))
					for i, s := range e {
						out[i] = s
					}
					return out
				}
			}
		}
	}
	if idx < len(spec.ArgEnumValues) && len(spec.ArgEnumValues[idx]) > 0 {
		out := make([]any, len(spec.ArgEnumValues[idx]))
		for i, s := range spec.ArgEnumValues[idx] {
			out[i] = s
		}
		return out
	}
	return nil
}

func isBoolArg(spec neural.AeroPolicyToolSpec, idx int, propSchema map[string]any) bool {
	if idx < len(spec.ArgIsBool) && spec.ArgIsBool[idx] {
		return true
	}
	if propSchema != nil {
		if t, ok := propSchema["type"].(string); ok && t == "boolean" {
			return true
		}
	}
	return false
}

func isIntArg(spec neural.AeroPolicyToolSpec, idx int, propSchema map[string]any) bool {
	if idx < len(spec.ArgIsInt) && spec.ArgIsInt[idx] {
		return true
	}
	if propSchema != nil {
		if t, ok := propSchema["type"].(string); ok && t == "integer" {
			return true
		}
	}
	return false
}

func effectiveBounds(spec neural.AeroPolicyToolSpec, idx int, propSchema map[string]any) (lo float64, hasLo bool, hi float64, hasHi bool) {
	if idx < len(spec.ArgMin) && isFinite(spec.ArgMin[idx]) {
		lo = spec.ArgMin[idx]
		hasLo = true
	}
	if idx < len(spec.ArgMax) && isFinite(spec.ArgMax[idx]) {
		hi = spec.ArgMax[idx]
		hasHi = true
	}

	var sLo, sHi float64
	var hasSLo, hasSHi bool
	if propSchema != nil {
		if v, ok := schemaFloat(propSchema["minimum"]); ok {
			sLo = v
			hasSLo = true
		}
		if v, ok := schemaFloat(propSchema["exclusiveMinimum"]); ok {
			exLo := math.Nextafter(v, math.Inf(1))
			if !hasSLo || exLo > sLo {
				sLo = exLo
				hasSLo = true
			}
		}
		if v, ok := schemaFloat(propSchema["maximum"]); ok {
			sHi = v
			hasSHi = true
		}
		if v, ok := schemaFloat(propSchema["exclusiveMaximum"]); ok {
			exHi := math.Nextafter(v, math.Inf(-1))
			if !hasSHi || exHi < sHi {
				sHi = exHi
				hasSHi = true
			}
		}
	}

	if hasSLo && (!hasLo || sLo > lo) {
		lo = sLo
		hasLo = true
	}
	if hasSHi && (!hasHi || sHi < hi) {
		hi = sHi
		hasHi = true
	}
	if hasLo && hasHi && lo > hi {
		// Schema bounds are authoritative for ValidateAgainstSchema.
		lo, hasLo = sLo, hasSLo
		hi, hasHi = sHi, hasSHi
	}
	return lo, hasLo, hi, hasHi
}

func clampNumericArg(v float64, spec neural.AeroPolicyToolSpec, idx int, propSchema map[string]any) float64 {
	lo, hasLo, hi, hasHi := effectiveBounds(spec, idx, propSchema)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		if hasLo && hasHi {
			return 0.5 * (lo + hi)
		}
		if hasLo {
			return lo
		}
		if hasHi {
			return hi
		}
		return 0
	}
	if hasLo && v < lo {
		v = lo
	}
	if hasHi && v > hi {
		v = hi
	}
	return v
}

func schemaFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, isFinite(n)
	case float32:
		f := float64(n)
		return f, isFinite(f)
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil && isFinite(f)
	default:
		return 0, false
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
