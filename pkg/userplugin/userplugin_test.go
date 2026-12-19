package userplugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUserPluginScaffoldDiscoverAndAll3Runtimes(t *testing.T) {
	root := t.TempDir()

	mgr := NewManager(ManagerConfig{
		AppID:        "aperture",
		Roots:        []string{root},
		AllowExecRPC: true,
		MaxSteps:     500,
	})

	// 1. Scaffold json-pack and script plugins.
	if _, err := mgr.Scaffold(root, ScaffoldSpec{
		ID:      "pack-demo",
		Name:    "Pack Demo",
		Apps:    []string{"aperture"},
		Runtime: RuntimeJSONPack,
	}); err != nil {
		t.Fatalf("Scaffold json-pack: %v", err)
	}
	if _, err := mgr.Scaffold(root, ScaffoldSpec{
		ID:      "script-demo",
		Name:    "Script Demo",
		Apps:    []string{"*"},
		Runtime: RuntimeScript,
	}); err != nil {
		t.Fatalf("Scaffold script: %v", err)
	}
	// Trace-only plugin should be filtered out for app "aperture".
	if _, err := mgr.Scaffold(root, ScaffoldSpec{
		ID:      "trace-only",
		Name:    "Trace Only",
		Apps:    []string{"trace"},
		Runtime: RuntimeJSONPack,
	}); err != nil {
		t.Fatalf("Scaffold trace-only: %v", err)
	}

	// 2. Create a real opt-in exec-rpc /bin/sh plugin.
	rpcDir := filepath.Join(root, "rpc-demo")
	if err := os.MkdirAll(rpcDir, 0o750); err != nil {
		t.Fatal(err)
	}
	shPath := filepath.Join(rpcDir, "plugin.sh")
	shBody := "#!/bin/sh\nread line\nprintf '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true,\"props\":{\"via\":\"rpc\"},\"metrics\":{\"mass_kg\":42.5}}}\\n'\n"
	if err := os.WriteFile(shPath, []byte(shBody), 0o700); err != nil {
		t.Fatal(err)
	}
	shHash, err := ComputeFileSHA256(shPath)
	if err != nil {
		t.Fatal(err)
	}
	rpcMan := Manifest{
		SchemaVersion: 1,
		ID:            "rpc-demo",
		Name:          "RPC Demo",
		Version:       "1.0.0",
		Apps:          []string{"aperture"},
		Runtime:       RuntimeExecRPC,
		Entrypoint:    "plugin.sh",
		SHA256:        shHash,
		Permissions:   []Permission{PermReadModel, PermRegisterCommands, PermExecSubprocess},
		Commands:      []CommandContrib{{ID: "ping", Title: "RPC Ping", Hook: "ping"}},
	}
	rawMan, _ := json.MarshalIndent(rpcMan, "", "  ")
	if err := os.WriteFile(filepath.Join(rpcDir, "plugin.json"), rawMan, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := mgr.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	list := mgr.List()
	if len(list) != 3 {
		t.Fatalf("expected 3 aperture-compatible plugins, got %d", len(list))
	}

	// Run json-pack command.
	resPack, err := mgr.RunCommand(context.Background(), "pack-demo", "run_check", nil, nil)
	if err != nil || !resPack.OK || resPack.Metrics["score"] != 100 {
		t.Fatalf("pack-demo RunCommand failed: res=%+v err=%v", resPack, err)
	}

	// Run script command.
	resScript, err := mgr.RunCommand(context.Background(), "script-demo", "run_check", nil, nil)
	if err != nil || !resScript.OK || resScript.Props["checked_by"] != "script-demo" {
		t.Fatalf("script-demo RunCommand failed: res=%+v err=%v", resScript, err)
	}

	// Run exec-rpc command.
	resRPC, err := mgr.RunCommand(context.Background(), "rpc-demo", "ping", json.RawMessage(`{"mass":10}`), nil)
	if err != nil || !resRPC.OK || resRPC.Metrics["mass_kg"] != 42.5 {
		t.Fatalf("rpc-demo RunCommand failed: res=%+v err=%v", resRPC, err)
	}

	// Disable/Enable + Reload persistence.
	if err := mgr.Disable("pack-demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.RunCommand(context.Background(), "pack-demo", "run_check", nil, nil); !errors.Is(err, ErrPluginDisabled) {
		t.Fatalf("expected ErrPluginDisabled, got %v", err)
	}
	if err := mgr.Reload(); err != nil {
		t.Fatal(err)
	}
	if rec, ok := mgr.Get("pack-demo"); !ok || rec.Enabled {
		t.Fatalf("expected pack-demo to remain disabled across Reload")
	}
	if err := mgr.Enable("pack-demo"); err != nil {
		t.Fatal(err)
	}
}

func TestSecurityIntegrityTamperPathTraversalAndStepCap(t *testing.T) {
	// 1. Path traversal in manifest rejected.
	badMan := Manifest{
		SchemaVersion: 1, ID: "bad-plug", Name: "Bad", Version: "1.0.0",
		Apps: []string{"*"}, Runtime: RuntimeScript, Entrypoint: "../../etc/passwd",
	}
	if err := badMan.Validate(); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for traversal, got %v", err)
	}

	// 2. Tampered entrypoint rejected by SHA-256 verification during Discover.
	root := t.TempDir()
	mgr := NewManager(ManagerConfig{AppID: "aperture", Roots: []string{root}})
	dir, err := mgr.Scaffold(root, ScaffoldSpec{ID: "tamper-test", Name: "Tamper", Runtime: RuntimeScript})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hook.npscript"), []byte("log tampered\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Discover(); err != nil {
		t.Fatal(err)
	}
	rec, ok := mgr.Get("tamper-test")
	if !ok || rec.Verified || rec.Enabled {
		t.Fatalf("expected tampered plugin unverified & disabled, got %+v", rec)
	}

	// 3. Script step-budget isolation prevents infinite loops.
	sr := &ScriptRuntime{MaxSteps: 50}
	_, err = sr.Run("hook loop:\n  repeat 200 log spam\n", HookContext{Hook: "loop"})
	if !errors.Is(err, ErrStepBudget) {
		t.Fatalf("expected ErrStepBudget, got %v", err)
	}
}

func TestScriptWhitespaceAlignmentNonFiniteRejectionAndOversizeRPC(t *testing.T) {
	sr := DefaultScriptRuntime()
	script := "hook aligned:\n" +
		"  set_prop\t  aligned_key \t  hello   world\n" +
		"  compute_metric   total_val \t 10 + 5 * 2\n" +
		"  emit_warning   W_ALIGN \t  padded warning text\n" +
		"  export   report.txt   text/plain \t  line payload\n"
	res, err := sr.Run(script, HookContext{Hook: "aligned"})
	if err != nil {
		t.Fatalf("aligned script Run failed: %v", err)
	}
	if res.Props["aligned_key"] != "hello   world" || res.Metrics["total_val"] != 20 {
		t.Fatalf("unexpected props/metrics: %+v", res)
	}
	if len(res.Findings) != 1 || res.Findings[0].Message != "padded warning text" {
		t.Fatalf("unexpected findings: %+v", res.Findings)
	}
	if res.Export == nil || res.Export.Content != "line payload" {
		t.Fatalf("unexpected export: %+v", res.Export)
	}

	for _, bad := range []string{
		"hook h:\n  compute_metric x NaN\n",
		"hook h:\n  compute_metric x Inf\n",
		"hook h:\n  compute_metric x 1e308 * 100\n",
	} {
		if _, err := sr.Run(bad, HookContext{Hook: "h"}); err == nil {
			t.Fatalf("expected non-finite script metric error for %q", bad)
		}
	}

	// Oversized stdout subprocess must be terminated promptly without deadlocking on pipe write until timeout.
	dir := t.TempDir()
	floodSh := filepath.Join(dir, "flood.sh")
	// Write >5 MiB to stdout; without killing/closing pipe on limit, dd blocks until the 8s timeout.
	if err := os.WriteFile(floodSh, []byte("#!/bin/sh\ndd if=/dev/zero bs=65536 count=96 2>/dev/null\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	rt := &ExecRPCRuntime{Timeout: 8 * time.Second}
	t0 := time.Now()
	_, err = rt.Run(context.Background(), dir, floodSh, HookContext{Hook: "flood"})
	if err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("expected stdout exceeded error, got %v", err)
	}
	if elapsed := time.Since(t0); elapsed > 4*time.Second {
		t.Fatalf("oversized stdout subprocess stalled for %v before termination", elapsed)
	}
}

func TestLookupNumTrailingDotRejected(t *testing.T) {
	m := map[string]any{
		"a": 42.0,
		"nested": map[string]any{
			"x": 7.5,
		},
	}
	if got, err := lookupNum(m, "a"); err != nil || got != 42.0 {
		t.Fatalf("lookupNum(a) = (%v, %v), want (42, nil)", got, err)
	}
	if got, err := lookupNum(m, "nested.x"); err != nil || got != 7.5 {
		t.Fatalf("lookupNum(nested.x) = (%v, %v), want (7.5, nil)", got, err)
	}
	for _, bad := range []string{"a.", "nested.", "nested.x.", ".", ""} {
		if got, err := lookupNum(m, bad); err == nil {
			t.Fatalf("lookupNum(%q) = %v, want error", bad, got)
		}
	}
}
