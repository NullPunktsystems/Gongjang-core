package codemode_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
)

func noopHandler(_ context.Context, _ json.RawMessage) (any, error) {
	return map[string]any{"ok": true}, nil
}

func TestRegisterValidationAndCollisions(t *testing.T) {
	reg := codemode.NewRegistry()

	invalidNames := []string{
		"",
		"single",
		"Upper.case",
		"1num.tool",
		"cat.1tool",
		"cat.",
		".tool",
		"cat..tool",
		"cat.tool name",
		"cat/tool",
	}
	for _, name := range invalidNames {
		if err := reg.Register(codemode.ToolDef{Name: name, Handler: noopHandler}); err == nil {
			t.Errorf("expected invalid name %q to fail", name)
		}
	}

	if err := reg.Register(codemode.ToolDef{Name: "project.inspect", Handler: nil}); err == nil {
		t.Fatal("expected nil handler to fail")
	}

	var nilReg *codemode.Registry
	if err := nilReg.Register(codemode.ToolDef{Name: "project.inspect", Handler: noopHandler}); err == nil {
		t.Fatal("expected nil registry to fail")
	}

	if err := reg.Register(codemode.ToolDef{
		Name:    "project.inspect",
		Aliases: []string{"project_inspect", "inspect_proj"},
		Handler: noopHandler,
	}); err != nil {
		t.Fatalf("unexpected register error: %v", err)
	}

	// Duplicate canonical name.
	if err := reg.Register(codemode.ToolDef{Name: "project.inspect", Handler: noopHandler}); err == nil {
		t.Fatal("expected duplicate canonical name to fail")
	}
	// Canonical name colliding with existing alias.
	if err := reg.Register(codemode.ToolDef{Name: "project_inspect.extra", Aliases: []string{"project_inspect"}, Handler: noopHandler}); err == nil {
		t.Fatal("expected colliding alias to fail")
	}
	// Alias colliding with existing canonical name.
	if err := reg.Register(codemode.ToolDef{Name: "project.open", Aliases: []string{"project.inspect"}, Handler: noopHandler}); err == nil {
		t.Fatal("expected alias colliding with canonical name to fail")
	}
	// Alias colliding with own canonical name.
	if err := reg.Register(codemode.ToolDef{Name: "project.close", Aliases: []string{"project.close"}, Handler: noopHandler}); err == nil {
		t.Fatal("expected alias colliding with own name to fail")
	}
	// Duplicate alias within same definition.
	if err := reg.Register(codemode.ToolDef{Name: "project.save", Aliases: []string{"save_proj", "save_proj"}, Handler: noopHandler}); err == nil {
		t.Fatal("expected duplicate alias in def to fail")
	}
	// Empty alias.
	if err := reg.Register(codemode.ToolDef{Name: "project.new", Aliases: []string{"  "}, Handler: noopHandler}); err == nil {
		t.Fatal("expected empty alias to fail")
	}

	// Defaults: Category = first dot segment, nil InputSchema = empty object schema.
	got, ok := reg.Get("project_inspect")
	if !ok {
		t.Fatal("expected Get by alias to succeed")
	}
	if got.Name != "project.inspect" {
		t.Errorf("got Name=%q, want project.inspect", got.Name)
	}
	if got.Category != "project" {
		t.Errorf("got Category=%q, want project", got.Category)
	}
	if got.InputSchema["type"] != "object" {
		t.Errorf("expected default object input schema, got %#v", got.InputSchema)
	}

	// Mutating returned ToolDef must not corrupt registry state.
	got.InputSchema["type"] = "corrupted"
	got.Aliases[0] = "mutated"
	fresh, _ := reg.Get("project.inspect")
	if fresh.InputSchema["type"] != "object" || fresh.Aliases[0] != "project_inspect" {
		t.Fatalf("registry state was mutated externally: %#v", fresh)
	}
}

type embeddedBase struct {
	WorkspaceID string `json:"workspace_id,omitempty" desc:"Optional workspace identifier"`
}

type inspectInput struct {
	embeddedBase
	Path       string   `json:"path" desc:"Input file path"`
	Mode       string   `json:"mode,omitempty" enum:"fast,full" default:"fast" desc:"Inspection mode"`
	Depth      *int     `json:"depth,omitempty" desc:"Optional recursion depth"`
	Strict     bool     `json:"strict,omitempty" required:"true" default:"true"`
	Ignored    string   `json:"-"`
	unexported string
	Tags       []string `json:"tags,omitempty"`
}

type inspectOutput struct {
	OK        bool      `json:"ok"`
	Timestamp time.Time `json:"timestamp"`
}

func TestRegisterTypedAndValidation(t *testing.T) {
	reg := codemode.NewRegistry()

	err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "workspace.inspect",
		Aliases:     []string{"workspace_inspect"},
		Summary:     "Inspect workspace",
		Description: "Inspects a workspace path.",
		ReadOnly:    true,
	}, func(_ context.Context, in inspectInput) (inspectOutput, error) {
		return inspectOutput{OK: in.Path != "" && in.Strict, Timestamp: time.Unix(0, 0).UTC()}, nil
	})
	if err != nil {
		t.Fatalf("RegisterTyped failed: %v", err)
	}

	def, ok := reg.Get("workspace.inspect")
	if !ok {
		t.Fatal("tool not found")
	}
	req, _ := def.InputSchema["required"].([]string)
	if !reflect.DeepEqual(req, []string{"path", "strict"}) {
		t.Fatalf("got required=%v, want [path strict]", req)
	}
	props := def.InputSchema["properties"].(map[string]any)
	if _, exists := props["Ignored"]; exists {
		t.Fatal("json:\"-\" field should be excluded")
	}
	if _, exists := props["unexported"]; exists {
		t.Fatal("unexported field should be excluded")
	}
	if _, exists := props["workspace_id"]; !exists {
		t.Fatal("embedded struct field workspace_id should be flattened")
	}
	modeProp := props["mode"].(map[string]any)
	if modeProp["default"] != "fast" {
		t.Errorf("expected default=fast, got %#v", modeProp["default"])
	}
	if modeProp["description"] != "Inspection mode" {
		t.Errorf("expected description, got %#v", modeProp["description"])
	}

	// Valid call.
	res, err := reg.Call(context.Background(), codemode.CallOptions{ReadOnly: true}, "workspace_inspect", json.RawMessage(`{"path":"./item","strict":true,"mode":"full"}`))
	if err != nil {
		t.Fatalf("valid call failed: %v", err)
	}
	out, ok := res.(inspectOutput)
	if !ok || !out.OK {
		t.Fatalf("unexpected output: %#v", res)
	}

	// Missing required field.
	_, err = reg.Call(context.Background(), codemode.CallOptions{}, "workspace.inspect", json.RawMessage(`{"path":"./item"}`))
	if !errors.Is(err, codemode.ErrValidation) {
		t.Fatalf("expected ErrValidation for missing required field, got %v", err)
	}

	// Invalid enum value.
	_, err = reg.Call(context.Background(), codemode.CallOptions{}, "workspace.inspect", json.RawMessage(`{"path":"./item","strict":true,"mode":"invalid"}`))
	if !errors.Is(err, codemode.ErrValidation) {
		t.Fatalf("expected ErrValidation for bad enum, got %v", err)
	}

	// Unknown field rejected.
	_, err = reg.Call(context.Background(), codemode.CallOptions{}, "workspace.inspect", json.RawMessage(`{"path":"./item","strict":true,"extra":1}`))
	if !errors.Is(err, codemode.ErrValidation) {
		t.Fatalf("expected ErrValidation for unknown field, got %v", err)
	}

	// Trailing JSON rejected.
	_, err = reg.Call(context.Background(), codemode.CallOptions{}, "workspace.inspect", json.RawMessage(`{"path":"./item","strict":true}{"extra":1}`))
	if !errors.Is(err, codemode.ErrValidation) {
		t.Fatalf("expected ErrValidation for trailing JSON, got %v", err)
	}

	// Empty struct input with empty/nil rawArgs.
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{Name: "system.ping", ReadOnly: true}, func(_ context.Context, _ struct{}) (string, error) {
		return "pong", nil
	}); err != nil {
		t.Fatalf("register system.ping: %v", err)
	}
	for _, raw := range []json.RawMessage{nil, json.RawMessage(""), json.RawMessage("   "), json.RawMessage("null"), json.RawMessage("{}")} {
		got, err := reg.Call(context.Background(), codemode.CallOptions{}, "system.ping", raw)
		if err != nil || got != "pong" {
			t.Fatalf("raw=%q: got (%v, %v), want (pong, nil)", string(raw), got, err)
		}
	}
}

func TestCallPolicyOrder(t *testing.T) {
	reg := codemode.NewRegistry()
	var handlerCalls atomic.Int32
	var gateCalls atomic.Int32
	var gotFeature string

	if err := reg.Register(codemode.ToolDef{
		Name:        "model.mutate",
		ReadOnly:    false,
		GateFeature: "pro.edit",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"id"},
			"properties": map[string]any{
				"id": map[string]any{"type": "string"},
			},
		},
		Handler: func(_ context.Context, _ json.RawMessage) (any, error) {
			handlerCalls.Add(1)
			return "mutated", nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Not found.
	_, err := reg.Call(context.Background(), codemode.CallOptions{}, "missing.tool", nil)
	if !errors.Is(err, codemode.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// 2. ReadOnly blocks before GateChecker and Handler.
	_, err = reg.Call(context.Background(), codemode.CallOptions{
		ReadOnly: true,
		GateChecker: func(_ context.Context, _ string) error {
			gateCalls.Add(1)
			return nil
		},
	}, "model.mutate", json.RawMessage(`{}`))
	if !errors.Is(err, codemode.ErrReadOnly) {
		t.Fatalf("expected ErrReadOnly, got %v", err)
	}
	if gateCalls.Load() != 0 || handlerCalls.Load() != 0 {
		t.Fatalf("expected 0 gate/handler calls on ReadOnly deny, got gate=%d handler=%d", gateCalls.Load(), handlerCalls.Load())
	}

	// 3. GateChecker runs BEFORE schema validation and Handler.
	gateErr := errors.New("plan upgrade required")
	_, err = reg.Call(context.Background(), codemode.CallOptions{
		GateChecker: func(_ context.Context, feature string) error {
			gateCalls.Add(1)
			gotFeature = feature
			return gateErr
		},
	}, "model.mutate", json.RawMessage(`{}`))
	if !errors.Is(err, codemode.ErrGateDenied) || !errors.Is(err, gateErr) {
		t.Fatalf("expected wrapped ErrGateDenied, got %v", err)
	}
	if gotFeature != "pro.edit" {
		t.Errorf("gate got feature=%q, want pro.edit", gotFeature)
	}
	if handlerCalls.Load() != 0 {
		t.Fatal("handler must not run when gate fails")
	}

	// 4. Schema validation fails before Handler when gate allows.
	_, err = reg.Call(context.Background(), codemode.CallOptions{
		GateChecker: func(_ context.Context, _ string) error { return nil },
	}, "model.mutate", json.RawMessage(`{}`))
	if !errors.Is(err, codemode.ErrValidation) {
		t.Fatalf("expected ErrValidation, got %v", err)
	}
	if handlerCalls.Load() != 0 {
		t.Fatal("handler must not run when validation fails")
	}

	// 5. Valid call succeeds.
	res, err := reg.Call(context.Background(), codemode.CallOptions{
		GateChecker: func(_ context.Context, _ string) error { return nil },
	}, "model.mutate", json.RawMessage(`{"id":"n1"}`))
	if err != nil || res != "mutated" || handlerCalls.Load() != 1 {
		t.Fatalf("expected success, got res=%v err=%v calls=%d", res, err, handlerCalls.Load())
	}
}

func TestResolveRefsAndRecursiveStruct(t *testing.T) {
	raw := map[string]any{
		"$defs": map[string]any{
			"Vec/3": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x": map[string]any{"type": "number"},
				},
			},
			"Node": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pos":  map[string]any{"$ref": "#/$defs/Vec~13", "description": "Position"},
					"next": map[string]any{"$ref": "#/$defs/Node"},
				},
			},
		},
		"type": "object",
		"properties": map[string]any{
			"root": map[string]any{"$ref": "#/$defs/Node"},
		},
	}

	resolved := codemode.ResolveRefs(raw)
	encoded, err := json.Marshal(resolved)
	if err != nil {
		t.Fatalf("marshal resolved: %v", err)
	}
	text := string(encoded)
	if strings.Contains(text, "$ref") || strings.Contains(text, "$defs") {
		t.Fatalf("resolved schema still contains $ref or $defs: %s", text)
	}
	if !strings.Contains(text, `"description":"Position"`) {
		t.Fatalf("expected sibling description preserved: %s", text)
	}

	// Recursive Go struct terminates without $ref.
	type treeNode struct {
		Name  string    `json:"name"`
		Child *treeNode `json:"child,omitempty"`
	}
	treeSchema := codemode.SchemaFor[treeNode]()
	treeJSON, _ := json.Marshal(treeSchema)
	if strings.Contains(string(treeJSON), "$ref") {
		t.Fatalf("recursive struct schema must be $ref-free: %s", string(treeJSON))
	}
}

func TestSpecDeterminismAndToMap(t *testing.T) {
	reg := codemode.NewRegistry()
	mustReg := func(def codemode.ToolDef) {
		t.Helper()
		if err := reg.Register(def); err != nil {
			t.Fatal(err)
		}
	}

	mustReg(codemode.ToolDef{
		Name:     "zeta.run",
		ReadOnly: false,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"dryRun": map[string]any{"type": "boolean"},
			},
		},
		Handler: noopHandler,
	})
	mustReg(codemode.ToolDef{
		Name:     "project.inspect",
		ReadOnly: true,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"inputPath"},
			"properties": map[string]any{
				"inputPath": map[string]any{"type": "string"},
				"maxDepth":  map[string]any{"type": "integer"},
				"verbose":   map[string]any{"type": "boolean"},
			},
		},
		Handler: noopHandler,
	})

	if reg.Len() != 2 {
		t.Fatalf("got Len=%d, want 2", reg.Len())
	}
	if !reflect.DeepEqual(reg.Categories(), []string{"project", "zeta"}) {
		t.Fatalf("got Categories=%v", reg.Categories())
	}

	spec := reg.Spec("corectl")
	if spec.Binary != "corectl" || spec.ToolCount != 2 {
		t.Fatalf("unexpected spec header: %+v", spec)
	}
	if spec.Tools[0].Name != "project.inspect" || spec.Tools[1].Name != "zeta.run" {
		t.Fatalf("tools not sorted deterministically: %+v", spec.Tools)
	}
	wantCLI := "corectl project inspect --input-path <string> [--max-depth <integer>] [--verbose]"
	if spec.Tools[0].CLI != wantCLI {
		t.Fatalf("got CLI=%q, want %q", spec.Tools[0].CLI, wantCLI)
	}
	if spec.Tools[1].CLI != "corectl zeta run [--dry-run]" {
		t.Fatalf("got CLI=%q", spec.Tools[1].CLI)
	}

	// ToMap must return pure JSON-compatible types.
	m := spec.ToMap()
	if m["binary"] != "corectl" {
		t.Fatalf("ToMap binary=%v", m["binary"])
	}
	if m["tool_count"] != float64(2) {
		t.Fatalf("ToMap tool_count=%T(%v)", m["tool_count"], m["tool_count"])
	}
	toolsSlice, ok := m["tools"].([]any)
	if !ok || len(toolsSlice) != 2 {
		t.Fatalf("ToMap tools=%T(%v)", m["tools"], m["tools"])
	}
}

func TestValidateAgainstSchemaEdgeCases(t *testing.T) {
	schema := map[string]any{
		"type":                 "object",
		"required":             []string{"count", "ratio", "items"},
		"additionalProperties": false,
		"properties": map[string]any{
			"count": map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
			"ratio": map[string]any{"type": "number", "exclusiveMinimum": 0, "exclusiveMaximum": 1},
			"label": map[string]any{"type": "string", "minLength": 2, "maxLength": 5},
			"items": map[string]any{
				"type":     "array",
				"minItems": 1,
				"maxItems": 3,
				"items":    map[string]any{"type": "string", "enum": []any{"a", "b"}},
			},
		},
	}

	valid := `{"count":5,"ratio":0.5,"label":"ok","items":["a","b"]}`
	if err := codemode.ValidateAgainstSchema(schema, json.RawMessage(valid)); err != nil {
		t.Fatalf("expected valid payload to pass, got %v", err)
	}

	invalidCases := []struct {
		name string
		body string
	}{
		{"float_as_integer", `{"count":5.5,"ratio":0.5,"items":["a"]}`},
		{"below_min", `{"count":0,"ratio":0.5,"items":["a"]}`},
		{"above_max", `{"count":11,"ratio":0.5,"items":["a"]}`},
		{"exclusive_min", `{"count":1,"ratio":0,"items":["a"]}`},
		{"exclusive_max", `{"count":1,"ratio":1,"items":["a"]}`},
		{"short_string", `{"count":1,"ratio":0.5,"label":"x","items":["a"]}`},
		{"long_string", `{"count":1,"ratio":0.5,"label":"toolong","items":["a"]}`},
		{"empty_array", `{"count":1,"ratio":0.5,"items":[]}`},
		{"bad_item_enum", `{"count":1,"ratio":0.5,"items":["c"]}`},
		{"unknown_prop", `{"count":1,"ratio":0.5,"items":["a"],"extra":true}`},
		{"bad_json", `{"count":`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := codemode.ValidateAgainstSchema(schema, json.RawMessage(tc.body)); err == nil {
				t.Errorf("expected %s to fail validation", tc.name)
			}
		})
	}
}

func TestNormalizeLegacyName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"project_inspect", "project.inspect"},
		{"project_get_info", "project.get_info"},
		{"Project_Inspect", "project.inspect"},
		{"project.inspect", "project.inspect"},
		{"mesh/export", "mesh.export"},
		{"ping", "tool.ping"},
		{"3d_export", "t3d.export"},
		{"  ", ""},
	}
	reg := codemode.NewRegistry()
	for i, tc := range cases {
		got := codemode.NormalizeLegacyName(tc.in)
		if got != tc.want {
			t.Errorf("NormalizeLegacyName(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got != "" {
			unique := fmt.Sprintf("%s_%d", got, i)
			if err := reg.Register(codemode.ToolDef{Name: unique, Handler: noopHandler}); err != nil {
				t.Errorf("normalized name %q failed Register validation: %v", got, err)
			}
		}
	}
}

func TestRegistryConcurrency(t *testing.T) {
	reg := codemode.NewRegistry()
	for i := 0; i < 10; i++ {
		name := fmt.Sprintf("bench.tool_%d", i)
		if err := reg.Register(codemode.ToolDef{
			Name:     name,
			ReadOnly: true,
			Handler: func(_ context.Context, _ json.RawMessage) (any, error) {
				return name, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				_, _ = reg.Call(context.Background(), codemode.CallOptions{ReadOnly: true}, fmt.Sprintf("bench.tool_%d", (id+i)%10), nil)
				_ = reg.List()
				_ = reg.Categories()
				_ = reg.Spec("corectl")
			}
		}(g)
	}
	wg.Wait()
}
