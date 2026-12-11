// Package colab provides a safe, non-interactive Go client for google-colab-cli
// (v0.8.0+) to offload heavy Aperture evolutionary and topology optimization jobs
// to Google Colab GPU VMs with strict hardware whitelisting, live JSONL progress
// streaming, and guaranteed automatic VM teardown.
package colab

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	validSessionNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
	allowedWorkerParts = map[string]struct{}{
		"airfoil_cst":          {},
		"wing_planform":        {},
		"wingbox_rib_topology": {},
		"stealth_chine_tail":   {},
		"sduct_nozzle":         {},
	}
)

// ValidateSessionName enforces a safe, non-flag session identifier.
func ValidateSessionName(name string) error {
	if !validSessionNameRe.MatchString(name) {
		return fmt.Errorf("colab: invalid session name %q (must match ^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$)", name)
	}
	return nil
}

// ValidatePart enforces that part is one of the known worker part kinds.
func ValidatePart(part string) error {
	if _, ok := allowedWorkerParts[part]; !ok {
		return fmt.Errorf("colab: unsupported worker part %q", part)
	}
	return nil
}

//go:embed evo_gpu_worker.py
var WorkerScriptSource string

// GPU is a strictly whitelisted Google Colab GPU accelerator type.
// Unknown values are rejected before invoking the CLI because google-colab-cli
// silently falls back to A100 on unknown --gpu values.
type GPU string

const (
	GPUT4   GPU = "T4"
	GPUL4   GPU = "L4"
	GPUG4   GPU = "G4"
	GPUA100 GPU = "A100"
	GPUH100 GPU = "H100"
)

// TPU is a strictly whitelisted Google Colab TPU accelerator type.
type TPU string

const (
	TPUv5e1 TPU = "v5e1"
	TPUv6e1 TPU = "v6e1"
)

var validGPUs = map[GPU]struct{}{
	GPUT4:   {},
	GPUL4:   {},
	GPUG4:   {},
	GPUA100: {},
	GPUH100: {},
}

var validTPUs = map[TPU]struct{}{
	TPUv5e1: {},
	TPUv6e1: {},
}

// forbiddenInteractiveSubcommands must NEVER be executed by automated agents.
var forbiddenInteractiveSubcommands = map[string]struct{}{
	"repl":       {},
	"ssh":        {},
	"auth":       {},
	"drivemount": {},
	"edit":       {},
	"pay":        {},
}

// ValidateGPU returns an error unless g is in the strict whitelist {"T4","L4","G4","A100","H100"}.
func ValidateGPU(g GPU) error {
	if _, ok := validGPUs[g]; !ok {
		return fmt.Errorf("colab: invalid GPU %q (allowed: T4, L4, G4, A100, H100)", string(g))
	}
	return nil
}

// ValidateTPU returns an error unless t is in the strict whitelist {"v5e1","v6e1"}.
func ValidateTPU(t TPU) error {
	if _, ok := validTPUs[t]; !ok {
		return fmt.Errorf("colab: invalid TPU %q (allowed: v5e1, v6e1)", string(t))
	}
	return nil
}

// CommandRunner abstracts subprocess execution so unit tests can exercise the
// entire Colab lifecycle deterministically without burning real cloud credits.
type CommandRunner interface {
	Run(ctx context.Context, bin string, args []string) (stdout, stderr string, err error)
	RunStreaming(ctx context.Context, bin string, args []string, onStdoutLine func(line string)) (stderr string, err error)
}

// ExecRunner is the default production CommandRunner backed by os/exec.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, bin string, args []string) (string, string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

func (ExecRunner) RunStreaming(ctx context.Context, bin string, args []string, onStdoutLine func(line string)) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return "", err
	}

	scanner := bufio.NewScanner(stdoutPipe)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		if onStdoutLine != nil {
			onStdoutLine(scanner.Text())
		}
	}
	scanErr := scanner.Err()
	waitErr := cmd.Wait()
	if waitErr != nil {
		return errBuf.String(), waitErr
	}
	if scanErr != nil && !errors.Is(scanErr, io.EOF) {
		return errBuf.String(), scanErr
	}
	return errBuf.String(), nil
}

// ProbeStatus summarizes local `colab` CLI installation, auth, quota, and active sessions.
type ProbeStatus struct {
	Available      bool     `json:"available"`
	BinaryPath     string   `json:"binary_path"`
	Authenticated  bool     `json:"authenticated"`
	Account        string   `json:"account,omitempty"`
	UsageSummary   string   `json:"usage_summary,omitempty"`
	ActiveSessions []string `json:"active_sessions,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// JobRequest configures a one-shot GPU evolution job on Google Colab.
type JobRequest struct {
	Part        string  `json:"part"`
	GPU         GPU     `json:"gpu"`
	PopSize     int     `json:"pop_size"`
	Generations int     `json:"generations"`
	Seed        int64   `json:"seed"`
	Mach        float64 `json:"mach"`
	AlphaDeg    float64 `json:"alpha_deg"`
	SessionName string  `json:"session_name,omitempty"` // Optional override; defaults to aperture-evo-<shortid>
}

// StreamEvent is parsed from `EVO_GEN:{...}` JSONL lines emitted by evo_gpu_worker.py.
type StreamEvent struct {
	Generation         int                `json:"generation"`
	TotalGens          int                `json:"total_gens"`
	BestScore          float64            `json:"best_score"`
	BaselineScore      float64            `json:"baseline_score"`
	ParetoSize         int                `json:"pareto_size"`
	BestGenome         []float64          `json:"best_genome,omitempty"`
	BestMetrics        map[string]float64 `json:"best_metrics,omitempty"`
	SurrogateEnabled   bool               `json:"surrogate_enabled,omitempty"`
	SurrogateR2        float64            `json:"surrogate_r2,omitempty"`
	SurrogateMAE       float64            `json:"surrogate_mae,omitempty"`
	ScreenedCandidates int                `json:"screened_candidates,omitempty"`
	ExactEvalsSaved    int                `json:"exact_evals_saved,omitempty"`
	Device             string             `json:"device,omitempty"`
	ElapsedMS          int64              `json:"elapsed_ms"`
	Final              bool               `json:"final,omitempty"`
}

// JobResult holds the final output of a Colab GPU evolution run.
type JobResult struct {
	SessionName   string        `json:"session_name"`
	GPU           GPU           `json:"gpu"`
	Device        string        `json:"device"`
	BestGenome    []float64     `json:"best_genome"`
	BestScore     float64       `json:"best_score"`
	BaselineScore float64       `json:"baseline_score"`
	Events        []StreamEvent `json:"events"`
	StoppedClean  bool          `json:"stopped_clean"`
}

// Client manages safe, non-interactive invocations of `google-colab-cli`.
type Client struct {
	BinPath        string
	Runner         CommandRunner
	ProbeTimeout   time.Duration
	CleanupTimeout time.Duration
}

// NewClient constructs a Colab CLI client using COLAB_BIN, /run/current-system/sw/bin/colab,
// or `colab` in PATH.
func NewClient() *Client {
	bin := resolveColabBinary()
	return &Client{
		BinPath:        bin,
		Runner:         ExecRunner{},
		ProbeTimeout:   5 * time.Second,
		CleanupTimeout: 10 * time.Second,
	}
}

// NewClientWithRunner constructs a Client with an injected CommandRunner (ideal for tests).
func NewClientWithRunner(bin string, runner CommandRunner) *Client {
	if bin == "" {
		bin = "colab"
	}
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Client{
		BinPath:        bin,
		Runner:         runner,
		ProbeTimeout:   5 * time.Second,
		CleanupTimeout: 10 * time.Second,
	}
}

func resolveColabBinary() string {
	if env := strings.TrimSpace(os.Getenv("COLAB_BIN")); env != "" {
		return env
	}
	const nixPath = "/run/current-system/sw/bin/colab"
	if info, err := os.Stat(nixPath); err == nil && !info.IsDir() {
		return nixPath
	}
	if p, err := exec.LookPath("colab"); err == nil {
		return p
	}
	return ""
}

func (c *Client) guardArgs(args []string) error {
	if len(args) == 0 {
		return errors.New("colab: empty command arguments")
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	if _, forbidden := forbiddenInteractiveSubcommands[sub]; forbidden {
		return fmt.Errorf("colab: interactive subcommand %q is forbidden in automated mode", sub)
	}
	return nil
}

// Probe performs non-blocking checks (`colab whoami`, `colab usage`, `colab sessions`)
// to determine if Colab GPU offload is ready.
func (c *Client) Probe(ctx context.Context) ProbeStatus {
	st := ProbeStatus{
		BinaryPath: c.BinPath,
	}
	if c.BinPath == "" {
		st.Error = "colab binary not found (set COLAB_BIN or install google-colab-cli)"
		return st
	}
	if c.Runner == nil {
		c.Runner = ExecRunner{}
	}
	timeout := c.ProbeTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// 1. colab whoami
	whoOut, whoErr, err := c.Runner.Run(pctx, c.BinPath, []string{"whoami"})
	if err != nil {
		st.Error = fmt.Sprintf("colab whoami failed: %v (%s)", err, strings.TrimSpace(whoErr))
		return st
	}
	st.Authenticated = true
	st.Account = strings.TrimSpace(whoOut)

	// 2. colab usage (best-effort)
	if usageOut, _, uerr := c.Runner.Run(pctx, c.BinPath, []string{"usage"}); uerr == nil {
		st.UsageSummary = strings.TrimSpace(usageOut)
	}

	// 3. colab sessions (best-effort)
	if sessOut, _, serr := c.Runner.Run(pctx, c.BinPath, []string{"sessions"}); serr == nil {
		for _, line := range strings.Split(sessOut, "\n") {
			trim := strings.TrimSpace(line)
			if trim == "" || strings.HasPrefix(strings.ToLower(trim), "no ") || strings.HasPrefix(trim, "NAME") || strings.HasPrefix(trim, "---") {
				continue
			}
			fields := strings.Fields(trim)
			if len(fields) > 0 {
				st.ActiveSessions = append(st.ActiveSessions, fields[0])
			}
		}
	}

	st.Available = st.Authenticated
	return st
}

// StopSession explicitly tears down a Colab VM session (`colab stop -s <sessionName>`).
func (c *Client) StopSession(ctx context.Context, sessionName string) error {
	if c.BinPath == "" {
		return errors.New("colab: binary path not configured")
	}
	sessionName = strings.TrimSpace(sessionName)
	if err := ValidateSessionName(sessionName); err != nil {
		return err
	}
	args := []string{"stop", "-s", sessionName}
	if err := c.guardArgs(args); err != nil {
		return err
	}
	if c.Runner == nil {
		c.Runner = ExecRunner{}
	}
	_, stderr, err := c.Runner.Run(ctx, c.BinPath, args)
	if err != nil {
		return fmt.Errorf("colab stop -s %s failed: %w (%s)", sessionName, err, strings.TrimSpace(stderr))
	}
	return nil
}

// RunEvolutionJob executes the embedded GPU worker script on a Colab GPU VM via
// `colab run --gpu <GPU> --session <name> <script.py> -- <args>`, streaming live
// `EVO_GEN:{...}` progress events to onProgress. On cancellation or error, it
// automatically invokes `StopSession` via defer so zero idle VMs burn credits.
func (c *Client) RunEvolutionJob(ctx context.Context, req JobRequest, onProgress func(StreamEvent)) (*JobResult, error) {
	if err := ValidateGPU(req.GPU); err != nil {
		return nil, err
	}
	if c.BinPath == "" {
		return nil, errors.New("colab: binary path not configured")
	}
	if c.Runner == nil {
		c.Runner = ExecRunner{}
	}

	sessionName := strings.TrimSpace(req.SessionName)
	if sessionName == "" {
		sessionName = "aperture-evo-" + shortRandomID()
	}
	if err := ValidateSessionName(sessionName); err != nil {
		return nil, err
	}
	if math.IsNaN(req.Mach) || math.IsInf(req.Mach, 0) {
		return nil, fmt.Errorf("colab: non-finite mach %v", req.Mach)
	}
	if math.IsNaN(req.AlphaDeg) || math.IsInf(req.AlphaDeg, 0) {
		return nil, fmt.Errorf("colab: non-finite alpha_deg %v", req.AlphaDeg)
	}

	part := req.Part
	if part == "" {
		part = "airfoil_cst"
	}
	if err := ValidatePart(part); err != nil {
		return nil, err
	}
	popSize := req.PopSize
	if popSize < 4 {
		popSize = 32
	}
	if popSize > 512 {
		popSize = 512
	}
	gens := req.Generations
	if gens < 1 {
		gens = 20
	}
	if gens > 500 {
		gens = 500
	}

	// Write embedded worker script to a temporary file
	tmpDir, err := os.MkdirTemp("", "aperture-colab-*")
	if err != nil {
		return nil, fmt.Errorf("colab: create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	scriptPath := filepath.Join(tmpDir, "evo_gpu_worker.py")
	if err := os.WriteFile(scriptPath, []byte(WorkerScriptSource), 0o600); err != nil {
		return nil, fmt.Errorf("colab: write worker script: %w", err)
	}

	args := []string{
		"run",
		"--gpu", string(req.GPU),
		"--session", sessionName,
		scriptPath,
		"--",
		"--part", part,
		"--pop-size", strconv.Itoa(popSize),
		"--generations", strconv.Itoa(gens),
		"--seed", strconv.FormatInt(req.Seed, 10),
		"--mach", strconv.FormatFloat(req.Mach, 'f', 4, 64),
		"--alpha-deg", strconv.FormatFloat(req.AlphaDeg, 'f', 4, 64),
	}
	if err := c.guardArgs(args); err != nil {
		return nil, err
	}

	res := &JobResult{
		SessionName: sessionName,
		GPU:         req.GPU,
	}

	// Guarantee zero leaked/idle VMs on cancellation or runtime error.
	var runErr error
	defer func() {
		if runErr != nil || ctx.Err() != nil {
			cleanupTimeout := c.CleanupTimeout
			if cleanupTimeout <= 0 {
				cleanupTimeout = 10 * time.Second
			}
			// Use context.Background() because ctx may already be cancelled!
			stopCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
			defer cancel()
			if stopErr := c.StopSession(stopCtx, sessionName); stopErr == nil {
				res.StoppedClean = true
			}
		} else {
			// `colab run` without `--keep` tears down the VM automatically on clean exit.
			res.StoppedClean = true
		}
	}()

	stderr, err := c.Runner.RunStreaming(ctx, c.BinPath, args, func(line string) {
		const prefix = "EVO_GEN:"
		idx := strings.Index(line, prefix)
		if idx < 0 {
			return
		}
		raw := strings.TrimSpace(line[idx+len(prefix):])
		var ev StreamEvent
		if jerr := json.Unmarshal([]byte(raw), &ev); jerr != nil {
			return
		}
		if ev.Device != "" {
			res.Device = ev.Device
		}
		if len(ev.BestGenome) > 0 {
			res.BestGenome = append([]float64(nil), ev.BestGenome...)
			res.BestScore = ev.BestScore
			res.BaselineScore = ev.BaselineScore
		}
		if !ev.Final {
			res.Events = append(res.Events, ev)
			if onProgress != nil {
				onProgress(ev)
			}
		}
	})
	if err != nil {
		runErr = fmt.Errorf("colab run (%s, gpu=%s) failed: %w (%s)", sessionName, req.GPU, err, strings.TrimSpace(stderr))
		return res, runErr
	}
	return res, nil
}

func shortRandomID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(b[:])
}
