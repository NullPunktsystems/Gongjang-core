package codemode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
)

var (
	ErrNotFound   = errors.New("codemode: tool not found")
	ErrValidation = errors.New("codemode: invalid input")
	ErrReadOnly   = errors.New("codemode: tool blocked in read-only mode")
	ErrGateDenied = errors.New("codemode: feature gate denied")
)

var toolNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`)

// GateChecker evaluates whether a tool feature gate is permitted for the call.
type GateChecker func(ctx context.Context, feature string) error

// CallOptions configures policy checks applied before invoking a tool handler.
type CallOptions struct {
	ReadOnly    bool
	GateChecker GateChecker
}

// ToolMeta holds metadata used when registering a typed tool handler.
type ToolMeta struct {
	Name        string
	Aliases     []string
	Category    string
	Summary     string
	Description string
	Examples    []string
	ReadOnly    bool
	GateFeature string
}

// ToolDef defines a registered tool, its schemas, policy flags, and handler.
type ToolDef struct {
	Name         string
	Aliases      []string
	Category     string
	Summary      string
	Description  string
	InputSchema  map[string]any
	OutputSchema map[string]any
	Examples     []string
	ReadOnly     bool
	GateFeature  string
	Handler      func(ctx context.Context, input json.RawMessage) (any, error)
}

// Registry stores tool definitions and dispatches validated, policy-checked calls.
type Registry struct {
	mu      sync.RWMutex
	tools   map[string]ToolDef
	aliases map[string]string
	version uint64
}

// Version returns a monotonically increasing revision counter bumped whenever
// tools are registered, enabling callers to cache compiled search specs safely.
func (r *Registry) Version() uint64 {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	v := r.version
	r.mu.RUnlock()
	return v
}

// NewRegistry creates an empty tool registry.
func NewRegistry() *Registry {
	return &Registry{
		tools:   make(map[string]ToolDef),
		aliases: make(map[string]string),
	}
}

// Register adds a ToolDef after validating its name, aliases, handler, and schemas.
func (r *Registry) Register(def ToolDef) error {
	if r == nil {
		return errors.New("codemode: nil registry")
	}
	if !toolNameRe.MatchString(def.Name) {
		return fmt.Errorf("codemode: invalid tool name %q", def.Name)
	}
	if def.Handler == nil {
		return fmt.Errorf("codemode: tool %q has nil handler", def.Name)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.tools[def.Name]; exists {
		return fmt.Errorf("codemode: duplicate tool name %q", def.Name)
	}
	if owner, exists := r.aliases[def.Name]; exists {
		return fmt.Errorf("codemode: tool name %q collides with alias of %q", def.Name, owner)
	}

	seenAliases := make(map[string]struct{}, len(def.Aliases))
	aliases := make([]string, 0, len(def.Aliases))
	for _, a := range def.Aliases {
		a = strings.TrimSpace(a)
		if a == "" {
			return fmt.Errorf("codemode: tool %q has empty alias", def.Name)
		}
		if a == def.Name {
			return fmt.Errorf("codemode: tool %q alias collides with its own name", def.Name)
		}
		if _, dup := seenAliases[a]; dup {
			return fmt.Errorf("codemode: tool %q has duplicate alias %q", def.Name, a)
		}
		if _, exists := r.tools[a]; exists {
			return fmt.Errorf("codemode: alias %q collides with tool %q", a, a)
		}
		if owner, exists := r.aliases[a]; exists {
			return fmt.Errorf("codemode: alias %q collides with alias of %q", a, owner)
		}
		seenAliases[a] = struct{}{}
		aliases = append(aliases, a)
	}

	stored := cloneToolDef(def)
	stored.Aliases = aliases
	if strings.TrimSpace(stored.Category) == "" {
		stored.Category = strings.SplitN(stored.Name, ".", 2)[0]
	}
	if stored.InputSchema == nil {
		stored.InputSchema = defaultObjectSchema()
	} else {
		stored.InputSchema = ResolveRefs(stored.InputSchema)
	}
	if stored.OutputSchema != nil {
		stored.OutputSchema = ResolveRefs(stored.OutputSchema)
	}

	r.tools[stored.Name] = stored
	for _, a := range aliases {
		r.aliases[a] = stored.Name
	}
	r.version++
	return nil
}

// RegisterTyped registers a strongly-typed tool handler, deriving input and output
// schemas from In and Out and validating incoming JSON before invoking fn.
func RegisterTyped[In, Out any](r *Registry, meta ToolMeta, fn func(context.Context, In) (Out, error)) error {
	if fn == nil {
		return fmt.Errorf("codemode: tool %q has nil handler", meta.Name)
	}
	inSchema := ResolveRefs(SchemaFor[In]())
	outSchema := ResolveRefs(SchemaFor[Out]())
	inType := reflect.TypeFor[In]()
	disallowUnknown := shouldDisallowUnknown(inType, inSchema)

	handler := func(ctx context.Context, raw json.RawMessage) (any, error) {
		norm := normalizeRawArgs(raw)
		if err := ValidateAgainstSchema(inSchema, norm); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrValidation, err)
		}
		var in In
		dec := json.NewDecoder(bytes.NewReader(norm))
		if disallowUnknown {
			dec.DisallowUnknownFields()
		}
		if err := dec.Decode(&in); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrValidation, err)
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			return nil, fmt.Errorf("%w: unexpected trailing JSON content", ErrValidation)
		}
		return fn(ctx, in)
	}

	return r.Register(ToolDef{
		Name:         meta.Name,
		Aliases:      meta.Aliases,
		Category:     meta.Category,
		Summary:      meta.Summary,
		Description:  meta.Description,
		InputSchema:  inSchema,
		OutputSchema: outSchema,
		Examples:     meta.Examples,
		ReadOnly:     meta.ReadOnly,
		GateFeature:  meta.GateFeature,
		Handler:      handler,
	})
}

func shouldDisallowUnknown(t reflect.Type, schema map[string]any) bool {
	if ap, ok := schema["additionalProperties"].(bool); ok && !ap {
		return true
	}
	if t == nil {
		return false
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct
}

// Get looks up a tool by canonical name or alias.
func (r *Registry) Get(name string) (ToolDef, bool) {
	if r == nil {
		return ToolDef{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	if def, ok := r.tools[name]; ok {
		return cloneToolDef(def), true
	}
	if canonical, ok := r.aliases[name]; ok {
		if def, ok := r.tools[canonical]; ok {
			return cloneToolDef(def), true
		}
	}
	return ToolDef{}, false
}

// List returns all registered tools sorted deterministically by canonical Name.
func (r *Registry) List() []ToolDef {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]ToolDef, 0, len(names))
	for _, name := range names {
		out = append(out, cloneToolDef(r.tools[name]))
	}
	return out
}

// Categories returns the sorted unique categories of registered tools.
func (r *Registry) Categories() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	set := make(map[string]struct{}, len(r.tools))
	for _, def := range r.tools {
		set[def.Category] = struct{}{}
	}
	out := make([]string, 0, len(set))
	for cat := range set {
		out = append(out, cat)
	}
	sort.Strings(out)
	return out
}

// Len returns the number of registered tools.
func (r *Registry) Len() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.tools)
}

// Call looks up a tool, enforces read-only and gate checks, validates input
// against the tool's schema, and invokes its handler.
func (r *Registry) Call(ctx context.Context, opts CallOptions, name string, rawArgs json.RawMessage) (any, error) {
	def, ok := r.Get(name)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	if opts.ReadOnly && !def.ReadOnly {
		return nil, fmt.Errorf("%w: %s", ErrReadOnly, def.Name)
	}
	if opts.GateChecker != nil {
		if err := opts.GateChecker(ctx, def.GateFeature); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrGateDenied, err)
		}
	}
	norm := normalizeRawArgs(rawArgs)
	if err := ValidateAgainstSchema(def.InputSchema, norm); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	return def.Handler(ctx, norm)
}

func normalizeRawArgs(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage(`{}`)
	}
	return trimmed
}

func cloneToolDef(def ToolDef) ToolDef {
	out := def
	if def.Aliases != nil {
		out.Aliases = make([]string, len(def.Aliases))
		copy(out.Aliases, def.Aliases)
	}
	if def.Examples != nil {
		out.Examples = make([]string, len(def.Examples))
		copy(out.Examples, def.Examples)
	}
	out.InputSchema = cloneMap(def.InputSchema)
	out.OutputSchema = cloneMap(def.OutputSchema)
	return out
}

// NormalizeLegacyName converts legacy names (such as "category_action") into
// dotted names matching ^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$.
func NormalizeLegacyName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.':
			b.WriteRune(r)
		case r == '/' || r == ':' || r == ' ':
			b.WriteByte('.')
		default:
			b.WriteByte('_')
		}
	}
	clean := b.String()
	if !strings.Contains(clean, ".") {
		if idx := strings.IndexByte(clean, '_'); idx > 0 && idx < len(clean)-1 {
			clean = clean[:idx] + "." + clean[idx+1:]
		} else if idx := strings.IndexByte(clean, '-'); idx > 0 && idx < len(clean)-1 {
			clean = clean[:idx] + "." + clean[idx+1:]
		}
	}

	rawSegs := strings.Split(clean, ".")
	segs := make([]string, 0, len(rawSegs))
	for _, seg := range rawSegs {
		seg = strings.Trim(seg, "_-")
		if seg == "" {
			continue
		}
		if seg[0] < 'a' || seg[0] > 'z' {
			seg = "t" + seg
		}
		segs = append(segs, seg)
	}
	if len(segs) == 0 {
		return ""
	}
	if len(segs) == 1 {
		return "tool." + segs[0]
	}
	return strings.Join(segs, ".")
}
