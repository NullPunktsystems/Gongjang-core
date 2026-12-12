package packs

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mdao"
	"github.com/NullPunktsystems/Gongjang-core/pkg/topology"
)

type rbfRequest struct {
	TrainX [][]float64 `json:"train_x"`
	TrainY []float64   `json:"train_y"`
	QueryX [][]float64 `json:"query_x"`
	Kernel string      `json:"kernel,omitempty"`
	Reg    float64     `json:"reg,omitempty"`
}

// RegisterMDAOTopology registers DOE sampling, RBF surrogate fitting, and SIMP topology tools.
func RegisterMDAOTopology(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "mdao_doe_sample"),
		Description: "Generate deterministic Latin Hypercube (LHS) or Sobol quasi-random Design-of-Experiments samples in [0,1]^dim.",
		InputSchema: schema.Object().
			String("method", "Sampling method: lhs or sobol", schema.Default("lhs"), schema.Enum("lhs", "sobol")).
			Integer("samples", "Number of sample points (1..4096)", schema.IsRequired(), schema.Min(1), schema.Max(4096)).
			Integer("dim", "Design space dimensionality (1..32)", schema.IsRequired(), schema.Min(1), schema.Max(32)).
			Integer("seed", "PRNG seed for LHS", schema.Default(42)).
			Integer("maximin_iters", "Maximin refinement iterations for LHS", schema.Default(50), schema.Min(0), schema.Max(5000)).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		method, err := args.EnumString("method", "lhs", "lhs", "sobol")
		if err != nil {
			return nil, err
		}
		n, err := args.IntRange("samples", 0, 1, 4096)
		if err != nil {
			return nil, err
		}
		dim, err := args.IntRange("dim", 0, 1, 32)
		if err != nil {
			return nil, err
		}
		seed, err := args.Int("seed", 42)
		if err != nil {
			return nil, err
		}
		iters, err := args.IntRange("maximin_iters", 50, 0, 5000)
		if err != nil {
			return nil, err
		}
		var pts [][]float64
		if method == "sobol" {
			pts = mdao.SobolSequence(n, dim)
		} else {
			pts = mdao.LatinHypercube(n, dim, uint64(max(seed, 0)), iters)
		}
		return map[string]any{
			"method":  method,
			"samples": len(pts),
			"dim":     dim,
			"points":  pts,
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "mdao_rbf_fit_predict"),
		Description: "Fit an augmented polyharmonic RBF surrogate to (train_x, train_y) and evaluate predictions at query_x.",
		InputSchema: schema.Object().
			Any("train_x", "2D array of training points in [0,1]^D", schema.IsRequired()).
			Array("train_y", "Training target scalar values", schema.NumberItems(), schema.IsRequired()).
			Any("query_x", "2D array of query points to evaluate", schema.IsRequired()).
			String("kernel", "RBF kernel: cubic, thin_plate, or multiquadric", schema.Default("cubic"), schema.Enum("cubic", "thin_plate", "multiquadric")).
			Number("reg", "Diagonal regularization (>= 0)", schema.Default(1e-8)).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[rbfRequest](raw)
		if err != nil {
			return nil, err
		}
		if len(req.TrainX) == 0 || len(req.TrainY) != len(req.TrainX) {
			return nil, schema.InvalidParam("train_x and train_y must be non-empty and equal length")
		}
		dim := len(req.TrainX[0])
		if dim == 0 {
			return nil, schema.InvalidParam("train_x points must have dim >= 1")
		}
		for i, q := range req.QueryX {
			if len(q) != dim {
				return nil, schema.InvalidParam(fmt.Sprintf("query_x[%d] dim=%d != train dim=%d", i, len(q), dim))
			}
		}
		var k mdao.RBFKernel
		switch strings.ToLower(strings.TrimSpace(req.Kernel)) {
		case "thin_plate":
			k = mdao.RBFThinPlate
		case "multiquadric":
			k = mdao.RBFMultiquadric
		default:
			k = mdao.RBFCubic
		}
		surr, err := mdao.FitRBF(req.TrainX, req.TrainY, k, req.Reg)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("fit rbf failed: %v", err))
		}
		preds := make([]float64, len(req.QueryX))
		for i, q := range req.QueryX {
			preds[i] = surr.Predict(q)
		}
		return map[string]any{
			"dim":         dim,
			"train_count": len(req.TrainX),
			"predictions": preds,
		}, nil
	}); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "topology_simp_optimize"),
		Description: "Run deterministic 2D Q4 SIMP structural topology optimization and extract CNC lightening-hole cutout contours.",
		InputSchema: schema.Object().
			Any("config", "topology.SIMPConfig parameters (nx, ny, volume_frac, load_case, max_iter, gyroid_infill)").
			Boolean("include_densities", "Include full flat density array in response", schema.Default(false)).
			Build(),
	}, func(ctx context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[struct {
			Config           topology.SIMPConfig `json:"config"`
			IncludeDensities bool                `json:"include_densities,omitempty"`
		}](raw)
		if err != nil {
			return nil, err
		}
		if req.Config.Nx > 120 || req.Config.Ny > 120 {
			return nil, schema.InvalidParam("nx and ny must be <= 120 for interactive MCP runs")
		}
		res, err := topology.RunSIMP(ctx, req.Config)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("run simp failed: %v", err))
		}
		out := map[string]any{
			"nx":                 res.Config.Nx,
			"ny":                 res.Config.Ny,
			"load_case":          res.Config.LoadCase,
			"iterations":         res.Iterations,
			"initial_compliance": res.InitialCompliance,
			"final_compliance":   res.FinalCompliance,
			"volume_fraction":    res.VolumeFraction,
			"mass_reduction_pct": res.MassReductionPct,
			"cutout_count":       len(res.CutoutContours),
			"cutout_contours":    res.CutoutContours,
		}
		if req.IncludeDensities {
			out["densities"] = res.Densities
		}
		return out, nil
	}, mcpcore.Async())
}
