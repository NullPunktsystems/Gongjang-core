package kinematics

import (
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

const (
	deg2Rad = math.Pi / 180.0
	rad2Deg = 180.0 / math.Pi
)

// PartKind identifies the kinematic category of a MovingPart.
type PartKind string

const (
	KindAileron        PartKind = "aileron"
	KindElevator       PartKind = "elevator"
	KindElevon         PartKind = "elevon"
	KindFlaperon       PartKind = "flaperon"
	KindRudder         PartKind = "rudder"
	KindFlap           PartKind = "flap"
	KindSlat           PartKind = "slat"
	KindSpeedbrake     PartKind = "speedbrake"
	KindLandingGear    PartKind = "landing_gear"
	KindWeaponsBayDoor PartKind = "weapons_bay_door"
	KindCanopy         PartKind = "canopy"
	KindTVCNozzle      PartKind = "tvc_nozzle"
	KindSwingWing      PartKind = "swing_wing"
	KindPropRotor      PartKind = "prop_rotor"
)

// AllPartKinds returns all 14 canonical moving-part kinds in deterministic order.
func AllPartKinds() []PartKind {
	return []PartKind{
		KindAileron,
		KindElevator,
		KindElevon,
		KindFlaperon,
		KindRudder,
		KindFlap,
		KindSlat,
		KindSpeedbrake,
		KindLandingGear,
		KindWeaponsBayDoor,
		KindCanopy,
		KindTVCNozzle,
		KindSwingWing,
		KindPropRotor,
	}
}

// IsBidirectional returns true for control surfaces and nozzles whose travel
// spans negative to positive angles (e.g. [-25, +25] deg).
func (k PartKind) IsBidirectional() bool {
	switch k {
	case KindAileron, KindElevator, KindElevon, KindFlaperon, KindRudder, KindTVCNozzle:
		return true
	default:
		return false
	}
}

// DefaultRole returns the canonical render/material role tag for a PartKind.
func (k PartKind) DefaultRole() string {
	switch k {
	case KindLandingGear:
		return "landing_gear"
	case KindWeaponsBayDoor:
		return "bay_door"
	case KindCanopy:
		return "canopy"
	case KindTVCNozzle:
		return "nozzle"
	case KindPropRotor:
		return "rotor"
	default:
		return "control_surface"
	}
}

// MovingPart defines a single articulated mechanism or control surface in CAD
// coordinates (+X aft, +Y right, +Z up, SI meters).
type MovingPart struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Kind          PartKind    `json:"kind"`
	ParentCompID  string      `json:"parent_comp_id"`
	HingeOrigin   math3d.Vec3 `json:"hinge_origin"`
	HingeAxis     math3d.Vec3 `json:"hinge_axis"`
	SpanStartFrac float64     `json:"span_start_frac"`
	SpanEndFrac   float64     `json:"span_end_frac"`
	ChordFrac     float64     `json:"chord_frac"`
	MinAngleDeg   float64     `json:"min_angle_deg"`
	MaxAngleDeg   float64     `json:"max_angle_deg"`
	DefaultDeg    float64     `json:"default_deg"`
	RateDegPerSec float64     `json:"rate_deg_per_sec"`
	Symmetric     bool        `json:"symmetric"`
	AntiSym       bool        `json:"anti_sym,omitempty"`
	Travel01      float64     `json:"travel_01"`
	Dimensions    [3]float64  `json:"dimensions"`
}

// ClampAngle clamps angleDeg to [MinAngleDeg, MaxAngleDeg].
func (p MovingPart) ClampAngle(angleDeg float64) float64 {
	if !isFinite(angleDeg) {
		return p.DefaultDeg
	}
	return clamp(angleDeg, p.MinAngleDeg, p.MaxAngleDeg)
}

// AngleFromTravel01 converts normalized travel ([0..1] for deployable parts or
// [-1..1] for bidirectional surfaces) into degrees within [MinAngleDeg, MaxAngleDeg].
func (p MovingPart) AngleFromTravel01(t float64) float64 {
	if !isFinite(t) {
		return p.DefaultDeg
	}
	if p.Kind.IsBidirectional() || (p.MinAngleDeg < 0 && p.MaxAngleDeg > 0) {
		t = clamp(t, -1, 1)
		if t >= 0 {
			return t * p.MaxAngleDeg
		}
		return -t * p.MinAngleDeg
	}
	t = clamp(t, 0, 1)
	return p.MinAngleDeg + t*(p.MaxAngleDeg-p.MinAngleDeg)
}

// Travel01FromAngle converts an angle in degrees into normalized travel ([0..1] or [-1..1]).
func (p MovingPart) Travel01FromAngle(angleDeg float64) float64 {
	a := p.ClampAngle(angleDeg)
	if p.Kind.IsBidirectional() || (p.MinAngleDeg < 0 && p.MaxAngleDeg > 0) {
		if a >= 0 {
			if p.MaxAngleDeg > 1e-12 {
				return a / p.MaxAngleDeg
			}
			return 0
		}
		if p.MinAngleDeg < -1e-12 {
			return -a / p.MinAngleDeg
		}
		return 0
	}
	span := p.MaxAngleDeg - p.MinAngleDeg
	if math.Abs(span) < 1e-12 {
		return 0
	}
	return (a - p.MinAngleDeg) / span
}

// HingeTransformMat4 returns the 4x4 homogeneous rotation matrix for part p at angleDeg.
func (p MovingPart) HingeTransformMat4(angleDeg float64) Mat4 {
	a := p.ClampAngle(angleDeg)
	return RotationAroundPivotMat4(
		[3]float64{p.HingeOrigin.X, p.HingeOrigin.Y, p.HingeOrigin.Z},
		[3]float64{p.HingeAxis.X, p.HingeAxis.Y, p.HingeAxis.Z},
		a*deg2Rad,
	)
}

// RigState holds a moving-parts rig and live articulation values.
type RigState struct {
	Parts          []MovingPart       `json:"parts"`
	Values         map[string]float64 `json:"values"`
	AnimationPhase float64            `json:"animation_phase"`
}

// NewRigState constructs an initialized empty RigState.
func NewRigState() *RigState {
	return &RigState{
		Values: make(map[string]float64),
	}
}

// Clone returns a deep copy of RigState safe for independent mutation or swept testing.
func (r *RigState) Clone() *RigState {
	if r == nil {
		return NewRigState()
	}
	cp := &RigState{
		Parts:          make([]MovingPart, len(r.Parts)),
		Values:         make(map[string]float64, len(r.Values)),
		AnimationPhase: r.AnimationPhase,
	}
	copy(cp.Parts, r.Parts)
	for k, v := range r.Values {
		cp.Values[k] = v
	}
	return cp
}

// AddPart appends a MovingPart (or replaces an existing part with the same ID)
// and initializes its live value to DefaultDeg if not already set.
func (r *RigState) AddPart(p MovingPart) {
	if r == nil {
		return
	}
	if r.Values == nil {
		r.Values = make(map[string]float64)
	}
	for i := range r.Parts {
		if r.Parts[i].ID == p.ID {
			r.Parts[i] = p
			if _, ok := r.Values[p.ID]; !ok {
				r.Values[p.ID] = p.DefaultDeg
			}
			return
		}
	}
	r.Parts = append(r.Parts, p)
	if _, ok := r.Values[p.ID]; !ok {
		r.Values[p.ID] = p.DefaultDeg
	}
}

// RemovePart removes the part with the given ID from the rig and its live value map.
func (r *RigState) RemovePart(id string) bool {
	if r == nil {
		return false
	}
	for i := range r.Parts {
		if r.Parts[i].ID == id {
			r.Parts = append(r.Parts[:i], r.Parts[i+1:]...)
			delete(r.Values, id)
			return true
		}
	}
	return false
}

// FindPart looks up a MovingPart by ID.
func (r *RigState) FindPart(id string) (MovingPart, bool) {
	if r == nil {
		return MovingPart{}, false
	}
	for _, p := range r.Parts {
		if p.ID == id {
			return p, true
		}
	}
	return MovingPart{}, false
}

// EffectiveAngleDeg returns the live clamped angle in degrees for part p.
func (r *RigState) EffectiveAngleDeg(p MovingPart) float64 {
	if r != nil && r.Values != nil {
		if v, ok := r.Values[p.ID]; ok {
			return p.ClampAngle(v)
		}
	}
	if math.Abs(p.Travel01) > 1e-12 {
		return p.AngleFromTravel01(p.Travel01)
	}
	return p.ClampAngle(p.DefaultDeg)
}

// SetAngleDeg sets a part's live deflection angle in degrees and synchronizes Travel01.
func (r *RigState) SetAngleDeg(id string, angleDeg float64) {
	if r == nil {
		return
	}
	if r.Values == nil {
		r.Values = make(map[string]float64)
	}
	for i := range r.Parts {
		if r.Parts[i].ID == id {
			clamped := r.Parts[i].ClampAngle(angleDeg)
			r.Values[id] = clamped
			r.Parts[i].Travel01 = r.Parts[i].Travel01FromAngle(clamped)
			return
		}
	}
	r.Values[id] = angleDeg
}

// SetTravel01 sets a part's normalized travel ([0..1] or [-1..1]) and updates Values[id] in degrees.
func (r *RigState) SetTravel01(id string, travel float64) {
	if r == nil {
		return
	}
	if r.Values == nil {
		r.Values = make(map[string]float64)
	}
	for i := range r.Parts {
		if r.Parts[i].ID == id {
			ang := r.Parts[i].AngleFromTravel01(travel)
			r.Values[id] = ang
			r.Parts[i].Travel01 = r.Parts[i].Travel01FromAngle(ang)
			return
		}
	}
}

// DeployFraction returns [0..1] indicating how deployed/extended a part is at its live angle.
func (r *RigState) DeployFraction(p MovingPart) float64 {
	ang := r.EffectiveAngleDeg(p)
	span := p.MaxAngleDeg - p.MinAngleDeg
	if math.Abs(span) < 1e-12 {
		return 0
	}
	if p.Kind == KindLandingGear {
		frac := 1.0 - (ang-p.MinAngleDeg)/span
		return clamp(frac, 0, 1)
	}
	if p.Kind.IsBidirectional() {
		maxAbs := math.Max(math.Abs(p.MinAngleDeg), math.Abs(p.MaxAngleDeg))
		if maxAbs < 1e-12 {
			return 0
		}
		return clamp(math.Abs(ang)/maxAbs, 0, 1)
	}
	return clamp((ang-p.MinAngleDeg)/span, 0, 1)
}

// StepAnimation advances AnimationPhase by dtSec and smoothly cycles parts if demoCycle is true.
func (r *RigState) StepAnimation(dtSec float64, demoCycle bool) {
	if r == nil || !isFinite(dtSec) || dtSec <= 0 {
		return
	}
	r.AnimationPhase += dtSec * 2.0 * math.Pi * 1.5
	if !demoCycle {
		return
	}
	s := math.Sin(r.AnimationPhase * 0.25)
	u := 0.5 * (1.0 - math.Cos(r.AnimationPhase*0.2))
	for i := range r.Parts {
		p := r.Parts[i]
		switch p.Kind {
		case KindAileron, KindElevator, KindElevon, KindFlaperon, KindRudder, KindTVCNozzle:
			r.SetTravel01(p.ID, 0.75*s)
		case KindFlap, KindSlat, KindSpeedbrake, KindWeaponsBayDoor, KindCanopy, KindSwingWing, KindLandingGear:
			r.SetTravel01(p.ID, u)
		}
	}
}

// ArticulatedMesh binds a MovingPart's metadata to a transformed scene.MeshBuffer.
type ArticulatedMesh struct {
	PartID   string            `json:"part_id"`
	PartName string            `json:"part_name"`
	Kind     PartKind          `json:"kind"`
	Role     string            `json:"role"`
	Side     string            `json:"side"`
	Mesh     *scene.MeshBuffer `json:"-"`
}

// ClashReport describes a geometric interference detected between two moving parts.
type ClashReport struct {
	PartA        string      `json:"part_a"`
	PartB        string      `json:"part_b"`
	TravelFrac   float64     `json:"travel_frac"`
	PenetrationM float64     `json:"penetration_m"`
	LocationCAD  math3d.Vec3 `json:"location_cad"`
	Severity     string      `json:"severity"`
	Message      string      `json:"message"`
}

// PhysicsDeltas summarizes instantaneous drag, lift, RCS, and thrust-vectoring
// effects of the current RigState articulation.
type PhysicsDeltas struct {
	DeltaCD0         float64 `json:"delta_cd0"`
	DeltaCLMax       float64 `json:"delta_cl_max"`
	DeltaRCSdB       float64 `json:"delta_rcs_db"`
	TVCPitchMomentNm float64 `json:"tvc_pitch_moment_nm"`
	TVCYawMomentNm   float64 `json:"tvc_yaw_moment_nm"`
}

// RotatePointRodrigues rotates point p about the axis passing through origin in
// direction axis by angleRad (radians, right-hand rule) using Rodrigues' formula.
func RotatePointRodrigues(p, origin, axis math3d.Vec3, angleRad float64) math3d.Vec3 {
	u := axis.Normalized()
	if u.NormSq() == 0 || !isFinite(angleRad) || math.Abs(angleRad) == 0 {
		return p
	}
	r := p.Sub(origin)
	s, c := math.Sincos(angleRad)
	rot := r.Scale(c).
		Add(u.Cross(r).Scale(s)).
		Add(u.Scale(u.Dot(r) * (1.0 - c)))
	return origin.Add(rot)
}

func cloneMeshBuffer(mb *scene.MeshBuffer) *scene.MeshBuffer {
	if mb == nil {
		return &scene.MeshBuffer{}
	}
	out := &scene.MeshBuffer{
		RevisionID:  mb.RevisionID,
		Positions:   append([]float32(nil), mb.Positions...),
		Normals:     append([]float32(nil), mb.Normals...),
		Indices:     append([]uint32(nil), mb.Indices...),
		ComponentID: append([]uint32(nil), mb.ComponentID...),
		PanelID:     append([]uint32(nil), mb.PanelID...),
		BBox:        mb.BBox,
	}
	if len(mb.SmoothNormals) > 0 {
		out.SmoothNormals = append([][3]float32(nil), mb.SmoothNormals...)
	}
	return out
}

// TransformMeshBuffer returns a cloned scene.MeshBuffer transformed by the rigid
// 4x4 homogeneous transform matrix m (transforming positions, rotating normals,
// and recomputing BBox).
func TransformMeshBuffer(mb *scene.MeshBuffer, m Mat4) *scene.MeshBuffer {
	out := cloneMeshBuffer(mb)
	for i := 0; i+2 < len(out.Positions); i += 3 {
		p := m.TransformPoint([3]float64{
			float64(out.Positions[i]),
			float64(out.Positions[i+1]),
			float64(out.Positions[i+2]),
		})
		out.Positions[i] = float32(p[0])
		out.Positions[i+1] = float32(p[1])
		out.Positions[i+2] = float32(p[2])
	}
	for i := 0; i+2 < len(out.Normals); i += 3 {
		nx, ny, nz := float64(out.Normals[i]), float64(out.Normals[i+1]), float64(out.Normals[i+2])
		rx := m[0]*nx + m[1]*ny + m[2]*nz
		ry := m[4]*nx + m[5]*ny + m[6]*nz
		rz := m[8]*nx + m[9]*ny + m[10]*nz
		l := math.Sqrt(rx*rx + ry*ry + rz*rz)
		if l > 1e-12 {
			out.Normals[i] = float32(rx / l)
			out.Normals[i+1] = float32(ry / l)
			out.Normals[i+2] = float32(rz / l)
		}
	}
	for i := range out.SmoothNormals {
		n := out.SmoothNormals[i]
		nx, ny, nz := float64(n[0]), float64(n[1]), float64(n[2])
		rx := m[0]*nx + m[1]*ny + m[2]*nz
		ry := m[4]*nx + m[5]*ny + m[6]*nz
		rz := m[8]*nx + m[9]*ny + m[10]*nz
		l := math.Sqrt(rx*rx + ry*ry + rz*rz)
		if l > 1e-12 {
			out.SmoothNormals[i] = [3]float32{float32(rx / l), float32(ry / l), float32(rz / l)}
		}
	}
	out.ComputeBBox()
	return out
}

// RotateMeshBufferRodrigues returns a cloned scene.MeshBuffer rotated about
// (origin, axis) by angleRad radians.
func RotateMeshBufferRodrigues(mb *scene.MeshBuffer, origin, axis math3d.Vec3, angleRad float64) *scene.MeshBuffer {
	m := RotationAroundPivotMat4(
		[3]float64{origin.X, origin.Y, origin.Z},
		[3]float64{axis.X, axis.Y, axis.Z},
		angleRad,
	)
	return TransformMeshBuffer(mb, m)
}

// TranslateMeshBuffer returns a cloned scene.MeshBuffer translated by delta meters.
func TranslateMeshBuffer(mb *scene.MeshBuffer, delta math3d.Vec3) *scene.MeshBuffer {
	return TransformMeshBuffer(mb, TranslationMat4([3]float64{delta.X, delta.Y, delta.Z}))
}

// MirrorMeshBufferY reflects a scene.MeshBuffer across the Y=0 symmetry plane
// (Y -> -Y) and flips triangle winding so outward CCW normals are preserved.
func MirrorMeshBufferY(mb *scene.MeshBuffer) *scene.MeshBuffer {
	out := cloneMeshBuffer(mb)
	for i := 0; i+2 < len(out.Positions); i += 3 {
		out.Positions[i+1] = -out.Positions[i+1]
	}
	for i := 0; i+2 < len(out.Normals); i += 3 {
		out.Normals[i+1] = -out.Normals[i+1]
	}
	for i := 0; i+2 < len(out.Indices); i += 3 {
		out.Indices[i+1], out.Indices[i+2] = out.Indices[i+2], out.Indices[i+1]
	}
	for i := 0; i+2 < len(out.SmoothNormals); i += 3 {
		out.SmoothNormals[i][1] = -out.SmoothNormals[i][1]
		out.SmoothNormals[i+1][1] = -out.SmoothNormals[i+1][1]
		out.SmoothNormals[i+2][1] = -out.SmoothNormals[i+2][1]
		out.SmoothNormals[i+1], out.SmoothNormals[i+2] = out.SmoothNormals[i+2], out.SmoothNormals[i+1]
	}
	out.ComputeBBox()
	return out
}
