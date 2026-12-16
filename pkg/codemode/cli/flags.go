package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
)

type flagSpec struct {
	PropName    string
	FlagName    string
	Type        string
	Description string
	Required    bool
	Enum        []string
	Default     any
}

type parsedFlags struct {
	RawJSON     json.RawMessage
	CompactJSON bool
	Help        bool
}

func extractFlagSpecs(schema map[string]any) []flagSpec {
	if schema == nil {
		return nil
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok || len(props) == 0 {
		return nil
	}
	reqSet := make(map[string]bool)
	switch req := schema["required"].(type) {
	case []string:
		for _, r := range req {
			reqSet[r] = true
		}
	case []any:
		for _, item := range req {
			if s, ok := item.(string); ok {
				reqSet[s] = true
			}
		}
	}

	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]flagSpec, 0, len(keys))
	for _, k := range keys {
		spec := flagSpec{
			PropName: k,
			FlagName: toKebabCase(k),
			Type:     "string",
			Required: reqSet[k],
		}
		if m, ok := props[k].(map[string]any); ok {
			if t, ok := m["type"].(string); ok && t != "" {
				spec.Type = t
			}
			if d, ok := m["description"].(string); ok {
				spec.Description = d
			}
			if def, ok := m["default"]; ok {
				spec.Default = def
			}
			if rawEnum, ok := m["enum"]; ok {
				spec.Enum = stringifyEnum(rawEnum)
			}
		}
		out = append(out, spec)
	}
	return out
}

func stringifyEnum(v any) []string {
	switch e := v.(type) {
	case []string:
		return e
	case []any:
		out := make([]string, 0, len(e))
		for _, item := range e {
			out = append(out, fmt.Sprint(item))
		}
		return out
	default:
		return nil
	}
}

func parseToolFlags(def codemode.ToolDef, args []string, stdin io.Reader) (*parsedFlags, error) {
	specs := extractFlagSpecs(def.InputSchema)
	byFlag := make(map[string]flagSpec, len(specs)*2)
	for _, s := range specs {
		byFlag[s.FlagName] = s
		if s.PropName != s.FlagName {
			byFlag[s.PropName] = s
		}
	}

	res := &parsedFlags{}
	var inputJSONPath string
	overrides := make(map[string]any)

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			res.Help = true
			return res, nil
		}
		if arg == "--json" {
			res.CompactJSON = true
			continue
		}
		if arg == "--input-json" {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("flag --input-json requires a file path or '-'")
			}
			i++
			inputJSONPath = args[i]
			continue
		}
		if strings.HasPrefix(arg, "--input-json=") {
			inputJSONPath = strings.TrimPrefix(arg, "--input-json=")
			continue
		}
		if !strings.HasPrefix(arg, "--") {
			return nil, fmt.Errorf("unexpected positional argument %q", arg)
		}

		body := strings.TrimPrefix(arg, "--")
		name := body
		hasEq := false
		eqVal := ""
		if idx := strings.IndexByte(body, '='); idx >= 0 {
			name = body[:idx]
			eqVal = body[idx+1:]
			hasEq = true
		}

		// Support --no-<bool-flag> for boolean properties.
		if !hasEq && strings.HasPrefix(name, "no-") {
			base := strings.TrimPrefix(name, "no-")
			if spec, ok := byFlag[base]; ok && spec.Type == "boolean" {
				overrides[spec.PropName] = false
				continue
			}
		}

		spec, ok := byFlag[name]
		if !ok {
			return nil, fmt.Errorf("unknown flag --%s", name)
		}

		if spec.Type == "boolean" {
			if hasEq {
				b, err := strconv.ParseBool(eqVal)
				if err != nil {
					return nil, fmt.Errorf("invalid boolean value %q for --%s", eqVal, spec.FlagName)
				}
				overrides[spec.PropName] = b
			} else {
				overrides[spec.PropName] = true
			}
			continue
		}

		var rawVal string
		if hasEq {
			rawVal = eqVal
		} else {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("flag --%s requires a value", spec.FlagName)
			}
			i++
			rawVal = args[i]
		}

		parsedVal, err := parseFlagValue(spec, rawVal)
		if err != nil {
			return nil, err
		}
		overrides[spec.PropName] = parsedVal
	}

	payload := make(map[string]any)
	if inputJSONPath != "" {
		loaded, err := readInputJSON(inputJSONPath, stdin)
		if err != nil {
			return nil, err
		}
		for k, v := range loaded {
			payload[k] = v
		}
	}
	for k, v := range overrides {
		payload[k] = v
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode tool input: %w", err)
	}
	res.RawJSON = raw
	return res, nil
}

func parseFlagValue(spec flagSpec, raw string) (any, error) {
	switch spec.Type {
	case "string":
		return raw, nil
	case "integer":
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid integer %q for --%s", raw, spec.FlagName)
		}
		return v, nil
	case "number":
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("invalid number %q for --%s", raw, spec.FlagName)
		}
		return v, nil
	case "boolean":
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid boolean %q for --%s", raw, spec.FlagName)
		}
		return b, nil
	case "array":
		var arr []any
		if err := json.Unmarshal([]byte(raw), &arr); err != nil {
			return nil, fmt.Errorf("invalid JSON array for --%s: %v", spec.FlagName, err)
		}
		return arr, nil
	case "object":
		var obj map[string]any
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			return nil, fmt.Errorf("invalid JSON object for --%s: %v", spec.FlagName, err)
		}
		return obj, nil
	default:
		// Accept arbitrary JSON or fallback to raw string.
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err == nil {
			return v, nil
		}
		return raw, nil
	}
}

func readInputJSON(source string, stdin io.Reader) (map[string]any, error) {
	var data []byte
	var err error
	if source == "-" {
		data, err = io.ReadAll(io.LimitReader(stdin, 8*1024*1024))
		if err != nil {
			return nil, fmt.Errorf("read --input-json from stdin: %w", err)
		}
	} else {
		data, err = os.ReadFile(source)
		if err != nil {
			return nil, fmt.Errorf("read --input-json file %q: %w", source, err)
		}
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("invalid JSON object in --input-json: %v", err)
	}
	return obj, nil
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
