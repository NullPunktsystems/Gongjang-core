package studio

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func sampleQuadMesh(compID uint32) *scene.MeshBuffer {
	mb := &scene.MeshBuffer{
		Positions: []float32{
			0, -1, 0,
			4, -1, 0,
			4, 1, 0,
			0, 1, 0,
		},
		Normals: []float32{
			0, 0, 1,
			0, 0, 1,
			0, 0, 1,
			0, 0, 1,
		},
		Indices:     []uint32{0, 1, 2, 0, 2, 3},
		ComponentID: []uint32{compID, compID},
		PanelID:     []uint32{1, 2},
	}
	mb.ComputeBBox()
	return mb
}

func TestValidateOptions(t *testing.T) {
	opts, err := ValidateOptions(DefaultOptions())
	if err != nil {
		t.Fatalf("DefaultOptions failed validation: %v", err)
	}
	if opts.Width != 1280 || opts.Height != 720 || opts.Samples != 64 {
		t.Fatalf("unexpected normalized defaults: %+v", opts)
	}

	if _, err := ValidateOptions(Options{Preset: "invalid"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("expected ErrInvalidOptions for bad preset, got %v", err)
	}
	if _, err := ValidateOptions(Options{Device: "tpu"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("expected ErrInvalidOptions for bad device, got %v", err)
	}
	if _, err := ValidateOptions(Options{OutPath: "../escape.png"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("expected ErrInvalidOptions for path traversal, got %v", err)
	}
	if _, err := ValidateOptions(Options{OutPath: "out.jpg"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("expected ErrInvalidOptions for non-png extension, got %v", err)
	}
}

func TestLightingRigsAndTurntableCamera(t *testing.T) {
	bb := math3d.BBox3{
		Min: math3d.Vec3{X: 0, Y: -5, Z: -1},
		Max: math3d.Vec3{X: 12, Y: 5, Z: 3},
	}
	for _, p := range []Preset{PresetStudioDark, PresetHangarDaylight, PresetTarmacSunset, PresetXRayCutaway} {
		rig := BuildLightingRig(p, bb)
		if len(rig.Lights) == 0 {
			t.Fatalf("preset %q produced 0 lights", p)
		}
		if rig.FloorZ >= bb.Min.Z {
			t.Fatalf("preset %q floor Z (%.2f) should sit below bbox Min.Z (%.2f)", p, rig.FloorZ, bb.Min.Z)
		}
	}

	cam := ResolveCamera(camera.State{}, bb, 1280, 720)
	if cam.FOVDeg <= 0 || cam.Far <= cam.Near {
		t.Fatalf("invalid resolved camera: %+v", cam)
	}
	turntable := TurntableCameraRig(bb, 6, 20.0, 1280, 720)
	if len(turntable) != 6 {
		t.Fatalf("turntable len = %d, want 6", len(turntable))
	}
}

func TestComposeSceneCutawayGizmoDecalsAndOBJExport(t *testing.T) {
	base := &scene.Scene{
		Primary:   sampleQuadMesh(1),
		CompNames: map[uint32]string{1: "main_wing"},
		HardwareParts: []scene.MovingPartMesh{
			{Mesh: sampleQuadMesh(100), Role: "avionic_bay"},
		},
	}

	composed := ComposeScene(base, ComposeOptions{
		Cutaway: &CutawayPlane{
			Origin:  math3d.Vec3{X: 2, Y: 0, Z: 0},
			Normal:  math3d.Vec3{X: 1, Y: 0, Z: 0}, // keep X >= 2
			Enabled: true,
		},
		Gizmo: &scene.GizmoState{Visible: true, Origin: math3d.Vec3{X: 2, Y: 0, Z: 0}},
		Decals: []livery.DecalSpec{
			{ID: "badge", Kind: livery.DecalRoundelTactical, Surface: livery.SurfaceWingUpper},
		},
		FailingComps: map[uint32]bool{1: true},
	})

	if composed.Primary.TriangleCount() == 0 {
		t.Fatal("cutaway clipped away all triangles; expected half retained")
	}
	if composed.Primary.BBox.Min.X < 1.99 {
		t.Fatalf("cutaway Min.X = %.3f, want >= 2.0", composed.Primary.BBox.Min.X)
	}
	if composed.Gizmo == nil || composed.Gizmo.Scale <= 0 {
		t.Fatalf("expected auto-scaled gizmo, got %+v", composed.Gizmo)
	}
	if composed.Livery == nil || len(composed.Livery.Decals) != 1 {
		t.Fatalf("expected 1 merged decal on Livery")
	}

	var buf bytes.Buffer
	tris, mats, err := ExportSceneOBJ(&buf, composed, false)
	if err != nil {
		t.Fatalf("ExportSceneOBJ failed: %v", err)
	}
	if tris < 3 {
		t.Fatalf("expected >= 3 exported triangles, got %d", tris)
	}
	objText := buf.String()
	if !strings.Contains(objText, "usemtl "+MatClashCrimson) || !strings.Contains(objText, "usemtl "+MatAvionicAnodized) {
		t.Fatalf("expected clash crimson and avionic anodized materials in OBJ, got mats=%v", mats)
	}

	script := BuildBlenderScript("/tmp/in.obj", "/tmp/out.png", DefaultOptions(), ResolveCamera(camera.State{}, SceneBounds(composed), 1280, 720), BuildLightingRig(PresetStudioDark, SceneBounds(composed)))
	if !strings.Contains(script, "CYCLES") || !strings.Contains(script, "StudioCam") {
		t.Fatalf("Blender script missing expected CYCLES/StudioCam setup")
	}
}
