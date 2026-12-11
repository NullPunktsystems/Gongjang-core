package schema

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestChaosM2_SchemaValidationHardening(t *testing.T) {
	// 1. Nil receiver must not panic.
	var nilSchema *UISchema
	if err := nilSchema.Validate(); err == nil {
		t.Fatal("expected error for nil UISchema.Validate()")
	}

	// 2. Invalid ToolbarItem.Kind.
	sc, err := LoadDefault()
	if err != nil {
		t.Fatal(err)
	}
	sc.Toolbar.Groups[0].Items[0].Kind = "bogus_kind"
	if err := sc.Validate(); err == nil {
		t.Fatal("expected error for invalid ToolbarItem.Kind")
	}

	// 3. Min > Max on stepper.
	sc2, _ := LoadDefault()
	sc2.PropertyGrid.Wing[1].Rows[0].Min = 100
	sc2.PropertyGrid.Wing[1].Rows[0].Max = 10
	if err := sc2.Validate(); err == nil {
		t.Fatal("expected error for Min > Max")
	}

	// 4. Step <= 0 on stepper.
	sc3, _ := LoadDefault()
	sc3.PropertyGrid.Wing[1].Rows[0].Step = 0
	if err := sc3.Validate(); err == nil {
		t.Fatal("expected error for Step <= 0")
	}

	// 5. NaN in numeric field.
	sc4, _ := LoadDefault()
	sc4.PropertyGrid.Wing[1].Rows[0].Min = math.NaN()
	if err := sc4.Validate(); err == nil {
		t.Fatal("expected error for NaN Min")
	}

	// 6. Malformed JSON override returns error cleanly.
	badPath := filepath.Join(t.TempDir(), "bad_schema.json")
	if err := os.WriteFile(badPath, []byte(`{"menus": [INVALID`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadWithOverride(badPath); err == nil {
		t.Fatal("expected error for malformed JSON override")
	}
}
