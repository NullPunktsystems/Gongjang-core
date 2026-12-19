package video

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

// TurntableOptions configures a 360-degree turntable PNG frame sequence or MP4 export.
type TurntableOptions struct {
	Width         int
	Height        int
	FPS           int
	DurationSec   float64
	Samples       int
	Preset        Preset
	Choreography  Choreography
	DarkTheme     bool
	PreferCycles  bool
	OutPath       string
	BaseCamera    camera.State
	HasBaseCamera bool
	FrameRenderer func(ctx context.Context, frameIdx, totalFrames int, cam camera.State, st ShowcaseFrameState) (*image.RGBA, error)
	OnProgress    func(frame, total int, stage string)
}

// DefaultTurntableOptions returns standard 1080p 30fps 6s studio_dark turntable options.
func DefaultTurntableOptions() TurntableOptions {
	return TurntableOptions{
		Width:        1920,
		Height:       1080,
		FPS:          30,
		DurationSec:  6.0,
		Samples:      32,
		Preset:       PresetStudioDark,
		Choreography: ChoreographyTurntable360,
		DarkTheme:    true,
		PreferCycles: true,
	}
}

// ValidateTurntableOptions normalizes and validates 360-degree turntable export options.
func ValidateTurntableOptions(opts TurntableOptions) (TurntableOptions, error) {
	out := opts
	if out.Width == 0 {
		out.Width = 1920
	}
	if out.Height == 0 {
		out.Height = 1080
	}
	if out.FPS == 0 {
		out.FPS = 30
	}
	if out.DurationSec == 0 {
		out.DurationSec = 6.0
	}
	if out.Samples == 0 {
		out.Samples = 32
	}
	if out.Preset == "" {
		out.Preset = PresetStudioDark
	}
	if out.Choreography == "" {
		out.Choreography = ChoreographyTurntable360
	}
	if math.IsNaN(out.DurationSec) || math.IsInf(out.DurationSec, 0) || out.DurationSec < 0.25 || out.DurationSec > 60.0 {
		return TurntableOptions{}, fmt.Errorf("%w: DurationSec %.3f out of range [0.25, 60]", ErrInvalidOptions, out.DurationSec)
	}
	if out.FPS < 1 || out.FPS > 60 {
		return TurntableOptions{}, fmt.Errorf("%w: FPS %d out of range [1, 60]", ErrInvalidOptions, out.FPS)
	}
	if out.Width < 64 || out.Width > 3840 || out.Height < 64 || out.Height > 2160 {
		return TurntableOptions{}, fmt.Errorf("%w: resolution %dx%d out of range [64..3840]x[64..2160]", ErrInvalidOptions, out.Width, out.Height)
	}
	// Ensure even dimensions for H.264 yuv420p compatibility.
	out.Width &^= 1
	out.Height &^= 1
	if out.Samples < 1 || out.Samples > 512 {
		return TurntableOptions{}, fmt.Errorf("%w: Samples %d out of range [1, 512]", ErrInvalidOptions, out.Samples)
	}
	if out.OutPath != "" {
		if strings.Contains(out.OutPath, "..") {
			return TurntableOptions{}, fmt.Errorf("%w: path traversal in OutPath %q", ErrInvalidOptions, out.OutPath)
		}
		if !strings.EqualFold(filepath.Ext(out.OutPath), ".mp4") {
			return TurntableOptions{}, fmt.Errorf("%w: OutPath must end with .mp4", ErrInvalidOptions)
		}
	}
	if out.HasBaseCamera && !isFiniteTurntableCamera(out.BaseCamera) {
		return TurntableOptions{}, fmt.Errorf("%w: BaseCamera contains non-finite values", ErrInvalidOptions)
	}
	return out, nil
}

func isFiniteTurntableCamera(c camera.State) bool {
	vals := [8]float64{
		c.Target.X, c.Target.Y, c.Target.Z,
		c.Distance, c.YawRad, c.PitchRad, c.FOVDeg, c.OrthoHalfH,
	}
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return c.Distance > 0
}

// TurntableFrameCount returns the deterministic frame count for validated turntable options.
func TurntableFrameCount(opts TurntableOptions) int {
	n := int(math.Round(opts.DurationSec * float64(opts.FPS)))
	if n < 1 {
		return 1
	}
	return n
}

// BuildTurntableCamera computes the camera pose for a single 360-degree turntable frame.
func BuildTurntableCamera(base camera.State, st ShowcaseFrameState) camera.State {
	cam := base
	if !isFiniteTurntableCamera(cam) {
		cam = camera.DefaultIso()
	}
	yawRad := st.YawDeg * math.Pi / 180.0
	pitchRad := st.PitchDeg * math.Pi / 180.0
	if !math.IsNaN(yawRad) && !math.IsInf(yawRad, 0) {
		cam.YawRad = base.YawRad + yawRad
	}
	if !math.IsNaN(pitchRad) && !math.IsInf(pitchRad, 0) {
		cam.PitchRad = math.Max(-1.35, math.Min(1.35, pitchRad))
	}
	if st.ZoomMult > 0.1 && st.ZoomMult < 10.0 && !math.IsNaN(st.ZoomMult) && !math.IsInf(st.ZoomMult, 0) {
		cam.Distance = math.Max(0.25, base.Distance*st.ZoomMult)
	}
	if st.FOVDeg >= 10 && st.FOVDeg <= 120 && !math.IsNaN(st.FOVDeg) && !math.IsInf(st.FOVDeg, 0) {
		cam.FOVDeg = st.FOVDeg
	}
	cam.Proj = camera.Perspective
	return cam
}

type turntablePNGPool struct {
	pool sync.Pool
}

func (p *turntablePNGPool) Get() *png.EncoderBuffer {
	if v := p.pool.Get(); v != nil {
		return v.(*png.EncoderBuffer)
	}
	return nil
}

func (p *turntablePNGPool) Put(b *png.EncoderBuffer) {
	if b != nil {
		p.pool.Put(b)
	}
}

var sharedTurntablePNGPool turntablePNGPool

func writeTurntableFramePNG(path string, img *image.RGBA) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := png.Encoder{
		CompressionLevel: png.BestSpeed,
		BufferPool:       &sharedTurntablePNGPool,
	}
	encErr := enc.Encode(f, img)
	closeErr := f.Close()
	if encErr != nil {
		return encErr
	}
	return closeErr
}

// GenerateTurntableFrames renders a 360-degree turntable PNG frame sequence into frameDir.
// If frameDir is empty, a temporary directory is created and returned to the caller.
func GenerateTurntableFrames(
	ctx context.Context,
	sc *scene.Scene,
	frameDir string,
	opts TurntableOptions,
) ([]string, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", fmt.Errorf("turntable frames: %w", err)
	}
	norm, err := ValidateTurntableOptions(opts)
	if err != nil {
		return nil, "", err
	}
	if sc == nil && norm.FrameRenderer == nil {
		return nil, "", ErrEmptyScene
	}
	if frameDir == "" {
		tmp, err := os.MkdirTemp("", "gongjang-turntable-*")
		if err != nil {
			return nil, "", fmt.Errorf("turntable frames: create dir: %w", err)
		}
		frameDir = tmp
	} else {
		if strings.Contains(frameDir, "..") {
			return nil, "", fmt.Errorf("%w: path traversal in frameDir %q", ErrInvalidOptions, frameDir)
		}
		if err := os.MkdirAll(frameDir, 0o755); err != nil {
			return nil, "", fmt.Errorf("turntable frames: mkdir %s: %w", frameDir, err)
		}
	}

	baseCam := norm.BaseCamera
	if !norm.HasBaseCamera {
		baseCam = camera.DefaultIso()
		if sc != nil && sc.Primary != nil {
			baseCam.FitBBoxAspect(sc.Primary.BBox, float64(norm.Width)/float64(norm.Height))
		}
	}

	total := TurntableFrameCount(norm)
	framePaths := make([]string, 0, total)
	var fb *swrast.Framebuffer

	for i := range total {
		if err := ctx.Err(); err != nil {
			return framePaths, frameDir, fmt.Errorf("turntable frames canceled at %d/%d: %w", i, total, err)
		}
		tNorm := float64(i) / float64(max(total, 1))
		st := EvaluateShowcaseFrame(tNorm, norm.Choreography)
		cam := BuildTurntableCamera(baseCam, st)

		var img *image.RGBA
		if norm.FrameRenderer != nil {
			var rErr error
			img, rErr = norm.FrameRenderer(ctx, i, total, cam, st)
			if rErr != nil {
				return framePaths, frameDir, fmt.Errorf("turntable frame %d/%d: %w", i+1, total, rErr)
			}
			if img == nil {
				return framePaths, frameDir, fmt.Errorf("turntable frame %d/%d: FrameRenderer returned nil image", i+1, total)
			}
		} else {
			if fb == nil || fb.Width != norm.Width || fb.Height != norm.Height {
				fb = swrast.NewFramebuffer(norm.Width, norm.Height)
			}
			swrast.Render(fb, sc, swrast.Options{
				Width:     norm.Width,
				Height:    norm.Height,
				Camera:    cam,
				Shading:   swrast.ShadingMatte,
				DarkTheme: norm.DarkTheme,
				FXAA:      true,
			})
			img = fb.Image
		}

		framePath := filepath.Join(frameDir, fmt.Sprintf("frame_%04d.png", i+1))
		if err := writeTurntableFramePNG(framePath, img); err != nil {
			return framePaths, frameDir, fmt.Errorf("turntable write frame %d: %w", i+1, err)
		}
		framePaths = append(framePaths, framePath)
		if norm.OnProgress != nil {
			norm.OnProgress(i+1, total, "render")
		}
	}
	return framePaths, frameDir, nil
}
