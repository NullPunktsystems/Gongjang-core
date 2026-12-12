package video

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

func makeUnitCubeMeshBuffer() *scene.MeshBuffer {
	mb := &scene.MeshBuffer{
		Positions: []float32{
			0, 0, 0, 1, 0, 0, 1, 1, 0, 0, 1, 0,
			0, 0, 1, 1, 0, 1, 1, 1, 1, 0, 1, 1,
		},
		Indices: []uint32{
			0, 2, 1, 0, 3, 2,
			4, 5, 6, 4, 6, 7,
			0, 1, 5, 0, 5, 4,
			2, 3, 7, 2, 7, 6,
			0, 4, 7, 0, 7, 3,
			1, 2, 6, 1, 6, 5,
		},
	}
	mb.ComputeBBox()
	return mb
}

func TestEvaluateShowcaseFrame_Full360AndMultiAxisMotion(t *testing.T) {
	t.Parallel()

	const samples = 120
	var (
		minFlap, maxFlap   = math.Inf(1), math.Inf(-1)
		minAil, maxAil     = math.Inf(1), math.Inf(-1)
		minElev, maxElev   = math.Inf(1), math.Inf(-1)
		minRud, maxRud     = math.Inf(1), math.Inf(-1)
		minSlat, maxSlat   = math.Inf(1), math.Inf(-1)
		minPitch, maxPitch = math.Inf(1), math.Inf(-1)
	)

	first := EvaluateShowcaseFrame(0.0, ChoreographyShowcase360)
	for i := 0; i < samples; i++ {
		tNorm := float64(i) / float64(samples)
		st := EvaluateShowcaseFrame(tNorm, ChoreographyShowcase360)
		minFlap = math.Min(minFlap, st.Channels.FlapDeg)
		maxFlap = math.Max(maxFlap, st.Channels.FlapDeg)
		minSlat = math.Min(minSlat, st.Channels.SlatDeg)
		maxSlat = math.Max(maxSlat, st.Channels.SlatDeg)
		minAil = math.Min(minAil, st.Channels.AileronDeg)
		maxAil = math.Max(maxAil, st.Channels.AileronDeg)
		minElev = math.Min(minElev, st.Channels.ElevatorDeg)
		maxElev = math.Max(maxElev, st.Channels.ElevatorDeg)
		minRud = math.Min(minRud, st.Channels.RudderDeg)
		maxRud = math.Max(maxRud, st.Channels.RudderDeg)
		minPitch = math.Min(minPitch, st.PitchDeg)
		maxPitch = math.Max(maxPitch, st.PitchDeg)
	}

	wrap := EvaluateShowcaseFrame(1.0, ChoreographyShowcase360)
	if math.Abs(wrap.YawDeg-first.YawDeg) > 1e-6 {
		t.Errorf("expected seamless yaw wrap at t=1.0: start=%.3f wrap=%.3f", first.YawDeg, wrap.YawDeg)
	}
	if maxFlap < 25 || minFlap > -5 {
		t.Errorf("expected flaps to sweep down & up, got [%.1f, %.1f]", minFlap, maxFlap)
	}
	if maxSlat < 18 {
		t.Errorf("expected slats to droop >= 18 deg, got max=%.1f", maxSlat)
	}
	if maxAil < 20 || minAil > -20 {
		t.Errorf("expected ailerons +-20 deg, got [%.1f, %.1f]", minAil, maxAil)
	}
	if maxElev < 18 || minElev > -18 {
		t.Errorf("expected elevators +-18 deg, got [%.1f, %.1f]", minElev, maxElev)
	}
	if maxRud < 20 || minRud > -20 {
		t.Errorf("expected rudders +-20 deg, got [%.1f, %.1f]", minRud, maxRud)
	}
	if maxPitch-minPitch < 20 {
		t.Errorf("expected camera elevation sweep >= 20 deg, got [%.1f, %.1f]", minPitch, maxPitch)
	}

	// Custom keyframe interpolation test
	kfs := []CameraKeyframe{
		{TimeNorm: 0.0, YawDeg: 0, PitchDeg: 10, ZoomMult: 1.0, FOVDeg: 30},
		{TimeNorm: 1.0, YawDeg: 180, PitchDeg: 30, ZoomMult: 0.8, FOVDeg: 40},
	}
	mid := EvaluateShowcaseFrame(0.5, ChoreographyKeyframes, kfs...)
	if math.Abs(mid.YawDeg-90.0) > 1e-5 || math.Abs(mid.PitchDeg-20.0) > 1e-5 {
		t.Errorf("keyframe midpoint = (yaw=%.2f, pitch=%.2f), want (90, 20)", mid.YawDeg, mid.PitchDeg)
	}
}

func TestValidateVideoOptions_RejectsInvalidAndTraversal(t *testing.T) {
	t.Parallel()

	trav := DefaultVideoOptions()
	trav.Backend = VideoBackendFFmpeg
	trav.OutPath = "../../etc/passwd.mp4"
	if _, err := ValidateVideoOptions(trav); err == nil {
		t.Fatal("expected error for path traversal")
	}

	badExt := DefaultVideoOptions()
	badExt.Backend = VideoBackendFFmpeg
	badExt.OutPath = "/tmp/out.avi"
	if _, err := ValidateVideoOptions(badExt); err == nil {
		t.Fatal("expected error for non-mp4 output extension")
	}

	odd := DefaultVideoOptions()
	odd.Width = 641
	odd.Height = 361
	norm, err := ValidateVideoOptions(odd)
	if err != nil {
		t.Fatalf("unexpected error for odd dims: %v", err)
	}
	if norm.Width != 640 || norm.Height != 360 {
		t.Errorf("expected even dims 640x360, got %dx%d", norm.Width, norm.Height)
	}
}

func TestStudioVideoRenderer_ExportBundle(t *testing.T) {
	t.Parallel()

	sc := &scene.Scene{
		Primary: makeUnitCubeMeshBuffer(),
		Livery: &livery.LiverySpec{
			Decals: []livery.DecalSpec{
				{
					ID:        "emblem_0",
					Surface:   livery.SurfaceWingUpper,
					AnchorCAD: math3d.Vec3{X: 0.5, Y: 0.5, Z: 1.0},
					SizeM:     [2]float64{0.4, 0.4},
					MirrorLR:  true,
					Opacity:   1.0,
					CustomPNG: []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
				},
			},
		},
	}

	parts := []ArticulatedPart{
		{
			Name:        "flap_right",
			Material:    "mat_stealth_ram",
			Kind:        "flap",
			Side:        1.0,
			HingeOrigin: math3d.Vec3{X: 1, Y: 0.5, Z: 0.5},
			HingeAxis:   math3d.Vec3{X: 0, Y: 1, Z: 0},
			Mesh:        makeUnitCubeMeshBuffer(),
			AngleFn:     func(st ShowcaseFrameState) float64 { return st.Channels.FlapDeg },
		},
	}

	dir := t.TempDir()
	opts := DefaultVideoOptions()
	opts.Title = "Test-Vehicle-X"
	opts.Backend = VideoBackendBundle
	opts.DurationSec = 2.0
	opts.FPS = 12
	opts.OutPath = dir

	renderer := NewStudioVideoRenderer(nil)
	res, err := renderer.Render(context.Background(), sc, parts, opts)
	if err != nil {
		t.Fatalf("Render(bundle) failed: %v", err)
	}
	if res.FrameCount != 24 {
		t.Fatalf("expected 24 frames, got %d", res.FrameCount)
	}
	if res.SurfaceCount != 1 {
		t.Fatalf("expected 1 articulated surface, got %d", res.SurfaceCount)
	}

	rawManifest, err := os.ReadFile(filepath.Join(dir, "video_manifest.json"))
	if err != nil {
		t.Fatalf("read video_manifest.json: %v", err)
	}
	var mf VideoManifest
	if err := json.Unmarshal(rawManifest, &mf); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if len(mf.Frames) != 24 || len(mf.Surfaces) != 1 || len(mf.Decals) != 1 {
		t.Fatalf("unexpected manifest counts: frames=%d surfaces=%d decals=%d", len(mf.Frames), len(mf.Surfaces), len(mf.Decals))
	}

	objBytes, err := os.ReadFile(filepath.Join(dir, "scene.obj"))
	if err != nil {
		t.Fatalf("read scene.obj: %v", err)
	}
	if !strings.Contains(string(objBytes), "o flap_right\n") {
		t.Error("scene.obj missing articulated part object flap_right")
	}

	scriptBytes, err := os.ReadFile(filepath.Join(dir, "render_video.py"))
	if err != nil {
		t.Fatalf("read render_video.py: %v", err)
	}
	if !strings.Contains(string(scriptBytes), "configure_cycles") {
		t.Error("render_video.py missing configure_cycles")
	}
}

func TestStudioVideoRenderer_RenderFramesAndCancel(t *testing.T) {
	t.Parallel()

	sc := &scene.Scene{Primary: makeUnitCubeMeshBuffer()}
	mockRenderer := FrameRendererFunc(func(_ context.Context, _ *scene.Scene, _ camera.State, w, h int, st ShowcaseFrameState) (*image.RGBA, error) {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		c := color.RGBA{R: uint8(math.Mod(st.YawDeg, 255)), G: 120, B: 200, A: 255}
		img.SetRGBA(0, 0, c)
		return img, nil
	})

	dir := t.TempDir()
	opts := DefaultVideoOptions()
	opts.Backend = VideoBackendFrames
	opts.Width = 64
	opts.Height = 64
	opts.FPS = 6
	opts.DurationSec = 1.0
	opts.OutPath = dir

	studio := NewStudioVideoRenderer(mockRenderer)
	res, err := studio.Render(context.Background(), sc, nil, opts)
	if err != nil {
		t.Fatalf("Render(frames): %v", err)
	}
	if res.FrameCount != 6 {
		t.Fatalf("FrameCount = %d, want 6", res.FrameCount)
	}

	f, err := os.Open(filepath.Join(dir, "frame_0000.png"))
	if err != nil {
		t.Fatalf("open frame_0000.png: %v", err)
	}
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatalf("decode frame_0000.png: %v", err)
	}
	if img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
		t.Errorf("frame bounds = %v, want 64x64", img.Bounds())
	}

	// Verify cancelled context fails fast.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := studio.Render(ctx, sc, nil, opts); err == nil {
		t.Error("expected error on cancelled context")
	}
}
