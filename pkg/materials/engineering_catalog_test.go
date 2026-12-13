package materials_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/materials"
)

func TestDefaultCatalogCountAndPhysicsInvariants(t *testing.T) {
	t.Parallel()

	cat := materials.DefaultEngineeringCatalog()
	if got := cat.Count(); got < 280 {
		t.Fatalf("expected >= 280 verified engineering materials, got %d", got)
	}

	all := cat.All()
	if len(all) != cat.Count() {
		t.Fatalf("All() length %d != Count() %d", len(all), cat.Count())
	}

	seenIDs := make(map[string]bool, len(all))
	for _, m := range all {
		if seenIDs[m.ID] {
			t.Errorf("duplicate material ID %q", m.ID)
		}
		seenIDs[m.ID] = true

		if err := m.Validate(); err != nil {
			t.Errorf("material %q failed Validate(): %v", m.ID, err)
		}
		if len(m.TempDeratingCurve) < 2 {
			t.Errorf("material %q missing temp derating curve", m.ID)
		}
		fRoom := m.StrengthFactorAtTemp(293)
		fMax := m.StrengthFactorAtTemp(m.MaxServiceTempK)
		if fRoom <= 0 || fRoom > 1.5 || fMax <= 0 || fMax > fRoom+0.01 {
			t.Errorf("material %q invalid derating factors: room=%.3f max=%.3f", m.ID, fRoom, fMax)
		}
	}

	// Verify all required engineering families are represented.
	counts := cat.CategoryCounts()
	required := []materials.Category{
		materials.CategoryAluminum,
		materials.CategoryTitanium,
		materials.CategorySuperalloy,
		materials.CategorySteel,
		materials.CategoryComposite,
		materials.CategoryCore,
		materials.CategoryCeramicTPS,
		materials.CategoryPolymerElastomer,
		materials.CategoryCopperRefractory,
		materials.CategoryFastenerBearing,
	}
	for _, c := range materials.AllCategories() {
		if c == materials.CategoryRAMStealth {
			required = append(required, materials.CategoryRAMStealth)
		}
	}
	for _, c := range required {
		if counts[c] < 10 {
			t.Errorf("category %q has too few materials: %d", c, counts[c])
		}
	}
}

func TestCatalogByIDAndSearch(t *testing.T) {
	t.Parallel()

	cat := materials.DefaultEngineeringCatalog()

	// O(1) lookup by ID
	al7075, ok := cat.ByID("al_7075_t6")
	if !ok {
		t.Fatal("expected al_7075_t6 in DefaultEngineeringCatalog")
	}
	if math.Abs(al7075.DensityKgM3-2810) > 1 || math.Abs(al7075.YoungsModulusGPa-71.7) > 0.5 {
		t.Errorf("unexpected Al 7075-T6 properties: rho=%.1f E=%.1f", al7075.DensityKgM3, al7075.YoungsModulusGPa)
	}

	tests := []struct {
		name       string
		query      string
		category   materials.Category
		minTempK   float64
		maxDensity float64
		limit      int
		minHits    int
	}{
		{
			name:    "inconel superalloys",
			query:   "inconel",
			minHits: 5,
		},
		{
			name:       "lightweight high-temp composites",
			category:   materials.CategoryComposite,
			minTempK:   500,
			maxDensity: 1700,
			minHits:    5,
		},
		{
			name:    "limited search",
			query:   "al",
			limit:   5,
			minHits: 5,
		},
		{
			name:     "hypersonic ceramic tps > 1800 K",
			category: materials.CategoryCeramicTPS,
			minTempK: 1800,
			minHits:  5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res := cat.Search(tt.query, tt.category, tt.minTempK, tt.maxDensity, tt.limit)
			if len(res) < tt.minHits {
				t.Errorf("Search(%q, %q) returned %d hits, want >= %d", tt.query, tt.category, len(res), tt.minHits)
			}
			if tt.limit > 0 && len(res) > tt.limit {
				t.Errorf("Search returned %d hits exceeding limit %d", len(res), tt.limit)
			}
			for _, m := range res {
				if tt.category != "" && m.Category != tt.category {
					t.Errorf("material %q category %q != %q", m.ID, m.Category, tt.category)
				}
				if tt.minTempK > 0 && m.MaxServiceTempK < tt.minTempK {
					t.Errorf("material %q max temp %.1f < %.1f", m.ID, m.MaxServiceTempK, tt.minTempK)
				}
				if tt.maxDensity > 0 && m.DensityKgM3 > tt.maxDensity {
					t.Errorf("material %q density %.1f > %.1f", m.ID, m.DensityKgM3, tt.maxDensity)
				}
			}
		})
	}
}
