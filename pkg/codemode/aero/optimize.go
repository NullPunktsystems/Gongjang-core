package aero

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode"
	"github.com/NullPunktsystems/Gongjang-core/pkg/neural"
)

// GradOptConfig configures projected gradient optimization of continuous arguments
// using AeroModel.PredictInto and AeroModel.ScalarGrad.
type GradOptConfig struct {
	TaskID     string
	InitX      []float64
	OptIndices []int
	ObjWeights []float64
	Maximize   bool
	Steps      int
	StepSize   float64
	Min        []float64
	Max        []float64
	VerifyTool string
	ArgNames   []string
	CallOpts   codemode.CallOptions
}

// GradOptResult holds the optimized argument vector, surrogate objective progress,
// and optional single-call registry verification output.
type GradOptResult struct {
	BestX      []float64
	BestPred   neural.ResNetPrediction
	InitialObj float64
	FinalObj   float64
	StepsRun   int
	Verified   bool
	VerifyOut  any
	DurationUS float64
}

// OptimizeArgsWithGrad runs projected gradient ascent/descent on continuous tool
// arguments using AeroModel.PredictInto and ScalarGrad, clamping to Min/Max and
// VerifyTool's InputSchema bounds, and optionally verifying with one reg.Call.
func OptimizeArgsWithGrad(ctx context.Context, reg *codemode.Registry, model *neural.AeroModel, cfg GradOptConfig) (*GradOptResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if model == nil {
		return nil, errors.New("codemode/aero: nil aero model")
	}
	spec, ok := model.TaskSpec(cfg.TaskID)
	if !ok {
		return nil, fmt.Errorf("%w: %s", neural.ErrAeroUnknownTask, cfg.TaskID)
	}
	inDim := len(spec.InputNames)
	if len(cfg.InitX) != inDim {
		return nil, fmt.Errorf("codemode/aero: init_x length %d != task %q inDim %d", len(cfg.InitX), cfg.TaskID, inDim)
	}
	if len(cfg.ObjWeights) == 0 {
		return nil, errors.New("codemode/aero: obj_weights must be non-empty")
	}

	steps := cfg.Steps
	if steps <= 0 {
		steps = 20
	}
	stepSize := cfg.StepSize
	if stepSize <= 0 || !isFinite(stepSize) {
		stepSize = 0.05
	}

	optIdx := cfg.OptIndices
	if len(optIdx) == 0 {
		optIdx = make([]int, inDim)
		for i := range optIdx {
			optIdx[i] = i
		}
	}

	lo := make([]float64, inDim)
	hi := make([]float64, inDim)
	hasLo := make([]bool, inDim)
	hasHi := make([]bool, inDim)
	for i := 0; i < inDim; i++ {
		if i < len(cfg.Min) && isFinite(cfg.Min[i]) {
			lo[i] = cfg.Min[i]
			hasLo[i] = true
		}
		if i < len(cfg.Max) && isFinite(cfg.Max[i]) {
			hi[i] = cfg.Max[i]
			hasHi[i] = true
		}
	}

	var verifyDef codemode.ToolDef
	hasVerifyDef := false
	if cfg.VerifyTool != "" && reg != nil {
		if def, found := reg.Get(cfg.VerifyTool); found {
			verifyDef = def
			hasVerifyDef = true
			if props, ok := def.InputSchema["properties"].(map[string]any); ok {
				for i, name := range cfg.ArgNames {
					if i >= inDim || name == "" {
						continue
					}
					if ps, ok := props[name].(map[string]any); ok {
						if v, ok := schemaFloat(ps["minimum"]); ok && (!hasLo[i] || v > lo[i]) {
							lo[i] = v
							hasLo[i] = true
						}
						if v, ok := schemaFloat(ps["maximum"]); ok && (!hasHi[i] || v < hi[i]) {
							hi[i] = v
							hasHi[i] = true
						}
					}
				}
			}
		}
	}

	x := make([]float64, inDim)
	copy(x, cfg.InitX)
	projectBounds(x, lo, hasLo, hi, hasHi)

	start := time.Now()
	var initPred neural.ResNetPrediction
	if err := model.PredictInto(cfg.TaskID, x, &initPred); err != nil {
		return nil, err
	}
	initObj := dotObjective(initPred.Mean, cfg.ObjWeights)

	bestX := make([]float64, inDim)
	copy(bestX, x)
	bestPred := initPred
	bestObj := initObj

	sign := -1.0
	if cfg.Maximize {
		sign = 1.0
	}

	stepsRun := 0
	for s := 0; s < steps; s++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pred, gradX, err := model.ScalarGrad(cfg.TaskID, x, cfg.ObjWeights)
		if err != nil {
			return nil, err
		}
		obj := dotObjective(pred.Mean, cfg.ObjWeights)
		if isBetter(obj, bestObj, cfg.Maximize) {
			bestObj = obj
			bestPred = pred
			copy(bestX, x)
		}

		// Normalize gradient norm over optimized indices for stable step sizing.
		gNormSq := 0.0
		for _, idx := range optIdx {
			if idx >= 0 && idx < inDim && isFinite(gradX[idx]) {
				gNormSq += gradX[idx] * gradX[idx]
			}
		}
		if gNormSq <= 1e-24 {
			stepsRun = s + 1
			break
		}
		invNorm := 1.0 / math.Sqrt(gNormSq)
		for _, idx := range optIdx {
			if idx >= 0 && idx < inDim && isFinite(gradX[idx]) {
				x[idx] += sign * stepSize * gradX[idx] * invNorm
			}
		}
		projectBounds(x, lo, hasLo, hi, hasHi)
		stepsRun = s + 1
	}

	var finalPred neural.ResNetPrediction
	if err := model.PredictInto(cfg.TaskID, x, &finalPred); err != nil {
		return nil, err
	}
	finalObj := dotObjective(finalPred.Mean, cfg.ObjWeights)
	if isBetter(finalObj, bestObj, cfg.Maximize) {
		bestObj = finalObj
		bestPred = finalPred
		copy(bestX, x)
	}

	res := &GradOptResult{
		BestX:      bestX,
		BestPred:   bestPred,
		InitialObj: initObj,
		FinalObj:   bestObj,
		StepsRun:   stepsRun,
	}

	if cfg.VerifyTool != "" && reg != nil {
		argNames := cfg.ArgNames
		if len(argNames) == 0 {
			argNames = spec.InputNames
		}
		var schema map[string]any
		if hasVerifyDef {
			schema = verifyDef.InputSchema
		}
		rawArgs, err := EncodeArgs(neural.AeroPolicyToolSpec{
			ToolName: cfg.VerifyTool,
			ArgNames: argNames,
			ArgMin:   cfg.Min,
			ArgMax:   cfg.Max,
		}, schema, bestX)
		if err != nil {
			res.DurationUS = elapsedUS(start)
			return res, err
		}
		out, err := reg.Call(ctx, cfg.CallOpts, cfg.VerifyTool, rawArgs)
		if err != nil {
			res.DurationUS = elapsedUS(start)
			return res, err
		}
		res.Verified = true
		res.VerifyOut = out
	}

	res.DurationUS = elapsedUS(start)
	return res, nil
}

func projectBounds(x, lo []float64, hasLo []bool, hi []float64, hasHi []bool) {
	for i := range x {
		if !isFinite(x[i]) {
			x[i] = 0
		}
		if hasLo[i] && x[i] < lo[i] {
			x[i] = lo[i]
		}
		if hasHi[i] && x[i] > hi[i] {
			x[i] = hi[i]
		}
	}
}

func dotObjective(mean, weights []float64) float64 {
	sum := 0.0
	for i := 0; i < len(mean) && i < len(weights); i++ {
		sum += mean[i] * weights[i]
	}
	return sum
}

func isBetter(cand, cur float64, maximize bool) bool {
	if maximize {
		return cand > cur
	}
	return cand < cur
}
