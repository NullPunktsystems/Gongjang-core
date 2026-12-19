// Package plan executes deterministic, JS-free multi-step tool action plans
// directly against a codemode.Registry with path bindings and guards.
package plan

import (
	"context"
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
)

const (
	// DefaultMaxCalls is the default maximum number of tool calls per plan execution.
	DefaultMaxCalls = 32
	// HardMaxCalls is the absolute upper bound on tool calls per plan execution.
	HardMaxCalls = 128
)

var (
	// ErrInvalidPlan is returned when a plan definition is malformed.
	ErrInvalidPlan = errors.New("plan: invalid plan")
	// ErrCallLimit is returned when plan execution exceeds MaxCalls.
	ErrCallLimit = errors.New("plan: tool call limit exceeded")
	// ErrBindingFailed is returned when a $step_id.path reference cannot be resolved.
	ErrBindingFailed = errors.New("plan: binding resolution failed")
	// ErrInvalidGuard is returned when a step guard has an unsupported operator.
	ErrInvalidGuard = errors.New("plan: invalid guard")
)

// Guard conditionally gates execution of a Step based on prior step outputs.
// Supported operators: "lt", "lte", "gt", "gte", "eq", "neq", "exists".
type Guard struct {
	Path  string `json:"path"`
	Op    string `json:"op"`
	Value any    `json:"value,omitempty"`
}

// Step defines one tool invocation in a JS-free action plan.
type Step struct {
	ID       string            `json:"id"`
	Tool     string            `json:"tool"`
	Args     map[string]any    `json:"args,omitempty"`
	Bindings map[string]string `json:"bindings,omitempty"`
	When     *Guard            `json:"when,omitempty"`
}

// Plan is an ordered sequence of Steps executed against a codemode.Registry.
type Plan struct {
	Steps       []Step `json:"steps"`
	MaxCalls    int    `json:"max_calls,omitempty"`
	StopOnError bool   `json:"stop_on_error,omitempty"`
}

// StepResult captures the outcome and timing of one Step.
type StepResult struct {
	ID         string  `json:"id"`
	Tool       string  `json:"tool"`
	Skipped    bool    `json:"skipped,omitempty"`
	Output     any     `json:"output,omitempty"`
	DurationUS float64 `json:"duration_us"`
	Error      string  `json:"error,omitempty"`
}

// Result summarizes a completed Plan execution.
type Result struct {
	Steps           []StepResult `json:"steps"`
	CallCount       int          `json:"call_count"`
	Final           any          `json:"final,omitempty"`
	TotalDurationUS float64      `json:"total_duration_us"`
}

// Execute runs p sequentially against reg using opts, enforcing ctx cancellation,
// MaxCalls (default 32, hard cap 128), $step_id.path bindings, and step guards.
func Execute(ctx context.Context, reg *codemode.Registry, opts codemode.CallOptions, p Plan) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if reg == nil {
		return nil, fmt.Errorf("%w: nil registry", ErrInvalidPlan)
	}
	maxCalls := p.MaxCalls
	if maxCalls <= 0 {
		maxCalls = DefaultMaxCalls
	}
	if maxCalls > HardMaxCalls {
		maxCalls = HardMaxCalls
	}

	startAll := time.Now()
	res := &Result{
		Steps: make([]StepResult, 0, len(p.Steps)),
	}
	outputs := make(map[string]any, len(p.Steps))

	for idx, st := range p.Steps {
		if err := ctx.Err(); err != nil {
			res.TotalDurationUS = float64(time.Since(startAll).Microseconds())
			return res, err
		}

		stepID := strings.TrimSpace(st.ID)
		if stepID == "" {
			stepID = fmt.Sprintf("step_%d", idx+1)
		}
		toolName := strings.TrimSpace(st.Tool)
		if toolName == "" {
			err := fmt.Errorf("%w: step %q missing tool name", ErrInvalidPlan, stepID)
			res.Steps = append(res.Steps, StepResult{ID: stepID, Error: err.Error()})
			res.TotalDurationUS = float64(time.Since(startAll).Microseconds())
			return res, err
		}

		stepStart := time.Now()
		if st.When != nil {
			ok, err := evalGuard(st.When, outputs)
			if err != nil {
				sr := StepResult{
					ID:         stepID,
					Tool:       toolName,
					DurationUS: elapsedUS(stepStart),
					Error:      err.Error(),
				}
				res.Steps = append(res.Steps, sr)
				if p.StopOnError {
					res.TotalDurationUS = elapsedUS(startAll)
					return res, err
				}
				continue
			}
			if !ok {
				res.Steps = append(res.Steps, StepResult{
					ID:         stepID,
					Tool:       toolName,
					Skipped:    true,
					DurationUS: elapsedUS(stepStart),
				})
				continue
			}
		}

		if res.CallCount >= maxCalls {
			err := fmt.Errorf("%w: limit %d reached before step %q", ErrCallLimit, maxCalls, stepID)
			res.Steps = append(res.Steps, StepResult{
				ID:         stepID,
				Tool:       toolName,
				DurationUS: elapsedUS(stepStart),
				Error:      err.Error(),
			})
			res.TotalDurationUS = elapsedUS(startAll)
			return res, err
		}

		mergedArgs, err := buildStepArgs(st.Args, st.Bindings, outputs)
		if err != nil {
			sr := StepResult{
				ID:         stepID,
				Tool:       toolName,
				DurationUS: elapsedUS(stepStart),
				Error:      err.Error(),
			}
			res.Steps = append(res.Steps, sr)
			if p.StopOnError {
				res.TotalDurationUS = elapsedUS(startAll)
				return res, err
			}
			continue
		}

		rawArgs, err := fastjson.Marshal(mergedArgs)
		if err != nil {
			err = fmt.Errorf("%w: marshal args for step %q: %v", ErrInvalidPlan, stepID, err)
			sr := StepResult{
				ID:         stepID,
				Tool:       toolName,
				DurationUS: elapsedUS(stepStart),
				Error:      err.Error(),
			}
			res.Steps = append(res.Steps, sr)
			if p.StopOnError {
				res.TotalDurationUS = elapsedUS(startAll)
				return res, err
			}
			continue
		}

		res.CallCount++
		out, callErr := reg.Call(ctx, opts, toolName, rawArgs)
		durUS := elapsedUS(stepStart)
		if callErr != nil {
			sr := StepResult{
				ID:         stepID,
				Tool:       toolName,
				DurationUS: durUS,
				Error:      callErr.Error(),
			}
			res.Steps = append(res.Steps, sr)
			if p.StopOnError {
				res.TotalDurationUS = elapsedUS(startAll)
				return res, callErr
			}
			continue
		}

		outputs[stepID] = normalizeForLookup(out)
		res.Final = out
		res.Steps = append(res.Steps, StepResult{
			ID:         stepID,
			Tool:       toolName,
			Output:     out,
			DurationUS: durUS,
		})
	}

	res.TotalDurationUS = elapsedUS(startAll)
	return res, nil
}

func elapsedUS(start time.Time) float64 {
	return float64(time.Since(start).Nanoseconds()) / 1000.0
}

func buildStepArgs(base map[string]any, bindings map[string]string, outputs map[string]any) (map[string]any, error) {
	merged := make(map[string]any, len(base)+len(bindings))
	for k, v := range base {
		merged[k] = v
	}
	for argKey, refPath := range bindings {
		val, ok := resolvePath(refPath, outputs)
		if !ok {
			return nil, fmt.Errorf("%w: arg %q ref %q not found", ErrBindingFailed, argKey, refPath)
		}
		merged[argKey] = val
	}
	return merged, nil
}

func evalGuard(g *Guard, outputs map[string]any) (bool, error) {
	if g == nil {
		return true, nil
	}
	op := strings.ToLower(strings.TrimSpace(g.Op))
	val, exists := resolvePath(g.Path, outputs)

	switch op {
	case "exists":
		if wantBool, ok := g.Value.(bool); ok {
			return (exists && val != nil) == wantBool, nil
		}
		return exists && val != nil, nil
	case "eq":
		if !exists {
			return false, nil
		}
		return valuesEqual(val, g.Value), nil
	case "neq":
		if !exists {
			return true, nil
		}
		return !valuesEqual(val, g.Value), nil
	case "lt", "lte", "gt", "gte":
		if !exists {
			return false, nil
		}
		lhs, okL := toFloat64(val)
		rhs, okR := toFloat64(g.Value)
		if !okL || !okR {
			return false, nil
		}
		switch op {
		case "lt":
			return lhs < rhs, nil
		case "lte":
			return lhs <= rhs, nil
		case "gt":
			return lhs > rhs, nil
		case "gte":
			return lhs >= rhs, nil
		}
	default:
		return false, fmt.Errorf("%w: unsupported operator %q", ErrInvalidGuard, g.Op)
	}
	return false, nil
}

func resolvePath(expr string, outputs map[string]any) (any, bool) {
	s := strings.TrimSpace(expr)
	if !strings.HasPrefix(s, "$") {
		return nil, false
	}
	s = s[1:]
	if s == "" {
		return nil, false
	}

	segs, ok := splitPathTokens(s)
	if !ok || len(segs) == 0 {
		return nil, false
	}

	cur, found := outputs[segs[0]]
	if !found {
		return nil, false
	}
	for _, seg := range segs[1:] {
		if cur == nil {
			return nil, false
		}
		switch typed := cur.(type) {
		case map[string]any:
			next, exists := typed[seg]
			if !exists {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(typed) {
				return nil, false
			}
			cur = typed[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

// splitPathTokens parses "step1.items[0].field" or "step1.items.0.field" into tokens.
func splitPathTokens(s string) ([]string, bool) {
	var tokens []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch ch {
		case '.':
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
		case '[':
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
			end := strings.IndexByte(s[i+1:], ']')
			if end < 0 {
				return nil, false
			}
			idxTok := strings.TrimSpace(s[i+1 : i+1+end])
			idxTok = strings.Trim(idxTok, `"'`)
			if idxTok == "" {
				return nil, false
			}
			tokens = append(tokens, idxTok)
			i += end + 1
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens, len(tokens) > 0
}

func normalizeForLookup(v any) any {
	if v == nil {
		return nil
	}
	switch v.(type) {
	case map[string]any, []any, string, bool, float64, int, int64:
		return v
	}
	raw, err := fastjson.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := fastjson.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}

func valuesEqual(a, b any) bool {
	fa, okA := toFloat64(a)
	fb, okB := toFloat64(b)
	if okA && okB {
		return fa == fb
	}
	return reflect.DeepEqual(a, b)
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}
