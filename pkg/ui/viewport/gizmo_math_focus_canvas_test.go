package viewport

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestMat3EulerRoundTripAndCompose(t *testing.T) {
	orig := math3d.Vec3{X: 25, Y: -35, Z: 60}
	m := EulerDegToMat3(orig)
	got := Mat3ToEulerDeg(m)
	if math.Abs(got.X-orig.X) > 1e-6 || math.Abs(got.Y-orig.Y) > 1e-6 || math.Abs(got.Z-orig.Z) > 1e-6 {
		t.Fatalf("euler round-trip mismatch: got %+v want %+v", got, orig)
	}

	// Gimbal-lock pole at pitch = 90 deg must remain finite.
	pole := ComposeRotationEulerDeg(math3d.Vec3{Y: 90}, math3d.Vec3{Z: 1}, 45)
	if math.IsNaN(pole.X) || math.IsNaN(pole.Y) || math.IsNaN(pole.Z) {
		t.Fatalf("gimbal-lock pole produced NaN: %+v", pole)
	}

	// Rotate point 90 deg around Z.
	p := RotatePointAroundAxisDeg(math3d.Vec3{X: 2, Y: 0, Z: 1}, math3d.Vec3{X: 1, Y: 0, Z: 1}, math3d.Vec3{Z: 1}, 90)
	if math.Abs(p.X-1) > 1e-6 || math.Abs(p.Y-1) > 1e-6 || math.Abs(p.Z-1) > 1e-6 {
		t.Fatalf("unexpected rotated point: %+v", p)
	}
}

func TestQuantizeGizmoDeltaAndPlaneRay(t *testing.T) {
	if got := QuantizeGizmoDelta(0.13, "move", true); math.Abs(got-0.15) > 1e-9 {
		t.Fatalf("move snap: got %v want 0.15", got)
	}
	if got := QuantizeGizmoDelta(0.5, "rotate", true, 15); math.Abs(got-15) > 1e-9 {
		t.Fatalf("rotate snap 15 deg: got %v want 15", got)
	}
	if got := QuantizeGizmoDelta(math.NaN(), "move", true); got != 0 {
		t.Fatalf("NaN delta must return 0, got %v", got)
	}

	cam := camera.DefaultIso()
	hit, ok := IntersectScreenRayWithPlane(cam, f32.Pt(400, 300), 800, 600, math3d.Vec3{}, math3d.Vec3{Z: 1})
	if !ok || math.Abs(hit.Z) > 1e-5 {
		t.Fatalf("expected Z=0 plane hit, got ok=%v hit=%+v", ok, hit)
	}
	hz, ok := UnprojectScreenToPlaneZ(cam, f32.Pt(400, 300), 800, 600, 0)
	if !ok || math.Abs(hz.Z) > 1e-5 {
		t.Fatalf("expected UnprojectScreenToPlaneZ Z=0 hit, got ok=%v hz=%+v", ok, hz)
	}
}

func TestFocusControllerGlideLifecycle(t *testing.T) {
	fc := NewFocusController()
	startCam := camera.DefaultIso()
	t0 := time.Unix(1000, 0)

	target := FocusTarget{
		BBox:   math3d.BBox3{Min: math3d.Vec3{X: 1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 3, Y: 1, Z: 1}},
		CompID: 42,
		Label:  "Part 42",
	}
	if !fc.Focus(startCam, target, t0) {
		t.Fatal("expected Focus to succeed")
	}
	if !fc.Active() || !fc.Animating() {
		t.Fatal("expected active and animating after Focus")
	}

	// Mid-glide check.
	midCam, updated, still := fc.Step(t0.Add(FocusGlideDuration / 2))
	if !updated || !still {
		t.Fatalf("expected mid-glide update and stillAnimating, got updated=%v still=%v", updated, still)
	}
	snap := fc.Snapshot()
	if snap.DimAlpha >= 1.0 || snap.DimAlpha <= FocusDimTargetAlpha {
		t.Fatalf("expected intermediate dimAlpha, got %v", snap.DimAlpha)
	}
	if midCam.Target.X <= startCam.Target.X {
		t.Fatalf("expected camera target X to glide toward 2.0, got %+v", midCam.Target)
	}

	// End of glide.
	endCam, updated, still := fc.Step(t0.Add(FocusGlideDuration + time.Millisecond))
	if !updated || still {
		t.Fatalf("expected finished glide, got updated=%v still=%v", updated, still)
	}
	if math.Abs(endCam.Target.X-2.0) > 1e-6 {
		t.Fatalf("expected target X=2.0, got %v", endCam.Target.X)
	}

	// Unfocus back to startCam.
	if !fc.Unfocus(endCam, t0.Add(time.Second)) {
		t.Fatal("expected Unfocus to succeed")
	}
	retCam, _, still := fc.Step(t0.Add(time.Second + FocusGlideDuration + time.Millisecond))
	if still || fc.Active() {
		t.Fatalf("expected inactive after unfocus completes")
	}
	if math.Abs(retCam.Distance-startCam.Distance) > 1e-6 {
		t.Fatalf("expected return camera distance %v, got %v", startCam.Distance, retCam.Distance)
	}
}

func TestClampSplitWorkspaceWidthsAndQuadLayout(t *testing.T) {
	l, r, ratio := ClampSplitWorkspaceWidths(1000, 6, 0.99, 1.0)
	if ratio > 0.75 || l+r != 994 {
		t.Fatalf("expected clamped ratio <= 0.75 and sum=994, got l=%d r=%d ratio=%v", l, r, ratio)
	}

	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(800, 600)),
	}
	th := theme.New()
	seen := 0
	LayoutQuadGrid(gtx, th, func(_ layout.Context, idx, w, h int) {
		seen++
		if w <= 0 || h <= 0 {
			t.Errorf("quad pane %d has invalid size %dx%d", idx, w, h)
		}
	})
	if seen != 4 {
		t.Fatalf("expected 4 quad panes, saw %d", seen)
	}

	// Preview3D.LayoutSpecCard smoke test (no panic, material-free).
	p := NewPreview3D()
	var clk widget.Clickable
	dims := p.LayoutSpecCard(gtx, th, "Test Part", []SpecRow{{Label: "Mass", Value: "12.0 kg"}}, "Add Part", &clk, nil)
	if dims.Size.X != 800 || dims.Size.Y != 600 {
		t.Fatalf("unexpected spec card dims: %+v", dims.Size)
	}
}
