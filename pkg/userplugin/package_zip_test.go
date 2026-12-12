package userplugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestExportAndInstallPluginZipRoundTripDeterministic(t *testing.T) {
	t.Parallel()

	srcRoot := t.TempDir()
	dstRoot := t.TempDir()
	zipDir := t.TempDir()

	mgr := NewManager(ManagerConfig{
		AppID:     "aperture",
		Roots:     []string{srcRoot},
		StateFile: "-",
	})
	pluginDir, err := mgr.ScaffoldPreset(srcRoot, "aero-bundle", "aero-check")
	if err != nil {
		t.Fatalf("ScaffoldPreset: %v", err)
	}

	zip1 := filepath.Join(zipDir, "aero-bundle-1.zip")
	zip2 := filepath.Join(zipDir, "aero-bundle-2.zip")
	sha1, err := ExportPluginZip(pluginDir, zip1)
	if err != nil {
		t.Fatalf("ExportPluginZip #1: %v", err)
	}
	sha2, err := ExportPluginZip(pluginDir, zip2)
	if err != nil {
		t.Fatalf("ExportPluginZip #2: %v", err)
	}
	if sha1 == "" || sha1 != sha2 {
		t.Fatalf("expected deterministic ZIP SHA-256, got %q vs %q", sha1, sha2)
	}

	installedDir, err := InstallPluginZip(zip1, dstRoot)
	if err != nil {
		t.Fatalf("InstallPluginZip: %v", err)
	}
	if installedDir != filepath.Join(dstRoot, "aero-bundle") {
		t.Fatalf("unexpected installedDir %q", installedDir)
	}

	// Verify installed plugin discovers and executes cleanly.
	dstMgr := NewManager(ManagerConfig{
		AppID:     "aperture",
		Roots:     []string{dstRoot},
		StateFile: "-",
	})
	if err := dstMgr.Discover(); err != nil {
		t.Fatalf("dstMgr Discover: %v", err)
	}
	rec, ok := dstMgr.Get("aero-bundle")
	if !ok || !rec.Verified || !rec.Enabled {
		t.Fatalf("expected verified+enabled installed plugin, got %+v", rec)
	}
	res, err := dstMgr.RunCommand(context.Background(), "aero-bundle", rec.Manifest.Commands[0].ID, []byte(`{"static_margin_pct":8.0}`), nil)
	if err != nil || !res.OK {
		t.Fatalf("RunCommand on installed plugin failed: res=%+v err=%v", res, err)
	}
}

func TestInstallPluginZipSecurityDefenses(t *testing.T) {
	t.Parallel()

	writeTestZip := func(t *testing.T, files map[string]struct {
		body string
		mode fs.FileMode
	}) string {
		t.Helper()
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, f := range files {
			hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
			if f.mode != 0 {
				hdr.SetMode(f.mode)
			}
			w, err := zw.CreateHeader(hdr)
			if err != nil {
				t.Fatalf("CreateHeader %q: %v", name, err)
			}
			if _, err := w.Write([]byte(f.body)); err != nil {
				t.Fatalf("Write %q: %v", name, err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("Close zip: %v", err)
		}
		p := filepath.Join(t.TempDir(), "malicious.zip")
		if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
			t.Fatalf("WriteFile zip: %v", err)
		}
		return p
	}

	// 1. Zip-Slip traversal rejected before any extraction.
	slipZip := writeTestZip(t, map[string]struct {
		body string
		mode fs.FileMode
	}{
		"../evil.txt": {body: "pwned", mode: 0o644},
		"plugin.json": {body: `{"schema_version":1,"id":"slip-test","name":"Slip","version":"1.0.0","apps":["*"],"runtime":"script","entrypoint":"hook.npscript"}`, mode: 0o644},
	})
	dst1 := t.TempDir()
	if _, err := InstallPluginZip(slipZip, dst1); err == nil {
		t.Fatalf("expected Zip-Slip archive to be rejected")
	}
	if entries, _ := os.ReadDir(dst1); len(entries) != 0 {
		t.Fatalf("Zip-Slip rejection must not leave partial files in target dir")
	}

	// 2. Symlink entry rejected.
	symZip := writeTestZip(t, map[string]struct {
		body string
		mode fs.FileMode
	}{
		"link.txt": {body: "/etc/passwd", mode: os.ModeSymlink | 0o777},
	})
	if _, err := InstallPluginZip(symZip, t.TempDir()); err == nil {
		t.Fatalf("expected symlink entry in zip to be rejected")
	}

	// 3. Tampered entrypoint failing SHA-256 integrity check rejected.
	tamperZip := writeTestZip(t, map[string]struct {
		body string
		mode fs.FileMode
	}{
		"plugin.json": {
			body: `{"schema_version":1,"id":"tamper-test","name":"Tamper","version":"1.0.0","apps":["*"],"runtime":"script","entrypoint":"hook.npscript","sha256":"0000000000000000000000000000000000000000000000000000000000000000"}`,
			mode: 0o644,
		},
		"hook.npscript": {body: "hook run:\n  log tampered\n", mode: 0o644},
	})
	dst3 := t.TempDir()
	_, err := InstallPluginZip(tamperZip, dst3)
	if !errors.Is(err, ErrIntegrityFailed) {
		t.Fatalf("expected ErrIntegrityFailed for tampered entrypoint, got %v", err)
	}
	if entries, _ := os.ReadDir(dst3); len(entries) != 0 {
		t.Fatalf("integrity failure must not leave partial files in target dir")
	}
}

func TestInstallPluginZipPreservesExecutableEntrypointMode(t *testing.T) {
	t.Parallel()
	srcDir := filepath.Join(t.TempDir(), "bin-rpc")
	if err := os.MkdirAll(srcDir, 0o750); err != nil {
		t.Fatal(err)
	}
	// Extensionless executable (like a compiled Go/Rust binary) invoked directly by ExecRPCRuntime.
	binPath := filepath.Join(srcDir, "plugin-bin")
	binBody := "#!/bin/sh\nread line\nprintf '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true,\"props\":{\"mode\":\"exec\"}}}\\n'\n"
	if err := os.WriteFile(binPath, []byte(binBody), 0o700); err != nil {
		t.Fatal(err)
	}
	digest, err := ComputeFileSHA256(binPath)
	if err != nil {
		t.Fatal(err)
	}
	man := Manifest{
		SchemaVersion: 1,
		ID:            "bin-rpc",
		Name:          "Binary RPC",
		Version:       "1.0.0",
		Apps:          []string{"*"},
		Runtime:       RuntimeExecRPC,
		Entrypoint:    "plugin-bin",
		SHA256:        digest,
		Permissions:   []Permission{PermReadModel, PermRegisterCommands, PermExecSubprocess},
		Commands:      []CommandContrib{{ID: "exec_test", Title: "Exec", Hook: "exec_test"}},
	}
	manRaw, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "plugin.json"), manRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	zipPath := filepath.Join(t.TempDir(), "bin-rpc.zip")
	if _, err := ExportPluginZip(srcDir, zipPath); err != nil {
		t.Fatalf("ExportPluginZip: %v", err)
	}
	installRoot := t.TempDir()
	installedDir, err := InstallPluginZip(zipPath, installRoot)
	if err != nil {
		t.Fatalf("InstallPluginZip: %v", err)
	}
	info, err := os.Stat(filepath.Join(installedDir, "plugin-bin"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("installed executable perm = %o, want 0700", info.Mode().Perm())
	}

	mgr := NewManager(ManagerConfig{
		AppID:        "aperture",
		Roots:        []string{installRoot},
		StateFile:    "-",
		AllowExecRPC: true,
	})
	if err := mgr.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	res, err := mgr.RunCommand(context.Background(), "bin-rpc", "exec_test", nil, nil)
	if err != nil || !res.OK || res.Props["mode"] != "exec" {
		t.Fatalf("RunCommand on installed binary plugin failed: res=%+v err=%v", res, err)
	}
}
