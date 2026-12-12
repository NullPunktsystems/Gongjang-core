package video

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/colab"
)

type fakeColabRunner struct {
	calls [][]string
}

func (f *fakeColabRunner) Run(_ context.Context, _ string, args []string) (string, string, error) {
	f.calls = append(f.calls, append([]string(nil), args...))
	if len(args) >= 5 && args[0] == "cp" && strings.HasPrefix(args[3], ":") {
		// Simulate downloading showcase.mp4 to local destination.
		_ = os.WriteFile(args[4], []byte("FAKE_MP4_BYTES"), 0o600)
	}
	if len(args) > 0 && args[0] == "run" {
		return "VIDEO_DEVICE=OPTIX (NVIDIA L4)\nVIDEO_FRAME=12/24\nVIDEO_FRAME=24/24\n", "", nil
	}
	return "ok\n", "", nil
}

func (f *fakeColabRunner) RunStreaming(ctx context.Context, bin string, args []string, onStdoutLine func(line string)) (string, error) {
	stdout, stderr, err := f.Run(ctx, bin, args)
	if onStdoutLine != nil {
		for _, line := range strings.Split(stdout, "\n") {
			if line != "" {
				onStdoutLine(line)
			}
		}
	}
	return stderr, err
}

func TestPackBundleTarGzAndColabOffload(t *testing.T) {
	bundleDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(bundleDir, "render_video.py"), []byte("print('ok')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "video_manifest.json"), []byte(`{"fps":30}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. PackBundleTarGz deterministic archive check.
	tarPath := filepath.Join(t.TempDir(), "bundle.tar.gz")
	if err := PackBundleTarGz(bundleDir, tarPath); err != nil {
		t.Fatalf("PackBundleTarGz: %v", err)
	}
	f, err := os.Open(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, hdr.Name)
	}
	if len(names) != 2 || names[0] != "render_video.py" || names[1] != "video_manifest.json" {
		t.Fatalf("unexpected tar entries: %v", names)
	}

	// 2. ColabVideoBootstrapScript sanity.
	boot := ColabVideoBootstrapScript("", "")
	if !strings.Contains(boot, "render_video.py") || !strings.Contains(boot, "ensure_blender") {
		t.Fatal("bootstrap script missing expected Blender setup")
	}

	// 3. RunColabCyclesVideo with fake colab.Runner verifies full lifecycle + progress + cleanup.
	fake := &fakeColabRunner{}
	outMP4 := filepath.Join(t.TempDir(), "showcase.mp4")
	var lastFrame int
	res, err := RunColabCyclesVideo(context.Background(), ColabCyclesRequest{
		BundleDir:  bundleDir,
		OutMP4Path: outMP4,
		GPU:        colab.GPUL4,
		FrameCount: 24,
		Client:     &colab.Client{BinPath: "colab", Runner: fake},
		OnProgress: func(frame, _ int, _ string) {
			if frame > lastFrame {
				lastFrame = frame
			}
		},
	})
	if err != nil {
		t.Fatalf("RunColabCyclesVideo: %v", err)
	}
	if res.DeviceUsed != "OPTIX (NVIDIA L4)" || res.FileSizeBytes == 0 || lastFrame != 24 {
		t.Fatalf("unexpected Colab result: res=%+v lastFrame=%d", res, lastFrame)
	}
	if len(fake.calls) != 5 || fake.calls[4][0] != "rm" {
		t.Fatalf("expected 5 colab CLI calls ending in rm cleanup, got %v", fake.calls)
	}
}
