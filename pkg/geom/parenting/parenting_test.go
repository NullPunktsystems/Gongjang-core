package parenting

import (
	"errors"
	"math"
	"strconv"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestHierarchyResolveAndCycleDetection(t *testing.T) {
	specs := []AttachmentSpec{
		{ChildID: "arm", ParentID: "chassis", Mode: AttachRelative, RotMode: RotRelative, OffsetCAD: math3d.Vec3{X: 1, Y: 0, Z: 0}, RotationDeg: math3d.Vec3{Z: 15}},
		{ChildID: "sensor", ParentID: "arm", Mode: AttachUV, RotMode: RotRelative, U: 0.5, W: 0.25, OffsetCAD: math3d.Vec3{X: 0, Y: 0.5, Z: 0}, RotationDeg: math3d.Vec3{Z: 10}},
	}
	g, err := NewHierarchyGraph(specs)
	if err != nil {
		t.Fatalf("NewHierarchyGraph: %v", err)
	}

	nodes := []NodeInput{
		{ID: "sensor", Kind: "payload"},
		{ID: "arm", Kind: "limb"},
		{ID: "chassis", Kind: "body", OriginCAD: math3d.Vec3{X: 2, Y: 0, Z: 1}, RotationDeg: math3d.Vec3{Z: 5}},
	}
	h, err := g.Resolve(nodes, nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(h.Order) != 3 || h.Order[0] != "chassis" || h.Order[1] != "arm" || h.Order[2] != "sensor" {
		t.Fatalf("unexpected topological order: %v", h.Order)
	}
	s := h.Transforms["sensor"]
	if s.Depth != 2 || math.Abs(s.OriginCAD.X-3.0) > 1e-9 || math.Abs(s.OriginCAD.Y-0.5) > 1e-9 || math.Abs(s.RotationDeg.Z-30.0) > 1e-9 {
		t.Fatalf("unexpected sensor transform: %+v", s)
	}

	// Cycle detection.
	_, err = NewHierarchyGraph([]AttachmentSpec{
		{ChildID: "a", ParentID: "b", Mode: AttachRelative},
		{ChildID: "b", ParentID: "a", Mode: AttachRelative},
	})
	if !errors.Is(err, ErrCycleDetected) {
		t.Fatalf("expected ErrCycleDetected, got %v", err)
	}

	// NaN guard.
	_, err = NewHierarchyGraph([]AttachmentSpec{
		{ChildID: "a", ParentID: "b", Mode: AttachRelative, OffsetCAD: math3d.Vec3{X: math.NaN()}},
	})
	if !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("expected ErrInvalidSpec for NaN, got %v", err)
	}
}

func TestFindNearestSnapNodeConcurrent(t *testing.T) {
	nodes := []SnapNode{
		{ID: "c1:origin", ComponentID: "c1", PositionCAD: math3d.Vec3{X: 0, Y: 0, Z: 0}, AttachMode: AttachTip},
		{ID: "c2:mid", ComponentID: "c2", PositionCAD: math3d.Vec3{X: 1, Y: 0, Z: 0}, AttachMode: AttachUV, U: 0.5, W: 0.5},
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, dist, ok := FindNearestSnapNode(nodes, math3d.Vec3{X: 0.9, Y: 0, Z: 0}, "c1", 0.5)
			if !ok || got.ID != "c2:mid" || math.Abs(dist-0.1) > 1e-9 {
				t.Errorf("unexpected snap node: got=%+v dist=%v ok=%v", got, dist, ok)
			}
		}()
	}
	wg.Wait()
}

func BenchmarkHierarchyResolve64(b *testing.B) {
	nodes := make([]NodeInput, 64)
	specs := make([]AttachmentSpec, 0, 63)
	nodes[0] = NodeInput{ID: "n0", Kind: "root"}
	for i := 1; i < 64; i++ {
		id := "n" + strconv.Itoa(i)
		pid := "n" + strconv.Itoa((i-1)/2)
		nodes[i] = NodeInput{ID: id, Kind: "part"}
		specs = append(specs, AttachmentSpec{
			ChildID:   id,
			ParentID:  pid,
			Mode:      AttachRelative,
			RotMode:   RotRelative,
			OffsetCAD: math3d.Vec3{X: 0.5, Y: 0.1, Z: 0},
		})
	}
	g, err := NewHierarchyGraph(specs)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := g.Resolve(nodes, nil); err != nil {
			b.Fatal(err)
		}
	}
}
