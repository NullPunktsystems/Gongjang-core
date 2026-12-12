// Package kinematics provides a vehicle-agnostic articulated joint, actuator,
// and rotating-part simulation engine that computes exact hierarchical 4x4
// world transform matrices for 3D scene meshes.
package kinematics

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// JointKind classifies the kinematic degree of freedom of an articulated part.
type JointKind string

const (
	JointRevolute       JointKind = "revolute"        // Hinge, control surface, canopy, rudder, gear door
	JointPrismatic      JointKind = "prismatic"       // Telescopic strut, linear actuator, trim piston, ram
	JointContinuousSpin JointKind = "continuous_spin" // Turbine fan rotor, propeller, azimuth prop, radar
)

// DriveKind classifies the physical power source driving a joint.
type DriveKind string

const (
	DriveElectricServo DriveKind = "electric_servo" // Requires electrical power, draws watts proportional to load/speed
	DriveHydraulic     DriveKind = "hydraulic"      // Requires hydraulic pressure >= MinHydPressureBar, draws flow LPM
	DriveShaft         DriveKind = "shaft"          // Driven mechanically by engine/motor shaft RPM
)

// Mat4 is a row-major 4x4 double-precision homogeneous transform matrix:
// element (row, col) is stored at M[row*4+col].
type Mat4 [16]float64

// IdentityMat4 returns the 4x4 identity matrix.
func IdentityMat4() Mat4 {
	return Mat4{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

// TranslationMat4 returns a pure translation matrix by t meters.
func TranslationMat4(t [3]float64) Mat4 {
	return Mat4{
		1, 0, 0, t[0],
		0, 1, 0, t[1],
		0, 0, 1, t[2],
		0, 0, 0, 1,
	}
}

// RotationAroundPivotMat4 constructs T(pivot) * R(axis, angleRad) * T(-pivot),
// rotating CAD points around pivot about the normalized axis by angleRad.
// At angleRad == 0, it returns IdentityMat4().
func RotationAroundPivotMat4(pivot, axis [3]float64, angleRad float64) Mat4 {
	if angleRad == 0 || !isFinite(angleRad) {
		return IdentityMat4()
	}
	u := math3d.Vec3{X: axis[0], Y: axis[1], Z: axis[2]}.Normalized()
	if u.NormSq() == 0 {
		return IdentityMat4()
	}
	r := math3d.FromAxisAngle(u, angleRad).ToMat3()
	p := math3d.Vec3{X: pivot[0], Y: pivot[1], Z: pivot[2]}
	rp := r.MulVec(p)
	tx := p.X - rp.X
	ty := p.Y - rp.Y
	tz := p.Z - rp.Z

	return Mat4{
		r[0], r[1], r[2], tx,
		r[3], r[4], r[5], ty,
		r[6], r[7], r[8], tz,
		0, 0, 0, 1,
	}
}

// Mul returns the matrix product m * o.
func (m Mat4) Mul(o Mat4) Mat4 {
	var out Mat4
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			out[r*4+c] =
				m[r*4+0]*o[0*4+c] +
					m[r*4+1]*o[1*4+c] +
					m[r*4+2]*o[2*4+c] +
					m[r*4+3]*o[3*4+c]
		}
	}
	return out
}

// TransformPoint applies the 4x4 affine transform to a 3D point p.
func (m Mat4) TransformPoint(p [3]float64) [3]float64 {
	return [3]float64{
		m[0]*p[0] + m[1]*p[1] + m[2]*p[2] + m[3],
		m[4]*p[0] + m[5]*p[1] + m[6]*p[2] + m[7],
		m[8]*p[0] + m[9]*p[1] + m[10]*p[2] + m[11],
	}
}

// ColumnMajor32 returns the matrix transposed to column-major float32 layout
// ready for direct Vulkan/GLSL uniform upload.
func (m Mat4) ColumnMajor32() [16]float32 {
	var out [16]float32
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			out[c*4+r] = float32(m[r*4+c])
		}
	}
	return out
}

// Joint defines a single articulated mechanism, actuator, or spinning rotor in
// a hierarchical vehicle kinematic tree.
type Joint struct {
	ID                string     `json:"id"`
	ParentID          string     `json:"parent_id,omitempty"`
	PartTag           string     `json:"part_tag"`
	Kind              JointKind  `json:"kind"`
	Drive             DriveKind  `json:"drive"`
	PivotM            [3]float64 `json:"pivot_m"`
	Axis              [3]float64 `json:"axis"`
	MinVal            float64    `json:"min_val"`
	MaxVal            float64    `json:"max_val"`
	MaxRatePerSec     float64    `json:"max_rate_per_sec"`
	MaxTorqueNm       float64    `json:"max_torque_nm"`
	MinHydPressureBar float64    `json:"min_hyd_pressure_bar,omitempty"`
	NominalFlowLPM    float64    `json:"nominal_flow_lpm,omitempty"`
	NoLoadPowerW      float64    `json:"no_load_power_w,omitempty"`
	PeakPowerW        float64    `json:"peak_power_w,omitempty"`

	// Live simulation state (updated by KinematicRig.Step).
	Commanded      float64 `json:"commanded"`
	Current        float64 `json:"current"`
	Velocity       float64 `json:"velocity"`
	AngleDeg       float64 `json:"angle_deg"`
	DisplacementM  float64 `json:"displacement_m"`
	SpinPhaseDeg   float64 `json:"spin_phase_deg"`
	PowerDrawW     float64 `json:"power_draw_w"`
	HydFlowLPM     float64 `json:"hyd_flow_lpm"`
	ExternalLoadNm float64 `json:"external_load_nm"`
	Jammed         bool    `json:"jammed"`
	Saturated      bool    `json:"saturated"`
	ActuatorActive bool    `json:"actuator_active"`
}

// LocalTransform computes the joint's local 4x4 transform matrix from its
// current state.
func (j Joint) LocalTransform() Mat4 {
	switch j.Kind {
	case JointRevolute:
		return RotationAroundPivotMat4(j.PivotM, j.Axis, j.AngleDeg*(math.Pi/180.0))
	case JointContinuousSpin:
		return RotationAroundPivotMat4(j.PivotM, j.Axis, j.SpinPhaseDeg*(math.Pi/180.0))
	case JointPrismatic:
		u := math3d.Vec3{X: j.Axis[0], Y: j.Axis[1], Z: j.Axis[2]}.Normalized()
		return TranslationMat4([3]float64{
			u.X * j.DisplacementM,
			u.Y * j.DisplacementM,
			u.Z * j.DisplacementM,
		})
	default:
		return IdentityMat4()
	}
}

// DriveSupply provides the electrical, hydraulic, shaft-speed, and external
// hinge-moment boundary conditions for a KinematicRig.Step call.
type DriveSupply struct {
	ElectricReady   bool               `json:"electric_ready"`
	BusVoltageV     float64            `json:"bus_voltage_v"`
	HydPressureBar  float64            `json:"hyd_pressure_bar"`
	DefaultShaftRPM float64            `json:"default_shaft_rpm,omitempty"`
	ShaftRPM        map[string]float64 `json:"shaft_rpm,omitempty"`
	ExternalLoadsNm map[string]float64 `json:"external_loads_nm,omitempty"`
}

// JointSnapshot holds the solved state and transforms for one joint after Step.
type JointSnapshot struct {
	ID             string    `json:"id"`
	ParentID       string    `json:"parent_id,omitempty"`
	PartTag        string    `json:"part_tag"`
	Kind           JointKind `json:"kind"`
	Drive          DriveKind `json:"drive"`
	Commanded      float64   `json:"commanded"`
	Current        float64   `json:"current"`
	Velocity       float64   `json:"velocity"`
	AngleDeg       float64   `json:"angle_deg"`
	DisplacementM  float64   `json:"displacement_m"`
	SpinPhaseDeg   float64   `json:"spin_phase_deg"`
	PowerDrawW     float64   `json:"power_draw_w"`
	HydFlowLPM     float64   `json:"hyd_flow_lpm"`
	ActuatorActive bool      `json:"actuator_active"`
	Jammed         bool      `json:"jammed"`
	Saturated      bool      `json:"saturated"`
	LocalMatrix    Mat4      `json:"local_matrix"`
	WorldMatrix    Mat4      `json:"world_matrix"`
}

// KinematicSnapshot holds the complete solved kinematic frame, aggregate power
// and hydraulic flow demand, and O(1) transform lookup maps by Joint ID and
// 3D scene PartTag.
type KinematicSnapshot struct {
	RigName         string          `json:"rig_name"`
	SimTimeSec      float64         `json:"sim_time_sec"`
	TotalPowerW     float64         `json:"total_power_w"`
	TotalHydFlowLPM float64         `json:"total_hyd_flow_lpm"`
	Joints          []JointSnapshot `json:"joints"`
	WorldTransforms map[string]Mat4 `json:"world_transforms"`
	PartTransforms  map[string]Mat4 `json:"part_transforms"`
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFiniteVec3(v [3]float64) bool {
	return isFinite(v[0]) && isFinite(v[1]) && isFinite(v[2])
}

func clamp(v, lo, hi float64) float64 {
	if lo > hi {
		lo, hi = hi, lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func wrapDeg360(deg float64) float64 {
	if !isFinite(deg) {
		return 0
	}
	w := math.Mod(deg, 360.0)
	if w < 0 {
		w += 360.0
	}
	return w
}
