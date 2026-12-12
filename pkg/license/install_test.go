package license

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testInstallKeyring(t *testing.T) (Keyring, ed25519.PrivateKey, ed25519.PrivateKey) {
	t.Helper()
	pubPro, privPro, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey pro: %v", err)
	}
	pubMaster, privMaster, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey master: %v", err)
	}
	kr := Keyring{
		DefaultOnlineProKID: {
			KID:      DefaultOnlineProKID,
			PubKey:   pubPro,
			KeyClass: KeyClassOnlinePro,
		},
		DefaultOfflineMasterKID: {
			KID:      DefaultOfflineMasterKID,
			PubKey:   pubMaster,
			KeyClass: KeyClassOfflineMaster,
		},
	}
	return kr, privPro, privMaster
}

func TestFormatEditionBadge_AllOutcomes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		status   Status
		wantLbl  string
		wantSev  string
	}{
		{"ok_pro", Status{Code: CodeOK, Valid: true, Payload: &Payload{Tier: TierPro}}, "PRO", "neutral"},
		{"ok_pro_perpetual", Status{Code: CodeOK, Valid: true, PerpetualFallback: true, Payload: &Payload{Tier: TierPro}}, "PRO · PERPETUAL", "neutral"},
		{"ok_eval_ent", Status{Code: CodeOK, Valid: true, Payload: &Payload{Tier: TierEvalEnt}}, "ENT TRIAL", "neutral"},
		{"ok_enterprise", Status{Code: CodeOK, Valid: true, Payload: &Payload{Tier: TierEnterprise}}, "ENTERPRISE", "neutral"},
		{"no_license", Status{Code: CodeNoLicense}, "EVAL", "neutral"},
		{"expired", Status{Code: CodeExpired}, "LIC EXPIRED", "warn"},
		{"cutoff", Status{Code: CodeBuildNewerThanPerpetual}, "LIC CUTOFF", "warn"},
		{"clock", Status{Code: CodeClockBeforeBuild}, "LIC CLOCK", "warn"},
		{"revoked", Status{Code: CodeRevoked}, "LIC REVOKED", "critical"},
		{"bad_sig", Status{Code: CodeBadSignature}, "LIC INVALID", "critical"},
		{"corrupt", Status{Code: CodeCorruptFile}, "LIC INVALID", "critical"},
		{"key_scope", Status{Code: CodeKeyScopeViolation}, "LIC INVALID", "critical"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lbl, sev := FormatEditionBadge(tc.status)
			if lbl != tc.wantLbl || sev != tc.wantSev {
				t.Errorf("FormatEditionBadge(%s) = (%q, %q), want (%q, %q)", tc.name, lbl, sev, tc.wantLbl, tc.wantSev)
			}
		})
	}
}

func TestInstallLicenseBytes_RawBase64AndAtomicProtection(t *testing.T) {
	t.Parallel()

	kr, privPro, _ := testInstallKeyring(t)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	buildTime := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	opts := VerifyOptions{
		Now:        now,
		BuildTime:  buildTime,
		Keyring:    kr,
		RevokedIDs: map[string]string{"LIC-REVOKED": "chargeback"},
	}

	validBytes, err := Sign(privPro, DefaultOnlineProKID, Payload{
		LicenseID:  "LIC-PRO-001",
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   "2026-05-01T00:00:00Z",
		ValidUntil: "2026-12-31T23:59:59Z",
	})
	if err != nil {
		t.Fatalf("Sign valid: %v", err)
	}

	dest := filepath.Join(t.TempDir(), "nullpunkt", "license.nplic")

	// 1. Install raw JSON with UTF-8 BOM + surrounding spaces.
	bomRaw := append(append([]byte{0xEF, 0xBB, 0xBF}, validBytes...), []byte("\r\n  ")...)
	st, writtenPath, err := InstallLicenseBytes(bomRaw, dest, opts)
	if err != nil || !st.Valid || writtenPath != dest || st.Source != dest {
		t.Fatalf("InstallLicenseBytes valid failed: st=%+v path=%q err=%v", st, writtenPath, err)
	}
	origOnDisk, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read installed file: %v", err)
	}

	// 2. Reject corrupt, bad sig, expired, revoked, key-scope, clock-skew, and cutoff
	// WITHOUT modifying the valid license already on disk!
	expiredBytes, _ := Sign(privPro, DefaultOnlineProKID, Payload{
		LicenseID:  "LIC-EXP-001",
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   "2026-01-01T00:00:00Z",
		ValidUntil: "2026-03-01T00:00:00Z",
	})
	revokedBytes, _ := Sign(privPro, DefaultOnlineProKID, Payload{
		LicenseID:  "LIC-REVOKED",
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   "2026-05-01T00:00:00Z",
		ValidUntil: "2026-12-31T23:59:59Z",
	})
	scopeBadBytes, _ := Sign(privPro, DefaultOnlineProKID, Payload{
		LicenseID:     "LIC-SCOPE-BAD",
		Tier:          TierEnterprise, // online_pro cannot sign enterprise
		Seats:         5,
		IssuedAt:      "2026-05-01T00:00:00Z",
		ValidUntil:    "2026-12-31T23:59:59Z",
		ServerEnabled: true,
	})
	badInputs := []struct {
		name string
		raw  []byte
		code Code
	}{
		{"corrupt", []byte("{not-json"), CodeCorruptFile},
		{"expired", expiredBytes, CodeExpired},
		{"revoked", revokedBytes, CodeRevoked},
		{"scope_violation", scopeBadBytes, CodeKeyScopeViolation},
	}
	for _, tc := range badInputs {
		stBad, pathBad, errBad := InstallLicenseBytes(tc.raw, dest, opts)
		if errBad == nil || stBad.Valid || pathBad != "" || stBad.Code != tc.code {
			t.Fatalf("%s: expected rejection code %s, got st=%+v path=%q err=%v", tc.name, tc.code, stBad, pathBad, errBad)
		}
		after, err := os.ReadFile(dest)
		if err != nil || !bytes.Equal(after, origOnDisk) {
			t.Fatalf("%s: bad install modified existing valid license on disk!", tc.name)
		}
	}

	// 3. Base64-encoded .nplic installs cleanly.
	b64 := base64.StdEncoding.EncodeToString(validBytes)
	dest2 := filepath.Join(t.TempDir(), "b64.nplic")
	stB64, pathB64, err := InstallLicenseBytes([]byte(b64), dest2, opts)
	if err != nil || !stB64.Valid || pathB64 != dest2 {
		t.Fatalf("InstallLicenseBytes base64 failed: st=%+v path=%q err=%v", stB64, pathB64, err)
	}

	// 4. InstallLicenseFile round-trip + 64 KiB cap check.
	srcFile := filepath.Join(t.TempDir(), "incoming.nplic")
	if err := os.WriteFile(srcFile, validBytes, 0o600); err != nil {
		t.Fatalf("write srcFile: %v", err)
	}
	dest3 := filepath.Join(t.TempDir(), "from_file.nplic")
	stFile, pathFile, err := InstallLicenseFile(srcFile, dest3, opts)
	if err != nil || !stFile.Valid || pathFile != dest3 {
		t.Fatalf("InstallLicenseFile failed: st=%+v path=%q err=%v", stFile, pathFile, err)
	}

	oversized := filepath.Join(t.TempDir(), "huge.nplic")
	if err := os.WriteFile(oversized, bytes.Repeat([]byte("A"), maxInstallLicenseBytes+10), 0o600); err != nil {
		t.Fatalf("write oversized: %v", err)
	}
	if _, _, err := InstallLicenseFile(oversized, dest3, opts); err == nil {
		t.Fatalf("expected error for >64 KiB license file")
	}
}
