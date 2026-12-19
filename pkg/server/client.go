package server

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vault"
)

// Client is a thread-safe Go HTTP + SSE client for Gongjang Core's Server.
// It speaks the exact same wire protocol to both an integrated singleplayer
// localhost server and a remote multi-user enterprise deployment.
type Client struct {
	baseURL      string
	httpClient   *http.Client
	streamClient *http.Client

	mu          sync.RWMutex
	token       string
	user        *User
	vaultFormat vault.Format
}

// NewClient creates a new Client targeting baseURL (e.g. "http://127.0.0.1:8443").
func NewClient(baseURL string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout:   120 * time.Second,
			Transport: newPQHTTPTransport(),
		},
		streamClient: &http.Client{
			Timeout:   0, // Governed by request context for long-lived SSE streams.
			Transport: newPQHTTPTransport(),
		},
		vaultFormat: vault.DefaultFormat,
	}
}

// BaseURL returns the configured server base URL.
func (c *Client) BaseURL() string { return c.baseURL }

// SetHTTPClient replaces the underlying HTTP client used for unary RPCs.
func (c *Client) SetHTTPClient(hc *http.Client) {
	if hc != nil {
		c.httpClient = hc
	}
}

// SetVaultFormat configures the vault.Format used for client-side blind vault sealing/opening.
func (c *Client) SetVaultFormat(f vault.Format) {
	c.mu.Lock()
	c.vaultFormat = f
	c.mu.Unlock()
}

func (c *Client) getVaultFormat() vault.Format {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.vaultFormat
}

// SetToken configures the bearer session token used on authenticated requests.
func (c *Client) SetToken(token string) {
	c.mu.Lock()
	c.token = token
	c.mu.Unlock()
}

// Token returns the current bearer session token.
func (c *Client) Token() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token
}

// Close releases idle HTTP keep-alive connections held by this client.
func (c *Client) Close() {
	if c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
	if c.streamClient != nil {
		c.streamClient.CloseIdleConnections()
	}
}

// Health queries GET /api/v1/health.
func (c *Client) Health(ctx context.Context) (*HealthResponse, error) {
	var out HealthResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/health", nil, &out, false); err != nil {
		return nil, err
	}
	return &out, nil
}

// Login authenticates with username/password and stores the issued bearer token.
func (c *Client) Login(ctx context.Context, username, password string) (*LoginResponse, error) {
	var out LoginResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/login", LoginRequest{
		Username: username,
		Password: password,
	}, &out, false)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.token = out.Token
	u := out.User
	c.user = &u
	c.mu.Unlock()
	return &out, nil
}

// Me returns the authenticated User profile for the active session.
func (c *Client) Me(ctx context.Context) (*User, error) {
	var out User
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/me", nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// Logout revokes the active session token on the server and clears it locally.
func (c *Client) Logout(ctx context.Context) error {
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/logout", nil, nil, true)
	c.mu.Lock()
	c.token = ""
	c.user = nil
	c.mu.Unlock()
	return err
}

// ListProjects lists all projects hosted on the server.
func (c *Client) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	var resp struct {
		Projects []ProjectSummary `json:"projects"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/projects", nil, &resp, true); err != nil {
		return nil, err
	}
	return resp.Projects, nil
}

// CreateProject creates a new project room from a template or custom JSON document.
func (c *Client) CreateProject(ctx context.Context, req CreateProjectRequest) (*ProjectSnapshot, error) {
	var out ProjectSnapshot
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/projects", req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetSnapshot retrieves the current Document, RevisionID, and Presence map for projectID.
func (c *Client) GetSnapshot(ctx context.Context, projectID string) (*ProjectSnapshot, error) {
	var out ProjectSnapshot
	path := fmt.Sprintf("/api/v1/projects/%s", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// SubmitCommand submits an optimistic-concurrency CommandEnvelope to projectID.
// If BaseRevision is stale, the returned error is a *ConflictError.
func (c *Client) SubmitCommand(ctx context.Context, projectID string, env CommandEnvelope) (*CommandResult, error) {
	var out CommandResult
	path := fmt.Sprintf("/api/v1/projects/%s/commands", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodPost, path, env, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// Undo reverts the latest revision in projectID.
func (c *Client) Undo(ctx context.Context, projectID string) (*CommandResult, error) {
	var out CommandResult
	path := fmt.Sprintf("/api/v1/projects/%s/undo", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodPost, path, nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// Redo re-applies the most recently undone revision in projectID.
func (c *Client) Redo(ctx context.Context, projectID string) (*CommandResult, error) {
	var out CommandResult
	path := fmt.Sprintf("/api/v1/projects/%s/redo", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodPost, path, nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdatePresence broadcasts the caller's active mode and selected component to projectID.
func (c *Client) UpdatePresence(ctx context.Context, projectID string, p Presence) (*Presence, error) {
	var out Presence
	path := fmt.Sprintf("/api/v1/projects/%s/presence", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodPost, path, p, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetPresence returns the current active presences in projectID.
func (c *Client) GetPresence(ctx context.Context, projectID string) (map[string]Presence, error) {
	var resp struct {
		Presence map[string]Presence `json:"presence"`
	}
	path := fmt.Sprintf("/api/v1/projects/%s/presence", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp, true); err != nil {
		return nil, err
	}
	return resp.Presence, nil
}

// Compute executes a registered server-side compute domain against projectID's current snapshot.
func (c *Client) Compute(ctx context.Context, projectID string, domain ComputeDomain, params map[string]any) (*ComputeResult, error) {
	var out ComputeResult
	path := fmt.Sprintf("/api/v1/projects/%s/compute/%s", url.PathEscape(projectID), url.PathEscape(string(domain)))
	if err := c.doJSON(ctx, http.MethodPost, path, ComputeRequest{Params: params}, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListComputeJobs returns recent compute jobs and registered domains for projectID.
func (c *Client) ListComputeJobs(ctx context.Context, projectID string) ([]ComputeJobRecord, []ComputeDomain, error) {
	var resp struct {
		Domains []ComputeDomain    `json:"domains"`
		Jobs    []ComputeJobRecord `json:"jobs"`
	}
	path := fmt.Sprintf("/api/v1/projects/%s/compute/jobs", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp, true); err != nil {
		return nil, nil, err
	}
	return resp.Jobs, resp.Domains, nil
}

// GetComputeJob returns the status record for a specific compute job.
func (c *Client) GetComputeJob(ctx context.Context, projectID, jobID string) (*ComputeJobRecord, error) {
	var out ComputeJobRecord
	path := fmt.Sprintf("/api/v1/projects/%s/compute/jobs/%s", url.PathEscape(projectID), url.PathEscape(jobID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListBranches lists all VCS branches for projectID.
func (c *Client) ListBranches(ctx context.Context, projectID string) ([]VCSBranchInfo, error) {
	var resp struct {
		Branches []VCSBranchInfo `json:"branches"`
	}
	path := fmt.Sprintf("/api/v1/projects/%s/branches", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp, true); err != nil {
		return nil, err
	}
	if resp.Branches == nil {
		return []VCSBranchInfo{}, nil
	}
	return resp.Branches, nil
}

// CreateBranch creates a new named VCS branch on projectID.
func (c *Client) CreateBranch(ctx context.Context, projectID string, req CreateBranchRequest) (*VCSBranchInfo, error) {
	var out VCSBranchInfo
	path := fmt.Sprintf("/api/v1/projects/%s/branches", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodPost, path, req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteBranch removes a non-main branch from projectID.
func (c *Client) DeleteBranch(ctx context.Context, projectID, branch string) error {
	if !isValidBranchName(branch) {
		return &APIError{Code: "invalid_branch", Message: "invalid branch name", Status: http.StatusBadRequest}
	}
	path := fmt.Sprintf("/api/v1/projects/%s/branches/%s", url.PathEscape(projectID), escapeRefSegments(branch))
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil, true)
}

// ListTags lists all VCS tags for projectID.
func (c *Client) ListTags(ctx context.Context, projectID string) ([]VCSTagInfo, error) {
	var resp struct {
		Tags []VCSTagInfo `json:"tags"`
	}
	path := fmt.Sprintf("/api/v1/projects/%s/tags", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp, true); err != nil {
		return nil, err
	}
	if resp.Tags == nil {
		return []VCSTagInfo{}, nil
	}
	return resp.Tags, nil
}

// CreateTag creates a new named VCS tag on projectID.
func (c *Client) CreateTag(ctx context.Context, projectID string, req CreateTagRequest) (*VCSTagInfo, error) {
	var out VCSTagInfo
	path := fmt.Sprintf("/api/v1/projects/%s/tags", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodPost, path, req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteTag removes a tag from projectID.
func (c *Client) DeleteTag(ctx context.Context, projectID, tag string) error {
	if !isValidRefName(tag) {
		return &APIError{Code: "invalid_tag", Message: "invalid tag name", Status: http.StatusBadRequest}
	}
	path := fmt.Sprintf("/api/v1/projects/%s/tags/%s", url.PathEscape(projectID), escapeRefSegments(tag))
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil, true)
}

func escapeRefSegments(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// ListCommits returns the reverse-chronological commit log and head commit ID for a project branch.
func (c *Client) ListCommits(ctx context.Context, projectID, branch string, limit int) ([]VCSCommit, string, error) {
	q := url.Values{}
	if branch != "" {
		q.Set("branch", branch)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	path := fmt.Sprintf("/api/v1/projects/%s/commits", url.PathEscape(projectID))
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var resp struct {
		HeadCommitID string      `json:"head_commit_id"`
		Commits      []VCSCommit `json:"commits"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp, true); err != nil {
		return nil, "", err
	}
	if resp.Commits == nil {
		resp.Commits = []VCSCommit{}
	}
	return resp.Commits, resp.HeadCommitID, nil
}

// GetCommit retrieves a single VCSCommit by ID.
func (c *Client) GetCommit(ctx context.Context, projectID, commitID string) (*VCSCommit, error) {
	var out VCSCommit
	path := fmt.Sprintf("/api/v1/projects/%s/commits/%s", url.PathEscape(projectID), url.PathEscape(commitID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// DiffCommits returns the structured JSON-path diff between two commits, tags, or branch refs.
func (c *Client) DiffCommits(ctx context.Context, projectID, fromRef, toRef string) (*VCSDiffResponse, error) {
	q := url.Values{}
	q.Set("from", fromRef)
	q.Set("to", toRef)
	path := fmt.Sprintf("/api/v1/projects/%s/diff?%s", url.PathEscape(projectID), q.Encode())
	var out VCSDiffResponse
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// PushCommit pushes a commit to a project branch, auto-merging non-conflicting concurrent edits.
// On field-level conflicts, the returned error is a *MergeConflictError.
func (c *Client) PushCommit(ctx context.Context, projectID string, req CreateCommitRequest) (*CreateCommitResponse, error) {
	var out CreateCommitResponse
	path := fmt.Sprintf("/api/v1/projects/%s/commits", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodPost, path, req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// MergeBranch merges source_branch or source_commit into target_branch with optional conflict resolutions.
func (c *Client) MergeBranch(ctx context.Context, projectID string, req MergeBranchRequest) (*CreateCommitResponse, error) {
	var out CreateCommitResponse
	path := fmt.Sprintf("/api/v1/projects/%s/merge", url.PathEscape(projectID))
	if err := c.doJSON(ctx, http.MethodPost, path, req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateEncryptedVault seals plaintext client-side with password and uploads the opaque blob.
func (c *Client) CreateEncryptedVault(ctx context.Context, plaintext []byte, password string) (*BlindVaultSummary, error) {
	blob, err := c.getVaultFormat().Seal(plaintext, password)
	if err != nil {
		return nil, err
	}
	return c.CreateBlindVault(ctx, blob)
}

// CreateEncryptedVaultWithSecret seals plaintext client-side with a guarded SecretBuf and uploads the opaque blob.
func (c *Client) CreateEncryptedVaultWithSecret(ctx context.Context, plaintext []byte, secret *vault.SecretBuf) (*BlindVaultSummary, error) {
	blob, err := c.getVaultFormat().SealWithSecret(plaintext, secret)
	if err != nil {
		return nil, err
	}
	return c.CreateBlindVault(ctx, blob)
}

// CreateBlindVault uploads a pre-sealed opaque vault blob to POST /api/v1/vaults.
func (c *Client) CreateBlindVault(ctx context.Context, blob []byte) (*BlindVaultSummary, error) {
	var out BlindVaultSummary
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/vaults", CreateBlindVaultRequest{Ciphertext: blob}, &out, true)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateEncryptedVault seals plaintext client-side with password and replaces vaultID using OCC.
func (c *Client) UpdateEncryptedVault(ctx context.Context, vaultID string, expectedRev int64, plaintext []byte, password string) (*BlindVaultSummary, error) {
	blob, err := c.getVaultFormat().Seal(plaintext, password)
	if err != nil {
		return nil, err
	}
	return c.UpdateBlindVault(ctx, vaultID, expectedRev, blob)
}

// UpdateEncryptedVaultWithSecret seals plaintext client-side with secret and replaces vaultID using OCC.
func (c *Client) UpdateEncryptedVaultWithSecret(ctx context.Context, vaultID string, expectedRev int64, plaintext []byte, secret *vault.SecretBuf) (*BlindVaultSummary, error) {
	blob, err := c.getVaultFormat().SealWithSecret(plaintext, secret)
	if err != nil {
		return nil, err
	}
	return c.UpdateBlindVault(ctx, vaultID, expectedRev, blob)
}

// UpdateBlindVault uploads a pre-sealed opaque vault blob to PUT /api/v1/vaults/{id}.
func (c *Client) UpdateBlindVault(ctx context.Context, vaultID string, expectedRev int64, blob []byte) (*BlindVaultSummary, error) {
	var out BlindVaultSummary
	path := fmt.Sprintf("/api/v1/vaults/%s", url.PathEscape(vaultID))
	req := UpdateBlindVaultRequest{ExpectedRevision: expectedRev, Ciphertext: blob}
	if err := c.doJSON(ctx, http.MethodPut, path, req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// LoadEncryptedVault downloads vaultID and decrypts it strictly client-side with password.
func (c *Client) LoadEncryptedVault(ctx context.Context, vaultID, password string) ([]byte, int64, error) {
	rec, err := c.GetBlindVault(ctx, vaultID)
	if err != nil {
		return nil, 0, err
	}
	plain, err := c.getVaultFormat().Open(rec.Ciphertext, password)
	if err != nil {
		return nil, 0, err
	}
	return plain, rec.Revision, nil
}

// LoadEncryptedVaultWithSecret downloads vaultID and decrypts it strictly client-side with secret.
func (c *Client) LoadEncryptedVaultWithSecret(ctx context.Context, vaultID string, secret *vault.SecretBuf) ([]byte, int64, error) {
	rec, err := c.GetBlindVault(ctx, vaultID)
	if err != nil {
		return nil, 0, err
	}
	plain, err := c.getVaultFormat().OpenWithSecret(rec.Ciphertext, secret)
	if err != nil {
		return nil, 0, err
	}
	return plain, rec.Revision, nil
}

// GetBlindVault downloads the raw encrypted BlindVaultRecord for vaultID.
func (c *Client) GetBlindVault(ctx context.Context, vaultID string) (*BlindVaultRecord, error) {
	var out BlindVaultRecord
	path := fmt.Sprintf("/api/v1/vaults/%s", url.PathEscape(vaultID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListEncryptedVaults lists opaque blind vault summaries hosted on the server.
func (c *Client) ListEncryptedVaults(ctx context.Context) ([]BlindVaultSummary, error) {
	var resp struct {
		Vaults []BlindVaultSummary `json:"vaults"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/vaults", nil, &resp, true); err != nil {
		return nil, err
	}
	if resp.Vaults == nil {
		return []BlindVaultSummary{}, nil
	}
	return resp.Vaults, nil
}

// DeleteEncryptedVault removes vaultID from the server.
func (c *Client) DeleteEncryptedVault(ctx context.Context, vaultID string) error {
	path := fmt.Sprintf("/api/v1/vaults/%s", url.PathEscape(vaultID))
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil, true)
}

// SetVaultCollaborators replaces the authorized collaborator user ID allowlist on a blind vault (owner-only).
func (c *Client) SetVaultCollaborators(ctx context.Context, vaultID string, collaborators []string) ([]string, error) {
	var resp struct {
		Collaborators []string `json:"collaborators"`
	}
	path := fmt.Sprintf("/api/v1/vaults/%s/collaborators", url.PathEscape(vaultID))
	if err := c.doJSON(ctx, http.MethodPut, path, SetVaultCollaboratorsRequest{Collaborators: collaborators}, &resp, true); err != nil {
		return nil, err
	}
	if resp.Collaborators == nil {
		return []string{}, nil
	}
	return resp.Collaborators, nil
}

// ListVaultBranches lists opaque commit branches for a blind vault.
func (c *Client) ListVaultBranches(ctx context.Context, vaultID string) ([]VCSBranchInfo, error) {
	var resp struct {
		Branches []VCSBranchInfo `json:"branches"`
	}
	path := fmt.Sprintf("/api/v1/vaults/%s/branches", url.PathEscape(vaultID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp, true); err != nil {
		return nil, err
	}
	if resp.Branches == nil {
		return []VCSBranchInfo{}, nil
	}
	return resp.Branches, nil
}

// ListVaultCommits lists opaque commit summaries for a blind vault branch.
func (c *Client) ListVaultCommits(ctx context.Context, vaultID, branch string, limit int) ([]EncryptedVaultCommit, string, error) {
	q := url.Values{}
	if branch != "" {
		q.Set("branch", branch)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	path := fmt.Sprintf("/api/v1/vaults/%s/commits", url.PathEscape(vaultID))
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var resp struct {
		HeadCommitID string                 `json:"head_commit_id"`
		Commits      []EncryptedVaultCommit `json:"commits"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp, true); err != nil {
		return nil, "", err
	}
	if resp.Commits == nil {
		resp.Commits = []EncryptedVaultCommit{}
	}
	return resp.Commits, resp.HeadCommitID, nil
}

// PushVaultCommit uploads a single pre-encrypted commit blob to a blind vault branch.
func (c *Client) PushVaultCommit(ctx context.Context, vaultID string, req PushVaultCommitRequest) (*PushVaultCommitResponse, error) {
	var out PushVaultCommitResponse
	path := fmt.Sprintf("/api/v1/vaults/%s/commits", url.PathEscape(vaultID))
	if err := c.doJSON(ctx, http.MethodPost, path, req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// PushEncryptedVaultWithAutoMerge seals localJSON client-side and pushes it to a blind vault branch.
// If the server returns 409 Conflict because another collaborator pushed concurrently, the client
// decrypts the LCA and remote head locally in RAM using secret, runs Merge3Way(lca, local, remote),
// optionally runs finalize on the merged JSON, re-seals with a fresh salt and nonce, and pushes a
// 2-parent merge commit. True field-level conflicts return *MergeConflictError without exposing plaintext.
func (c *Client) PushEncryptedVaultWithAutoMerge(
	ctx context.Context,
	vaultID string,
	branch string,
	baseCommitID string,
	localJSON []byte,
	secret *vault.SecretBuf,
	finalize func(merged []byte) ([]byte, error),
) (*PushVaultCommitResponse, error) {
	if branch == "" {
		branch = "main"
	}
	if len(bytes.TrimSpace(localJSON)) == 0 {
		return nil, errors.New("client: empty local JSON payload")
	}

	vfmt := c.getVaultFormat()
	blob, err := vfmt.SealWithSecret(localJSON, secret)
	if err != nil {
		return nil, fmt.Errorf("client: seal local vault payload: %w", err)
	}

	resp, err := c.PushVaultCommit(ctx, vaultID, PushVaultCommitRequest{
		Branch:     branch,
		ParentID:   baseCommitID,
		Ciphertext: blob,
	})
	if err == nil {
		return resp, nil
	}

	const maxMergeAttempts = 3
	for range maxMergeAttempts {
		var vce *VaultCommitConflictError
		if !errors.As(err, &vce) {
			return nil, err
		}

		lcaJSON, lcaErr := vfmt.OpenWithSecret(vce.LCACiphertext, secret)
		if lcaErr != nil {
			return nil, fmt.Errorf("client: decrypt vault LCA commit %s: %w", vce.LCACommitID, lcaErr)
		}
		remoteJSON, headErr := vfmt.OpenWithSecret(vce.HeadCiphertext, secret)
		if headErr != nil {
			clear(lcaJSON)
			return nil, fmt.Errorf("client: decrypt vault head commit %s: %w", vce.HeadCommitID, headErr)
		}

		mergeRes, mergeErr := Merge3Way(lcaJSON, localJSON, remoteJSON)
		clear(lcaJSON)
		clear(remoteJSON)
		if mergeErr != nil {
			return nil, fmt.Errorf("client: local 3-way merge: %w", mergeErr)
		}
		if len(mergeRes.Conflicts) > 0 {
			return nil, &MergeConflictError{
				Code:           "merge_conflict",
				Message:        fmt.Sprintf("local encrypted vault merge found %d conflict(s)", len(mergeRes.Conflicts)),
				Branch:         branch,
				BaseCommitID:   vce.LCACommitID,
				OursCommitID:   baseCommitID,
				TheirsCommitID: vce.HeadCommitID,
				Conflicts:      mergeRes.Conflicts,
			}
		}

		mergedPayload := mergeRes.Merged
		if finalize != nil {
			mergedPayload, err = finalize(mergedPayload)
			if err != nil {
				return nil, fmt.Errorf("client: finalize merged vault payload: %w", err)
			}
		}

		mergedBlob, err := vfmt.SealWithSecret(mergedPayload, secret)
		clear(mergedPayload)
		if err != nil {
			return nil, fmt.Errorf("client: re-seal merged vault payload: %w", err)
		}

		pushResp, pushErr := c.PushVaultCommit(ctx, vaultID, PushVaultCommitRequest{
			Branch:     branch,
			ParentID:   vce.HeadCommitID,
			ParentID2:  baseCommitID,
			Ciphertext: mergedBlob,
		})
		if pushErr == nil {
			pushResp.AutoMerged = true
			return pushResp, nil
		}
		err = pushErr
	}
	return nil, err
}

// SubscribeEvents connects to GET /api/v1/projects/{id}/events and streams live SSE
// events into handler until ctx is cancelled or the server closes the connection.
func (c *Client) SubscribeEvents(ctx context.Context, projectID string, handler func(SSEEvent)) error {
	return c.subscribeEvents(ctx, projectID, handler, nil)
}

// SubscribeEventsReady behaves like SubscribeEvents but closes readyCh immediately
// once the HTTP SSE stream headers are established and the server has subscribed the client.
func (c *Client) SubscribeEventsReady(ctx context.Context, projectID string, readyCh chan<- struct{}, handler func(SSEEvent)) error {
	return c.subscribeEvents(ctx, projectID, handler, readyCh)
}

func (c *Client) subscribeEvents(ctx context.Context, projectID string, handler func(SSEEvent), readyCh chan<- struct{}) error {
	endpoint := fmt.Sprintf("%s/api/v1/projects/%s/events", c.baseURL, url.PathEscape(projectID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if tok := c.Token(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := c.streamClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return parseErrorResponse(resp)
	}

	if readyCh != nil {
		close(readyCh)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var dataLines []string
	flushEvent := func() {
		if len(dataLines) == 0 {
			return
		}
		joined := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		var ev SSEEvent
		if err := fastjson.Unmarshal([]byte(joined), &ev); err == nil && handler != nil {
			handler(ev)
		}
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			flushEvent()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	flushEvent()

	if ctx.Err() != nil {
		return nil
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	return nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any, requireAuth bool) error {
	var rdr io.Reader
	if body != nil {
		raw, err := fastjson.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if requireAuth {
		if tok := c.Token(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseErrorResponse(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxVaultBodyBytes))
	if err != nil {
		return err
	}
	return fastjson.Unmarshal(raw, out)
}

func parseErrorResponse(resp *http.Response) error {
	limit := int64(1 << 20)
	if resp.StatusCode == http.StatusConflict {
		limit = maxVaultBodyBytes * 2
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
	if resp.StatusCode == http.StatusConflict {
		var vce VaultCommitConflictError
		if err := fastjson.Unmarshal(raw, &vce); err == nil && vce.Code == "vault_commit_conflict" {
			return &vce
		}
		var mce MergeConflictError
		if err := fastjson.Unmarshal(raw, &mce); err == nil && mce.Code == "merge_conflict" {
			return &mce
		}
		var ce ConflictError
		if err := fastjson.Unmarshal(raw, &ce); err == nil && ce.CurrentRevision != "" {
			return &ce
		}
	}
	var ae APIError
	if err := fastjson.Unmarshal(raw, &ae); err == nil && ae.Message != "" {
		if ae.Status == 0 {
			ae.Status = resp.StatusCode
		}
		return &ae
	}
	return &APIError{
		Code:    http.StatusText(resp.StatusCode),
		Message: strings.TrimSpace(string(raw)),
		Status:  resp.StatusCode,
	}
}
