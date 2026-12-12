package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

func TestNPKeygenEndToEndRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	privPath := filepath.Join(dir, "master.priv")
	pubPath := filepath.Join(dir, "master.pub")
	licPath := filepath.Join(dir, "enterprise.nplic")

	// 1. -gen-keys creates 0600 private key, public key, and prints Go keyring snippet.
	var out, errBuf bytes.Buffer
	code := run([]string{
		"-gen-keys",
		"-out-priv", privPath,
		"-out-pub", pubPath,
		"-kid", license.DefaultOfflineMasterKID,
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("-gen-keys exited %d: %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "ed25519.PublicKey{0x") {
		t.Fatalf("expected Go keyring byte literal snippet in stdout, got:\n%s", out.String())
	}

	privInfo, err := os.Stat(privPath)
	if err != nil {
		t.Fatalf("stat private key: %v", err)
	}
	if gotPerm := privInfo.Mode().Perm(); gotPerm != 0o600 {
		t.Fatalf("private key permissions = %o, want 0600", gotPerm)
	}

	// 2. -sign signs a multi-seat server-enabled Enterprise license with perpetual fallback.
	out.Reset()
	errBuf.Reset()
	code = run([]string{
		"-sign",
		"-key", privPath,
		"-kid", license.DefaultOfflineMasterKID,
		"-tier", license.TierEnterprise,
		"-seats", "20",
		"-days", "730",
		"-server=true",
		"-issued-at", "2026-12-12T00:00:00Z",
		"-perpetual", "2028-12-12T00:00:00Z",
		"-id", "lic_ent_tu_munich_2026",
		"-out", licPath,
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("-sign exited %d: %s", code, errBuf.String())
	}

	licInfo, err := os.Stat(licPath)
	if err != nil {
		t.Fatalf("stat .nplic: %v", err)
	}
	if gotPerm := licInfo.Mode().Perm(); gotPerm != 0o600 {
		t.Fatalf(".nplic permissions = %o, want 0600", gotPerm)
	}

	// 3. -verify succeeds with offline_master key class.
	out.Reset()
	errBuf.Reset()
	code = run([]string{
		"-verify", licPath,
		"-pub", pubPath,
		"-key-class", license.KeyClassOfflineMaster,
		"-now", "2027-03-01T00:00:00Z",
		"-build-time", "2026-12-12T00:00:00Z",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("-verify exited %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "code=OK valid=true unlocked=true") {
		t.Fatalf("unexpected -verify output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "license_id=lic_ent_tu_munich_2026 tier=enterprise seats=20 server_enabled=true") {
		t.Fatalf("missing payload details in -verify output:\n%s", out.String())
	}

	// 4. -verify with -key-class online_pro rejects the exact same signed file due to blast-radius rule!
	out.Reset()
	errBuf.Reset()
	code = run([]string{
		"-verify", licPath,
		"-pub", pubPath,
		"-key-class", license.KeyClassOnlinePro,
		"-now", "2027-03-01T00:00:00Z",
		"-build-time", "2026-12-12T00:00:00Z",
	}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit when verifying enterprise multi-seat license under online_pro key class")
	}
	if !strings.Contains(out.String(), "code=ERR_KEY_SCOPE_VIOLATION") {
		t.Fatalf("expected ERR_KEY_SCOPE_VIOLATION, got:\n%s", out.String())
	}
}

func TestNPKeygenBase64SeedAndValidationErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Write a 32-byte base64url seed as private key and raw base64 public key.
	var seed [ed25519.SeedSize]byte
	if _, err := rand.Read(seed[:]); err != nil {
		t.Fatalf("rand seed: %v", err)
	}
	priv := ed25519.NewKeyFromSeed(seed[:])
	pub := priv.Public().(ed25519.PublicKey)

	privFile := filepath.Join(dir, "online.seed.b64")
	pubFile := filepath.Join(dir, "online.pub.b64")
	licFile := filepath.Join(dir, "pro.nplic")

	if err := os.WriteFile(privFile, []byte(base64.RawURLEncoding.EncodeToString(seed[:])+"\n"), 0o600); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	if err := os.WriteFile(pubFile, []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o644); err != nil {
		t.Fatalf("write pub: %v", err)
	}

	var out, errBuf bytes.Buffer
	code := run([]string{
		"-sign",
		"-key", privFile,
		"-kid", license.DefaultOnlineProKID,
		"-tier", license.TierPro,
		"-seats", "1",
		"-days", "35",
		"-issued-at", "2026-12-12T10:00:00Z",
		"-out", licFile,
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("-sign with base64 seed failed (%d): %s", code, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = run([]string{
		"-verify", licFile,
		"-pub", pubFile,
		"-key-class", license.KeyClassOnlinePro,
		"-now", "2026-12-20T00:00:00Z",
		"-build-time", "2026-12-12T00:00:00Z",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("-verify failed (%d): stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}

	// Conflicting or missing mode flags return exit code 2.
	out.Reset()
	errBuf.Reset()
	if got := run([]string{}, &out, &errBuf); got != 2 {
		t.Fatalf("empty args exit code = %d, want 2", got)
	}
	if got := run([]string{"-gen-keys", "-sign"}, &out, &errBuf); got != 2 {
		t.Fatalf("conflicting mode flags exit code = %d, want 2", got)
	}
}
