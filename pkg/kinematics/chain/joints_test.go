package chain

import (
	"math"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func buildTestChain(t *testing.T) *KinematicChain {
	t.Helper()
	joints := []Joint{
		{
			ID:            "base_yaw",
			Kind:          RevoluteHinge,
			Origin:        math3d.Vec3{X: 0, Y: 0, Z: 0},
			Axis:          math3d.Vec3{X: 0, Y: 0, Z: 1},
			MinTravel:     -180,
			MaxTravel:     180,
			MaxRatePerSec: 90,
		},
		{
			ID:            "arm_pitch",
			ParentID:      "base_yaw",
			Kind:          RevoluteHinge,
			Origin:        math3d.Vec3{X: 1, Y: 0, Z: 0},
			Axis:          math3d.Vec3{X: 0, Y: 1, Z: 0},
			MinTravel:     -90,
			MaxTravel:     90,
			MaxRatePerSec: 90,
		},
		{
			ID:            "slider_ext",
			ParentID:      "arm_pitch",
			Kind:          PrismaticActuator,
			Origin:        math3d.Vec3{X: 2, Y: 0, Z: 0},
			Axis:          math3d.Vec3{X: 1, Y: 0, Z: 0},
			MinTravel:     0,
			MaxTravel:     0.5,
			MaxRatePerSec: 1.0,
		},
	}
	kc, err := NewKinematicChain(joints)
	if err != nil {
		t.Fatalf("NewKinematicChain: %v", err)
	}
	return kc
}

func TestKinematicChainForwardAndGuards(t *testing.T) {
	t.Parallel()
	kc := buildTestChain(t)

	poses, err := kc.Evaluate(map[string]JointValue{
		"base_yaw":   {Primary: 90},
		"arm_pitch":  {Primary: 0},
		"slider_ext": {Primary: 0.25},
	})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	tip := poses["slider_ext"].World.ApplyPoint(math3d.Vec3{X: 2, Y: 0, Z: 0})
	// Rotating (2.25, 0, 0) by +90 deg around +Z maps to (0, 2.25, 0).
	if math.Abs(tip.X) > 1e-9 || math.Abs(tip.Y-2.25) > 1e-9 || math.Abs(tip.Z) > 1e-9 {
		t.Fatalf("unexpected tip pos: %+v", tip)
	}

	// Cycle detection guard.
	if _, err := NewKinematicChain([]Joint{
		{ID: "a", ParentID: "b", Kind: RevoluteHinge, Axis: math3d.Vec3{Z: 1}},
		{ID: "b", ParentID: "a", Kind: RevoluteHinge, Axis: math3d.Vec3{Z: 1}},
	}); err == nil {
		t.Fatal("expected cycle error")
	}

	// Concurrent evaluation under -race.
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				if _, err := kc.Evaluate(map[string]JointValue{
					"base_yaw":   {Primary: float64(id) * 15},
					"slider_ext": {Primary: 0.1},
				}); err != nil {
					t.Errorf("Evaluate: %v", err)
				}
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkKinematicChain_Evaluate(b *testing.B) {
	kc, err := NewKinematicChain([]Joint{
		{ID: "j1", Kind: RevoluteHinge, Origin: math3d.Vec3{}, Axis: math3d.Vec3{Z: 1}, MinTravel: -180, MaxTravel: 180},
		{ID: "j2", ParentID: "j1", Kind: RevoluteHinge, Origin: math3d.Vec3{X: 1}, Axis: math3d.Vec3{Y: 1}, MinTravel: -90, MaxTravel: 90},
		{ID: "j3", ParentID: "j2", Kind: PrismaticActuator, Origin: math3d.Vec3{X: 2}, Axis: math3d.Vec3{X: 1}, MinTravel: 0, MaxTravel: 1},
	})
	if err != nil {
		b.Fatal(err)
	}
	vals := map[string]JointValue{
		"j1": {Primary: 30},
		"j2": {Primary: -15},
		"j3": {Primary: 0.4},
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := kc.Evaluate(vals); err != nil {
			b.Fatal(err)
		}
	}
}
