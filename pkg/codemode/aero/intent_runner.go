package aero

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

const defaultInactiveBlendThreshold = 0.35

// IntentRunnerConfig configures an end-to-end pure-Go IntentRunner bridging
// natural-language engineering prompts -> AeroIntentSpec -> ParseConstraints ->
// ApplyUnitBindings -> Agent.RunLoop -> EngineeringDiffCard (with Apply/Undo).
type IntentRunnerConfig struct {
	Model                  *neural.AeroModel
	Registry               *codemode.Registry
	IntentID               string
	Observer               Observer
	Guard                  GuardConfig
	Telemetry              TelemetrySpec
	Snapshotter            Snapshotter
	InactiveBlendThreshold float64
	MinIntentConfidence    float64
	MaxIntentOODRatio      float64
	Done                   func(state []float64, trace *StepTrace) bool
	StateToGoal            func(state []float64, goalIndex int) (float64, bool)
}

// IntentRunner executes natural-language engineering intents through Aero's
// pure-Go intent encoder, deterministic unit binder, and closed-loop Agent.
type IntentRunner struct {
	cfg      IntentRunnerConfig
	spec     neural.AeroIntentSpec
	agent    *Agent
	decision neural.AeroIntentDecision
}

// NewIntentRunner validates cfg and constructs a reusable IntentRunner.
func NewIntentRunner(cfg IntentRunnerConfig) (*IntentRunner, error) {
	if cfg.Model == nil {
		return nil, errors.New("codemode/aero: nil aero model")
	}
	if cfg.Registry == nil {
		return nil, errors.New("codemode/aero: nil registry")
	}
	if cfg.Observer == nil {
		return nil, errors.New("codemode/aero: nil observer")
	}
	spec, ok := cfg.Model.IntentSpec(cfg.IntentID)
	if !ok {
		return nil, fmt.Errorf("%w: %s", neural.ErrAeroUnknownIntent, cfg.IntentID)
	}
	policyID := spec.PolicyID
	if policyID == "" {
		return nil, fmt.Errorf("codemode/aero: intent %q missing target policy_id", cfg.IntentID)
	}
	agent, err := NewAgent(cfg.Registry, cfg.Model, policyID, cfg.Observer, cfg.Guard)
	if err != nil {
		return nil, err
	}
	if cfg.InactiveBlendThreshold <= 0 {
		cfg.InactiveBlendThreshold = defaultInactiveBlendThreshold
	}
	return &IntentRunner{
		cfg:   cfg,
		spec:  spec,
		agent: agent,
	}, nil
}

// RunIntent encodes prompt, parses & binds explicit physical constraints,
// captures pre-run state/snapshot, executes the closed-loop policy, and returns
// an auditable EngineeringDiffCard with transactional Apply/Undo hooks.
func (r *IntentRunner) RunIntent(ctx context.Context, prompt string, opts codemode.CallOptions) (*EngineeringDiffCard, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	totalStart := time.Now()
	trimmed := strings.TrimSpace(prompt)
	card := &EngineeringDiffCard{
		Prompt:   prompt,
		IntentID: r.spec.ID,
		PolicyID: r.spec.PolicyID,
	}

	if trimmed == "" {
		card.Abstained = true
		card.AbstainReason = "empty_prompt"
		card.TotalUS = elapsedUS(totalStart)
		return card, nil
	}

	// 1. Pure-Go neural intent encoding.
	encStart := time.Now()
	if err := r.cfg.Model.EncodeIntentInto(r.spec.ID, trimmed, &r.decision); err != nil {
		return nil, err
	}
	card.EncodeUS = elapsedUS(encStart)
	card.Confidence = r.decision.Confidence
	card.OODRatio = r.decision.OODRatio

	// 2. Deterministic physical unit/comparator + guardrail clause parsing.
	parseStart := time.Now()
	parsed := ParseConstraints(trimmed)
	guardrails := ParseGuardrailClauses(trimmed)
	card.ParseUS = elapsedUS(parseStart)

	// 3. OOD / chatty Q&A abstain gate before any state mutation.
	if reason := r.checkIntentAbstain(&r.decision); reason != "" {
		card.Abstained = true
		card.AbstainReason = reason
		card.TotalUS = elapsedUS(totalStart)
		return card, nil
	}

	// 4. Bind explicit user physical constraints over neural goal predictions.
	card.Bounds = ApplyUnitBindingsWithPrompt(trimmed, r.spec, &r.decision, parsed)

	// 5. Capture BeforeState.
	beforeState, err := r.cfg.Observer(ctx, r.cfg.Registry, opts)
	if err != nil {
		return nil, fmt.Errorf("codemode/aero: observe before state: %w", err)
	}

	// 5b. Bind guardrail preservation clauses using beforeState / GoalDefaults.
	if len(guardrails) > 0 {
		baselineFn := func(goalIndex int) (float64, bool) {
			if r.cfg.StateToGoal != nil {
				if v, ok := r.cfg.StateToGoal(beforeState, goalIndex); ok {
					return v, true
				}
			}
			for _, f := range r.cfg.Telemetry.Fields {
				if f.GoalIndex == goalIndex && f.StateIndex >= 0 && f.StateIndex < len(beforeState) {
					return beforeState[f.StateIndex], true
				}
			}
			return 0, false
		}
		card.Bounds = ApplyGuardrails(r.spec, &r.decision, guardrails, card.Bounds, baselineFn)
	}

	// 6. Blend inactive goal dimensions toward current state or GoalDefaults so
	// unconstrained invariants (e.g. structural/thermal margins) are preserved.
	goal := r.composeGoalVector(beforeState)

	// 7. Capture optional transactional snapshot before tool execution.
	var snap any
	hasSnap := false
	if r.cfg.Snapshotter != nil && !r.cfg.Guard.DryRun {
		snap, err = r.cfg.Snapshotter.Capture(ctx)
		if err != nil {
			return nil, fmt.Errorf("codemode/aero: capture snapshot: %w", err)
		}
		hasSnap = true
		snapper := r.cfg.Snapshotter
		savedSnap := snap
		card.UndoFn = func(uCtx context.Context) error {
			return snapper.Restore(uCtx, savedSnap)
		}
		if committer, ok := snapper.(Committer); ok {
			card.ApplyFn = func(aCtx context.Context) error {
				return committer.Commit(aCtx, savedSnap)
			}
		} else {
			card.ApplyFn = func(context.Context) error { return nil }
		}
	}

	// 8. Execute closed-loop policy.
	loopStart := time.Now()
	traces, runErr := r.agent.RunLoop(ctx, opts, goal, r.cfg.Done)
	card.LoopUS = elapsedUS(loopStart)

	if runErr != nil {
		if hasSnap {
			if restoreErr := r.cfg.Snapshotter.Restore(ctx, snap); restoreErr == nil {
				card.Undone = true
			}
		}
		return card, runErr
	}

	card.ToolsRun = make([]DiffToolStep, 0, len(traces))
	for _, tr := range traces {
		if tr.Abstained && !tr.Executed {
			continue
		}
		card.ToolsRun = append(card.ToolsRun, DiffToolStep{
			Step:       tr.Step,
			ToolName:   tr.Decision.ToolName,
			ArgsJSON:   tr.EncodedArgs,
			Confidence: tr.Decision.Confidence,
			DecisionUS: tr.DecisionUS,
		})
	}

	// 9. Capture AfterState + optional Aero surrogate +/- 1 sigma uncertainty.
	afterState, err := r.cfg.Observer(ctx, r.cfg.Registry, opts)
	if err != nil {
		if hasSnap {
			if restoreErr := r.cfg.Snapshotter.Restore(ctx, snap); restoreErr == nil {
				card.Undone = true
			}
		}
		return card, fmt.Errorf("codemode/aero: observe after state: %w", err)
	}
	var afterSigma []float64
	if r.cfg.Telemetry.SurrogateTaskID != "" {
		inVec := afterState
		if r.cfg.Telemetry.SurrogateInput != nil {
			inVec = r.cfg.Telemetry.SurrogateInput(afterState)
		}
		if pred, pErr := r.cfg.Model.Predict(r.cfg.Telemetry.SurrogateTaskID, inVec); pErr == nil {
			afterSigma = pred.TotalStd
		}
	}

	card.Telemetry, card.GuardrailViolated = buildTelemetryDeltas(r.cfg.Telemetry, beforeState, afterState, afterSigma, card.Bounds)

	card.TotalUS = elapsedUS(totalStart)
	return card, nil
}

func (r *IntentRunner) checkIntentAbstain(dec *neural.AeroIntentDecision) string {
	if dec.Abstained {
		return "out_of_domain_intent"
	}
	if r.cfg.MinIntentConfidence > 0 && dec.Confidence < r.cfg.MinIntentConfidence {
		return "low_intent_confidence"
	}
	if r.cfg.MaxIntentOODRatio > 0 && dec.OODRatio > r.cfg.MaxIntentOODRatio {
		return "high_intent_ood_ratio"
	}
	return ""
}

func (r *IntentRunner) composeGoalVector(beforeState []float64) []float64 {
	gDim := len(r.spec.GoalNames)
	goal := make([]float64, gDim)
	thresh := r.cfg.InactiveBlendThreshold

	for i := 0; i < gDim; i++ {
		val := 0.0
		if i < len(r.decision.GoalMean) && isFinite(r.decision.GoalMean[i]) {
			val = r.decision.GoalMean[i]
		}
		prob := 1.0
		if i < len(r.decision.ActiveProb) && isFinite(r.decision.ActiveProb[i]) {
			prob = r.decision.ActiveProb[i]
		}

		if prob < thresh {
			baseline := val
			hasBase := false
			if r.cfg.StateToGoal != nil {
				if cur, ok := r.cfg.StateToGoal(beforeState, i); ok && isFinite(cur) {
					baseline = cur
					hasBase = true
				}
			}
			if !hasBase && i < len(r.spec.GoalDefaults) && isFinite(r.spec.GoalDefaults[i]) {
				baseline = r.spec.GoalDefaults[i]
				hasBase = true
			}
			if hasBase {
				w := prob / thresh
				if w < 0 {
					w = 0
				} else if w > 1 {
					w = 1
				}
				val = w*val + (1.0-w)*baseline
			}
		}

		if i < len(r.spec.GoalMin) && isFinite(r.spec.GoalMin[i]) && val < r.spec.GoalMin[i] {
			val = r.spec.GoalMin[i]
		}
		if i < len(r.spec.GoalMax) && isFinite(r.spec.GoalMax[i]) && val > r.spec.GoalMax[i] {
			val = r.spec.GoalMax[i]
		}
		goal[i] = val
	}
	return goal
}
