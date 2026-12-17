package aero

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// ErrDiffCardActionUnavailable is returned when Apply or Undo is invoked on a
// diff card without a backing callback or after a conflicting transition.
var ErrDiffCardActionUnavailable = errors.New("codemode/aero: diff card action unavailable")

// BoundTarget records a parsed physical constraint bound to a policy goal dimension.
type BoundTarget struct {
	GoalIndex   int     `json:"goal_index"`
	GoalName    string  `json:"goal_name"`
	Dimension   string  `json:"dimension"`
	Op          string  `json:"op"`
	TargetValue float64 `json:"target_value"`
	MaxValue    float64 `json:"max_value,omitempty"`
	Unit        string  `json:"unit"`
	RawText     string  `json:"raw_text,omitempty"`
	Guardrail   bool    `json:"guardrail,omitempty"`
	Satisfied   bool    `json:"satisfied"`
}

// TargetString formats the bound target for human-readable telemetry tables.
func (b BoundTarget) TargetString() string {
	unitSuffix := ""
	if b.Unit != "" {
		unitSuffix = " " + b.Unit
	}
	if b.Op == "range" {
		return fmt.Sprintf("%.4g..%.4g%s", b.TargetValue, b.MaxValue, unitSuffix)
	}
	op := b.Op
	if op == "" {
		op = "="
	}
	return fmt.Sprintf("%s %.4g%s", op, b.TargetValue, unitSuffix)
}

// DiffToolStep summarizes one executed policy tool call for the diff card.
type DiffToolStep struct {
	Step       int             `json:"step"`
	ToolName   string          `json:"tool_name"`
	ArgsJSON   json.RawMessage `json:"args_json,omitempty"`
	Confidence float64         `json:"confidence"`
	DecisionUS float64         `json:"decision_us"`
}

// TelemetryDelta records a single before/after engineering metric with optional
// calibrated uncertainty (+/- 1 sigma) and target satisfaction flags.
type TelemetryDelta struct {
	Key          string  `json:"key"`
	Label        string  `json:"label"`
	Unit         string  `json:"unit,omitempty"`
	Before       float64 `json:"before"`
	After        float64 `json:"after"`
	Delta        float64 `json:"delta"`
	Sigma        float64 `json:"sigma,omitempty"`
	TargetText   string  `json:"target_text,omitempty"`
	Guardrail    bool    `json:"guardrail,omitempty"`
	Improved     bool    `json:"improved"`
	WithinTarget bool    `json:"within_target"`
}

// TelemetryField maps one state or surrogate output index onto a labeled
// EngineeringDiffCard telemetry row.
type TelemetryField struct {
	Key           string
	Label         string
	Unit          string
	StateIndex    int  // >= 0 reads value from observed state vector
	GoalIndex     int  // >= 0 links this telemetry row to a BoundTarget / goal index (-1 if none)
	HigherBetter  bool // used when no explicit BoundTarget op is active
	LowerBetter   bool // used when no explicit BoundTarget op is active
	SurrogateOut  int  // >= 0 reads +/- 1 sigma from TelemetrySpec.SurrogateTaskID output
}

// TelemetrySpec configures how IntentRunner constructs Before/After TelemetryDelta
// rows and optional Aero surrogate uncertainty bands.
type TelemetrySpec struct {
	Fields          []TelemetryField
	SurrogateTaskID string
	SurrogateInput  func(state []float64) []float64
}

// Snapshotter provides transactional capture, commit, and rollback hooks around
// an IntentRunner execution so Apply keeps/commits changes and Undo restores
// the exact pre-run engineering state.
type Snapshotter interface {
	Capture(ctx context.Context) (any, error)
	Restore(ctx context.Context, snapshot any) error
}

// Committer is an optional extension of Snapshotter invoked when the user
// clicks Apply on an EngineeringDiffCard.
type Committer interface {
	Commit(ctx context.Context, snapshot any) error
}

// EngineeringDiffCard is the structured, auditable result of running a single
// natural-language engineering intent through Aero's pure-Go pipeline.
type EngineeringDiffCard struct {
	Prompt        string           `json:"prompt"`
	IntentID      string           `json:"intent_id"`
	PolicyID      string           `json:"policy_id"`
	Confidence    float64          `json:"confidence"`
	OODRatio      float64          `json:"ood_ratio"`
	Abstained         bool             `json:"abstained"`
	AbstainReason     string           `json:"abstain_reason,omitempty"`
	GuardrailViolated bool             `json:"guardrail_violated,omitempty"`
	EncodeUS          float64          `json:"encode_us"`
	ParseUS       float64          `json:"parse_us"`
	LoopUS        float64          `json:"loop_us"`
	TotalUS       float64          `json:"total_us"`
	Bounds        []BoundTarget    `json:"bounds,omitempty"`
	ToolsRun      []DiffToolStep   `json:"tools_run,omitempty"`
	Telemetry     []TelemetryDelta `json:"telemetry,omitempty"`

	ApplyFn func(context.Context) error `json:"-"`
	UndoFn  func(context.Context) error `json:"-"`
	Applied bool                        `json:"applied"`
	Undone  bool                        `json:"undone"`
}

// Apply commits or finalizes the diff card's changes.
func (c *EngineeringDiffCard) Apply(ctx context.Context) error {
	if c == nil || c.Abstained || c.Undone {
		return ErrDiffCardActionUnavailable
	}
	if c.Applied {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if c.ApplyFn != nil {
		if err := c.ApplyFn(ctx); err != nil {
			return err
		}
	}
	c.Applied = true
	return nil
}

// Undo rolls back the diff card's changes to the pre-run snapshot.
func (c *EngineeringDiffCard) Undo(ctx context.Context) error {
	if c == nil || c.Undone {
		return ErrDiffCardActionUnavailable
	}
	if c.UndoFn == nil {
		return ErrDiffCardActionUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.UndoFn(ctx); err != nil {
		return err
	}
	c.Undone = true
	c.Applied = false
	return nil
}

func buildTelemetryDeltas(
	spec TelemetrySpec,
	beforeState []float64,
	afterState []float64,
	afterSigma []float64,
	bounds []BoundTarget,
) ([]TelemetryDelta, bool) {
	if len(spec.Fields) == 0 {
		return nil, false
	}
	boundByGoal := make(map[int]*BoundTarget, len(bounds))
	for i := range bounds {
		boundByGoal[bounds[i].GoalIndex] = &bounds[i]
	}

	deltas := make([]TelemetryDelta, 0, len(spec.Fields))
	guardrailViolated := false
	for _, f := range spec.Fields {
		if f.StateIndex < 0 || f.StateIndex >= len(beforeState) || f.StateIndex >= len(afterState) {
			continue
		}
		before := beforeState[f.StateIndex]
		after := afterState[f.StateIndex]
		if !isFinite(before) || !isFinite(after) {
			continue
		}
		td := TelemetryDelta{
			Key:    f.Key,
			Label:  f.Label,
			Unit:   f.Unit,
			Before: before,
			After:  after,
			Delta:  after - before,
		}
		if f.SurrogateOut >= 0 && f.SurrogateOut < len(afterSigma) && isFinite(afterSigma[f.SurrogateOut]) {
			td.Sigma = afterSigma[f.SurrogateOut]
		}

		if bt, ok := boundByGoal[f.GoalIndex]; ok && f.GoalIndex >= 0 {
			td.TargetText = bt.TargetString()
			td.Guardrail = bt.Guardrail
			pc := ParsedConstraint{
				Op:       bt.Op,
				Value:    bt.TargetValue,
				MaxValue: bt.MaxValue,
			}
			td.WithinTarget = pc.SatisfiedBy(after)
			bt.Satisfied = td.WithinTarget
			if bt.Guardrail && !td.WithinTarget {
				guardrailViolated = true
			}
			td.Improved = movedTowardBound(before, after, bt)
		} else {
			td.WithinTarget = true
			if f.HigherBetter {
				td.Improved = after > before+1e-9
			} else if f.LowerBetter {
				td.Improved = after < before-1e-9
			}
		}
		deltas = append(deltas, td)
	}
	return deltas, guardrailViolated
}

func movedTowardBound(before, after float64, bt *BoundTarget) bool {
	switch bt.Op {
	case "<", "<=":
		return after < before-1e-9 || (after <= bt.TargetValue && before > bt.TargetValue)
	case ">", ">=":
		return after > before+1e-9 || (after >= bt.TargetValue && before < bt.TargetValue)
	case "range":
		mid := 0.5 * (bt.TargetValue + bt.MaxValue)
		return math.Abs(after-mid) < math.Abs(before-mid)-1e-9
	default:
		return math.Abs(after-bt.TargetValue) < math.Abs(before-bt.TargetValue)-1e-9
	}
}
