package userplugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const benchScriptSrc = `
hook on_drc:
  set_prop checked_by bench-script
  compute_metric total_mass model.mass_kg * args.factor
  compute_metric margin model.limit_kg - metric.total_mass
  if metric.margin < 0 then emit_warning MASS_OVER Limit exceeded
  append_bom fastener 4 titanium
  log drc pass complete
`

func BenchmarkScriptRuntimeRun(b *testing.B) {
	sr := DefaultScriptRuntime()
	hctx := HookContext{
		AppID:     "aperture",
		PluginID:  "bench-script",
		Hook:      "on_drc",
		ModelJSON: json.RawMessage(`{"mass_kg":42.5,"limit_kg":50.0}`),
		Args:      map[string]any{"factor": 1.15},
		Params:    map[string]any{"strict": true},
	}

	b.ReportAllocs()
	b.ResetTimer()
	var last *HookResult
	for b.Loop() {
		res, err := sr.Run(benchScriptSrc, hctx)
		if err != nil {
			b.Fatalf("ScriptRuntime.Run: %v", err)
		}
		last = res
	}
	if last == nil || !last.OK {
		b.Fatalf("unexpected result: %+v", last)
	}
}

func setupBenchPluginWithHooks(b *testing.B, root, id string, runtime RuntimeKind, priority int, params []ParamSpec) {
	b.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		b.Fatalf("mkdir %s: %v", dir, err)
	}

	var entryName, entryBody string
	if runtime == RuntimeJSONPack {
		entryName = "main.json"
		entryBody = `{"hooks":{"on_drc":{"props":{"checked_by":"` + id + `"},"metrics":{"score":98.5},"logs":["json-pack ok"]}}}` + "\n"
	} else {
		entryName = "hook.npscript"
		entryBody = benchScriptSrc
	}
	entryPath := filepath.Join(dir, entryName)
	if err := os.WriteFile(entryPath, []byte(entryBody), 0o600); err != nil {
		b.Fatalf("write entrypoint %s: %v", entryPath, err)
	}
	digest, err := ComputeFileSHA256(entryPath)
	if err != nil {
		b.Fatalf("sha256 %s: %v", entryPath, err)
	}

	man := Manifest{
		SchemaVersion: 1,
		ID:            id,
		Name:          id,
		Version:       "1.0.0",
		Apps:          []string{"aperture"},
		Runtime:       runtime,
		Entrypoint:    entryName,
		SHA256:        digest,
		Permissions:   []Permission{PermReadModel, PermRegisterCommands, PermRegisterRule},
		Commands:      []CommandContrib{{ID: "run_drc", Title: "Run DRC", Hook: "on_drc"}},
		Hooks:         []HookSpec{{Event: EventOnDRC, Command: "run_drc", Priority: priority}},
		Params:        params,
	}
	raw, err := json.Marshal(man)
	if err != nil {
		b.Fatalf("marshal manifest %s: %v", id, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), raw, 0o600); err != nil {
		b.Fatalf("write manifest %s: %v", id, err)
	}
}

func BenchmarkManagerDispatchHook(b *testing.B) {
	root := b.TempDir()
	setupBenchPluginWithHooks(b, root, "hook-alpha", RuntimeScript, 10, nil)
	setupBenchPluginWithHooks(b, root, "hook-beta", RuntimeJSONPack, 20, nil)
	setupBenchPluginWithHooks(b, root, "hook-gamma", RuntimeScript, 30, nil)

	mgr := NewManager(ManagerConfig{
		AppID:     "aperture",
		Roots:     []string{root},
		StateFile: "-",
		MaxSteps:  1000,
	})
	if err := mgr.Discover(); err != nil {
		b.Fatalf("Discover: %v", err)
	}

	ctx := context.Background()
	payload := json.RawMessage(`{"mass_kg":42.5,"limit_kg":50.0}`)

	b.ReportAllocs()
	b.ResetTimer()
	var total int
	for b.Loop() {
		results, err := mgr.DispatchHook(ctx, EventOnDRC, payload)
		if err != nil {
			b.Fatalf("DispatchHook: %v", err)
		}
		total += len(results)
	}
	if total == 0 {
		b.Fatal("expected non-empty hook results")
	}
}

func BenchmarkManagerGetParams(b *testing.B) {
	root := b.TempDir()
	minVal, maxVal := 0.1, 10.0
	params := []ParamSpec{
		{Key: "factor", Label: "Safety Factor", Type: ParamNumber, Default: 1.25, Min: &minVal, Max: &maxVal},
		{Key: "strict", Label: "Strict Mode", Type: ParamBool, Default: true},
		{Key: "label", Label: "Report Label", Type: ParamString, Default: "baseline"},
		{Key: "mode", Label: "Mode", Type: ParamEnum, Default: "fast", Options: []string{"fast", "full"}},
	}
	setupBenchPluginWithHooks(b, root, "params-demo", RuntimeJSONPack, 10, params)

	mgr := NewManager(ManagerConfig{
		AppID:     "aperture",
		Roots:     []string{root},
		StateFile: "-",
	})
	if err := mgr.Discover(); err != nil {
		b.Fatalf("Discover: %v", err)
	}
	if err := mgr.SetParam("params-demo", "factor", 2.5); err != nil {
		b.Fatalf("SetParam factor: %v", err)
	}
	if err := mgr.SetParam("params-demo", "mode", "full"); err != nil {
		b.Fatalf("SetParam mode: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	var last map[string]any
	for b.Loop() {
		got, err := mgr.GetParams("params-demo")
		if err != nil {
			b.Fatalf("GetParams: %v", err)
		}
		last = got
	}
	if last["mode"] != "full" {
		b.Fatalf("unexpected param value: %+v", last)
	}
}
