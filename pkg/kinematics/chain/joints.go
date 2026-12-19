// Package chain provides parametric 3D hinge, prismatic, helical, and
// 2-axis gimbal joint chains with deterministic forward kinematics in canonical
// CAD (+X aft, +Y right, +Z up) coordinates.
package chain

import (
	"errors"
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// JointKind enumerates supported 3D kinematic joint primitives.
type JointKind string

const (
	RevoluteHinge     JointKind = "revolute_hinge"
	PrismaticActuator JointKind = "prismatic_actuator"
	HelicalFold       JointKind = "helical_fold"
	Gimbal2Axis       JointKind = "gimbal_2axis"
)

// Canonical named joint state presets.
const (
	PresetRetracted    = "Retracted"
	PresetIntermediate = "Intermediate"
	PresetDeployed     = "Deployed"
)

// Mat4 is a row-major 4x4 homogeneous rigid-body transform matrix.
type Mat4 [16]float64

// Identity4 returns the 4x4 identity matrix.
func Identity4() Mat4 {
	return Mat4{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

// Mul multiplies two 4x4 homogeneous matrices (m * o).
func (m Mat4) Mul(o Mat4) Mat4 {
	var r Mat4
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			r[i*4+j] = m[i*4+0]*o[0*4+j] +
				m[i*4+1]*o[1*4+j] +
				m[i*4+2]*o[2*4+j] +
				m[i*4+3]*o[3*4+j]
		}
	}
	return r
}

// ApplyPoint transforms a 3D point (homogeneous w = 1).
func (m Mat4) ApplyPoint(p math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: m[0]*p.X + m[1]*p.Y + m[2]*p.Z + m[3],
		Y: m[4]*p.X + m[5]*p.Y + m[6]*p.Z + m[7],
		Z: m[8]*p.X + m[9]*p.Y + m[10]*p.Z + m[11],
	}
}

// ApplyVector transforms a free 3D vector (homogeneous w = 0).
func (m Mat4) ApplyVector(v math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: m[0]*v.X + m[1]*v.Y + m[2]*v.Z,
		Y: m[4]*v.X + m[5]*v.Y + m[6]*v.Z,
		Z: m[8]*v.X + m[9]*v.Y + m[10]*v.Z,
	}
}

// Transform represents a rigid SE(3) transform p' = Rotation * p + Translation.
type Transform struct {
	Rotation    math3d.Mat3 `json:"rotation"`
	Translation math3d.Vec3 `json:"translation"`
}

// IdentityTransform returns the identity rigid transform.
func IdentityTransform() Transform {
	return Transform{
		Rotation:    math3d.Identity3(),
		Translation: math3d.Vec3{},
	}
}

// Compose returns t * child such that Compose(child).ApplyPoint(p) == t.ApplyPoint(child.ApplyPoint(p)).
func (t Transform) Compose(child Transform) Transform {
	return Transform{
		Rotation:    t.Rotation.Mul(child.Rotation),
		Translation: t.Rotation.MulVec(child.Translation).Add(t.Translation),
	}
}

// ApplyPoint transforms a 3D point p' = R*p + d.
func (t Transform) ApplyPoint(p math3d.Vec3) math3d.Vec3 {
	return t.Rotation.MulVec(p).Add(t.Translation)
}

// ApplyVector rotates a free 3D direction/force vector v' = R*v.
func (t Transform) ApplyVector(v math3d.Vec3) math3d.Vec3 {
	return t.Rotation.MulVec(v)
}

// Inverse returns the exact SE(3) rigid inverse R^T, -R^T * d.
func (t Transform) Inverse() Transform {
	rt := t.Rotation.Transpose()
	return Transform{
		Rotation:    rt,
		Translation: rt.MulVec(t.Translation).Neg(),
	}
}

// ToMat4 converts the rigid transform into its 4x4 homogeneous matrix.
func (t Transform) ToMat4() Mat4 {
	r := t.Rotation
	d := t.Translation
	return Mat4{
		r[0], r[1], r[2], d.X,
		r[3], r[4], r[5], d.Y,
		r[6], r[7], r[8], d.Z,
		0, 0, 0, 1,
	}
}

// RotationAboutAxisMatrix builds the exact 3x3 Rodrigues rotation matrix about
// a non-zero axis by angleRad (right-hand rule).
func RotationAboutAxisMatrix(axis math3d.Vec3, angleRad float64) (math3d.Mat3, error) {
	if !axis.IsFinite() || !isFinite(angleRad) {
		return math3d.Mat3{}, errors.New("kinematics: non-finite rotation axis or angle")
	}
	u := axis.Normalized()
	if u.NormSq() < 1e-12 {
		return math3d.Mat3{}, errors.New("kinematics: zero-length rotation axis")
	}
	s, c := math.Sincos(angleRad)
	omc := 1.0 - c
	return math3d.Mat3{
		c + u.X*u.X*omc, u.X*u.Y*omc - u.Z*s, u.X*u.Z*omc + u.Y*s,
		u.Y*u.X*omc + u.Z*s, c + u.Y*u.Y*omc, u.Y*u.Z*omc - u.X*s,
		u.Z*u.X*omc - u.Y*s, u.Z*u.Y*omc + u.X*s, c + u.Z*u.Z*omc,
	}, nil
}

// TransformAboutPivot builds a rigid transform that rotates around pivot by R
// and shifts by extraTranslation: p' = pivot + R*(p - pivot) + extraTranslation.
func TransformAboutPivot(pivot math3d.Vec3, rot math3d.Mat3, extraTranslation math3d.Vec3) Transform {
	return Transform{
		Rotation:    rot,
		Translation: pivot.Sub(rot.MulVec(pivot)).Add(extraTranslation),
	}
}

// Joint defines a configurable 3D kinematic joint in rest-pose CAD coordinates.
// For RevoluteHinge, HelicalFold, and Gimbal2Axis, travel values are in degrees.
// For PrismaticActuator, travel values are in meters.
type Joint struct {
	ID                 string             `json:"id"`
	Name               string             `json:"name"`
	ParentID           string             `json:"parent_id,omitempty"`
	Kind               JointKind          `json:"kind"`
	Origin             math3d.Vec3        `json:"origin"`
	Axis               math3d.Vec3        `json:"axis"`
	SecondaryAxis      math3d.Vec3        `json:"secondary_axis,omitempty"`
	MinTravel          float64            `json:"min_travel"`
	MaxTravel          float64            `json:"max_travel"`
	MinSecondaryTravel float64            `json:"min_secondary_travel,omitempty"`
	MaxSecondaryTravel float64            `json:"max_secondary_travel,omitempty"`
	HelicalPitchMPerDeg float64           `json:"helical_pitch_m_per_deg,omitempty"`
	MaxRatePerSec      float64            `json:"max_rate_per_sec,omitempty"`
	IntermediateFrac   float64            `json:"intermediate_frac,omitempty"`
	Presets            map[string]float64 `json:"presets,omitempty"`
}

// JointValue holds primary (and optional secondary 2-axis gimbal) joint coordinates.
type JointValue struct {
	Primary   float64 `json:"primary"`
	Secondary float64 `json:"secondary,omitempty"`
}

// Validate checks joint geometry, unit axes, and finite travel limits.
func (j Joint) Validate() error {
	if j.ID == "" {
		return errors.New("kinematics: joint ID must not be empty")
	}
	switch j.Kind {
	case RevoluteHinge, PrismaticActuator, HelicalFold, Gimbal2Axis:
	default:
		return fmt.Errorf("kinematics: joint %q has unsupported kind %q", j.ID, j.Kind)
	}
	if !j.Origin.IsFinite() || !j.Axis.IsFinite() {
		return fmt.Errorf("kinematics: joint %q has non-finite origin or axis", j.ID)
	}
	if j.Axis.NormSq() < 1e-12 {
		return fmt.Errorf("kinematics: joint %q axis must be non-zero", j.ID)
	}
	if !isFinite(j.MinTravel) || !isFinite(j.MaxTravel) || j.MinTravel > j.MaxTravel {
		return fmt.Errorf("kinematics: joint %q invalid primary travel bounds [%v, %v]", j.ID, j.MinTravel, j.MaxTravel)
	}
	if !isFinite(j.MaxRatePerSec) || j.MaxRatePerSec < 0 {
		return fmt.Errorf("kinematics: joint %q has invalid MaxRatePerSec %v", j.ID, j.MaxRatePerSec)
	}
	if j.Kind == HelicalFold && !isFinite(j.HelicalPitchMPerDeg) {
		return fmt.Errorf("kinematics: joint %q has non-finite helical pitch", j.ID)
	}
	if j.Kind == Gimbal2Axis {
		if !j.SecondaryAxis.IsFinite() || j.SecondaryAxis.NormSq() < 1e-12 {
			return fmt.Errorf("kinematics: gimbal joint %q requires non-zero secondary axis", j.ID)
		}
		u1 := j.Axis.Normalized()
		u2 := j.SecondaryAxis.Normalized()
		if math.Abs(u1.Dot(u2)) > 0.999 {
			return fmt.Errorf("kinematics: gimbal joint %q axes are nearly collinear", j.ID)
		}
		if !isFinite(j.MinSecondaryTravel) || !isFinite(j.MaxSecondaryTravel) || j.MinSecondaryTravel > j.MaxSecondaryTravel {
			return fmt.Errorf("kinematics: gimbal joint %q invalid secondary travel bounds [%v, %v]", j.ID, j.MinSecondaryTravel, j.MaxSecondaryTravel)
		}
	}
	return nil
}

// ClampValue clamps primary and secondary joint coordinates into [Min, Max].
func (j Joint) ClampValue(v JointValue) JointValue {
	p := clampFinite(v.Primary, j.MinTravel, j.MaxTravel)
	s := 0.0
	if j.Kind == Gimbal2Axis {
		s = clampFinite(v.Secondary, j.MinSecondaryTravel, j.MaxSecondaryTravel)
	}
	return JointValue{Primary: p, Secondary: s}
}

// ValueFromNormalized maps normalized slider u in [0, 1] (and optional v in [0, 1]
// for Gimbal2Axis; pass 0.5 for centered secondary axis) into physical joint travel.
func (j Joint) ValueFromNormalized(u, vSecondary float64) JointValue {
	uc := clampFinite(u, 0, 1)
	vc := clampFinite(vSecondary, 0, 1)
	p := j.MinTravel + uc*(j.MaxTravel-j.MinTravel)
	s := 0.0
	if j.Kind == Gimbal2Axis {
		s = j.MinSecondaryTravel + vc*(j.MaxSecondaryTravel-j.MinSecondaryTravel)
	}
	return JointValue{Primary: p, Secondary: s}
}

// NormalizedFromValue converts physical primary travel back to u in [0, 1].
func (j Joint) NormalizedFromValue(v JointValue) float64 {
	span := j.MaxTravel - j.MinTravel
	if !isFinite(span) || span <= 1e-12 {
		return 0
	}
	return clampFinite((v.Primary-j.MinTravel)/span, 0, 1)
}

// PresetNormalized resolves a named preset ("Retracted"=0, "Intermediate",
// "Deployed"=1, or a custom key in j.Presets) into normalized u in [0, 1].
func (j Joint) PresetNormalized(name string) (float64, error) {
	if j.Presets != nil {
		if u, ok := j.Presets[name]; ok {
			if !isFinite(u) {
				return 0, fmt.Errorf("kinematics: non-finite preset %q on joint %q", name, j.ID)
			}
			return clampFinite(u, 0, 1), nil
		}
	}
	switch name {
	case PresetRetracted:
		return 0.0, nil
	case PresetIntermediate:
		mid := j.IntermediateFrac
		if !isFinite(mid) || mid <= 0 || mid >= 1 {
			mid = 0.5
		}
		return mid, nil
	case PresetDeployed:
		return 1.0, nil
	default:
		return 0, fmt.Errorf("kinematics: unknown preset %q on joint %q", name, j.ID)
	}
}

// PresetValue returns the clamped physical JointValue for a named preset.
func (j Joint) PresetValue(name string) (JointValue, error) {
	u, err := j.PresetNormalized(name)
	if err != nil {
		return JointValue{}, err
	}
	return j.ValueFromNormalized(u, 0.5), nil
}

// StepToward slews current toward target obeying MaxRatePerSec over dtSec > 0
// and clamping both endpoints to [MinTravel, MaxTravel].
func (j Joint) StepToward(current, target JointValue, dtSec float64) (JointValue, error) {
	if !isFinite(current.Primary) || !isFinite(current.Secondary) ||
		!isFinite(target.Primary) || !isFinite(target.Secondary) ||
		!isFinite(dtSec) || dtSec < 0 {
		return JointValue{}, fmt.Errorf("kinematics: non-finite or negative step arguments on joint %q", j.ID)
	}
	cur := j.ClampValue(current)
	tgt := j.ClampValue(target)
	if j.MaxRatePerSec <= 0 || dtSec == 0 {
		if dtSec == 0 && j.MaxRatePerSec > 0 {
			return cur, nil
		}
		return tgt, nil
	}
	maxStep := j.MaxRatePerSec * dtSec
	return JointValue{
		Primary:   slewScalar(cur.Primary, tgt.Primary, maxStep),
		Secondary: slewScalar(cur.Secondary, tgt.Secondary, maxStep),
	}, nil
}

// LocalTransform evaluates the joint's local rigid SE(3) transform in rest-pose coordinates.
func (j Joint) LocalTransform(val JointValue) (Transform, error) {
	if err := j.Validate(); err != nil {
		return Transform{}, err
	}
	if !isFinite(val.Primary) || !isFinite(val.Secondary) {
		return Transform{}, fmt.Errorf("kinematics: non-finite value on joint %q", j.ID)
	}
	cv := j.ClampValue(val)
	u := j.Axis.Normalized()

	switch j.Kind {
	case RevoluteHinge:
		rot, err := RotationAboutAxisMatrix(u, degToRad(cv.Primary))
		if err != nil {
			return Transform{}, err
		}
		return TransformAboutPivot(j.Origin, rot, math3d.Vec3{}), nil

	case PrismaticActuator:
		return Transform{
			Rotation:    math3d.Identity3(),
			Translation: u.Scale(cv.Primary),
		}, nil

	case HelicalFold:
		rot, err := RotationAboutAxisMatrix(u, degToRad(cv.Primary))
		if err != nil {
			return Transform{}, err
		}
		shift := u.Scale(j.HelicalPitchMPerDeg * cv.Primary)
		return TransformAboutPivot(j.Origin, rot, shift), nil

	case Gimbal2Axis:
		r1, err := RotationAboutAxisMatrix(u, degToRad(cv.Primary))
		if err != nil {
			return Transform{}, err
		}
		u2 := j.SecondaryAxis.Normalized()
		r2, err := RotationAboutAxisMatrix(u2, degToRad(cv.Secondary))
		if err != nil {
			return Transform{}, err
		}
		// Outer primary gimbal ring carries inner secondary gimbal axis: R = R1 * R2.
		return TransformAboutPivot(j.Origin, r1.Mul(r2), math3d.Vec3{}), nil

	default:
		return Transform{}, fmt.Errorf("kinematics: unsupported joint kind %q", j.Kind)
	}
}

// JointPose stores the evaluated local and world transforms of a joint in a chain.
type JointPose struct {
	JointID    string     `json:"joint_id"`
	Value      JointValue `json:"value"`
	Normalized float64    `json:"normalized"`
	Local      Transform  `json:"local"`
	World      Transform  `json:"world"`
	WorldMat4  Mat4       `json:"world_mat4"`
}

// KinematicChain represents a validated DAG/tree of parent->child 3D joints.
type KinematicChain struct {
	joints []Joint
	byID   map[string]int
	order  []int // Topological parent-before-child evaluation order
}

// NewKinematicChain validates all joints, parent references, and acyclicity,
// returning a topologically sorted KinematicChain ready for fast evaluation.
func NewKinematicChain(joints []Joint) (*KinematicChain, error) {
	byID := make(map[string]int, len(joints))
	for i, j := range joints {
		if err := j.Validate(); err != nil {
			return nil, err
		}
		if _, dup := byID[j.ID]; dup {
			return nil, fmt.Errorf("kinematics: duplicate joint ID %q", j.ID)
		}
		byID[j.ID] = i
	}
	for _, j := range joints {
		if j.ParentID != "" {
			if _, ok := byID[j.ParentID]; !ok {
				return nil, fmt.Errorf("kinematics: joint %q references missing parent %q", j.ID, j.ParentID)
			}
		}
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make([]int, len(joints))
	order := make([]int, 0, len(joints))

	var visit func(idx int) error
	visit = func(idx int) error {
		switch state[idx] {
		case visiting:
			return fmt.Errorf("kinematics: cycle detected involving joint %q", joints[idx].ID)
		case visited:
			return nil
		}
		state[idx] = visiting
		pid := joints[idx].ParentID
		if pid != "" {
			if err := visit(byID[pid]); err != nil {
				return err
			}
		}
		state[idx] = visited
		order = append(order, idx)
		return nil
	}

	for i := range joints {
		if state[i] == unvisited {
			if err := visit(i); err != nil {
				return nil, err
			}
		}
	}

	copied := make([]Joint, len(joints))
	copy(copied, joints)
	return &KinematicChain{
		joints: copied,
		byID:   byID,
		order:  order,
	}, nil
}

// Joints returns a defensive copy of the chain's joints.
func (c *KinematicChain) Joints() []Joint {
	if c == nil {
		return nil
	}
	out := make([]Joint, len(c.joints))
	copy(out, c.joints)
	return out
}

// JointByID looks up a joint definition by ID.
func (c *KinematicChain) JointByID(id string) (Joint, bool) {
	if c == nil {
		return Joint{}, false
	}
	idx, ok := c.byID[id]
	if !ok {
		return Joint{}, false
	}
	return c.joints[idx], true
}

// Evaluate computes world transforms (both Rotation+Translation and 4x4 Mat4)
// across all joints in parent->child order. Unspecified joints default to clamped 0.
func (c *KinematicChain) Evaluate(values map[string]JointValue) (map[string]JointPose, error) {
	if c == nil {
		return nil, errors.New("kinematics: nil KinematicChain")
	}
	poses := make(map[string]JointPose, len(c.joints))
	for _, idx := range c.order {
		j := c.joints[idx]
		rawVal, ok := values[j.ID]
		if !ok {
			rawVal = JointValue{}
		}
		if !isFinite(rawVal.Primary) || !isFinite(rawVal.Secondary) {
			return nil, fmt.Errorf("kinematics: non-finite joint command for %q", j.ID)
		}
		clamped := j.ClampValue(rawVal)
		local, err := j.LocalTransform(clamped)
		if err != nil {
			return nil, err
		}
		world := local
		if j.ParentID != "" {
			parentPose := poses[j.ParentID]
			world = parentPose.World.Compose(local)
		}
		poses[j.ID] = JointPose{
			JointID:    j.ID,
			Value:      clamped,
			Normalized: j.NormalizedFromValue(clamped),
			Local:      local,
			World:      world,
			WorldMat4:  world.ToMat4(),
		}
	}
	return poses, nil
}

// EvaluateNormalized interpolates every joint from normalized u in [0, 1] per joint
// (defaulting missing entries to defaultU) and returns the full world pose map.
func (c *KinematicChain) EvaluateNormalized(normU map[string]float64, defaultU float64) (map[string]JointPose, error) {
	if c == nil {
		return nil, errors.New("kinematics: nil KinematicChain")
	}
	if !isFinite(defaultU) {
		return nil, errors.New("kinematics: non-finite defaultU")
	}
	vals := make(map[string]JointValue, len(c.joints))
	for _, j := range c.joints {
		u := defaultU
		if normU != nil {
			if v, ok := normU[j.ID]; ok {
				if !isFinite(v) {
					return nil, fmt.Errorf("kinematics: non-finite normalized value for %q", j.ID)
				}
				u = v
			}
		}
		vals[j.ID] = j.ValueFromNormalized(u, 0.5)
	}
	return c.Evaluate(vals)
}

// EvaluatePreset evaluates the entire kinematic chain at a named preset
// ("Retracted", "Intermediate", "Deployed", or custom preset name).
func (c *KinematicChain) EvaluatePreset(presetName string) (map[string]JointPose, error) {
	if c == nil {
		return nil, errors.New("kinematics: nil KinematicChain")
	}
	vals := make(map[string]JointValue, len(c.joints))
	for _, j := range c.joints {
		v, err := j.PresetValue(presetName)
		if err != nil {
			return nil, err
		}
		vals[j.ID] = v
	}
	return c.Evaluate(vals)
}

func degToRad(d float64) float64 { return d * (math.Pi / 180.0) }
func radToDeg(r float64) float64 { return r * (180.0 / math.Pi) }

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clampFinite(v, lo, hi float64) float64 {
	if !isFinite(v) {
		return lo
	}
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

func slewScalar(cur, tgt, maxStep float64) float64 {
	diff := tgt - cur
	if math.Abs(diff) <= maxStep {
		return tgt
	}
	if diff > 0 {
		return cur + maxStep
	}
	return cur - maxStep
}
