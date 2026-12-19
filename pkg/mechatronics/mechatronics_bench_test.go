package mechatronics

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func BenchmarkFastenerLoadAndBOM(b *testing.B) {
	spec, ok := LookupFastener("M6")
	if !ok {
		b.Fatal("missing M6 fastener")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res := AnalyzeFastenerLoad(spec, "ti_6al_4v", 2500.0, 1500.0)
		if !res.Pass {
			b.Fatal("expected pass")
		}
		bolts := BoltCirclePattern(
			"mount", "M6", "frame_aft",
			math3d.Vec3{X: 1.0, Y: 0.2, Z: -0.1},
			math3d.Vec3{X: 1, Y: 0, Z: 0},
			0.38, 24.0, 12, 0.0,
		)
		bom := BuildFastenerBOM(bolts)
		if len(bom) != 1 {
			b.Fatal("unexpected bom")
		}
	}
}

func BenchmarkKinematicJointStep100(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		motor := KinematicJoint{
			ID: "motor_1", Kind: JointRevoluteMotor,
			MaxRPM: 12000, MaxSlewRate: 8000, StallTorqueNm: 18.0,
			NominalVoltV: 28.0, NoLoadCurrentA: 1.5, PeakCurrentA: 48.0, MassKg: 1.2,
		}
		for range 100 {
			motor.Step(0.02, 0.85, 6.0)
		}
	}
}
