package packs

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
)

// RegisterAppMeshHWVCS registers live cross-app mesh and hardware VCS snapshot/branch tools.
func RegisterAppMeshHWVCS(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "appmesh_status"),
		Description: "Return the local AppMesh node status (app_id, socket_path, is_host).",
		InputSchema: schema.Object().Build(),
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		if cfg.AppMeshNode == nil {
			return nil, schema.BackendUnavailable("appmesh node is not attached")
		}
		return map[string]any{
			"app_id":      cfg.AppMeshNode.AppID(),
			"socket_path": cfg.AppMeshNode.SocketPath(),
			"is_host":     cfg.AppMeshNode.IsHost(),
		}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "appmesh_publish_state"),
		Description: "Broadcast a versioned entity state update across the live AppMesh bus.",
		InputSchema: schema.Object().
			String("entity_type", "Concrete entity type (e.g. avionics_bay, power_budget)", schema.IsRequired()).
			String("entity_id", "Entity identifier", schema.IsRequired()).
			Any("payload", "JSON payload to broadcast", schema.IsRequired()).
			Build(),
	}, func(ctx context.Context, raw json.RawMessage) (any, error) {
		if cfg.AppMeshNode == nil {
			return nil, schema.BackendUnavailable("appmesh node is not attached")
		}
		req, err := schema.Decode[struct {
			EntityType string `json:"entity_type"`
			EntityID   string `json:"entity_id"`
			Payload    any    `json:"payload"`
		}](raw)
		if err != nil {
			return nil, err
		}
		if req.EntityType == "" || req.EntityID == "" {
			return nil, schema.InvalidParam("entity_type and entity_id are required")
		}
		upd, err := cfg.AppMeshNode.PublishState(ctx, req.EntityType, req.EntityID, req.Payload)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("publish state failed: %v", err))
		}
		return upd, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "hwvcs_status"),
		Description: "Return current Hardware VCS HEAD, branches, tags, and schema.",
		InputSchema: schema.Object().Build(),
	}, func(_ context.Context, _ json.RawMessage) (any, error) {
		if cfg.VCSRepo == nil {
			return nil, schema.BackendUnavailable("hwvcs repository is not attached")
		}
		return map[string]any{
			"schema":   cfg.VCSRepo.Schema(),
			"head":     cfg.VCSRepo.Head(),
			"branches": cfg.VCSRepo.Branches(),
			"tags":     cfg.VCSRepo.Tags(),
		}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "hwvcs_commit"),
		Description: "Record a new content-addressed SHA-256 snapshot commit on the current Hardware VCS branch.",
		InputSchema: schema.Object().
			Any("snapshot", "JSON design snapshot payload", schema.IsRequired()).
			String("author", "Commit author", schema.Default("agent")).
			String("message", "Commit message", schema.Default("snapshot")).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		if cfg.VCSRepo == nil {
			return nil, schema.BackendUnavailable("hwvcs repository is not attached")
		}
		req, err := schema.Decode[struct {
			Snapshot json.RawMessage `json:"snapshot"`
			Author   string          `json:"author"`
			Message  string          `json:"message"`
		}](raw)
		if err != nil {
			return nil, err
		}
		if len(req.Snapshot) == 0 {
			return nil, schema.InvalidParam("snapshot is required")
		}
		if req.Author == "" {
			req.Author = "agent"
		}
		c, err := cfg.VCSRepo.Commit(req.Snapshot, req.Author, req.Message)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("hwvcs commit failed: %v", err))
		}
		return c, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "hwvcs_branch"),
		Description: "Create, checkout, or list branches in the Hardware VCS repository.",
		InputSchema: schema.Object().
			String("action", "Branch operation: list, create, or checkout", schema.Default("list"), schema.Enum("list", "create", "checkout")).
			String("name", "Branch name (required for create/checkout)").
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		if cfg.VCSRepo == nil {
			return nil, schema.BackendUnavailable("hwvcs repository is not attached")
		}
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		action, err := args.EnumString("action", "list", "list", "create", "checkout")
		if err != nil {
			return nil, err
		}
		switch action {
		case "list":
			return map[string]any{
				"head":     cfg.VCSRepo.Head(),
				"branches": cfg.VCSRepo.Branches(),
			}, nil
		case "create":
			name, err := args.RequireString("name")
			if err != nil {
				return nil, err
			}
			if err := cfg.VCSRepo.CreateBranch(name); err != nil {
				return nil, schema.InvalidParam(fmt.Sprintf("create branch failed: %v", err))
			}
			return map[string]any{"created": name, "head": cfg.VCSRepo.Head()}, nil
		case "checkout":
			name, err := args.RequireString("name")
			if err != nil {
				return nil, err
			}
			snap, err := cfg.VCSRepo.Checkout(name)
			if err != nil {
				return nil, schema.InvalidParam(fmt.Sprintf("checkout failed: %v", err))
			}
			return map[string]any{
				"head":     cfg.VCSRepo.Head(),
				"snapshot": snap,
			}, nil
		}
		return nil, schema.InvalidParam("unsupported branch action")
	}); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "hwvcs_log"),
		Description: "Return commit history reachable from HEAD, newest first.",
		InputSchema: schema.Object().
			Integer("limit", "Maximum commits to return (0 = all)", schema.Default(20), schema.Min(0), schema.Max(500)).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		if cfg.VCSRepo == nil {
			return nil, schema.BackendUnavailable("hwvcs repository is not attached")
		}
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		limit, err := args.IntRange("limit", 20, 0, 500)
		if err != nil {
			return nil, err
		}
		commits := cfg.VCSRepo.Log(limit)
		return map[string]any{
			"count":   len(commits),
			"commits": commits,
		}, nil
	})
}
