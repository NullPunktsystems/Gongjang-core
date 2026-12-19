package humanaudit

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	png "github.com/NullPunktsystems/Gongjang-core/pkg/fastpng"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/santokki/gpu/headless"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

const (
	// Standard human-mode audit bounds shared across Aperture, Trace, Keel, and Camber.
	MaxBatchSteps           = 64
	MaxDragSteps            = 200
	MaxScreenshotDim        = 2560
	MaxScreenshotPx         = 2560 * 1440
	DefaultViewportW        = 1280
	DefaultViewportH        = 800
	RendererBackendHeadless = "gio-headless-gpu"
)

// ClampScreenshotDims clamps requested screenshot width and height into safe
// bounds [1..MaxScreenshotDim] while respecting the total pixel budget
// MaxScreenshotPx. Zero or negative inputs fall back to defW/defH (or
// DefaultViewportW/DefaultViewportH when defaults are <= 0).
func ClampScreenshotDims(w, h, defW, defH int) (int, int) {
	if defW <= 0 {
		defW = DefaultViewportW
	}
	if defH <= 0 {
		defH = DefaultViewportH
	}
	if w <= 0 {
		w = defW
	}
	if h <= 0 {
		h = defH
	}
	if w > MaxScreenshotDim {
		w = MaxScreenshotDim
	}
	if h > MaxScreenshotDim {
		h = MaxScreenshotDim
	}
	if int64(w)*int64(h) > int64(MaxScreenshotPx) {
		scale := math.Sqrt(float64(MaxScreenshotPx) / float64(int64(w)*int64(h)))
		w = max(1, int(math.Floor(float64(w)*scale)))
		h = max(1, int(math.Floor(float64(h)*scale)))
	}
	return w, h
}

// RenderHeadlessPNG renders layoutFn into an off-screen gioui.org/gpu/headless
// window of size (w, h), encodes the resulting RGBA framebuffer to PNG bytes,
// and releases all GPU resources before returning.
func RenderHeadlessPNG(w, h int, layoutFn func(gtx layout.Context)) ([]byte, error) {
	if layoutFn == nil {
		return nil, errors.New("humanaudit: nil layoutFn")
	}
	w, h = ClampScreenshotDims(w, h, DefaultViewportW, DefaultViewportH)

	win, err := headless.NewWindow(w, h)
	if err != nil {
		return nil, fmt.Errorf("humanaudit: create headless window %dx%d: %w", w, h, err)
	}
	defer win.Release()

	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(w, h)),
	}
	layoutFn(gtx)
	if err := win.Frame(&ops); err != nil {
		return nil, fmt.Errorf("humanaudit: headless frame: %w", err)
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if err := win.Screenshot(img); err != nil {
		return nil, fmt.Errorf("humanaudit: headless screenshot: %w", err)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("humanaudit: encode png: %w", err)
	}
	return buf.Bytes(), nil
}

// SaveOrEncodePNG validates outPath against allowed temp roots (rejecting
// traversal and leaf symlinks), writes pngBytes atomically via safeio when
// outPath is non-empty, and optionally base64-encodes pngBytes for inline IPC.
func SaveOrEncodePNG(pngBytes []byte, outPath string, inlineBase64 bool) (savedPath string, b64 string, byteLen int, err error) {
	if len(pngBytes) == 0 {
		return "", "", 0, errors.New("humanaudit: empty png bytes")
	}
	byteLen = len(pngBytes)
	if inlineBase64 {
		b64 = base64.StdEncoding.EncodeToString(pngBytes)
	}
	if strings.TrimSpace(outPath) != "" {
		verified, vErr := VerifyTempContainedPath(outPath)
		if vErr != nil {
			return "", "", 0, vErr
		}
		if err := os.MkdirAll(filepath.Dir(verified), 0o700); err != nil {
			return "", "", 0, fmt.Errorf("humanaudit: create screenshot dir: %w", err)
		}
		if err := safeio.WriteFileAtomic(verified, pngBytes, 0o600); err != nil {
			return "", "", 0, fmt.Errorf("humanaudit: write screenshot: %w", err)
		}
		savedPath = verified
	}
	return savedPath, b64, byteLen, nil
}
