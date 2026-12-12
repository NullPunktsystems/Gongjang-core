package cycles

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

const tinyOBJ = "o tri\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"

func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
}

// outPathFromScript recovers the render output path embedded in the generated
// Blender script's JSON config literal.
func outPathFromScript(t *testing.T, scriptPath string) string {
	t.Helper()
	src, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	const key = `out_path\":\"`
	i := strings.Index(string(src), key)
	if i < 0 {
		t.Fatal("out_path not found in script")
	}
	rest := string(src)[i+len(key):]
	return rest[:strings.Index(rest, `\"`)]
}

func TestPresetsEmbeddedAndComplete(t *testing.T) {
	t.Parallel()
	ps, err := Presets()
	if err != nil || len(ps) < 4 {
		t.Fatalf("presets: %d %v", len(ps), err)
	}
	seen := map[string]bool{}
	for _, p := range ps {
		if seen[p.ID] || len(p.Lights) == 0 {
			t.Errorf("preset %q duplicate or lightless", p.ID)
		}
		seen[p.ID] = true
	}
	if _, err := LookupPreset(DefaultPreset); err != nil {
		t.Fatal(err)
	}
	if _, err := LookupPreset("nope"); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("want ErrInvalidOptions, got %v", err)
	}
}

func TestBackends(t *testing.T) {
	t.Parallel()
	cases := map[string][]string{"cpu": nil, "ROCm": {"HIP"}, "cuda": {"CUDA"}, "metal": {"METAL"}}
	for in, want := range cases {
		got, err := Backends(in)
		if err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("Backends(%q) = %v, %v", in, got, err)
		}
	}
	if got, _ := Backends(""); len(got) != 5 || got[0] != "OPTIX" {
		t.Errorf("auto order: %v", got)
	}
	if _, err := Backends("tpu"); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("want ErrInvalidOptions, got %v", err)
	}
}

func TestParseDeviceUsed(t *testing.T) {
	t.Parallel()
	if got := ParseDeviceUsed("x\nGONGJANG_CYCLES_DEVICE=HIP (RX 7900)\n"); got != "HIP (RX 7900)" {
		t.Errorf("got %q", got)
	}
	if got := ParseDeviceUsed("nothing"); got != "CPU" {
		t.Errorf("got %q", got)
	}
}

func TestValidateOptions(t *testing.T) {
	t.Parallel()
	got, err := ValidateOptions(Options{Width: 10, Samples: 9999})
	if err != nil {
		t.Fatal(err)
	}
	if got.Width != minDim || got.Height != defaultHeight || got.Samples != maxSamples || got.Preset != DefaultPreset || got.Device != "auto" {
		t.Errorf("normalization: %+v", got)
	}
	bad := []Options{
		{Width: -1}, {Width: maxDim + 1}, {Samples: -1}, {Preset: "x"}, {Device: "x"},
		{OutPath: "../a.png"}, {OutPath: "a.jpg"}, {OutPath: "a\n.png"}, {OutPath: "."},
	}
	for _, o := range bad {
		if _, err := ValidateOptions(o); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("%+v: want ErrInvalidOptions, got %v", o, err)
		}
	}
}

func TestStageWritesScriptWithPresetLights(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bbox := math3d.BBox3{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	opts := DefaultOptions()
	opts.Preset = "xray_cutaway"
	script, out, err := Stage(dir, Job{OBJ: []byte(tinyOBJ), MTL: []byte("newmtl a\n"), BBox: bbox, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	if out != filepath.Join(dir, "render.png") {
		t.Errorf("out = %q", out)
	}
	for _, f := range []string{"scene.obj", "scene.mtl", "render_cycles.py"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	src, _ := os.ReadFile(script)
	for _, want := range []string{"XRayKey", "bpy.ops.render.render", "GONGJANG_CYCLES_DEVICE", "OPTIX"} {
		if !strings.Contains(string(src), want) {
			t.Errorf("script missing %q", want)
		}
	}
	if _, _, err := Stage(t.TempDir(), Job{Options: opts}); !errors.Is(err, ErrEmptyGeometry) {
		t.Errorf("empty OBJ: %v", err)
	}
}

func TestRenderWithFakeRunner(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "sub", "hero.png")
	opts := DefaultOptions()
	opts.Width, opts.Height, opts.OutPath = 320, 320, out
	var gotArgs []string
	job := Job{
		OBJ: []byte(tinyOBJ), Options: opts, Blender: "/fake/blender",
		Runner: func(_ context.Context, bin string, args []string) (string, string, error) {
			gotArgs = args
			writePNG(t, out, 320, 320)
			return "GONGJANG_CYCLES_DEVICE=CUDA (A100)\n", "", nil
		},
	}
	res, err := Render(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	if res.DeviceUsed != "CUDA (A100)" || res.Image.Bounds().Dx() != 320 || res.PNGPath != out {
		t.Errorf("result: %+v", res)
	}
	if len(gotArgs) != 4 || gotArgs[0] != "--background" || !strings.HasSuffix(gotArgs[3], "render_cycles.py") {
		t.Errorf("args: %v", gotArgs)
	}
}

func TestRenderTempOutputAndFailures(t *testing.T) {
	t.Parallel()
	opts := DefaultOptions()
	opts.Width, opts.Height = 320, 320
	base := Job{OBJ: []byte(tinyOBJ), Options: opts, Blender: "/fake/blender"}

	ok := base
	ok.Runner = func(_ context.Context, _ string, args []string) (string, string, error) {
		path := outPathFromScript(t, args[3])
		writePNG(t, path, 320, 320)
		return "", "", nil
	}
	res, err := Render(context.Background(), ok)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(res.PNGPath)

	fail := base
	fail.Runner = func(context.Context, string, []string) (string, string, error) {
		return "", "line1\nboom", errors.New("exit 1")
	}
	if _, err := Render(context.Background(), fail); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("want blender failure with stderr tail, got %v", err)
	}

	noPNG := base
	noPNG.Runner = func(context.Context, string, []string) (string, string, error) { return "", "", nil }
	if _, err := Render(context.Background(), noPNG); !errors.Is(err, ErrBadOutput) {
		t.Errorf("want ErrBadOutput, got %v", err)
	}

	wrongSize := base
	wrongSize.Runner = func(_ context.Context, _ string, args []string) (string, string, error) {
		writePNG(t, outPathFromScript(t, args[3]), 100, 100)
		return "", "", nil
	}
	if _, err := Render(context.Background(), wrongSize); !errors.Is(err, ErrBadOutput) {
		t.Errorf("want ErrBadOutput for size mismatch, got %v", err)
	}

	timeout := base
	timeout.Timeout = 20 * time.Millisecond
	timeout.Runner = func(ctx context.Context, _ string, _ []string) (string, string, error) {
		<-ctx.Done()
		return "", "", ctx.Err()
	}
	if _, err := Render(context.Background(), timeout); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("want deadline exceeded, got %v", err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Render(cancelled, base); !errors.Is(err, context.Canceled) {
		t.Errorf("want canceled, got %v", err)
	}
}

func TestRenderNoBlender(t *testing.T) {
	t.Setenv(blenderEnvVar, filepath.Join(t.TempDir(), "missing"))
	if _, err := Render(context.Background(), Job{OBJ: []byte(tinyOBJ), Options: DefaultOptions()}); !errors.Is(err, ErrBlenderNotFound) {
		t.Fatalf("want ErrBlenderNotFound, got %v", err)
	}
}
