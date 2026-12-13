package mass

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestComputeWetDryBalance(t *testing.T) {
	t.Parallel()

	items := []WetDryItem{
		{ID: "airframe", Name: "Airframe", Category: "structure", DryMassKg: 10.0, CGCAD: math3d.Vec3{X: 1.0, Y: 0, Z: 0}},
		{ID: "motor", Name: "Rocket Motor", Category: "propulsion", DryMassKg: 2.0, FuelMassKg: 8.0, CGCAD: math3d.Vec3{X: 2.0, Y: 0, Z: 0}},
		{ID: "aux_fuel", Name: "Aux Tank", Category: "fuel", DryMassKg: 5.0, CGCAD: math3d.Vec3{X: 1.5, Y: 0, Z: 0}},
		// Invalid / non-finite entries must be ignored safely.
		{ID: "bad_nan", Name: "NaN", DryMassKg: math.NaN(), FuelMassKg: math.Inf(1), CGCAD: math3d.Vec3{X: 1, Y: 0, Z: 0}},
		{ID: "bad_cg", Name: "BadCG", DryMassKg: 50.0, CGCAD: math3d.Vec3{X: math.NaN(), Y: 0, Z: 0}},
	}

	s := ComputeWetDryBalance(items)
	if math.Abs(s.DryMassKg-12.0) > 1e-9 {
		t.Errorf("DryMassKg = %.6f, want 12.0", s.DryMassKg)
	}
	if math.Abs(s.FuelMassKg-13.0) > 1e-9 {
		t.Errorf("FuelMassKg = %.6f, want 13.0", s.FuelMassKg)
	}
	if math.Abs(s.WetMassKg-25.0) > 1e-9 {
		t.Errorf("WetMassKg = %.6f, want 25.0", s.WetMassKg)
	}
	wantDryX := (10.0*1.0 + 2.0*2.0) / 12.0
	if math.Abs(s.DryCG.X-wantDryX) > 1e-9 {
		t.Errorf("DryCG.X = %.6f, want %.6f", s.DryCG.X, wantDryX)
	}
	wantWetX := (10.0*1.0 + 10.0*2.0 + 5.0*1.5) / 25.0
	if math.Abs(s.WetCG.X-wantWetX) > 1e-9 {
		t.Errorf("WetCG.X = %.6f, want %.6f", s.WetCG.X, wantWetX)
	}

	// Empty slice returns zero finite summary.
	empty := ComputeWetDryBalance(nil)
	if empty.WetMassKg != 0 || empty.DryMassKg != 0 || !empty.WetCG.IsFinite() || !empty.DryCG.IsFinite() {
		t.Errorf("unexpected empty summary: %+v", empty)
	}
}
