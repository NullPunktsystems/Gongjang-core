package codemode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	rawMessageType = reflect.TypeFor[json.RawMessage]()
	timeType       = reflect.TypeFor[time.Time]()
	durationType   = reflect.TypeFor[time.Duration]()
)

// SchemaFor derives a $ref-free JSON Schema map for Go type T.
func SchemaFor[T any]() map[string]any {
	return SchemaFromType(reflect.TypeFor[T]())
}

// SchemaFromType derives a $ref-free JSON Schema map from a reflect.Type.
func SchemaFromType(t reflect.Type) map[string]any {
	if t == nil {
		return defaultObjectSchema()
	}
	return schemaFromType(t, map[reflect.Type]bool{})
}

func defaultObjectSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

func schemaFromType(t reflect.Type, visiting map[reflect.Type]bool) map[string]any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t == rawMessageType:
		return map[string]any{}
	case t == timeType:
		return map[string]any{"type": "string", "format": "date-time"}
	case t == durationType:
		return map[string]any{"type": "integer"}
	}

	switch t.Kind() {
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string", "contentEncoding": "base64"}
		}
		return map[string]any{"type": "array", "items": schemaFromType(t.Elem(), visiting)}
	case reflect.Array:
		return map[string]any{"type": "array", "items": schemaFromType(t.Elem(), visiting), "minItems": t.Len(), "maxItems": t.Len()}
	case reflect.Map:
		if t.Key().Kind() != reflect.String || t.Elem().Kind() == reflect.Interface {
			return map[string]any{"type": "object"}
		}
		return map[string]any{"type": "object", "additionalProperties": schemaFromType(t.Elem(), visiting)}
	case reflect.Struct:
		return structSchema(t, visiting)
	default:
		return map[string]any{}
	}
}

func structSchema(t reflect.Type, visiting map[reflect.Type]bool) map[string]any {
	if visiting[t] {
		return map[string]any{"type": "object"}
	}
	visiting[t] = true
	defer delete(visiting, t)

	props := map[string]any{}
	var required []string
	collectStructFields(t, visiting, props, &required)

	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		sort.Strings(required)
		out["required"] = uniqueStrings(required)
	}
	return out
}

func collectStructFields(t reflect.Type, visiting map[reflect.Type]bool, props map[string]any, required *[]string) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous && f.Tag.Get("json") == "" {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && ft != timeType {
				collectStructFields(ft, visiting, props, required)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		jsonName, omit, skip := parseJSONTag(f)
		if skip {
			continue
		}

		prop := schemaFromType(f.Type, visiting)
		if desc := strings.TrimSpace(f.Tag.Get("desc")); desc != "" {
			prop["description"] = desc
		}
		if enumTag := f.Tag.Get("enum"); enumTag != "" {
			prop["enum"] = parseEnumTag(enumTag, f.Type)
		}
		if defTag, ok := f.Tag.Lookup("default"); ok {
			prop["default"] = coerceTagValue(defTag, f.Type)
		}
		props[jsonName] = prop

		switch strings.ToLower(strings.TrimSpace(f.Tag.Get("required"))) {
		case "true":
			*required = append(*required, jsonName)
		case "false":
		default:
			if !omit && f.Type.Kind() != reflect.Pointer {
				*required = append(*required, jsonName)
			}
		}
	}
}

func parseJSONTag(f reflect.StructField) (name string, omit, skip bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", false, true
	}
	parts := strings.Split(tag, ",")
	if name = parts[0]; name == "" {
		name = f.Name
	}
	for _, opt := range parts[1:] {
		if opt == "omitempty" || opt == "omitzero" {
			omit = true
		}
	}
	return name, omit, false
}

func parseEnumTag(raw string, t reflect.Type) []any {
	parts := strings.Split(raw, ",")
	vals := make([]any, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			vals = append(vals, coerceTagValue(p, t))
		}
	}
	return vals
}

func coerceTagValue(raw string, t reflect.Type) any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Bool:
		if b, err := strconv.ParseBool(raw); err == nil {
			return b
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return n
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if n, err := strconv.ParseUint(raw, 10, 64); err == nil {
			return n
		}
	case reflect.Float32, reflect.Float64:
		if f, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	}
	return raw
}

// ResolveRefs deep-clones schema, inlines local JSON Pointer $ref targets,
// and strips $defs and definitions so the result is $ref-free.
func ResolveRefs(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	resolved, ok := resolveValue(schema, schema, map[string]bool{}).(map[string]any)
	if !ok {
		return defaultObjectSchema()
	}
	delete(resolved, "$defs")
	delete(resolved, "definitions")
	return resolved
}

func resolveValue(val any, root map[string]any, resolving map[string]bool) any {
	switch v := val.(type) {
	case map[string]any:
		if refStr, ok := v["$ref"].(string); ok && strings.HasPrefix(refStr, "#/") {
			if resolving[refStr] {
				return map[string]any{"type": "object"}
			}
			if target, found := lookupPointer(root, refStr); found {
				resolving[refStr] = true
				inlined := resolveValue(target, root, resolving)
				delete(resolving, refStr)
				if m, ok := inlined.(map[string]any); ok {
					merged := cloneMap(m)
					for k, sv := range v {
						if k != "$ref" {
							merged[k] = resolveValue(sv, root, resolving)
						}
					}
					return merged
				}
				return inlined
			}
		}
		out := make(map[string]any, len(v))
		for k, sv := range v {
			if k != "$defs" && k != "definitions" {
				out[k] = resolveValue(sv, root, resolving)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = resolveValue(item, root, resolving)
		}
		return out
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out
	default:
		return val
	}
}

func lookupPointer(root map[string]any, ref string) (any, bool) {
	path := strings.TrimPrefix(ref, "#/")
	if path == "" {
		return root, true
	}
	var cur any = root
	for _, seg := range strings.Split(path, "/") {
		seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		next, exists := m[seg]
		if !exists {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

// ValidateAgainstSchema validates raw JSON against a resolved JSON Schema map.
func ValidateAgainstSchema(schema map[string]any, raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON content")
	}
	if len(schema) == 0 {
		return nil
	}
	return validateValue("$", schema, val)
}

func validateValue(path string, schema map[string]any, val any) error {
	if schema == nil {
		return nil
	}
	if err := validateType(path, schema["type"], val); err != nil {
		return err
	}
	if enumRaw, ok := schema["enum"]; ok {
		if err := validateEnum(path, enumRaw, val); err != nil {
			return err
		}
	}
	if allOf, ok := toSchemaSlice(schema["allOf"]); ok {
		for _, sub := range allOf {
			if err := validateValue(path, sub, val); err != nil {
				return err
			}
		}
	}
	if anyOf, ok := toSchemaSlice(schema["anyOf"]); ok && len(anyOf) > 0 {
		matched := false
		for _, sub := range anyOf {
			if validateValue(path, sub, val) == nil {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s: value does not match any allowed schema", path)
		}
	}

	switch v := val.(type) {
	case map[string]any:
		return validateObject(path, schema, v)
	case []any:
		return validateArray(path, schema, v)
	case string:
		return validateString(path, schema, v)
	case json.Number:
		return validateNumber(path, schema, v)
	}
	return nil
}

func validateType(path string, typ any, val any) error {
	var allowed []string
	switch t := typ.(type) {
	case string:
		allowed = []string{t}
	case []string:
		allowed = t
	case []any:
		allowed = toStringSlice(t)
	}
	if len(allowed) == 0 {
		return nil
	}
	for _, want := range allowed {
		if matchesType(want, val) {
			return nil
		}
	}
	return fmt.Errorf("%s: expected type %s", path, strings.Join(allowed, "|"))
}

func matchesType(want string, val any) bool {
	switch want {
	case "null":
		return val == nil
	case "boolean":
		_, ok := val.(bool)
		return ok
	case "string":
		_, ok := val.(string)
		return ok
	case "array":
		_, ok := val.([]any)
		return ok
	case "object":
		_, ok := val.(map[string]any)
		return ok
	case "number":
		f, ok := toFloat64(val)
		return ok && !math.IsNaN(f) && !math.IsInf(f, 0)
	case "integer":
		return isIntegerValue(val)
	default:
		return true
	}
}

func validateObject(path string, schema map[string]any, obj map[string]any) error {
	for _, req := range toStringSlice(schema["required"]) {
		if _, ok := obj[req]; !ok {
			return fmt.Errorf("%s.%s: required field missing", path, req)
		}
	}
	props, _ := schema["properties"].(map[string]any)
	addProps, hasAddProps := schema["additionalProperties"]
	for k, v := range obj {
		subPath := path + "." + k
		if propSchema, ok := props[k].(map[string]any); ok {
			if err := validateValue(subPath, propSchema, v); err != nil {
				return err
			}
			continue
		}
		if !hasAddProps {
			continue
		}
		switch ap := addProps.(type) {
		case bool:
			if !ap {
				return fmt.Errorf("%s: unknown property", subPath)
			}
		case map[string]any:
			if err := validateValue(subPath, ap, v); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateArray(path string, schema map[string]any, arr []any) error {
	if minItems, ok := toInt(schema["minItems"]); ok && len(arr) < minItems {
		return fmt.Errorf("%s: array length %d < minItems %d", path, len(arr), minItems)
	}
	if maxItems, ok := toInt(schema["maxItems"]); ok && len(arr) > maxItems {
		return fmt.Errorf("%s: array length %d > maxItems %d", path, len(arr), maxItems)
	}
	if itemSchema, ok := schema["items"].(map[string]any); ok {
		for i, item := range arr {
			if err := validateValue(fmt.Sprintf("%s[%d]", path, i), itemSchema, item); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateString(path string, schema map[string]any, s string) error {
	n := utf8.RuneCountInString(s)
	if minLen, ok := toInt(schema["minLength"]); ok && n < minLen {
		return fmt.Errorf("%s: string length %d < minLength %d", path, n, minLen)
	}
	if maxLen, ok := toInt(schema["maxLength"]); ok && n > maxLen {
		return fmt.Errorf("%s: string length %d > maxLength %d", path, n, maxLen)
	}
	return nil
}

func validateNumber(path string, schema map[string]any, num json.Number) error {
	f, err := num.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Errorf("%s: non-finite number", path)
	}
	if minVal, ok := toFloat64(schema["minimum"]); ok && f < minVal {
		return fmt.Errorf("%s: value %v < minimum %v", path, f, minVal)
	}
	if maxVal, ok := toFloat64(schema["maximum"]); ok && f > maxVal {
		return fmt.Errorf("%s: value %v > maximum %v", path, f, maxVal)
	}
	if exMin, ok := toFloat64(schema["exclusiveMinimum"]); ok && f <= exMin {
		return fmt.Errorf("%s: value %v <= exclusiveMinimum %v", path, f, exMin)
	}
	if exMax, ok := toFloat64(schema["exclusiveMaximum"]); ok && f >= exMax {
		return fmt.Errorf("%s: value %v >= exclusiveMaximum %v", path, f, exMax)
	}
	return nil
}

func validateEnum(path string, enumRaw any, val any) error {
	var items []any
	switch e := enumRaw.(type) {
	case []any:
		items = e
	case []string:
		for _, s := range e {
			items = append(items, s)
		}
	default:
		return nil
	}
	for _, candidate := range items {
		fa, aNum := toFloat64(candidate)
		fb, bNum := toFloat64(val)
		if (aNum && bNum && fa == fb) || (!aNum && !bNum && reflect.DeepEqual(candidate, val)) {
			return nil
		}
	}
	return fmt.Errorf("%s: value %v not in enum %v", path, val, items)
}
