package mechatronics

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// JointKind classifies a mechanical connection or actuated moving mechanism.
type JointKind string

const (
	JointFixedBolt       JointKind = "fixed_bolt"
	JointRevoluteMotor   JointKind = "revolute_motor"   // Brushless motor / prop / EDF shaft
	JointHingeActuator   JointKind = "hinge_actuator"   // Flap/aileron/door servo or EHA
	JointPrismaticLinear JointKind = "prismatic_linear" // Linear retract actuator / piston
	JointGimbal2Axis     JointKind = "gimbal_2axis"     // 2-axis stabilized turret / TVC
)

// KinematicJoint defines a physical mate point, axis, travel limits, and
// electromechanical actuator/motor dynamics shared across CAD, 6-DOF, and PCB co-sim.
type KinematicJoint struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	Kind           JointKind   `json:"kind"`
	ParentID       string      `json:"parent_id"`
	ChildID        string      `json:"child_id"`
	OriginCAD      math3d.Vec3 `json:"origin_cad"`
	AxisCAD        math3d.Vec3 `json:"axis_cad"`
	MinLimit       float64     `json:"min_limit"`        // deg (hinge) or m (prismatic)
	MaxLimit       float64     `json:"max_limit"`        // deg (hinge) or m (prismatic)
	MaxSlewRate    float64     `json:"max_slew_rate"`    // deg/s, m/s, or RPM/s
	MaxRPM         float64     `json:"max_rpm"`          // For JointRevoluteMotor
	StallTorqueNm  float64     `json:"stall_torque_nm"`  // Peak torque or linear force (N)
	NominalVoltV   float64     `json:"nominal_volt_v"`   // Bus supply voltage (e.g. 22.2V / 28V / 270V)
	NoLoadCurrentA float64     `json:"no_load_current_a"`
	PeakCurrentA   float64     `json:"peak_current_a"`
	MassKg         float64     `json:"mass_kg"`
	BusChannel     string      `json:"bus_channel,omitempty"` // Logical board pin e.g. "PWM_1" or "CAN_ESC_1"

	// Live simulation state (mutated by Step)
	Position   float64 `json:"position"`    // Current deg, m, or rad
	Velocity   float64 `json:"velocity"`    // Current deg/s, m/s, or RPM
	CurrentA   float64 `json:"current_a"`   // Live electrical current draw (A)
	PowerW     float64 `json:"power_w"`     // Live electrical power draw (W)
	Saturated  bool    `json:"saturated"`   // True when hitting travel limit or torque limit
}

// Step advances the joint's electromechanical state by dt seconds toward cmd
// under external loadTorqueNm, enforcing slew-rate, travel limits, and realistic
// electrical current/power draw for live .np-board co-simulation.
func (j *KinematicJoint) Step(dt, cmd, loadTorqueNm float64) {
	if dt <= 0 || math.IsNaN(dt) || math.IsInf(dt, 0) {
		return
	}
	if j.NominalVoltV <= 0 {
		j.NominalVoltV = 28.0
	}

	switch j.Kind {
	case JointFixedBolt:
		j.Position = 0
		j.Velocity = 0
		j.CurrentA = 0
		j.PowerW = 0
		j.Saturated = false

	case JointRevoluteMotor:
		// cmd is throttle in [0..1] (or [-1..1] for reversible motors).
		targetRPM := clampFloat(cmd, -1.0, 1.0) * math.Max(j.MaxRPM, 1000.0)
		maxAccel := math.Max(j.MaxSlewRate, 4000.0) // RPM/s
		delta := clampFloat(targetRPM-j.Velocity, -maxAccel*dt, maxAccel*dt)
		j.Velocity += delta
		j.Position += (j.Velocity * 6.0) * dt // deg/s = RPM * 6
		j.Position = math.Mod(j.Position, 360.0)

		loadFrac := clampFloat(math.Abs(loadTorqueNm)/math.Max(j.StallTorqueNm, 0.1), 0, 1.2)
		spdFrac := math.Abs(j.Velocity) / math.Max(j.MaxRPM, 1.0)
		j.CurrentA = j.NoLoadCurrentA + (j.PeakCurrentA-j.NoLoadCurrentA)*clampFloat(0.25*spdFrac+0.75*loadFrac, 0, 1.15)
		j.PowerW = j.CurrentA * j.NominalVoltV
		j.Saturated = loadFrac >= 1.0

	default: // JointHingeActuator, JointPrismaticLinear, JointGimbal2Axis
		target := clampFloat(cmd, j.MinLimit, j.MaxLimit)
		j.Saturated = cmd < j.MinLimit || cmd > j.MaxLimit
		maxRate := math.Max(j.MaxSlewRate, 1.0)
		err := target - j.Position
		step := clampFloat(err, -maxRate*dt, maxRate*dt)
		j.Velocity = step / dt
		j.Position = clampFloat(j.Position+step, j.MinLimit, j.MaxLimit)

		rateFrac := math.Abs(j.Velocity) / maxRate
		loadFrac := clampFloat(math.Abs(loadTorqueNm)/math.Max(j.StallTorqueNm, 0.1), 0, 1.2)
		if loadFrac >= 1.0 {
			j.Saturated = true
		}
		j.CurrentA = j.NoLoadCurrentA + (j.PeakCurrentA-j.NoLoadCurrentA)*clampFloat(0.35*rateFrac+0.65*loadFrac, 0, 1.2)
		j.PowerW = j.CurrentA * j.NominalVoltV
	}
}

//syubil:requires finite(lo) && finite(hi) && lo <= hi
//syubil:ensures finite(result) && result >= lo && result <= hi
//syubil:no_nan
func clampFloat(x, lo, hi float64) float64 {
	if math.IsNaN(x) {
		return lo
	}
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}
