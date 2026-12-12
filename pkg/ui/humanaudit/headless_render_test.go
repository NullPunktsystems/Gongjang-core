package humanaudit

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestClampScreenshotDims(t *testing.T) {
	t.Parallel()

	w, h := ClampScreenshotDims(0, -10, 0, 0)
	if w != DefaultViewportW || h != DefaultViewportH {
		t.Fatalf("defaults: got (%d,%d), want (%d,%d)", w, h, DefaultViewportW, DefaultViewportH)
	}

	w2, h2 := ClampScreenshotDims(4000, 4000, 1280, 800)
	if w2 > MaxScreenshotDim || h2 > MaxScreenshotDim || int64(w2)*int64(h2) > int64(MaxScreenshotPx) {
		t.Fatalf("clamped dims (%d,%d) exceed limits", w2, h2)
	}

	w3, h3 := ClampScreenshotDims(1440, 900, 1280, 800)
	if w3 != 1440 || h3 != 900 {
		t.Fatalf("in-bounds dims changed: got (%d,%d), want (1440,900)", w3, h3)
	}
}

func TestSaveOrEncodePNG(t *testing.T) {
	t.Parallel()

	pngPayload := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	outPath := filepath.Join(t.TempDir(), "shot.png")

	saved, b64, n, err := SaveOrEncodePNG(pngPayload, outPath, true)
	if err != nil {
		t.Fatalf("SaveOrEncodePNG: %v", err)
	}
	if n != len(pngPayload) || saved == "" {
		t.Fatalf("unexpected result: saved=%q n=%d", saved, n)
	}
	dec, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || string(dec) != string(pngPayload) {
		t.Fatalf("base64 round-trip mismatch")
	}
	onDisk, err := os.ReadFile(saved)
	if err != nil || string(onDisk) != string(pngPayload) {
		t.Fatalf("saved file mismatch: err=%v", err)
	}

	// Outside temp root rejected.
	if _, _, _, err := SaveOrEncodePNG(pngPayload, "/etc/evil.png", false); err == nil {
		t.Fatalf("expected /etc/evil.png to be rejected")
	}
	// Empty payload rejected.
	if _, _, _, err := SaveOrEncodePNG(nil, outPath, false); err == nil {
		t.Fatalf("expected empty payload error")
	}
}
