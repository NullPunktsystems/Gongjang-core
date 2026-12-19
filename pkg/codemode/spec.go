package codemode

import (
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"math"
	"sort"
	"strings"
	"unicode"
)

// ToolSpec is the JSON-serializable, $ref-free specification of a registered tool.
type ToolSpec struct {
	Name         string         `json:"name"`
	Aliases      []string       `json:"aliases,omitempty"`
	Category     string         `json:"category"`
	Summary      string         `json:"summary,omitempty"`
	Description  string         `json:"description,omitempty"`
	ReadOnly     bool           `json:"read_only"`
	GateFeature  string         `json:"gate_feature,omitempty"`
	InputSchema  map[string]any `json:"input_schema"`
	OutputSchema map[string]any `json:"output_schema,omitempty"`
	Examples     []string       `json:"examples,omitempty"`
	CLI          string         `json:"cli"`
}

// Spec is the deterministic, JSON-serializable catalog of all registered tools.
type Spec struct {
	Binary     string     `json:"binary,omitempty"`
	ToolCount  int        `json:"tool_count"`
	Categories []string   `json:"categories"`
	Tools      []ToolSpec `json:"tools"`
}

// Spec builds a deterministic, sorted, $ref-free Spec for the registry.
func (r *Registry) Spec(binaryName ...string) Spec {
	bin := ""
	for _, b := range binaryName {
		if trimmed := strings.TrimSpace(b); trimmed != "" {
			bin = trimmed
			break
		}
	}

	defs := r.List()
	cats := r.Categories()
	if cats == nil {
		cats = []string{}
	}
	tools := make([]ToolSpec, 0, len(defs))
	for _, def := range defs {
		inSchema := ResolveRefs(def.InputSchema)
		if inSchema == nil {
			inSchema = defaultObjectSchema()
		}
		var outSchema map[string]any
		if def.OutputSchema != nil {
			outSchema = ResolveRefs(def.OutputSchema)
		}
		tools = append(tools, ToolSpec{
			Name:         def.Name,
			Aliases:      def.Aliases,
			Category:     def.Category,
			Summary:      def.Summary,
			Description:  def.Description,
			ReadOnly:     def.ReadOnly,
			GateFeature:  def.GateFeature,
			InputSchema:  inSchema,
			OutputSchema: outSchema,
			Examples:     def.Examples,
			CLI:          buildCLIUsage(bin, def.Name, inSchema),
		})
	}

	return Spec{
		Binary:     bin,
		ToolCount:  len(tools),
		Categories: cats,
		Tools:      tools,
	}
}

// ToMap converts Spec into a JSON-safe map suitable for sandbox injection.
func (s Spec) ToMap() map[string]any {
	raw, err := fastjson.Marshal(s)
	if err != nil {
		return map[string]any{
			"tool_count": 0,
			"categories": []any{},
			"tools":      []any{},
		}
	}
	var out map[string]any
	if err := fastjson.Unmarshal(raw, &out); err != nil {
		return map[string]any{
			"tool_count": 0,
			"categories": []any{},
			"tools":      []any{},
		}
	}
	return out
}

func buildCLIUsage(binary, toolName string, inputSchema map[string]any) string {
	var parts []string
	if binary != "" {
		parts = append(parts, binary)
	}
	parts = append(parts, strings.Split(toolName, ".")...)

	props, _ := inputSchema["properties"].(map[string]any)
	if len(props) == 0 {
		return strings.Join(parts, " ")
	}

	reqSet := make(map[string]bool)
	for _, name := range toStringSlice(inputSchema["required"]) {
		reqSet[name] = true
	}

	var reqKeys, optKeys []string
	for k := range props {
		if reqSet[k] {
			reqKeys = append(reqKeys, k)
		} else {
			optKeys = append(optKeys, k)
		}
	}
	sort.Strings(reqKeys)
	sort.Strings(optKeys)

	for _, k := range reqKeys {
		parts = append(parts, formatCLIFlag(k, props[k], true))
	}
	for _, k := range optKeys {
		parts = append(parts, formatCLIFlag(k, props[k], false))
	}
	return strings.Join(parts, " ")
}

func formatCLIFlag(name string, prop any, required bool) string {
	flagName := "--" + toKebabCase(name)
	typ := "value"
	if m, ok := prop.(map[string]any); ok {
		if t, ok := m["type"].(string); ok && t != "" {
			typ = t
		}
	}
	var token string
	if typ == "boolean" {
		token = flagName
	} else {
		token = flagName + " <" + typ + ">"
	}
	if !required {
		return "[" + token + "]"
	}
	return token
}

func toKebabCase(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 4)
	runes := []rune(s)
	for i, r := range runes {
		switch {
		case r == '_' || r == ' ' || r == '.':
			if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
				b.WriteByte('-')
			}
		case unicode.IsUpper(r):
			if i > 0 {
				prev := runes[i-1]
				nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
				if (unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower)) &&
					b.Len() > 0 && b.String()[b.Len()-1] != '-' {
					b.WriteByte('-')
				}
			}
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(r)
		}
	}
	return strings.Trim(b.String(), "-")
}

func toStringSlice(v any) []string {
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok {
				out = append(out, str)
			}
		}
		return out
	default:
		return nil
	}
}

func toSchemaSlice(v any) ([]map[string]any, bool) {
	raw, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, true
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = cloneValue(item)
		}
		return out
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out
	default:
		return v
	}
}

func uniqueStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for i, s := range in {
		if i > 0 && in[i-1] == s {
			continue
		}
		out = append(out, s)
	}
	return out
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint64:
		return float64(n), true
	default:
		return 0, false
	}
}

func toInt(v any) (int, bool) {
	f, ok := toFloat64(v)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
		return 0, false
	}
	return int(f), true
}

func isIntegerValue(v any) bool {
	if num, ok := v.(json.Number); ok {
		if _, err := num.Int64(); err == nil {
			return true
		}
	}
	f, ok := toFloat64(v)
	return ok && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
}
