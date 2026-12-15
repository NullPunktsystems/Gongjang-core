package appkit

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestMultiSelectionLifecycle(t *testing.T) {
	ms := NewMultiSelection()
	ms.SetSingle(3, "")
	if ms.Count() != 1 || ms.HasMulti() || !ms.IsCompSelected(3) {
		t.Fatalf("unexpected single state: count=%d", ms.Count())
	}

	ms.Toggle(7, "")
	ms.Toggle(0, "item-a")
	if !ms.HasMulti() || ms.Count() != 3 {
		t.Fatalf("expected 3 selected, got %d", ms.Count())
	}
	if !ms.IsItemSelected("item-a") {
		t.Fatal("expected item-a selected")
	}

	// Toggle off primary item-a -> falls back to lowest compID (3).
	ms.Toggle(0, "item-a")
	pComp, pItem := ms.Primary()
	if pComp != 3 || pItem != "" {
		t.Fatalf("expected fallback primary (3, ''), got (%d, %q)", pComp, pItem)
	}

	// Marquee additive.
	ms.SetMulti([]uint32{10}, []string{"item-b"}, true)
	comps, items := ms.Snapshots()
	if len(comps) != 3 || comps[0] != 3 || comps[1] != 7 || comps[2] != 10 {
		t.Fatalf("unexpected sorted comps: %v", comps)
	}
	if len(items) != 1 || items[0] != "item-b" {
		t.Fatalf("unexpected sorted items: %v", items)
	}

	cen, ok := ms.ComputeCentroid(
		func(cid uint32) (math3d.Vec3, bool) { return math3d.Vec3{X: float64(cid)}, true },
		func(id string) (math3d.Vec3, bool) { return math3d.Vec3{X: 20}, true },
	)
	if !ok || math.Abs(cen.X-10.0) > 1e-9 {
		t.Fatalf("expected centroid X=10.0, got ok=%v cen=%+v", ok, cen)
	}

	ms.Clear()
	if ms.Count() != 0 {
		t.Fatalf("expected empty after Clear, got %d", ms.Count())
	}
}

func TestMirrorPlaneMath(t *testing.T) {
	if ParseMirrorPlane("x") != MirrorPlaneX || ParseMirrorPlane("Z") != MirrorPlaneZ || ParseMirrorPlane("bad") != MirrorPlaneY {
		t.Fatal("ParseMirrorPlane mismatch")
	}
	pt := math3d.Vec3{X: 3, Y: 2, Z: 1}
	if got := MirrorPoint(pt, MirrorPlaneY, 0); got != (math3d.Vec3{X: 3, Y: -2, Z: 1}) {
		t.Fatalf("MirrorPoint Y: got %+v", got)
	}
	if got := MirrorPoint(pt, MirrorPlaneX, 5); got != (math3d.Vec3{X: 7, Y: 2, Z: 1}) {
		t.Fatalf("MirrorPoint X around 5: got %+v", got)
	}
	if got := MirrorEulerDeg(math3d.Vec3{X: 15, Y: 20, Z: 30}, MirrorPlaneY); got != (math3d.Vec3{X: -15, Y: 20, Z: -30}) {
		t.Fatalf("MirrorEulerDeg Y: got %+v", got)
	}
	ring := [][2]float64{{1, 0}, {0, 1}, {-1, 0}}
	ReverseContour2D(ring)
	if ring[0][0] != -1 || ring[2][0] != 1 {
		t.Fatalf("ReverseContour2D failed: %+v", ring)
	}
}
