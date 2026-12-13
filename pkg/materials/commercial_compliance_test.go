//go:build !internal_research

package materials_test

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/materials"
)

func TestCommercialMaterialsZeroRAMStealthStrings(t *testing.T) {
	t.Parallel()

	forbidden := regexp.MustCompile(`(?i)have glass|raptor|b-21|ram absorber|stealth`)

	for _, c := range materials.AllCategories() {
		if c == materials.CategoryRAMStealth {
			t.Errorf("AllCategories() must omit CategoryRAMStealth in commercial build")
		}
	}

	engCat := materials.DefaultEngineeringCatalog()
	if engCat.Count() < 280 {
		t.Fatalf("expected >= 280 commercial engineering materials, got %d", engCat.Count())
	}
	for _, m := range engCat.All() {
		if m.Category == materials.CategoryRAMStealth {
			t.Errorf("commercial engineering catalog contains CategoryRAMStealth entry %q", m.ID)
		}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal %q: %v", m.ID, err)
		}
		if hit := forbidden.FindString(string(raw)); hit != "" {
			t.Errorf("commercial engineering material %q contains restricted term %q", m.ID, hit)
		}
	}

	for _, m := range materials.Catalog() {
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal surface %q: %v", m.ID, err)
		}
		if hit := forbidden.FindString(string(raw)); hit != "" {
			t.Errorf("commercial surface material %q contains restricted term %q", m.ID, hit)
		}
	}
	for _, id := range []string{"have_glass_v", "raptor_metallic_ram", "b21_pale_stealth"} {
		if _, ok := materials.Lookup(id); ok {
			t.Errorf("commercial surface catalog must not expose %q", id)
		}
	}
}
