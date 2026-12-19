package dnd

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gioapp "github.com/NullPunktsystems/santokki/app"
	"github.com/NullPunktsystems/santokki/io/transfer"
)

func TestParseDropPayloadSecurity(t *testing.T) {
	paths, err := ParseDropPayload("# comment\r\nfile:///tmp/test%20file.step\r\n/tmp/part.stl\n")
	if err != nil {
		t.Fatalf("ParseDropPayload valid: %v", err)
	}
	if len(paths) != 2 || paths[0] != "/tmp/test file.step" || paths[1] != "/tmp/part.stl" {
		t.Fatalf("unexpected paths: %#v", paths)
	}

	badPayloads := []string{
		"",
		"   \n# only comments",
		"/tmp/bad\x00.step",
		"file:///tmp/bad%00.step",
		"http://evil.example/a.step",
		"file://remote-host/share/a.step",
		"/tmp/../etc/passwd.step",
		"javascript:alert(1)",
	}
	for _, raw := range badPayloads {
		if _, err := ParseDropPayload(raw); err == nil {
			t.Errorf("expected error for payload %q", raw)
		}
	}
}

func TestValidateAndClassifyDropAndBuiltins(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()

	stepPath := filepath.Join(dir, "part.step")
	if err := os.WriteFile(stepPath, []byte("ISO-10303-21;\nHEADER;\nENDSEC;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pngPath := filepath.Join(dir, "ref.png")
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 16, 12))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pngPath, pngBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "escape.step")
	if err := os.WriteFile(outsideFile, []byte("ISO-10303-21;\nHEADER;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkPath := filepath.Join(dir, "link.step")
	if err := os.Symlink(outsideFile, symlinkPath); err != nil {
		t.Fatal(err)
	}

	reg := ExtensionRegistry{
		".step": {
			Action:   "import_cad",
			MaxBytes: MaxDropCADBytes,
			Validate: func(path string, maxBytes int64, _ bool) (any, error) {
				return nil, ValidateCADHeader(path, ".step", maxBytes, 0)
			},
		},
		".png": {
			Action:   "import_png",
			MaxBytes: MaxDropPNGBytes,
			Validate: func(path string, maxBytes int64, _ bool) (any, error) {
				return ValidatePNGFile(path, maxBytes)
			},
		},
	}

	opts := DropValidationOptions{AllowedRoot: dir, Extensions: reg}
	drop, err := ValidateAndClassifyDrop(stepPath, opts)
	if err != nil || drop.Action != "import_cad" {
		t.Fatalf("step drop failed: drop=%+v err=%v", drop, err)
	}
	pngDrop, err := ValidateAndClassifyDrop(pngPath, opts)
	if err != nil {
		t.Fatalf("png drop failed: %v", err)
	}
	cfg, ok := pngDrop.Parsed.(image.Config)
	if !ok || cfg.Width != 16 || cfg.Height != 12 {
		t.Fatalf("unexpected png config: %#v", pngDrop.Parsed)
	}
	if _, err := ValidateAndClassifyDrop(symlinkPath, opts); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
}

func TestRouterConcurrentEnqueueCancelCloseRace(t *testing.T) {
	dir := t.TempDir()
	stepPath := filepath.Join(dir, "mesh.step")
	if err := os.WriteFile(stepPath, []byte("ISO-10303-21;\nHEADER;\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var handled atomic.Uint64
	doneCh := make(chan struct{}, 8)
	reg := ExtensionRegistry{
		".step": {
			Action:   "import_cad",
			MaxBytes: MaxDropCADBytes,
			Validate: func(path string, maxBytes int64, _ bool) (any, error) {
				return nil, ValidateCADHeader(path, ".step", maxBytes, 0)
			},
		},
	}

	r := NewRouter(RouterConfig{
		QueueCapacity: 16,
		Validation:    DropValidationOptions{AllowedRoot: dir, Extensions: reg},
		Handlers: DropHandlers{
			ByAction: map[DropActionKind]DropHandler{
				"import_cad": func(ctx context.Context, drop ValidatedDrop) error {
					handled.Add(1)
					select {
					case doneCh <- struct{}{}:
					default:
					}
					return nil
				},
			},
		},
	})

	// Test Gio URLEvent and transfer.DataEvent dispatch.
	u, _ := url.Parse("file://" + stepPath)
	if !DispatchOSWindowEvent(r, gioapp.URLEvent{URL: u}) {
		t.Fatal("expected URLEvent to be handled")
	}
	if !DispatchOSWindowEvent(r, transfer.DataEvent{
		Type: "text/uri-list",
		Open: func() io.ReadCloser {
			return io.NopCloser(bytes.NewBufferString("file://" + stepPath + "\n"))
		},
	}) {
		t.Fatal("expected transfer.DataEvent to be handled")
	}

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for drop handler")
	}

	// Hammer concurrent Enqueue + CancelActive + Snapshot + Close under -race.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = r.EnqueuePath(stepPath)
				_ = r.Snapshot()
				if j%7 == 0 {
					r.CancelActive()
				}
			}
		}()
	}
	r.Close()
	wg.Wait()

	if err := r.EnqueuePath(stepPath); err != ErrDropRouterClosed {
		t.Fatalf("EnqueuePath after Close = %v, want ErrDropRouterClosed", err)
	}
	if handled.Load() == 0 {
		t.Fatal("expected at least one handled drop")
	}
}

func BenchmarkParseDropPayload(b *testing.B) {
	payload := "file:///home/user/projects/sample%20part.step\r\nfile:///home/user/projects/ref.png\r\n"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = ParseDropPayload(payload)
	}
}
