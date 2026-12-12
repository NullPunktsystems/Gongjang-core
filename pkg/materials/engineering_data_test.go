package materials

import (
	"bytes"
	"strings"
	"testing"
)

func TestEmbeddedJSONFilesLoad(t *testing.T) {
	t.Parallel()
	names, err := engineeringDataFS.ReadDir("data")
	if err != nil || len(names) != 5 {
		t.Fatalf("want 5 embedded data files, got %d err=%v", len(names), err)
	}
	all, err := loadEmbeddedEngineeringMaterials()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 300 {
		t.Fatalf("want >=300 materials, got %d", len(all))
	}
	if DefaultEngineeringCatalog().Count() != len(all) {
		t.Fatalf("catalog count %d != embedded %d (duplicate IDs?)", DefaultEngineeringCatalog().Count(), len(all))
	}
}

func TestEngineeringLookupAndSearchFilters(t *testing.T) {
	t.Parallel()
	cat := DefaultEngineeringCatalog()
	if _, ok := cat.ByID("no_such_material"); ok {
		t.Fatal("unexpected hit")
	}
	first := cat.All()[0]
	got, ok := cat.ByID("  " + strings.ToUpper(first.ID) + " ")
	if !ok || got.ID != first.ID {
		t.Fatalf("normalized lookup failed for %q", first.ID)
	}
	res := cat.Search("", CategoryTitanium, 0, 0, 5)
	if len(res) == 0 || len(res) > 5 {
		t.Fatalf("limit not honored: %d", len(res))
	}
	for _, m := range res {
		if m.Category != CategoryTitanium {
			t.Errorf("%s in wrong category %s", m.ID, m.Category)
		}
	}
	for _, m := range cat.Search("", "all", 1000, 3000, 0) {
		if m.MaxServiceTempK < 1000 || m.DensityKgM3 > 3000 {
			t.Errorf("%s violates temp/density filter", m.ID)
		}
	}
	if len(cat.Search("zzzz-nothing-matches", "", 0, 0, 0)) != 0 {
		t.Fatal("expected no results")
	}
}

func TestCatalogCloneIsolation(t *testing.T) {
	t.Parallel()
	cat := DefaultEngineeringCatalog()
	id := cat.All()[0].ID
	m, _ := cat.ByID(id)
	m.TempDeratingCurve[0].RetentionFactor = 99
	again, _ := cat.ByID(id)
	if again.TempDeratingCurve[0].RetentionFactor == 99 {
		t.Fatal("catalog state mutated through returned copy")
	}
}

func TestImportCSVJSONRoundTripRegister(t *testing.T) {
	t.Parallel()
	cat := NewEngineeringCatalog()
	src := []EngineeringMaterial{{
		ID: "Test Alloy 1", Name: "Test Alloy", Category: CategoryAluminum,
		DensityKgM3: 2700, YoungsModulusGPa: 70, PoissonRatio: 0.33,
		YieldStrengthMPa: 300, UltimateStrengthMPa: 400, MaxServiceTempK: 450,
	}}
	var buf bytes.Buffer
	if err := ExportCSV(&buf, src); err != nil {
		t.Fatal(err)
	}
	got, err := cat.ImportAndRegister("csv", &buf)
	if err != nil || len(got) != 1 {
		t.Fatalf("csv import: %v %v", got, err)
	}
	buf.Reset()
	if err := ExportJSON(&buf, got); err != nil {
		t.Fatal(err)
	}
	back, err := ImportJSON(&buf)
	if err != nil || len(back) != 1 || back[0].DensityKgM3 != 2700 {
		t.Fatalf("json round trip: %v %v", back, err)
	}
	if _, ok := cat.ByID("test_alloy_1"); !ok {
		t.Fatal("imported material not registered")
	}
}

func TestImportRejectsBadInput(t *testing.T) {
	t.Parallel()
	if _, err := ImportJSON(strings.NewReader("{not json")); err == nil {
		t.Fatal("want error for malformed JSON")
	}
	if _, err := ImportAuto("x.unknown", strings.NewReader("")); err == nil {
		t.Fatal("want error for unsupported format")
	}
	bad := EngineeringMaterial{ID: "x", Name: "x", DensityKgM3: -1}
	if err := NewEngineeringCatalog().Register(bad); err == nil {
		t.Fatal("want validation error")
	}
}
