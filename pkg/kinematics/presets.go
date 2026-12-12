package kinematics

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// VehicleEnvelope provides a domain-agnostic bounding description of a vehicle
// body and lifting/control span for synthesizing a default articulated RigState.
type VehicleEnvelope struct {
	BodyID       string  `json:"body_id"`
	XMin         float64 `json:"x_min"`
	XMax         float64 `json:"x_max"`
	MaxWidth     float64 `json:"max_width"`
	MaxHeight    float64 `json:"max_height"`
	HalfSpan     float64 `json:"half_span"`
	HighAgility  bool    `json:"high_agility"`
	HasTVC       bool    `json:"has_tvc"`
	HasPropeller bool    `json:"has_propeller"`
}

// DefaultRigForEnvelope synthesizes a realistic, properly proportioned
// MovingPart RigState for any vehicle envelope (aircraft, UAV, or demonstrator).
func DefaultRigForEnvelope(env VehicleEnvelope) *RigState {
	rig := NewRigState()
	bodyID := env.BodyID
	if bodyID == "" {
		bodyID = "body"
	}
	xMin := env.XMin
	xMax := env.XMax
	if !isFinite(xMin) || !isFinite(xMax) || xMax <= xMin+0.5 {
		xMin, xMax = 0.0, 12.0
	}
	length := xMax - xMin
	maxW := env.MaxWidth
	if !isFinite(maxW) || maxW <= 0.2 {
		maxW = 1.4
	}
	maxH := env.MaxHeight
	if !isFinite(maxH) || maxH <= 0.2 {
		maxH = 1.2
	}
	halfSpan := env.HalfSpan
	if !isFinite(halfSpan) || halfSpan <= 0.5 {
		halfSpan = 5.0
	}

	aileronKind := KindAileron
	aileronName := "Ailerons"
	if env.HighAgility {
		aileronKind = KindFlaperon
		aileronName = "Flaperons"
	}
	rig.AddPart(MovingPart{
		ID:            "main_wing_aileron",
		Name:          aileronName,
		Kind:          aileronKind,
		ParentCompID:  "main_wing",
		HingeOrigin:   math3d.Vec3{X: xMin + 0.58*length, Y: 0.58 * halfSpan, Z: 0},
		HingeAxis:     math3d.Vec3{Y: 1},
		SpanStartFrac: 0.58,
		SpanEndFrac:   0.94,
		ChordFrac:     0.25,
		MinAngleDeg:   -22,
		MaxAngleDeg:   22,
		RateDegPerSec: 60,
		Symmetric:     true,
		AntiSym:       true,
		Dimensions:    [3]float64{0.36 * halfSpan, 0.45, 0.04},
	})

	rig.AddPart(MovingPart{
		ID:            "main_wing_flap",
		Name:          "Trailing-Edge Flaps",
		Kind:          KindFlap,
		ParentCompID:  "main_wing",
		HingeOrigin:   math3d.Vec3{X: xMin + 0.56*length, Y: 0.16 * halfSpan, Z: 0},
		HingeAxis:     math3d.Vec3{Y: 1},
		SpanStartFrac: 0.16,
		SpanEndFrac:   0.54,
		ChordFrac:     0.28,
		MinAngleDeg:   0,
		MaxAngleDeg:   40,
		RateDegPerSec: 15,
		Symmetric:     true,
		Dimensions:    [3]float64{0.38 * halfSpan, 0.55, 0.04},
	})

	rig.AddPart(MovingPart{
		ID:            "hstab_elevator",
		Name:          "Elevators",
		Kind:          KindElevator,
		ParentCompID:  "hstab",
		HingeOrigin:   math3d.Vec3{X: xMin + 0.88*length, Y: 0.12 * halfSpan, Z: 0},
		HingeAxis:     math3d.Vec3{Y: 1},
		SpanStartFrac: 0.08,
		SpanEndFrac:   0.95,
		ChordFrac:     0.35,
		MinAngleDeg:   -25,
		MaxAngleDeg:   25,
		RateDegPerSec: 60,
		Symmetric:     true,
		Dimensions:    [3]float64{0.35 * halfSpan, 0.40, 0.04},
	})

	rig.AddPart(MovingPart{
		ID:            "vstab_rudder",
		Name:          "Rudder",
		Kind:          KindRudder,
		ParentCompID:  "vstab",
		HingeOrigin:   math3d.Vec3{X: xMin + 0.90*length, Y: 0, Z: 0.5 * maxH},
		HingeAxis:     math3d.Vec3{Z: 1},
		SpanStartFrac: 0.08,
		SpanEndFrac:   0.94,
		ChordFrac:     0.35,
		MinAngleDeg:   -28,
		MaxAngleDeg:   28,
		RateDegPerSec: 55,
		Dimensions:    [3]float64{0.25 * halfSpan, 0.45, 0.04},
	})

	strutLen := clamp(0.085*length, 0.55, 3.2)
	noseWheelR := clamp(0.22*strutLen, 0.14, 0.65)
	mainWheelR := clamp(0.27*strutLen, 0.18, 0.80)
	bellyZ := -0.5 * maxH
	spineZ := 0.5 * maxH

	rig.AddPart(MovingPart{
		ID:            "nose_gear",
		Name:          "Nose Landing Gear",
		Kind:          KindLandingGear,
		ParentCompID:  bodyID,
		HingeOrigin:   math3d.Vec3{X: xMin + 0.17*length, Y: 0, Z: bellyZ + 0.04},
		HingeAxis:     math3d.Vec3{Y: 1},
		MinAngleDeg:   0,
		MaxAngleDeg:   90,
		RateDegPerSec: 18,
		Dimensions:    [3]float64{strutLen, noseWheelR, clamp(0.65*noseWheelR, 0.08, 0.45)},
	})

	rig.AddPart(MovingPart{
		ID:            "main_gear",
		Name:          "Main Landing Gear",
		Kind:          KindLandingGear,
		ParentCompID:  bodyID,
		HingeOrigin:   math3d.Vec3{X: xMin + 0.57*length, Y: math.Max(0.55*maxW, 0.14*halfSpan), Z: bellyZ + 0.04},
		HingeAxis:     math3d.Vec3{X: 1},
		MinAngleDeg:   0,
		MaxAngleDeg:   90,
		RateDegPerSec: 15,
		Symmetric:     true,
		Dimensions:    [3]float64{strutLen, mainWheelR, clamp(0.75*mainWheelR, 0.10, 0.55)},
	})

	canopyLen := clamp(0.18*length, 1.4, 4.2)
	canopyW := clamp(0.62*maxW, 0.70, 2.2)
	rig.AddPart(MovingPart{
		ID:            "canopy",
		Name:          "Cockpit Canopy",
		Kind:          KindCanopy,
		ParentCompID:  bodyID,
		HingeOrigin:   math3d.Vec3{X: xMin + 0.21*length + canopyLen, Y: 0, Z: spineZ - 0.02},
		HingeAxis:     math3d.Vec3{Y: 1},
		MinAngleDeg:   0,
		MaxAngleDeg:   48,
		RateDegPerSec: 16,
		Dimensions:    [3]float64{canopyLen, canopyW, clamp(0.48*canopyW, 0.35, 1.1)},
	})

	if env.HighAgility {
		rig.AddPart(MovingPart{
			ID:            "speedbrake",
			Name:          "Dorsal Speedbrake",
			Kind:          KindSpeedbrake,
			ParentCompID:  bodyID,
			HingeOrigin:   math3d.Vec3{X: xMin + 0.68*length, Y: 0, Z: spineZ + 0.01},
			HingeAxis:     math3d.Vec3{Y: 1},
			MinAngleDeg:   0,
			MaxAngleDeg:   55,
			RateDegPerSec: 45,
			Dimensions:    [3]float64{clamp(0.11*length, 0.9, 2.2), clamp(0.40*maxW, 0.45, 1.3), 0.05},
		})
	}

	if env.HasTVC {
		nozzleW := clamp(0.55*maxW, 0.55, 1.25)
		rig.AddPart(MovingPart{
			ID:            "tvc_nozzle",
			Name:          "2D/3D TVC Nozzle Petals",
			Kind:          KindTVCNozzle,
			ParentCompID:  bodyID,
			HingeOrigin:   math3d.Vec3{X: xMax, Y: 0, Z: 0},
			HingeAxis:     math3d.Vec3{Y: 1},
			MinAngleDeg:   -20,
			MaxAngleDeg:   20,
			RateDegPerSec: 60,
			Dimensions:    [3]float64{clamp(0.95*nozzleW, 0.65, 1.35), nozzleW, 0.06},
		})
	}

	if env.HasPropeller {
		propR := clamp(0.11*length, 0.65, 2.1)
		rig.AddPart(MovingPart{
			ID:            "prop_rotor",
			Name:          "Propeller / Rotor",
			Kind:          KindPropRotor,
			ParentCompID:  bodyID,
			HingeOrigin:   math3d.Vec3{X: xMin - 0.08, Y: 0, Z: 0},
			HingeAxis:     math3d.Vec3{X: 1},
			MinAngleDeg:   0,
			MaxAngleDeg:   360,
			RateDegPerSec: 1800,
			Dimensions:    [3]float64{propR, 0.14 * propR, 3},
		})
	}

	return rig
}

// DefaultAutomotiveKinematicRig builds a performance automotive articulated rig
// (for Camber) with hierarchical front steering knuckles -> spinning wheels,
// telescopic coilover struts, rear driven wheels, and an active DRS rear wing.
func DefaultAutomotiveKinematicRig() *KinematicRig {
	joints := []Joint{
		{
			ID: "susp_fl", PartTag: "strut_fl", Kind: JointPrismatic, Drive: DriveHydraulic,
			PivotM: [3]float64{1.35, -0.82, 0.35}, Axis: [3]float64{0, 0, 1},
			MinVal: -0.08, MaxVal: 0.08, MaxRatePerSec: 0.8, MaxTorqueNm: 12000, MinHydPressureBar: 80, NominalFlowLPM: 3.0,
		},
		{
			ID: "steer_fl", ParentID: "susp_fl", PartTag: "knuckle_fl", Kind: JointRevolute, Drive: DriveElectricServo,
			PivotM: [3]float64{1.35, -0.82, 0.35}, Axis: [3]float64{0, 0, 1},
			MinVal: -36, MaxVal: 36, MaxRatePerSec: 120, MaxTorqueNm: 450, NoLoadPowerW: 15, PeakPowerW: 420,
		},
		{
			ID: "wheel_fl", ParentID: "steer_fl", PartTag: "wheel_fl", Kind: JointContinuousSpin, Drive: DriveShaft,
			PivotM: [3]float64{1.35, -0.82, 0.35}, Axis: [3]float64{0, 1, 0},
			MinVal: -2600, MaxVal: 2600, MaxRatePerSec: 1800, MaxTorqueNm: 1200,
		},
		{
			ID: "susp_fr", PartTag: "strut_fr", Kind: JointPrismatic, Drive: DriveHydraulic,
			PivotM: [3]float64{1.35, 0.82, 0.35}, Axis: [3]float64{0, 0, 1},
			MinVal: -0.08, MaxVal: 0.08, MaxRatePerSec: 0.8, MaxTorqueNm: 12000, MinHydPressureBar: 80, NominalFlowLPM: 3.0,
		},
		{
			ID: "steer_fr", ParentID: "susp_fr", PartTag: "knuckle_fr", Kind: JointRevolute, Drive: DriveElectricServo,
			PivotM: [3]float64{1.35, 0.82, 0.35}, Axis: [3]float64{0, 0, 1},
			MinVal: -36, MaxVal: 36, MaxRatePerSec: 120, MaxTorqueNm: 450, NoLoadPowerW: 15, PeakPowerW: 420,
		},
		{
			ID: "wheel_fr", ParentID: "steer_fr", PartTag: "wheel_fr", Kind: JointContinuousSpin, Drive: DriveShaft,
			PivotM: [3]float64{1.35, 0.82, 0.35}, Axis: [3]float64{0, 1, 0},
			MinVal: -2600, MaxVal: 2600, MaxRatePerSec: 1800, MaxTorqueNm: 1200,
		},
		{
			ID: "wheel_rl", PartTag: "wheel_rl", Kind: JointContinuousSpin, Drive: DriveShaft,
			PivotM: [3]float64{-1.35, -0.85, 0.35}, Axis: [3]float64{0, 1, 0},
			MinVal: -2600, MaxVal: 2600, MaxRatePerSec: 1800, MaxTorqueNm: 2400,
		},
		{
			ID: "wheel_rr", PartTag: "wheel_rr", Kind: JointContinuousSpin, Drive: DriveShaft,
			PivotM: [3]float64{-1.35, 0.85, 0.35}, Axis: [3]float64{0, 1, 0},
			MinVal: -2600, MaxVal: 2600, MaxRatePerSec: 1800, MaxTorqueNm: 2400,
		},
		{
			ID: "active_rear_wing", PartTag: "rear_wing_drs", Kind: JointRevolute, Drive: DriveElectricServo,
			PivotM: [3]float64{-2.10, 0.0, 1.05}, Axis: [3]float64{0, 1, 0},
			MinVal: 0, MaxVal: 45, MaxRatePerSec: 90, MaxTorqueNm: 380, NoLoadPowerW: 10, PeakPowerW: 260,
		},
	}

	rig, err := NewKinematicRig("Automotive Kinematic Rig", joints)
	if err != nil {
		panic(fmt.Sprintf("kinematics: invalid DefaultAutomotiveKinematicRig preset: %v", err))
	}
	return rig
}
