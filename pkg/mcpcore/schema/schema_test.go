package schema

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
)

func TestObjectBuilderSchema(t *testing.T) {
	t.Parallel()

	raw := Object().
		String("id", "Identifier", IsRequired()).
		Number("temp_c", "Ambient temperature", Min(-100), Max(200), Default(25.0)).
		Integer("count", "Iteration count", Min(1), Max(1000)).
		Boolean("enabled", "Enable feature", Default(true)).
		String("mode", "Solver mode", Enum("steady", "transient")).
		Array("levels", "Isotherm levels", NumberItems(), MinItems(1)).
		NestedObject("meta", "Metadata", Object().String("author", "Author", IsRequired())).
		AdditionalProperties(false).
		Build()

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal built schema: %v", err)
	}
	if decoded["type"] != "object" {
		t.Fatalf("type = %v, want object", decoded["type"])
	}
	if decoded["additionalProperties"] != false {
		t.Fatalf("additionalProperties = %v, want false", decoded["additionalProperties"])
	}
	props, ok := decoded["properties"].(map[string]any)
	if !ok || len(props) != 7 {
		t.Fatalf("expected 7 properties, got %d", len(props))
	}
	req, ok := decoded["required"].([]any)
	if !ok || len(req) != 1 || req[0] != "id" {
		t.Fatalf("unexpected required slice: %v", decoded["required"])
	}
}

func TestArgsTypedExtractors(t *testing.T) {
	t.Parallel()

	args, err := ParseArgs(json.RawMessage(`{
		"name": "have_glass_v",
		"mode": "steady",
		"temp": 42.5,
		"steps": 16,
		"flag": true,
		"tags": ["a", "b"],
		"vals": [1.5, 2.5],
		"nested": {"k": "v"}
	}`))
	if err != nil {
		t.Fatalf("ParseArgs: %v", err)
	}

	if s, err := args.RequireString("name"); err != nil || s != "have_glass_v" {
		t.Fatalf("RequireString = %q, %v", s, err)
	}
	if s, err := args.EnumString("mode", "steady", "steady", "transient"); err != nil || s != "steady" {
		t.Fatalf("EnumString = %q, %v", s, err)
	}
	if f, err := args.FloatRange("temp", 25, -50, 100); err != nil || f != 42.5 {
		t.Fatalf("FloatRange = %.2f, %v", f, err)
	}
	if n, err := args.IntRange("steps", 1, 1, 64); err != nil || n != 16 {
		t.Fatalf("IntRange = %d, %v", n, err)
	}
	if b, err := args.Bool("flag", false); err != nil || !b {
		t.Fatalf("Bool = %v, %v", b, err)
	}
	if ss, err := args.StringSlice("tags"); err != nil || len(ss) != 2 {
		t.Fatalf("StringSlice = %v, %v", ss, err)
	}
	if fs, err := args.FloatSlice("vals"); err != nil || len(fs) != 2 {
		t.Fatalf("FloatSlice = %v, %v", fs, err)
	}
	sub, ok, err := args.SubObject("nested")
	if err != nil || !ok {
		t.Fatalf("SubObject = %v, %v", ok, err)
	}
	if v, err := sub.RequireString("k"); err != nil || v != "v" {
		t.Fatalf("sub.RequireString = %q, %v", v, err)
	}
}

func TestArgsValidationErrors(t *testing.T) {
	t.Parallel()

	// Non-object JSON must fail with INVALID_PARAMETER DomainError.
	_, err := ParseArgs(json.RawMessage(`[1, 2, 3]`))
	var de *mcpcore.DomainError
	if !errors.As(err, &de) || de.Code != mcpcore.ErrInvalidParameter {
		t.Fatalf("expected INVALID_PARAMETER DomainError, got %v", err)
	}

	args, _ := ParseArgs(json.RawMessage(`{"frac": 3.5, "bad_enum": "x", "out_of_range": 999}`))
	if _, err := args.RequireInt("frac"); !errors.As(err, &de) || de.Code != mcpcore.ErrInvalidParameter {
		t.Errorf("expected fractional int rejection, got %v", err)
	}
	if _, err := args.EnumString("bad_enum", "a", "a", "b"); !errors.As(err, &de) {
		t.Errorf("expected enum rejection, got %v", err)
	}
	if _, err := args.FloatRange("out_of_range", 0, 0, 100); !errors.As(err, &de) {
		t.Errorf("expected range rejection, got %v", err)
	}
	if _, err := args.RequireString("missing"); !errors.As(err, &de) {
		t.Errorf("expected missing required string error, got %v", err)
	}

	type sample struct {
		X float64 `json:"x"`
	}
	got, err := Decode[sample](json.RawMessage(`{"x": 12.25}`))
	if err != nil || got.X != 12.25 {
		t.Fatalf("Decode = %+v, %v", got, err)
	}
}
