package video

import (
	"archive/tar"
	"bufio"
	"bytes"
	"github.com/klauspost/compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/colab"
	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

const (
	defaultColabWorkDir   = "/content/nullpunkt_video"
	defaultColabBundleTar = "/content/nullpunkt_video_bundle.tar.gz"
	defaultColabRemoteMP4 = "/content/nullpunkt_video/showcase.mp4"
	colabCleanupTimeout   = 15 * time.Second
)

// LocalCyclesRequest configures a local headless Blender Cycles video render
// from an exported video bundle directory (render_video.py + video_manifest.json).
type LocalCyclesRequest struct {
	BundleDir  string
	OutMP4Path string
	BlenderBin string // Optional override; auto-discovered via PATH if empty
	FrameCount int
	OnProgress func(frame, total int, stage string)
}

// ColabCyclesRequest configures a Google Colab GPU Blender Cycles video offload.
type ColabCyclesRequest struct {
	BundleDir     string
	OutMP4Path    string
	GPU           colab.GPU
	SessionPrefix string // Optional prefix (default "np-video")
	FrameCount    int
	Client        *colab.Client // Optional injected client (uses colab.NewClient() if nil)
	OnProgress    func(frame, total int, stage string)
}

// CyclesVideoResult holds execution metadata for a completed Cycles MP4 video render.
type CyclesVideoResult struct {
	MP4Path        string
	DeviceUsed     string
	BlenderVersion string
	SessionName    string
	Duration       time.Duration
	FrameCount     int
	FileSizeBytes  int64
}

// RunLocalCyclesVideo executes headless Blender Cycles against an exported video
// bundle directory and copies the rendered MP4 to req.OutMP4Path.
func RunLocalCyclesVideo(ctx context.Context, req LocalCyclesRequest) (*CyclesVideoResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := safeio.ValidateSafePath(req.BundleDir); err != nil {
		return nil, fmt.Errorf("video local cycles: invalid bundle dir: %w", err)
	}
	if req.OutMP4Path != "" {
		if err := safeio.ValidateSafePath(req.OutMP4Path); err != nil {
			return nil, fmt.Errorf("video local cycles: invalid output path: %w", err)
		}
	}

	bin := strings.TrimSpace(req.BlenderBin)
	if bin == "" {
		var err error
		bin, err = exec.LookPath("blender")
		if err != nil {
			return nil, fmt.Errorf("video local cycles: blender executable not found in PATH")
		}
	}

	scriptPath := filepath.Join(req.BundleDir, "render_video.py")
	manifestPath := filepath.Join(req.BundleDir, "video_manifest.json")
	if _, err := os.Stat(scriptPath); err != nil {
		return nil, fmt.Errorf("video local cycles: missing render_video.py: %w", err)
	}
	if _, err := os.Stat(manifestPath); err != nil {
		return nil, fmt.Errorf("video local cycles: missing video_manifest.json: %w", err)
	}

	start := time.Now()
	cmd := exec.CommandContext(ctx, bin, "--background", "--factory-startup", "--python", scriptPath, "--", manifestPath)
	cmd.Dir = req.BundleDir
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("video local cycles: stdout pipe: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("video local cycles: start blender: %w", err)
	}

	deviceUsed := "CPU"
	sc := bufio.NewScanner(stdoutPipe)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if dev, ok := parseDeviceLine(line); ok {
			deviceUsed = dev
		}
		if f, tot, ok := parseFrameProgress(line); ok && req.OnProgress != nil {
			req.OnProgress(f, tot, "rendering_cycles_local")
		}
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("video local cycles: blender failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	produced := filepath.Join(req.BundleDir, "showcase.mp4")
	finalPath := produced
	if req.OutMP4Path != "" {
		data, err := os.ReadFile(produced)
		if err != nil {
			return nil, fmt.Errorf("video local cycles: read produced mp4: %w", err)
		}
		if err := safeio.WriteFileAtomic(req.OutMP4Path, data, 0o600); err != nil {
			return nil, fmt.Errorf("video local cycles: write output mp4: %w", err)
		}
		finalPath = req.OutMP4Path
	}

	var sizeBytes int64
	if fi, err := os.Stat(finalPath); err == nil {
		sizeBytes = fi.Size()
	}
	return &CyclesVideoResult{
		MP4Path:       finalPath,
		DeviceUsed:    deviceUsed,
		Duration:      time.Since(start),
		FrameCount:    req.FrameCount,
		FileSizeBytes: sizeBytes,
	}, nil
}

// PackBundleTarGz deterministically packs all regular files inside bundleDir into
// a gzip-compressed tar archive at dstTarGz.
func PackBundleTarGz(bundleDir, dstTarGz string) error {
	if err := safeio.ValidateSafePath(bundleDir); err != nil {
		return fmt.Errorf("video pack bundle: %w", err)
	}
	if err := safeio.ValidateSafePath(dstTarGz); err != nil {
		return fmt.Errorf("video pack bundle dst: %w", err)
	}

	var relFiles []string
	if err := filepath.Walk(bundleDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(bundleDir, p)
		if err != nil {
			return err
		}
		relFiles = append(relFiles, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		return fmt.Errorf("video pack bundle walk: %w", err)
	}
	sort.Strings(relFiles)
	if len(relFiles) == 0 {
		return fmt.Errorf("video pack bundle: directory %q contains no files", bundleDir)
	}

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, rel := range relFiles {
		full := filepath.Join(bundleDir, filepath.FromSlash(rel))
		data, err := os.ReadFile(full)
		if err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return fmt.Errorf("video pack bundle read %q: %w", rel, err)
		}
		hdr := &tar.Header{
			Name:    rel,
			Mode:    0o644,
			Size:    int64(len(data)),
			ModTime: time.Unix(0, 0).UTC(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return err
		}
		if _, err := io.Copy(tw, bytes.NewReader(data)); err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gw.Close()
		return err
	}
	if err := gw.Close(); err != nil {
		return err
	}
	return safeio.WriteFileAtomic(dstTarGz, buf.Bytes(), 0o600)
}

// ColabVideoBootstrapScript generates the remote Python bootstrap script executed
// on Google Colab GPU VMs to unpack bundleTarRemote, ensure headless Blender + ffmpeg
// are installed, run Cycles OptiX/CUDA rendering, and stream progress lines.
func ColabVideoBootstrapScript(bundleTarRemote, workDirRemote string) string {
	if strings.TrimSpace(bundleTarRemote) == "" {
		bundleTarRemote = defaultColabBundleTar
	}
	if strings.TrimSpace(workDirRemote) == "" {
		workDirRemote = defaultColabWorkDir
	}
	return fmt.Sprintf(`import os, shutil, subprocess, sys, tarfile, urllib.request

BUNDLE_TAR = %s
WORK_DIR = %s
BLENDER_DIR = "/content/blender-4.2.7-linux-x64"
BLENDER_BIN = os.path.join(BLENDER_DIR, "blender")
BLENDER_URL = "https://download.blender.org/release/Blender4.2/blender-4.2.7-linux-x64.tar.xz"

def ensure_ffmpeg():
    if shutil.which("ffmpeg"):
        return
    subprocess.run(["apt-get", "update", "-qq"], check=True)
    subprocess.run(["apt-get", "install", "-y", "-qq", "ffmpeg"], check=True)

def ensure_blender():
    if os.path.isfile(BLENDER_BIN):
        return BLENDER_BIN
    sys_b = shutil.which("blender")
    if sys_b:
        return sys_b
    print("VIDEO_STAGE=downloading_blender_4.2", flush=True)
    tar_path = "/content/blender.tar.xz"
    urllib.request.urlretrieve(BLENDER_URL, tar_path)
    subprocess.run(["tar", "-xf", tar_path, "-C", "/content"], check=True)
    os.remove(tar_path)
    return BLENDER_BIN

ensure_ffmpeg()
blender = ensure_blender()
if os.path.isdir(WORK_DIR):
    shutil.rmtree(WORK_DIR)
os.makedirs(WORK_DIR, exist_ok=True)
with tarfile.open(BUNDLE_TAR, "r:gz") as tf:
    tf.extractall(WORK_DIR)

print("VIDEO_STAGE=rendering_cycles_gpu", flush=True)
proc = subprocess.Popen(
    [blender, "--background", "--factory-startup", "--python", os.path.join(WORK_DIR, "render_video.py"), "--", os.path.join(WORK_DIR, "video_manifest.json")],
    stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, bufsize=1,
)
assert proc.stdout is not None
for line in proc.stdout:
    s = line.strip()
    if s.startswith("VIDEO_") or s.startswith("APERTURE_") or s.startswith("GONGJANG_"):
        print(s, flush=True)
rc = proc.wait()
if rc != 0:
    sys.exit(rc)
`, strconv.Quote(bundleTarRemote), strconv.Quote(workDirRemote))
}

// RunColabCyclesVideo offloads a video bundle directory to a Google Colab NVIDIA GPU
// VM via colab.Client, runs headless Cycles rendering, downloads the MP4 to OutMP4Path,
// and cleans up the remote session.
func RunColabCyclesVideo(ctx context.Context, req ColabCyclesRequest) (*CyclesVideoResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.OutMP4Path) == "" {
		return nil, fmt.Errorf("%w: OutMP4Path is required for Colab video render", ErrInvalidOptions)
	}
	if err := safeio.ValidateSafePath(req.OutMP4Path); err != nil {
		return nil, fmt.Errorf("video colab: %w", err)
	}
	if req.GPU == "" {
		req.GPU = colab.GPUL4
	}
	switch req.GPU {
	case colab.GPUT4, colab.GPUL4, colab.GPUA100, colab.GPUH100:
	default:
		return nil, fmt.Errorf("%w: unsupported colab GPU %q", ErrInvalidOptions, req.GPU)
	}

	client := req.Client
	if client == nil {
		client = colab.NewClient()
	}
	if client.BinPath == "" {
		return nil, fmt.Errorf("video colab: google-colab-cli (`colab`) not found in PATH")
	}

	start := time.Now()
	workDir, err := os.MkdirTemp("", "gongjang-colab-video-*")
	if err != nil {
		return nil, fmt.Errorf("video colab: create work dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	tarPath := filepath.Join(workDir, "bundle.tar.gz")
	if err := PackBundleTarGz(req.BundleDir, tarPath); err != nil {
		return nil, err
	}
	bootPath := filepath.Join(workDir, "colab_video_runner.py")
	if err := safeio.WriteFileAtomic(bootPath, []byte(ColabVideoBootstrapScript(defaultColabBundleTar, defaultColabWorkDir)), 0o600); err != nil {
		return nil, err
	}

	prefix := strings.TrimSpace(req.SessionPrefix)
	if prefix == "" {
		prefix = "np-video"
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	sessionName := prefix + "-" + hex.EncodeToString(rnd[:])
	if err := colab.ValidateSessionName(sessionName); err != nil {
		return nil, err
	}

	if req.OnProgress != nil {
		req.OnProgress(0, req.FrameCount, "provisioning_colab_"+string(req.GPU))
	}
	if _, stderr, err := client.Runner.Run(ctx, client.BinPath, []string{"new", "-s", sessionName, "--gpu", string(req.GPU)}); err != nil {
		return nil, fmt.Errorf("video colab: new session: %w (%s)", err, strings.TrimSpace(stderr))
	}
	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), colabCleanupTimeout)
		defer cancel()
		_, _, _ = client.Runner.Run(cleanCtx, client.BinPath, []string{"rm", "-s", sessionName})
	}()

	if _, stderr, err := client.Runner.Run(ctx, client.BinPath, []string{"cp", "-s", sessionName, tarPath, ":" + defaultColabBundleTar}); err != nil {
		return nil, fmt.Errorf("video colab: upload bundle: %w (%s)", err, strings.TrimSpace(stderr))
	}
	stdout, stderr, err := client.Runner.Run(ctx, client.BinPath, []string{"run", "-s", sessionName, "-f", bootPath})
	if err != nil {
		return nil, fmt.Errorf("video colab: remote render failed: %w (%s)", err, strings.TrimSpace(stderr))
	}
	deviceUsed := "Colab " + string(req.GPU)
	for _, line := range strings.Split(stdout, "\n") {
		if dev, ok := parseDeviceLine(line); ok {
			deviceUsed = dev
		}
		if f, tot, ok := parseFrameProgress(line); ok && req.OnProgress != nil {
			req.OnProgress(f, tot, "rendering_cycles_colab")
		}
	}

	if _, stderr, err := client.Runner.Run(ctx, client.BinPath, []string{"cp", "-s", sessionName, ":" + defaultColabRemoteMP4, req.OutMP4Path}); err != nil {
		return nil, fmt.Errorf("video colab: download mp4: %w (%s)", err, strings.TrimSpace(stderr))
	}
	var sizeBytes int64
	if fi, err := os.Stat(req.OutMP4Path); err == nil {
		sizeBytes = fi.Size()
	}
	return &CyclesVideoResult{
		MP4Path:       req.OutMP4Path,
		DeviceUsed:    deviceUsed,
		SessionName:   sessionName,
		Duration:      time.Since(start),
		FrameCount:    req.FrameCount,
		FileSizeBytes: sizeBytes,
	}, nil
}

func parseDeviceLine(line string) (string, bool) {
	for _, marker := range []string{"GONGJANG_CYCLES_DEVICE=", "APERTURE_CYCLES_DEVICE=", "VIDEO_DEVICE="} {
		if idx := strings.Index(line, marker); idx >= 0 {
			if val := strings.TrimSpace(line[idx+len(marker):]); val != "" {
				return val, true
			}
		}
	}
	return "", false
}

func parseFrameProgress(line string) (int, int, bool) {
	for _, marker := range []string{"VIDEO_FRAME=", "APERTURE_VIDEO_FRAME="} {
		if idx := strings.Index(line, marker); idx >= 0 {
			rest := strings.TrimSpace(line[idx+len(marker):])
			parts := strings.SplitN(rest, "/", 2)
			if len(parts) == 2 {
				f, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
				tot, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
				if err1 == nil && err2 == nil && tot > 0 {
					return f, tot, true
				}
			}
		}
	}
	return 0, 0, false
}
