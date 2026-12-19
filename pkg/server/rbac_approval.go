package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// ReviewStatus tracks the lifecycle of a revision review request targeting a protected branch.
type ReviewStatus string

const (
	ReviewStatusOpen     ReviewStatus = "open"
	ReviewStatusApproved ReviewStatus = "approved"
	ReviewStatusRejected ReviewStatus = "rejected"
	ReviewStatusMerged   ReviewStatus = "merged"
)

// ReviewRequest represents a branch review & approval request (#156).
type ReviewRequest struct {
	ID             string       `json:"id"`
	ProjectID      string       `json:"project_id"`
	SourceBranch   string       `json:"source_branch"`
	SourceCommitID string       `json:"source_commit_id"`
	TargetBranch   string       `json:"target_branch"`
	Title          string       `json:"title"`
	Description    string       `json:"description,omitempty"`
	AuthorID       string       `json:"author_id"`
	AuthorUsername string       `json:"author_username"`
	Status         ReviewStatus `json:"status"`
	ReviewerID     string       `json:"reviewer_id,omitempty"`
	ReviewComment  string       `json:"review_comment,omitempty"`
	MergeCommitID  string       `json:"merge_commit_id,omitempty"`
	CreatedAt      time.Time    `json:"created_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
}

// CreateReviewRequestInput is the payload for POST /api/v1/projects/{id}/reviews.
type CreateReviewRequestInput struct {
	SourceBranch string `json:"source_branch"`
	TargetBranch string `json:"target_branch,omitempty"`
	Title        string `json:"title"`
	Description  string `json:"description,omitempty"`
}

// ReviewDecisionInput is the payload for POST /api/v1/projects/{id}/reviews/{review_id}/decision.
type ReviewDecisionInput struct {
	Decision  string `json:"decision"` // "approved" or "rejected"
	Comment   string `json:"comment,omitempty"`
	AutoMerge bool   `json:"auto_merge,omitempty"`
}

// ProjectGovernanceConfig represents per-project RBAC branch protection settings.
type ProjectGovernanceConfig struct {
	ProjectID     string `json:"project_id"`
	ProtectedMain bool   `json:"protected_main"`
}

func (s *Server) nowUTC() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Server) initEnterpriseGovernance() error {
	var auditPath, libDir string
	if s.cfg.DataDir != "" {
		auditPath = filepath.Join(s.cfg.DataDir, "audit_log.jsonl")
		libDir = filepath.Join(s.cfg.DataDir, "org_library")
	}
	al, err := NewAuditLog(auditPath, s.nowUTC)
	if err != nil {
		return err
	}
	s.audit = al

	lib, err := newOrgLibraryStore(libDir, s.nowUTC)
	if err != nil {
		return err
	}
	s.library = lib

	s.ciAuth = newCIAuthState(s.cfg.CIServiceSigningKey, s.cfg.CIServicePublicKeys, s.cfg.LTSPolicy, s.nowUTC)

	s.signOffKeys = make(map[string]ed25519.PublicKey)
	for k, pub := range s.cfg.TrustedSignOffKeys {
		if len(pub) == ed25519.PublicKeySize {
			cp := make(ed25519.PublicKey, ed25519.PublicKeySize)
			copy(cp, pub)
			s.signOffKeys[strings.TrimSpace(k)] = cp
		}
	}

	if !s.cfg.LocalPeerMode && s.cfg.DelegatedOrgCert != nil && len(s.cfg.DelegatedOrgPrivKey) == ed25519.PrivateKeySize && len(s.cfg.DelegatedRootPubKey) == ed25519.PublicKeySize {
		alloc, err := NewDelegatedSeatAllocator(*s.cfg.DelegatedOrgCert, s.cfg.DelegatedOrgPrivKey, s.cfg.DelegatedRootPubKey, s.nowUTC)
		if err != nil {
			return err
		}
		s.delegatedSeats = alloc
	}
	return nil
}

func (s *Server) enterpriseOnly(next http.HandlerFunc) http.HandlerFunc {
	if !s.cfg.LocalPeerMode {
		return next
	}
	return s.handleEnterpriseEndpointDisabled
}

func (s *Server) handleEnterpriseEndpointDisabled(w http.ResponseWriter, _ *http.Request) {
	writeAPIError(w, http.StatusForbidden, ErrCodeEnterpriseRequired, "endpoint requires an Enterprise hosted collaboration server (disabled in local-peer mode)")
}

func (s *Server) registerEnterpriseRoutes() {
	// #156 RBAC Governance, Review Requests, and Tamper-Evident Audit Export
	s.mux.HandleFunc("GET /api/v1/projects/{id}/governance", s.enterpriseOnly(s.withAuth(s.handleGetProjectGovernance)))
	s.mux.HandleFunc("PUT /api/v1/projects/{id}/governance", s.enterpriseOnly(s.withAuth(s.handlePutProjectGovernance)))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/reviews", s.enterpriseOnly(s.withAuth(s.handleListReviews)))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/reviews", s.enterpriseOnly(s.withAuth(s.handleCreateReview)))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/reviews/{review_id}", s.enterpriseOnly(s.withAuth(s.handleGetReview)))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/reviews/{review_id}/decision", s.enterpriseOnly(s.withAuth(s.handleReviewDecision)))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/reviews/{review_id}/merge", s.enterpriseOnly(s.withAuth(s.handleMergeApprovedReview)))
	s.mux.HandleFunc("GET /api/v1/audit/export", s.enterpriseOnly(s.handleAuditExport))

	// #157 Cryptographic Design Sign-Off
	s.mux.HandleFunc("GET /api/v1/projects/{id}/signoffs", s.enterpriseOnly(s.withAuth(s.handleListProjectSignOffs)))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/signoffs", s.enterpriseOnly(s.withAuth(s.handleRecordProjectSignOff)))
	s.mux.HandleFunc("POST /api/v1/signoff/verify", s.enterpriseOnly(s.handleVerifySignOffHTTP))
	s.mux.HandleFunc("POST /api/v1/signoffs/verify", s.enterpriseOnly(s.handleVerifySignOffHTTP))

	// #158 Centrally Versioned Org Component, Airfoil & Template Libraries
	s.mux.HandleFunc("POST /api/v1/library/items", s.enterpriseOnly(s.withAuth(s.handlePublishLibraryItem)))
	s.mux.HandleFunc("GET /api/v1/library/items", s.enterpriseOnly(s.handleListLibraryItems))
	s.mux.HandleFunc("GET /api/v1/library/items/{category}/{slug}", s.enterpriseOnly(s.handleListLibraryItemVersions))
	s.mux.HandleFunc("GET /api/v1/library/items/{category}/{slug}/versions/{version}", s.enterpriseOnly(s.handleGetLibraryItemVersion))

	// #159 Headless CI Service Tokens, LTS Pinning & SSO/SCIM/OIDC Hooks
	s.mux.HandleFunc("GET /api/v1/ci/lts", s.enterpriseOnly(s.handleGetCILTS))
	s.mux.HandleFunc("GET /api/v1/ci/verify", s.enterpriseOnly(s.RequireCIScope("ci:sweep", s.handleVerifyCITokenHTTP)))
	s.mux.HandleFunc("POST /api/v1/ci/verify", s.enterpriseOnly(s.RequireCIScope("ci:sweep", s.handleVerifyCITokenHTTP)))
	s.mux.HandleFunc("POST /api/v1/ci/tokens", s.enterpriseOnly(s.withAuth(s.handleMintCIToken)))
	s.mux.HandleFunc("POST /api/v1/ci/tokens/{token_id}/revoke", s.enterpriseOnly(s.withAuth(s.handleRevokeCIToken)))
	s.mux.HandleFunc("POST /api/v1/auth/sso", s.enterpriseOnly(s.handleSSOLogin))
	s.mux.HandleFunc("POST /api/v1/scim/v2/Users", s.enterpriseOnly(s.handleSCIMUpsertUser))
	s.mux.HandleFunc("PATCH /api/v1/scim/v2/Users/{username}", s.enterpriseOnly(s.handleSCIMPatchUser))

	// Delegated-Ed25519 Air-Gapped 3-Tier Seat Lease Chain
	s.mux.HandleFunc("POST /api/v1/seats/delegated/lease", s.enterpriseOnly(s.withAuthNoSeat(s.handleAcquireDelegatedSeatLease)))
	s.mux.HandleFunc("DELETE /api/v1/seats/delegated/lease/{seat_id}", s.enterpriseOnly(s.withAuthNoSeat(s.handleReleaseDelegatedSeatLease)))
	s.mux.HandleFunc("POST /api/v1/seats/delegated/verify", s.enterpriseOnly(s.handleVerifyDelegatedSeatHTTP))
}

// AuditLog returns the server's hash-chained audit ledger.
func (s *Server) AuditLog() *AuditLog { return s.audit }

// SetProjectProtectedMain enables or disables Lead-Reviewer branch protection on projectID's main branch.
func (s *Server) SetProjectProtectedMain(projectID string, enabled bool) error {
	rm, ok := s.getRoom(projectID)
	if !ok {
		return fmt.Errorf("server: project %q not found", projectID)
	}
	rm.mu.Lock()
	rm.protectedMain = enabled
	rm.mu.Unlock()
	return nil
}

func (s *Server) isRoomMainProtected(rm *projectRoom) bool {
	if s.cfg.RequireProtectedMain {
		return true
	}
	if rm == nil {
		return false
	}
	rm.mu.RLock()
	protected := rm.protectedMain
	rm.mu.RUnlock()
	return protected
}

// checkProtectedMainWrite enforces that direct writes/merges onto protected "main"
// are restricted to Lead-Reviewer / Lead / Admin roles when RBAC governance is enabled.
// Must NOT be called while holding rm.mu.
func (s *Server) checkProtectedMainWrite(w http.ResponseWriter, rm *projectRoom, branch string, sess *Session, action string) bool {
	if branch != "" && branch != "main" {
		return true
	}
	if !s.isRoomMainProtected(rm) {
		return true
	}
	if sess != nil && sess.User.Role.CanApproveMain() {
		return true
	}
	var u User
	if sess != nil {
		u = sess.User
	}
	projID := ""
	if rm != nil {
		projID = rm.id
	}
	s.recordAudit(u, action, projID, "main", "deny", map[string]string{
		"reason": "protected_main_requires_lead_reviewer",
	})
	writeAPIError(w, http.StatusForbidden, "protected_branch_forbidden", fmt.Sprintf(
		"role %q cannot write directly to protected branch \"main\"; push a feature branch and open a Lead-Reviewer review request",
		u.Role,
	))
	return false
}

func (s *Server) handleGetProjectGovernance(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	writeJSON(w, http.StatusOK, ProjectGovernanceConfig{
		ProjectID:     rm.id,
		ProtectedMain: s.isRoomMainProtected(rm),
	})
}

func (s *Server) handlePutProjectGovernance(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanApproveMain() {
		s.recordAudit(sess.User, "governance.update", r.PathValue("id"), "protected_main", "deny", map[string]string{"reason": "lead_reviewer_required"})
		writeAPIError(w, http.StatusForbidden, "lead_reviewer_required", "only Lead-Reviewer or Admin may update branch protection")
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	var req ProjectGovernanceConfig
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	rm.mu.Lock()
	rm.protectedMain = req.ProtectedMain
	rm.mu.Unlock()

	stateStr := "false"
	if req.ProtectedMain {
		stateStr = "true"
	}
	s.recordAudit(sess.User, "governance.update", rm.id, "protected_main", "allow", map[string]string{"protected_main": stateStr})
	writeJSON(w, http.StatusOK, ProjectGovernanceConfig{
		ProjectID:     rm.id,
		ProtectedMain: s.isRoomMainProtected(rm),
	})
}

func cloneReview(rr *ReviewRequest) ReviewRequest {
	return *rr
}

func (s *Server) handleListReviews(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	statusFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	rm.mu.RLock()
	list := make([]ReviewRequest, 0, len(rm.reviewOrder))
	for _, revID := range rm.reviewOrder {
		rr, exists := rm.reviews[revID]
		if !exists {
			continue
		}
		if statusFilter != "" && string(rr.Status) != statusFilter {
			continue
		}
		list = append(list, cloneReview(rr))
	}
	rm.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"reviews": list})
}

func (s *Server) handleGetReview(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	revID := strings.TrimSpace(r.PathValue("review_id"))
	rm.mu.RLock()
	rr, exists := rm.reviews[revID]
	if !exists {
		rm.mu.RUnlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("review %q not found", revID))
		return
	}
	out := cloneReview(rr)
	rm.mu.RUnlock()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateReview(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		s.recordAudit(sess.User, "review.open", r.PathValue("id"), "", "deny", map[string]string{"reason": "read_only_role"})
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot open review requests", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	var req CreateReviewRequestInput
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	src := strings.TrimSpace(req.SourceBranch)
	dst := strings.TrimSpace(req.TargetBranch)
	if dst == "" {
		dst = "main"
	}
	title := strings.TrimSpace(req.Title)
	if !isValidBranchName(src) || !isValidBranchName(dst) {
		writeAPIError(w, http.StatusBadRequest, "invalid_branch", "source_branch and target_branch must be valid branch names")
		return
	}
	if src == dst {
		writeAPIError(w, http.StatusBadRequest, "same_branch", "source_branch and target_branch must differ")
		return
	}
	if title == "" {
		title = fmt.Sprintf("Merge %s into %s", src, dst)
	}
	now := s.nowUTC()

	rm.mu.Lock()
	srcHead, srcOK := rm.vcs.branches[src]
	_, dstOK := rm.vcs.branches[dst]
	if !srcOK {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("source branch %q not found", src))
		return
	}
	if !dstOK {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("target branch %q not found", dst))
		return
	}
	revID := fmt.Sprintf("rr_%04d", len(rm.reviewOrder)+1)
	rr := &ReviewRequest{
		ID:             revID,
		ProjectID:      rm.id,
		SourceBranch:   src,
		SourceCommitID: srcHead,
		TargetBranch:   dst,
		Title:          title,
		Description:    strings.TrimSpace(req.Description),
		AuthorID:       sess.User.ID,
		AuthorUsername: sess.User.Username,
		Status:         ReviewStatusOpen,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	rm.reviews[revID] = rr
	rm.reviewOrder = append(rm.reviewOrder, revID)
	out := cloneReview(rr)
	rm.mu.Unlock()

	s.recordAudit(sess.User, "review.open", rm.id, revID, "allow", map[string]string{
		"source_branch": src,
		"target_branch": dst,
		"source_commit": srcHead,
	})
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleReviewDecision(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanApproveMain() {
		s.recordAudit(sess.User, "review.decision", r.PathValue("id"), r.PathValue("review_id"), "deny", map[string]string{"reason": "lead_reviewer_required"})
		writeAPIError(w, http.StatusForbidden, "lead_reviewer_required", "only Lead-Reviewer or Admin may approve or reject review requests")
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	revID := strings.TrimSpace(r.PathValue("review_id"))
	var req ReviewDecisionInput
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	decision := strings.ToLower(strings.TrimSpace(req.Decision))
	if decision != string(ReviewStatusApproved) && decision != string(ReviewStatusRejected) {
		writeAPIError(w, http.StatusBadRequest, "invalid_decision", "decision must be 'approved' or 'rejected'")
		return
	}

	now := s.nowUTC()
	rm.mu.Lock()
	rr, exists := rm.reviews[revID]
	if !exists {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("review %q not found", revID))
		return
	}
	if rr.Status == ReviewStatusMerged {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusConflict, "review_already_merged", "review request has already been merged")
		return
	}
	rr.Status = ReviewStatus(decision)
	rr.ReviewerID = sess.User.ID
	rr.ReviewComment = strings.TrimSpace(req.Comment)
	rr.UpdatedAt = now
	out := cloneReview(rr)
	rm.mu.Unlock()

	s.recordAudit(sess.User, "review."+decision, rm.id, revID, "allow", map[string]string{
		"source_commit": out.SourceCommitID,
	})

	if decision == string(ReviewStatusApproved) && req.AutoMerge {
		s.executeApprovedReviewMerge(w, rm, revID, sess)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMergeApprovedReview(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanApproveMain() {
		s.recordAudit(sess.User, "review.merge", r.PathValue("id"), r.PathValue("review_id"), "deny", map[string]string{"reason": "lead_reviewer_required"})
		writeAPIError(w, http.StatusForbidden, "lead_reviewer_required", "only Lead-Reviewer or Admin may merge review requests into protected branches")
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	revID := strings.TrimSpace(r.PathValue("review_id"))
	s.executeApprovedReviewMerge(w, rm, revID, sess)
}

func (s *Server) executeApprovedReviewMerge(w http.ResponseWriter, rm *projectRoom, revID string, sess *Session) {
	now := s.nowUTC()
	rm.mu.Lock()
	rr, exists := rm.reviews[revID]
	if !exists {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("review %q not found", revID))
		return
	}
	if rr.Status == ReviewStatusMerged {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusConflict, "review_already_merged", "review request is already merged")
		return
	}
	if rr.Status != ReviewStatusApproved {
		rm.mu.Unlock()
		s.recordAudit(sess.User, "review.merge", rm.id, revID, "deny", map[string]string{"status": string(rr.Status)})
		writeAPIError(w, http.StatusConflict, "review_not_approved", "review request must be approved before merging")
		return
	}

	oursID, dstOK := rm.vcs.branches[rr.TargetBranch]
	theirsCommit, srcOK := rm.vcs.commits[rr.SourceCommitID]
	if !dstOK || !srcOK {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", "approved commit or target branch no longer exists")
		return
	}
	lcaID, ok := findDAGLCA(rm.vcs.parentsOf, oursID, rr.SourceCommitID)
	if !ok {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusConflict, "no_common_ancestor", "no common ancestor found for review merge")
		return
	}
	mergeRes, err := Merge3WayWithOptions(rm.vcs.commits[lcaID].SnapshotJSON, rm.vcs.commits[oursID].SnapshotJSON, theirsCommit.SnapshotJSON, s.mergeOptions())
	if err != nil {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "merge_failed", err.Error())
		return
	}
	if len(mergeRes.Conflicts) > 0 {
		oursSnap := bytes.Clone(rm.vcs.commits[oursID].SnapshotJSON)
		rm.mu.Unlock()
		writeJSON(w, http.StatusConflict, MergeConflictError{
			Code:           "merge_conflict",
			Message:        fmt.Sprintf("%d unresolved merge conflict(s) on review %s", len(mergeRes.Conflicts), revID),
			Branch:         rr.TargetBranch,
			BaseCommitID:   lcaID,
			OursCommitID:   oursID,
			TheirsCommitID: rr.SourceCommitID,
			OursSnapshot:   oursSnap,
			Conflicts:      mergeRes.Conflicts,
		})
		return
	}
	mergedJSON, mergedMeta, err := s.canonicalizeDoc(mergeRes.Merged)
	if err != nil {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusUnprocessableEntity, "invalid_merged_document", err.Error())
		return
	}
	msg := fmt.Sprintf("Merge approved review %s (%s -> %s)", rr.ID, rr.SourceBranch, rr.TargetBranch)
	mergeCommit := buildVCSCommit([]string{oursID, rr.SourceCommitID}, rr.TargetBranch, sess.User.ID, msg, now, mergedJSON)
	if _, existed := rm.vcs.commits[mergeCommit.CommitID]; !existed {
		rm.vcs.commits[mergeCommit.CommitID] = mergeCommit
		rm.vcs.totalBytes += int64(len(mergeCommit.SnapshotJSON))
	}
	rm.vcs.branches[rr.TargetBranch] = mergeCommit.CommitID

	var revEntry docEntry
	var revSeq int64
	var syncedMain bool
	if rr.TargetBranch == "main" {
		revEntry, revSeq, syncedMain = s.syncRoomMainLocked(rm, mergedJSON, mergedMeta)
	}
	rr.Status = ReviewStatusMerged
	rr.MergeCommitID = mergeCommit.CommitID
	rr.UpdatedAt = now
	out := cloneReview(rr)
	rm.mu.Unlock()

	if syncedMain {
		rm.broadcast(EventRevisionApplied, RevisionAppliedEvent{
			RevisionID:     revEntry.revision,
			ParentRevision: revEntry.parent,
			Op:             "review_merge",
			Author:         sess.User.Username,
			Summary:        msg,
			ChangedPaths:   []string{"*"},
			RevisionSeq:    revSeq,
		})
	}
	s.recordAudit(sess.User, "review.merged", rm.id, revID, "allow", map[string]string{
		"merge_commit": mergeCommit.CommitID,
		"target":       out.TargetBranch,
	})
	writeJSON(w, http.StatusOK, out)
}

// Client methods for RBAC governance, review requests, and audit export.

// SetProjectGovernance updates protected-main branch governance for projectID.
func (c *Client) SetProjectGovernance(ctx context.Context, projectID string, protectedMain bool) (*ProjectGovernanceConfig, error) {
	var out ProjectGovernanceConfig
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/projects/"+url.PathEscape(projectID)+"/governance", ProjectGovernanceConfig{
		ProjectID:     projectID,
		ProtectedMain: protectedMain,
	}, &out, true)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateReview opens a revision review request on projectID.
func (c *Client) CreateReview(ctx context.Context, projectID string, req CreateReviewRequestInput) (*ReviewRequest, error) {
	var out ReviewRequest
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/projects/"+url.PathEscape(projectID)+"/reviews", req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// DecideReview submits an approval or rejection decision for reviewID.
func (c *Client) DecideReview(ctx context.Context, projectID, reviewID string, req ReviewDecisionInput) (*ReviewRequest, error) {
	var out ReviewRequest
	path := fmt.Sprintf("/api/v1/projects/%s/reviews/%s/decision", url.PathEscape(projectID), url.PathEscape(reviewID))
	if err := c.doJSON(ctx, http.MethodPost, path, req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// MergeApprovedReview merges an approved review request into its target branch.
func (c *Client) MergeApprovedReview(ctx context.Context, projectID, reviewID string) (*ReviewRequest, error) {
	var out ReviewRequest
	path := fmt.Sprintf("/api/v1/projects/%s/reviews/%s/merge", url.PathEscape(projectID), url.PathEscape(reviewID))
	if err := c.doJSON(ctx, http.MethodPost, path, nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// ExportAuditLog fetches the server audit log in "json" or "csv" format.
func (c *Client) ExportAuditLog(ctx context.Context, format, projectID string) ([]byte, error) {
	q := url.Values{}
	if format != "" {
		q.Set("format", format)
	}
	if projectID != "" {
		q.Set("project_id", projectID)
	}
	path := "/api/v1/audit/export"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	if tok := c.Token(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseErrorResponse(resp)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}
