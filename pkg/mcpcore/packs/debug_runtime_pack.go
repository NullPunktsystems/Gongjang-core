package packs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"runtime"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
)

// CollectRuntimeStats returns a domain-agnostic snapshot of Go process memory,
// CPU count, and goroutine diagnostics for MCP health/debug tools.
func CollectRuntimeStats() map[string]any {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return map[string]any{
		"go_version":    runtime.Version(),
		"goos":          runtime.GOOS,
		"goarch":        runtime.GOARCH,
		"num_cpu":       runtime.NumCPU(),
		"num_goroutine": runtime.NumGoroutine(),
		"alloc_mb":      float64(ms.Alloc) / (1024.0 * 1024.0),
		"sys_mb":        float64(ms.Sys) / (1024.0 * 1024.0),
		"num_gc":        ms.NumGC,
	}
}

// PayloadSHA256 returns the lowercase hex SHA-256 digest of data.
func PayloadSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// RegisterDiagnostics registers generic process runtime diagnostics and
// deterministic payload hashing tools.
func RegisterDiagnostics(srv *mcpcore.Server, cfg PackConfig) error {
	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        ToolName(cfg.Prefix, "runtime_diagnostics"),
		Description: "Return Go runtime memory, CPU, GC, and goroutine diagnostics for the active MCP process.",
		InputSchema: schema.Object().
			Boolean("include_runtime", "Include Go MemStats and goroutine counts (default true)").
			Build(),
	}, func(_ context.Context, raw json.RawMessage) (any, error) {
		args, err := schema.ParseArgs(raw)
		if err != nil {
			return nil, err
		}
		includeRuntime, err := args.Bool("include_runtime", true)
		if err != nil {
			return nil, err
		}
		out := map[string]any{
			"status": "ok",
		}
		if includeRuntime {
			out["runtime"] = CollectRuntimeStats()
		}
		return out, nil
	}); err != nil {
		return err
	}

	return nil
}
