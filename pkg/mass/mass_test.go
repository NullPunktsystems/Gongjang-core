package mass

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestClassIAndClassIISizing(t *testing.T) {
	t.Parallel()

	c1, err := SolveClassI(ClassISizingInput{
		Class: ClassFighter, CrewKg: 100, PayloadKg: 1500, FuelFraction: 0.28,
	})
	if err != nil || !c1.Converged {
		t.Fatalf("SolveClassI fighter failed: %v, %+v", err, c1)
	}
	if c1.MTOWKg < 7000 || c1.MTOWKg > 25000 {
		t.Fatalf("unexpected fighter MTOW = %.1f kg", c1.MTOWKg)
	}

	c2 := EstimateClassII(ClassIIInput{
		Class: ClassFighter, DesignGrossKg: 12000, UltimateNz: 13.5,
		WingAreaM2: 27.87, AspectRatio: 3.0, TaperRatio: 0.228, ThicknessRatio: 0.04,
		SweepQtrRad: 32.0 * math.Pi / 180.0, HTailAreaM2: 5.5, VTailAreaM2: 5.1,
		FuselageLenM: 14.5, FuselageWetM2: 45.0, NumEngines: 1, EngineDryKg: 1400,
		CompositeFactor: 0.92,
	})
	if c2.TotalEmptyKg < 4000 || c2.TotalEmptyKg > 11000 || c2.WingKg <= 0 {
		t.Fatalf("unexpected Class II breakdown: %+v", c2)
	}
}

func TestParallelAxisExactnessAndJettison(t *testing.T) {
	t.Parallel()

	loc := math3d.Mat3{10, 0, 0, 0, 20, 0, 0, 0, 30}
	mm := &MassModel{
		MAC: 2.0, LEMACXCAD: 3.5, GearPos: 1.0,
		Items: []MassItem{
			{ID: "center", Category: "structure", MassKg: 200, PosCAD: math3d.Vec3{X: 4, Y: 0, Z: 0}, LocalI: loc, Active: true},
			{ID: "left_store", Category: "store", MassKg: 100, PosCAD: math3d.Vec3{X: 4, Y: -2, Z: 0}, LocalI: loc, Active: true, Jettisonable: true},
			{ID: "right_store", Category: "store", MassKg: 100, PosCAD: math3d.Vec3{X: 4, Y: 2, Z: 0}, LocalI: loc, Active: true, Jettisonable: true},
		},
	}
	st, err := mm.Compute()
	if err != nil {
		t.Fatalf("Compute failed: %v", err)
	}
	if math.Abs(st.MassKg-400.0) > 1e-12 || math.Abs(st.CGCAD.X-4.0) > 1e-12 || math.Abs(st.CGCAD.Y) > 1e-12 {
		t.Fatalf("CG/Mass mismatch: %+v", st)
	}
	if math.Abs(st.ByGroupKg["structure"]-200.0) > 1e-12 || math.Abs(st.ByGroupKg["store"]-200.0) > 1e-12 {
		t.Fatalf("ByGroupKg mismatch: %+v", st.ByGroupKg)
	}
	if math.Abs(st.I.At(0, 0)-830.0) > 1e-12 || math.Abs(st.I.At(1, 1)-60.0) > 1e-12 || math.Abs(st.I.At(2, 2)-890.0) > 1e-12 {
		t.Fatalf("Parallel-axis inertia mismatch: got Ixx=%.6f Iyy=%.6f Izz=%.6f", st.I.At(0, 0), st.I.At(1, 1), st.I.At(2, 2))
	}

	if !mm.JettisonStore("left_store") {
		t.Fatal("JettisonStore failed")
	}
	st2, err := mm.Compute()
	if err != nil {
		t.Fatalf("Compute after jettison: %v", err)
	}
	if math.Abs(st2.MassKg-300.0) > 1e-12 || math.Abs(st2.CGCAD.Y-200.0/300.0) > 1e-12 {
		t.Fatalf("unexpected post-jettison state: M=%.3f CGy=%.6f", st2.MassKg, st2.CGCAD.Y)
	}
}

func TestFuelBurnAndCGEnvelope(t *testing.T) {
	t.Parallel()

	mm := &MassModel{
		MAC: 3.0, LEMACXCAD: 5.0,
		Items: []MassItem{
			{ID: "oew", Category: "structure", MassKg: 8000, PosCAD: math3d.Vec3{X: 6.0, Y: 0, Z: 0}, LocalI: math3d.Mat3{5000, 0, 0, 0, 15000, 0, 0, 0, 18000}, Active: true},
		},
		Tanks: []FuelTank{
			{ID: "fwd", CapacityKg: 1000, CurrentKg: 1000, Priority: 1, CGFullCAD: math3d.Vec3{X: 5.4}, CGEmptyCAD: math3d.Vec3{X: 5.4}, DimensionsM: math3d.Vec3{X: 1, Y: 1, Z: 1}},
			{ID: "aft", CapacityKg: 1000, CurrentKg: 1000, Priority: 2, CGFullCAD: math3d.Vec3{X: 6.6}, CGEmptyCAD: math3d.Vec3{X: 6.6}, DimensionsM: math3d.Vec3{X: 1, Y: 1, Z: 1}},
		},
	}
	env, err := ComputeCGEnvelope(mm, 15.0, 45.0, 10)
	if err != nil {
		t.Fatalf("ComputeCGEnvelope: %v", err)
	}
	if !env.WithinLimits || len(env.Points) != 11 {
		t.Fatalf("unexpected CG envelope: %+v", env)
	}
}

func TestPointMassFloorInertiaAndPrimitives(t *testing.T) {
	t.Parallel()

	mm := &MassModel{
		MAC: 6.20, LEMACXCAD: 8.65,
		Items: []MassItem{
			{ID: "single_point", MassKg: 24500.0, PosCAD: math3d.Vec3{X: 10.1, Y: 0, Z: 0}, Active: true},
		},
	}
	st, err := mm.Compute()
	if err != nil {
		t.Fatalf("expected floor inertia on single point-mass, got err: %v", err)
	}
	if math.Abs(st.MassKg-24500.0) > 1e-9 {
		t.Fatalf("MassKg = %g, want 24500", st.MassKg)
	}
	if st.I.At(0, 0) <= 0 || st.I.At(1, 1) <= 0 || st.I.At(2, 2) <= 0 {
		t.Fatalf("expected positive diagonal inertia, got %+v", st.I)
	}
	if st.IInv.At(0, 0) <= 0 || st.IInv.At(1, 1) <= 0 || st.IInv.At(2, 2) <= 0 {
		t.Fatalf("expected invertible positive-definite IInv, got %+v", st.IInv)
	}

	cyl := CylinderInertiaX(12.0, 0.5, 2.0)
	if math.Abs(cyl.At(0, 0)-1.5) > 1e-12 {
		t.Errorf("CylinderInertiaX Ixx = %g, want 1.5", cyl.At(0, 0))
	}
}
