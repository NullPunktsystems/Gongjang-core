package mechatronics

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestFastenerPatternsLoadAndBOM(t *testing.T) {
	spec, ok := LookupFastener("M6")
	if !ok {
		t.Fatal("expected M6 fastener spec in catalog")
	}

	// Moderate load must pass aerospace 1.5x FoS; extreme load must fail.
	passRes := AnalyzeFastenerLoad(spec, "ti_6al_4v", 2500.0, 1500.0)
	if !passRes.Pass || passRes.SafetyFactor < 1.5 {
		t.Fatalf("expected M6 Ti-6Al-4V to pass moderate load, got %+v", passRes)
	}
	failRes := AnalyzeFastenerLoad(spec, "ti_6al_4v", 22000.0, 18000.0)
	if failRes.Pass {
		t.Fatalf("expected M6 Ti-6Al-4V to fail extreme overload, got %+v", failRes)
	}

	bolts := BoltCirclePattern(
		"eng_mount",
		"M6",
		"bulkhead_aft",
		math3d.Vec3{X: 12.0, Y: 0.9, Z: -0.5},
		math3d.Vec3{X: 1, Y: 0, Z: 0},
		0.38,
		24.0,
		12,
		0.0,
	)
	if len(bolts) != 12 {
		t.Fatalf("expected 12 bolt-circle fasteners, got %d", len(bolts))
	}

	bom := BuildFastenerBOM(bolts)
	if len(bom) != 1 || bom[0].Quantity != 12 || bom[0].TotalMassG <= 0 {
		t.Fatalf("unexpected fastener BOM: %+v", bom)
	}
}

func TestJointsFramesAndBoardElectricalCoSim(t *testing.T) {
	motor := KinematicJoint{
		ID: "motor_1", Kind: JointRevoluteMotor,
		MaxRPM: 12000, MaxSlewRate: 8000, StallTorqueNm: 18.0,
		NominalVoltV: 28.0, NoLoadCurrentA: 1.5, PeakCurrentA: 48.0, MassKg: 1.2,
	}
	for i := 0; i < 100; i++ {
		motor.Step(0.02, 0.85, 6.0)
	}
	if motor.Velocity < 9500 || motor.CurrentA <= motor.NoLoadCurrentA {
		t.Fatalf("unexpected motor spin-up state: %+v", motor)
	}

	servo := KinematicJoint{
		ID: "flap_eha", Kind: JointHingeActuator,
		MinLimit: -15, MaxLimit: 35, MaxSlewRate: 60.0, StallTorqueNm: 120.0,
		NominalVoltV: 28.0, NoLoadCurrentA: 0.4, PeakCurrentA: 12.0, MassKg: 2.1,
	}
	for i := 0; i < 60; i++ {
		servo.Step(0.02, 30.0, 25.0)
	}
	if servo.Position < 29.5 || servo.Position > 30.5 {
		t.Fatalf("expected servo to settle at 30 deg, got %.2f", servo.Position)
	}

	board := DefaultFlightControllerBoard()
	mounted := MountedBoard{
		InstanceID:  "fc_01",
		ParentID:    "tray_fwd",
		PositionCAD: math3d.Vec3{X: 4.5, Y: 0.0, Z: 0.12},
		StandoffMM:  10.0,
		Board:       board,
	}
	standoffs := mounted.GenerateStandoffFasteners()
	if len(standoffs) != 4 {
		t.Fatalf("expected 4 auto-snapped PCB standoffs, got %d", len(standoffs))
	}

	// Normal load -> no brownout, no thermal fault.
	okStep := board.EvaluateElectricalStep(25.0, 0.5, map[string]float64{
		"28V_MAIN":     12.0,
		"5V_SERVO_BEC": 3.5,
		"3V3_MCU":      0.6,
	})
	if okStep.Brownout || okStep.ThermalFault {
		t.Fatalf("expected nominal board electrical step, got %+v", okStep)
	}

	// Severe BEC overload -> triggers brownout alert.
	overStep := board.EvaluateElectricalStep(45.0, 5.0, map[string]float64{
		"28V_MAIN":     15.0,
		"5V_SERVO_BEC": 22.0,
		"3V3_MCU":      0.8,
	})
	if !overStep.Brownout || len(overStep.Alerts) == 0 {
		t.Fatalf("expected BEC brownout alert under 22A overload, got %+v", overStep)
	}

	rib := FrameMember{
		ID: "rib_01", Kind: FrameWingRib,
		SizeM: math3d.Vec3{X: 2.4, Y: 0.04, Z: 0.28}, WebThicknessMM: 3.0, FlangeWidthMM: 18.0,
		MaterialID: "al_7075_t6",
		LighteningHoles: []LighteningHole{
			{LocalUM: 0.4, LocalVM: 0.0, RadiusM: 0.07},
			{LocalUM: 0.9, LocalVM: 0.0, RadiusM: 0.07},
		},
	}
	est := rib.EstimateMass()
	if est.MassKg <= 0 || est.CutoutM2 <= 0 {
		t.Fatalf("unexpected rib mass estimate: %+v", est)
	}
}
