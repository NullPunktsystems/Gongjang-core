package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bugreport"
)

const maxBugReportBodyBytes = 32 << 10 // 32 KiB

type bugReportRow struct {
	ID                string
	Product           string
	Severity          string
	Source            string
	Title             string
	BodySanitized     string
	GitHubRepo        string
	GitHubIssueNumber int
	GitHubIssueURL    string
	Status            string
	CreatedAt         string
}

func generateBugReportID() (string, error) {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("csprng bug report id: %w", err)
	}
	return "BR-" + strings.ToUpper(hex.EncodeToString(raw[:])), nil
}

func (s *Store) InsertBugReport(ctx context.Context, row bugReportRow) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO bug_reports (
			id, product, severity, source, title, body_sanitized,
			github_repo, github_issue_number, github_issue_url, status, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.ID, row.Product, row.Severity, row.Source, row.Title, row.BodySanitized,
		row.GitHubRepo, row.GitHubIssueNumber, row.GitHubIssueURL, row.Status, row.CreatedAt,
	)
	return err
}

func (s *Store) UpdateBugReportGitHub(ctx context.Context, id string, issueNum int, issueURL, status string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE bug_reports SET github_issue_number = ?, github_issue_url = ?, status = ? WHERE id = ?`,
		issueNum, issueURL, status, id,
	)
	return err
}

func (s *Server) handleBugReport(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.bugReportLimiter) {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBugReportBodyBytes)
	var req bugreport.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_json",
			"message": "malformed or oversized bug report payload",
		})
		return
	}

	// Silent honeypot drop: do not touch SQLite or GitHub.
	if strings.TrimSpace(req.WebsiteHoneypot) != "" {
		writeJSON(w, http.StatusOK, bugreport.Response{
			ReportID: "BR-IGNORED",
			Status:   "accepted",
		})
		return
	}

	clean := bugreport.SanitizeRequest(req)
	if err := bugreport.Validate(clean); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "validation_failed",
			"message": err.Error(),
		})
		return
	}

	owner, repo, ok := bugreport.TargetGitHubRepo(clean.Product)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_product",
			"message": "unsupported product",
		})
		return
	}
	fullRepo := owner + "/" + repo

	reportID, err := generateBugReportID()
	if err != nil {
		s.logger().Error("generate bug report id failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	bodyMD := formatGitHubIssueBody(reportID, clean)
	nowStr := s.now().UTC().Format(time.RFC3339)

	if err := s.store.InsertBugReport(r.Context(), bugReportRow{
		ID:            reportID,
		Product:       clean.Product,
		Severity:      clean.Severity,
		Source:        clean.Source,
		Title:         clean.Title,
		BodySanitized: bodyMD,
		GitHubRepo:    fullRepo,
		Status:        "queued_local",
		CreatedAt:     nowStr,
	}); err != nil {
		s.logger().Error("insert bug_report failed", "report_id", reportID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	ghToken := strings.TrimSpace(s.cfg.GitHubIssuesToken)
	if ghToken == "" {
		writeJSON(w, http.StatusAccepted, bugreport.Response{
			ReportID: reportID,
			Status:   "queued_local",
			Repo:     fullRepo,
			Message:  "Bug report stored locally.",
		})
		return
	}

	issueNum, issueURL, ghErr := s.createGitHubIssue(r.Context(), ghToken, owner, repo, clean, bodyMD)
	if ghErr != nil {
		s.logger().Warn("github issue creation failed; keeping queued_local", "report_id", reportID, "repo", fullRepo, "err", ghErr)
		writeJSON(w, http.StatusAccepted, bugreport.Response{
			ReportID: reportID,
			Status:   "queued_local",
			Repo:     fullRepo,
			Message:  "Bug report stored locally; GitHub sync pending.",
		})
		return
	}

	if err := s.store.UpdateBugReportGitHub(r.Context(), reportID, issueNum, issueURL, "created"); err != nil {
		s.logger().Warn("update bug_report github metadata failed", "report_id", reportID, "err", err)
	}

	writeJSON(w, http.StatusCreated, bugreport.Response{
		ReportID:    reportID,
		Status:      "created",
		Repo:        fullRepo,
		IssueNumber: issueNum,
		IssueURL:    issueURL,
		Message:     fmt.Sprintf("Created %s#%d", fullRepo, issueNum),
	})
}

func (s *Server) createGitHubIssue(
	ctx context.Context,
	token, owner, repo string,
	req bugreport.Request,
	bodyMD string,
) (int, string, error) {
	base := strings.TrimRight(strings.TrimSpace(s.cfg.GitHubAPIBaseURL), "/")
	if base == "" {
		base = "https://api.github.com"
	}
	endpoint := fmt.Sprintf("%s/repos/%s/%s/issues", base, owner, repo)

	payload := struct {
		Title  string   `json:"title"`
		Body   string   `json:"body"`
		Labels []string `json:"labels"`
	}{
		Title: fmt.Sprintf("[%s] %s", strings.ToUpper(req.Severity), req.Title),
		Body:  bodyMD,
		Labels: []string{
			"bug-report",
			"severity:" + req.Severity,
			"source:" + req.Source,
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, "", err
	}

	ghCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ghCtx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	httpReq.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	httpReq.Header.Set("Content-Type", "application/json; charset=utf-8")
	httpReq.Header.Set("User-Agent", "Nullpunkt-np-license-api")

	client := s.cfg.GitHubHTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return 0, "", err
	}
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("github HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var ghOut struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(respBody, &ghOut); err != nil {
		return 0, "", err
	}
	return ghOut.Number, ghOut.HTMLURL, nil
}

func formatGitHubIssueBody(reportID string, req bugreport.Request) string {
	var b strings.Builder
	b.WriteString("| Field | Value |\n| :--- | :--- |\n")
	fmt.Fprintf(&b, "| Report ID | `%s` |\n", reportID)
	fmt.Fprintf(&b, "| Product | `%s` |\n", req.Product)
	fmt.Fprintf(&b, "| Severity | `%s` |\n", req.Severity)
	fmt.Fprintf(&b, "| Source | `%s` |\n", req.Source)
	if req.AppVersion != "" {
		fmt.Fprintf(&b, "| Version | `%s` |\n", escapeMarkdownCell(req.AppVersion))
	}
	if req.OSArch != "" {
		fmt.Fprintf(&b, "| OS/Arch | `%s` |\n", escapeMarkdownCell(req.OSArch))
	}
	if req.LicenseTier != "" {
		fmt.Fprintf(&b, "| License Tier | `%s` |\n", escapeMarkdownCell(req.LicenseTier))
	}
	if req.Contact != "" {
		fmt.Fprintf(&b, "| Contact | %s |\n", escapeMarkdownCell(req.Contact))
	}

	b.WriteString("\n## Description\n\n")
	b.WriteString(req.Description)
	b.WriteString("\n")

	if req.Steps != "" {
		b.WriteString("\n## Steps to Reproduce\n\n")
		b.WriteString(req.Steps)
		b.WriteString("\n")
	}

	if req.Diagnostics != "" {
		b.WriteString("\n<details>\n<summary>Sanitized Diagnostics</summary>\n\n```\n")
		b.WriteString(req.Diagnostics)
		b.WriteString("\n```\n</details>\n")
	}
	return b.String()
}

func escapeMarkdownCell(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.ReplaceAll(s, "|", "\\|")
}
