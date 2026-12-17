package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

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
	if branch == "main" && !s.checkProtectedMainWrite(w, rm, "main", sess, "vcs.commit") {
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
		if _, existed := rm.vcs.commits[commit.CommitID]; !existed {
			rm.vcs.commits[commit.CommitID] = commit
			rm.vcs.totalBytes += int64(len(commit.SnapshotJSON))
		}
		rm.vcs.branches[branch] = commit.CommitID
		var revEntry docEntry
		var revSeq int64
		var syncedMain bool
		if branch == "main" {
			revEntry, revSeq, syncedMain = s.syncRoomMainLocked(rm, candidateJSON, candidateMeta)
		}
		out := cloneVCSCommit(commit)
		rm.mu.Unlock()

		if syncedMain {
			rm.broadcast(EventRevisionApplied, RevisionAppliedEvent{
				RevisionID:     revEntry.revision,
				ParentRevision: revEntry.parent,
				Op:             "vcs_commit",
				Author:         sess.User.Username,
				Summary:        msg,
				ChangedPaths:   []string{"*"},
				RevisionSeq:    revSeq,
			})
		}

		s.recordAudit(sess.User, "vcs.commit", rm.id, out.CommitID, "allow", map[string]string{"branch": branch})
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

	if _, existed := rm.vcs.commits[workerCommit.CommitID]; !existed {
		rm.vcs.commits[workerCommit.CommitID] = workerCommit
		rm.vcs.totalBytes += int64(len(workerCommit.SnapshotJSON))
	}
	if _, existed := rm.vcs.commits[mergeCommit.CommitID]; !existed {
		rm.vcs.commits[mergeCommit.CommitID] = mergeCommit
		rm.vcs.totalBytes += int64(len(mergeCommit.SnapshotJSON))
	}
	rm.vcs.branches[branch] = mergeCommit.CommitID
	var revEntry docEntry
	var revSeq int64
	var syncedMain bool
	if branch == "main" {
		revEntry, revSeq, syncedMain = s.syncRoomMainLocked(rm, mergedJSON, mergedMeta)
	}
	out := cloneVCSCommit(mergeCommit)
	rm.mu.Unlock()

	if syncedMain {
		rm.broadcast(EventRevisionApplied, RevisionAppliedEvent{
			RevisionID:     revEntry.revision,
			ParentRevision: revEntry.parent,
			Op:             "vcs_merge",
			Author:         sess.User.Username,
			Summary:        "Merge: " + msg,
			ChangedPaths:   []string{"*"},
			RevisionSeq:    revSeq,
		})
	}

	s.recordAudit(sess.User, "vcs.commit", rm.id, out.CommitID, "allow", map[string]string{"branch": branch, "auto_merged": "true"})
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
	if targetBranch == "main" && !s.checkProtectedMainWrite(w, rm, "main", sess, "vcs.merge") {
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
		if _, existed := rm.vcs.commits[extraWorkerCommit.CommitID]; !existed {
			rm.vcs.commits[extraWorkerCommit.CommitID] = extraWorkerCommit
			rm.vcs.totalBytes += int64(len(extraWorkerCommit.SnapshotJSON))
		}
	}

	mergeCommit := buildVCSCommit(
		[]string{oursID, secondParent},
		targetBranch,
		authorID,
		msg,
		now.Add(time.Nanosecond),
		mergedJSON,
	)
	if _, existed := rm.vcs.commits[mergeCommit.CommitID]; !existed {
		rm.vcs.commits[mergeCommit.CommitID] = mergeCommit
		rm.vcs.totalBytes += int64(len(mergeCommit.SnapshotJSON))
	}
	rm.vcs.branches[targetBranch] = mergeCommit.CommitID
	var revEntry docEntry
	var revSeq int64
	var syncedMain bool
	if targetBranch == "main" {
		revEntry, revSeq, syncedMain = s.syncRoomMainLocked(rm, mergedJSON, mergedMeta)
	}
	out := cloneVCSCommit(mergeCommit)
	workerID := ""
	if extraWorkerCommit != nil {
		workerID = extraWorkerCommit.CommitID
	}
	rm.mu.Unlock()

	if syncedMain {
		rm.broadcast(EventRevisionApplied, RevisionAppliedEvent{
			RevisionID:     revEntry.revision,
			ParentRevision: revEntry.parent,
			Op:             "vcs_merge",
			Author:         sess.User.Username,
			Summary:        msg,
			ChangedPaths:   []string{"*"},
			RevisionSeq:    revSeq,
		})
	}

	s.recordAudit(sess.User, "vcs.merge", rm.id, out.CommitID, "allow", map[string]string{"target_branch": targetBranch, "source": sourceLabel})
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

func (s *Server) syncRoomMainLocked(rm *projectRoom, canonicalDoc json.RawMessage, meta ProjectMeta) (docEntry, int64, bool) {
	if len(canonicalDoc) == 0 {
		return docEntry{}, 0, false
	}
	entry := rm.history.commit(canonicalDoc, meta)
	rm.updatedAt = time.Now().UTC()
	rm.revisionSeq++
	s.persistRoomLocked(rm.id, canonicalDoc)
	return entry, rm.revisionSeq, true
}
