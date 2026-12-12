package userplugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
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
