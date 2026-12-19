//go:build linux && cgo

package gpuvk

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestVulkanASanUBSanHarness compiles vk_engine.c, vk_draw.c, and vk_pipelines.c
// with -fsanitize=address,undefined and executes the standalone C harness.
// Set GO_TEST_VK_ASAN_STRICT=1 to include the full PoV suite (overflow/resize/decal/pick_rect).
func TestVulkanASanUBSanHarness(t *testing.T) {
	gccPath, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("gcc not available on PATH")
	}
	pkgCfgPath, err := exec.LookPath("pkg-config")
	if err != nil {
		t.Skip("pkg-config not available on PATH")
	}
	cflagsOut, err := exec.Command(pkgCfgPath, "--cflags", "vulkan").Output()
	if err != nil {
		t.Skipf("pkg-config --cflags vulkan failed: %v", err)
	}
	libsOut, err := exec.Command(pkgCfgPath, "--libs", "vulkan").Output()
	if err != nil {
		t.Skipf("pkg-config --libs vulkan failed: %v", err)
	}

	binPath := filepath.Join(t.TempDir(), "vk_asan_harness")
	args := []string{
		"-std=c11", "-g", "-O1", "-fno-omit-frame-pointer",
		"-fsanitize=address,undefined",
		"-I.",
	}
	args = append(args, strings.Fields(string(cflagsOut))...)
	args = append(args,
		"vk_engine.c",
		"vk_dmabuf.c",
		"vk_draw.c",
		"vk_pipelines.c",
		filepath.Join("testdata", "asan", "vk_asan_harness.c"),
		"-o", binPath,
	)
	args = append(args, strings.Fields(string(libsOut))...)
	args = append(args, "-lm")

	buildCmd := exec.Command(gccPath, args...)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("compile ASan/UBSan Vulkan harness failed: %v\n%s", err, string(out))
	}

	modes := []string{"null", "nan", "cycles"}
	if os.Getenv("GO_TEST_VK_ASAN_STRICT") == "1" {
		modes = []string{"all"}
	}

	for _, mode := range modes {
		mode := mode
		t.Run(mode, func(t *testing.T) {
			runCmd := exec.Command(binPath, "shaders", mode)
			runCmd.Env = append(os.Environ(),
				"ASAN_OPTIONS=detect_leaks=0:halt_on_error=1",
				"UBSAN_OPTIONS=print_stacktrace=1:halt_on_error=1",
			)
			out, err := runCmd.CombinedOutput()
			if err != nil {
				if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 77 {
					t.Skipf("Vulkan unavailable: %s", string(out))
				}
				t.Fatalf("ASan/UBSan harness (%s) failed: %v\n%s", mode, err, string(out))
			}
		})
	}
}
