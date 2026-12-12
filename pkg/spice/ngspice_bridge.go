package spice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ErrNGSpiceNotInstalled is returned when the optional ngspice binary is absent.
var ErrNGSpiceNotInstalled = errors.New("spice: ngspice executable not found in PATH")

// NGSpiceResult holds parsed stdout and ASCII raw vectors from an ngspice batch run.
type NGSpiceResult struct {
	Available bool
	Stdout    string
	Variables []string
	Vectors   map[string][]float64
}

// NGSpiceBridge wraps optional subprocess invocation of the ngspice CLI.
type NGSpiceBridge struct {
	BinaryPath string
}

// NewNGSpiceBridge locates ngspice in PATH if installed.
func NewNGSpiceBridge() *NGSpiceBridge {
	path, _ := exec.LookPath("ngspice")
	return &NGSpiceBridge{BinaryPath: path}
}

// IsAvailable reports whether the ngspice executable is installed and callable.
func (b *NGSpiceBridge) IsAvailable() bool {
	return b != nil && strings.TrimSpace(b.BinaryPath) != ""
}

// RunBatch executes a sanitized SPICE3 netlist via ngspice in a bounded temp
// directory. Returns ErrNGSpiceNotInstalled cleanly when ngspice is unavailable.
func (b *NGSpiceBridge) RunBatch(ctx context.Context, netlist string, timeout time.Duration) (*NGSpiceResult, error) {
	if !b.IsAvailable() {
		return &NGSpiceResult{Available: false, Vectors: map[string][]float64{}}, ErrNGSpiceNotInstalled
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if err := validateNetlistSafety(netlist); err != nil {
		return nil, err
	}

	tmpDir, err := os.MkdirTemp("", "gongjang-ngspice-*")
	if err != nil {
		return nil, fmt.Errorf("ngspice temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	cirPath := filepath.Join(tmpDir, "circuit.cir")
	rawPath := filepath.Join(tmpDir, "out.raw")
	if err := os.WriteFile(cirPath, []byte(netlist), 0o600); err != nil {
		return nil, fmt.Errorf("ngspice write netlist: %w", err)
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, b.BinaryPath, "-b", "-r", rawPath, cirPath)
	cmd.Dir = tmpDir
	cmd.Env = []string{"SPICE_ASCIIRAWFILE=1"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ngspice run failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	res := &NGSpiceResult{
		Available: true,
		Stdout:    stdout.String(),
		Variables: []string{},
		Vectors:   map[string][]float64{},
	}
	if rawBytes, err := os.ReadFile(rawPath); err == nil {
		vars, vecs := parseASCIIRaw(string(rawBytes))
		res.Variables = vars
		res.Vectors = vecs
	}
	return res, nil
}

func validateNetlistSafety(netlist string) error {
	for _, line := range strings.Split(netlist, "\n") {
		low := strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(low, "shell ") || strings.Contains(low, ".shell") {
			return errors.New("spice: shell directives are forbidden in ngspice netlists")
		}
	}
	return nil
}

func parseASCIIRaw(raw string) ([]string, map[string][]float64) {
	vars := []string{}
	vecs := map[string][]float64{}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")

	inVars := false
	inValues := false
	curVarIdx := 0

	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		if strings.HasPrefix(trim, "Variables:") {
			inVars = true
			inValues = false
			continue
		}
		if strings.HasPrefix(trim, "Values:") {
			inVars = false
			inValues = true
			curVarIdx = 0
			continue
		}
		if inVars {
			fields := strings.Fields(trim)
			if len(fields) >= 2 {
				vars = append(vars, fields[1])
				vecs[fields[1]] = []float64{}
			}
			continue
		}
		if inValues && len(vars) > 0 {
			fields := strings.Fields(trim)
			valStr := fields[len(fields)-1]
			if comma := strings.IndexByte(valStr, ','); comma >= 0 {
				valStr = valStr[:comma]
			}
			if v, err := strconv.ParseFloat(valStr, 64); err == nil {
				name := vars[curVarIdx]
				vecs[name] = append(vecs[name], v)
				curVarIdx = (curVarIdx + 1) % len(vars)
			}
		}
	}
	return vars, vecs
}
