package viewport

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/op"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestFocusControllerUsesFitBBoxAspect28Deg(t *testing.T) {
	t.Parallel()

	bb := math3d.BBox3{
		Min: math3d.Vec3{X: -3, Y: -2, Z: -1},
		Max: math3d.Vec3{X: 5, Y: 4, Z: 3},
	}
	t0 := time.Unix(2000, 0)

	for _, aspect := range []float64{16.0 / 9.0, 1.0, 0.5} {
		startCam := camera.DefaultIso()
		startCam.FOVDeg = 28.0
		wantCam := startCam
		wantCam.FitBBoxAspect(bb, aspect)

		fc := NewFocusController()
		ok := fc.FocusWithAspect(startCam, FocusTarget{BBox: bb, CompID: 9}, aspect, t0)
		if !ok {
			t.Fatalf("aspect=%.2f: FocusWithAspect failed", aspect)
		}
		endCam, _, still := fc.Step(t0.Add(FocusGlideDuration + time.Millisecond))
		if still {
			t.Fatalf("aspect=%.2f: glide should be complete", aspect)
		}
		if math.Abs(endCam.Distance-wantCam.Distance) > 1e-6 {
			t.Fatalf("aspect=%.2f: Distance=%.4f want %.4f", aspect, endCam.Distance, wantCam.Distance)
		}
		if math.Abs(endCam.OrthoHalfH-wantCam.OrthoHalfH) > 1e-6 {
			t.Fatalf("aspect=%.2f: OrthoHalfH=%.4f want %.4f", aspect, endCam.OrthoHalfH, wantCam.OrthoHalfH)
		}
	}
}

func TestGizmoAxisYUnifiedGreen(t *testing.T) {
	t.Parallel()

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		pal := NewCadOverlayPalette(th)
		if pal.AxisY != th.Pal.AxisY {
			t.Fatalf("dark=%v: pal.AxisY=%+v want th.Pal.AxisY=%+v", dark, pal.AxisY, th.Pal.AxisY)
		}
		styles := gizmoAxisStyles(pal)
		if styles[1].col != th.Pal.AxisY {
			t.Fatalf("dark=%v: gizmo +Y style=%+v want %+v", dark, styles[1].col, th.Pal.AxisY)
		}
		if !(styles[1].col.G > styles[1].col.R && styles[1].col.G > styles[1].col.B) {
			t.Fatalf("dark=%v: gizmo +Y color must be green, got %+v", dark, styles[1].col)
		}
	}
}

func TestGizmoEdgeOnShaftCullingAndPlaneDepthSort(t *testing.T) {
	t.Parallel()

	cam := topCamera() // looking straight down -Z, so Z axis is edge-on (|dot| > 0.94)
	gMove := ResolveGizmoGeometry(GizmoSpec{Mode: GizmoMove}, cam, testW, testH)
	if gMove.TipOK[2] || gMove.BadgeOK[2] {
		t.Fatalf("expected edge-on Z shaft culled in top view, got TipOK=%v BadgeOK=%v", gMove.TipOK, gMove.BadgeOK)
	}
	if !gMove.TipOK[0] || !gMove.TipOK[1] {
		t.Fatalf("expected X and Y shafts visible in top view, got TipOK=%v", gMove.TipOK)
	}

	quads := gMove.PlaneQuads(cam, testW, testH)
	if !quads[0].OK {
		t.Fatalf("expected XY plane quad visible in top view")
	}
	if quads[1].OK || quads[2].OK {
		t.Fatalf("expected edge-on XZ and YZ quads culled in top view, got %+v", quads)
	}

	gScale := ResolveGizmoGeometry(GizmoSpec{Mode: GizmoScale}, cam, testW, testH)
	if gScale.ScaleTipOK[2] || gScale.ScaleTipOK[5] {
		t.Fatalf("expected edge-on +Z/-Z scale handles culled in top view, got %v", gScale.ScaleTipOK)
	}
}

func TestGizmoScaleUniformXYZHandle(t *testing.T) {
	t.Parallel()

	cam := camera.DefaultIso()
	g := ResolveGizmoGeometry(GizmoSpec{Mode: GizmoScale}, cam, testW, testH)
	hit, ok := HitTestGizmo(g, cam, g.OriginPt, testW, testH)
	if !ok || hit != GizmoHitScaleUniform {
		t.Fatalf("expected GizmoHitScaleUniform at OriginPt, got hit=%d ok=%v", hit, ok)
	}
	if got := GizmoAxisLabel(GizmoHitScaleUniform); got != "XYZ" {
		t.Fatalf("GizmoAxisLabel(GizmoHitScaleUniform) = %q, want XYZ", got)
	}

	th := theme.New()
	var ops op.Ops
	DrawGizmo(gtxFor(&ops, input.Source{}, testW, testH), th, g, cam, testW, testH, GizmoHitScaleUniform, GizmoHitNone)
}

func TestGizmoEdgeOnRotateSignStability(t *testing.T) {
	t.Parallel()

	origin := math3d.Vec3{}
	axisZ := math3d.Vec3{Z: 1}
	prevPos := f32.Pt(400, 300)
	curPos := f32.Pt(420, 300)

	var prevDeg float64
	for i, pitch := range []float64{-0.15, -0.05, -0.005, 0.0, 0.005, 0.05, 0.15} {
		cam := camera.DefaultIso()
		cam.YawRad = math.Pi / 2 // looking from +Y toward origin
		cam.PitchRad = pitch
		dDeg := ComputeGizmoRingRotateDeg(cam, origin, axisZ, prevPos, curPos, testW, testH, false)
		if math.IsNaN(dDeg) || math.IsInf(dDeg, 0) || math.Abs(dDeg) < 1.0 {
			t.Fatalf("pitch=%.3f: invalid edge-on rotate delta %.4f", pitch, dDeg)
		}
		if i > 0 && dDeg*prevDeg <= 0 {
			t.Fatalf("pitch=%.3f: sign flip across edge-on ring (prev=%.4f, cur=%.4f)", pitch, prevDeg, dDeg)
		}
		prevDeg = dDeg
	}
}

func TestGizmoDeltaPillFormattingAndDraw(t *testing.T) {
	t.Parallel()

	th := theme.New()
	rotTxt := FormatGizmoDelta(GizmoRotate, GizmoHitAxisZ, 15.0, th)
	if !strings.Contains(rotTxt, "+15.0 deg") {
		t.Fatalf("unexpected rotate delta: %q", rotTxt)
	}
	scaleTxt := FormatGizmoDelta(GizmoScale, GizmoHitScaleUniform, 1.25, th)
	if !strings.Contains(scaleTxt, "XYZ") || !strings.Contains(scaleTxt, "x1.25") {
		t.Fatalf("unexpected scale delta: %q", scaleTxt)
	}
	moveTxt := FormatGizmoDelta(GizmoMove, GizmoHitAxisX, 0.5, th)
	if !strings.Contains(moveTxt, "+X") || !strings.Contains(moveTxt, "+") {
		t.Fatalf("unexpected move delta: %q", moveTxt)
	}

	var ops op.Ops
	DrawGizmoDeltaPill(gtxFor(&ops, input.Source{}, testW, testH), th, f32.Pt(300, 200), rotTxt, image.Rect(0, 0, testW, testH))
}

func TestCanvasControllerOnSecondaryClick(t *testing.T) {
	t.Parallel()

	var cc CanvasController
	var router input.Router
	bounds := image.Rect(0, 0, 400, 300)
	secClicks := 0
	pans := 0

	cb := CanvasCallbacks{
		OnSecondaryClick: func(_ f32.Point, _ key.Modifiers, _ time.Time) { secClicks++ },
		OnPan:            func(_, _ float64) { pans++ },
	}
	frame := func(evs ...pointer.Event) {
		for _, e := range evs {
			router.Queue(e)
		}
		var ops op.Ops
		cc.HandleEvents(gtxFor(&ops, router.Source(), 400, 300), bounds, cb)
		router.Frame(&ops)
	}

	frame()
	// Stationary right-click -> OnSecondaryClick fires, no pan.
	frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonSecondary, Position: f32.Pt(100, 100)},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonSecondary, Position: f32.Pt(101, 100)},
	)
	if secClicks != 1 || pans != 0 {
		t.Fatalf("stationary right-click: secClicks=%d pans=%d, want 1, 0", secClicks, pans)
	}

	// Right-drag beyond threshold -> OnPan fires, OnSecondaryClick does NOT fire.
	frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonSecondary, Position: f32.Pt(100, 100)},
		pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonSecondary, Position: f32.Pt(140, 120)},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonSecondary, Position: f32.Pt(140, 120)},
	)
	if secClicks != 1 || pans == 0 {
		t.Fatalf("right-drag: secClicks=%d pans=%d, want 1, >0", secClicks, pans)
	}
}
