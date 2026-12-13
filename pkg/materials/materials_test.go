package materials

import "testing"

func TestCatalogCompletenessAndLookup(t *testing.T) {
	required := []string{
		"ti_6al_4v_raw",
		"ito_gold_canopy",
		"quartz_radome",
		"al_2024_polished",
		"cfrp_im7_8552",
		"zinc_chromate_primer",
		"airline_gloss_white",
		"flight_test_orange",
		"tactical_ghost_gray",
		"cad_primer_gray",
	}
	if includeResearchMaterials {
		required = append(required, "have_glass_v", "raptor_metallic_ram", "b21_pale_stealth")
	}

	cat := Catalog()
	if len(cat) < len(required) {
		t.Fatalf("expected at least %d materials in catalog, got %d", len(required), len(cat))
	}

	seen := make(map[string]bool)
	for _, m := range cat {
		if m.ID == "" || m.Name == "" || m.AMSSpec == "" || m.AMS595ColorCode == "" {
			t.Errorf("material %+v missing required metadata", m)
		}
		if seen[m.ID] {
			t.Errorf("duplicate material ID %q", m.ID)
		}
		seen[m.ID] = true
		if m.DensityKgM3 <= 0 || m.YoungsModulusGPa <= 0 || m.YieldMPa <= 0 || m.MaxTempK <= 250 {
			t.Errorf("material %q has invalid physical properties: %+v", m.ID, m)
		}
		if m.Albedo.A != 255 {
			t.Errorf("material %q albedo alpha must be 255, got %d", m.ID, m.Albedo.A)
		}
		if m.Metallic < 0 || m.Metallic > 1 || m.Roughness < 0 || m.Roughness > 1 {
			t.Errorf("material %q PBR metallic/roughness out of [0,1]: m=%v r=%v", m.ID, m.Metallic, m.Roughness)
		}
		switch m.Pattern {
		case PatternSolid, PatternCarbonWeave, PatternPanelLines, PatternMetallicSheen:
		default:
			t.Errorf("material %q invalid pattern %q", m.ID, m.Pattern)
		}
	}

	for _, id := range required {
		m, ok := Lookup(id)
		if !ok {
			t.Errorf("Lookup(%q) failed", id)
			continue
		}
		if m.ID != id {
			t.Errorf("Lookup(%q) returned ID %q", id, m.ID)
		}
	}

	if _, ok := Lookup("nonexistent_material"); ok {
		t.Errorf("Lookup(nonexistent_material) unexpectedly succeeded")
	}
}

func TestDefaultForComponent(t *testing.T) {
	wantStealthID := "cfrp_im7_8552"
	if includeResearchMaterials {
		wantStealthID = "have_glass_v"
	}
	cases := []struct {
		role, class string
		wantID      string
	}{
		{"fuselage", "stealth_fighter", wantStealthID},
		{"canopy", "fighter", "ito_gold_canopy"},
		{"radome", "fighter", "quartz_radome"},
		{"aft_deck", "stealth", "ti_6al_4v_raw"},
		{"main_wing", "fighter", "tactical_ghost_gray"},
		{"fuselage", "airliner", "airline_gloss_white"},
		{"main_wing", "airliner", "al_2024_polished"},
		{"main_wing", "flight_test", "flight_test_orange"},
		{"fuselage", "uav", "cfrp_im7_8552"},
	}
	for _, tc := range cases {
		got := DefaultForComponent(tc.role, tc.class)
		if got.ID != tc.wantID {
			t.Errorf("DefaultForComponent(%q, %q) = %q, want %q", tc.role, tc.class, got.ID, tc.wantID)
		}
	}
}
