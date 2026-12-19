package video

import (
	"context"
	"errors"
	"image"
	"math"
	"os"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
)

func TestValidateTurntableOptions(t *testing.T) {
	opts, err := ValidateTurntableOptions(TurntableOptions{Width: 641, Height: 361, DurationSec: 1.0, FPS: 10})
	if err != nil {
		t.Fatalf("ValidateTurntableOptions: %v", err)
	}
	if opts.Width != 640 || opts.Height != 360 || TurntableFrameCount(opts) != 10 {
		t.Fatalf("unexpected normalized opts: %+v", opts)
	}
	if _, err := ValidateTurntableOptions(TurntableOptions{OutPath: "../escape.mp4"}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("expected ErrInvalidOptions on path traversal, got %v", err)
	}
	badCam := camera.DefaultIso()
	badCam.Distance = math.NaN()
	if _, err := ValidateTurntableOptions(TurntableOptions{HasBaseCamera: true, BaseCamera: badCam}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("expected ErrInvalidOptions on NaN camera, got %v", err)
	}
}

func TestGenerateTurntableFramesCustomRenderer(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	progressCalls := 0
	paths, outDir, err := GenerateTurntableFrames(context.Background(), nil, dir, TurntableOptions{
		Width:       64,
		Height:      64,
		FPS:         4,
		DurationSec: 0.5,
		FrameRenderer: func(_ context.Context, _, _ int, _ camera.State, _ ShowcaseFrameState) (*image.RGBA, error) {
			return img, nil
		},
		OnProgress: func(frame, total int, stage string) {
			progressCalls++
		},
	})
	if err != nil {
		t.Fatalf("GenerateTurntableFrames: %v", err)
	}
	if outDir != dir || len(paths) != 2 || progressCalls != 2 {
		t.Fatalf("unexpected outputs: dir=%q paths=%d progress=%d", outDir, len(paths), progressCalls)
	}
	for _, p := range paths {
		if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
			t.Fatalf("missing frame %q: err=%v", p, err)
		}
	}
}

func TestGenerateTurntableFramesNilRendererImageErrors(t *testing.T) {
	dir := t.TempDir()
	_, _, err := GenerateTurntableFrames(context.Background(), nil, dir, TurntableOptions{
		Width:       64,
		Height:      64,
		FPS:         2,
		DurationSec: 0.5,
		FrameRenderer: func(_ context.Context, _, _ int, _ camera.State, _ ShowcaseFrameState) (*image.RGBA, error) {
			return nil, nil
		},
	})
	if err == nil {
		t.Fatal("expected error when custom FrameRenderer returns nil image")
	}
}
