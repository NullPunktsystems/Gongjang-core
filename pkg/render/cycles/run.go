package cycles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	png "github.com/NullPunktsystems/Gongjang-core/pkg/fastpng"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// DefaultTimeout bounds a render when Job.Timeout is zero.
const DefaultTimeout = 10 * time.Minute

// Sentinel errors for staging and execution.
var (
	ErrEmptyGeometry = errors.New("cycles: OBJ geometry is empty")
	ErrBadOutput     = errors.New("cycles: blender produced no valid PNG")
)

// Runner executes the Blender binary. The default shells out; tests inject a
// fake so no Blender install is needed.
type Runner func(ctx context.Context, bin string, args []string) (stdout, stderr string, err error)

func execRunner(ctx context.Context, bin string, args []string) (string, string, error) {
	var so, se bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	return so.String(), se.String(), err
}

// Job describes one render: Wavefront geometry plus how to shade and frame it.
type Job struct {
	OBJ       []byte        // Wavefront OBJ (required)
	MTL       []byte        // optional; written next to the OBJ as scene.mtl
	BBox      math3d.BBox3  // scene bounds for lights and camera fit
	Materials []PBRMaterial // matched by OBJ object/material name
	Options   Options
	Blender   string        // binary path; discovered when empty
	Timeout   time.Duration // DefaultTimeout when zero
	Runner    Runner        // execRunner when nil
}

// Result holds the verified render and execution metadata.
type Result struct {
	PNGPath        string
	Image          *image.RGBA
	DeviceUsed     string
	BlenderVersion string
	Duration       time.Duration
}

// Stage writes the OBJ, MTL and generated Blender script into dir and returns
// the script path and the resolved output PNG path.
func Stage(dir string, job Job) (scriptPath, outPath string, err error) {
	if len(bytes.TrimSpace(job.OBJ)) == 0 {
		return "", "", ErrEmptyGeometry
	}
	norm, err := ValidateOptions(job.Options)
	if err != nil {
		return "", "", err
	}
	preset, err := LookupPreset(norm.Preset)
	if err != nil {
		return "", "", err
	}
	backends, err := Backends(norm.Device)
	if err != nil {
		return "", "", err
	}
	outPath = norm.OutPath
	if outPath == "" {
		outPath = filepath.Join(dir, "render.png")
	} else if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", "", fmt.Errorf("cycles: create output dir: %w", err)
	}

	objPath := filepath.Join(dir, "scene.obj")
	if err := os.WriteFile(objPath, job.OBJ, 0o600); err != nil {
		return "", "", fmt.Errorf("cycles: write obj: %w", err)
	}
	if len(job.MTL) > 0 {
		if err := os.WriteFile(filepath.Join(dir, "scene.mtl"), job.MTL, 0o600); err != nil {
			return "", "", fmt.Errorf("cycles: write mtl: %w", err)
		}
	}

	cfg := newScriptConfig(job.BBox)
	cfg.OBJPath, cfg.OutPath = objPath, outPath
	cfg.Width, cfg.Height, cfg.Samples, cfg.Denoise = norm.Width, norm.Height, norm.Samples, norm.Denoise
	cfg.Backends, cfg.Preset = backends, preset
	cfg.Materials = job.Materials
	if len(cfg.Materials) == 0 || !hasMaterial(cfg.Materials, DefaultMaterial.Name) {
		cfg.Materials = append(append([]PBRMaterial(nil), cfg.Materials...), DefaultMaterial)
	}
	cfg.Camera = ResolveCamera(norm.Camera, job.BBox, norm.Width, norm.Height)

	src, err := buildBlenderScript(cfg)
	if err != nil {
		return "", "", fmt.Errorf("cycles: build script: %w", err)
	}
	scriptPath = filepath.Join(dir, "render_cycles.py")
	if err := os.WriteFile(scriptPath, []byte(src), 0o600); err != nil {
		return "", "", fmt.Errorf("cycles: write script: %w", err)
	}
	return scriptPath, outPath, nil
}

func hasMaterial(ms []PBRMaterial, name string) bool {
	for _, m := range ms {
		if m.Name == name {
			return true
		}
	}
	return false
}

// Render stages job in a temp dir, runs Blender headless with a timeout, and
// verifies the output is a PNG of the requested size. When Options.OutPath is
// empty the PNG lands in a temp file the caller owns (Result.PNGPath).
func Render(ctx context.Context, job Job) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("cycles: %w", err)
	}
	norm, err := ValidateOptions(job.Options)
	if err != nil {
		return nil, err
	}
	bin, version := job.Blender, "Blender"
	if bin == "" {
		var ok bool
		if bin, version, ok = Available(); !ok {
			return nil, ErrBlenderNotFound
		}
	}

	createdTempOut := false
	if norm.OutPath == "" {
		f, err := os.CreateTemp("", "gongjang-cycles-*.png")
		if err != nil {
			return nil, fmt.Errorf("cycles: create output png: %w", err)
		}
		norm.OutPath = f.Name()
		createdTempOut = true
		if err := f.Close(); err != nil {
			os.Remove(norm.OutPath)
			return nil, fmt.Errorf("cycles: close output png: %w", err)
		}
	}
	job.Options = norm
	res, err := runStaged(ctx, job, bin, version)
	if err != nil && createdTempOut {
		os.Remove(norm.OutPath)
	}
	return res, err
}

func runStaged(ctx context.Context, job Job, bin, version string) (*Result, error) {
	dir, err := os.MkdirTemp("", "gongjang-cycles-*")
	if err != nil {
		return nil, fmt.Errorf("cycles: create temp dir: %w", err)
	}
	defer os.RemoveAll(dir)

	scriptPath, outPath, err := Stage(dir, job)
	if err != nil {
		return nil, err
	}

	timeout := job.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	run := job.Runner
	if run == nil {
		run = execRunner
	}

	start := time.Now()
	stdout, stderr, err := run(ctx, bin, []string{"--background", "--factory-startup", "--python", scriptPath})
	elapsed := time.Since(start)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("cycles: blender aborted after %s: %w", elapsed.Round(time.Millisecond), ctxErr)
		}
		tail := lastLines(stderr, 12)
		if tail == "" {
			tail = lastLines(stdout, 12)
		}
		return nil, fmt.Errorf("cycles: blender failed: %w (output: %s)", err, tail)
	}

	img, err := VerifyPNG(outPath, job.Options.Width, job.Options.Height)
	if err != nil {
		return nil, err
	}
	return &Result{
		PNGPath: outPath, Image: img, DeviceUsed: ParseDeviceUsed(stdout),
		BlenderVersion: version, Duration: elapsed,
	}, nil
}

// VerifyPNG decodes path and checks it is a PNG of exactly wxh pixels.
func VerifyPNG(path string, w, h int) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadOutput, err)
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadOutput, err)
	}
	b := src.Bounds()
	if b.Dx() != w || b.Dy() != h {
		return nil, fmt.Errorf("%w: got %dx%d, want %dx%d", ErrBadOutput, b.Dx(), b.Dy(), w, h)
	}
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba, nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst, nil
}

func lastLines(s string, maxLines int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, " | ")
}
