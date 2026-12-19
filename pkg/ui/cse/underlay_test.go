package cse

import (
	"encoding/json"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestUnderlayConfigSanitizedAndWorldBounds(t *testing.T) {
	bad := UnderlayConfig{
		Enabled:     true,
		WorldWidthM: math.NaN(),
		Opacity:     2.5,
		Scale:       -3.0,
		CenterYM:    math.Inf(1),
		CenterZM:    -999.0,
	}
	sc := bad.Sanitized()
	if sc.Opacity != 1.0 {
		t.Fatalf("expected clamped Opacity=1.0, got %v", sc.Opacity)
	}
	if sc.Scale != 1.0 {
		t.Fatalf("expected fallback Scale=1.0, got %v", sc.Scale)
	}
	if sc.CenterYM != 0 || sc.CenterZM != -MaxCoordM {
		t.Fatalf("unexpected sanitized center: (%v, %v)", sc.CenterYM, sc.CenterZM)
	}

	// Aspect-derived height from width + uniform scale + center offset.
	cfg := UnderlayConfig{
		Enabled:     true,
		WorldWidthM: 4.0,
		CenterYM:    0.5,
		CenterZM:    -0.25,
		Opacity:     0.5,
		Scale:       2.0,
	}
	minY, maxY, minZ, maxZ, ok := cfg.WorldBounds(200, 100)
	if !ok {
		t.Fatalf("expected valid WorldBounds")
	}
	// Width = 4*2 = 8 -> [-3.5, 4.5]; Height = (4/2)*2 = 4 -> [-2.25, 1.75].
	if math.Abs(minY-(-3.5)) > 1e-9 || math.Abs(maxY-4.5) > 1e-9 ||
		math.Abs(minZ-(-2.25)) > 1e-9 || math.Abs(maxZ-1.75) > 1e-9 {
		t.Fatalf("unexpected bounds: Y=[%v,%v] Z=[%v,%v]", minY, maxY, minZ, maxZ)
	}

	// JSON round-trip.
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal UnderlayConfig: %v", err)
	}
	var decoded UnderlayConfig
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal UnderlayConfig: %v", err)
	}
	if decoded != cfg {
		t.Fatalf("UnderlayConfig JSON mismatch: got %+v want %+v", decoded, cfg)
	}
}

func TestBakeUnderlayNRGBAFlipAndOpacity(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 200})   // top-left red
	src.SetNRGBA(1, 0, color.NRGBA{R: 0, G: 255, B: 0, A: 200})   // top-right green
	src.SetNRGBA(0, 1, color.NRGBA{R: 0, G: 0, B: 255, A: 200})   // bottom-left blue
	src.SetNRGBA(1, 1, color.NRGBA{R: 255, G: 255, B: 0, A: 200}) // bottom-right yellow

	baked := bakeUnderlayNRGBA(src, 128, true, true)
	if baked == nil {
		t.Fatalf("expected non-nil baked image")
	}
	// After FlipH+FlipV, bottom-right yellow moves to (0,0) with alpha ~ 200*128/255 = 100.
	c := baked.NRGBAAt(0, 0)
	if c.R != 255 || c.G != 255 || c.B != 0 {
		t.Fatalf("expected yellow at (0,0) after FlipH+FlipV, got %+v", c)
	}
	if c.A < 99 || c.A > 101 {
		t.Fatalf("expected modulated alpha ~100, got %d", c.A)
	}
}

func TestEditorFullCanvasUnderlayDrawAndCache(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 120, G: 160, B: 200, A: 255})
		}
	}

	var lastCfg UnderlayConfig
	ed := NewEditor(Config{Title: "Underlay Test"}, Callbacks{
		OnUnderlayChange: func(cfg UnderlayConfig) {
			lastCfg = cfg
		},
	})
	ed.SetSections([]Section{
		{StationX: 0, Width: 2.0, Height: 1.5, Shape: "ellipse"},
	}, 0)

	cfg := DefaultUnderlayConfig()
	cfg.Enabled = true
	cfg.WorldWidthM = 3.0
	cfg.Opacity = 0.45
	ed.SetUnderlay(img, cfg)

	if !ed.HasUnderlayImage() {
		t.Fatalf("expected HasUnderlayImage=true")
	}
	if math.Abs(ed.UnderlayConfig().Opacity-0.45) > 1e-9 {
		t.Fatalf("expected Opacity=0.45, got %v", ed.UnderlayConfig().Opacity)
	}

	// Render full Editor with calibrated underlay enabled (two frames to verify cache reuse).
	th := theme.New()
	for frame := 0; frame < 2; frame++ {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Constraints: layout.Exact(image.Pt(420, 760)),
		}
		dims := ed.Layout(gtx, th)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("frame %d: expected non-zero dimensions, got %v", frame, dims.Size)
		}
	}
	if !ed.underlay.hasOp || ed.underlay.bakedImg == nil {
		t.Fatalf("expected underlay ImageOp to be baked and cached after render")
	}
	firstBaked := ed.underlay.bakedImg

	// Direct drawOnCanvas on unchanged config must reuse cached bakedImg.
	var ops op.Ops
	drawn := ed.underlay.drawOnCanvas(&ops, image.Pt(300, 300), func(yM, zM float64) f32.Point {
		return f32.Pt(150+float32(yM*50), 150-float32(zM*50))
	})
	if !drawn {
		t.Fatalf("expected underlay drawOnCanvas to return true")
	}
	if ed.underlay.bakedImg != firstBaked {
		t.Fatalf("expected cached bakedImg pointer to be reused across pan/zoom frames")
	}

	// Opacity 0 skips drawing cleanly.
	cfg.Opacity = 0
	ed.SetUnderlayConfig(cfg)
	if ed.underlay.drawOnCanvas(&ops, image.Pt(300, 300), func(yM, zM float64) f32.Point {
		return f32.Pt(150+float32(yM*50), 150-float32(zM*50))
	}) {
		t.Fatalf("expected Opacity=0 to skip drawing")
	}

	// Notify callback smoke test + ClearUnderlay.
	ed.notifyUnderlayChange()
	if lastCfg.Opacity != 0 {
		t.Fatalf("expected OnUnderlayChange callback to receive updated config")
	}
	ed.ClearUnderlay()
	if ed.HasUnderlayImage() || ed.UnderlayConfig().Enabled {
		t.Fatalf("expected ClearUnderlay to detach image and disable underlay")
	}
}
