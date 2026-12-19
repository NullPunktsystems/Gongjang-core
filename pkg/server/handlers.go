package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
)

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	s.mux.HandleFunc("GET /api/v1/auth/me", s.withAuth(s.handleMe))
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.withAuthNoSeat(s.handleLogout))

	s.mux.HandleFunc("GET /api/v1/projects", s.withAuth(s.handleListProjects))
	s.mux.HandleFunc("POST /api/v1/projects", s.withAuth(s.handleCreateProject))
	s.mux.HandleFunc("GET /api/v1/projects/{id}", s.withAuth(s.handleGetProject))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/commands", s.withAuth(s.handleSubmitCommand))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/undo", s.withAuth(s.handleUndo))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/redo", s.withAuth(s.handleRedo))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/presence", s.withAuth(s.handleGetPresence))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/presence", s.withAuth(s.handleUpdatePresence))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/events", s.withAuthOptions(s.handleEvents, true))

	s.mux.HandleFunc("POST /api/v1/projects/{id}/compute/{domain}", s.withAuth(s.handleCompute))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/compute/jobs", s.withAuth(s.handleListComputeJobs))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/compute/jobs/{job_id}", s.withAuth(s.handleGetComputeJob))

	s.mux.HandleFunc("GET /api/v1/projects/{id}/branches", s.withAuth(s.handleListBranches))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/branches", s.withAuth(s.handleCreateBranch))
	s.mux.HandleFunc("DELETE /api/v1/projects/{id}/branches/{branch...}", s.withAuth(s.handleDeleteBranch))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/tags", s.withAuth(s.handleListTags))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/tags", s.withAuth(s.handleCreateTag))
	s.mux.HandleFunc("DELETE /api/v1/projects/{id}/tags/{tag...}", s.withAuth(s.handleDeleteTag))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/commits", s.withAuth(s.handleListCommits))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/commits", s.withAuth(s.handleCreateCommit))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/commits/{commit_id}", s.withAuth(s.handleGetCommit))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/diff", s.withAuth(s.handleDiffCommits))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/merge", s.withAuth(s.handleMergeBranch))

	s.mux.HandleFunc("POST /api/v1/vaults", s.withAuth(s.handleCreateVault))
	s.mux.HandleFunc("GET /api/v1/vaults", s.withAuth(s.handleListVaults))
	s.mux.HandleFunc("GET /api/v1/vaults/{id}", s.withAuth(s.handleGetVault))
	s.mux.HandleFunc("PUT /api/v1/vaults/{id}", s.withAuth(s.handleUpdateVault))
	s.mux.HandleFunc("DELETE /api/v1/vaults/{id}", s.withAuth(s.handleDeleteVault))
	s.mux.HandleFunc("PUT /api/v1/vaults/{id}/collaborators", s.withAuth(s.handleSetVaultCollaborators))
	s.mux.HandleFunc("GET /api/v1/vaults/{id}/branches", s.withAuth(s.handleListVaultBranches))
	s.mux.HandleFunc("GET /api/v1/vaults/{id}/commits", s.withAuth(s.handleListVaultCommits))
	s.mux.HandleFunc("POST /api/v1/vaults/{id}/commits", s.withAuth(s.handlePushVaultCommit))

	s.registerEnterpriseRoutes()
}

type authedHandler func(w http.ResponseWriter, r *http.Request, sess *Session)

func (s *Server) withAuth(next authedHandler) http.HandlerFunc {
	return s.withAuthInternal(next, false, true)
}

func (s *Server) withAuthNoSeat(next authedHandler) http.HandlerFunc {
	return s.withAuthInternal(next, false, false)
}

func (s *Server) withAuthOptions(next authedHandler, allowQueryToken bool) http.HandlerFunc {
	return s.withAuthInternal(next, allowQueryToken, true)
}

func (s *Server) withAuthInternal(next authedHandler, allowQueryToken, enforceSeat bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := extractBearerToken(r, allowQueryToken)
		if tok == "" {
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "missing bearer token")
			return
		}
		now := s.nowUTC()
		s.authMu.RLock()
		sess, ok := s.sessions[tok]
		s.authMu.RUnlock()
		if !ok {
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired session token")
			return
		}
		if now.After(sess.ExpiresAt) {
			s.authMu.Lock()
			delete(s.sessions, tok)
			s.evictExpiredSessionsLocked(now)
			s.authMu.Unlock()
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired session token")
			return
		}
		if enforceSeat && !s.checkSeat(w, r, sess) {
			return
		}
		next(w, r, sess)
	}
}

func extractBearerToken(r *http.Request, allowQuery bool) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if allowQuery {
		if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" {
			return q
		}
	}
	return ""
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	mode := "enterprise"
	if s.cfg.LocalPeerMode {
		mode = "local-peer"
	} else if s.cfg.Integrated {
		mode = "integrated"
	}
	s.roomsMu.RLock()
	cnt := len(s.rooms)
	s.roomsMu.RUnlock()
	tier, seatsActive, seatsMax := s.licenseHealthMeta()
	writeJSON(w, http.StatusOK, HealthResponse{
		Status:       "ok",
		Mode:         mode,
		Version:      ServerVersion,
		StartedAt:    s.startedAt,
		UptimeSec:    time.Since(s.startedAt).Seconds(),
		ProjectCount: cnt,
		LicenseTier:  tier,
		SeatsActive:  seatsActive,
		SeatsMax:     seatsMax,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.authMu.RLock()
	su, ok := s.users[strings.TrimSpace(req.Username)]
	s.authMu.RUnlock()
	if !ok {
		_ = verifyPassword("00000000000000000000000000000000", req.Password, make([]byte, 32))
		writeAPIError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	if !verifyPassword(su.SaltHex, req.Password, su.PassHash) {
		writeAPIError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}

	tok, err := randomHexToken("gj_tok_", 32)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to generate session token")
		return
	}
	now := s.nowUTC()
	sess := &Session{
		Token:     tok,
		User:      su.User,
		CreatedAt: now,
		ExpiresAt: now.Add(s.cfg.SessionTTL),
	}
	s.authMu.Lock()
	s.evictExpiredSessionsLocked(now)
	s.sessions[tok] = sess
	s.authMu.Unlock()

	writeJSON(w, http.StatusOK, LoginResponse{
		Token:     sess.Token,
		User:      sess.User,
		ExpiresAt: sess.ExpiresAt,
	})
}

func (s *Server) handleMe(w http.ResponseWriter, _ *http.Request, sess *Session) {
	writeJSON(w, http.StatusOK, sess.User)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, sess *Session) {
	s.authMu.Lock()
	delete(s.sessions, sess.Token)
	s.authMu.Unlock()
	s.releaseSeat(r, sess)
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
}

func (s *Server) handleListProjects(w http.ResponseWriter, _ *http.Request, _ *Session) {
	s.roomsMu.RLock()
	list := make([]ProjectSummary, 0, len(s.rooms))
	for _, rm := range s.rooms {
		rm.mu.RLock()
		cur := rm.history.current()
		list = append(list, ProjectSummary{
			ID:             rm.id,
			Name:           cur.meta.Name,
			Classification: cur.meta.Classification,
			Revision:       cur.revision,
			ActiveUsers:    rm.activeSubscriberCount(),
			UpdatedAt:      rm.updatedAt,
		})
		rm.mu.RUnlock()
	}
	s.roomsMu.RUnlock()

	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	writeJSON(w, http.StatusOK, map[string]any{"projects": list})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		s.recordAudit(sess.User, "project.create", "", "", "deny", map[string]string{"reason": "read_only_role"})
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot create projects", sess.User.Role))
		return
	}
	var req CreateProjectRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}

	var rawDoc json.RawMessage
	var err error
	if len(bytes.TrimSpace(req.Document)) > 0 {
		rawDoc = req.Document
	} else {
		rawDoc, err = s.adapter.NewTemplate(req.Template, req.Name, req.Description)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_template", err.Error())
			return
		}
	}

	canon, meta, err := s.canonicalizeDoc(rawDoc)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_document", err.Error())
		return
	}
	if meta.Name == "" {
		meta.Name = req.Name
	}

	projID := sanitizeProjectID(req.ID)
	if projID == "" {
		projID = sanitizeProjectID(meta.Name)
	}
	if projID == "" {
		projID, _ = randomHexToken("proj_", 6)
	}

	room := newProjectRoom(projID, canon, meta, sess.User.ID)

	s.roomsMu.Lock()
	if _, exists := s.rooms[projID]; exists {
		s.roomsMu.Unlock()
		writeAPIError(w, http.StatusConflict, "project_exists", fmt.Sprintf("project %q already exists", projID))
		return
	}
	s.rooms[projID] = room
	s.roomsMu.Unlock()

	room.mu.Lock()
	s.persistRoomLocked(projID, canon)
	room.mu.Unlock()

	s.recordAudit(sess.User, "project.create", projID, projID, "allow", nil)
	writeJSON(w, http.StatusCreated, roomSnapshot(room))
}

func roomSnapshot(rm *projectRoom) ProjectSnapshot {
	rm.mu.RLock()
	defer rm.mu.RUnlock()
	cur := rm.history.current()
	pres := make(map[string]Presence, len(rm.presence))
	for k, v := range rm.presence {
		pres[k] = v
	}
	return ProjectSnapshot{
		ID:          rm.id,
		Name:        cur.meta.Name,
		Revision:    cur.revision,
		Document:    bytes.Clone(cur.raw),
		Presence:    pres,
		UpdatedAt:   rm.updatedAt,
		RevisionSeq: rm.revisionSeq,
	}
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	writeJSON(w, http.StatusOK, roomSnapshot(rm))
}

func (s *Server) handleSubmitCommand(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		s.recordAudit(sess.User, "project.command", r.PathValue("id"), "main", "deny", map[string]string{"reason": "read_only_role"})
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q is read-only and cannot submit commands", sess.User.Role))
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	if !s.checkProtectedMainWrite(w, rm, "main", sess, "project.command") {
		return
	}

	var env CommandEnvelope
	if err := decodeJSON(r, &env); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if env.BaseRevision == "" {
		writeAPIError(w, http.StatusBadRequest, "missing_base_revision", "base_revision is required for optimistic concurrency control")
		return
	}
	env.Author = sess.User.Username

	rm.mu.Lock()
	cur := rm.history.current()
	if env.BaseRevision != cur.revision {
		conflict := ConflictError{
			Code:             "revision_conflict",
			Message:          fmt.Sprintf("stale base_revision %s; current revision is %s", env.BaseRevision, cur.revision),
			ExpectedRevision: env.BaseRevision,
			CurrentRevision:  cur.revision,
			CurrentDocument:  bytes.Clone(cur.raw),
		}
		rm.mu.Unlock()
		writeJSON(w, http.StatusConflict, conflict)
		return
	}

	rawNext, diff, err := s.applyCommand(r.Context(), bytes.Clone(cur.raw), env)
	if err != nil {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusBadRequest, "command_failed", err.Error())
		return
	}
	canonNext, nextMeta, err := s.canonicalizeDoc(rawNext)
	if err != nil {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusBadRequest, "invalid_document", err.Error())
		return
	}

	entry := rm.history.commit(canonNext, nextMeta)
	rm.updatedAt = time.Now().UTC()
	rm.revisionSeq++
	revSeq := rm.revisionSeq
	s.persistRoomLocked(rm.id, canonNext)
	rm.mu.Unlock()

	rm.broadcast(EventRevisionApplied, RevisionAppliedEvent{
		RevisionID:     entry.revision,
		ParentRevision: entry.parent,
		Op:             env.Op,
		Author:         env.Author,
		Summary:        diff.HumanSummary,
		ChangedPaths:   diff.ChangedPaths,
		RevisionSeq:    revSeq,
	})

	s.recordAudit(sess.User, "project.command", rm.id, string(entry.revision), "allow", map[string]string{"op": env.Op})

	writeJSON(w, http.StatusOK, CommandResult{
		ProjectID:      rm.id,
		Revision:       entry.revision,
		ParentRevision: entry.parent,
		Op:             env.Op,
		Author:         env.Author,
		Diff:           diff,
		Document:       bytes.Clone(entry.raw),
		RevisionSeq:    revSeq,
	})
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request, sess *Session) {
	s.handleUndoRedo(w, r, sess, true)
}

func (s *Server) handleRedo(w http.ResponseWriter, r *http.Request, sess *Session) {
	s.handleUndoRedo(w, r, sess, false)
}

func (s *Server) handleUndoRedo(w http.ResponseWriter, r *http.Request, sess *Session, isUndo bool) {
	op := "redo"
	if isUndo {
		op = "undo"
	}
	if !sess.User.Role.CanMutate() {
		s.recordAudit(sess.User, "project."+op, r.PathValue("id"), "main", "deny", map[string]string{"reason": "read_only_role"})
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot %s", sess.User.Role, op))
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	if !s.checkProtectedMainWrite(w, rm, "main", sess, "project."+op) {
		return
	}

	var occReq struct {
		BaseRevision RevisionID `json:"base_revision,omitempty"`
	}
	if r.Body != nil {
		if err := decodeJSONOptional(r, &occReq); err != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}

	rm.mu.Lock()
	cur := rm.history.current()
	if occReq.BaseRevision != "" && occReq.BaseRevision != cur.revision {
		conflict := ConflictError{
			Code:             "revision_conflict",
			Message:          fmt.Sprintf("stale base_revision %s; current revision is %s", occReq.BaseRevision, cur.revision),
			ExpectedRevision: occReq.BaseRevision,
			CurrentRevision:  cur.revision,
			CurrentDocument:  bytes.Clone(cur.raw),
		}
		rm.mu.Unlock()
		writeJSON(w, http.StatusConflict, conflict)
		return
	}
	prevRev := cur.revision
	var next docEntry
	var err error
	if isUndo {
		next, err = rm.history.undo()
	} else {
		next, err = rm.history.redo()
	}
	if err != nil {
		rm.mu.Unlock()
		writeAPIError(w, http.StatusConflict, op+"_unavailable", err.Error())
		return
	}
	rm.updatedAt = time.Now().UTC()
	rm.revisionSeq++
	revSeq := rm.revisionSeq
	s.persistRoomLocked(rm.id, next.raw)
	rm.mu.Unlock()

	summary := "Redo"
	if isUndo {
		summary = "Undo"
	}
	diff := DiffSummary{ChangedPaths: []string{"*"}, HumanSummary: summary}
	rm.broadcast(EventRevisionApplied, RevisionAppliedEvent{
		RevisionID:     next.revision,
		ParentRevision: prevRev,
		Op:             op,
		Author:         sess.User.Username,
		Summary:        diff.HumanSummary,
		ChangedPaths:   diff.ChangedPaths,
		RevisionSeq:    revSeq,
	})

	writeJSON(w, http.StatusOK, CommandResult{
		ProjectID:      rm.id,
		Revision:       next.revision,
		ParentRevision: prevRev,
		Op:             op,
		Author:         sess.User.Username,
		Diff:           diff,
		Document:       bytes.Clone(next.raw),
		RevisionSeq:    revSeq,
	})
}

func (s *Server) handleGetPresence(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	rm.mu.RLock()
	pres := make(map[string]Presence, len(rm.presence))
	for k, v := range rm.presence {
		pres[k] = v
	}
	rm.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"presence": pres})
}

func (s *Server) handleUpdatePresence(w http.ResponseWriter, r *http.Request, sess *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	var req Presence
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	p := Presence{
		UserID:       sess.User.ID,
		DisplayName:  sess.User.DisplayName,
		ColorHex:     sess.User.ColorHex,
		ActiveMode:   req.ActiveMode,
		SelectedComp: req.SelectedComp,
		UpdatedAt:    time.Now().UTC(),
	}
	if req.ColorHex != "" {
		p.ColorHex = req.ColorHex
	}

	rm.mu.Lock()
	rm.presence[sess.User.ID] = p
	rm.mu.Unlock()

	rm.broadcast(EventPresenceUpdated, PresenceUpdatedEvent{Presence: p})
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, sess *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "streaming_unsupported", "streaming unsupported")
		return
	}

	releaseSSESeat, ok := s.connectSSESeat(w, r, sess)
	if !ok {
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	sub := rm.addSubscriber(sess.User)
	defer func() {
		rm.removeSubscriber(sub.id)
		releaseSSESeat()
		rm.broadcast(EventUserLeft, UserPresenceEvent{
			UserID:      sess.User.ID,
			DisplayName: sess.User.DisplayName,
			Role:        sess.User.Role,
			ColorHex:    sess.User.ColorHex,
		})
	}()

	_, _ = fmt.Fprintf(w, ": connected project=%s user=%s\n\n", rm.id, sess.User.Username)
	flusher.Flush()

	rm.broadcast(EventUserJoined, UserPresenceEvent{
		UserID:      sess.User.ID,
		DisplayName: sess.User.DisplayName,
		Role:        sess.User.Role,
		ColorHex:    sess.User.ColorHex,
	})

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.shutdownCtx.Done():
			return
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev := <-sub.ch:
			raw, err := fastjson.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, raw); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("decode json: %w", err)
	}
	if err := fastjson.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("decode json: %w", err)
	}
	return nil
}

func decodeJSONOptional(r *http.Request, dst any) error {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return fastjson.Unmarshal(raw, dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if raw, err := fastjson.Marshal(v); err == nil {
		_, _ = w.Write(raw)
		_, _ = w.Write([]byte{'\n'})
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func writeAPIError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, APIError{
		Code:    code,
		Message: msg,
		Status:  status,
	})
}

func sanitizeProjectID(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-_")
}
