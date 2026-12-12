package kinematics_test

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/kinematics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func TestRodriguesAndMeshBufferTransforms(t *testing.T) {
	t.Parallel()

	p := math3d.Vec3{X: 1, Y: 0, Z: 0}
	origin := math3d.Vec3{X: 0, Y: 0, Z: 0}
	axis := math3d.Vec3{X: 0, Y: 0, Z: 1}
	rot := kinematics.RotatePointRodrigues(p, origin, axis, math.Pi/2)
	if math.Abs(rot.X) > 1e-9 || math.Abs(rot.Y-1) > 1e-9 || math.Abs(rot.Z) > 1e-9 {
		t.Fatalf("RotatePointRodrigues = %+v, want (0,1,0)", rot)
	}

	mb := &scene.MeshBuffer{
		Positions: []float32{
			0, 1, 0,
			1, 1, 0,
			0, 2, 0,
		},
		Normals: []float32{
			0, 0, 1,
			0, 0, 1,
			0, 0, 1,
		},
		Indices: []uint32{0, 1, 2},
	}
	mb.ComputeBBox()

	translated := kinematics.TranslateMeshBuffer(mb, math3d.Vec3{X: 2, Y: 0, Z: 3})
	if math.Abs(float64(translated.Positions[0])-2) > 1e-5 || math.Abs(float64(translated.Positions[2])-3) > 1e-5 {
		t.Fatalf("TranslateMeshBuffer pos0 = (%v,%v,%v), want (2,1,3)",
			translated.Positions[0], translated.Positions[1], translated.Positions[2])
	}

	mirrored := kinematics.MirrorMeshBufferY(mb)
	if mirrored.Positions[1] != -1 || mirrored.Positions[7] != -2 {
		t.Fatalf("MirrorMeshBufferY did not negate Y: %+v", mirrored.Positions)
	}
	if mirrored.Indices[1] != 2 || mirrored.Indices[2] != 1 {
		t.Fatalf("MirrorMeshBufferY did not flip triangle winding: %+v", mirrored.Indices)
	}

	rotated := kinematics.RotateMeshBufferRodrigues(mb, math3d.Vec3{}, math3d.Vec3{X: 0, Y: 1, Z: 0}, math.Pi/2)
	// Rotating (1,1,0) by +90 deg about +Y sends +X to -Z -> (0,1,-1).
	if math.Abs(float64(rotated.Positions[3])) > 1e-4 || math.Abs(float64(rotated.Positions[5])+1) > 1e-4 {
		t.Fatalf("RotateMeshBufferRodrigues v1 = (%v,%v,%v), want (0,1,-1)",
			rotated.Positions[3], rotated.Positions[4], rotated.Positions[5])
	}
}

func TestMovingPartAndRigState(t *testing.T) {
	t.Parallel()

	if len(kinematics.AllPartKinds()) != 14 {
		t.Fatalf("expected 14 part kinds, got %d", len(kinematics.AllPartKinds()))
	}

	rig := kinematics.DefaultRigForEnvelope(kinematics.VehicleEnvelope{
		BodyID:       "fuselage",
		XMin:         0,
		XMax:         16.0,
		MaxWidth:     1.8,
		MaxHeight:    1.5,
		HalfSpan:     6.2,
		HighAgility:  true,
		HasTVC:       true,
		HasPropeller: false,
	})
	if len(rig.Parts) < 8 {
		t.Fatalf("expected >= 8 articulated parts, got %d", len(rig.Parts))
	}

	rig.SetAngleDeg("main_wing_aileron", 50.0) // clamps to 22 deg
	part, ok := rig.FindPart("main_wing_aileron")
	if !ok {
		t.Fatal("missing main_wing_aileron")
	}
	ang := rig.EffectiveAngleDeg(part)
	if math.Abs(ang-22.0) > 1e-9 {
		t.Errorf("EffectiveAngleDeg = %.2f, want 22.0", ang)
	}
	if got := part.Travel01FromAngle(ang); math.Abs(got-1.0) > 1e-9 {
		t.Errorf("Travel01FromAngle(22) = %.3f, want 1.0", got)
	}

	// Gear deploy fraction: 0 deg = deployed (1.0), 90 deg = retracted (0.0).
	gear, ok := rig.FindPart("nose_gear")
	if !ok {
		t.Fatal("missing nose_gear")
	}
	if df := rig.DeployFraction(gear); math.Abs(df-1.0) > 1e-9 {
		t.Errorf("nose_gear DeployFraction at 0 deg = %.2f, want 1.0", df)
	}
	rig.SetAngleDeg("nose_gear", 90.0)
	if df := rig.DeployFraction(gear); math.Abs(df) > 1e-9 {
		t.Errorf("nose_gear DeployFraction at 90 deg = %.2f, want 0.0", df)
	}

	rig.StepAnimation(0.1, true)
	if rig.AnimationPhase <= 0 {
		t.Error("StepAnimation did not advance AnimationPhase")
	}
}

func TestControlMixerEvaluationAndSlewing(t *testing.T) {
	t.Parallel()

	rig := kinematics.DefaultRigForEnvelope(kinematics.VehicleEnvelope{
		XMin: 0, XMax: 15, MaxWidth: 1.6, MaxHeight: 1.4, HalfSpan: 5.5, HighAgility: true, HasTVC: true,
	})
	mx := kinematics.DefaultMixerForRig(rig)

	if !mx.SetSwitch(kinematics.ChannelSW1, true) {
		t.Fatal("SetSwitch(sw1, true) returned false")
	}
	// Step 0.2s at 2.5/s -> CurrentVal should be 0.5 -> half speedbrake (27.5 deg).
	defl := mx.Evaluate(map[kinematics.InputChannel]float64{
		kinematics.ChannelRoll:  1.0,
		kinematics.ChannelPitch: -0.5,
	}, 0.2)

	if math.Abs(defl["speedbrake"]-27.5) > 1e-6 {
		t.Errorf("speedbrake deflection = %.3f, want 27.5", defl["speedbrake"])
	}
	if math.Abs(defl["main_wing_aileron"]-22.0) > 1e-6 {
		t.Errorf("aileron deflection = %.3f, want 22.0", defl["main_wing_aileron"])
	}
	if math.Abs(defl["hstab_elevator"]+12.5) > 1e-6 {
		t.Errorf("elevator deflection = %.3f, want -12.5", defl["hstab_elevator"])
	}

	mx.ApplyToRig(rig, defl)
	sb, _ := rig.FindPart("speedbrake")
	if math.Abs(rig.EffectiveAngleDeg(sb)-27.5) > 1e-6 {
		t.Errorf("ApplyToRig speedbrake = %.3f, want 27.5", rig.EffectiveAngleDeg(sb))
	}

	// Custom switch/slider addition & cloning.
	sw := mx.AddCustomSwitch("Drag Chute", "D")
	sl := mx.AddCustomSlider("Brake Bias", -1, 1)
	if sw.ID != kinematics.ChannelSW5 || sl.ID != kinematics.ChannelSL4 {
		t.Errorf("unexpected custom IDs: sw=%q sl=%q", sw.ID, sl.ID)
	}
	cp := mx.Clone()
	if len(cp.Switches) != len(mx.Switches) || len(cp.Links) != len(mx.Links) {
		t.Error("ControlMixer.Clone mismatch")
	}
}

func TestDefaultAutomotiveKinematicRig(t *testing.T) {
	t.Parallel()

	rig := kinematics.DefaultAutomotiveKinematicRig()
	if err := rig.SetCommand("steer_fl", 20.0); err != nil {
		t.Fatalf("SetCommand steer_fl: %v", err)
	}
	if err := rig.SetCommand("active_rear_wing", 30.0); err != nil {
		t.Fatalf("SetCommand active_rear_wing: %v", err)
	}
	snap, err := rig.Step(0.5, kinematics.DriveSupply{
		ElectricReady:   true,
		BusVoltageV:     48.0,
		HydPressureBar:  120.0,
		DefaultShaftRPM: 900.0,
	})
	if err != nil {
		t.Fatalf("Step: %v", err)
	}
	if snap.TotalPowerW <= 0 {
		t.Errorf("expected positive electric power draw, got %.2f W", snap.TotalPowerW)
	}
	if _, ok := snap.WorldTransforms["wheel_fl"]; !ok {
		t.Error("missing wheel_fl world transform")
	}
	if _, ok := snap.PartTransforms["rear_wing_drs"]; !ok {
		t.Error("missing rear_wing_drs part transform")
	}
}
