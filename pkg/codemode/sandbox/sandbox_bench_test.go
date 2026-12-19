package sandbox

import (
	"context"
	"fmt"
	"testing"
)

func buildBenchSpec104() map[string]any {
	categories := []string{
		"cad", "aero", "mesh", "structures", "propulsion",
		"controls", "mission", "stealth", "export", "vcs",
	}
	tools := make([]map[string]any, 104)
	for i := range tools {
		cat := categories[i%len(categories)]
		tools[i] = map[string]any{
			"name":        fmt.Sprintf("%s.op_%03d", cat, i),
			"aliases":     []string{fmt.Sprintf("%s_%03d", cat, i)},
			"category":    cat,
			"summary":     fmt.Sprintf("Execute %s operation %d on the active engineering model", cat, i),
			"description": fmt.Sprintf("Detailed engineering specification for %s operation %d with full parameter validation and deterministic outputs.", cat, i),
			"read_only":   i%3 != 0,
			"cli":         fmt.Sprintf("aperture %s op_%03d --id <string> --tol <number>", cat, i),
			"examples":    []string{fmt.Sprintf(`app.call("%s.op_%03d", { id: "wing_01", tol: 1e-4 })`, cat, i)},
			"input_schema": map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{
						"type":        "string",
						"description": "Target component identifier",
					},
					"tol": map[string]any{
						"type":        "number",
						"description": "Solver convergence tolerance",
						"default":     1e-4,
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"fast", "balanced", "high"},
						"description": "Fidelity preset",
					},
					"options": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"dry_run": map[string]any{"type": "boolean"},
							"units":   map[string]any{"type": "string"},
						},
					},
				},
			},
			"output_schema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ok":      map[string]any{"type": "boolean"},
					"summary": map[string]any{"type": "string"},
					"metrics": map[string]any{"type": "object"},
				},
			},
		}
	}
	return map[string]any{
		"binary":     "aperture",
		"tool_count": len(tools),
		"categories": categories,
		"tools":      tools,
	}
}

func BenchmarkCodeMode_SearchAll104(b *testing.B) {
	spec := buildBenchSpec104()
	ctx := context.Background()
	code := `() => tools.filter(t => t.category === "aero" && t.read_only).map(t => ({ name: t.name, cli: t.cli }))`

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := EvalSearch(ctx, spec, code)
		if err != nil {
			b.Fatalf("EvalSearch: %v", err)
		}
		if res == nil || len(res.RawJSON) == 0 {
			b.Fatal("empty result")
		}
	}
}

func BenchmarkCodeMode_SearchAll104_PreparedSpec(b *testing.B) {
	spec, err := NewPreparedSpec(buildBenchSpec104())
	if err != nil {
		b.Fatalf("NewPreparedSpec: %v", err)
	}
	ctx := context.Background()
	code := `() => tools.filter(t => t.category === "aero" && t.read_only).map(t => ({ name: t.name, cli: t.cli }))`

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := EvalSearch(ctx, spec, code)
		if err != nil {
			b.Fatalf("EvalSearch: %v", err)
		}
		if res == nil || len(res.RawJSON) == 0 {
			b.Fatal("empty result")
		}
	}
}
