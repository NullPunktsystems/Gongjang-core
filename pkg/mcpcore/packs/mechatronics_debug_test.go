package packs

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
)

func TestMechatronicsAndDiagnosticsPacks(t *testing.T) {
	t.Parallel()

	srv := mcpcore.NewServer(mcpcore.ServerConfig{Name: "test-mech-diag"})
	if err := RegisterMechatronics(srv, PackConfig{}); err != nil {
		t.Fatalf("RegisterMechatronics: %v", err)
	}
	if err := RegisterDiagnostics(srv, PackConfig{}); err != nil {
		t.Fatalf("RegisterDiagnostics: %v", err)
	}

	// Fastener lookup.
	res, isErr := callToolJSON(t, srv, "mechatronics_fastener_lookup", map[string]any{"standard_id": "M6"})
	if isErr || res["standard_id"] != "M6" {
		t.Fatalf("fastener lookup failed: isErr=%v res=%+v", isErr, res)
	}

	// Bolt circle generation + BOM.
	bc, isErr := callToolJSON(t, srv, "mechatronics_bolt_circle", map[string]any{
		"id":          "flange_a",
		"standard_id": "M6",
		"count":       6,
		"radius_m":    0.2,
		"length_mm":   20,
	})
	if isErr || bc["count"] != float64(6) {
		t.Fatalf("bolt circle failed: isErr=%v res=%+v", isErr, bc)
	}

	// Invalid count must return error.
	if _, isErr := callToolJSON(t, srv, "mechatronics_bolt_circle", map[string]any{"count": 999}); !isErr {
		t.Fatal("expected error for out-of-range bolt count")
	}

	// Runtime diagnostics.
	diag, isErr := callToolJSON(t, srv, "runtime_diagnostics", map[string]any{"include_runtime": true})
	if isErr || diag["status"] != "ok" || diag["runtime"] == nil {
		t.Fatalf("runtime_diagnostics failed: isErr=%v res=%+v", isErr, diag)
	}

	if h := PayloadSHA256([]byte("nullpunkt")); len(h) != 64 {
		t.Fatalf("PayloadSHA256 len = %d, want 64", len(h))
	}
}
