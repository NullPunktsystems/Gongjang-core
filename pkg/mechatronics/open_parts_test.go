package mechatronics

import "testing"

func TestOpenPartsCatalogAndFluidHydraulics(t *testing.T) {
	all := ListOpenParts()
	if len(all) != 38 {
		t.Fatalf("expected 38 standardized open-data parts, got %d", len(all))
	}

	wantCats := []OpenPartCategory{CatPump, CatPipe, CatValve, CatThermal, CatBearing, CatConnector, CatSensor}
	for _, cat := range wantCats {
		items := OpenPartsByCategory(cat)
		if len(items) == 0 {
			t.Errorf("category %q has 0 parts", cat)
		}
	}

	pipe, ok := LookupOpenPart("pipe_ti_straight_an8")
	if !ok {
		t.Fatal("missing pipe_ti_straight_an8")
	}
	flow := EvaluatePipePressureDrop(pipe, 35.0, 804.0, 1.5e-3)
	if !flow.Turbulent || flow.VelocityMS <= 1.0 || flow.DeltaPBar <= 0.01 {
		t.Fatalf("unexpected AN-8 pipe hydraulic drop: %+v", flow)
	}

	pumpW := EvaluatePumpShaftPowerW(38.0, 4.5, 0.72)
	if pumpW < 300 || pumpW > 600 {
		t.Fatalf("expected realistic centrifugal fuel boost pump power (~395W), got %.1fW", pumpW)
	}
}
