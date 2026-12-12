package packs

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/materials"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
)

// RegisterMaterials registers material catalog lookup and recommendation tools.
func RegisterMaterials(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "materials_list"),
		Description: "List engineering surface and structural materials from the Gongjang-core catalog, optionally filtered by category or RAM class.",
		InputSchema: schema.Object().
			String("category", "Optional category filter (e.g. military_lo, structural_metal, composite, civil_finish)").
			String("ram_class", "Optional RAM class filter (e.g. BROADBAND_LO, NONE)").
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		catFilter, err := args.String("category", "")
		if err != nil {
			return nil, err
		}
		ramFilter, err := args.String("ram_class", "")
		if err != nil {
			return nil, err
		}
		catFilter = strings.ToLower(strings.TrimSpace(catFilter))
		ramFilter = strings.ToLower(strings.TrimSpace(ramFilter))

		all := materials.Catalog()
		out := make([]materials.MaterialSpec, 0, len(all))
		for _, m := range all {
			if catFilter != "" && strings.ToLower(m.Category) != catFilter {
				continue
			}
			if ramFilter != "" && strings.ToLower(m.RAMClass) != ramFilter {
				continue
			}
			out = append(out, m)
		}
		return map[string]any{
			"count":     len(out),
			"materials": out,
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "materials_lookup"),
		Description: "Look up a single material specification by canonical ID.",
		InputSchema: schema.Object().
			String("id", "Canonical material ID (e.g. have_glass_v, al_2024_polished, cfrp_im7_8552)", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		id, err := args.RequireString("id")
		if err != nil {
			return nil, err
		}
		m, ok := materials.Lookup(id)
		if !ok {
			return nil, schema.NotFound(fmt.Sprintf("material %q not found", id))
		}
		return m, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "materials_recommend"),
		Description: "Recommend a default material specification for a component role and vehicle/product classification.",
		InputSchema: schema.Object().
			String("role", "Component role (e.g. fuselage, wing, canopy, radome, aft_deck)", schema.IsRequired()).
			String("classification", "Platform classification (e.g. stealth, fighter, uav, airliner, test)", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		role, err := args.RequireString("role")
		if err != nil {
			return nil, err
		}
		cls, err := args.RequireString("classification")
		if err != nil {
			return nil, err
		}
		return materials.DefaultForComponent(role, cls), nil
	}, mcpcore.Cacheable())
}
