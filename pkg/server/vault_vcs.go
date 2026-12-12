package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

const (
	defaultMaxCommitsPerVault  = 256
	defaultMaxBranchesPerVault = 32
	maxVaultCollaborators      = 64
)

// EncryptedVaultCommit stores an opaque, client-encrypted commit node in a blind vault's DAG.
// The server never sees plaintext document contents, commit messages, diffs, or keys.
type EncryptedVaultCommit struct {
	CommitID   string    `json:"commit_id"`
	ParentIDs  []string  `json:"parent_ids"`
	Branch     string    `json:"branch"`
	BucketSize uint32    `json:"bucket_size"`
	BlobBytes  int       `json:"blob_bytes"`
	Ciphertext []byte    `json:"ciphertext,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// PushVaultCommitRequest is the payload for POST /api/v1/vaults/{id}/commits.
type PushVaultCommitRequest struct {
	Branch     string `json:"branch"`
	ParentID   string `json:"parent_id"`
	ParentID2  string `json:"parent_id_2,omitempty"`
	Ciphertext []byte `json:"ciphertext"`
}

// PushVaultCommitResponse is returned on HTTP 201 Created from POST /api/v1/vaults/{id}/commits
// and by Client.PushEncryptedVaultWithAutoMerge.
type PushVaultCommitResponse struct {
	VaultID    string               `json:"vault_id"`
	Commit     EncryptedVaultCommit `json:"commit"`
	AutoMerged bool                 `json:"auto_merged,omitempty"`
}

// SetVaultCollaboratorsRequest is the payload for PUT /api/v1/vaults/{id}/collaborators.
type SetVaultCollaboratorsRequest struct {
	Collaborators []string `json:"collaborators"`
}

// VaultCommitConflictError is returned on HTTP 409 Conflict when a blind vault commit push
// diverges from the current branch head. The client uses LCACiphertext and HeadCiphertext
// to decrypt and perform 3-way structural merge locally in RAM.
type VaultCommitConflictError struct {
	Code           string `json:"code"`
	Message        string `json:"message"`
	VaultID        string `json:"vault_id"`
	Branch         string `json:"branch"`
	HeadCommitID   string `json:"head_commit_id"`
	HeadCiphertext []byte `json:"head_ciphertext"`
	LCACommitID    string `json:"lca_commit_id"`
	LCACiphertext  []byte `json:"lca_ciphertext"`
}

func (e *VaultCommitConflictError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("vault %s branch %q diverged at head %s", e.VaultID, e.Branch, e.HeadCommitID)
}

type vaultCommitDiskMeta struct {
	CommitID   string    `json:"commit_id"`
	ParentIDs  []string  `json:"parent_ids"`
	Branch     string    `json:"branch"`
	BucketSize uint32    `json:"bucket_size"`
	BlobBytes  int       `json:"blob_bytes"`
	CreatedAt  time.Time `json:"created_at"`
}

func (c *EncryptedVaultCommit) summary() EncryptedVaultCommit {
	parents := make([]string, len(c.ParentIDs))
	copy(parents, c.ParentIDs)
	return EncryptedVaultCommit{
		CommitID:   c.CommitID,
		ParentIDs:  parents,
		Branch:     c.Branch,
		BucketSize: c.BucketSize,
		BlobBytes:  c.BlobBytes,
		CreatedAt:  c.CreatedAt,
	}
}

func computeVaultCommitID(parentIDs []string, branch string, ciphertext []byte) string {
	ctSum := sha256.Sum256(ciphertext)
	type canonicalVaultCommit struct {
		ParentIDs  []string `json:"parent_ids"`
		Branch     string   `json:"branch"`
		CipherHash string   `json:"cipher_hash"`
	}
	parents := make([]string, len(parentIDs))
	copy(parents, parentIDs)
	raw, _ := json.Marshal(canonicalVaultCommit{
		ParentIDs:  parents,
		Branch:     branch,
		CipherHash: hex.EncodeToString(ctSum[:]),
	})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func newEncryptedVaultCommit(
	parentIDs []string,
	branch string,
	bucketSize uint32,
	ciphertext []byte,
	createdAt time.Time,
) *EncryptedVaultCommit {
	parents := make([]string, len(parentIDs))
	copy(parents, parentIDs)
	ctCopy := bytes.Clone(ciphertext)
	return &EncryptedVaultCommit{
		CommitID:   computeVaultCommitID(parents, branch, ctCopy),
		ParentIDs:  parents,
		Branch:     branch,
		BucketSize: bucketSize,
		BlobBytes:  len(ctCopy),
		Ciphertext: ctCopy,
		CreatedAt:  createdAt.UTC(),
	}
}

func (r *BlindVaultRecord) initRootCommit(bucketSize uint32, ciphertext []byte, createdAt time.Time) {
	root := newEncryptedVaultCommit([]string{}, "main", bucketSize, ciphertext, createdAt)
	r.Commits = map[string]*EncryptedVaultCommit{root.CommitID: root}
	r.Branches = map[string]string{"main": root.CommitID}
	r.HeadCommitID = root.CommitID
}

func (r *BlindVaultRecord) canAccess(userID string) bool {
	if userID == "" {
		return false
	}
	if r.OwnerID == userID {
		return true
	}
	_, ok := r.Collaborators[userID]
	return ok
}

func (r *BlindVaultRecord) totalStoredBytes() int64 {
	if len(r.Commits) == 0 {
		return int64(r.BlobBytes)
	}
	var sum int64
	for _, c := range r.Commits {
		sum += int64(c.BlobBytes)
	}
	return sum
}

func (r *BlindVaultRecord) parentsOf(id string) ([]string, bool) {
	c, ok := r.Commits[id]
	if !ok {
		return nil, false
	}
	return c.ParentIDs, true
}

func (r *BlindVaultRecord) collaboratorList() []string {
	out := make([]string, 0, len(r.Collaborators))
	for uid := range r.Collaborators {
		out = append(out, uid)
	}
	sort.Strings(out)
	return out
}

func (r *BlindVaultRecord) commitLogFrom(headID string, limit int) []EncryptedVaultCommit {
	if limit <= 0 {
		limit = defaultCommitLogLimit
	}
	if limit > defaultMaxCommitsPerVault {
		limit = defaultMaxCommitsPerVault
	}

	depth := map[string]int{headID: 0}
	queue := []string{headID}
	reachable := make([]*EncryptedVaultCommit, 0)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		c, ok := r.Commits[id]
		if !ok {
			continue
		}
		reachable = append(reachable, c)
		d := depth[id]
		for _, pid := range c.ParentIDs {
			if _, seen := depth[pid]; !seen {
				depth[pid] = d + 1
				queue = append(queue, pid)
			}
		}
	}

	sort.Slice(reachable, func(i, j int) bool {
		if !reachable[i].CreatedAt.Equal(reachable[j].CreatedAt) {
			return reachable[i].CreatedAt.After(reachable[j].CreatedAt)
		}
		di, dj := depth[reachable[i].CommitID], depth[reachable[j].CommitID]
		if di != dj {
			return di < dj
		}
		return reachable[i].CommitID < reachable[j].CommitID
	})

	if len(reachable) > limit {
		reachable = reachable[:limit]
	}
	out := make([]EncryptedVaultCommit, 0, len(reachable))
	for _, c := range reachable {
		out = append(out, c.summary())
	}
	return out
}

func (s *Server) maxCommitsPerVault() int {
	if s.cfg.MaxCommitsPerVault > 0 {
		return s.cfg.MaxCommitsPerVault
	}
	return defaultMaxCommitsPerVault
}

func (s *Server) vaultCommitsDir(vaultID string) string {
	return filepath.Join(s.vaultsDir(), vaultID+".commits")
}

func (s *Server) persistVaultCommitLocked(vaultID string, c *EncryptedVaultCommit) error {
	if s.cfg.DataDir == "" || c == nil {
		return nil
	}
	cdir := s.vaultCommitsDir(vaultID)
	if err := os.MkdirAll(cdir, 0o700); err != nil {
		return fmt.Errorf("server: create vault commits dir: %w", err)
	}
	blobPath := filepath.Join(cdir, c.CommitID+".vault")
	return safeio.WriteFileAtomic(blobPath, c.Ciphertext, 0o600)
}

func isValidCollaboratorID(uid string) bool {
	if len(uid) == 0 || len(uid) > 128 {
		return false
	}
	for i := range len(uid) {
		c := uid[i]
		if c <= 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

func (s *Server) handleSetVaultCollaborators(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot manage vault collaborators", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	if !isValidVaultID(id) {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault_id", "invalid vault id format")
		return
	}

	var req SetVaultCollaboratorsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if len(req.Collaborators) > maxVaultCollaborators {
		writeAPIError(w, http.StatusBadRequest, "too_many_collaborators", fmt.Sprintf("maximum %d collaborators allowed", maxVaultCollaborators))
		return
	}

	collabSet := make(map[string]struct{}, len(req.Collaborators))
	for _, uid := range req.Collaborators {
		uid = strings.TrimSpace(uid)
		if !isValidCollaboratorID(uid) {
			writeAPIError(w, http.StatusBadRequest, "invalid_collaborator", "invalid collaborator user id")
			return
		}
		collabSet[uid] = struct{}{}
	}

	s.vaultsMu.Lock()
	rec, ok := s.vaults[id]
	if !ok || !rec.canAccess(sess.User.ID) {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("vault %q not found", id))
		return
	}
	if rec.OwnerID != sess.User.ID {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusForbidden, "forbidden", "only the vault owner may manage collaborators")
		return
	}

	delete(collabSet, rec.OwnerID)
	prev := rec.Collaborators
	rec.Collaborators = collabSet
	if err := s.persistVaultLocked(rec); err != nil {
		rec.Collaborators = prev
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "persist_failed", "failed to persist vault collaborators")
		return
	}
	list := rec.collaboratorList()
	s.vaultsMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"vault_id":      id,
		"collaborators": list,
	})
}

func (s *Server) handleListVaultBranches(w http.ResponseWriter, r *http.Request, sess *Session) {
	id := r.PathValue("id")
	if !isValidVaultID(id) {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault_id", "invalid vault id format")
		return
	}

	s.vaultsMu.RLock()
	rec, ok := s.vaults[id]
	if !ok || !rec.canAccess(sess.User.ID) {
		s.vaultsMu.RUnlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("vault %q not found", id))
		return
	}
	branches := make([]VCSBranchInfo, 0, len(rec.Branches))
	for name, head := range rec.Branches {
		branches = append(branches, VCSBranchInfo{Name: name, HeadCommitID: head})
	}
	s.vaultsMu.RUnlock()

	sort.Slice(branches, func(i, j int) bool { return branches[i].Name < branches[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{
		"vault_id": id,
		"branches": branches,
	})
}

func (s *Server) handleListVaultCommits(w http.ResponseWriter, r *http.Request, sess *Session) {
	id := r.PathValue("id")
	if !isValidVaultID(id) {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault_id", "invalid vault id format")
		return
	}

	branch := r.URL.Query().Get("branch")
	if branch == "" {
		branch = "main"
	}
	if !isValidBranchName(branch) {
		writeAPIError(w, http.StatusBadRequest, "invalid_branch", "invalid branch name")
		return
	}

	limit := defaultCommitLogLimit
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid_limit", "limit must be a positive integer")
			return
		}
		limit = parsed
	}

	s.vaultsMu.RLock()
	rec, ok := s.vaults[id]
	if !ok || !rec.canAccess(sess.User.ID) {
		s.vaultsMu.RUnlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("vault %q not found", id))
		return
	}
	headID, exists := rec.Branches[branch]
	if !exists {
		s.vaultsMu.RUnlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("branch %q not found", branch))
		return
	}
	commits := rec.commitLogFrom(headID, limit)
	s.vaultsMu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"vault_id":       id,
		"branch":         branch,
		"head_commit_id": headID,
		"commits":        commits,
	})
}

func (s *Server) handlePushVaultCommit(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot push vault commits", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	if !isValidVaultID(id) {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault_id", "invalid vault id format")
		return
	}

	var req PushVaultCommitRequest
	if err := decodeVaultJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	branch := req.Branch
	if branch == "" {
		branch = "main"
	}
	if !isValidBranchName(branch) {
		writeAPIError(w, http.StatusBadRequest, "invalid_branch", "invalid branch name")
		return
	}

	hdr, err := s.vaultFormat().ParseHeader(req.Ciphertext)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault", "ciphertext must be a valid encrypted vault blob")
		return
	}

	s.vaultsMu.Lock()
	rec, ok := s.vaults[id]
	if !ok || !rec.canAccess(sess.User.ID) {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("vault %q not found", id))
		return
	}

	branchHead, branchExists := rec.Branches[branch]
	if !branchExists {
		if len(rec.Branches) >= defaultMaxBranchesPerVault {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusTooManyRequests, "vault_branch_quota_exceeded", "vault branch limit reached")
			return
		}
		if !isValidCommitID(req.ParentID) {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_commit_id", "parent_id must be a valid commit id")
			return
		}
		if _, exists := rec.Commits[req.ParentID]; !exists {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("parent commit %q not found", req.ParentID))
			return
		}
	} else if req.ParentID != branchHead {
		if !isValidCommitID(req.ParentID) {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_commit_id", "parent_id must be a valid commit id")
			return
		}
		if _, exists := rec.Commits[req.ParentID]; !exists {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("parent commit %q not found", req.ParentID))
			return
		}
		lcaID, found := findDAGLCA(rec.parentsOf, branchHead, req.ParentID)
		if !found {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusConflict, "no_common_ancestor", "cannot find common ancestor in vault DAG")
			return
		}
		headCommit := rec.Commits[branchHead]
		lcaCommit := rec.Commits[lcaID]
		conflict := VaultCommitConflictError{
			Code:           "vault_commit_conflict",
			Message:        fmt.Sprintf("branch %q head is %s, not %s; decrypt LCA and head locally to merge", branch, branchHead, req.ParentID),
			VaultID:        id,
			Branch:         branch,
			HeadCommitID:   branchHead,
			HeadCiphertext: bytes.Clone(headCommit.Ciphertext),
			LCACommitID:    lcaID,
			LCACiphertext:  bytes.Clone(lcaCommit.Ciphertext),
		}
		s.vaultsMu.Unlock()
		writeJSON(w, http.StatusConflict, conflict)
		return
	}

	parentIDs := []string{req.ParentID}
	if req.ParentID2 != "" {
		if !isValidCommitID(req.ParentID2) {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_commit_id", "parent_id_2 must be a valid commit id")
			return
		}
		if _, exists := rec.Commits[req.ParentID2]; !exists {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("parent_id_2 %q not found", req.ParentID2))
			return
		}
		parentIDs = append(parentIDs, req.ParentID2)
	}

	now := time.Now().UTC()
	commit := newEncryptedVaultCommit(parentIDs, branch, hdr.BucketSize, req.Ciphertext, now)
	prevCommit, commitExisted := rec.Commits[commit.CommitID]
	if !commitExisted {
		if len(rec.Commits)+1 > s.maxCommitsPerVault() {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusTooManyRequests, "vault_commit_quota_exceeded", "vault commit limit reached")
			return
		}
		_, totalBytes := s.vaultUsageLocked(sess.User.ID)
		if totalBytes+int64(len(req.Ciphertext)) > s.maxTotalVaultBytes() {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusInsufficientStorage, "vault_storage_limit", "server vault storage quota exceeded")
			return
		}
		if err := s.persistVaultCommitLocked(id, commit); err != nil {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusInternalServerError, "persist_failed", "failed to persist vault commit")
			return
		}
	}

	prevRev := rec.Revision
	prevUpdated := rec.UpdatedAt
	prevHead := rec.HeadCommitID
	prevBucket := rec.BucketSize
	prevBlobBytes := rec.BlobBytes
	prevCiphertext := rec.Ciphertext

	rec.Commits[commit.CommitID] = commit
	rec.Branches[branch] = commit.CommitID
	rec.Revision++
	rec.UpdatedAt = now
	if branch == "main" {
		rec.HeadCommitID = commit.CommitID
		rec.BucketSize = hdr.BucketSize
		rec.BlobBytes = len(commit.Ciphertext)
		rec.Ciphertext = commit.Ciphertext
	}
	if err := s.persistVaultLocked(rec); err != nil {
		if commitExisted {
			rec.Commits[commit.CommitID] = prevCommit
		} else {
			delete(rec.Commits, commit.CommitID)
			s.removePersistedVaultCommitLocked(id, commit.CommitID)
		}
		if branchExists {
			rec.Branches[branch] = branchHead
		} else {
			delete(rec.Branches, branch)
		}
		rec.Revision = prevRev
		rec.UpdatedAt = prevUpdated
		rec.HeadCommitID = prevHead
		rec.BucketSize = prevBucket
		rec.BlobBytes = prevBlobBytes
		rec.Ciphertext = prevCiphertext
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "persist_failed", "failed to persist vault metadata")
		return
	}
	out := commit.summary()
	s.vaultsMu.Unlock()

	writeJSON(w, http.StatusCreated, PushVaultCommitResponse{
		VaultID: id,
		Commit:  out,
	})
}
