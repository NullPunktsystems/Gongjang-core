package bugreport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSanitizeText_ScrubsAllSecretsAndHomePaths(t *testing.T) {
	t.Parallel()

	hex128 := strings.Repeat("ab", 64)
	raw := strings.Join([]string{
		"Token: NP-PRO-1111-2222-3333-4444-5555-6666-7777-8888",
		`NPLIC: {"kid":"pro-online-2026-v1","payload_b64":"eyJ0ZXN0IjoxfQ","sig_b64":"deadbeefsig"}`,
		"Paddle: pdl_sdbx_apikey_123456789 and pdl_live_apikey_987654321 and pdl_ntfset_01abcDEF",
		"PEM:\n-----BEGIN PRIVATE KEY-----\nMIIBVQIBADANBgkqhkiG9w0BAQEFAASC\n-----END PRIVATE KEY-----",
		"HexKey: " + hex128,
		"IBAN: DE89370400440532013000",
		"Header: Authorization: Bearer super-secret-jwt-token",
		"Path: /home/cinder/.config/nullpunkt/license.nplic and /Users/alice/work/test.go",
	}, "\n")

	clean := SanitizeText(raw)
	for _, forbidden := range []string{
		"NP-PRO-1111",
		"deadbeefsig",
		"eyJ0ZXN0IjoxfQ",
		"pdl_sdbx_apikey_123456789", // gitleaks:allow
		"pdl_live_apikey_987654321", // gitleaks:allow
		"pdl_ntfset_01abcDEF",       // gitleaks:allow
		"MIIBVQIBADANBgkqhkiG9w0BAQEFAASC",
		hex128,
		"DE89370400440532013000",
		"super-secret-jwt-token",
		"/home/cinder/",
		"/Users/alice/",
	} {
		if strings.Contains(clean, forbidden) {
			t.Errorf("SanitizeText leaked %q in output:\n%s", forbidden, clean)
		}
	}
	if !strings.Contains(clean, "~/.config/nullpunkt/license.nplic") {
		t.Errorf("expected /home/cinder/ normalized to ~/, got:\n%s", clean)
	}
}

func TestValidateAndTargetGitHubRepo(t *testing.T) {
	t.Parallel()

	repoCases := []struct {
		prod      string
		wantOwner string
		wantRepo  string
		wantOK    bool
	}{
		{"aperture", "NullPunktsystems", "Aperture", true},
		{"trace", "NullPunktsystems", "Trace", true},
		{"core", "NullPunktsystems", "Gongjang-core", true},
		{"server", "NullPunktsystems", "Gongjang-core", true},
		{"web", "NullPunktsystems", "Nullpunkt-web", true},
		{"unknown", "", "", false},
	}
	for _, tc := range repoCases {
		owner, repo, ok := TargetGitHubRepo(tc.prod)
		if owner != tc.wantOwner || repo != tc.wantRepo || ok != tc.wantOK {
			t.Errorf("TargetGitHubRepo(%q) = (%q,%q,%v), want (%q,%q,%v)", tc.prod, owner, repo, ok, tc.wantOwner, tc.wantRepo, tc.wantOK)
		}
	}

	valid := Request{
		Product:     "aperture",
		Severity:    "bug",
		Source:      "app",
		Title:       "Viewport pan jumps on Wayland",
		Description: "Dragging with middle mouse button causes a 50px jump.",
	}
	if err := Validate(valid); err != nil {
		t.Fatalf("expected valid request to pass: %v", err)
	}

	badTitle := valid
	badTitle.Title = "abc"
	if err := Validate(badTitle); err == nil {
		t.Fatalf("expected short title error")
	}

	badDesc := valid
	badDesc.Description = "short"
	if err := Validate(badDesc); err == nil {
		t.Fatalf("expected short description error")
	}

	badDiag := valid
	badDiag.Diagnostics = strings.Repeat("x", MaxDiagnosticsRunes+1)
	if err := Validate(badDiag); err == nil {
		t.Fatalf("expected oversized diagnostics error")
	}
}

func TestSubmit_ClientSideSanitizationAndResponse(t *testing.T) {
	t.Parallel()

	var received Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/bug-report" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(Response{
			ReportID:    "BR-TEST-001",
			Status:      "created",
			Repo:        "NullPunktsystems/Trace",
			IssueNumber: 42,
			IssueURL:    "https://github.com/NullPunktsystems/Trace/issues/42",
		})
	}))
	defer srv.Close()

	res, err := Submit(context.Background(), srv.Client(), srv.URL, Request{
		Product:     "trace",
		Severity:    "crash",
		Source:      "app",
		Title:       "DRC panic with NP-PRO-AAAA-BBBB-CCCC-DDDD",
		Description: "Occurred loading /home/cinder/board.np-board with Authorization: Bearer secret123",
	})
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if res.ReportID != "BR-TEST-001" || res.IssueNumber != 42 {
		t.Fatalf("unexpected response: %+v", res)
	}
	if strings.Contains(received.Title, "NP-PRO-AAAA") || strings.Contains(received.Description, "/home/cinder/") || strings.Contains(received.Description, "secret123") {
		t.Fatalf("client failed to scrub secrets before HTTP POST: %+v", received)
	}
}
