package plan_test

import (
	"context"
	"errors"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/plan"
)

func makePlanTestRegistry(t *testing.T) *codemode.Registry {
	t.Helper()
	reg := codemode.NewRegistry()

	type InspectOut struct {
		Score float64  `json:"score"`
		Items []string `json:"items"`
	}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:     "sys.inspect",
		ReadOnly: true,
	}, func(_ context.Context, _ struct{}) (InspectOut, error) {
		return InspectOut{Score: 42.5, Items: []string{"alpha", "beta"}}, nil
	}); err != nil {
		t.Fatalf("register sys.inspect: %v", err)
	}

	type ScaleIn struct {
		Value  float64 `json:"value"`
		Factor float64 `json:"factor"`
		Tag    string  `json:"tag,omitempty"`
	}
	type ScaleOut struct {
		Scaled float64 `json:"scaled"`
		Tag    string  `json:"tag"`
	}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:     "math.scale",
		ReadOnly: true,
	}, func(_ context.Context, in ScaleIn) (ScaleOut, error) {
		return ScaleOut{Scaled: in.Value * in.Factor, Tag: in.Tag}, nil
	}); err != nil {
		t.Fatalf("register math.scale: %v", err)
	}

	type WriteIn struct {
		Target string `json:"target"`
	}
	type WriteOut struct {
		Updated bool `json:"updated"`
	}
	if err := codemode.RegisterTyped(reg, codemode.ToolMeta{
		Name:        "sys.write",
		ReadOnly:    false,
		GateFeature: "pro.write",
	}, func(_ context.Context, in WriteIn) (WriteOut, error) {
		return WriteOut{Updated: in.Target != ""}, nil
	}); err != nil {
		t.Fatalf("register sys.write: %v", err)
	}

	return reg
}

func TestExecuteBindingsGuardsAndNestedPaths(t *testing.T) {
	reg := makePlanTestRegistry(t)
	p := plan.Plan{
		StopOnError: true,
		Steps: []plan.Step{
			{ID: "s1", Tool: "sys.inspect"},
			{
				ID:   "s2",
				Tool: "math.scale",
				Args: map[string]any{"factor": 2.0},
				Bindings: map[string]string{
					"value": "$s1.score",
					"tag":   "$s1.items[1]",
				},
				When: &plan.Guard{Path: "$s1.score", Op: "lt", Value: 50.0},
			},
			{
				ID:   "s3_skipped",
				Tool: "sys.write",
				Args: map[string]any{"target": "ignored"},
				When: &plan.Guard{Path: "$s2.scaled", Op: "gt", Value: 100.0},
			},
			{
				ID:       "s4",
				Tool:     "sys.write",
				Bindings: map[string]string{"target": "$s2.tag"},
				When:     &plan.Guard{Path: "$s2.tag", Op: "eq", Value: "beta"},
			},
		},
	}

	res, err := plan.Execute(context.Background(), reg, codemode.CallOptions{}, p)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.CallCount != 3 {
		t.Fatalf("CallCount = %d, want 3", res.CallCount)
	}
	if len(res.Steps) != 4 {
		t.Fatalf("len(Steps) = %d, want 4", len(res.Steps))
	}
	if !res.Steps[2].Skipped {
		t.Fatalf("expected step 3 to be skipped")
	}
	if res.Steps[3].Skipped || res.Steps[3].Error != "" {
		t.Fatalf("unexpected step 4 result: %+v", res.Steps[3])
	}
}

func TestExecuteReadOnlyGateAndCallLimit(t *testing.T) {
	reg := makePlanTestRegistry(t)

	// ReadOnly blocks write step.
	_, err := plan.Execute(context.Background(), reg, codemode.CallOptions{ReadOnly: true}, plan.Plan{
		StopOnError: true,
		Steps: []plan.Step{
			{ID: "w1", Tool: "sys.write", Args: map[string]any{"target": "x"}},
		},
	})
	if !errors.Is(err, codemode.ErrReadOnly) {
		t.Fatalf("ReadOnly err = %v, want ErrReadOnly", err)
	}

	// GateChecker blocks gated step.
	gateErr := errors.New("denied")
	_, err = plan.Execute(context.Background(), reg, codemode.CallOptions{
		GateChecker: func(_ context.Context, feature string) error {
			if feature == "pro.write" {
				return gateErr
			}
			return nil
		},
	}, plan.Plan{
		StopOnError: true,
		Steps: []plan.Step{
			{ID: "w1", Tool: "sys.write", Args: map[string]any{"target": "x"}},
		},
	})
	if !errors.Is(err, codemode.ErrGateDenied) {
		t.Fatalf("GateChecker err = %v, want ErrGateDenied", err)
	}

	// MaxCalls enforcement.
	_, err = plan.Execute(context.Background(), reg, codemode.CallOptions{}, plan.Plan{
		MaxCalls: 1,
		Steps: []plan.Step{
			{ID: "a", Tool: "sys.inspect"},
			{ID: "b", Tool: "sys.inspect"},
		},
	})
	if !errors.Is(err, plan.ErrCallLimit) {
		t.Fatalf("MaxCalls err = %v, want ErrCallLimit", err)
	}

	// Context cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = plan.Execute(ctx, reg, codemode.CallOptions{}, plan.Plan{
		Steps: []plan.Step{{ID: "a", Tool: "sys.inspect"}},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Canceled ctx err = %v, want context.Canceled", err)
	}
}
