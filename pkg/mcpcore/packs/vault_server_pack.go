package packs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vault"
)

// RegisterVaultServer registers zero-knowledge vault crypto and remote server health tools.
func RegisterVaultServer(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "vault_inspect"),
		Description: "Check whether a base64-encoded payload carries the Gongjang Core v1 encrypted vault magic header.",
		InputSchema: schema.Object().
			String("data_base64", "Base64-encoded bytes to inspect", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		b64, err := args.RequireString("data_base64")
		if err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("invalid base64: %v", err))
		}
		return map[string]any{
			"bytes":     len(data),
			"encrypted": vault.IsEncrypted(data),
		}, nil
	}, mcpcore.Cacheable()); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "vault_seal"),
		Description: "Encrypt a base64-encoded plaintext payload into a padded AES-256-GCM Gongjang Core vault blob.",
		InputSchema: schema.Object().
			String("plaintext_base64", "Base64-encoded plaintext bytes", schema.IsRequired()).
			String("password", "Encryption passphrase", schema.IsRequired()).
			Integer("iterations", "PBKDF2 iterations (0 uses default 600,000)", schema.Default(0)).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		b64, err := args.RequireString("plaintext_base64")
		if err != nil {
			return nil, err
		}
		pw, err := args.RequireString("password")
		if err != nil {
			return nil, err
		}
		iters, err := args.Int("iterations", 0)
		if err != nil {
			return nil, err
		}
		if iters < 0 {
			return nil, schema.InvalidParam("iterations must be >= 0")
		}
		plain, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("invalid plaintext_base64: %v", err))
		}
		blob, err := vault.SealBytes(plain, pw, uint32(iters))
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("vault seal failed: %v", err))
		}
		return map[string]any{
			"blob_bytes":  len(blob),
			"blob_base64": base64.StdEncoding.EncodeToString(blob),
		}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "vault_open"),
		Description: "Authenticate and decrypt a base64-encoded Gongjang Core vault blob.",
		InputSchema: schema.Object().
			String("blob_base64", "Base64-encoded encrypted vault blob", schema.IsRequired()).
			String("password", "Decryption passphrase", schema.IsRequired()).
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		b64, err := args.RequireString("blob_base64")
		if err != nil {
			return nil, err
		}
		pw, err := args.RequireString("password")
		if err != nil {
			return nil, err
		}
		blob, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("invalid blob_base64: %v", err))
		}
		plain, err := vault.OpenBytes(blob, pw)
		if err != nil {
			return nil, schema.InvalidParam(fmt.Sprintf("vault open failed: %v", err))
		}
		return map[string]any{
			"plaintext_bytes":  len(plain),
			"plaintext_base64": base64.StdEncoding.EncodeToString(plain),
		}, nil
	}); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "server_health"),
		Description: "Query health status of the configured Gongjang Core sync/compute server.",
		InputSchema: schema.Object().Build(),
	}, func(ctx context.Context, _ json.RawMessage) (any, error) {
		if cfg.ServerClient == nil {
			return nil, schema.BackendUnavailable("no server client configured")
		}
		health, err := cfg.ServerClient.Health(ctx)
		if err != nil {
			return nil, schema.BackendUnavailable(fmt.Sprintf("server health check failed: %v", err))
		}
		return map[string]any{
			"base_url": cfg.ServerClient.BaseURL(),
			"health":   health,
		}, nil
	})
}
