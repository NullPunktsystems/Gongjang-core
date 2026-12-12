package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultMaxCommitsPerProject  = 1000
	defaultMaxBranchesPerProject = 64
	defaultMaxTagsPerProject     = 256
	defaultMaxProjectVCSBytes    = 128 << 20
	defaultCommitLogLimit        = 50
	maxCommitLogLimit            = 500
	maxCommitMessageLen          = 1024
)

// VCSCommit is an immutable, content-addressed node in a project's commit DAG.
type VCSCommit struct {
	CommitID     string          `json:"commit_id"`
	ParentIDs    []string        `json:"parent_ids"`
	Branch       string          `json:"branch"`
	Author       string          `json:"author"`
	Message      string          `json:"message"`
	Timestamp    time.Time       `json:"timestamp"`
	SnapshotJSON json.RawMessage `json:"snapshot_json,omitempty"`
}

// VCSBranchInfo summarizes a named branch and its current head commit ID.
type VCSBranchInfo struct {
	Name         string `json:"name"`
	HeadCommitID string `json:"head_commit_id"`
}

// VCSTagInfo describes an immutable named tag pointing to a commit ID.
type VCSTagInfo struct {
	Name      string    `json:"name"`
	CommitID  string    `json:"commit_id"`
	Message   string    `json:"message,omitempty"`
	Author    string    `json:"author,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// CreateBranchRequest is the payload for POST /api/v1/projects/{id}/branches.
type CreateBranchRequest struct {
	Name       string `json:"name"`
	FromBranch string `json:"from_branch,omitempty"`
	FromCommit string `json:"from_commit,omitempty"`
}

// CreateTagRequest is the payload for POST /api/v1/projects/{id}/tags.
type CreateTagRequest struct {
	Name     string `json:"name"`
	CommitID string `json:"commit_id,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Message  string `json:"message,omitempty"`
}

// CreateCommitRequest is the payload for POST /api/v1/projects/{id}/commits.
type CreateCommitRequest struct {
	Branch   string           `json:"branch"`
	ParentID string           `json:"parent_id"`
	Message  string           `json:"message"`
	Snapshot json.RawMessage  `json:"snapshot,omitempty"`
	Command  *CommandEnvelope `json:"command,omitempty"`
}

// CreateCommitResponse is returned on HTTP 201 Created for commits and merges.
type CreateCommitResponse struct {
	ProjectID      string    `json:"project_id"`
	Commit         VCSCommit `json:"commit"`
	WorkerCommitID string    `json:"worker_commit_id,omitempty"`
	AutoMerged     bool      `json:"auto_merged"`
}

// MergeBranchRequest is the payload for POST /api/v1/projects/{id}/merge.
type MergeBranchRequest struct {
	SourceBranch   string                     `json:"source_branch,omitempty"`
	SourceCommit   string                     `json:"source_commit,omitempty"`
	TargetBranch   string                     `json:"target_branch"`
	Message        string                     `json:"message,omitempty"`
	Strategy       string                     `json:"strategy,omitempty"` // "", "ours", "theirs", "manual"
	Resolutions    map[string]json.RawMessage `json:"resolutions,omitempty"`
	TheirsSnapshot json.RawMessage            `json:"theirs_snapshot,omitempty"`
}

// VCSDiffResponse is returned by GET /api/v1/projects/{id}/diff.
type VCSDiffResponse struct {
	ProjectID    string      `json:"project_id"`
	FromCommitID string      `json:"from_commit_id"`
	ToCommitID   string      `json:"to_commit_id"`
	Changes      []DiffEntry `json:"changes"`
}

// MergeConflictError is returned on HTTP 409 Conflict when a 3-way merge has unresolved field conflicts,
// and also returned locally by PushEncryptedVaultWithAutoMerge.
type MergeConflictError struct {
	Code           string          `json:"code"`
	Message        string          `json:"message"`
	Branch         string          `json:"branch,omitempty"`
	BaseCommitID   string          `json:"base_commit_id,omitempty"`
	OursCommitID   string          `json:"ours_commit_id,omitempty"`
	TheirsCommitID string          `json:"theirs_commit_id,omitempty"`
	OursSnapshot   json.RawMessage `json:"ours_snapshot,omitempty"`
	Conflicts      []MergeConflict `json:"conflicts"`
}

func (e *MergeConflictError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("merge conflict on %d path(s)", len(e.Conflicts))
}

type projectVCS struct {
	commits    map[string]*VCSCommit
	branches   map[string]string
	tags       map[string]*VCSTagInfo
	totalBytes int64
}

func newProjectVCS(initialJSON []byte, author string) *projectVCS {
	if author == "" {
		author = "system"
	}
	root := buildVCSCommit([]string{}, "main", author, "Initial commit", time.Now().UTC(), initialJSON)
	return &projectVCS{
		commits:    map[string]*VCSCommit{root.CommitID: root},
		branches:   map[string]string{"main": root.CommitID},
		tags:       make(map[string]*VCSTagInfo),
		totalBytes: int64(len(root.SnapshotJSON)),
	}
}

func buildVCSCommit(parentIDs []string, branch, author, message string, ts time.Time, snapshotJSON []byte) *VCSCommit {
	parents := make([]string, len(parentIDs))
	copy(parents, parentIDs)
	ts = ts.UTC()

	type canonicalPayload struct {
		ParentIDs    []string        `json:"parent_ids"`
		Branch       string          `json:"branch"`
		Author       string          `json:"author"`
		Message      string          `json:"message"`
		Timestamp    string          `json:"timestamp"`
		SnapshotJSON json.RawMessage `json:"snapshot_json"`
	}
	raw, _ := json.Marshal(canonicalPayload{
		ParentIDs:    parents,
		Branch:       branch,
		Author:       author,
		Message:      message,
		Timestamp:    ts.Format(time.RFC3339Nano),
		SnapshotJSON: json.RawMessage(snapshotJSON),
	})
	sum := sha256.Sum256(raw)

	return &VCSCommit{
		CommitID:     hex.EncodeToString(sum[:]),
		ParentIDs:    parents,
		Branch:       branch,
		Author:       author,
		Message:      message,
		Timestamp:    ts,
		SnapshotJSON: bytes.Clone(snapshotJSON),
	}
}

func cloneVCSCommit(c *VCSCommit) VCSCommit {
	parents := make([]string, len(c.ParentIDs))
	copy(parents, c.ParentIDs)
	return VCSCommit{
		CommitID:     c.CommitID,
		ParentIDs:    parents,
		Branch:       c.Branch,
		Author:       c.Author,
		Message:      c.Message,
		Timestamp:    c.Timestamp,
		SnapshotJSON: bytes.Clone(c.SnapshotJSON),
	}
}

// isValidRefName validates branch and tag names against ^[a-zA-Z0-9._/-]{1,64}$
// while rejecting path-traversal sequences (".."), double slashes, and leading/trailing slashes or dots.
func isValidRefName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	if strings.Contains(name, "..") || strings.Contains(name, "//") {
		return false
	}
	if name[0] == '/' || name[len(name)-1] == '/' || name[0] == '.' || name[len(name)-1] == '.' {
		return false
	}
	for i := range len(name) {
		c := name[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '.' || c == '_' || c == '/' || c == '-'
		if !isAlpha && !isDigit && !isPunct {
			return false
		}
	}
	return true
}

func isValidBranchName(name string) bool { return isValidRefName(name) }

// isValidCommitID validates that id is a 64-character lowercase SHA-256 hex digest.
func isValidCommitID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// findDAGLCA computes the lowest common ancestor of headA and headB in a commit DAG.
func findDAGLCA(parentsOf func(id string) ([]string, bool), headA, headB string) (string, bool) {
	if headA == headB {
		if _, ok := parentsOf(headA); ok {
			return headA, true
		}
		return "", false
	}

	bfsDist := func(start string) map[string]int {
		dist := map[string]int{}
		if _, ok := parentsOf(start); !ok {
			return dist
		}
		dist[start] = 0
		queue := []string{start}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			d := dist[cur]
			parents, ok := parentsOf(cur)
			if !ok {
				continue
			}
			for _, p := range parents {
				if _, seen := dist[p]; !seen {
					if _, exists := parentsOf(p); exists {
						dist[p] = d + 1
						queue = append(queue, p)
					}
				}
			}
		}
		return dist
	}

	distA := bfsDist(headA)
	distB := bfsDist(headB)

	bestID := ""
	bestSum := 0
	bestMax := 0
	for id, da := range distA {
		db, ok := distB[id]
		if !ok {
			continue
		}
		sum := da + db
		m := max(da, db)
		if bestID == "" || sum < bestSum || (sum == bestSum && (m < bestMax || (m == bestMax && id < bestID))) {
			bestID = id
			bestSum = sum
			bestMax = m
		}
	}
	return bestID, bestID != ""
}

func (s *Server) maxCommitsPerProject() int {
	if s.cfg.MaxCommitsPerProject > 0 {
		return s.cfg.MaxCommitsPerProject
	}
	return defaultMaxCommitsPerProject
}

func (s *Server) maxProjectVCSBytes() int64 {
	if s.cfg.MaxProjectVCSBytes > 0 {
		return s.cfg.MaxProjectVCSBytes
	}
	return defaultMaxProjectVCSBytes
}

func (v *projectVCS) parentsOf(id string) ([]string, bool) {
	c, ok := v.commits[id]
	if !ok {
		return nil, false
	}
	return c.ParentIDs, true
}

func (v *projectVCS) resolveRef(ref string) (string, bool) {
	if head, ok := v.branches[ref]; ok {
		return head, true
	}
	if tag, ok := v.tags[ref]; ok {
		return tag.CommitID, true
	}
	if isValidCommitID(ref) {
		if _, ok := v.commits[ref]; ok {
			return ref, true
		}
	}
	return "", false
}

func (v *projectVCS) logFrom(headID string, limit int) []VCSCommit {
	if limit <= 0 {
		limit = defaultCommitLogLimit
	}
	if limit > maxCommitLogLimit {
		limit = maxCommitLogLimit
	}

	depth := map[string]int{headID: 0}
	queue := []string{headID}
	reachable := make([]*VCSCommit, 0)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		c, ok := v.commits[id]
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
		if !reachable[i].Timestamp.Equal(reachable[j].Timestamp) {
			return reachable[i].Timestamp.After(reachable[j].Timestamp)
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
	out := make([]VCSCommit, 0, len(reachable))
	for _, c := range reachable {
		out = append(out, cloneVCSCommit(c))
	}
	return out
}

func (s *Server) handleListBranches(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	rm.mu.RLock()
	branches := make([]VCSBranchInfo, 0, len(rm.vcs.branches))
	for name, head := range rm.vcs.branches {
		branches = append(branches, VCSBranchInfo{Name: name, HeadCommitID: head})
	}
	rm.mu.RUnlock()

	sort.Slice(branches, func(i, j int) bool { return branches[i].Name < branches[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"branches": branches})
}

func (s *Server) handleCreateBranch(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot create branches", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	var req CreateBranchRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !isValidBranchName(req.Name) {
		writeAPIError(w, http.StatusBadRequest, "invalid_branch", "branch name must match ^[a-zA-Z0-9._/-]{1,64}$ without '..'")
		return
	}

	rm.mu.Lock()
	if _, exists := rm.vcs.branches[req.Name]; exists {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusConflict, "branch_exists", fmt.Sprintf("branch %q already exists", req.Name))
		return
	}
	if len(rm.vcs.branches) >= defaultMaxBranchesPerProject {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusTooManyRequests, "branch_quota_exceeded", "project branch limit reached")
		return
	}

	var baseCommitID string
	switch {
	case req.FromCommit != "":
		if !isValidCommitID(req.FromCommit) {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_commit_id", "invalid from_commit format")
			return
		}
		if _, exists := rm.vcs.commits[req.FromCommit]; !exists {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("commit %q not found", req.FromCommit))
			return
		}
		baseCommitID = req.FromCommit
	case req.FromBranch != "":
		head, exists := rm.vcs.branches[req.FromBranch]
		if !exists {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("branch %q not found", req.FromBranch))
			return
		}
		baseCommitID = head
	default:
		baseCommitID = rm.vcs.branches["main"]
	}

	rm.vcs.branches[req.Name] = baseCommitID
	rm.mu.Unlock()

	writeJSON(w, http.StatusCreated, VCSBranchInfo{Name: req.Name, HeadCommitID: baseCommitID})
}

func (s *Server) handleDeleteBranch(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot delete branches", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	branch := r.PathValue("branch")
	if !isValidBranchName(branch) {
		writeAPIError(w, http.StatusBadRequest, "invalid_branch", "invalid branch name")
		return
	}
	if branch == "main" {
		writeAPIError(w, http.StatusBadRequest, "cannot_delete_main", "branch \"main\" cannot be deleted")
		return
	}

	rm.mu.Lock()
	if _, exists := rm.vcs.branches[branch]; !exists {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("branch %q not found", branch))
		return
	}
	delete(rm.vcs.branches, branch)
	rm.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	rm.mu.RLock()
	tags := make([]VCSTagInfo, 0, len(rm.vcs.tags))
	for _, t := range rm.vcs.tags {
		tags = append(tags, *t)
	}
	rm.mu.RUnlock()

	sort.Slice(tags, func(i, j int) bool { return tags[i].Name < tags[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) handleCreateTag(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot create tags", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	var req CreateTagRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !isValidRefName(req.Name) {
		writeAPIError(w, http.StatusBadRequest, "invalid_tag", "tag name must match ^[a-zA-Z0-9._/-]{1,64}$ without '..'")
		return
	}
	msg := strings.TrimSpace(req.Message)
	if len(msg) > maxCommitMessageLen {
		msg = msg[:maxCommitMessageLen]
	}

	rm.mu.Lock()
	if _, exists := rm.vcs.tags[req.Name]; exists {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusConflict, "tag_exists", fmt.Sprintf("tag %q already exists", req.Name))
		return
	}
	if len(rm.vcs.tags) >= defaultMaxTagsPerProject {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusTooManyRequests, "tag_quota_exceeded", "project tag limit reached")
		return
	}

	var targetID string
	switch {
	case req.CommitID != "":
		if !isValidCommitID(req.CommitID) {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_commit_id", "invalid commit_id format")
			return
		}
		if _, exists := rm.vcs.commits[req.CommitID]; !exists {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("commit %q not found", req.CommitID))
			return
		}
		targetID = req.CommitID
	case req.Branch != "":
		head, exists := rm.vcs.branches[req.Branch]
		if !exists {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("branch %q not found", req.Branch))
			return
		}
		targetID = head
	default:
		targetID = rm.vcs.branches["main"]
	}

	tag := &VCSTagInfo{
		Name:      req.Name,
		CommitID:  targetID,
		Message:   msg,
		Author:    sess.User.ID,
		CreatedAt: time.Now().UTC(),
	}
	rm.vcs.tags[req.Name] = tag
	out := *tag
	rm.mu.Unlock()

	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleDeleteTag(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot delete tags", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	tag := r.PathValue("tag")
	if !isValidRefName(tag) {
		writeAPIError(w, http.StatusBadRequest, "invalid_tag", "invalid tag name")
		return
	}

	rm.mu.Lock()
	if _, exists := rm.vcs.tags[tag]; !exists {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("tag %q not found", tag))
		return
	}
	delete(rm.vcs.tags, tag)
	rm.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListCommits(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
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

	rm.mu.RLock()
	headID, exists := rm.vcs.branches[branch]
	if !exists {
		rm.mu.RUnlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("branch %q not found", branch))
		return
	}
	commits := rm.vcs.logFrom(headID, limit)
	rm.mu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"project_id":     rm.id,
		"branch":         branch,
		"head_commit_id": headID,
		"commits":        commits,
	})
}

func (s *Server) handleGetCommit(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	commitID := r.PathValue("commit_id")
	if !isValidCommitID(commitID) {
		writeAPIError(w, http.StatusBadRequest, "invalid_commit_id", "invalid commit id format")
		return
	}

	rm.mu.RLock()
	c, exists := rm.vcs.commits[commitID]
	if !exists {
		rm.mu.RUnlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("commit %q not found", commitID))
		return
	}
	out := cloneVCSCommit(c)
	rm.mu.RUnlock()

	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDiffCommits(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	fromRef := strings.TrimSpace(r.URL.Query().Get("from"))
	toRef := strings.TrimSpace(r.URL.Query().Get("to"))
	if fromRef == "" || toRef == "" {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "both 'from' and 'to' query parameters are required")
		return
	}

	rm.mu.RLock()
	fromID, fOK := rm.vcs.resolveRef(fromRef)
	toID, tOK := rm.vcs.resolveRef(toRef)
	if !fOK {
		rm.mu.RUnlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("from ref %q not found", fromRef))
		return
	}
	if !tOK {
		rm.mu.RUnlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("to ref %q not found", toRef))
		return
	}
	fromSnap := bytes.Clone(rm.vcs.commits[fromID].SnapshotJSON)
	toSnap := bytes.Clone(rm.vcs.commits[toID].SnapshotJSON)
	rm.mu.RUnlock()

	changes, err := DiffSnapshots(fromSnap, toSnap)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "diff_failed", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, VCSDiffResponse{
		ProjectID:    rm.id,
		FromCommitID: fromID,
		ToCommitID:   toID,
		Changes:      changes,
	})
}

func (s *Server) handleCreateCommit(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot create commits", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	var req CreateCommitRequest
	if err := decodeJSON(r, &req); err != nil {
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
	if !isValidCommitID(req.ParentID) {
		writeAPIError(w, http.StatusBadRequest, "invalid_commit_id", "parent_id must be a valid 64-char SHA-256 hex string")
		return
	}
	if len(bytes.TrimSpace(req.Snapshot)) == 0 && req.Command == nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "either snapshot or command is required")
		return
	}
	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		msg = "Update project document"
	}
	if len(msg) > maxCommitMessageLen {
		msg = msg[:maxCommitMessageLen]
	}

	authorID := sess.User.ID

	rm.mu.Lock()
	branchHead, branchExists := rm.vcs.branches[branch]
	if !branchExists {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("branch %q not found", branch))
		return
	}
	parentCommit, parentExists := rm.vcs.commits[req.ParentID]
	if !parentExists {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("parent commit %q not found", req.ParentID))
		return
	}

	candidateJSON, candidateMeta, err := s.buildCandidateDocument(r.Context(), req.Snapshot, req.Command, parentCommit.SnapshotJSON, authorID)
	if err != nil {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusBadRequest, "invalid_snapshot", err.Error())
		return
	}

	now := time.Now().UTC()

	// Fast-forward commit when parent_id matches current branch head.
	if req.ParentID == branchHead {
		if len(rm.vcs.commits)+1 > s.maxCommitsPerProject() {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusTooManyRequests, "commit_quota_exceeded", "project commit limit reached")
			return
		}
		if rm.vcs.totalBytes+int64(len(candidateJSON)) > s.maxProjectVCSBytes() {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusInsufficientStorage, "vcs_storage_limit", "project VCS storage quota exceeded")
			return
		}

		commit := buildVCSCommit([]string{branchHead}, branch, authorID, msg, now, candidateJSON)
		rm.vcs.commits[commit.CommitID] = commit
		rm.vcs.totalBytes += int64(len(commit.SnapshotJSON))
		rm.vcs.branches[branch] = commit.CommitID
		if branch == "main" {
			s.syncRoomMainLocked(rm, candidateJSON, candidateMeta)
		}
		out := cloneVCSCommit(commit)
		rm.mu.Unlock()

		writeJSON(w, http.StatusCreated, CreateCommitResponse{
			ProjectID:  rm.id,
			Commit:     out,
			AutoMerged: false,
		})
		return
	}

	// Concurrent edit: find LCA and attempt automatic 3-way structural merge.
	lcaID, ok := findDAGLCA(rm.vcs.parentsOf, branchHead, req.ParentID)
	if !ok {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusConflict, "no_common_ancestor", "cannot find common ancestor between branch head and parent_id")
		return
	}
	lcaCommit := rm.vcs.commits[lcaID]
	headCommit := rm.vcs.commits[branchHead]

	mergeRes, err := Merge3WayWithOptions(lcaCommit.SnapshotJSON, headCommit.SnapshotJSON, candidateJSON, s.mergeOptions())
	if err != nil {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "merge_failed", err.Error())
		return
	}
	if len(mergeRes.Conflicts) > 0 {
		oursSnap := bytes.Clone(headCommit.SnapshotJSON)
		rm.mu.Unlock()
		writeJSON(w, http.StatusConflict, MergeConflictError{
			Code:           "merge_conflict",
			Message:        fmt.Sprintf("automatic 3-way merge found %d conflict(s)", len(mergeRes.Conflicts)),
			Branch:         branch,
			BaseCommitID:   lcaID,
			OursCommitID:   branchHead,
			TheirsCommitID: req.ParentID,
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

	if len(rm.vcs.commits)+2 > s.maxCommitsPerProject() {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusTooManyRequests, "commit_quota_exceeded", "project commit limit reached")
		return
	}
	neededBytes := int64(len(candidateJSON) + len(mergedJSON))
	if rm.vcs.totalBytes+neededBytes > s.maxProjectVCSBytes() {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusInsufficientStorage, "vcs_storage_limit", "project VCS storage quota exceeded")
		return
	}

	workerCommit := buildVCSCommit([]string{req.ParentID}, branch, authorID, msg, now, candidateJSON)
	mergeCommit := buildVCSCommit(
		[]string{branchHead, workerCommit.CommitID},
		branch,
		authorID,
		"Merge: "+msg,
		now.Add(time.Nanosecond),
		mergedJSON,
	)

	rm.vcs.commits[workerCommit.CommitID] = workerCommit
	rm.vcs.commits[mergeCommit.CommitID] = mergeCommit
	rm.vcs.totalBytes += int64(len(workerCommit.SnapshotJSON) + len(mergeCommit.SnapshotJSON))
	rm.vcs.branches[branch] = mergeCommit.CommitID
	if branch == "main" {
		s.syncRoomMainLocked(rm, mergedJSON, mergedMeta)
	}
	out := cloneVCSCommit(mergeCommit)
	rm.mu.Unlock()

	writeJSON(w, http.StatusCreated, CreateCommitResponse{
		ProjectID:      rm.id,
		Commit:         out,
		WorkerCommitID: workerCommit.CommitID,
		AutoMerged:     true,
	})
}

func (s *Server) handleMergeBranch(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot merge branches", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}

	var req MergeBranchRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	targetBranch := req.TargetBranch
	if targetBranch == "" {
		targetBranch = "main"
	}
	if !isValidBranchName(targetBranch) {
		writeAPIError(w, http.StatusBadRequest, "invalid_branch", "invalid target_branch name")
		return
	}
	if req.SourceBranch == "" && req.SourceCommit == "" {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "source_branch or source_commit is required")
		return
	}
	if req.Strategy != "" && req.Strategy != "ours" && req.Strategy != "theirs" && req.Strategy != "manual" {
		writeAPIError(w, http.StatusBadRequest, "invalid_strategy", "strategy must be one of: ours, theirs, manual")
		return
	}

	authorID := sess.User.ID

	rm.mu.Lock()
	oursID, targetExists := rm.vcs.branches[targetBranch]
	if !targetExists {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("target branch %q not found", targetBranch))
		return
	}

	var theirsID, sourceLabel string
	if req.SourceBranch != "" {
		if !isValidBranchName(req.SourceBranch) {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_branch", "invalid source_branch name")
			return
		}
		head, exists := rm.vcs.branches[req.SourceBranch]
		if !exists {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("source branch %q not found", req.SourceBranch))
			return
		}
		theirsID = head
		sourceLabel = req.SourceBranch
	} else {
		if !isValidCommitID(req.SourceCommit) {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_commit_id", "invalid source_commit format")
			return
		}
		if _, exists := rm.vcs.commits[req.SourceCommit]; !exists {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("source commit %q not found", req.SourceCommit))
			return
		}
		theirsID = req.SourceCommit
		sourceLabel = req.SourceCommit[:12]
	}

	lcaID, ok := findDAGLCA(rm.vcs.parentsOf, oursID, theirsID)
	if !ok {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusConflict, "no_common_ancestor", "no common ancestor found for merge")
		return
	}

	lcaCommit := rm.vcs.commits[lcaID]
	oursCommit := rm.vcs.commits[oursID]

	var theirsJSON []byte
	var extraWorkerCommit *VCSCommit
	now := time.Now().UTC()

	if len(bytes.TrimSpace(req.TheirsSnapshot)) > 0 {
		canon, _, err := s.canonicalizeDoc(req.TheirsSnapshot)
		if err != nil {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_snapshot", err.Error())
			return
		}
		theirsJSON = canon
		extraWorkerCommit = buildVCSCommit([]string{theirsID}, targetBranch, authorID, "Concurrent edit before merge", now, theirsJSON)
	} else {
		theirsJSON = rm.vcs.commits[theirsID].SnapshotJSON
	}

	mergeRes, err := Merge3WayWithOptions(lcaCommit.SnapshotJSON, oursCommit.SnapshotJSON, theirsJSON, s.mergeOptions())
	if err != nil {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "merge_failed", err.Error())
		return
	}

	resolvedDoc := mergeRes.Merged
	if len(mergeRes.Conflicts) > 0 {
		overrides, unresolved := ResolveConflicts(mergeRes.Conflicts, req.Strategy, req.Resolutions)
		if len(unresolved) > 0 {
			oursSnap := bytes.Clone(oursCommit.SnapshotJSON)
			rm.mu.Unlock()
			writeJSON(w, http.StatusConflict, MergeConflictError{
				Code:           "merge_conflict",
				Message:        fmt.Sprintf("%d unresolved merge conflict(s)", len(unresolved)),
				Branch:         targetBranch,
				BaseCommitID:   lcaID,
				OursCommitID:   oursID,
				TheirsCommitID: theirsID,
				OursSnapshot:   oursSnap,
				Conflicts:      unresolved,
			})
			return
		}
		resolvedDoc, err = ApplyResolutions(resolvedDoc, overrides)
		if err != nil {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_resolution", err.Error())
			return
		}
	} else if len(req.Resolutions) > 0 {
		resolvedDoc, err = ApplyResolutions(resolvedDoc, req.Resolutions)
		if err != nil {
			rm.mu.Unlock()
			writeAPIError(w, http.StatusBadRequest, "invalid_resolution", err.Error())
			return
		}
	}

	mergedJSON, mergedMeta, err := s.canonicalizeDoc(resolvedDoc)
	if err != nil {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusUnprocessableEntity, "invalid_merged_document", err.Error())
		return
	}

	commitsToAdd := 1
	bytesToAdd := int64(len(mergedJSON))
	secondParent := theirsID
	if extraWorkerCommit != nil {
		commitsToAdd = 2
		bytesToAdd += int64(len(extraWorkerCommit.SnapshotJSON))
		secondParent = extraWorkerCommit.CommitID
	}

	if len(rm.vcs.commits)+commitsToAdd > s.maxCommitsPerProject() {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusTooManyRequests, "commit_quota_exceeded", "project commit limit reached")
		return
	}
	if rm.vcs.totalBytes+bytesToAdd > s.maxProjectVCSBytes() {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusInsufficientStorage, "vcs_storage_limit", "project VCS storage quota exceeded")
		return
	}

	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		msg = fmt.Sprintf("Merge %s into %s", sourceLabel, targetBranch)
	}
	if len(msg) > maxCommitMessageLen {
		msg = msg[:maxCommitMessageLen]
	}

	if extraWorkerCommit != nil {
		rm.vcs.commits[extraWorkerCommit.CommitID] = extraWorkerCommit
		rm.vcs.totalBytes += int64(len(extraWorkerCommit.SnapshotJSON))
	}

	mergeCommit := buildVCSCommit(
		[]string{oursID, secondParent},
		targetBranch,
		authorID,
		msg,
		now.Add(time.Nanosecond),
		mergedJSON,
	)
	rm.vcs.commits[mergeCommit.CommitID] = mergeCommit
	rm.vcs.totalBytes += int64(len(mergeCommit.SnapshotJSON))
	rm.vcs.branches[targetBranch] = mergeCommit.CommitID
	if targetBranch == "main" {
		s.syncRoomMainLocked(rm, mergedJSON, mergedMeta)
	}
	out := cloneVCSCommit(mergeCommit)
	workerID := ""
	if extraWorkerCommit != nil {
		workerID = extraWorkerCommit.CommitID
	}
	rm.mu.Unlock()

	writeJSON(w, http.StatusCreated, CreateCommitResponse{
		ProjectID:      rm.id,
		Commit:         out,
		WorkerCommitID: workerID,
		AutoMerged:     len(mergeRes.Conflicts) == 0,
	})
}

func (s *Server) buildCandidateDocument(
	ctx context.Context,
	snap json.RawMessage,
	cmdEnv *CommandEnvelope,
	parentSnapJSON json.RawMessage,
	authorID string,
) (json.RawMessage, ProjectMeta, error) {
	if len(bytes.TrimSpace(snap)) > 0 {
		return s.canonicalizeDoc(snap)
	}
	env := *cmdEnv
	env.Author = authorID
	next, _, err := s.applyCommand(ctx, parentSnapJSON, env)
	if err != nil {
		return nil, ProjectMeta{}, err
	}
	return s.canonicalizeDoc(next)
}

func (s *Server) syncRoomMainLocked(rm *projectRoom, canonicalDoc json.RawMessage, meta ProjectMeta) {
	if len(canonicalDoc) == 0 {
		return
	}
	rm.history.commit(canonicalDoc, meta)
	rm.updatedAt = time.Now().UTC()
	rm.revisionSeq++
	s.persistRoomLocked(rm.id, canonicalDoc)
}
