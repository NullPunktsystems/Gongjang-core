package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bugreport"
)

func newBugReportTestServer(t *testing.T, ghToken, ghBaseURL string, ghClient *http.Client) *Server {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	srv, err := NewServer(Config{
		DatabaseDSN:         filepath.Join(t.TempDir(), "test.db"),
		SigningKey:          priv,
		PaddleWebhookSecret: "pdl_ntfset_testsecret",
		GitHubIssuesToken:   ghToken,
		GitHubAPIBaseURL:    ghBaseURL,
		GitHubHTTPClient:    ghClient,
		Now:                 func() time.Time { return time.Date(2026, 12, 12, 23, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

func TestBugReportEndpoint_GitHubBridgeScrubbingAndSQLite(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var ghPath, ghAuth, ghVer string
	var ghPayload struct {
		Title  string   `json:"title"`
		Body   string   `json:"body"`
		Labels []string `json:"labels"`
	}
	ghCalls := 0

	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ghCalls++
		ghPath = r.URL.Path
		ghAuth = r.Header.Get("Authorization")
		ghVer = r.Header.Get("X-GitHub-Api-Version")
		_ = json.NewDecoder(r.Body).Decode(&ghPayload)
		mu.Unlock()

		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"number":   91,
			"html_url": "https://github.com/NullPunktsystems/Aperture/issues/91",
		})
	}))
	defer ghMock.Close()

	srv := newBugReportTestServer(t, "ghp_test_token", ghMock.URL, ghMock.Client())

	bodyBytes, _ := json.Marshal(bugreport.Request{
		Product:     "aperture",
		Severity:    "crash",
		Source:      "app",
		Title:       "Crash on export with NP-PRO-1111-2222-3333-4444",
		Description: "Opened /home/cinder/model.json with pdl_sdbx_secret999 and crashed.",
		Steps:       "1. Open model  2. Export STEP",
		Diagnostics: "Authorization: Bearer my-secret-token",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bug-report", bytes.NewReader(bodyBytes))
	req.RemoteAddr = "10.0.0.5:12345"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp bugreport.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !strings.HasPrefix(resp.ReportID, "BR-") || resp.Status != "created" || resp.IssueNumber != 91 || resp.Repo != "NullPunktsystems/Aperture" {
		t.Fatalf("unexpected response: %+v", resp)
	}

	mu.Lock()
	defer mu.Unlock()
	if ghCalls != 1 || ghPath != "/repos/NullPunktsystems/Aperture/issues" || ghAuth != "Bearer ghp_test_token" || ghVer != "2022-11-28" {
		t.Fatalf("unexpected GitHub call: calls=%d path=%q auth=%q ver=%q", ghCalls, ghPath, ghAuth, ghVer)
	}
	for _, secret := range []string{"NP-PRO-1111", "pdl_sdbx_secret999", "/home/cinder/", "my-secret-token"} {
		if strings.Contains(ghPayload.Title, secret) || strings.Contains(ghPayload.Body, secret) {
			t.Fatalf("secret %q leaked to GitHub issue payload!", secret)
		}
	}

	// Verify SQLite persistence updated with issue number and created status.
	var dbStatus string
	var dbNum int
	if err := srv.store.db.QueryRow(`SELECT status, github_issue_number FROM bug_reports WHERE id = ?`, resp.ReportID).Scan(&dbStatus, &dbNum); err != nil {
		t.Fatalf("query bug_reports: %v", err)
	}
	if dbStatus != "created" || dbNum != 91 {
		t.Fatalf("expected SQLite row (created, 91), got (%q, %d)", dbStatus, dbNum)
	}
}

func TestBugReportEndpoint_HoneypotRateLimitAndGitHubFallback(t *testing.T) {
	t.Parallel()

	ghMockDown := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "github unavailable", http.StatusServiceUnavailable)
	}))
	defer ghMockDown.Close()

	srv := newBugReportTestServer(t, "ghp_test_token", ghMockDown.URL, ghMockDown.Client())

	// 1. Honeypot silent drop (does not write SQLite or hit GitHub).
	hpBody, _ := json.Marshal(bugreport.Request{
		Product:         "trace",
		Severity:        "bug",
		Title:           "Spam bot submission",
		Description:     "Spam bot body text here.",
		WebsiteHoneypot: "https://spam.example",
	})
	hpReq := httptest.NewRequest(http.MethodPost, "/api/v1/bug-report", bytes.NewReader(hpBody))
	hpReq.RemoteAddr = "10.0.0.9:1111"
	hpRec := httptest.NewRecorder()
	srv.ServeHTTP(hpRec, hpReq)
	if hpRec.Code != http.StatusOK || !strings.Contains(hpRec.Body.String(), "BR-IGNORED") {
		t.Fatalf("expected honeypot 200 BR-IGNORED, got %d: %s", hpRec.Code, hpRec.Body.String())
	}
	var count int
	_ = srv.store.db.QueryRow(`SELECT COUNT(*) FROM bug_reports`).Scan(&count)
	if count != 0 {
		t.Fatalf("honeypot should not insert SQLite rows, got %d", count)
	}

	// 2. GitHub down -> graceful 202 queued_local fallback + 429 rate limit on 4th request.
	validBody, _ := json.Marshal(bugreport.Request{
		Product:     "web",
		Severity:    "ui",
		Source:      "web",
		Title:       "Pricing card alignment check",
		Description: "Testing graceful fallback when GitHub API returns 503.",
	})
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bug-report", bytes.NewReader(validBody))
		req.RemoteAddr = "10.0.0.22:2222"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("req %d: expected 202 Accepted on GitHub 503, got %d: %s", i, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"queued_local"`) {
			t.Fatalf("req %d: expected queued_local status, got %s", i, rec.Body.String())
		}
	}

	// 4th request from same IP within window -> 429 Too Many Requests.
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/bug-report", bytes.NewReader(validBody))
	req4.RemoteAddr = "10.0.0.22:2222"
	rec4 := httptest.NewRecorder()
	srv.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 Too Many Requests on 4th request, got %d", rec4.Code)
	}
}
