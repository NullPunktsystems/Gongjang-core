// Package video provides domain-agnostic scripted camera keyframe, 360-degree
// turntable, orbit flythrough, PNG frame sequence, FFmpeg MP4 encoding, and
// Blender Cycles bundle export for any Gongjang-core scene.Scene.
package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	png "github.com/NullPunktsystems/Gongjang-core/pkg/fastpng"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

var (
	// ErrInvalidOptions indicates invalid video render parameters.
	ErrInvalidOptions = errors.New("video: invalid options")
	// ErrEmptyScene indicates no renderable geometry was provided.
	ErrEmptyScene = errors.New("video: empty scene")
	// ErrNoFrameRenderer indicates FrameRenderer is nil when rendering frames.
	ErrNoFrameRenderer = errors.New("video: frame renderer is nil")
	// ErrFFmpegNotFound indicates ffmpeg is not available on PATH.
	ErrFFmpegNotFound = errors.New("video: ffmpeg executable not found")
)

// Preset identifies the studio lighting and environment style.
type Preset string

const (
	PresetStudioDark     Preset = "studio_dark"
	PresetHangarDaylight Preset = "hangar_daylight"
	PresetTarmacSunset   Preset = "tarmac_sunset"
	PresetXRayCutaway    Preset = "xray_cutaway"
)

// VideoBackend identifies the output pipeline for StudioVideoRenderer.
type VideoBackend string

const (
	VideoBackendFrames VideoBackend = "frames" // Render PNG frame sequence via FrameRenderer
	VideoBackendFFmpeg VideoBackend = "ffmpeg" // Render PNG frames via FrameRenderer and encode MP4 via ffmpeg
	VideoBackendBundle VideoBackend = "bundle" // Export self-contained OBJ + video_manifest.json + render_video.py
)

// Choreography selects the camera orbit and articulation motion profile.
type Choreography string

const (
	ChoreographyShowcase360  Choreography = "showcase_360"
	ChoreographyControlSweep Choreography = "control_sweep"
	ChoreographyTurntable360 Choreography = "turntable_360"
	ChoreographyKeyframes    Choreography = "keyframes"
)

const (
	defaultVideoWidth    = 1920
	defaultVideoHeight   = 1080
	defaultVideoFPS      = 30
	defaultVideoDuration = 8.0
	defaultVideoSamples  = 48
	minDim               = 64
	maxDim               = 7680
	minSamples           = 1
	maxSamples           = 4096
	minVideoFPS          = 6
	maxVideoFPS          = 60
	minVideoDurationSec  = 0.5
	maxVideoDurationSec  = 60.0
)

// CameraKeyframe defines a scripted camera pose at normalized time TimeNorm in [0, 1].
type CameraKeyframe struct {
	TimeNorm     float64     `json:"time_norm"`
	YawDeg       float64     `json:"yaw_deg"`
	PitchDeg     float64     `json:"pitch_deg"`
	ZoomMult     float64     `json:"zoom_mult"`
	FOVDeg       float64     `json:"fov_deg,omitempty"`
	TargetOffset math3d.Vec3 `json:"target_offset,omitempty"`
}

// ArticulationChannels holds generic normalized multi-axis actuation angles (deg)
// evaluated at each frame for articulated mechanical or aerodynamic assemblies.
type ArticulationChannels struct {
	FlapDeg       float64            `json:"flap_deg,omitempty"`
	SlatDeg       float64            `json:"slat_deg,omitempty"`
	AileronDeg    float64            `json:"aileron_deg,omitempty"`
	ElevatorDeg   float64            `json:"elevator_deg,omitempty"`
	RudderDeg     float64            `json:"rudder_deg,omitempty"`
	SpeedbrakeDeg float64            `json:"speedbrake_deg,omitempty"`
	Custom        map[string]float64 `json:"custom,omitempty"`
}

// ShowcaseFrameState holds the evaluated camera coordinates and articulation
// channels at normalized timeline position tNorm in [0, 1).
type ShowcaseFrameState struct {
	YawDeg       float64
	PitchDeg     float64
	ZoomMult     float64
	FOVDeg       float64
	TargetOffset math3d.Vec3
	Channels     ArticulationChannels
}

// VideoOptions configures a studio turntable, flythrough, or articulated video render.
type VideoOptions struct {
	Title        string
	Width        int
	Height       int
	FPS          int
	DurationSec  float64
	Samples      int
	Preset       Preset
	Backend      VideoBackend
	Device       string // "auto", "optix", "cuda", "hip", "cpu"
	Choreography Choreography
	Keyframes    []CameraKeyframe
	OutPath      string // Destination .mp4 path or directory (for frames/bundle)
	Denoise      bool
	KeepFrames   bool // Keep temporary PNG frames directory after FFmpeg encode
	OnProgress   func(frame, total int, stage string)
}

// DefaultVideoOptions returns 1080p 30fps 8s showcase_360 studio_dark options.
func DefaultVideoOptions() VideoOptions {
	return VideoOptions{
		Title:        "Gongjang Studio Showcase",
		Width:        defaultVideoWidth,
		Height:       defaultVideoHeight,
		FPS:          defaultVideoFPS,
		DurationSec:  defaultVideoDuration,
		Samples:      defaultVideoSamples,
		Preset:       PresetStudioDark,
		Backend:      VideoBackendBundle,
		Device:       "auto",
		Choreography: ChoreographyShowcase360,
		Denoise:      true,
	}
}

// ValidateVideoOptions validates and normalizes VideoOptions.
func ValidateVideoOptions(opts VideoOptions) (VideoOptions, error) {
	out := opts
	if out.Width < 0 || out.Height < 0 {
		return VideoOptions{}, fmt.Errorf("%w: negative video dimensions %dx%d", ErrInvalidOptions, out.Width, out.Height)
	}
	if out.Width > maxDim || out.Height > maxDim {
		return VideoOptions{}, fmt.Errorf("%w: video dimensions %dx%d exceed max %d", ErrInvalidOptions, out.Width, out.Height, maxDim)
	}
	if out.Width == 0 {
		out.Width = defaultVideoWidth
	} else if out.Width < minDim {
		out.Width = minDim
	}
	if out.Height == 0 {
		out.Height = defaultVideoHeight
	} else if out.Height < minDim {
		out.Height = minDim
	}
	// libx264 yuv420p requires even width and height.
	out.Width &^= 1
	out.Height &^= 1

	if out.FPS == 0 {
		out.FPS = defaultVideoFPS
	}
	if out.FPS < minVideoFPS || out.FPS > maxVideoFPS {
		return VideoOptions{}, fmt.Errorf("%w: fps %d outside [%d,%d]", ErrInvalidOptions, out.FPS, minVideoFPS, maxVideoFPS)
	}

	if out.DurationSec == 0 {
		out.DurationSec = defaultVideoDuration
	}
	if math.IsNaN(out.DurationSec) || math.IsInf(out.DurationSec, 0) ||
		out.DurationSec < minVideoDurationSec || out.DurationSec > maxVideoDurationSec {
		return VideoOptions{}, fmt.Errorf("%w: duration %.2fs outside [%.1f,%.1f]", ErrInvalidOptions, out.DurationSec, minVideoDurationSec, maxVideoDurationSec)
	}

	if out.Samples == 0 {
		out.Samples = defaultVideoSamples
	} else if out.Samples < minSamples {
		out.Samples = minSamples
	} else if out.Samples > maxSamples {
		out.Samples = maxSamples
	}

	if out.Preset == "" {
		out.Preset = PresetStudioDark
	}
	switch out.Preset {
	case PresetStudioDark, PresetHangarDaylight, PresetTarmacSunset, PresetXRayCutaway:
	default:
		return VideoOptions{}, fmt.Errorf("%w: unknown preset %q", ErrInvalidOptions, out.Preset)
	}

	if out.Backend == "" {
		out.Backend = VideoBackendBundle
	}
	switch out.Backend {
	case VideoBackendFrames, VideoBackendFFmpeg, VideoBackendBundle:
	default:
		return VideoOptions{}, fmt.Errorf("%w: unknown video backend %q", ErrInvalidOptions, out.Backend)
	}

	if out.Choreography == "" {
		out.Choreography = ChoreographyShowcase360
	}
	switch out.Choreography {
	case ChoreographyShowcase360, ChoreographyControlSweep, ChoreographyTurntable360, ChoreographyKeyframes:
	default:
		return VideoOptions{}, fmt.Errorf("%w: unknown choreography %q", ErrInvalidOptions, out.Choreography)
	}

	dev := strings.ToLower(strings.TrimSpace(out.Device))
	if dev == "" {
		dev = "auto"
	}
	switch dev {
	case "auto", "optix", "cuda", "hip", "cpu":
		out.Device = dev
	default:
		return VideoOptions{}, fmt.Errorf("%w: unknown device %q", ErrInvalidOptions, out.Device)
	}

	if out.OutPath != "" {
		allowDir := out.Backend == VideoBackendBundle || out.Backend == VideoBackendFrames
		cleaned, err := validateVideoOutPath(out.OutPath, allowDir)
		if err != nil {
			return VideoOptions{}, err
		}
		out.OutPath = cleaned
	}

	return out, nil
}

func validateVideoOutPath(p string, allowDir bool) (string, error) {
	if strings.ContainsAny(p, "\x00\r\n") {
		return "", fmt.Errorf("%w: output path contains control characters", ErrInvalidOptions)
	}
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: output path traversal rejected: %q", ErrInvalidOptions, p)
		}
	}
	cleaned := filepath.Clean(p)
	if cleaned == "." || cleaned == string(filepath.Separator) {
		return "", fmt.Errorf("%w: invalid output path %q", ErrInvalidOptions, p)
	}
	if !allowDir && strings.ToLower(filepath.Ext(cleaned)) != ".mp4" {
		return "", fmt.Errorf("%w: video output path must end in .mp4: %q", ErrInvalidOptions, p)
	}
	return cleaned, nil
}

func smoothPulse(t, t0, t1 float64) float64 {
	if t <= t0 || t >= t1 || t1 <= t0 {
		return 0
	}
	u := (t - t0) / (t1 - t0)
	return 0.5 * (1.0 - math.Cos(2.0*math.Pi*u))
}

func smoothWave(t, t0, t1, cycles float64) float64 {
	if t <= t0 || t >= t1 || t1 <= t0 {
		return 0
	}
	u := (t - t0) / (t1 - t0)
	env := math.Sin(math.Pi * u)
	return env * math.Sin(2.0*math.Pi*cycles*u)
}

func smoothstep(u float64) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	return u * u * (3.0 - 2.0*u)
}

// EvaluateShowcaseFrame evaluates camera orbit/keyframe pose and multi-axis
// articulation channels at normalized time tNorm in [0, 1).
func EvaluateShowcaseFrame(tNorm float64, mode Choreography, keyframes ...CameraKeyframe) ShowcaseFrameState {
	t := tNorm - math.Floor(tNorm)
	if t < 0 {
		t += 1.0
	}

	if mode == ChoreographyKeyframes && len(keyframes) > 0 {
		return evaluateKeyframes(t, keyframes)
	}

	yaw := 142.0 + 360.0*t

	switch mode {
	case ChoreographyTurntable360:
		return ShowcaseFrameState{
			YawDeg:   yaw,
			PitchDeg: 18.0 + 5.0*math.Sin(2.0*math.Pi*t),
			ZoomMult: 1.0,
			FOVDeg:   32.0,
			Channels: ArticulationChannels{
				FlapDeg: 3.0,
				SlatDeg: 1.5,
			},
		}

	case ChoreographyControlSweep:
		pitch := 20.0 + 10.0*math.Sin(2.0*math.Pi*t)
		return ShowcaseFrameState{
			YawDeg:   yaw,
			PitchDeg: pitch,
			ZoomMult: 0.96,
			FOVDeg:   32.0,
			Channels: ArticulationChannels{
				FlapDeg:       35.0*smoothPulse(t, 0.02, 0.28) - 10.0*smoothPulse(t, 0.24, 0.36),
				SlatDeg:       24.0 * smoothPulse(t, 0.04, 0.30),
				AileronDeg:    28.0 * smoothWave(t, 0.28, 0.56, 1.5),
				ElevatorDeg:   24.0 * smoothWave(t, 0.50, 0.78, 1.5),
				RudderDeg:     28.0 * smoothWave(t, 0.62, 0.90, 1.5),
				SpeedbrakeDeg: 52.0 * smoothPulse(t, 0.38, 0.68),
			},
		}

	default: // ChoreographyShowcase360
		pitch := 17.5 + 13.5*math.Sin(2.0*math.Pi*t) - 4.0*math.Sin(4.0*math.Pi*t)
		zoom := 0.96 - 0.06*math.Sin(2.0*math.Pi*t+0.4)

		flap := 35.0*smoothPulse(t, 0.03, 0.36) - 10.0*smoothPulse(t, 0.34, 0.52) + 30.0*smoothPulse(t, 0.58, 0.90)
		slat := 24.0*smoothPulse(t, 0.05, 0.38) + 22.0*smoothPulse(t, 0.56, 0.90)
		aileron := 27.0*smoothWave(t, 0.10, 0.58, 2.0) + 25.0*smoothWave(t, 0.54, 0.94, 2.0)
		elevator := 24.0*smoothWave(t, 0.18, 0.64, 2.0) + 23.0*smoothWave(t, 0.60, 0.95, 1.0)
		rudder := 28.0*smoothWave(t, 0.26, 0.76, 2.0) + 24.0*smoothWave(t, 0.72, 0.96, 1.0)
		speedbrake := 52.0 * smoothPulse(t, 0.34, 0.72)

		return ShowcaseFrameState{
			YawDeg:   yaw,
			PitchDeg: pitch,
			ZoomMult: zoom,
			FOVDeg:   32.0,
			Channels: ArticulationChannels{
				FlapDeg:       flap,
				SlatDeg:       slat,
				AileronDeg:    aileron,
				ElevatorDeg:   elevator,
				RudderDeg:     rudder,
				SpeedbrakeDeg: speedbrake,
			},
		}
	}
}

func evaluateKeyframes(t float64, kfs []CameraKeyframe) ShowcaseFrameState {
	sorted := append([]CameraKeyframe(nil), kfs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].TimeNorm < sorted[j].TimeNorm })

	kfToState := func(k CameraKeyframe) ShowcaseFrameState {
		zm := k.ZoomMult
		if zm <= 0 {
			zm = 1.0
		}
		fov := k.FOVDeg
		if fov <= 0 {
			fov = 32.0
		}
		return ShowcaseFrameState{
			YawDeg:       k.YawDeg,
			PitchDeg:     k.PitchDeg,
			ZoomMult:     zm,
			FOVDeg:       fov,
			TargetOffset: k.TargetOffset,
		}
	}

	if len(sorted) == 1 || t <= sorted[0].TimeNorm {
		return kfToState(sorted[0])
	}
	if t >= sorted[len(sorted)-1].TimeNorm {
		return kfToState(sorted[len(sorted)-1])
	}

	for i := 0; i < len(sorted)-1; i++ {
		a, b := sorted[i], sorted[i+1]
		if t >= a.TimeNorm && t <= b.TimeNorm {
			dt := b.TimeNorm - a.TimeNorm
			u := 0.0
			if dt > 1e-9 {
				u = smoothstep((t - a.TimeNorm) / dt)
			}
			sa, sb := kfToState(a), kfToState(b)
			return ShowcaseFrameState{
				YawDeg:       sa.YawDeg + (sb.YawDeg-sa.YawDeg)*u,
				PitchDeg:     sa.PitchDeg + (sb.PitchDeg-sa.PitchDeg)*u,
				ZoomMult:     sa.ZoomMult + (sb.ZoomMult-sa.ZoomMult)*u,
				FOVDeg:       sa.FOVDeg + (sb.FOVDeg-sa.FOVDeg)*u,
				TargetOffset: sa.TargetOffset.Lerp(sb.TargetOffset, u),
			}
		}
	}
	return kfToState(sorted[len(sorted)-1])
}

// FrameRenderer renders a single frame of a scene.Scene from a camera pose.
type FrameRenderer interface {
	RenderFrame(ctx context.Context, sc *scene.Scene, cam camera.State, width, height int, state ShowcaseFrameState) (*image.RGBA, error)
}

// FrameRendererFunc adapts a function to the FrameRenderer interface.
type FrameRendererFunc func(ctx context.Context, sc *scene.Scene, cam camera.State, width, height int, state ShowcaseFrameState) (*image.RGBA, error)

// RenderFrame invokes f.
func (f FrameRendererFunc) RenderFrame(ctx context.Context, sc *scene.Scene, cam camera.State, width, height int, state ShowcaseFrameState) (*image.RGBA, error) {
	return f(ctx, sc, cam, width, height, state)
}

// ArticulatedPart describes an independently hinged sub-mesh exported into an
// animation bundle alongside the static scene.
type ArticulatedPart struct {
	Name        string
	Material    string
	Kind        string
	Side        float64
	HingeOrigin math3d.Vec3
	HingeAxis   math3d.Vec3
	Mesh        *scene.MeshBuffer
	AngleFn     func(ShowcaseFrameState) float64
}

// VideoManifest is serialized as video_manifest.json inside an exported bundle.
type VideoManifest struct {
	Title        string                 `json:"title"`
	OBJFile      string                 `json:"obj_file"`
	OutMP4       string                 `json:"out_mp4"`
	Width        int                    `json:"width"`
	Height       int                    `json:"height"`
	FPS          int                    `json:"fps"`
	Samples      int                    `json:"samples"`
	Preset       string                 `json:"preset"`
	Device       string                 `json:"device"`
	Denoise      bool                   `json:"denoise"`
	Choreography string                 `json:"choreography"`
	BBoxMin      [3]float64             `json:"bbox_min"`
	BBoxMax      [3]float64             `json:"bbox_max"`
	Surfaces     []VideoSurfaceManifest `json:"surfaces"`
	Decals       []VideoDecalManifest   `json:"decals"`
	Frames       []VideoFrameManifest   `json:"frames"`
}

// VideoSurfaceManifest describes one articulated OBJ object and its 3D hinge.
type VideoSurfaceManifest struct {
	ObjectName  string     `json:"object_name"`
	Material    string     `json:"material"`
	Kind        string     `json:"kind"`
	Side        float64    `json:"side"`
	HingeOrigin [3]float64 `json:"hinge_origin"`
	HingeAxis   [3]float64 `json:"hinge_axis"`
}

// VideoDecalManifest describes a world-projected PNG decal bundled into decals/.
type VideoDecalManifest struct {
	ID          string     `json:"id"`
	ImageFile   string     `json:"image_file"`
	Surface     string     `json:"surface"`
	AnchorCAD   [3]float64 `json:"anchor_cad"`
	SizeM       [2]float64 `json:"size_m"`
	RotationDeg float64    `json:"rotation_deg"`
	MirrorLR    bool       `json:"mirror_lr"`
	Opacity     float64    `json:"opacity"`
}

// VideoFrameManifest stores exact camera basis and part hinge angles for one frame.
type VideoFrameManifest struct {
	Index            int                `json:"index"`
	Eye              [3]float64         `json:"eye"`
	Right            [3]float64         `json:"right"`
	Up               [3]float64         `json:"up"`
	Forward          [3]float64         `json:"forward"`
	FOVDeg           float64            `json:"fov_deg"`
	SurfaceAnglesDeg map[string]float64 `json:"surface_angles_deg"`
}

// VideoBundleInfo summarizes an exported self-contained animation bundle.
type VideoBundleInfo struct {
	Dir           string
	OBJPath       string
	ManifestPath  string
	ScriptPath    string
	FrameCount    int
	SurfaceCount  int
	DecalCount    int
	TriangleCount int
}

// VideoResult summarizes a completed video or frame-sequence render.
type VideoResult struct {
	MP4Path       string
	FramesDir     string
	BundleDir     string
	Backend       VideoBackend
	FrameCount    int
	SurfaceCount  int
	TriangleCount int
	Duration      time.Duration
}

// StudioVideoRenderer renders cinematic turntable, flythrough, or articulated
// videos for any Gongjang-core scene.Scene via a pluggable FrameRenderer,
// FFmpeg MP4 encoding, or self-contained Blender Cycles bundle export.
type StudioVideoRenderer struct {
	Renderer  FrameRenderer
	FFmpegBin string
}

// NewStudioVideoRenderer creates a StudioVideoRenderer with the given FrameRenderer.
func NewStudioVideoRenderer(r FrameRenderer) *StudioVideoRenderer {
	return &StudioVideoRenderer{
		Renderer:  r,
		FFmpegBin: "ffmpeg",
	}
}

// Render dispatches rendering according to opts.Backend.
func (r *StudioVideoRenderer) Render(
	ctx context.Context,
	sc *scene.Scene,
	parts []ArticulatedPart,
	opts VideoOptions,
) (*VideoResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("video: %w", err)
	}
	norm, err := ValidateVideoOptions(opts)
	if err != nil {
		return nil, err
	}
	start := time.Now()

	switch norm.Backend {
	case VideoBackendBundle:
		outDir := norm.OutPath
		if outDir == "" {
			tmp, err := os.MkdirTemp("", "gongjang-video-bundle-*")
			if err != nil {
				return nil, fmt.Errorf("video: create bundle dir: %w", err)
			}
			outDir = tmp
		}
		info, err := r.ExportBundle(outDir, sc, parts, norm)
		if err != nil {
			return nil, err
		}
		return &VideoResult{
			BundleDir:     info.Dir,
			Backend:       VideoBackendBundle,
			FrameCount:    info.FrameCount,
			SurfaceCount:  info.SurfaceCount,
			TriangleCount: info.TriangleCount,
			Duration:      time.Since(start),
		}, nil

	case VideoBackendFrames:
		outDir := norm.OutPath
		if outDir == "" {
			tmp, err := os.MkdirTemp("", "gongjang-video-frames-*")
			if err != nil {
				return nil, fmt.Errorf("video: create frames dir: %w", err)
			}
			outDir = tmp
		}
		res, err := r.RenderFrames(ctx, sc, outDir, norm)
		if err != nil {
			return nil, err
		}
		res.Duration = time.Since(start)
		return res, nil

	case VideoBackendFFmpeg:
		if norm.OutPath == "" {
			return nil, fmt.Errorf("%w: OutPath (.mp4) is required for ffmpeg backend", ErrInvalidOptions)
		}
		framesDir, err := os.MkdirTemp("", "gongjang-video-frames-*")
		if err != nil {
			return nil, fmt.Errorf("video: create temp frames dir: %w", err)
		}
		if !norm.KeepFrames {
			defer func() { _ = os.RemoveAll(framesDir) }()
		}
		res, err := r.RenderFrames(ctx, sc, framesDir, norm)
		if err != nil {
			return nil, err
		}
		if norm.OnProgress != nil {
			norm.OnProgress(res.FrameCount, res.FrameCount, "encoding_mp4")
		}
		if err := r.EncodeMP4(ctx, framesDir, norm.OutPath, norm.FPS); err != nil {
			return nil, err
		}
		res.MP4Path = norm.OutPath
		res.Backend = VideoBackendFFmpeg
		if !norm.KeepFrames {
			res.FramesDir = ""
		}
		res.Duration = time.Since(start)
		return res, nil

	default:
		return nil, fmt.Errorf("%w: unsupported backend %q", ErrInvalidOptions, norm.Backend)
	}
}

// ComputeCameraPath computes the exact camera state for every frame in opts.
func ComputeCameraPath(bbox math3d.BBox3, opts VideoOptions) ([]camera.State, []ShowcaseFrameState) {
	frameCount := int(math.Round(opts.DurationSec * float64(opts.FPS)))
	if frameCount < 2 {
		frameCount = 2
	}
	aspect := float64(opts.Width) / float64(max(opts.Height, 1))
	baseCam := camera.DefaultIso()
	baseCam.FOVDeg = 32.0
	baseCam.FitBBoxAspect(bbox, aspect)
	baseDist := baseCam.Distance * 0.72

	cams := make([]camera.State, frameCount)
	states := make([]ShowcaseFrameState, frameCount)
	for i := 0; i < frameCount; i++ {
		tNorm := float64(i) / float64(frameCount)
		st := EvaluateShowcaseFrame(tNorm, opts.Choreography, opts.Keyframes...)
		cam := baseCam
		cam.YawRad = st.YawDeg * math.Pi / 180.0
		cam.PitchRad = st.PitchDeg * math.Pi / 180.0
		cam.Distance = baseDist * st.ZoomMult
		if st.FOVDeg > 1.0 && st.FOVDeg < 179.0 {
			cam.FOVDeg = st.FOVDeg
		}
		cam.Target = baseCam.Target.Add(st.TargetOffset)
		cams[i] = cam
		states[i] = st
	}
	return cams, states
}

// RenderFrames renders a PNG frame sequence (frame_0000.png .. frame_NNNN.png)
// using r.Renderer into outDir.
func (r *StudioVideoRenderer) RenderFrames(
	ctx context.Context,
	sc *scene.Scene,
	outDir string,
	opts VideoOptions,
) (*VideoResult, error) {
	if r == nil || r.Renderer == nil {
		return nil, ErrNoFrameRenderer
	}
	if sc == nil {
		return nil, ErrEmptyScene
	}
	norm, err := ValidateVideoOptions(opts)
	if err != nil {
		return nil, err
	}
	bbox := computeSceneBBox(sc, nil)
	if bbox.IsEmpty() {
		return nil, ErrEmptyScene
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("video: create frames dir: %w", err)
	}

	cams, states := ComputeCameraPath(bbox, norm)
	total := len(cams)
	for i := 0; i < total; i++ {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("video: cancelled at frame %d/%d: %w", i, total, err)
		}
		img, err := r.Renderer.RenderFrame(ctx, sc, cams[i], norm.Width, norm.Height, states[i])
		if err != nil {
			return nil, fmt.Errorf("video: render frame %d: %w", i, err)
		}
		if img == nil {
			return nil, fmt.Errorf("video: frame renderer returned nil image on frame %d", i)
		}
		framePath := filepath.Join(outDir, fmt.Sprintf("frame_%04d.png", i))
		if err := writePNG(framePath, img); err != nil {
			return nil, fmt.Errorf("video: write frame %d: %w", i, err)
		}
		if norm.OnProgress != nil {
			norm.OnProgress(i+1, total, "rendering_frames")
		}
	}

	return &VideoResult{
		FramesDir:     outDir,
		Backend:       VideoBackendFrames,
		FrameCount:    total,
		TriangleCount: countSceneTriangles(sc, nil),
	}, nil
}

// EncodeMP4 invokes ffmpeg to encode frame_%04d.png in framesDir into outMP4.
func (r *StudioVideoRenderer) EncodeMP4(ctx context.Context, framesDir, outMP4 string, fps int) error {
	bin := "ffmpeg"
	if r != nil && strings.TrimSpace(r.FFmpegBin) != "" {
		bin = r.FFmpegBin
	}
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("%w: %v", ErrFFmpegNotFound, err)
	}
	if err := os.MkdirAll(filepath.Dir(outMP4), 0o755); err != nil {
		return fmt.Errorf("video: create mp4 output dir: %w", err)
	}

	cmd := exec.CommandContext(
		ctx,
		bin,
		"-y",
		"-framerate", strconv.Itoa(fps),
		"-i", filepath.Join(framesDir, "frame_%04d.png"),
		"-c:v", "libx264",
		"-preset", "slow",
		"-crf", "16",
		"-pix_fmt", "yuv420p",
		"-movflags", "+faststart",
		outMP4,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("video: ffmpeg failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
