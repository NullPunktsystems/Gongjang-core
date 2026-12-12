package packs

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/reliability"
)

type mtbfRequest struct {
	System  *reliability.SystemSpec  `json:"system"`
	Options *reliability.MTBFOptions `json:"options,omitempty"`
}

type fmeaRequest struct {
	System *reliability.SystemSpec `json:"system"`
	Fault  *reliability.FaultSpec  `json:"fault,omitempty"`
}

type costRequest struct {
	Spec     *reliability.CostSpec   `json:"spec"`
	Quantity int                     `json:"quantity"`
	Options  *reliability.FabOptions `json:"options,omitempty"`
}

// RegisterReliability registers MIL-HDBK-217F MTBF, Weibull, FMEA, and costing tools.
func RegisterReliability(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "reliability_mtbf"),
		Description: "Compute MIL-HDBK-217F / Telcordia SR-332 system MTBF, FIT breakdown, Arrhenius capacitor lifetimes, and derating violations.",
		InputSchema: schema.Object().
			Any("system", "reliability.SystemSpec assembly definition", schema.IsRequired()).
			Any("options", "Optional reliability.MTBFOptions (environment, ambient_c, quality_factor)").
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[mtbfRequest](raw)
		if err != nil {
			return nil, err
		}
		if req.System == nil {
			return nil, schema.InvalidParam("system is required")
		}
		opts := reliability.DefaultMTBFOptions()
		if req.Options != nil {
			opts = *req.Options
		}
		rep, err := reliability.AnalyzeMTBF(req.System, nil, opts)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("analyze mtbf failed: %v", err))
		}
		return rep, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "reliability_weibull"),
		Description: "Evaluate 2-parameter Weibull survival probability R(t) and mean time to failure (MTTF).",
		InputSchema: schema.Object().
			Number("hours", "Mission duration in hours", schema.IsRequired(), schema.Min(0)).
			Number("beta", "Weibull shape parameter (>0)", schema.IsRequired(), schema.Min(0.01)).
			Number("eta_hours", "Weibull characteristic life eta in hours (>0)", schema.IsRequired(), schema.Min(0.01)).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		hours, err := args.RequireFloat("hours")
		if err != nil {
			return nil, err
		}
		beta, err := args.RequireFloat("beta")
		if err != nil {
			return nil, err
		}
		eta, err := args.RequireFloat("eta_hours")
		if err != nil {
			return nil, err
		}
		if hours < 0 || beta <= 0 || eta <= 0 {
			return nil, schema.InvalidParam("hours must be >= 0 and beta, eta_hours must be > 0")
		}
		surv := reliability.WeibullSurvival(hours, beta, eta)
		return map[string]any{
			"hours":           hours,
			"beta":            beta,
			"eta_hours":       eta,
			"survival_prob":   surv,
			"failure_prob":    1.0 - surv,
			"mean_life_hours": reliability.WeibullMeanLife(beta, eta),
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "reliability_fmea"),
		Description: "Run single fault injection (when fault is provided) or full automated system FMEA risk matrix.",
		InputSchema: schema.Object().
			Any("system", "reliability.SystemSpec assembly definition", schema.IsRequired()).
			Any("fault", "Optional reliability.FaultSpec for single-fault injection").
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[fmeaRequest](raw)
		if err != nil {
			return nil, err
		}
		if req.System == nil {
			return nil, schema.InvalidParam("system is required")
		}
		if req.Fault != nil {
			res, err := reliability.InjectFault(req.System, *req.Fault)
			if err != nil {
				return nil, schema.InvalidParam(fmt.Sprintf("inject fault failed: %v", err))
			}
			return res, nil
		}
		rep, err := reliability.RunSystemFMEA(req.System)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("system fmea failed: %v", err))
		}
		return rep, nil
	}); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "reliability_cost"),
		Description: "Estimate offline bare-board/substrate fabrication, assembly, BOM pricing, and supply-chain risk.",
		InputSchema: schema.Object().
			Any("spec", "reliability.CostSpec manufacturing input", schema.IsRequired()).
			Integer("quantity", "Production batch quantity (>= 1)", schema.IsRequired(), schema.Min(1)).
			Any("options", "Optional reliability.FabOptions").
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[costRequest](raw)
		if err != nil {
			return nil, err
		}
		if req.Spec == nil {
			return nil, schema.InvalidParam("spec is required")
		}
		opts := reliability.DefaultFabOptions()
		if req.Options != nil {
			opts = *req.Options
		}
		est, err := reliability.EstimateManufacturingCost(req.Spec, req.Quantity, opts)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("cost estimate failed: %v", err))
		}
		return est, nil
	})
}
