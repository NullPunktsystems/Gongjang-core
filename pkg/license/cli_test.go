package license

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtractGlobalLicenseFlag(t *testing.T) {
	t.Parallel()

	p, rest := ExtractGlobalLicenseFlag([]string{"--license", "/tmp/a.nplic", "status", "--human"})
	if p != "/tmp/a.nplic" || strings.Join(rest, " ") != "status --human" {
		t.Fatalf("got path=%q rest=%v", p, rest)
	}

	p2, rest2 := ExtractGlobalLicenseFlag([]string{"export", "--license=/tmp/b.nplic", "--out", "x"})
	if p2 != "/tmp/b.nplic" || strings.Join(rest2, " ") != "export --out x" {
		t.Fatalf("got path=%q rest=%v", p2, rest2)
	}
}

func TestRunLicenseCLI_StatusAndRefresh(t *testing.T) {
	t.Parallel()

	kr, privPro, _ := testInstallKeyring(t)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	buildTime := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	opts := VerifyOptions{Now: now, BuildTime: buildTime, Keyring: kr}

	signedNPLIC, err := Sign(privPro, DefaultOnlineProKID, Payload{
		LicenseID:  "LIC-CLI-001",
		Tier:       TierPro,
		Seats:      1,
		IssuedAt:   "2026-05-01T00:00:00Z",
		ValidUntil: "2026-12-31T23:59:59Z",
	})
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/license/refresh" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"license_nplic":     string(signedNPLIC),
			"paid_months_total": 6,
			"tier":              "pro",
			"status":            "active",
			"valid_until":       "2026-12-31T23:59:59Z",
		})
	}))
	defer srv.Close()

	gate := NewProcessGate()
	gate.EnforceInTests(true)

	// 1. status --human in evaluation mode
	var out, errBuf bytes.Buffer
	code := RunLicenseCLI(context.Background(), gate, []string{"status", "--human"}, CLIConfig{}, &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "LICENSE EVALUATION") {
		t.Fatalf("status --human failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 2. status --json
	out.Reset()
	errBuf.Reset()
	code = RunLicenseCLI(context.Background(), gate, []string{"status", "--json"}, CLIConfig{}, &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), `"ERR_NO_LICENSE"`) {
		t.Fatalf("status --json failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 3. refresh missing token -> exit 1
	out.Reset()
	errBuf.Reset()
	code = RunLicenseCLI(context.Background(), gate, []string{"refresh"}, CLIConfig{}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit when --token missing")
	}

	// 4. refresh with mock API -> writes .nplic and updates gate
	dest := filepath.Join(t.TempDir(), "refreshed.nplic")
	out.Reset()
	errBuf.Reset()
	code = RunLicenseCLI(context.Background(), gate, []string{"refresh", "--token", "NP-PRO-TEST", "--api", srv.URL, "--out", dest}, CLIConfig{
		HTTPClient: srv.Client(),
		VerifyOpts: opts,
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("refresh failed: code=%d err=%q", code, errBuf.String())
	}
	if !gate.Allows(FeatureNeural) || gate.Active().Payload.LicenseID != "LIC-CLI-001" {
		t.Fatalf("expected gate updated to LIC-CLI-001, got %+v", gate.Active())
	}
}
