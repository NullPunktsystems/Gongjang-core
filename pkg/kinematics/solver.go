package kinematics

import (
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

const (
	defaultMinHydPressureBar = 50.0
	defaultNominalFlowLPM    = 6.0
	defaultNoLoadPowerW      = 12.0
	defaultPeakPowerW        = 240.0
	defaultMaxRatePerSec     = 60.0
	activeVelocityEpsilon    = 1e-6
)

// Sentinel errors returned by KinematicRig operations.
var (
	ErrJointNotFound   = errors.New("kinematics: joint not found")
	ErrDuplicateJoint  = errors.New("kinematics: duplicate joint id")
	ErrInvalidJoint    = errors.New("kinematics: invalid joint specification")
	ErrMissingParent   = errors.New("kinematics: parent joint not found")
	ErrCycleDetected   = errors.New("kinematics: cycle detected in joint hierarchy")
	ErrInvalidTimestep = errors.New("kinematics: timestep must be finite and non-negative")
	ErrNonFiniteValue  = errors.New("kinematics: value must be finite")
)

// KinematicRig manages a hierarchical tree of articulated joints and integrates
// their actuator dynamics and world 4x4 transforms deterministically.
type KinematicRig struct {
	mu         sync.RWMutex
	name       string
	simTimeSec float64
	joints     []Joint
	jointIdx   map[string]int
	topoOrder  []int
}

// NewKinematicRig validates a joint hierarchy, computes a topological evaluation
// order (parents before children), and returns a ready-to-step KinematicRig.
func NewKinematicRig(name string, joints []Joint) (*KinematicRig, error) {
	rig := &KinematicRig{
		name:     name,
		joints:   make([]Joint, 0, len(joints)),
		jointIdx: make(map[string]int, len(joints)),
	}

	for _, j := range joints {
		if err := validateJoint(j); err != nil {
			return nil, err
		}
		if _, exists := rig.jointIdx[j.ID]; exists {
			return nil, fmt.Errorf("joint %q: %w", j.ID, ErrDuplicateJoint)
		}
		normalized := normalizeJointDefaults(j)
		rig.jointIdx[normalized.ID] = len(rig.joints)
		rig.joints = append(rig.joints, normalized)
	}

	for _, j := range rig.joints {
		if j.ParentID != "" {
			if _, ok := rig.jointIdx[j.ParentID]; !ok {
				return nil, fmt.Errorf("joint %q parent %q: %w", j.ID, j.ParentID, ErrMissingParent)
			}
		}
	}

	order, err := computeTopologicalOrder(rig.joints, rig.jointIdx)
	if err != nil {
		return nil, err
	}
	rig.topoOrder = order

	return rig, nil
}

// SetCommand sets the target command (deg, m, or RPM) for a joint.
func (r *KinematicRig) SetCommand(id string, value float64) error {
	if !isFinite(value) {
		return fmt.Errorf("set command %q: %w", id, ErrNonFiniteValue)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	idx, ok := r.jointIdx[id]
	if !ok {
		return fmt.Errorf("set command %q: %w", id, ErrJointNotFound)
	}
	r.joints[idx].Commanded = value
	return nil
}

// SetJammed injects or clears a mechanical jam fault on a joint.
func (r *KinematicRig) SetJammed(id string, jammed bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	idx, ok := r.jointIdx[id]
	if !ok {
		return fmt.Errorf("set jammed %q: %w", id, ErrJointNotFound)
	}
	r.joints[idx].Jammed = jammed
	return nil
}

// Joint returns a copy of the named joint's current state.
func (r *KinematicRig) Joint(id string) (Joint, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	idx, ok := r.jointIdx[id]
	if !ok {
		return Joint{}, false
	}
	return r.joints[idx], true
}

// Step integrates all joints by dtSec under the provided DriveSupply and returns
// a KinematicSnapshot with exact hierarchical 4x4 world transforms for every joint.
func (r *KinematicRig) Step(dtSec float64, supply DriveSupply) (*KinematicSnapshot, error) {
	if !isFinite(dtSec) || dtSec < 0 {
		return nil, fmt.Errorf("step dt=%v: %w", dtSec, ErrInvalidTimestep)
	}
	if !isFinite(supply.HydPressureBar) {
		supply.HydPressureBar = 0
	}
	if !isFinite(supply.BusVoltageV) {
		supply.BusVoltageV = 0
	}
	if !isFinite(supply.DefaultShaftRPM) {
		supply.DefaultShaftRPM = 0
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.simTimeSec += dtSec
	n := len(r.joints)
	worldMats := make([]Mat4, n)
	localMats := make([]Mat4, n)

	var totalPowerW float64
	var totalHydFlowLPM float64

	for _, idx := range r.topoOrder {
		j := &r.joints[idx]
		stepJoint(j, dtSec, supply)

		localMats[idx] = j.LocalTransform()
		if j.ParentID == "" {
			worldMats[idx] = localMats[idx]
		} else {
			parentIdx := r.jointIdx[j.ParentID]
			worldMats[idx] = worldMats[parentIdx].Mul(localMats[idx])
		}

		totalPowerW += j.PowerDrawW
		totalHydFlowLPM += j.HydFlowLPM
	}

	snap := &KinematicSnapshot{
		RigName:         r.name,
		SimTimeSec:      r.simTimeSec,
		TotalPowerW:     totalPowerW,
		TotalHydFlowLPM: totalHydFlowLPM,
		Joints:          make([]JointSnapshot, n),
		WorldTransforms: make(map[string]Mat4, n),
		PartTransforms:  make(map[string]Mat4, n),
	}

	for i, j := range r.joints {
		js := JointSnapshot{
			ID:             j.ID,
			ParentID:       j.ParentID,
			PartTag:        j.PartTag,
			Kind:           j.Kind,
			Drive:          j.Drive,
			Commanded:      j.Commanded,
			Current:        j.Current,
			Velocity:       j.Velocity,
			AngleDeg:       j.AngleDeg,
			DisplacementM:  j.DisplacementM,
			SpinPhaseDeg:   j.SpinPhaseDeg,
			PowerDrawW:     j.PowerDrawW,
			HydFlowLPM:     j.HydFlowLPM,
			ActuatorActive: j.ActuatorActive,
			Jammed:         j.Jammed,
			Saturated:      j.Saturated,
			LocalMatrix:    localMats[i],
			WorldMatrix:    worldMats[i],
		}
		snap.Joints[i] = js
		snap.WorldTransforms[j.ID] = worldMats[i]
		if j.PartTag != "" {
			snap.PartTransforms[j.PartTag] = worldMats[i]
		}
	}

	return snap, nil
}

func stepJoint(j *Joint, dtSec float64, supply DriveSupply) {
	j.Velocity = 0
	j.PowerDrawW = 0
	j.HydFlowLPM = 0
	j.ActuatorActive = false
	j.Saturated = false

	loadNm := j.ExternalLoadNm
	if supply.ExternalLoadsNm != nil {
		if ext, ok := supply.ExternalLoadsNm[j.ID]; ok && isFinite(ext) {
			loadNm = ext
		}
	}

	if j.Jammed {
		j.Saturated = true
		return
	}

	powered := isDrivePowered(j, supply)
	if !powered {
		if j.Kind == JointContinuousSpin && dtSec > 0 {
			// Unpowered spinning parts coast down gently or hold zero drive.
			j.SpinPhaseDeg = wrapDeg360(j.SpinPhaseDeg + j.Current*6.0*dtSec)
		}
		return
	}

	maxRate := j.MaxRatePerSec
	if maxRate <= 0 {
		maxRate = defaultMaxRatePerSec
	}

	loadFrac := 0.0
	if j.MaxTorqueNm > 0 {
		loadFrac = math.Abs(loadNm) / j.MaxTorqueNm
	}
	if loadFrac >= 1.0 {
		// Aerodynamic/hydrodynamic hinge-moment saturation: actuator stalls.
		j.Saturated = true
		if j.Drive == DriveElectricServo {
			j.PowerDrawW = j.PeakPowerW
			j.ActuatorActive = true
		}
		return
	}

	// Realistic load-speed droop up to 50% at stall torque.
	effRate := maxRate * (1.0 - 0.5*loadFrac)
	if dtSec == 0 {
		return
	}

	switch j.Kind {
	case JointRevolute:
		target := clamp(j.Commanded, j.MinVal, j.MaxVal)
		if j.Commanded < j.MinVal || j.Commanded > j.MaxVal {
			j.Saturated = true
		}
		delta := clamp(target-j.Current, -effRate*dtSec, effRate*dtSec)
		j.Current = clamp(j.Current+delta, j.MinVal, j.MaxVal)
		j.AngleDeg = j.Current
		j.Velocity = delta / dtSec
		applyDriveConsumption(j, math.Abs(j.Velocity)/maxRate, loadFrac)

	case JointPrismatic:
		target := clamp(j.Commanded, j.MinVal, j.MaxVal)
		if j.Commanded < j.MinVal || j.Commanded > j.MaxVal {
			j.Saturated = true
		}
		delta := clamp(target-j.Current, -effRate*dtSec, effRate*dtSec)
		j.Current = clamp(j.Current+delta, j.MinVal, j.MaxVal)
		j.DisplacementM = j.Current
		j.Velocity = delta / dtSec
		applyDriveConsumption(j, math.Abs(j.Velocity)/maxRate, loadFrac)

	case JointContinuousSpin:
		targetRPM := j.Commanded
		if j.Drive == DriveShaft {
			if supply.ShaftRPM != nil {
				if rpm, ok := supply.ShaftRPM[j.ID]; ok && isFinite(rpm) {
					targetRPM = rpm
				} else if rpm, ok := supply.ShaftRPM[j.PartTag]; ok && isFinite(rpm) {
					targetRPM = rpm
				}
			}
			if targetRPM == 0 && supply.DefaultShaftRPM != 0 {
				targetRPM = supply.DefaultShaftRPM
			}
		}
		clampedRPM := clamp(targetRPM, j.MinVal, j.MaxVal)
		if targetRPM < j.MinVal || targetRPM > j.MaxVal {
			j.Saturated = true
		}
		deltaRPM := clamp(clampedRPM-j.Current, -effRate*dtSec, effRate*dtSec)
		j.Current = clamp(j.Current+deltaRPM, j.MinVal, j.MaxVal)
		j.Velocity = deltaRPM / dtSec
		j.SpinPhaseDeg = wrapDeg360(j.SpinPhaseDeg + j.Current*6.0*dtSec)

		maxAbsRPM := math.Max(math.Abs(j.MaxVal), math.Abs(j.MinVal))
		speedFrac := 0.0
		if maxAbsRPM > 0 {
			speedFrac = math.Abs(j.Current) / maxAbsRPM
		}
		applyDriveConsumption(j, speedFrac, loadFrac)
		if math.Abs(j.Current) > activeVelocityEpsilon {
			j.ActuatorActive = true
		}
	}
}

func isDrivePowered(j *Joint, supply DriveSupply) bool {
	switch j.Drive {
	case DriveElectricServo:
		return supply.ElectricReady
	case DriveHydraulic:
		minBar := j.MinHydPressureBar
		if minBar <= 0 {
			minBar = defaultMinHydPressureBar
		}
		return supply.HydPressureBar >= minBar
	case DriveShaft:
		return true
	default:
		return false
	}
}

func applyDriveConsumption(j *Joint, rateFrac, loadFrac float64) {
	moving := math.Abs(j.Velocity) > activeVelocityEpsilon ||
		(j.Kind == JointContinuousSpin && math.Abs(j.Current) > activeVelocityEpsilon)
	j.ActuatorActive = moving

	rateFrac = clamp(rateFrac, 0, 1)
	loadFrac = clamp(loadFrac, 0, 1)

	switch j.Drive {
	case DriveElectricServo:
		if moving {
			j.PowerDrawW = j.NoLoadPowerW + (j.PeakPowerW-j.NoLoadPowerW)*clamp(0.4*rateFrac+0.6*loadFrac, 0, 1)
		} else {
			j.PowerDrawW = j.NoLoadPowerW * (0.25 + 0.75*loadFrac)
		}
	case DriveHydraulic:
		if moving {
			j.HydFlowLPM = j.NominalFlowLPM * rateFrac
		}
	}
}

func validateJoint(j Joint) error {
	if j.ID == "" {
		return fmt.Errorf("empty joint id: %w", ErrInvalidJoint)
	}
	if !isFiniteVec3(j.PivotM) || !isFiniteVec3(j.Axis) {
		return fmt.Errorf("joint %q pivot/axis: %w", j.ID, ErrNonFiniteValue)
	}
	axisVec := math3d.Vec3{X: j.Axis[0], Y: j.Axis[1], Z: j.Axis[2]}
	if axisVec.NormSq() == 0 {
		return fmt.Errorf("joint %q zero axis: %w", j.ID, ErrInvalidJoint)
	}
	if !isFinite(j.MinVal) || !isFinite(j.MaxVal) || !isFinite(j.MaxRatePerSec) || !isFinite(j.MaxTorqueNm) {
		return fmt.Errorf("joint %q limits/rates: %w", j.ID, ErrNonFiniteValue)
	}
	if j.MinVal > j.MaxVal {
		return fmt.Errorf("joint %q min_val > max_val: %w", j.ID, ErrInvalidJoint)
	}
	return nil
}

func normalizeJointDefaults(j Joint) Joint {
	u := math3d.Vec3{X: j.Axis[0], Y: j.Axis[1], Z: j.Axis[2]}.Normalized()
	j.Axis = [3]float64{u.X, u.Y, u.Z}
	if j.MaxRatePerSec <= 0 {
		j.MaxRatePerSec = defaultMaxRatePerSec
	}
	if j.Drive == DriveHydraulic {
		if j.MinHydPressureBar <= 0 {
			j.MinHydPressureBar = defaultMinHydPressureBar
		}
		if j.NominalFlowLPM <= 0 {
			j.NominalFlowLPM = defaultNominalFlowLPM
		}
	}
	if j.Drive == DriveElectricServo {
		if j.NoLoadPowerW <= 0 {
			j.NoLoadPowerW = defaultNoLoadPowerW
		}
		if j.PeakPowerW <= 0 {
			j.PeakPowerW = defaultPeakPowerW
		}
	}
	j.Current = clamp(j.Current, j.MinVal, j.MaxVal)
	switch j.Kind {
	case JointRevolute:
		j.AngleDeg = j.Current
	case JointPrismatic:
		j.DisplacementM = j.Current
	case JointContinuousSpin:
		j.SpinPhaseDeg = wrapDeg360(j.SpinPhaseDeg)
	}
	return j
}

func computeTopologicalOrder(joints []Joint, idxMap map[string]int) ([]int, error) {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make([]int, len(joints))
	order := make([]int, 0, len(joints))

	var visit func(i int) error
	visit = func(i int) error {
		switch state[i] {
		case visiting:
			return fmt.Errorf("joint %q: %w", joints[i].ID, ErrCycleDetected)
		case visited:
			return nil
		}
		state[i] = visiting
		if joints[i].ParentID != "" {
			if err := visit(idxMap[joints[i].ParentID]); err != nil {
				return err
			}
		}
		state[i] = visited
		order = append(order, i)
		return nil
	}

	for i := range joints {
		if state[i] == unvisited {
			if err := visit(i); err != nil {
				return nil, err
			}
		}
	}
	return order, nil
}

// DefaultJetKinematicRig builds a full twin-engine jet articulated rig with
// hydraulic control surfaces, electric canopy, hierarchical landing gear,
// thrust-vectoring nozzles, and twin spinning turbine fan rotors.
func DefaultJetKinematicRig() *KinematicRig {
	joints := []Joint{
		{
			ID: "aileron_l", PartTag: "wing_aileron_l", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{8.4, -3.2, 0.0}, Axis: [3]float64{0, 1, 0},
			MinVal: -25, MaxVal: 25, MaxRatePerSec: 80, MaxTorqueNm: 1800, MinHydPressureBar: 120, NominalFlowLPM: 4.5,
		},
		{
			ID: "aileron_r", PartTag: "wing_aileron_r", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{8.4, 3.2, 0.0}, Axis: [3]float64{0, 1, 0},
			MinVal: -25, MaxVal: 25, MaxRatePerSec: 80, MaxTorqueNm: 1800, MinHydPressureBar: 120, NominalFlowLPM: 4.5,
		},
		{
			ID: "flap_l", PartTag: "wing_flap_l", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{7.8, -1.8, -0.05}, Axis: [3]float64{0, 1, 0},
			MinVal: 0, MaxVal: 35, MaxRatePerSec: 15, MaxTorqueNm: 3200, MinHydPressureBar: 120, NominalFlowLPM: 6.0,
		},
		{
			ID: "flap_r", PartTag: "wing_flap_r", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{7.8, 1.8, -0.05}, Axis: [3]float64{0, 1, 0},
			MinVal: 0, MaxVal: 35, MaxRatePerSec: 15, MaxTorqueNm: 3200, MinHydPressureBar: 120, NominalFlowLPM: 6.0,
		},
		{
			ID: "canard_l", PartTag: "canard_l", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{3.6, -1.1, 0.15}, Axis: [3]float64{0, 1, 0},
			MinVal: -30, MaxVal: 30, MaxRatePerSec: 90, MaxTorqueNm: 2200, MinHydPressureBar: 120, NominalFlowLPM: 5.0,
		},
		{
			ID: "canard_r", PartTag: "canard_r", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{3.6, 1.1, 0.15}, Axis: [3]float64{0, 1, 0},
			MinVal: -30, MaxVal: 30, MaxRatePerSec: 90, MaxTorqueNm: 2200, MinHydPressureBar: 120, NominalFlowLPM: 5.0,
		},
		{
			ID: "rudder_l", PartTag: "tail_rudder_l", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{12.6, -1.2, 1.4}, Axis: [3]float64{0, 0, 1},
			MinVal: -30, MaxVal: 30, MaxRatePerSec: 70, MaxTorqueNm: 1600, MinHydPressureBar: 120, NominalFlowLPM: 4.0,
		},
		{
			ID: "rudder_r", PartTag: "tail_rudder_r", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{12.6, 1.2, 1.4}, Axis: [3]float64{0, 0, 1},
			MinVal: -30, MaxVal: 30, MaxRatePerSec: 70, MaxTorqueNm: 1600, MinHydPressureBar: 120, NominalFlowLPM: 4.0,
		},
		{
			ID: "speedbrake", PartTag: "spine_speedbrake", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{8.0, 0.0, 0.85}, Axis: [3]float64{0, 1, 0},
			MinVal: 0, MaxVal: 55, MaxRatePerSec: 30, MaxTorqueNm: 2600, MinHydPressureBar: 120, NominalFlowLPM: 5.5,
		},
		{
			ID: "canopy", PartTag: "cockpit_canopy", Kind: JointRevolute, Drive: DriveElectricServo,
			PivotM: [3]float64{5.2, 0.0, 0.78}, Axis: [3]float64{0, 1, 0},
			MinVal: 0, MaxVal: 42, MaxRatePerSec: 12, MaxTorqueNm: 650, NoLoadPowerW: 15, PeakPowerW: 320,
		},
		{
			ID: "gear_nose_retract", PartTag: "gear_nose_bay", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{2.6, 0.0, -0.55}, Axis: [3]float64{0, 1, 0},
			MinVal: 0, MaxVal: 90, MaxRatePerSec: 25, MaxTorqueNm: 4500, MinHydPressureBar: 140, NominalFlowLPM: 10.0,
		},
		{
			ID: "gear_nose_strut", ParentID: "gear_nose_retract", PartTag: "gear_nose_oleo", Kind: JointPrismatic, Drive: DriveHydraulic,
			PivotM: [3]float64{2.6, 0.0, -1.25}, Axis: [3]float64{0, 0, 1},
			MinVal: 0, MaxVal: 0.35, MaxRatePerSec: 1.5, MaxTorqueNm: 25000, MinHydPressureBar: 100, NominalFlowLPM: 2.0,
		},
		{
			ID: "gear_nose_wheel", ParentID: "gear_nose_strut", PartTag: "gear_nose_wheel", Kind: JointContinuousSpin, Drive: DriveShaft,
			PivotM: [3]float64{2.6, 0.0, -1.55}, Axis: [3]float64{0, 1, 0},
			MinVal: -3000, MaxVal: 3000, MaxRatePerSec: 1200, MaxTorqueNm: 500,
		},
		{
			ID: "gear_main_l", PartTag: "gear_main_l", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{7.9, -1.5, -0.5}, Axis: [3]float64{1, 0, 0},
			MinVal: 0, MaxVal: 90, MaxRatePerSec: 22, MaxTorqueNm: 6000, MinHydPressureBar: 140, NominalFlowLPM: 12.0,
		},
		{
			ID: "gear_main_r", PartTag: "gear_main_r", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{7.9, 1.5, -0.5}, Axis: [3]float64{1, 0, 0},
			MinVal: 0, MaxVal: 90, MaxRatePerSec: 22, MaxTorqueNm: 6000, MinHydPressureBar: 140, NominalFlowLPM: 12.0,
		},
		{
			ID: "tvc_nozzle_l", PartTag: "nozzle_l", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{13.8, -0.55, 0.0}, Axis: [3]float64{0, 1, 0},
			MinVal: -20, MaxVal: 20, MaxRatePerSec: 60, MaxTorqueNm: 5000, MinHydPressureBar: 150, NominalFlowLPM: 8.0,
		},
		{
			ID: "tvc_nozzle_r", PartTag: "nozzle_r", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{13.8, 0.55, 0.0}, Axis: [3]float64{0, 1, 0},
			MinVal: -20, MaxVal: 20, MaxRatePerSec: 60, MaxTorqueNm: 5000, MinHydPressureBar: 150, NominalFlowLPM: 8.0,
		},
		{
			ID: "fan_rotor_l", PartTag: "engine_fan_l", Kind: JointContinuousSpin, Drive: DriveShaft,
			PivotM: [3]float64{9.4, -0.55, 0.0}, Axis: [3]float64{1, 0, 0},
			MinVal: 0, MaxVal: 14000, MaxRatePerSec: 4500, MaxTorqueNm: 3500,
		},
		{
			ID: "fan_rotor_r", PartTag: "engine_fan_r", Kind: JointContinuousSpin, Drive: DriveShaft,
			PivotM: [3]float64{9.4, 0.55, 0.0}, Axis: [3]float64{1, 0, 0},
			MinVal: 0, MaxVal: 14000, MaxRatePerSec: 4500, MaxTorqueNm: 3500,
		},
	}

	rig, err := NewKinematicRig("Jet Kinematic Rig", joints)
	if err != nil {
		panic(fmt.Sprintf("kinematics: invalid DefaultJetKinematicRig preset: %v", err))
	}
	return rig
}

// DefaultMarineKinematicRig builds a marine vessel articulated rig with rudder,
// twin propellers, hierarchical azimuth thruster (pod yaw -> spinning prop),
// port/starboard stabilizer fins, and a hydraulic bow ramp.
func DefaultMarineKinematicRig() *KinematicRig {
	joints := []Joint{
		{
			ID: "rudder_main", PartTag: "hull_rudder", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{18.5, 0.0, -1.8}, Axis: [3]float64{0, 0, 1},
			MinVal: -35, MaxVal: 35, MaxRatePerSec: 20, MaxTorqueNm: 14000, MinHydPressureBar: 100, NominalFlowLPM: 14.0,
		},
		{
			ID: "propeller_port", PartTag: "prop_port", Kind: JointContinuousSpin, Drive: DriveShaft,
			PivotM: [3]float64{17.8, -1.6, -2.1}, Axis: [3]float64{1, 0, 0},
			MinVal: -1800, MaxVal: 1800, MaxRatePerSec: 600, MaxTorqueNm: 8000,
		},
		{
			ID: "propeller_stbd", PartTag: "prop_stbd", Kind: JointContinuousSpin, Drive: DriveShaft,
			PivotM: [3]float64{17.8, 1.6, -2.1}, Axis: [3]float64{1, 0, 0},
			MinVal: -1800, MaxVal: 1800, MaxRatePerSec: 600, MaxTorqueNm: 8000,
		},
		{
			ID: "azimuth_pod_yaw", PartTag: "azimuth_pod", Kind: JointRevolute, Drive: DriveElectricServo,
			PivotM: [3]float64{16.0, 0.0, -2.4}, Axis: [3]float64{0, 0, 1},
			MinVal: -180, MaxVal: 180, MaxRatePerSec: 45, MaxTorqueNm: 6500, NoLoadPowerW: 40, PeakPowerW: 2400,
		},
		{
			ID: "azimuth_prop_spin", ParentID: "azimuth_pod_yaw", PartTag: "azimuth_prop", Kind: JointContinuousSpin, Drive: DriveElectricServo,
			PivotM: [3]float64{16.8, 0.0, -2.4}, Axis: [3]float64{1, 0, 0},
			MinVal: -2400, MaxVal: 2400, MaxRatePerSec: 900, MaxTorqueNm: 3200, NoLoadPowerW: 60, PeakPowerW: 4800,
		},
		{
			ID: "stabilizer_fin_port", PartTag: "stab_fin_port", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{9.5, -2.6, -1.9}, Axis: [3]float64{0, 1, 0},
			MinVal: -25, MaxVal: 25, MaxRatePerSec: 35, MaxTorqueNm: 9500, MinHydPressureBar: 110, NominalFlowLPM: 9.0,
		},
		{
			ID: "stabilizer_fin_stbd", PartTag: "stab_fin_stbd", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{9.5, 2.6, -1.9}, Axis: [3]float64{0, 1, 0},
			MinVal: -25, MaxVal: 25, MaxRatePerSec: 35, MaxTorqueNm: 9500, MinHydPressureBar: 110, NominalFlowLPM: 9.0,
		},
		{
			ID: "bow_ramp", PartTag: "bow_ramp_door", Kind: JointRevolute, Drive: DriveHydraulic,
			PivotM: [3]float64{0.8, 0.0, -0.4}, Axis: [3]float64{0, 1, 0},
			MinVal: 0, MaxVal: 95, MaxRatePerSec: 12, MaxTorqueNm: 18000, MinHydPressureBar: 120, NominalFlowLPM: 16.0,
		},
	}

	rig, err := NewKinematicRig("Marine Kinematic Rig", joints)
	if err != nil {
		panic(fmt.Sprintf("kinematics: invalid DefaultMarineKinematicRig preset: %v", err))
	}
	return rig
}
