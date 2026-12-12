// Package schema provides a fluent JSON Schema builder, strict typed argument
// extractors, and structured error/result helpers for Gongjang-core MCP tools.
package schema

import (
	"encoding/json"
	"slices"
)

// PropOption customizes a single JSON Schema property definition.
type PropOption func(prop map[string]any, required *bool)

// IsRequired marks the property as required on its parent object schema.
func IsRequired() PropOption {
	return func(_ map[string]any, req *bool) {
		*req = true
	}
}

// Enum restricts the property to an explicit set of allowed JSON values.
func Enum(vals ...any) PropOption {
	return func(prop map[string]any, _ *bool) {
		if len(vals) > 0 {
			prop["enum"] = vals
		}
	}
}

// Default annotates the property with a JSON Schema default value.
func Default(val any) PropOption {
	return func(prop map[string]any, _ *bool) {
		prop["default"] = val
	}
}

// Min sets the inclusive lower bound ("minimum") on a numeric property.
func Min(v float64) PropOption {
	return func(prop map[string]any, _ *bool) {
		prop["minimum"] = v
	}
}

// Max sets the inclusive upper bound ("maximum") on a numeric property.
func Max(v float64) PropOption {
	return func(prop map[string]any, _ *bool) {
		prop["maximum"] = v
	}
}

// MinItems sets the minimum array length ("minItems").
func MinItems(n int) PropOption {
	return func(prop map[string]any, _ *bool) {
		prop["minItems"] = n
	}
}

// MaxItems sets the maximum array length ("maxItems").
func MaxItems(n int) PropOption {
	return func(prop map[string]any, _ *bool) {
		prop["maxItems"] = n
	}
}

// StringItems returns a JSON Schema item descriptor for string arrays.
func StringItems() map[string]any { return map[string]any{"type": "string"} }

// NumberItems returns a JSON Schema item descriptor for float arrays.
func NumberItems() map[string]any { return map[string]any{"type": "number"} }

// IntegerItems returns a JSON Schema item descriptor for integer arrays.
func IntegerItems() map[string]any { return map[string]any{"type": "integer"} }

// ObjectItems returns a JSON Schema item descriptor for arrays of objects.
func ObjectItems(b *ObjectBuilder) map[string]any {
	if b == nil {
		return map[string]any{"type": "object"}
	}
	return b.Map()
}

// ObjectBuilder constructs a JSON Schema object definition fluently.
type ObjectBuilder struct {
	props           map[string]map[string]any
	required        []string
	additionalProps *bool
}

// Object starts a new JSON Schema object builder.
func Object() *ObjectBuilder {
	return &ObjectBuilder{
		props: make(map[string]map[string]any),
	}
}

func (b *ObjectBuilder) addProp(name, typ, desc string, extra map[string]any, opts ...PropOption) *ObjectBuilder {
	p := make(map[string]any, 2+len(extra))
	if typ != "" {
		p["type"] = typ
	}
	if desc != "" {
		p["description"] = desc
	}
	for k, v := range extra {
		p[k] = v
	}
	req := false
	for _, opt := range opts {
		if opt != nil {
			opt(p, &req)
		}
	}
	b.props[name] = p
	if req {
		b.Required(name)
	}
	return b
}

// String adds a string property.
func (b *ObjectBuilder) String(name, desc string, opts ...PropOption) *ObjectBuilder {
	return b.addProp(name, "string", desc, nil, opts...)
}

// Number adds a floating-point number property.
func (b *ObjectBuilder) Number(name, desc string, opts ...PropOption) *ObjectBuilder {
	return b.addProp(name, "number", desc, nil, opts...)
}

// Integer adds an integer property.
func (b *ObjectBuilder) Integer(name, desc string, opts ...PropOption) *ObjectBuilder {
	return b.addProp(name, "integer", desc, nil, opts...)
}

// Boolean adds a boolean property.
func (b *ObjectBuilder) Boolean(name, desc string, opts ...PropOption) *ObjectBuilder {
	return b.addProp(name, "boolean", desc, nil, opts...)
}

// Array adds an array property with itemSchema (e.g. StringItems(), NumberItems()).
func (b *ObjectBuilder) Array(name, desc string, itemSchema map[string]any, opts ...PropOption) *ObjectBuilder {
	var extra map[string]any
	if itemSchema != nil {
		extra = map[string]any{"items": itemSchema}
	}
	return b.addProp(name, "array", desc, extra, opts...)
}

// NestedObject adds a nested object property built by nested.
func (b *ObjectBuilder) NestedObject(name, desc string, nested *ObjectBuilder, opts ...PropOption) *ObjectBuilder {
	if nested == nil {
		return b.addProp(name, "object", desc, nil, opts...)
	}
	m := nested.Map()
	if desc != "" {
		m["description"] = desc
	}
	req := false
	for _, opt := range opts {
		if opt != nil {
			opt(m, &req)
		}
	}
	b.props[name] = m
	if req {
		b.Required(name)
	}
	return b
}

// Any adds a schema-free property (accepts any JSON value).
func (b *ObjectBuilder) Any(name, desc string, opts ...PropOption) *ObjectBuilder {
	return b.addProp(name, "", desc, nil, opts...)
}

// Required marks one or more property names as required without duplicates.
func (b *ObjectBuilder) Required(names ...string) *ObjectBuilder {
	for _, n := range names {
		if n != "" && !slices.Contains(b.required, n) {
			b.required = append(b.required, n)
		}
	}
	return b
}

// AdditionalProperties controls whether undeclared properties are allowed.
func (b *ObjectBuilder) AdditionalProperties(allowed bool) *ObjectBuilder {
	b.additionalProps = &allowed
	return b
}

// Map returns the JSON Schema as a plain Go map suitable for nesting or encoding.
func (b *ObjectBuilder) Map() map[string]any {
	props := make(map[string]any, len(b.props))
	for k, v := range b.props {
		props[k] = v
	}
	out := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(b.required) > 0 {
		out["required"] = append([]string(nil), b.required...)
	}
	if b.additionalProps != nil {
		out["additionalProperties"] = *b.additionalProps
	}
	return out
}

// Build marshals the object schema into a canonical json.RawMessage.
func (b *ObjectBuilder) Build() json.RawMessage {
	raw, err := json.Marshal(b.Map())
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return json.RawMessage(raw)
}
