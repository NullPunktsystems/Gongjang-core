package colab

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordedCall struct {
	Bin  string
	Args []string
}

type fakeRunner struct {
	mu            sync.Mutex
	calls         []recordedCall
	whoamiOut     string
	whoamiErr     error
	usageOut      string
	sessionsOut   string
	streamLines   []string
	streamDelay   time.Duration
	streamErr     error
	stopErr       error
	blockUntilCtx bool
}

func (f *fakeRunner) record(bin string, args []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := append([]string(nil), args...)
	f.calls = append(f.calls, recordedCall{Bin: bin, Args: cp})
}

func (f *fakeRunner) getCalls() []recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func (f *fakeRunner) Run(ctx context.Context, bin string, args []string) (string, string, error) {
	f.record(bin, args)
	if len(args) == 0 {
		return "", "no args", errors.New("empty")
	}
	switch args[0] {
	case "whoami":
		return f.whoamiOut, "", f.whoamiErr
	case "usage":
		return f.usageOut, "", nil
	case "sessions":
		return f.sessionsOut, "", nil
	case "stop":
		return "stopped", "", f.stopErr
	default:
		return "", "unexpected subcommand", errors.New("unexpected")
	}
}

func (f *fakeRunner) RunStreaming(ctx context.Context, bin string, args []string, onStdoutLine func(line string)) (string, error) {
	f.record(bin, args)
	for _, line := range f.streamLines {
		if f.streamDelay > 0 {
			select {
			case <-ctx.Done():
				return "cancelled", ctx.Err()
			case <-time.After(f.streamDelay):
			}
		}
		if onStdoutLine != nil {
			onStdoutLine(line)
		}
	}
	if f.blockUntilCtx {
		<-ctx.Done()
		return "context cancelled", ctx.Err()
	}
	return "", f.streamErr
}

func TestValidateGPUAndTPUWhitelist(t *testing.T) {
	validG := []GPU{GPUT4, GPUL4, GPUG4, GPUA100, GPUH100}
	for _, g := range validG {
		if err := ValidateGPU(g); err != nil {
			t.Fatalf("expected valid GPU %q, got error: %v", g, err)
		}
	}
	invalidG := []GPU{"", "V100", "RTX4090", "t4", "A100_80GB", "RX9060XT"}
	for _, g := range invalidG {
		if err := ValidateGPU(g); err == nil {
			t.Fatalf("expected error for invalid GPU %q, got nil", g)
		}
	}

	if err := ValidateTPU(TPUv5e1); err != nil {
		t.Fatalf("expected valid TPU v5e1: %v", err)
	}
	if err := ValidateTPU(TPUv6e1); err != nil {
		t.Fatalf("expected valid TPU v6e1: %v", err)
	}
	if err := ValidateTPU("v4"); err == nil {
		t.Fatal("expected error for invalid TPU v4")
	}
}

func TestForbiddenInteractiveCommandsRejected(t *testing.T) {
	c := NewClientWithRunner("colab", &fakeRunner{})
	for _, bad := range []string{"repl", "ssh", "auth", "drivemount", "edit", "pay"} {
		if err := c.guardArgs([]string{bad}); err == nil {
			t.Fatalf("expected forbidden interactive command %q to be rejected", bad)
		}
	}
}

func TestProbeSuccessAndFailure(t *testing.T) {
	fr := &fakeRunner{
		whoamiOut:   "pilot@aperture.dev\n",
		usageOut:    "Compute units remaining: 84.5\n",
		sessionsOut: "NAME              GPU   STATUS\naperture-evo-1234  T4    running\n",
	}
	c := NewClientWithRunner("/run/current-system/sw/bin/colab", fr)
	st := c.Probe(context.Background())
	if !st.Available || !st.Authenticated {
		t.Fatalf("expected available & authenticated probe, got %+v", st)
	}
	if st.Account != "pilot@aperture.dev" {
		t.Fatalf("unexpected account %q", st.Account)
	}
	if len(st.ActiveSessions) != 1 || st.ActiveSessions[0] != "aperture-evo-1234" {
		t.Fatalf("unexpected active sessions: %+v", st.ActiveSessions)
	}

	frFail := &fakeRunner{whoamiErr: errors.New("401 unauthorized")}
	cFail := NewClientWithRunner("/run/current-system/sw/bin/colab", frFail)
	stFail := cFail.Probe(context.Background())
	if stFail.Available || stFail.Authenticated {
		t.Fatalf("expected unavailable probe on auth error, got %+v", stFail)
	}
}

func TestRunEvolutionJobStreamsProgressAndTeardownOnCancel(t *testing.T) {
	// 1. Happy path: streaming JSONL progress parsed live
	fr := &fakeRunner{
		streamLines: []string{
			"[colab] provisioning T4 VM...",
			`EVO_GEN:{"generation":1,"total_gens":3,"best_score":42.5,"baseline_score":35.0,"pareto_size":4,"best_genome":[0.2,0.2,0.15,0.1,-0.1,-0.1,-0.08,-0.05],"best_metrics":{"L_D":48.2},"device":"Tesla T4","elapsed_ms":120}`,
			`EVO_GEN:{"generation":2,"total_gens":3,"best_score":47.1,"baseline_score":35.0,"pareto_size":6,"best_genome":[0.22,0.21,0.16,0.11,-0.1,-0.09,-0.08,-0.04],"best_metrics":{"L_D":53.0},"device":"Tesla T4","elapsed_ms":240}`,
			`EVO_GEN:{"final":true,"best_score":49.3,"baseline_score":35.0,"best_genome":[0.23,0.22,0.17,0.12,-0.09,-0.09,-0.07,-0.04],"device":"Tesla T4"}`,
		},
	}
	c := NewClientWithRunner("colab", fr)
	var seen []StreamEvent
	res, err := c.RunEvolutionJob(context.Background(), JobRequest{
		Part:        "airfoil_cst",
		GPU:         GPUT4,
		PopSize:     16,
		Generations: 3,
		Seed:        7,
		Mach:        0.25,
		AlphaDeg:    3.0,
		SessionName: "aperture-evo-test01",
	}, func(ev StreamEvent) {
		seen = append(seen, ev)
	})
	if err != nil {
		t.Fatalf("RunEvolutionJob failed: %v", err)
	}
	if len(seen) != 2 {
		t.Fatalf("expected 2 streamed generation events, got %d", len(seen))
	}
	if res.Device != "Tesla T4" || res.BestScore != 49.3 || !res.StoppedClean {
		t.Fatalf("unexpected job result: %+v", res)
	}
	calls := fr.getCalls()
	if len(calls) != 1 || calls[0].Args[0] != "run" {
		t.Fatalf("expected single colab run call, got %+v", calls)
	}
	joined := strings.Join(calls[0].Args, " ")
	if !strings.Contains(joined, "--gpu T4 --session aperture-evo-test01") {
		t.Fatalf("expected explicit --gpu and --session flags, got %q", joined)
	}

	// 2. Cancellation path: MUST automatically invoke `colab stop -s <session>`!
	frCancel := &fakeRunner{
		streamLines: []string{
			`EVO_GEN:{"generation":1,"total_gens":50,"best_score":40.0,"baseline_score":35.0,"pareto_size":4,"device":"Tesla T4","elapsed_ms":100}`,
		},
		blockUntilCtx: true,
	}
	cCancel := NewClientWithRunner("colab", frCancel)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancel()
	}()
	resCancel, errCancel := cCancel.RunEvolutionJob(ctx, JobRequest{
		Part:        "airfoil_cst",
		GPU:         GPUL4,
		PopSize:     16,
		Generations: 50,
		SessionName: "aperture-evo-cancel99",
	}, nil)
	if errCancel == nil {
		t.Fatal("expected error when context is cancelled")
	}
	if !resCancel.StoppedClean {
		t.Fatalf("expected automatic StopSession on cancellation, got StoppedClean=false")
	}
	cancelCalls := frCancel.getCalls()
	foundStop := false
	for _, call := range cancelCalls {
		if len(call.Args) >= 3 && call.Args[0] == "stop" && call.Args[1] == "-s" && call.Args[2] == "aperture-evo-cancel99" {
			foundStop = true
		}
	}
	if !foundStop {
		t.Fatalf("expected automatic `colab stop -s aperture-evo-cancel99` call, got %+v", cancelCalls)
	}

	// 3. Invalid GPU rejected before spawning any command
	frInvalid := &fakeRunner{}
	cInvalid := NewClientWithRunner("colab", frInvalid)
	if _, err := cInvalid.RunEvolutionJob(context.Background(), JobRequest{GPU: "INVALID_GPU"}, nil); err == nil {
		t.Fatal("expected invalid GPU to be rejected")
	}
	if len(frInvalid.getCalls()) != 0 {
		t.Fatalf("expected zero CLI invocations for invalid GPU, got %d", len(frInvalid.getCalls()))
	}
}
