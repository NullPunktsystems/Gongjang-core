package icons_test

import (
	"image/color"
	"testing"

	"github.com/NullPunktsystems/santokki/op"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/icons"
)

func TestIconRegistryComplete(t *testing.T) {
	required := []string{
		"select", "move", "scale", "rotate", "measure", "ruler", "section",
		"comment", "checks", "fly", "search", "route", "part", "via", "pour",
		"keepout", "bug", "split", "export", "layers", "settings",
	}

	col := color.NRGBA{R: 0xE8, G: 0x6F, B: 0x3A, A: 0xFF}
	for _, id := range required {
		if !icons.Has(id) {
			t.Errorf("missing required icon %q", id)
			continue
		}
		var ops op.Ops
		if !icons.Draw(&ops, id, 18, col) {
			t.Errorf("Draw(%q) returned false", id)
		}
	}

	names := icons.Names()
	if len(names) < len(required) {
		t.Fatalf("expected at least %d icon names, got %d", len(required), len(names))
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] >= names[i] {
			t.Fatalf("Names() not strictly sorted: %v", names)
		}
	}
}

func TestIconDrawEdgeCases(t *testing.T) {
	col := color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
	var ops op.Ops
	if icons.Has("does_not_exist") {
		t.Error("Has(unknown) = true, want false")
	}
	if icons.Draw(&ops, "does_not_exist", 18, col) {
		t.Error("Draw(unknown) = true, want false")
	}
	if icons.Draw(nil, "select", 18, col) {
		t.Error("Draw(nil ops) = true, want false")
	}
	if icons.Draw(&ops, "select", 0, col) {
		t.Error("Draw(size=0) = true, want false")
	}
	if !icons.Draw(&ops, "  SELECT ", 24, col) {
		t.Error("Draw should normalize case/whitespace")
	}
}
