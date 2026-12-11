package colab

import (
	"context"
	"math"
	"strings"
	"testing"
)

type recordingRunner struct {
	lastArgs []string
}

func (r *recordingRunner) Run(ctx context.Context, bin string, args []string) (string, string, error) {
	r.lastArgs = append([]string(nil), args...)
	return "", "", nil
}

func (r *recordingRunner) RunStreaming(ctx context.Context, bin string, args []string, onLine func(string)) (string, error) {
	r.lastArgs = append([]string(nil), args...)
	return "", nil
}

func TestSecurityCVESwarm2026004(t *testing.T) {
	ctx := context.Background()
	runner := &recordingRunner{}
	c := &Client{BinPath: "/usr/bin/colab", Runner: runner}

	// 1. Leading dash and invalid SessionName rejected in StopSession and RunEvolutionJob.
	badSessions := []string{"-flag", "--keep", "a;rm -rf /", "has space", "", strings.Repeat("a", 65)}
	for _, s := range badSessions {
		if err := c.StopSession(ctx, s); err == nil {
			t.Errorf("StopSession(%q) succeeded, expected error", s)
		}
		if s != "" {
			if _, err := c.RunEvolutionJob(ctx, JobRequest{GPU: GPUL4, SessionName: s}, nil); err == nil {
				t.Errorf("RunEvolutionJob(SessionName=%q) succeeded, expected error", s)
			}
		}
	}

	// 2. Disallowed Part rejected.
	for _, badPart := range []string{"--evil", "unknown_part", "airfoil_cst;id"} {
		if _, err := c.RunEvolutionJob(ctx, JobRequest{GPU: GPUL4, SessionName: "valid_1", Part: badPart}, nil); err == nil {
			t.Errorf("RunEvolutionJob(Part=%q) succeeded, expected error", badPart)
		}
	}

	// 3. Non-finite Mach / AlphaDeg rejected.
	nonFinite := []JobRequest{
		{GPU: GPUL4, SessionName: "valid_1", Mach: math.NaN()},
		{GPU: GPUL4, SessionName: "valid_1", Mach: math.Inf(1)},
		{GPU: GPUL4, SessionName: "valid_1", AlphaDeg: math.NaN()},
		{GPU: GPUL4, SessionName: "valid_1", AlphaDeg: math.Inf(-1)},
	}
	for i, req := range nonFinite {
		if _, err := c.RunEvolutionJob(ctx, req, nil); err == nil {
			t.Errorf("case %d: RunEvolutionJob accepted non-finite float", i)
		}
	}

	// 4. PopSize and Generations are capped to <= 512 and <= 500.
	_, err := c.RunEvolutionJob(ctx, JobRequest{
		GPU:         GPUL4,
		SessionName: "valid_cap_1",
		Part:        "wing_planform",
		PopSize:     100000,
		Generations: 99999,
		Mach:        0.8,
		AlphaDeg:    2.0,
	}, nil)
	if err != nil {
		t.Fatalf("valid RunEvolutionJob failed: %v", err)
	}
	argsJoined := strings.Join(runner.lastArgs, " ")
	if !strings.Contains(argsJoined, "--pop-size 512") || !strings.Contains(argsJoined, "--generations 500") {
		t.Errorf("expected capped args (--pop-size 512, --generations 500), got: %s", argsJoined)
	}
}
