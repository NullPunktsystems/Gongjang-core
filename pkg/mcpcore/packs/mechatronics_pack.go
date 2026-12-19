package packs

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
)

// RegisterMechatronics registers generic structural fastener, bolt-circle
// pattern, and open-data mechatronics catalog tools wired directly to
// Gongjang-core/pkg/mechatronics.
func RegisterMechatronics(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "mechatronics_fastener_lookup"),
		Description: "Look up an ISO/metric fastener specification by standard ID (e.g. M3, M6, M8, M10) or list all built-in fastener standards.",
		InputSchema: schema.Object().
			String("standard_id", "Optional fastener standard ID (e.g. M6). Omit to list all standards.").
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		stdID, err := args.String("standard_id", "")
		if err != nil {
			return nil, err
		}
		stdID = strings.TrimSpace(stdID)
		if stdID == "" {
			list := mechatronics.ListFastenerSpecs()
			return map[string]any{
				"count":     len(list),
				"fasteners": list,
			}, nil
		}
		spec, ok := mechatronics.LookupFastener(stdID)
		if !ok {
			return nil, fmt.Errorf("unknown fastener standard %q", stdID)
		}
		return map[string]any{
			"standard_id": stdID,
			"fastener":    spec,
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "mechatronics_bolt_circle"),
		Description: "Generate a deterministic bolt-circle fastener pattern and aggregate fastener BOM for a structural flange or bulkhead.",
		InputSchema: schema.Object().
			String("id", "Pattern ID prefix (default bolt_circle)").
			String("standard_id", "Fastener standard ID (default M6)").
			String("parent_id", "Parent frame or component ID (default primary_frame)").
			Number("radius_m", "Bolt circle radius in meters (default 0.25)").
			Number("length_mm", "Fastener grip/shank length in millimeters (default 20)").
			Integer("count", "Number of fasteners in [1..64] (default 8)").
			Number("x_m", "Center X in meters (default 0)").
			Number("y_m", "Center Y in meters (default 0)").
			Number("z_m", "Center Z in meters (default 0)").
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		id, err := args.String("id", "bolt_circle")
		if err != nil {
			return nil, err
		}
		stdID, err := args.String("standard_id", "M6")
		if err != nil {
			return nil, err
		}
		if _, ok := mechatronics.LookupFastener(stdID); !ok {
			return nil, fmt.Errorf("unknown fastener standard %q", stdID)
		}
		parentID, err := args.String("parent_id", "primary_frame")
		if err != nil {
			return nil, err
		}
		radiusM, err := args.Float("radius_m", 0.25)
		if err != nil {
			return nil, err
		}
		lengthMM, err := args.Float("length_mm", 20.0)
		if err != nil {
			return nil, err
		}
		count, err := args.Int("count", 8)
		if err != nil {
			return nil, err
		}
		if count < 1 || count > 64 {
			return nil, fmt.Errorf("fastener count %d outside [1..64]", count)
		}
		cx, err := args.Float("x_m", 0.0)
		if err != nil {
			return nil, err
		}
		cy, err := args.Float("y_m", 0.0)
		if err != nil {
			return nil, err
		}
		cz, err := args.Float("z_m", 0.0)
		if err != nil {
			return nil, err
		}
		for _, v := range []float64{radiusM, lengthMM, cx, cy, cz} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("non-finite numeric parameter in bolt circle request")
			}
		}
		if radiusM <= 0 || lengthMM <= 0 {
			return nil, fmt.Errorf("radius_m and length_mm must be positive")
		}

		bolts := mechatronics.BoltCirclePattern(
			id,
			stdID,
			parentID,
			math3d.Vec3{X: cx, Y: cy, Z: cz},
			math3d.Vec3{X: 1, Y: 0, Z: 0},
			radiusM,
			lengthMM,
			count,
			0.0,
		)
		bom := mechatronics.BuildFastenerBOM(bolts)
		return map[string]any{
			"count":     len(bolts),
			"fasteners": bolts,
			"bom":       bom,
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	return nil
}
