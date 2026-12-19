package mcpcore

import (
	"bytes"
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"fmt"
	"math"
)

// ValidateToolArgsJSON validates a JSON object of tool arguments against a
// JSON Schema object (checking required fields, string enums, numeric bounds,
// and finite numeric values). Empty inputSchema is treated as unconstrained.
func ValidateToolArgsJSON(inputSchema, rawArgs json.RawMessage) error {
	trimmedArgs := bytes.TrimSpace(rawArgs)
	var args map[string]any
	if len(trimmedArgs) > 0 && !bytes.Equal(trimmedArgs, []byte("null")) {
		if err := fastjson.Unmarshal(trimmedArgs, &args); err != nil {
			return fmt.Errorf("invalid arguments JSON: %w", err)
		}
	}
	if args == nil {
		args = map[string]any{}
	}
	if err := CheckFinite(args); err != nil {
		return fmt.Errorf("non-finite argument: %w", err)
	}
	trimmedSchema := bytes.TrimSpace(inputSchema)
	if len(trimmedSchema) == 0 || bytes.Equal(trimmedSchema, []byte("null")) {
		return nil
	}
	var sch struct {
		Required   []string                  `json:"required"`
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := fastjson.Unmarshal(trimmedSchema, &sch); err != nil {
		return nil
	}
	for _, field := range sch.Required {
		if _, exists := args[field]; !exists {
			return fmt.Errorf("missing required parameter %q", field)
		}
	}
	for k, v := range args {
		prop, ok := sch.Properties[k]
		if !ok || prop == nil {
			continue
		}
		if enumRaw, hasEnum := prop["enum"].([]any); hasEnum && len(enumRaw) > 0 {
			s, isStr := v.(string)
			if !isStr {
				return fmt.Errorf("parameter %q must be a string enum", k)
			}
			matched := false
			for _, ev := range enumRaw {
				if es, ok := ev.(string); ok && es == s {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("parameter %q value %q not in enum %v", k, s, enumRaw)
			}
		}
		if num, isNum := v.(float64); isNum {
			if math.IsNaN(num) || math.IsInf(num, 0) {
				return fmt.Errorf("parameter %q must be finite", k)
			}
			if minVal, ok := prop["minimum"].(float64); ok && num < minVal {
				return fmt.Errorf("parameter %q value %g below minimum %g", k, num, minVal)
			}
			if maxVal, ok := prop["maximum"].(float64); ok && num > maxVal {
				return fmt.Errorf("parameter %q value %g above maximum %g", k, num, maxVal)
			}
		}
	}
	return nil
}
