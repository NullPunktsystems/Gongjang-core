package materials

import (
	"strings"
	"testing"
)

func TestEmbeddedMaterialsPhysicalBoundsAndUniqueness(t *testing.T) {
	t.Parallel()

	raw, err := loadEmbeddedEngineeringMaterials()
	if err != nil {
		t.Fatalf("loadEmbeddedEngineeringMaterials: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("embedded engineering material catalog is empty")
	}

	seen := make(map[string]string, len(raw))
	for i, m := range raw {
		if strings.TrimSpace(m.ID) == "" {
			t.Errorf("raw material[%d] (%q) has empty ID", i, m.Name)
			continue
		}
		normID := normalizeID(m.ID)
		if normID == "" {
			t.Errorf("raw material[%d] ID %q normalizes to empty string", i, m.ID)
			continue
		}
		if prev, dup := seen[normID]; dup {
			t.Errorf("duplicate normalized material ID %q (raw %q and %q)", normID, prev, m.ID)
		}
		seen[normID] = m.ID

		if strings.TrimSpace(m.Name) == "" {
			t.Errorf("material %q has empty name", m.ID)
		}
		if !isFinite(m.DensityKgM3) || m.DensityKgM3 <= 0 {
			t.Errorf("material %q invalid DensityKgM3=%v (want finite > 0)", m.ID, m.DensityKgM3)
		}
		if !isFinite(m.YoungsModulusGPa) || m.YoungsModulusGPa < 0 {
			t.Errorf("material %q invalid YoungsModulusGPa=%v (want finite >= 0)", m.ID, m.YoungsModulusGPa)
		}
		if !isFinite(m.ShearModulusGPa) || m.ShearModulusGPa < 0 {
			t.Errorf("material %q invalid ShearModulusGPa=%v (want finite >= 0)", m.ID, m.ShearModulusGPa)
		}
		if !isFinite(m.PoissonRatio) || m.PoissonRatio < 0 || m.PoissonRatio >= 0.5 {
			t.Errorf("material %q invalid PoissonRatio=%v (want finite in [0, 0.5))", m.ID, m.PoissonRatio)
		}
		if !isFinite(m.YieldStrengthMPa) || m.YieldStrengthMPa < 0 {
			t.Errorf("material %q invalid YieldStrengthMPa=%v (want finite >= 0)", m.ID, m.YieldStrengthMPa)
		}
		if !isFinite(m.UltimateStrengthMPa) || m.UltimateStrengthMPa < 0 {
			t.Errorf("material %q invalid UltimateStrengthMPa=%v (want finite >= 0)", m.ID, m.UltimateStrengthMPa)
		}
		if !isFinite(m.FatigueEnduranceMPa) || m.FatigueEnduranceMPa < 0 {
			t.Errorf("material %q invalid FatigueEnduranceMPa=%v (want finite >= 0)", m.ID, m.FatigueEnduranceMPa)
		}
		if !isFinite(m.ThermalConductivityWMK) || m.ThermalConductivityWMK < 0 {
			t.Errorf("material %q invalid ThermalConductivityWMK=%v (want finite >= 0)", m.ID, m.ThermalConductivityWMK)
		}
		if !isFinite(m.CTEMicroPerK) {
			t.Errorf("material %q non-finite CTEMicroPerK=%v", m.ID, m.CTEMicroPerK)
		}
		if !isFinite(m.MaxServiceTempK) || m.MaxServiceTempK <= 0 {
			t.Errorf("material %q invalid MaxServiceTempK=%v (want finite > 0)", m.ID, m.MaxServiceTempK)
		}
		if !isFinite(m.DielectricEr) || m.DielectricEr < 0 {
			t.Errorf("material %q invalid DielectricEr=%v (want finite >= 0)", m.ID, m.DielectricEr)
		}
		if !isFinite(m.DielectricTanDelta) || m.DielectricTanDelta < 0 {
			t.Errorf("material %q invalid DielectricTanDelta=%v (want finite >= 0)", m.ID, m.DielectricTanDelta)
		}
		if m.IsComposite || m.E1GPa != 0 || m.E2GPa != 0 || m.G12GPa != 0 || m.Nu12 != 0 {
			if !isFinite(m.E1GPa) || m.E1GPa < 0 {
				t.Errorf("material %q invalid E1GPa=%v (want finite >= 0)", m.ID, m.E1GPa)
			}
			if !isFinite(m.E2GPa) || m.E2GPa < 0 {
				t.Errorf("material %q invalid E2GPa=%v (want finite >= 0)", m.ID, m.E2GPa)
			}
			if !isFinite(m.G12GPa) || m.G12GPa < 0 {
				t.Errorf("material %q invalid G12GPa=%v (want finite >= 0)", m.ID, m.G12GPa)
			}
			if !isFinite(m.Nu12) || m.Nu12 < 0 || m.Nu12 >= 0.5 {
				t.Errorf("material %q invalid Nu12=%v (want finite in [0, 0.5))", m.ID, m.Nu12)
			}
		}
		if err := m.Validate(); err != nil {
			t.Errorf("material %q failed Validate(): %v", m.ID, err)
		}

		g := m.EffectiveShearModulusGPa()
		if !isFinite(g) || g < 0 {
			t.Errorf("material %q invalid EffectiveShearModulusGPa=%v", m.ID, g)
		}
		fRoom := m.StrengthFactorAtTemp(293)
		fMax := m.StrengthFactorAtTemp(m.MaxServiceTempK)
		if !isFinite(fRoom) || fRoom <= 0 {
			t.Errorf("material %q invalid StrengthFactorAtTemp(293)=%v", m.ID, fRoom)
		}
		if !isFinite(fMax) || fMax <= 0 {
			t.Errorf("material %q invalid StrengthFactorAtTemp(%v)=%v", m.ID, m.MaxServiceTempK, fMax)
		}
	}

	cat := DefaultEngineeringCatalog()
	if cat.Count() != len(raw) {
		t.Errorf("DefaultEngineeringCatalog count %d != raw embedded count %d (possible silent overwrite)", cat.Count(), len(raw))
	}
}

func TestSurfaceCatalogPhysicalBoundsAndLookupEdgeCases(t *testing.T) {
	t.Parallel()

	first := Catalog()
	second := Catalog()
	if len(first) == 0 {
		t.Fatal("surface material Catalog() is empty")
	}
	if len(first) != len(second) {
		t.Fatalf("Catalog() length not deterministic: %d vs %d", len(first), len(second))
	}

	seen := make(map[string]bool, len(first))
	for i, m := range first {
		if m.ID != second[i].ID {
			t.Errorf("Catalog()[%d] order mismatch: %q vs %q", i, m.ID, second[i].ID)
		}
		if strings.TrimSpace(m.ID) == "" {
			t.Errorf("surface material[%d] has empty ID", i)
		}
		if seen[m.ID] {
			t.Errorf("duplicate surface material ID %q", m.ID)
		}
		seen[m.ID] = true

		if !isFinite(m.DensityKgM3) || m.DensityKgM3 <= 0 {
			t.Errorf("surface material %q invalid DensityKgM3=%v", m.ID, m.DensityKgM3)
		}
		if !isFinite(m.YoungsModulusGPa) || m.YoungsModulusGPa < 0 {
			t.Errorf("surface material %q invalid YoungsModulusGPa=%v", m.ID, m.YoungsModulusGPa)
		}
		if !isFinite(m.YieldMPa) || m.YieldMPa < 0 {
			t.Errorf("surface material %q invalid YieldMPa=%v", m.ID, m.YieldMPa)
		}
		if !isFinite(m.MaxTempK) || m.MaxTempK <= 0 {
			t.Errorf("surface material %q invalid MaxTempK=%v", m.ID, m.MaxTempK)
		}
		if !isFinite(float64(m.Metallic)) || m.Metallic < 0 || m.Metallic > 1 {
			t.Errorf("surface material %q invalid Metallic=%v", m.ID, m.Metallic)
		}
		if !isFinite(float64(m.Roughness)) || m.Roughness < 0 || m.Roughness > 1 {
			t.Errorf("surface material %q invalid Roughness=%v", m.ID, m.Roughness)
		}

		// Case-insensitive and whitespace-trimmed lookup
		if got, ok := Lookup("  " + strings.ToUpper(m.ID) + "  "); !ok || got.ID != m.ID {
			t.Errorf("Lookup(upper %q) = (%q, %v), want (%q, true)", m.ID, got.ID, ok, m.ID)
		}
	}

	for _, bad := range []string{"", "   ", "unknown_surface_material_id"} {
		if _, ok := Lookup(bad); ok {
			t.Errorf("Lookup(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestEngineeringCatalogLookupAndDeterministicOrdering(t *testing.T) {
	t.Parallel()

	cat := DefaultEngineeringCatalog()

	// Empty, punctuation-only, and unknown IDs
	for _, bad := range []string{"", "   ", "---", "unknown_material_xyz_999"} {
		if _, ok := cat.ByID(bad); ok {
			t.Errorf("ByID(%q) unexpectedly succeeded", bad)
		}
	}

	// Case-insensitive / punctuation-normalized lookup
	for _, alias := range []string{"al_7075_t6", "AL_7075_T6", "Al 7075-T6", "  AL-7075-T6  "} {
		got, ok := cat.ByID(alias)
		if !ok {
			t.Errorf("ByID(%q) failed", alias)
			continue
		}
		if got.ID != "al_7075_t6" {
			t.Errorf("ByID(%q) returned %q, want al_7075_t6", alias, got.ID)
		}
	}

	// All() ordering must be strictly increasing and deterministic
	all1 := cat.All()
	all2 := cat.All()
	if len(all1) != len(all2) {
		t.Fatalf("All() length mismatch: %d vs %d", len(all1), len(all2))
	}
	for i := range all1 {
		if all1[i].ID != all2[i].ID {
			t.Fatalf("All()[%d] non-deterministic: %q vs %q", i, all1[i].ID, all2[i].ID)
		}
		if i > 0 && all1[i].ID <= all1[i-1].ID {
			t.Errorf("All() not strictly sorted at %d: %q <= %q", i, all1[i].ID, all1[i-1].ID)
		}
	}

	// Empty query returns full sorted catalog
	empty := cat.Search("", "", 0, 0, 0)
	wsAll := cat.Search("   ", "all", 0, 0, 0)
	if len(empty) != len(all1) || len(wsAll) != len(all1) {
		t.Errorf("empty/all Search lengths (%d, %d) != All() length (%d)", len(empty), len(wsAll), len(all1))
	}
	for i := range all1 {
		if i < len(empty) && empty[i].ID != all1[i].ID {
			t.Errorf("empty Search[%d]=%q != All()[%d]=%q", i, empty[i].ID, i, all1[i].ID)
			break
		}
		if i < len(wsAll) && wsAll[i].ID != all1[i].ID {
			t.Errorf("ws/all Search[%d]=%q != All()[%d]=%q", i, wsAll[i].ID, i, all1[i].ID)
			break
		}
	}

	// Non-empty query ordering determinism
	for _, q := range []string{"al", "inconel", "titanium"} {
		r1 := cat.Search(q, "", 0, 0, 0)
		r2 := cat.Search(q, "", 0, 0, 0)
		if len(r1) != len(r2) {
			t.Fatalf("Search(%q) length non-deterministic: %d vs %d", q, len(r1), len(r2))
		}
		for i := range r1 {
			if r1[i].ID != r2[i].ID {
				t.Errorf("Search(%q)[%d] non-deterministic: %q vs %q", q, i, r1[i].ID, r2[i].ID)
				break
			}
		}
	}

	if hits := cat.Search("nonexistent_xyz_material_id", "", 0, 0, 0); len(hits) != 0 {
		t.Errorf("Search for nonexistent query returned %d hits, want 0", len(hits))
	}
}
