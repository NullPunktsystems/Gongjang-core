package overlays

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestProjectWorldToScreenAndViewCubeFaces(t *testing.T) {
	t.Parallel()

	cam := camera.DefaultIso()
	pt, ok := ProjectWorldToScreen(cam, math3d.Vec3{}, 1280, 720)
	if !ok {
		t.Fatalf("expected world origin to project visibly")
	}
	if math.Abs(float64(pt.X)-640) > 2 || math.Abs(float64(pt.Y)-360) > 2 {
		t.Fatalf("expected origin near viewport center (640,360), got %v", pt)
	}

	faces, _ := ProjectViewCubeFaces(cam, 156, 74)
	if len(faces) == 0 || len(faces) > 3 {
		t.Fatalf("expected 1..3 front-facing ViewCube faces in iso view, got %d", len(faces))
	}
	topFace := faces[len(faces)-1]
	hit, ok := HitTestFace(faces, topFace.Center)
	if !ok || hit.Name != topFace.Name {
		t.Fatalf("expected HitTestFace to hit %s at its center, got ok=%v hit=%s", topFace.Name, ok, hit.Name)
	}
	if _, ok := HitTestFace(faces, f32.Pt(-50, -50)); ok {
		t.Fatalf("expected outside point to miss ViewCube")
	}
}

func TestSnapAnimatorInterpolatesToPreset(t *testing.T) {
	t.Parallel()

	cam := camera.DefaultIso()
	var anim SnapAnimator
	t0 := time.Unix(1000, 0)
	anim.Start(cam, camera.PresetFront, t0)

	if !anim.Step(&cam, t0.Add(110*time.Millisecond)) {
		t.Fatalf("expected animation to remain active at midpoint")
	}
	if anim.Step(&cam, t0.Add(300*time.Millisecond)) {
		t.Fatalf("expected animation to finish after duration")
	}
	if cam.Proj != camera.Orthographic {
		t.Fatalf("expected final projection Orthographic for PresetFront, got %v", cam.Proj)
	}
}

func TestOverlayHUDHeadlessLayout(t *testing.T) {
	t.Parallel()

	th := theme.New()
	hud := NewOverlayHUD()
	hud.Cube.SetForcedHoverFace("TOP")

	st := OverlayState{
		Camera:          camera.DefaultIso(),
		ShowOriginTriad: true,
		Ruler: RulerState{
			Active: true,
			HasA:   true,
			HasB:   true,
			PointA: math3d.Vec3{X: 0, Y: 0, Z: 0},
			PointB: math3d.Vec3{X: 2, Y: 0, Z: 0},
		},
		SectionCut: SectionCutState{
			Active:    true,
			Axis:      "X",
			OffsetM:   1.25,
			OnDisable: func() {},
		},
		Gizmo: GizmoReadout{
			Active:    true,
			Mode:      "TRANSLATE",
			Space:     "LOCAL",
			SnapLabel: "0.05 m",
		},
		Stats: FrameStats{
			Show:        true,
			FPS:         60.0,
			FrameTimeMs: 4.2,
			Backend:     "vulkan",
		},
	}

	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1280, 720)),
	}

	dims := hud.Layout(gtx, th, st, 1280, 720)
	if dims.Size.X != 1280 || dims.Size.Y != 720 {
		t.Fatalf("expected 1280x720 dims, got %v", dims.Size)
	}

	th.ToggleTheme()
	ops.Reset()
	dims = hud.Layout(gtx, th, st, 1280, 720)
	if dims.Size.X != 1280 || dims.Size.Y != 720 {
		t.Fatalf("daylight expected 1280x720 dims, got %v", dims.Size)
	}
}

func TestViewCubeRepeatClickOppositeFlipAndDragOrbit(t *testing.T) {
	t.Parallel()

	if OppositePreset(camera.PresetTop) != camera.PresetBottom {
		t.Fatalf("OppositePreset(TOP) != BOT")
	}
	if OppositePreset(camera.PresetLeft) != camera.PresetRight {
		t.Fatalf("OppositePreset(PORT) != STBD")
	}
	if OppositePreset(camera.PresetFront) != camera.PresetRear {
		t.Fatalf("OppositePreset(FRONT) != AFT")
	}

	th := theme.New()
	var vc ViewCube
	var router input.Router
	cam := camera.DefaultIso()
	cam.Snap(camera.PresetTop)

	if !CameraMatchesPreset(cam, camera.PresetTop) {
		t.Fatalf("expected snapped top camera to match PresetTop")
	}

	var snapped []camera.Preset
	var orbited bool
	cb := ViewCubeCallbacks{
		OnSnapPreset: func(p camera.Preset) { snapped = append(snapped, p) },
		OnOrbit: func(dYaw, dPitch float64) {
			if dYaw != 0 || dPitch != 0 {
				orbited = true
			}
		},
	}

	frame := func(evs ...pointer.Event) {
		for _, e := range evs {
			router.Queue(e)
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 720)),
		}
		vc.Layout(gtx, th, cam, 1280, 720, cb)
		router.Frame(&ops)
	}

	// ViewCube sits at ox = 1280 - 164 - 10 = 1106, oy = 10.
	faces, _ := ProjectViewCubeFaces(cam, 164, 74)
	if len(faces) == 0 {
		t.Fatal("expected visible TOP face")
	}
	topPt := f32.Pt(1106+faces[0].Center.X, 10+faces[0].Center.Y)

	frame()
	// Repeat-clicking the already-active TOP face flips to BOT.
	frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: topPt},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: topPt},
	)
	if len(snapped) != 1 || snapped[0] != camera.PresetBottom {
		t.Fatalf("repeat-click TOP snapped=%v, want [bottom]", snapped)
	}

	// Dragging on the ViewCube invokes OnOrbit without snapping.
	frame(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: topPt},
		pointer.Event{Kind: pointer.Move, Buttons: pointer.ButtonPrimary, Position: f32.Pt(topPt.X+25, topPt.Y+15)},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: f32.Pt(topPt.X+25, topPt.Y+15)},
	)
	if !orbited {
		t.Fatalf("expected ViewCube drag to invoke OnOrbit")
	}
	if len(snapped) != 1 {
		t.Fatalf("drag must not trigger face snap, got snapped=%v", snapped)
	}
}
