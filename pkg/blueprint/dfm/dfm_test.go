package dfm

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestValidate24RulesCleanAndBlocked(t *testing.T) {
	in := DefaultCleanAuditInput("GJ-100", "AL 7075-T6")
	rep := Validate(in, false)
	if !rep.Passed || rep.HardBlocks != 0 || rep.RulesChecked != 24 || rep.ReleaseStatus != standards.ReleaseProduction {
		t.Fatalf("expected clean DFM pass, got %+v", rep)
	}

	in.InsideBendRadiusMM = 1.0
	in.PlyDropOffRatio = 0.2
	in.MinStructuralMoS = -0.1
	blocked := Validate(in, false)
	if blocked.Passed || blocked.HardBlocks < 3 || blocked.ReleaseStatus != standards.ReleasePreliminary {
		t.Fatalf("expected blocked DFM report, got %+v", blocked)
	}

	waived := Validate(in, true)
	if waived.ReleaseStatus != standards.ReleasePrototypeWaiver {
		t.Fatalf("expected prototype waiver, got %s", waived.ReleaseStatus)
	}
}

func TestEvaluateBuildabilityCleanAndViolations(t *testing.T) {
	env := math3d.BBox3{Min: math3d.Vec3{X: 0, Y: -1, Z: -1}, Max: math3d.Vec3{X: 5, Y: 1, Z: 1}}
	clean := BuildAssembly{
		AssemblyID:    "CHASSIS",
		OuterEnvelope: &env,
		Parts: []BuildPart{
			{ID: "FRAME", IsPrimary: true, BoundsM: env, WallThicknessMM: 3.0},
			{ID: "BATT", BoundsM: math3d.BBox3{Min: math3d.Vec3{X: 1, Y: -0.3, Z: -0.2}, Max: math3d.Vec3{X: 2, Y: 0.3, Z: 0.2}}, WallThicknessMM: 2.0},
			{ID: "CTRL", BoundsM: math3d.BBox3{Min: math3d.Vec3{X: 2.2, Y: -0.2, Z: -0.2}, Max: math3d.Vec3{X: 2.6, Y: 0.2, Z: 0.2}}, WallThicknessMM: 1.5},
		},
		Plumbing: []PlumbingRun{
			{ID: "COOL-1", Kind: "coolant", OuterDiameterMM: 10, MinBendRadiusMM: 35, NearestElectricalMM: 80},
		},
	}
	rep := EvaluateBuildability(clean)
	if !rep.Buildable || rep.Status != StatusBuildable {
		t.Fatalf("expected clean buildable assembly, got %+v", rep)
	}

	// Introduce clash, thin wall, floating part, and bad fuel line separation
	bad := clean
	bad.Parts = append(append([]BuildPart(nil), clean.Parts...),
		BuildPart{ID: "CLASH_PART", BoundsM: math3d.BBox3{Min: math3d.Vec3{X: 1.5, Y: -0.1, Z: -0.1}, Max: math3d.Vec3{X: 1.9, Y: 0.1, Z: 0.1}}, WallThicknessMM: 0.4},
		BuildPart{ID: "FLOATER", BoundsM: math3d.BBox3{Min: math3d.Vec3{X: 8, Y: 0, Z: 0}, Max: math3d.Vec3{X: 8.5, Y: 0.2, Z: 0.2}}},
	)
	bad.Plumbing = []PlumbingRun{
		{ID: "FUEL-1", Kind: "fuel", OuterDiameterMM: 12, MinBendRadiusMM: 20, NearestElectricalMM: 20},
	}
	badRep := EvaluateBuildability(bad)
	if badRep.Buildable || badRep.BlockerCount < 5 {
		t.Fatalf("expected >=5 blockers, got %+v", badRep)
	}
}
