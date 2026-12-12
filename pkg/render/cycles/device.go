package cycles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	versionTimeout = 5 * time.Second
	deviceMarker   = "GONGJANG_CYCLES_DEVICE="
	blenderEnvVar  = "BLENDER_BIN"
)

// ErrBlenderNotFound is returned when no Blender executable can be located.
var ErrBlenderNotFound = errors.New("cycles: blender executable not found")

// FindBlender locates the Blender binary: $BLENDER_BIN first, then PATH.
func FindBlender() (string, error) {
	if p := strings.TrimSpace(os.Getenv(blenderEnvVar)); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("%w: %s=%q: %v", ErrBlenderNotFound, blenderEnvVar, p, err)
		}
		return p, nil
	}
	bin, err := exec.LookPath("blender")
	if err != nil {
		return "", ErrBlenderNotFound
	}
	return bin, nil
}

// Available locates Blender and reports its first --version line.
func Available() (binPath, version string, ok bool) {
	bin, err := FindBlender()
	if err != nil {
		return "", "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return "", "", false
	}
	return bin, firstLine(string(out), "Blender"), true
}

func firstLine(s, fallback string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return fallback
}

// autoBackends is the GPU backend probe order for device "auto".
var autoBackends = []string{"OPTIX", "CUDA", "HIP", "ONEAPI", "METAL"}

// Backends maps a requested device name to the ordered Cycles compute
// backends to probe. An empty result means CPU only. Accepted names: auto,
// cpu, optix, cuda, hip (alias rocm), oneapi, metal.
func Backends(device string) ([]string, error) {
	switch d := strings.ToLower(strings.TrimSpace(device)); d {
	case "", "auto":
		return append([]string(nil), autoBackends...), nil
	case "cpu":
		return nil, nil
	case "rocm", "hip":
		return []string{"HIP"}, nil
	case "optix", "cuda", "oneapi", "metal":
		return []string{strings.ToUpper(d)}, nil
	default:
		return nil, fmt.Errorf("%w: unknown device %q", ErrInvalidOptions, device)
	}
}

// ParseDeviceUsed extracts the device the Blender script reported, defaulting
// to "CPU" when the marker is absent.
func ParseDeviceUsed(stdout string) string {
	for _, line := range strings.Split(stdout, "\n") {
		if idx := strings.Index(line, deviceMarker); idx >= 0 {
			if v := strings.TrimSpace(line[idx+len(deviceMarker):]); v != "" {
				return v
			}
		}
	}
	return "CPU"
}
