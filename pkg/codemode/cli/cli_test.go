package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/cli"
)

func makeCLIRegistry(t *testing.T) *codemode.Registry {
	t.Helper()
	reg := codemode.NewRegistry()

	type ComputeIn struct {
		TargetName string         `json:"targetName" desc:"Name of the target"`
		Iterations int            `json:"iterations" desc:"Iteration count"`
		Tolerance  float64        `json:"tolerance" desc:"Convergence tolerance"`
		DryRun     bool           `json:"dryRun,omitempty" desc:"Skip persistence"`
		Mode       string         `json:"mode,omitempty" enum:"fast,accurate" desc:"Solver mode"`
		Tags       []string       `json:"tags,omitempty" desc:"Optional tags"`
		Meta       map[string]any `json:"meta,omitempty" desc:"Arbitrary metadata"`
	}
	type ComputeOut struct {
		TargetName string         `json:"targetName"`
		Iterations int            `json:"iterations"`
		Tolerance  float64        `json:"tolerance"`
		DryRun     bool           `json:"dryRun"`
		Mode       string         `json:"mode"`
		Tags       []string       `json:"tags,omitempty"`
		Meta       map[string]any `json:"meta,omitempty"`
	}

	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "solver.run.batch",
		Summary:     "Run a multi-segment solver command",
		Description: "Executes a deterministic batch calculation.",
		ReadOnly:    true,
	}, func(_ context.Context, in ComputeIn) (ComputeOut, error) {
		return ComputeOut{
			TargetName: in.TargetName,
			Iterations: in.Iterations,
			Tolerance:  in.Tolerance,
			DryRun:     in.DryRun,
			Mode:       in.Mode,
			Tags:       in.Tags,
			Meta:       in.Meta,
		}, nil
	}); err != nil {
		t.Fatalf("register solver.run.batch: %v", err)
	}

	type FailIn struct {
		ShouldFail bool `json:"shouldFail,omitempty"`
	}
	type FailOut struct {
		OK bool `json:"ok"`
	}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "job.trigger",
		Summary:     "Trigger a mutable job",
		ReadOnly:    false,
		GateFeature: "job.exec",
	}, func(_ context.Context, in FailIn) (FailOut, error) {
		if in.ShouldFail {
			return FailOut{}, errors.New("handler boom")
		}
		return FailOut{OK: true}, nil
	}); err != nil {
		t.Fatalf("register job.trigger: %v", err)
	}

	return reg
}

func TestCLIFlagsAndMultiSegmentRouting(t *testing.T) {
	reg := makeCLIRegistry(t)
	var stdout, stderr bytes.Buffer
	runner := cli.New(reg, cli.Config{
		AppName: "toolctl",
		Version: "1.2.3",
		Stdout:  &stdout,
		Stderr:  &stderr,
	})

	code := runner.Run(context.Background(), []string{
		"solver", "run", "batch",
		"--target-name", "mesh-a",
		"--iterations", "42",
		"--tolerance", "0.005",
		"--dry-run",
		"--mode", "accurate",
		"--tags", `["v1","prod"]`,
		"--meta", `{"retries":2}`,
		"--json",
	})
	if code != cli.ExitOK {
		t.Fatalf("exit code = %d, want 0 (stderr=%s)", code, stderr.String())
	}

	var got map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal stdout: %v (raw=%s)", err, stdout.String())
	}
	if got["targetName"] != "mesh-a" || int(got["iterations"].(float64)) != 42 ||
		got["tolerance"].(float64) != 0.005 || got["dryRun"] != true || got["mode"] != "accurate" {
		t.Fatalf("unexpected output: %+v", got)
	}
	tags := got["tags"].([]any)
	if len(tags) != 2 || tags[0] != "v1" || tags[1] != "prod" {
		t.Fatalf("unexpected tags: %+v", tags)
	}
	meta := got["meta"].(map[string]any)
	if int(meta["retries"].(float64)) != 2 {
		t.Fatalf("unexpected meta: %+v", meta)
	}
}

func TestCLIInputJSONFileAndStdin(t *testing.T) {
	reg := makeCLIRegistry(t)

	// From file + CLI flag override
	tmp := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(tmp, []byte(`{"targetName":"from-file","iterations":10,"tolerance":0.1,"dryRun":true}`), 0o600); err != nil {
		t.Fatalf("write temp input: %v", err)
	}
	var stdout, stderr bytes.Buffer
	runner := cli.New(reg, cli.Config{AppName: "toolctl", Stdout: &stdout, Stderr: &stderr})
	code := runner.Run(context.Background(), []string{
		"solver", "run", "batch",
		"--input-json", tmp,
		"--iterations", "99",
		"--no-dry-run",
		"--json",
	})
	if code != cli.ExitOK {
		t.Fatalf("file input exit=%d stderr=%s", code, stderr.String())
	}
	var got map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal stdout: %v", err)
	}
	if got["targetName"] != "from-file" || int(got["iterations"].(float64)) != 99 || got["dryRun"] != false {
		t.Fatalf("unexpected merged output: %+v", got)
	}

	// From stdin ('-')
	stdout.Reset()
	stderr.Reset()
	runnerStdin := cli.New(reg, cli.Config{
		AppName: "toolctl",
		Stdin:   strings.NewReader(`{"targetName":"from-stdin","iterations":5,"tolerance":0.25}`),
		Stdout:  &stdout,
		Stderr:  &stderr,
	})
	code = runnerStdin.Run(context.Background(), []string{
		"solver", "run", "batch", "--input-json", "-", "--json",
	})
	if code != cli.ExitOK {
		t.Fatalf("stdin input exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"targetName":"from-stdin"`) {
		t.Fatalf("unexpected stdin output: %s", stdout.String())
	}
}

func TestCLIExitCodes0123(t *testing.T) {
	reg := makeCLIRegistry(t)

	// Exit 0: OK
	var out, errBuf bytes.Buffer
	r := cli.New(reg, cli.Config{AppName: "toolctl", Stdout: &out, Stderr: &errBuf})
	if code := r.Run(context.Background(), []string{"job", "trigger"}); code != cli.ExitOK {
		t.Fatalf("OK exit = %d, want 0", code)
	}

	// Exit 1: handler error
	out.Reset()
	errBuf.Reset()
	if code := r.Run(context.Background(), []string{"job", "trigger", "--should-fail"}); code != cli.ExitError {
		t.Fatalf("handler error exit = %d, want 1", code)
	}

	// Exit 2: usage / validation / not-found
	if code := r.Run(context.Background(), []string{"does", "not", "exist"}); code != cli.ExitUsage {
		t.Fatalf("not-found exit = %d, want 2", code)
	}
	if code := r.Run(context.Background(), []string{"solver", "run", "batch", "--iterations", "not-an-int"}); code != cli.ExitUsage {
		t.Fatalf("bad int exit = %d, want 2", code)
	}
	if code := r.Run(context.Background(), []string{"solver", "run", "batch"}); code != cli.ExitUsage {
		t.Fatalf("missing required fields exit = %d, want 2", code)
	}

	// Exit 3: read-only denied
	roRunner := cli.New(reg, cli.Config{AppName: "toolctl", ReadOnly: true, Stdout: &out, Stderr: &errBuf})
	if code := roRunner.Run(context.Background(), []string{"job", "trigger"}); code != cli.ExitDenied {
		t.Fatalf("read-only exit = %d, want 3", code)
	}

	// Exit 3: gate denied
	gateRunner := cli.New(reg, cli.Config{
		AppName: "toolctl",
		GateChecker: func(_ context.Context, feature string) error {
			if feature == "job.exec" {
				return errors.New("pro required")
			}
			return nil
		},
		Stdout: &out,
		Stderr: &errBuf,
	})
	if code := gateRunner.Run(context.Background(), []string{"job", "trigger"}); code != cli.ExitDenied {
		t.Fatalf("gate denied exit = %d, want 3", code)
	}
}

func TestCLIBuiltinMCPCompletionsAndDocsMD(t *testing.T) {
	reg := makeCLIRegistry(t)

	// Built-in `mcp` subcommand
	var stdout, stderr bytes.Buffer
	mcpRunner := cli.New(reg, cli.Config{
		AppName: "toolctl",
		Version: "1.0.0",
		Stdin:   strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"),
		Stdout:  &stdout,
		Stderr:  &stderr,
	})
	if code := mcpRunner.Run(context.Background(), []string{"mcp", "--mode=codemode", "--read-only"}); code != cli.ExitOK {
		t.Fatalf("mcp exit = %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"search"`) || !strings.Contains(stdout.String(), `"execute"`) {
		t.Fatalf("unexpected mcp tools/list output: %s", stdout.String())
	}

	// Built-in `completion` for bash, zsh, fish
	for _, shell := range []string{"bash", "zsh", "fish"} {
		stdout.Reset()
		stderr.Reset()
		r := cli.New(reg, cli.Config{AppName: "toolctl", Stdout: &stdout, Stderr: &stderr})
		if code := r.Run(context.Background(), []string{"completion", shell}); code != cli.ExitOK {
			t.Fatalf("completion %s exit = %d, stderr=%s", shell, code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "toolctl") || !strings.Contains(stdout.String(), "solver") {
			t.Fatalf("completion %s missing expected commands: %s", shell, stdout.String())
		}
	}

	// Unsupported shell -> exit 2
	stdout.Reset()
	stderr.Reset()
	r := cli.New(reg, cli.Config{AppName: "toolctl", Stdout: &stdout, Stderr: &stderr})
	if code := r.Run(context.Background(), []string{"completion", "powershell"}); code != cli.ExitUsage {
		t.Fatalf("bad shell exit = %d, want 2", code)
	}

	// Built-in `docs-md`
	stdout.Reset()
	stderr.Reset()
	if code := r.Run(context.Background(), []string{"docs-md"}); code != cli.ExitOK {
		t.Fatalf("docs-md exit = %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "# toolctl CLI Reference") || !strings.Contains(stdout.String(), "solver run batch") {
		t.Fatalf("unexpected docs-md output: %s", stdout.String())
	}

	// GenerateArtifacts determinism
	a1 := cli.GenerateArtifacts(reg, cli.Config{AppName: "toolctl", Version: "1.0.0"})
	a2 := cli.GenerateArtifacts(reg, cli.Config{AppName: "toolctl", Version: "1.0.0"})
	if a1 != a2 || a1.Bash == "" || a1.Zsh == "" || a1.Fish == "" || a1.Markdown == "" {
		t.Fatalf("GenerateArtifacts non-deterministic or empty")
	}
}
