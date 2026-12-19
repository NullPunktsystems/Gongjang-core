package engpanels

import (
	"github.com/NullPunktsystems/Gongjang-core/pkg/kinematics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// MassSample represents a discrete lumped mass entry for CG aggregation.
type MassSample struct {
	MassKg float64
	CGCAD  math3d.Vec3
}

// ComputeMassAndCG aggregates positive finite lumped masses into total mass and weighted CG.
func ComputeMassAndCG(items []MassSample, fallbackCG math3d.Vec3) (float64, math3d.Vec3) {
	var totalMass float64
	var weightedCG math3d.Vec3
	for _, mi := range items {
		if !isFinite(mi.MassKg) || mi.MassKg <= 0 {
			continue
		}
		totalMass += mi.MassKg
		weightedCG = weightedCG.Add(mi.CGCAD.Scale(mi.MassKg))
	}
	if totalMass > 0 {
		return totalMass, weightedCG.Scale(1.0 / totalMass)
	}
	return 0, fallbackCG
}

// BoxLocalInertia returns the diagonal principal inertia tensor of a solid box (kg*m^2).
func BoxLocalInertia(massKg, lx, ly, lz float64) math3d.Mat3 {
	if !isFinite(massKg) || massKg <= 0 {
		return math3d.Mat3{}
	}
	c := massKg / 12.0
	ixx := c * (ly*ly + lz*lz)
	iyy := c * (lx*lx + lz*lz)
	izz := c * (lx*lx + ly*ly)
	return math3d.Mat3{
		ixx, 0, 0,
		0, iyy, 0,
		0, 0, izz,
	}
}

// BoxCornerPoints returns the 8 corner vertices of an axis-aligned 3D bounding box.
func BoxCornerPoints(b math3d.BBox3) []math3d.Vec3 {
	return []math3d.Vec3{
		{X: b.Min.X, Y: b.Min.Y, Z: b.Min.Z},
		{X: b.Max.X, Y: b.Min.Y, Z: b.Min.Z},
		{X: b.Min.X, Y: b.Max.Y, Z: b.Min.Z},
		{X: b.Max.X, Y: b.Max.Y, Z: b.Min.Z},
		{X: b.Min.X, Y: b.Min.Y, Z: b.Max.Z},
		{X: b.Max.X, Y: b.Min.Y, Z: b.Max.Z},
		{X: b.Min.X, Y: b.Max.Y, Z: b.Max.Z},
		{X: b.Max.X, Y: b.Max.Y, Z: b.Max.Z},
	}
}

// StepRigForPanel advances an attached core KinematicRig one step using default full drive supply.
func StepRigForPanel(rig *kinematics.KinematicRig, _, _, _ float64) (*kinematics.KinematicSnapshot, error) {
	if rig == nil {
		return nil, nil
	}
	return rig.Step(1.0/60.0, kinematics.DriveSupply{
		ElectricReady:  true,
		BusVoltageV:    28.0,
		HydPressureBar: 207.0,
	})
}
