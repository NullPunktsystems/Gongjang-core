package kinematics

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func testUnitTriMesh(compID uint32) *scene.MeshBuffer {
	mb := &scene.MeshBuffer{
		Positions: []float32{
			1, 0, 0,
			2, 0, 0,
			1, 1, 0,
		},
		Normals: []float32{
			0, 0, 1,
			0, 0, 1,
			0, 0, 1,
		},
		Indices:     []uint32{0, 1, 2},
		ComponentID: []uint32{compID},
		PanelID:     []uint32{1},
	}
	mb.ComputeBBox()
	return mb
}

func TestArticulateMeshBufferHingeSlidePivot(t *testing.T) {
	base := testUnitTriMesh(1)

	// 1. Hinge: +90 deg around +Y through (1,0,0) maps (2,0,0) -> (1,0,-1) and normal (0,0,1) -> (1,0,0).
	hinged := ArticulateMeshBuffer(base, MeshArticulationSpec{
		Mode:     ArticulateHinge,
		Origin:   math3d.Vec3{X: 1, Y: 0, Z: 0},
		Axis:     math3d.Vec3{X: 0, Y: 1, Z: 0},
		AngleRad: math.Pi / 2,
	})
	if math.Abs(float64(hinged.Positions[3])-1.0) > 1e-5 || math.Abs(float64(hinged.Positions[5])+1.0) > 1e-5 {
		t.Fatalf("hinged v1 = (%.4f, %.4f, %.4f), want (1, 0, -1)", hinged.Positions[3], hinged.Positions[4], hinged.Positions[5])
	}
	if math.Abs(float64(hinged.Normals[0])-1.0) > 1e-5 || math.Abs(float64(hinged.Normals[2])) > 1e-5 {
		t.Fatalf("hinged n0 = (%.4f, %.4f, %.4f), want (1, 0, 0)", hinged.Normals[0], hinged.Normals[1], hinged.Normals[2])
	}
	// Ensure base mesh was not mutated.
	if base.Positions[3] != 2 {
		t.Fatalf("base mesh mutated: v1.X = %g, want 2", base.Positions[3])
	}

	// 2. Slide: +2.5 m along +Z.
	slid := ArticulateMeshBuffer(base, MeshArticulationSpec{
		Mode:      ArticulateSlide,
		Axis:      math3d.Vec3{X: 0, Y: 0, Z: 1},
		DistanceM: 2.5,
	})
	if math.Abs(float64(slid.Positions[2])-2.5) > 1e-5 {
		t.Fatalf("slid v0.Z = %.4f, want 2.5", slid.Positions[2])
	}

	// 3. Pivot: 90 deg yaw (+Z) around (1,0,0) maps (2,0,0) -> (1,1,0).
	pivoted := ArticulateMeshBuffer(base, MeshArticulationSpec{
		Mode:     ArticulatePivot,
		Origin:   math3d.Vec3{X: 1, Y: 0, Z: 0},
		EulerRad: math3d.Vec3{Z: math.Pi / 2},
	})
	if math.Abs(float64(pivoted.Positions[3])-1.0) > 1e-5 || math.Abs(float64(pivoted.Positions[4])-1.0) > 1e-5 {
		t.Fatalf("pivoted v1 = (%.4f, %.4f, %.4f), want (1, 1, 0)", pivoted.Positions[3], pivoted.Positions[4], pivoted.Positions[5])
	}
}

func TestArticulateComponentFilterAndMirrorY(t *testing.T) {
	mb := &scene.MeshBuffer{
		Positions: []float32{
			0, 0, 0, 1, 0, 0, 0, 1, 0, // comp 1
			0, 0, 1, 1, 0, 1, 0, 1, 1, // comp 2
		},
		Normals: []float32{
			0, 0, 1, 0, 0, 1, 0, 0, 1,
			0, 0, 1, 0, 0, 1, 0, 0, 1,
		},
		Indices:     []uint32{0, 1, 2, 3, 4, 5},
		ComponentID: []uint32{1, 2},
	}
	mb.ComputeBBox()

	moved := ArticulateMeshBuffer(mb, MeshArticulationSpec{
		Mode:            ArticulateSlide,
		Axis:            math3d.Vec3{X: 1, Y: 0, Z: 0},
		DistanceM:       5.0,
		ComponentFilter: 2,
	})
	if moved.Positions[0] != 0 || math.Abs(float64(moved.Positions[9])-5.0) > 1e-5 {
		t.Fatalf("ComponentFilter failed: comp1.X=%.2f (want 0), comp2.X=%.2f (want 5)", moved.Positions[0], moved.Positions[9])
	}

	mirrored := MirrorMeshBufferY(testUnitTriMesh(1))
	if mirrored.Positions[7] != -1 {
		t.Fatalf("mirrored v2.Y = %g, want -1", mirrored.Positions[7])
	}
	if mirrored.Indices[1] != 2 || mirrored.Indices[2] != 1 {
		t.Fatalf("mirrored winding = %v, want [0 2 1]", mirrored.Indices)
	}
}

func TestArticulateFromSnapshot(t *testing.T) {
	rig, err := NewKinematicRig("test-rig", []Joint{
		{
			ID:            "flap",
			PartTag:       "wing_flap",
			Kind:          JointRevolute,
			Drive:         DriveElectricServo,
			PivotM:        [3]float64{1, 0, 0},
			Axis:          [3]float64{0, 1, 0},
			MinVal:        -45,
			MaxVal:        45,
			MaxRatePerSec: 180,
		},
	})
	if err != nil {
		t.Fatalf("NewKinematicRig failed: %v", err)
	}
	if err := rig.SetCommand("flap", 30.0); err != nil {
		t.Fatalf("SetCommand failed: %v", err)
	}
	snap, err := rig.Step(1.0, DriveSupply{ElectricReady: true})
	if err != nil {
		t.Fatalf("Step failed: %v", err)
	}

	out := ArticulateFromSnapshot(snap, map[string]*scene.MeshBuffer{
		"wing_flap": testUnitTriMesh(1),
		"static":    testUnitTriMesh(2),
	})
	flap := out["wing_flap"]
	if flap == nil || math.Abs(float64(flap.Positions[5])+0.5) > 1e-4 {
		t.Fatalf("expected flap v1.Z ~= -0.5 for 30 deg rotation, got %v", flap.Positions)
	}
	if out["static"].Positions[5] != 0 {
		t.Fatalf("expected unmatched static mesh unchanged")
	}
}
