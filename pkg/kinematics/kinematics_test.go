package kinematics_test

import (
	"errors"
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/kinematics"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestKinematicRig_RevoluteRateLimitAndClamp(t *testing.T) {
	t.Parallel()

	rig, err := kinematics.NewKinematicRig("Test Rig", []kinematics.Joint{
		{
			ID:                "flap",
			PartTag:           "wing_flap",
			Kind:              kinematics.JointRevolute,
			Drive:             kinematics.DriveHydraulic,
			PivotM:            [3]float64{1, 0, 0},
			Axis:              [3]float64{0, 1, 0},
			MinVal:            0,
			MaxVal:            30,
			MaxRatePerSec:     10, // 10 deg/s
			MaxTorqueNm:       2000,
			MinHydPressureBar: 100,
			NominalFlowLPM:    5.0,
		},
	})
	if err != nil {
		t.Fatalf("NewKinematicRig failed: %v", err)
	}

	// Command beyond MaxVal (50 deg > 30 deg).
	if err := rig.SetCommand("flap", 50); err != nil {
		t.Fatal(err)
	}

	supply := kinematics.DriveSupply{ElectricReady: true, HydPressureBar: 200}

	// After 1.0 s at 10 deg/s -> 10 deg.
	snap, err := rig.Step(1.0, supply)
	if err != nil {
		t.Fatal(err)
	}
	j := snap.Joints[0]
	if !almostEqual(j.AngleDeg, 10.0, 1e-9) {
		t.Fatalf("after 1s: AngleDeg = %v, want 10.0", j.AngleDeg)
	}
	if !j.ActuatorActive || !almostEqual(j.HydFlowLPM, 5.0, 1e-9) {
		t.Errorf("expected active hydraulic actuator with 5.0 LPM flow, got active=%v flow=%v", j.ActuatorActive, j.HydFlowLPM)
	}

	// After 3.0 more seconds -> clamped at MaxVal = 30 deg.
	snap, err = rig.Step(3.0, supply)
	if err != nil {
		t.Fatal(err)
	}
	j = snap.Joints[0]
	if !almostEqual(j.AngleDeg, 30.0, 1e-9) {
		t.Fatalf("after 4s: AngleDeg = %v, want 30.0 (clamped)", j.AngleDeg)
	}
	if !j.Saturated {
		t.Errorf("expected Saturated=true when commanded above MaxVal")
	}
}

func TestKinematicRig_HierarchicalAzimuthPodTransform(t *testing.T) {
	t.Parallel()

	// Register child before parent intentionally to verify topological sorting.
	rig, err := kinematics.NewKinematicRig("Azimuth Test", []kinematics.Joint{
		{
			ID:            "prop_spin",
			ParentID:      "pod_yaw",
			PartTag:       "azimuth_prop",
			Kind:          kinematics.JointContinuousSpin,
			Drive:         kinematics.DriveElectricServo,
			PivotM:        [3]float64{1, 0, 0},
			Axis:          [3]float64{1, 0, 0},
			MinVal:        -1000,
			MaxVal:        1000,
			MaxRatePerSec: 1000,
			MaxTorqueNm:   500,
		},
		{
			ID:            "pod_yaw",
			PartTag:       "azimuth_pod",
			Kind:          kinematics.JointRevolute,
			Drive:         kinematics.DriveElectricServo,
			PivotM:        [3]float64{0, 0, 0},
			Axis:          [3]float64{0, 0, 1},
			MinVal:        -180,
			MaxVal:        180,
			MaxRatePerSec: 180,
			MaxTorqueNm:   1000,
		},
	})
	if err != nil {
		t.Fatalf("NewKinematicRig failed: %v", err)
	}

	// Yaw pod +90 deg around +Z (X -> Y), and spin prop at 15 RPM (= 90 deg/s) for 1s.
	if err := rig.SetCommand("pod_yaw", 90); err != nil {
		t.Fatal(err)
	}
	if err := rig.SetCommand("prop_spin", 15); err != nil {
		t.Fatal(err)
	}

	snap, err := rig.Step(1.0, kinematics.DriveSupply{ElectricReady: true, BusVoltageV: 48})
	if err != nil {
		t.Fatal(err)
	}

	propMat, ok := snap.PartTransforms["azimuth_prop"]
	if !ok {
		t.Fatal("missing azimuth_prop in PartTransforms")
	}

	// Hub at (1, 0, 0) rotates by +90 deg about +Z -> (0, 1, 0).
	hub := propMat.TransformPoint([3]float64{1, 0, 0})
	if !almostEqual(hub[0], 0, 1e-9) || !almostEqual(hub[1], 1, 1e-9) || !almostEqual(hub[2], 0, 1e-9) {
		t.Errorf("transformed hub = %v, want [0, 1, 0]", hub)
	}

	// Blade tip at (1, 0, 1):
	// 1. Spin +90 deg around +X at pivot (1,0,0): (1, 0, 1) -> (1, -1, 0).
	// 2. Yaw +90 deg around +Z at origin: (1, -1, 0) -> (1, 1, 0).
	tip := propMat.TransformPoint([3]float64{1, 0, 1})
	if !almostEqual(tip[0], 1, 1e-9) || !almostEqual(tip[1], 1, 1e-9) || !almostEqual(tip[2], 0, 1e-9) {
		t.Errorf("transformed blade tip = %v, want [1, 1, 0]", tip)
	}
}

func TestKinematicRig_ContinuousSpinPhaseWrapping(t *testing.T) {
	t.Parallel()

	rig := kinematics.DefaultJetKinematicRig()
	// 6000 RPM = 36000 deg/s. MaxRatePerSec = 4500 RPM/s -> after 1s, Current = 4500 RPM.
	// Phase delta = 4500 * 6 * 1.0 = 27000 deg -> mod 360 = 0.
	// Step 0.017s next -> 4500 * 6 * 0.017 = 459 deg -> wraps to 99 deg.
	supply := kinematics.DriveSupply{
		ElectricReady:  true,
		HydPressureBar: 207,
		ShaftRPM:       map[string]float64{"fan_rotor_l": 4500},
	}

	if _, err := rig.Step(1.0, supply); err != nil {
		t.Fatal(err)
	}
	snap, err := rig.Step(0.017, supply)
	if err != nil {
		t.Fatal(err)
	}

	var fan kinematics.JointSnapshot
	for _, j := range snap.Joints {
		if j.ID == "fan_rotor_l" {
			fan = j
			break
		}
	}
	if fan.SpinPhaseDeg < 0 || fan.SpinPhaseDeg >= 360 {
		t.Fatalf("SpinPhaseDeg = %v, expected in [0, 360)", fan.SpinPhaseDeg)
	}
	if !almostEqual(fan.SpinPhaseDeg, 99.0, 1e-6) {
		t.Errorf("SpinPhaseDeg = %v, want 99.0", fan.SpinPhaseDeg)
	}
}

func TestKinematicRig_HydraulicLossFreezesFlapsWhileElectricCanopyMoves(t *testing.T) {
	t.Parallel()

	rig := kinematics.DefaultJetKinematicRig()
	if err := rig.SetCommand("flap_l", 30); err != nil {
		t.Fatal(err)
	}
	if err := rig.SetCommand("canopy", 40); err != nil {
		t.Fatal(err)
	}

	// Hydraulic failure (0 bar) while electrical bus remains healthy.
	snap, err := rig.Step(1.0, kinematics.DriveSupply{
		ElectricReady:  true,
		BusVoltageV:    28.0,
		HydPressureBar: 0.0,
	})
	if err != nil {
		t.Fatal(err)
	}

	flap, _ := rig.Joint("flap_l")
	canopy, _ := rig.Joint("canopy")
	if flap.AngleDeg != 0 || flap.ActuatorActive || flap.HydFlowLPM != 0 {
		t.Errorf("hydraulic flap should freeze on 0 bar: angle=%v active=%v flow=%v", flap.AngleDeg, flap.ActuatorActive, flap.HydFlowLPM)
	}
	if canopy.AngleDeg <= 0 || !canopy.ActuatorActive || canopy.PowerDrawW <= 0 {
		t.Errorf("electric canopy should still move on hyd loss: angle=%v active=%v power=%v", canopy.AngleDeg, canopy.ActuatorActive, canopy.PowerDrawW)
	}
	if snap.TotalPowerW <= 0 || snap.TotalHydFlowLPM != 0 {
		t.Errorf("unexpected aggregate draw: power=%vW hyd=%vLPM", snap.TotalPowerW, snap.TotalHydFlowLPM)
	}
}

func TestKinematicRig_ElectricLossFreezesElectricServos(t *testing.T) {
	t.Parallel()

	rig := kinematics.DefaultMarineKinematicRig()
	if err := rig.SetCommand("azimuth_pod_yaw", 90); err != nil {
		t.Fatal(err)
	}
	if err := rig.SetCommand("rudder_main", 25); err != nil {
		t.Fatal(err)
	}

	// Electrical bus dead while hydraulic pressure is healthy.
	snap, err := rig.Step(1.0, kinematics.DriveSupply{
		ElectricReady:  false,
		HydPressureBar: 180.0,
	})
	if err != nil {
		t.Fatal(err)
	}

	pod, _ := rig.Joint("azimuth_pod_yaw")
	rudder, _ := rig.Joint("rudder_main")
	if pod.AngleDeg != 0 || pod.ActuatorActive || pod.PowerDrawW != 0 {
		t.Errorf("electric azimuth pod should freeze without power: angle=%v active=%v power=%v", pod.AngleDeg, pod.ActuatorActive, pod.PowerDrawW)
	}
	if rudder.AngleDeg <= 0 || !rudder.ActuatorActive || rudder.HydFlowLPM <= 0 {
		t.Errorf("hydraulic rudder should still move with hyd pressure: angle=%v active=%v flow=%v", rudder.AngleDeg, rudder.ActuatorActive, rudder.HydFlowLPM)
	}
	if snap.TotalPowerW != 0 || snap.TotalHydFlowLPM <= 0 {
		t.Errorf("unexpected aggregate draw: power=%vW hyd=%vLPM", snap.TotalPowerW, snap.TotalHydFlowLPM)
	}
}

func TestKinematicRig_HingeMomentSaturationAndValidation(t *testing.T) {
	t.Parallel()

	rig := kinematics.DefaultJetKinematicRig()
	if err := rig.SetCommand("aileron_l", 20); err != nil {
		t.Fatal(err)
	}

	// External aero hinge moment exceeds MaxTorqueNm (1800 Nm).
	_, err := rig.Step(0.5, kinematics.DriveSupply{
		ElectricReady:   true,
		HydPressureBar:  207,
		ExternalLoadsNm: map[string]float64{"aileron_l": 2500},
	})
	if err != nil {
		t.Fatal(err)
	}
	ail, _ := rig.Joint("aileron_l")
	if ail.AngleDeg != 0 || !ail.Saturated {
		t.Errorf("overloaded aileron should stall and report Saturated: angle=%v sat=%v", ail.AngleDeg, ail.Saturated)
	}

	// Negative or NaN timestep rejected.
	if _, err := rig.Step(-0.1, kinematics.DriveSupply{}); !errors.Is(err, kinematics.ErrInvalidTimestep) {
		t.Errorf("expected ErrInvalidTimestep for negative dt, got %v", err)
	}
	if _, err := rig.Step(math.NaN(), kinematics.DriveSupply{}); !errors.Is(err, kinematics.ErrInvalidTimestep) {
		t.Errorf("expected ErrInvalidTimestep for NaN dt, got %v", err)
	}

	// Cycle detection.
	_, err = kinematics.NewKinematicRig("Cyclic", []kinematics.Joint{
		{ID: "a", ParentID: "b", Kind: kinematics.JointRevolute, Drive: kinematics.DriveElectricServo, Axis: [3]float64{0, 0, 1}, MinVal: -10, MaxVal: 10},
		{ID: "b", ParentID: "a", Kind: kinematics.JointRevolute, Drive: kinematics.DriveElectricServo, Axis: [3]float64{0, 0, 1}, MinVal: -10, MaxVal: 10},
	})
	if !errors.Is(err, kinematics.ErrCycleDetected) {
		t.Errorf("expected ErrCycleDetected, got %v", err)
	}

	// Missing parent detection.
	_, err = kinematics.NewKinematicRig("Orphan", []kinematics.Joint{
		{ID: "a", ParentID: "missing", Kind: kinematics.JointRevolute, Drive: kinematics.DriveElectricServo, Axis: [3]float64{0, 0, 1}, MinVal: -10, MaxVal: 10},
	})
	if !errors.Is(err, kinematics.ErrMissingParent) {
		t.Errorf("expected ErrMissingParent, got %v", err)
	}
}
