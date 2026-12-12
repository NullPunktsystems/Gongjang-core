package packs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bench"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
)

type overlayRequest struct {
	Spec         *bench.OverlaySpec        `json:"spec"`
	Measurements bench.BenchMeasurementSet `json:"measurements"`
	Options      *bench.OverlayOptions     `json:"options,omitempty"`
}

// RegisterBench registers iBOM checklist/HTML, lab overlay correlation, and Sigrok tools.
func RegisterBench(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "bench_ibom_checklist"),
		Description: "Build a height- and stage-ordered assembly & rework checklist from an IBOMBoard.",
		InputSchema: schema.Object().
			Any("board", "bench.IBOMBoard descriptor", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[struct {
			Board *bench.IBOMBoard `json:"board"`
		}](raw)
		if err != nil {
			return nil, err
		}
		if req.Board == nil {
			return nil, schema.InvalidParam("board is required")
		}
		cl, err := bench.BuildAssemblyChecklist(req.Board)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("build checklist failed: %v", err))
		}
		return cl, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "bench_ibom_html"),
		Description: "Generate a self-contained offline interactive BOM HTML5/SVG assembly guide.",
		InputSchema: schema.Object().
			Any("board", "bench.IBOMBoard descriptor", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[struct {
			Board *bench.IBOMBoard `json:"board"`
		}](raw)
		if err != nil {
			return nil, err
		}
		if req.Board == nil {
			return nil, schema.InvalidParam("board is required")
		}
		htmlDoc, err := bench.ExportInteractiveBOMHTML(req.Board)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("export ibom html failed: %v", err))
		}
		return map[string]any{
			"board_id": req.Board.ID,
			"bytes":    len(htmlDoc),
			"html":     htmlDoc,
		}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "bench_overlay"),
		Description: "Correlate live lab voltage, GPIO, and IR thermal camera readings against expected rail specs.",
		InputSchema: schema.Object().
			Any("spec", "bench.OverlaySpec hardware layout descriptor", schema.IsRequired()).
			Any("measurements", "bench.BenchMeasurementSet live readings", schema.IsRequired()).
			Any("options", "Optional bench.OverlayOptions alert thresholds").
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := schema.Decode[overlayRequest](raw)
		if err != nil {
			return nil, err
		}
		if req.Spec == nil {
			return nil, schema.InvalidParam("spec is required")
		}
		opts := bench.DefaultOverlayOptions()
		if req.Options != nil {
			opts = *req.Options
		}
		ov, err := bench.ComputeOverlay(req.Spec, nil, req.Measurements, opts)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("compute overlay failed: %v", err))
		}
		return ov, nil
	}); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "bench_sigrok_decode"),
		Description: "Decode a base64-encoded Sigrok .sr logic capture archive and compute channel frequency/duty-cycle/PWM stats.",
		InputSchema: schema.Object().
			String("archive_base64", "Base64-encoded .sr zip archive bytes", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		b64, err := args.RequireString("archive_base64")
		if err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("invalid base64 archive: %v", err))
		}
		capRes, err := bench.ParseSigrokBytes(data)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("parse sigrok archive: %v", err))
		}
		return capRes, nil
	})
}
