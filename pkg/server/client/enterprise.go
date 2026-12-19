package client

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	coresrv "github.com/NullPunktsystems/Gongjang-core/pkg/server"
)

const (
	// DefaultHTTPTimeout is the default timeout for enterprise REST calls.
	DefaultHTTPTimeout = 30 * time.Second
	// MaxResponseSize bounds JSON response payloads read from the collab server.
	MaxResponseSize = 16 << 20
)

// ErrNotConnected indicates no optional Collab Server is attached.
// Local offline workflows remain unrestricted when this is returned.
var ErrNotConnected = errors.New("enterprise: collab server not connected")

// SignOffDigestBundle holds computed SHA-256 digests for a frozen STEP + TDP bundle.
type SignOffDigestBundle struct {
	ProjectID    string `json:"project_id"`
	Revision     string `json:"revision"`
	StepSHA256   string `json:"step_sha256"`
	TDPSHA256    string `json:"tdp_sha256"`
	BundleSHA256 string `json:"bundle_sha256"`
	StepBytes    int    `json:"step_bytes"`
	TDPBytes     int    `json:"tdp_bytes"`
}

// Option configures an EnterpriseClient.
type Option func(*EnterpriseClient)

// WithHTTPClient overrides the HTTP client used for supplementary REST endpoints.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *EnterpriseClient) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithProjectIDResolver configures a callback returning the active project ID
// whenever callers pass an empty projectID argument.
func WithProjectIDResolver(fn func() string) Option {
	return func(c *EnterpriseClient) {
		c.projectIDFn = fn
	}
}

// EnterpriseClient is a pure-Go (CGO_ENABLED=0, zero Gio) REST/vault/VCS/sign-off
// client for Nullpunkt Collab Server governance, reviews, audit logs, design sign-offs,
// and SHA-256-verified organization component libraries.
type EnterpriseClient struct {
	base        *coresrv.Client
	httpClient  *http.Client
	projectIDFn func() string
}

// NewEnterpriseClient constructs an EnterpriseClient wrapping base.
func NewEnterpriseClient(base *coresrv.Client, opts ...Option) *EnterpriseClient {
	c := &EnterpriseClient{
		base:       base,
		httpClient: &http.Client{Timeout: DefaultHTTPTimeout},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Available reports whether a Collab Server client is attached and configured.
func (c *EnterpriseClient) Available() bool {
	return c != nil && c.base != nil && strings.TrimSpace(c.base.BaseURL()) != ""
}

// Base returns the underlying Gongjang-core server client.
func (c *EnterpriseClient) Base() *coresrv.Client {
	if c == nil {
		return nil
	}
	return c.base
}

// ProjectID returns the active project ID resolved via WithProjectIDResolver or "default".
func (c *EnterpriseClient) ProjectID() string {
	if c != nil && c.projectIDFn != nil {
		if id := strings.TrimSpace(c.projectIDFn()); id != "" {
			return id
		}
	}
	return "default"
}

func (c *EnterpriseClient) resolveProjectID(projectID string) string {
	if id := strings.TrimSpace(projectID); id != "" {
		return id
	}
	return c.ProjectID()
}

func (c *EnterpriseClient) doJSON(ctx context.Context, method, path string, out any) error {
	if !c.Available() {
		return ErrNotConnected
	}
	base := strings.TrimRight(c.base.BaseURL(), "/")
	req, err := http.NewRequestWithContext(ctx, method, base+path, nil)
	if err != nil {
		return fmt.Errorf("enterprise: build request: %w", err)
	}
	if tok := c.base.Token(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	hc := c.httpClient
	if hc == nil {
		hc = &http.Client{Timeout: DefaultHTTPTimeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("enterprise: http %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseSize+1))
	if err != nil {
		return fmt.Errorf("enterprise: read response: %w", err)
	}
	if int64(len(body)) > MaxResponseSize {
		return fmt.Errorf("enterprise: response exceeded maximum size of %d bytes", MaxResponseSize)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr coresrv.APIError
		if fastjson.Unmarshal(body, &apiErr) == nil && apiErr.Message != "" {
			return fmt.Errorf("enterprise (%d %s): %s", resp.StatusCode, apiErr.Code, apiErr.Message)
		}
		return fmt.Errorf("enterprise: server returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil && len(body) > 0 {
		if err := fastjson.Unmarshal(body, out); err != nil {
			return fmt.Errorf("enterprise: decode response: %w", err)
		}
	}
	return nil
}

// GetProjectGovernance fetches RBAC branch-protection settings for projectID.
func (c *EnterpriseClient) GetProjectGovernance(ctx context.Context, projectID string) (*coresrv.ProjectGovernanceConfig, error) {
	pid := c.resolveProjectID(projectID)
	var out coresrv.ProjectGovernanceConfig
	path := "/api/v1/projects/" + url.PathEscape(pid) + "/governance"
	if err := c.doJSON(ctx, http.MethodGet, path, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetProjectGovernance updates protected-main branch governance for projectID.
func (c *EnterpriseClient) SetProjectGovernance(ctx context.Context, projectID string, protectedMain bool) (*coresrv.ProjectGovernanceConfig, error) {
	if !c.Available() {
		return nil, ErrNotConnected
	}
	return c.base.SetProjectGovernance(ctx, c.resolveProjectID(projectID), protectedMain)
}

// ListReviews fetches branch review requests for projectID with optional status filter.
func (c *EnterpriseClient) ListReviews(ctx context.Context, projectID, statusFilter string) ([]coresrv.ReviewRequest, error) {
	pid := c.resolveProjectID(projectID)
	path := "/api/v1/projects/" + url.PathEscape(pid) + "/reviews"
	if sf := strings.TrimSpace(statusFilter); sf != "" {
		path += "?status=" + url.QueryEscape(sf)
	}
	var resp struct {
		Reviews []coresrv.ReviewRequest `json:"reviews"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, &resp); err != nil {
		return nil, err
	}
	return resp.Reviews, nil
}

// CreateReview opens a branch review request on projectID.
func (c *EnterpriseClient) CreateReview(ctx context.Context, projectID string, req coresrv.CreateReviewRequestInput) (*coresrv.ReviewRequest, error) {
	if !c.Available() {
		return nil, ErrNotConnected
	}
	return c.base.CreateReview(ctx, c.resolveProjectID(projectID), req)
}

// DecideReview submits an approval or rejection decision for reviewID.
func (c *EnterpriseClient) DecideReview(ctx context.Context, projectID, reviewID string, req coresrv.ReviewDecisionInput) (*coresrv.ReviewRequest, error) {
	if !c.Available() {
		return nil, ErrNotConnected
	}
	return c.base.DecideReview(ctx, c.resolveProjectID(projectID), reviewID, req)
}

// MergeApprovedReview merges an approved review into its target branch.
func (c *EnterpriseClient) MergeApprovedReview(ctx context.Context, projectID, reviewID string) (*coresrv.ReviewRequest, error) {
	if !c.Available() {
		return nil, ErrNotConnected
	}
	return c.base.MergeApprovedReview(ctx, c.resolveProjectID(projectID), reviewID)
}

// FetchAuditLog downloads the tamper-evident audit log in "json" or "csv" format.
// For "json", it also decodes the envelope and verifies the SHA-256 hash chain client-side.
func (c *EnterpriseClient) FetchAuditLog(ctx context.Context, format, projectID string) ([]byte, *coresrv.AuditExportEnvelope, bool, error) {
	if !c.Available() {
		return nil, nil, false, ErrNotConnected
	}
	fmtNorm := strings.ToLower(strings.TrimSpace(format))
	if fmtNorm == "" {
		fmtNorm = "json"
	}
	raw, err := c.base.ExportAuditLog(ctx, fmtNorm, strings.TrimSpace(projectID))
	if err != nil {
		return nil, nil, false, err
	}
	if fmtNorm != "json" {
		return raw, nil, true, nil
	}
	var env coresrv.AuditExportEnvelope
	if err := fastjson.Unmarshal(raw, &env); err != nil {
		return raw, nil, false, fmt.Errorf("enterprise: decode audit envelope: %w", err)
	}
	chainValid := env.ChainValid && coresrv.VerifyAuditChain(env.Events) == nil
	return raw, &env, chainValid, nil
}

// RecordDesignSignOff submits a signed design sign-off envelope to the Collab Server.
func (c *EnterpriseClient) RecordDesignSignOff(ctx context.Context, projectID string, env coresrv.DesignSignOffEnvelope) (*coresrv.DesignSignOffEnvelope, error) {
	if !c.Available() {
		return nil, ErrNotConnected
	}
	return c.base.RecordDesignSignOff(ctx, c.resolveProjectID(projectID), env)
}

// ListDesignSignOffs lists recorded design sign-offs for projectID.
func (c *EnterpriseClient) ListDesignSignOffs(ctx context.Context, projectID string) ([]coresrv.DesignSignOffEnvelope, error) {
	if !c.Available() {
		return nil, ErrNotConnected
	}
	return c.base.ListDesignSignOffs(ctx, c.resolveProjectID(projectID))
}

// ListOrgLibraryItems lists versioned organization library summaries.
func (c *EnterpriseClient) ListOrgLibraryItems(ctx context.Context, category coresrv.LibraryCategory) ([]coresrv.OrgLibraryEntry, error) {
	if !c.Available() {
		return nil, ErrNotConnected
	}
	return c.base.ListLibraryItems(ctx, category)
}

// FetchOrgLibraryItem fetches a pinned or latest library entry and verifies its SHA-256 digest.
func (c *EnterpriseClient) FetchOrgLibraryItem(ctx context.Context, category coresrv.LibraryCategory, slug, version string) (*coresrv.OrgLibraryEntry, error) {
	if !c.Available() {
		return nil, ErrNotConnected
	}
	entry, err := c.base.GetLibraryItem(ctx, category, slug, version)
	if err != nil {
		return nil, err
	}
	if err := coresrv.VerifyLibraryEntrySHA256(*entry); err != nil {
		return nil, err
	}
	return entry, nil
}

// ComputeSignOffDigestsFromBytes computes canonical STEP + TDP + bundle SHA-256 digests.
func ComputeSignOffDigestsFromBytes(projectID, revision string, stepBytes, tdpBytes []byte) *SignOffDigestBundle {
	stepSHA, tdpSHA, bundleSHA := coresrv.ComputeBundleDigestsFromBytes(stepBytes, tdpBytes)
	return &SignOffDigestBundle{
		ProjectID:    strings.TrimSpace(projectID),
		Revision:     strings.TrimSpace(revision),
		StepSHA256:   stepSHA,
		TDPSHA256:    tdpSHA,
		BundleSHA256: bundleSHA,
		StepBytes:    len(stepBytes),
		TDPBytes:     len(tdpBytes),
	}
}

// SignDesignBundleLocal signs STEP + TDP digests with an Ed25519 private key.
func SignDesignBundleLocal(priv ed25519.PrivateKey, in coresrv.SignDesignBundleInput) (coresrv.DesignSignOffEnvelope, error) {
	return coresrv.SignDesignBundle(priv, in)
}

// VerifyDesignSignOffLocal verifies a sign-off envelope against expected digests and trusted key.
func VerifyDesignSignOffLocal(env coresrv.DesignSignOffEnvelope, expectedStepSHA, expectedTDPSHA string, trustedPub ed25519.PublicKey) error {
	return coresrv.VerifyDesignSignOff(env, expectedStepSHA, expectedTDPSHA, trustedPub)
}

// ValidateCivilianStandard rejects non-civilian drawing standard strings.
func ValidateCivilianStandard(std string) error {
	if strings.Contains(strings.ToUpper(strings.TrimSpace(std)), "MIL-"+"DTL") {
		return errors.New("enterprise: only civilian ASME Y14.5 / ISO 128 templates are permitted")
	}
	return nil
}
