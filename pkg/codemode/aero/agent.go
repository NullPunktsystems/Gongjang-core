package aero

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

const defaultMaxSteps = 16

// GuardConfig configures runtime safety thresholds for closed-loop Aero tool execution.
type GuardConfig struct {
	MinConfidence       float64
	MaxOODRatio         float64
	MaxRelativeArgStd   float64
	FallbackInspectTool string
	MaxSteps            int
	DryRun              bool
}

// Observer reads the current numeric state vector from the environment via reg.
type Observer func(ctx context.Context, reg *codemode.Registry, opts codemode.CallOptions) (state []float64, err error)

// StepTrace records one closed-loop policy decision and optional tool execution.
type StepTrace struct {
	Step          int
	Decision      neural.AeroToolDecision
	EncodedArgs   json.RawMessage
	Executed      bool
	Abstained     bool
	AbstainReason string
	UsedFallback  bool
	Output        any
	DecisionUS    float64
	TotalUS       float64
	Error         string
}

// Agent runs a JS-free closed-loop Aero policy directly against a codemode.Registry.
type Agent struct {
	reg      *codemode.Registry
	model    *neural.AeroModel
	policyID string
	spec     neural.AeroPolicySpec
	obs      Observer
	guard    GuardConfig
	codec    ToolCodec
	decision neural.AeroToolDecision
	stepNum  int
}

// NewAgent constructs a closed-loop Aero Agent bound to reg, model, and policyID.
func NewAgent(reg *codemode.Registry, model *neural.AeroModel, policyID string, obs Observer, guard GuardConfig) (*Agent, error) {
	if reg == nil {
		return nil, errors.New("codemode/aero: nil registry")
	}
	if model == nil {
		return nil, errors.New("codemode/aero: nil aero model")
	}
	if obs == nil {
		return nil, errors.New("codemode/aero: nil observer")
	}
	spec, ok := model.PolicySpec(policyID)
	if !ok {
		return nil, fmt.Errorf("%w: %s", neural.ErrAeroUnknownPolicy, policyID)
	}
	if guard.MaxSteps <= 0 {
		guard.MaxSteps = defaultMaxSteps
	}
	return &Agent{
		reg:      reg,
		model:    model,
		policyID: policyID,
		spec:     spec,
		obs:      obs,
		guard:    guard,
	}, nil
}

// BuildAllowMask live-checks every tool in the policy catalog against reg.Get,
// opts.ReadOnly, opts.GateChecker, and extraDeny.
func (a *Agent) BuildAllowMask(ctx context.Context, opts codemode.CallOptions, extraDeny map[string]bool) []bool {
	mask := make([]bool, len(a.spec.Tools))
	for i, ts := range a.spec.Tools {
		if extraDeny != nil && extraDeny[ts.ToolName] {
			mask[i] = false
			continue
		}
		if i == a.spec.AbstainIndex {
			mask[i] = true
			continue
		}
		def, ok := a.reg.Get(ts.ToolName)
		if !ok {
			mask[i] = false
			continue
		}
		if opts.ReadOnly && !def.ReadOnly {
			mask[i] = false
			continue
		}
		if opts.GateChecker != nil {
			gate := def.GateFeature
			if gate == "" {
				gate = ts.GateFeature
			}
			if err := opts.GateChecker(ctx, gate); err != nil {
				mask[i] = false
				continue
			}
		}
		mask[i] = true
	}
	return mask
}

// Step performs one observe -> mask -> select -> guard -> encode -> execute cycle.
func (a *Agent) Step(ctx context.Context, opts codemode.CallOptions, goal []float64, extraDeny map[string]bool) (*StepTrace, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	stepStart := time.Now()
	a.stepNum++
	trace := &StepTrace{Step: a.stepNum}

	state, err := a.obs(ctx, a.reg, opts)
	if err != nil {
		trace.Error = err.Error()
		trace.TotalUS = elapsedUS(stepStart)
		return trace, err
	}

	mask := a.BuildAllowMask(ctx, opts, extraDeny)

	decStart := time.Now()
	if err := a.model.SelectToolInto(a.policyID, state, goal, mask, &a.decision); err != nil {
		trace.DecisionUS = elapsedUS(decStart)
		trace.Error = err.Error()
		trace.TotalUS = elapsedUS(stepStart)
		return trace, err
	}
	trace.DecisionUS = elapsedUS(decStart)
	trace.Decision = cloneDecision(a.decision)

	toolSpec := a.spec.Tools[a.decision.ToolIndex]
	if reason := a.checkAbstain(toolSpec, &a.decision); reason != "" {
		trace.Abstained = true
		trace.AbstainReason = reason
		a.maybeRunFallback(ctx, opts, extraDeny, trace)
		trace.TotalUS = elapsedUS(stepStart)
		return trace, nil
	}

	def, ok := a.reg.Get(a.decision.ToolName)
	if !ok {
		err := fmt.Errorf("%w: %s", codemode.ErrNotFound, a.decision.ToolName)
		trace.Error = err.Error()
		trace.TotalUS = elapsedUS(stepStart)
		return trace, err
	}

	rawArgs, err := a.codec.EncodeArgs(toolSpec, def.InputSchema, a.decision.ArgMean)
	if err != nil {
		trace.Error = err.Error()
		trace.TotalUS = elapsedUS(stepStart)
		return trace, err
	}
	trace.EncodedArgs = rawArgs

	if a.guard.DryRun {
		trace.TotalUS = elapsedUS(stepStart)
		return trace, nil
	}

	out, callErr := a.reg.Call(ctx, opts, a.decision.ToolName, rawArgs)
	trace.Executed = true
	trace.Output = out
	trace.TotalUS = elapsedUS(stepStart)
	if callErr != nil {
		trace.Error = callErr.Error()
		return trace, callErr
	}
	return trace, nil
}

// RunLoop executes up to guard.MaxSteps closed-loop steps until ctx is canceled,
// an error occurs, or done(state, trace) returns true.
func (a *Agent) RunLoop(ctx context.Context, opts codemode.CallOptions, goal []float64, done func(state []float64, trace *StepTrace) bool) ([]StepTrace, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	traces := make([]StepTrace, 0, a.guard.MaxSteps)
	for i := 0; i < a.guard.MaxSteps; i++ {
		if err := ctx.Err(); err != nil {
			return traces, err
		}
		tr, err := a.Step(ctx, opts, goal, nil)
		if tr != nil {
			traces = append(traces, *tr)
		}
		if err != nil {
			return traces, err
		}
		if done != nil {
			state, obsErr := a.obs(ctx, a.reg, opts)
			if obsErr != nil {
				return traces, obsErr
			}
			if done(state, tr) {
				break
			}
		}
	}
	return traces, nil
}

func (a *Agent) checkAbstain(toolSpec neural.AeroPolicyToolSpec, dec *neural.AeroToolDecision) string {
	if dec.Abstained {
		return "policy_abstain"
	}
	if a.guard.MinConfidence > 0 && dec.Confidence < a.guard.MinConfidence {
		return "low_confidence"
	}
	if a.guard.MaxOODRatio > 0 && dec.OODRatio > a.guard.MaxOODRatio {
		return "ood_disagreement"
	}
	if a.guard.MaxRelativeArgStd > 0 && !toolSpec.ReadOnly {
		for i := range dec.ArgStd {
			scale := 1.0
			if i < len(toolSpec.ArgMin) && i < len(toolSpec.ArgMax) &&
				isFinite(toolSpec.ArgMin[i]) && isFinite(toolSpec.ArgMax[i]) &&
				toolSpec.ArgMax[i] > toolSpec.ArgMin[i] {
				scale = toolSpec.ArgMax[i] - toolSpec.ArgMin[i]
			} else if i < len(dec.ArgMean) && math.Abs(dec.ArgMean[i]) > scale {
				scale = math.Abs(dec.ArgMean[i])
			}
			if dec.ArgStd[i]/scale > a.guard.MaxRelativeArgStd {
				return "high_arg_uncertainty"
			}
		}
	}
	return ""
}

func (a *Agent) maybeRunFallback(ctx context.Context, opts codemode.CallOptions, extraDeny map[string]bool, trace *StepTrace) {
	fb := a.guard.FallbackInspectTool
	if fb == "" || a.guard.DryRun {
		return
	}
	if extraDeny != nil && extraDeny[fb] {
		return
	}
	def, ok := a.reg.Get(fb)
	if !ok || !def.ReadOnly {
		return
	}
	if opts.GateChecker != nil {
		if err := opts.GateChecker(ctx, def.GateFeature); err != nil {
			return
		}
	}
	out, err := a.reg.Call(ctx, opts, fb, json.RawMessage(`{}`))
	if err != nil {
		trace.Error = err.Error()
		return
	}
	trace.UsedFallback = true
	trace.Executed = true
	trace.Output = out
}

func cloneDecision(d neural.AeroToolDecision) neural.AeroToolDecision {
	out := d
	if len(d.Probs) > 0 {
		out.Probs = make([]float64, len(d.Probs))
		copy(out.Probs, d.Probs)
	}
	if len(d.ArgMean) > 0 {
		out.ArgMean = make([]float64, len(d.ArgMean))
		copy(out.ArgMean, d.ArgMean)
	}
	if len(d.ArgStd) > 0 {
		out.ArgStd = make([]float64, len(d.ArgStd))
		copy(out.ArgStd, d.ArgStd)
	}
	return out
}

func elapsedUS(start time.Time) float64 {
	return float64(time.Since(start).Nanoseconds()) / 1000.0
}
