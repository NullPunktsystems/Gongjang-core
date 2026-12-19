package studio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	png "github.com/NullPunktsystems/Gongjang-core/pkg/fastpng"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// Preset identifies a studio lighting and environment preset.
type Preset string

const (
	PresetStudioDark     Preset = "studio_dark"
	PresetHangarDaylight Preset = "hangar_daylight"
	PresetTarmacSunset   Preset = "tarmac_sunset"
	PresetXRayCutaway    Preset = "xray_cutaway"
)

const (
	defaultWidth   = 1280
	defaultHeight  = 720
	minDim         = 320
	maxDim         = 3840
	defaultSamples = 64
	minSamples     = 16
	maxSamples     = 512

	versionTimeout = 5 * time.Second
	deviceMarker   = "GONGJANG_CYCLES_DEVICE="
)

// Sentinel errors returned by studio validation and rendering operations.
var (
	ErrBlenderNotFound = errors.New("studio: blender executable not found in PATH")
	ErrEmptyScene      = errors.New("studio: scene contains no finite triangles")
	ErrInvalidOptions  = errors.New("studio: invalid render options")
)

// AreaLight describes a rectangular studio area light aimed at Target.
type AreaLight struct {
	Name     string      `json:"name"`
	Position math3d.Vec3 `json:"position"`
	Target   math3d.Vec3 `json:"target"`
	Energy   float64     `json:"energy"`
	SizeX    float64     `json:"size_x"`
	SizeY    float64     `json:"size_y"`
	Color    [3]float64  `json:"color"`
}

// LightingRig describes the complete world background, studio floor, and light array.
type LightingRig struct {
	Preset             Preset      `json:"preset"`
	BackgroundColor    [4]float64  `json:"background_color"`
	BackgroundStrength float64     `json:"background_strength"`
	FloorColor         [4]float64  `json:"floor_color"`
	FloorRoughness     float64     `json:"floor_roughness"`
	FloorZ             float64     `json:"floor_z"`
	FloorSize          float64     `json:"floor_size"`
	UseSkyTexture      bool        `json:"use_sky_texture"`
	SunElevationDeg    float64     `json:"sun_elevation_deg"`
	SunRotationDeg     float64     `json:"sun_rotation_deg"`
	Lights             []AreaLight `json:"lights"`
}

// BuildLightingRig constructs a physically scaled studio lighting rig for preset and bbox.
func BuildLightingRig(preset Preset, bbox math3d.BBox3) LightingRig {
	if bbox.IsEmpty() {
		bbox = math3d.BBox3{
			Min: math3d.Vec3{X: -5, Y: -5, Z: -2},
			Max: math3d.Vec3{X: 5, Y: 5, Z: 2},
		}
	}
	c := bbox.Center()
	s := bbox.Size().Norm()
	if s < 1.0 {
		s = 10.0
	}
	eScale := (s / 14.0) * (s / 14.0)

	rig := LightingRig{
		Preset:    preset,
		FloorZ:    bbox.Min.Z - 0.02,
		FloorSize: math.Max(s*12.0, 80.0),
	}

	switch preset {
	case PresetHangarDaylight:
		rig.BackgroundColor = [4]float64{0.26, 0.30, 0.36, 1.0}
		rig.BackgroundStrength = 0.55
		rig.FloorColor = [4]float64{0.24, 0.26, 0.28, 1.0}
		rig.FloorRoughness = 0.54
		rig.Lights = []AreaLight{
			{Name: "HangarBay1", Position: math3d.Vec3{X: c.X - 0.3*s, Y: c.Y - 0.2*s, Z: c.Z + 0.9*s}, Target: c, Energy: 4480 * eScale, SizeX: 0.9 * s, SizeY: 0.35 * s, Color: [3]float64{0.98, 0.99, 1.0}},
			{Name: "HangarBay2", Position: math3d.Vec3{X: c.X + 0.4*s, Y: c.Y + 0.3*s, Z: c.Z + 0.9*s}, Target: c, Energy: 3640 * eScale, SizeX: 0.9 * s, SizeY: 0.35 * s, Color: [3]float64{0.95, 0.97, 1.0}},
			{Name: "HangarFill", Position: math3d.Vec3{X: c.X - 0.8*s, Y: c.Y - 0.9*s, Z: c.Z + 0.4*s}, Target: c, Energy: 2100 * eScale, SizeX: 0.8 * s, SizeY: 0.50 * s, Color: [3]float64{0.90, 0.94, 1.0}},
		}
	case PresetTarmacSunset:
		rig.BackgroundColor = [4]float64{0.35, 0.24, 0.16, 1.0}
		rig.BackgroundStrength = 0.45
		rig.FloorColor = [4]float64{0.07, 0.075, 0.08, 1.0}
		rig.FloorRoughness = 0.65
		rig.UseSkyTexture = true
		rig.SunElevationDeg = 11.0
		rig.SunRotationDeg = 215.0
		rig.Lights = []AreaLight{
			{Name: "SunsetRim", Position: math3d.Vec3{X: c.X + 0.8*s, Y: c.Y + 0.8*s, Z: c.Z + 0.5*s}, Target: c, Energy: 1960 * eScale, SizeX: 0.7 * s, SizeY: 0.40 * s, Color: [3]float64{0.72, 0.84, 1.0}},
		}
	case PresetXRayCutaway:
		rig.BackgroundColor = [4]float64{0.012, 0.018, 0.030, 1.0}
		rig.BackgroundStrength = 0.25
		rig.FloorColor = [4]float64{0.016, 0.022, 0.034, 1.0}
		rig.FloorRoughness = 0.54
		rig.Lights = []AreaLight{
			{Name: "XRayKey", Position: math3d.Vec3{X: c.X - 0.75*s, Y: c.Y - 0.85*s, Z: c.Z + 0.85*s}, Target: c, Energy: 3360 * eScale, SizeX: 0.75 * s, SizeY: 0.50 * s, Color: [3]float64{1.0, 0.98, 0.95}},
			{Name: "XRayRim", Position: math3d.Vec3{X: c.X + 0.85*s, Y: c.Y + 0.75*s, Z: c.Z + 0.65*s}, Target: c, Energy: 3920 * eScale, SizeX: 0.90 * s, SizeY: 0.35 * s, Color: [3]float64{0.68, 0.86, 1.0}},
			{Name: "XRayFill", Position: math3d.Vec3{X: c.X - 0.40*s, Y: c.Y + 0.95*s, Z: c.Z + 0.35*s}, Target: c, Energy: 1260 * eScale, SizeX: 0.80 * s, SizeY: 0.45 * s, Color: [3]float64{0.78, 0.90, 1.0}},
			{Name: "XRayOverhead", Position: math3d.Vec3{X: c.X, Y: c.Y, Z: c.Z + 1.10*s}, Target: c, Energy: 1680 * eScale, SizeX: 1.10 * s, SizeY: 0.28 * s, Color: [3]float64{0.92, 0.96, 1.0}},
		}
	default:
		rig.Preset = PresetStudioDark
		rig.BackgroundColor = [4]float64{0.014, 0.018, 0.024, 1.0}
		rig.BackgroundStrength = 0.22
		rig.FloorColor = [4]float64{0.022, 0.025, 0.032, 1.0}
		rig.FloorRoughness = 0.54
		rig.Lights = []AreaLight{
			{Name: "StudioKey", Position: math3d.Vec3{X: c.X - 0.75*s, Y: c.Y - 0.85*s, Z: c.Z + 0.85*s}, Target: c, Energy: 3640 * eScale, SizeX: 0.80 * s, SizeY: 0.50 * s, Color: [3]float64{1.0, 0.96, 0.90}},
			{Name: "StudioRim", Position: math3d.Vec3{X: c.X + 0.85*s, Y: c.Y + 0.75*s, Z: c.Z + 0.60*s}, Target: c, Energy: 4200 * eScale, SizeX: 0.90 * s, SizeY: 0.35 * s, Color: [3]float64{0.72, 0.86, 1.0}},
			{Name: "StudioFill", Position: math3d.Vec3{X: c.X - 0.35*s, Y: c.Y + 0.95*s, Z: c.Z + 0.40*s}, Target: c, Energy: 1190 * eScale, SizeX: 0.85 * s, SizeY: 0.45 * s, Color: [3]float64{0.80, 0.90, 1.0}},
			{Name: "StudioStrip", Position: math3d.Vec3{X: c.X, Y: c.Y, Z: c.Z + 1.15*s}, Target: c, Energy: 2100 * eScale, SizeX: 1.20 * s, SizeY: 0.22 * s, Color: [3]float64{0.96, 0.98, 1.0}},
		}
	}
	return rig
}

// CameraParams holds exact world-space camera basis and projection parameters.
type CameraParams struct {
	Eye        math3d.Vec3
	Target     math3d.Vec3
	Right      math3d.Vec3
	Up         math3d.Vec3
	Forward    math3d.Vec3
	FOVDeg     float64
	OrthoHalfH float64
	Near       float64
	Far        float64
	IsOrtho    bool
}

// ResolveCamera computes exact camera parameters from cam, auto-fitting to bbox when unset.
func ResolveCamera(cam camera.State, bbox math3d.BBox3, width, height int) CameraParams {
	if cam.Distance <= 0 && cam.OrthoHalfH <= 0 {
		cam = camera.DefaultIso()
		if !bbox.IsEmpty() {
			aspect := float64(width) / float64(max(height, 1))
			cam.FitBBoxAspect(bbox, aspect)
		}
	}
	if cam.FOVDeg <= 1.0 {
		cam.FOVDeg = 38.0
	}
	if cam.OrthoHalfH <= 0 {
		cam.OrthoHalfH = 8.0
	}
	near := cam.Near
	if near <= 0 {
		near = 0.05
	}
	far := cam.Far
	if far <= near+1.0 {
		far = 5000.0
	}
	right, up, fwd := cam.Basis()
	return CameraParams{
		Eye:        cam.Eye(),
		Target:     cam.Target,
		Right:      right,
		Up:         up,
		Forward:    fwd,
		FOVDeg:     cam.FOVDeg,
		OrthoHalfH: cam.OrthoHalfH,
		Near:       near,
		Far:        far,
		IsOrtho:    cam.Proj == camera.Orthographic,
	}
}

// TurntableCameraRig generates an evenly spaced 360-degree camera orbit around bbox.
func TurntableCameraRig(bbox math3d.BBox3, steps int, elevDeg float64, width, height int) []CameraParams {
	if steps < 1 {
		steps = 8
	}
	aspect := float64(max(width, 1)) / float64(max(height, 1))
	base := camera.DefaultIso()
	base.PitchRad = elevDeg * math.Pi / 180.0
	if !bbox.IsEmpty() {
		base.FitBBoxAspect(bbox, aspect)
	}
	out := make([]CameraParams, steps)
	for i := 0; i < steps; i++ {
		c := base
		c.YawRad = 2.0 * math.Pi * float64(i) / float64(steps)
		out[i] = ResolveCamera(c, bbox, width, height)
	}
	return out
}

// Options configures a headless Blender Cycles studio render invocation.
type Options struct {
	Width   int
	Height  int
	Samples int
	Camera  camera.State
	Preset  Preset
	Device  string // "auto", "hip", or "cpu"
	OutPath string // Optional destination PNG path; temp file used when empty
	Denoise bool
}

// DefaultOptions returns standard 1280x720 studio_dark render options.
func DefaultOptions() Options {
	return Options{
		Width:   defaultWidth,
		Height:  defaultHeight,
		Samples: defaultSamples,
		Camera:  camera.DefaultIso(),
		Preset:  PresetStudioDark,
		Device:  "auto",
		Denoise: true,
	}
}

// Result holds the rendered image and execution metadata from RenderScene.
type Result struct {
	PNGPath        string
	Image          *image.RGBA
	DeviceUsed     string
	BlenderVersion string
	Duration       time.Duration
	TriangleCount  int
}

// Available locates the system blender binary and queries its version.
func Available() (binPath, version string, ok bool) {
	bin, err := exec.LookPath("blender")
	if err != nil {
		return "", "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return "", "", false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return bin, trimmed, true
		}
	}
	return bin, "Blender", true
}

// ValidateOptions validates and normalizes studio render options.
func ValidateOptions(opts Options) (Options, error) {
	out := opts
	if out.Width < 0 || out.Height < 0 {
		return Options{}, fmt.Errorf("%w: negative dimensions %dx%d", ErrInvalidOptions, out.Width, out.Height)
	}
	if out.Width > maxDim || out.Height > maxDim {
		return Options{}, fmt.Errorf("%w: dimensions %dx%d exceed maximum %d", ErrInvalidOptions, out.Width, out.Height, maxDim)
	}
	if out.Width == 0 {
		out.Width = defaultWidth
	} else if out.Width < minDim {
		out.Width = minDim
	}
	if out.Height == 0 {
		out.Height = defaultHeight
	} else if out.Height < minDim {
		out.Height = minDim
	}
	if out.Samples < 0 {
		return Options{}, fmt.Errorf("%w: negative samples %d", ErrInvalidOptions, out.Samples)
	}
	if out.Samples == 0 {
		out.Samples = defaultSamples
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
		return Options{}, fmt.Errorf("%w: unknown preset %q", ErrInvalidOptions, out.Preset)
	}
	dev := strings.ToLower(strings.TrimSpace(out.Device))
	if dev == "" {
		dev = "auto"
	}
	switch dev {
	case "auto", "hip", "cpu":
		out.Device = dev
	default:
		return Options{}, fmt.Errorf("%w: unknown device %q", ErrInvalidOptions, out.Device)
	}
	if out.OutPath != "" {
		cleanPath, err := validateOutPath(out.OutPath)
		if err != nil {
			return Options{}, err
		}
		out.OutPath = cleanPath
	}
	return out, nil
}

func validateOutPath(p string) (string, error) {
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
		return "", fmt.Errorf("%w: output path must name a file: %q", ErrInvalidOptions, p)
	}
	if strings.ToLower(filepath.Ext(cleaned)) != ".png" {
		return "", fmt.Errorf("%w: output path must end in .png: %q", ErrInvalidOptions, p)
	}
	return cleaned, nil
}

// BuildBlenderScript generates a self-contained Blender Python script configuring
// Cycles, Principled BSDF studio materials, lighting rig, and camera framing.
func BuildBlenderScript(objPath, outPath string, opts Options, cam CameraParams, rig LightingRig) string {
	var b strings.Builder
	pyBool := func(v bool) string {
		if v {
			return "True"
		}
		return "False"
	}
	fmt.Fprintf(&b, `# Auto-generated by Gongjang-core Studio Renderer
import math, bpy
from mathutils import Matrix, Vector

OBJ_PATH = %s
OUT_PATH = %s
WIDTH, HEIGHT, SAMPLES = %d, %d, %d
REQ_DEVICE = %s
USE_DENOISE = %s
CAM_EYE = (%.6f, %.6f, %.6f)
CAM_RIGHT = (%.6f, %.6f, %.6f)
CAM_UP = (%.6f, %.6f, %.6f)
CAM_FWD = (%.6f, %.6f, %.6f)
CAM_FOV_DEG, CAM_ORTHO_HALF_H = %.6f, %.6f
CAM_NEAR, CAM_FAR, CAM_IS_ORTHO = %.6f, %.6f, %s

bpy.ops.wm.read_factory_settings(use_empty=True)
sc = bpy.context.scene
sc.render.engine = 'CYCLES'
sc.cycles.samples = SAMPLES
sc.cycles.use_adaptive_sampling = True
sc.cycles.use_denoising = USE_DENOISE
sc.cycles.device = 'CPU'
print(%s + 'CPU', flush=True)
sc.render.resolution_x, sc.render.resolution_y = WIDTH, HEIGHT
sc.render.filepath = OUT_PATH
sc.render.image_settings.file_format = 'PNG'
`,
		strconv.Quote(objPath), strconv.Quote(outPath),
		opts.Width, opts.Height, opts.Samples,
		strconv.Quote(opts.Device), pyBool(opts.Denoise),
		cam.Eye.X, cam.Eye.Y, cam.Eye.Z,
		cam.Right.X, cam.Right.Y, cam.Right.Z,
		cam.Up.X, cam.Up.Y, cam.Up.Z,
		cam.Forward.X, cam.Forward.Y, cam.Forward.Z,
		cam.FOVDeg, cam.OrthoHalfH,
		cam.Near, cam.Far, pyBool(cam.IsOrtho),
		strconv.Quote(deviceMarker),
	)

	// Emit material definitions from DefaultMaterialCatalog.
	b.WriteString("mats = {}\n")
	for _, m := range DefaultMaterialCatalog() {
		fmt.Fprintf(&b,
			"m = bpy.data.materials.new(%s); m.use_nodes = True; bsdf = m.node_tree.nodes['Principled BSDF']; "+
				"bsdf.inputs['Base Color'].default_value = (%.3f, %.3f, %.3f, %.3f); "+
				"bsdf.inputs['Metallic'].default_value = %.3f; bsdf.inputs['Roughness'].default_value = %.3f; mats[%s] = m\n",
			strconv.Quote(m.ID), m.BaseColor[0], m.BaseColor[1], m.BaseColor[2], m.BaseColor[3],
			m.Metallic, m.Roughness, strconv.Quote(m.ID),
		)
	}

	// Emit lighting rig.
	fmt.Fprintf(&b,
		"bpy.ops.mesh.primitive_plane_add(size=%.3f, location=(0, 0, %.4f))\n",
		rig.FloorSize, rig.FloorZ,
	)
	for _, l := range rig.Lights {
		fmt.Fprintf(&b,
			"ld = bpy.data.lights.new(%s, type='AREA'); ld.energy = %.2f; ld.size = %.3f; ld.size_y = %.3f; ld.color = (%.3f, %.3f, %.3f); "+
				"lo = bpy.data.objects.new(%s, ld); sc.collection.objects.link(lo); lo.location = Vector((%.4f, %.4f, %.4f)); "+
				"lo.rotation_euler = (Vector((%.4f, %.4f, %.4f)) - lo.location).to_track_quat('-Z', 'Y').to_euler()\n",
			strconv.Quote(l.Name), l.Energy, l.SizeX, l.SizeY, l.Color[0], l.Color[1], l.Color[2],
			strconv.Quote(l.Name), l.Position.X, l.Position.Y, l.Position.Z,
			l.Target.X, l.Target.Y, l.Target.Z,
		)
	}

	b.WriteString(`bpy.ops.wm.obj_import(filepath=OBJ_PATH, forward_axis='Y', up_axis='Z')
cam_d = bpy.data.cameras.new('StudioCam')
cam_o = bpy.data.objects.new('StudioCam', cam_d)
sc.collection.objects.link(cam_o)
sc.camera = cam_o
cam_d.clip_start, cam_d.clip_end = CAM_NEAR, CAM_FAR
if CAM_IS_ORTHO:
    cam_d.type = 'ORTHO'; cam_d.ortho_scale = 2.0 * CAM_ORTHO_HALF_H
else:
    cam_d.type = 'PERSP'; cam_d.lens_unit = 'FOV'; cam_d.angle = math.radians(CAM_FOV_DEG)
r, u, z, e = Vector(CAM_RIGHT).normalized(), Vector(CAM_UP).normalized(), (-Vector(CAM_FWD)).normalized(), Vector(CAM_EYE)
cam_o.matrix_world = Matrix(((r.x, u.x, z.x, e.x), (r.y, u.y, z.y, e.y), (r.z, u.z, z.z, e.z), (0, 0, 0, 1)))
bpy.ops.render.render(write_still=True)
`)
	return b.String()
}

// RenderScene exports sc to a multi-material OBJ, invokes Blender Cycles headless,
// and returns the decoded RGBA image and metadata.
func RenderScene(ctx context.Context, sc *scene.Scene, opts Options) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("studio: %w", err)
	}
	if sc == nil {
		return nil, ErrEmptyScene
	}
	norm, err := ValidateOptions(opts)
	if err != nil {
		return nil, err
	}
	bin, version, ok := Available()
	if !ok {
		return nil, ErrBlenderNotFound
	}
	workDir, err := os.MkdirTemp("", "gongjang-studio-*")
	if err != nil {
		return nil, fmt.Errorf("studio: create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	objPath := filepath.Join(workDir, "scene.obj")
	f, err := os.Create(objPath)
	if err != nil {
		return nil, fmt.Errorf("studio: create obj: %w", err)
	}
	triCount, _, expErr := ExportSceneOBJ(f, sc, norm.Preset == PresetXRayCutaway)
	closeErr := f.Close()
	if expErr != nil {
		return nil, expErr
	}
	if closeErr != nil {
		return nil, fmt.Errorf("studio: close obj: %w", closeErr)
	}

	outPath := norm.OutPath
	if outPath == "" {
		outPath = filepath.Join(workDir, "render.png")
	} else if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, fmt.Errorf("studio: create output dir: %w", err)
	}

	bbox := SceneBounds(sc)
	camParams := ResolveCamera(norm.Camera, bbox, norm.Width, norm.Height)
	rig := BuildLightingRig(norm.Preset, bbox)
	scriptPath := filepath.Join(workDir, "render.py")
	if err := os.WriteFile(scriptPath, []byte(BuildBlenderScript(objPath, outPath, norm, camParams, rig)), 0o600); err != nil {
		return nil, fmt.Errorf("studio: write script: %w", err)
	}

	start := time.Now()
	cmd := exec.CommandContext(ctx, bin, "--background", "--factory-startup", "--python", scriptPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("studio: blender failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	img, err := decodePNGToRGBA(outPath)
	if err != nil {
		return nil, fmt.Errorf("studio: decode png: %w", err)
	}
	return &Result{
		PNGPath:        outPath,
		Image:          img,
		DeviceUsed:     parseDeviceUsed(stdout.String()),
		BlenderVersion: version,
		Duration:       time.Since(start),
		TriangleCount:  triCount,
	}, nil
}

func decodePNGToRGBA(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	src, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba, nil
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst, nil
}

func parseDeviceUsed(stdout string) string {
	for _, line := range strings.Split(stdout, "\n") {
		if idx := strings.Index(line, deviceMarker); idx >= 0 {
			if val := strings.TrimSpace(line[idx+len(deviceMarker):]); val != "" {
				return val
			}
		}
	}
	return "CPU"
}
