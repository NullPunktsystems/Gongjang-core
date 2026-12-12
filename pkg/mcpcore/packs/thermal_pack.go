package packs

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/thermal"
)

type thermalSolveRequest struct {
	Spec            *thermal.GridSpec     `json:"spec"`
	Options         *thermal.SolveOptions `json:"options,omitempty"`
	IncludeGrid     bool                  `json:"include_grid,omitempty"`
	IsothermLevelsC []float64             `json:"isotherm_levels_c,omitempty"`
}

// RegisterThermal registers 2D finite-volume thermal PDE solver and isotherm tools.
func RegisterThermal(srv *mcpcore.Server, cfg PackConfig) error {
	solveSchema := schema.Object().
		Any("spec", "thermal.GridSpec plate/board/enclosure thermal model", schema.IsRequired()).
		Any("options", "Optional thermal.SolveOptions (cooling mode, ambient_c, airflow_mps, transient_sec)").
		Boolean("include_grid", "Include full flat GridC temperature array in output", schema.Default(false)).
		Array("isotherm_levels_c", "Optional temperature levels [C] for marching-squares isotherms", schema.NumberItems()).
		Build()

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "thermal_solve"),
		Description: "Solve 2D steady-state or transient conduction/convection/radiation heat transfer on a GridSpec.",
		InputSchema: solveSchema,
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[thermalSolveRequest](raw)
		if err != nil {
			return nil, err
		}
		if req.Spec == nil {
			return nil, schema.InvalidParam("spec is required")
		}
		opts := thermal.DefaultSolveOptions()
		if req.Options != nil {
			opts = *req.Options
		}
		field, err := thermal.Solve(req.Spec, opts)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("thermal solve failed: %v", err))
		}
		var contours []thermal.IsothermContour
		if len(req.IsothermLevelsC) > 0 {
			contours = thermal.ExtractIsotherms(field, req.IsothermLevelsC)
		}
		out := map[string]any{
			"nx":                field.NX,
			"ny":                field.NY,
			"min_c":             field.MinC,
			"mean_c":            field.MeanC,
			"max_c":             field.MaxC,
			"hotspot_x_mm":      field.HotspotXMM,
			"hotspot_y_mm":      field.HotspotYMM,
			"total_power_w":     field.TotalPowerW,
			"trace_joule_w":     field.TraceJouleW,
			"effective_k_wmk":   field.EffectiveKWMK,
			"convection_h_wm2k": field.ConvectionHWM2K,
			"iterations":        field.Iterations,
			"converged":         field.Converged,
			"solve_time_ms":     field.SolveTimeMS,
			"sources":           field.Sources,
			"transient":         field.Transient,
			"recommendations":   field.Recommendations,
		}
		if req.IncludeGrid {
			out["grid_c"] = field.GridC
		}
		if len(contours) > 0 {
			out["isotherms"] = contours
		}
		return out, nil
	}, mcpcore.Async()); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "thermal_isotherms"),
		Description: "Solve a GridSpec thermal field and extract marching-squares isothermal contours.",
		InputSchema: schema.Object().
			Any("spec", "thermal.GridSpec thermal model", schema.IsRequired()).
			Any("options", "Optional thermal.SolveOptions").
			Array("levels_c", "Temperature levels [C] (defaults to 40, 60, 80, 100 C)", schema.NumberItems()).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[struct {
			Spec    *thermal.GridSpec     `json:"spec"`
			Options *thermal.SolveOptions `json:"options,omitempty"`
			LevelsC []float64             `json:"levels_c,omitempty"`
		}](raw)
		if err != nil {
			return nil, err
		}
		if req.Spec == nil {
			return nil, schema.InvalidParam("spec is required")
		}
		opts := thermal.DefaultSolveOptions()
		if req.Options != nil {
			opts = *req.Options
		}
		field, err := thermal.Solve(req.Spec, opts)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("thermal solve failed: %v", err))
		}
		contours := thermal.ExtractIsotherms(field, req.LevelsC)
		return map[string]any{
			"min_c":    field.MinC,
			"max_c":    field.MaxC,
			"contours": contours,
		}, nil
	})
}
