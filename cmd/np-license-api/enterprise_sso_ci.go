package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/server"
)

// Type aliases expose zero-cloud-lock-in OIDC, SSO, SCIM, and LTS types in cmd/np-license-api.
type (
	LTSPolicy             = server.LTSPolicy
	OIDCClaims            = server.OIDCClaims
	OIDCProvider          = server.OIDCProvider
	SSOAssertionVerifier  = server.SSOAssertionVerifier
	SCIMUserResource      = server.SCIMUserResource
	SCIMDirectorySync     = server.SCIMDirectorySync
	CIServiceTokenPayload = server.CIServiceTokenPayload
)

const orgAuditGenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

const wave5EnterpriseSchemaSQL = `
CREATE TABLE IF NOT EXISTS org_audit_log (
	id TEXT PRIMARY KEY,
	org_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
	seq INTEGER NOT NULL,
	actor_user_id TEXT NOT NULL,
	actor_label TEXT NOT NULL,
	action TEXT NOT NULL,
	target TEXT NOT NULL DEFAULT '',
	outcome TEXT NOT NULL DEFAULT 'allow',
	details_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	prev_hash TEXT NOT NULL,
	entry_hash TEXT NOT NULL,
	UNIQUE(org_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_org_audit_log_org_seq ON org_audit_log(org_id, seq);

CREATE TABLE IF NOT EXISTS org_ci_tokens (
	token_id TEXT PRIMARY KEY,
	org_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	scopes_json TEXT NOT NULL,
	pinned_version TEXT NOT NULL DEFAULT '',
	issued_at TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	revoked_at TEXT,
	created_by TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_org_ci_tokens_org_id ON org_ci_tokens(org_id);

CREATE TABLE IF NOT EXISTS org_delegated_certs (
	cert_id TEXT PRIMARY KEY,
	org_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
	org_pub_key_b64 TEXT NOT NULL,
	max_seats INTEGER NOT NULL,
	not_before TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	cert_json TEXT NOT NULL,
	revoked_at TEXT,
	created_by TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_org_delegated_certs_org_id ON org_delegated_certs(org_id);
`

func initWave5EnterpriseSchema(db *sql.DB) error {
	if _, err := db.Exec(wave5EnterpriseSchemaSQL); err != nil {
		return fmt.Errorf("init wave5 enterprise schema: %w", err)
	}
	return nil
}

func (s *Server) registerWave5EnterpriseRoutes() {
	// #156 Org Admin Tamper-Evident Audit Log Export (JSON & CSV)
	s.mux.HandleFunc("GET /api/v1/org/audit/export", s.handleExportOrgAuditLog)

	// #159 Headless CI Service Tokens, LTS Pinning & Zero-Cloud OIDC/SSO/SCIM Hooks
	s.mux.HandleFunc("GET /api/v1/ci/lts", s.handleGetCILTS)
	s.mux.HandleFunc("GET /api/v1/ci/verify", s.handleVerifyCIToken)
	s.mux.HandleFunc("POST /api/v1/ci/verify", s.handleVerifyCIToken)
	s.mux.HandleFunc("GET /api/v1/org/ci-tokens", s.handleListOrgCITokens)
	s.mux.HandleFunc("POST /api/v1/org/ci-tokens", s.handleCreateOrgCIToken)
	s.mux.HandleFunc("DELETE /api/v1/org/ci-tokens/{id}", s.handleRevokeOrgCIToken)

	s.mux.HandleFunc("POST /api/v1/auth/sso/callback", s.handleSSOCallback)
	s.mux.HandleFunc("POST /api/v1/org/scim/v2/Users", s.handleOrgSCIMUpsertUser)
	s.mux.HandleFunc("PATCH /api/v1/org/scim/v2/Users/{handle}", s.handleOrgSCIMPatchUser)

	// Delegated-Ed25519 Air-Gapped 3-Tier Seat Certificate Chain
	s.mux.HandleFunc("GET /api/v1/org/delegated-cert", s.handleListOrgDelegatedCerts)
	s.mux.HandleFunc("POST /api/v1/org/delegated-cert", s.handleIssueOrgDelegatedCert)
	s.mux.HandleFunc("POST /api/v1/delegated-seat/verify", s.handleVerifyDelegatedSeatBundle)
}

// --- #156 Org Admin Hash-Chained Audit Log & JSON/CSV Export ---

func canonicalOrgAuditDetails(details map[string]string) string {
	if len(details) == 0 {
		return "{}"
	}
	keys := make([]string, 0, len(details))
	for k := range details {
		if strings.TrimSpace(k) != "" {
			keys = append(keys, strings.TrimSpace(k))
		}
	}
	if len(keys) == 0 {
		return "{}"
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		vb, _ := json.Marshal(details[k])
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')
	return b.String()
}

func computeOrgAuditHash(ev server.AuditEvent) string {
	var b strings.Builder
	b.WriteString("nullpunkt.audit.v1\n")
	b.WriteString(strconv.FormatInt(ev.Seq, 10))
	b.WriteByte('\n')
	b.WriteString(ev.EventID)
	b.WriteByte('\n')
	b.WriteString(ev.Timestamp)
	b.WriteByte('\n')
	b.WriteString(ev.ActorID)
	b.WriteByte('\n')
	b.WriteString(ev.ActorRole)
	b.WriteByte('\n')
	b.WriteString(ev.Action)
	b.WriteByte('\n')
	b.WriteString(ev.ProjectID)
	b.WriteByte('\n')
	b.WriteString(ev.Target)
	b.WriteByte('\n')
	b.WriteString(ev.Outcome)
	b.WriteByte('\n')
	b.WriteString(ev.DetailsJSON)
	b.WriteByte('\n')
	b.WriteString(ev.PrevHash)
	b.WriteByte('\n')
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// AppendOrgAuditEvent atomically appends a hash-chained organization audit event in SQLite.
func (s *Store) AppendOrgAuditEvent(ctx context.Context, orgID, actorUserID, actorRole, action, target, outcome string, details map[string]string, now time.Time) (*server.AuditEvent, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var lastSeq int64
	var prevHash string
	err = tx.QueryRowContext(ctx,
		`SELECT seq, entry_hash FROM org_audit_log WHERE org_id = ? ORDER BY seq DESC LIMIT 1`,
		orgID,
	).Scan(&lastSeq, &prevHash)
	if errors.Is(err, sql.ErrNoRows) {
		lastSeq = 0
		prevHash = orgAuditGenesisHash
	} else if err != nil {
		return nil, err
	}

	seq := lastSeq + 1
	evID := fmt.Sprintf("oaud_%s_%06d", strings.TrimPrefix(orgID, "org_"), seq)
	ts := now.UTC().Format(time.RFC3339Nano)
	detailsJSON := canonicalOrgAuditDetails(details)
	if strings.TrimSpace(outcome) == "" {
		outcome = "allow"
	}
	if strings.TrimSpace(actorRole) == "" {
		actorRole = "org_admin"
	}

	ev := server.AuditEvent{
		Seq:         seq,
		EventID:     evID,
		Timestamp:   ts,
		ActorID:     strings.TrimSpace(actorUserID),
		ActorRole:   strings.TrimSpace(actorRole),
		Action:      strings.TrimSpace(action),
		ProjectID:   strings.TrimSpace(orgID),
		Target:      strings.TrimSpace(target),
		Outcome:     strings.TrimSpace(outcome),
		Details:     details,
		DetailsJSON: detailsJSON,
		PrevHash:    prevHash,
	}
	ev.Hash = computeOrgAuditHash(ev)

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO org_audit_log (id, org_id, seq, actor_user_id, actor_label, action, target, outcome, details_json, created_at, prev_hash, entry_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.EventID, orgID, ev.Seq, ev.ActorID, ev.ActorRole, ev.Action, ev.Target, ev.Outcome, ev.DetailsJSON, ev.Timestamp, ev.PrevHash, ev.Hash,
	); err != nil {
		return nil, fmt.Errorf("insert org_audit_log: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &ev, nil
}

// ListOrgAuditEvents returns the ordered hash-chained audit events for orgID and validates the chain.
func (s *Store) ListOrgAuditEvents(ctx context.Context, orgID string) ([]server.AuditEvent, string, bool, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT seq, id, created_at, actor_user_id, actor_label, action, org_id, target, outcome, details_json, prev_hash, entry_hash
		FROM org_audit_log WHERE org_id = ? ORDER BY seq ASC`, orgID)
	if err != nil {
		return nil, "", false, err
	}
	defer func() { _ = rows.Close() }()

	events := []server.AuditEvent{}
	head := orgAuditGenesisHash
	for rows.Next() {
		var ev server.AuditEvent
		if err := rows.Scan(&ev.Seq, &ev.EventID, &ev.Timestamp, &ev.ActorID, &ev.ActorRole, &ev.Action, &ev.ProjectID, &ev.Target, &ev.Outcome, &ev.DetailsJSON, &ev.PrevHash, &ev.Hash); err != nil {
			return nil, "", false, err
		}
		if ev.DetailsJSON != "" && ev.DetailsJSON != "{}" {
			_ = json.Unmarshal([]byte(ev.DetailsJSON), &ev.Details)
		}
		head = ev.Hash
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, "", false, err
	}
	valid := server.VerifyAuditChain(events) == nil
	return events, head, valid, nil
}

func (s *Server) recordOrgAdminAudit(ctx context.Context, actor *User, orgID, action, target string, details map[string]string) {
	if s == nil || s.store == nil || strings.TrimSpace(orgID) == "" {
		return
	}
	actorID := "system"
	if actor != nil && actor.ID != "" {
		actorID = actor.ID
	}
	_, _ = s.store.AppendOrgAuditEvent(ctx, orgID, actorID, "org_admin", action, target, "allow", details, s.now())
}

func sanitizeAuditCSVCell(v string) string {
	if v == "" {
		return ""
	}
	switch v[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + v
	default:
		return v
	}
}

func (s *Server) handleExportOrgAuditLog(w http.ResponseWriter, r *http.Request) {
	_, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}
	events, head, valid, err := s.store.ListOrgAuditEvents(r.Context(), org.ID)
	if err != nil {
		s.logger().Error("export org audit log failed", "org_id", org.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	switch format {
	case "json":
		writeJSON(w, http.StatusOK, server.AuditExportEnvelope{
			Schema:     server.AuditExportSchema,
			ExportedAt: s.now().UTC().Format(time.RFC3339),
			ChainValid: valid,
			HeadHash:   head,
			Count:      len(events),
			Events:     events,
		})
	case "csv":
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		_ = cw.Write([]string{"seq", "event_id", "timestamp", "actor_id", "actor_role", "action", "org_id", "target", "outcome", "details_json", "prev_hash", "hash"})
		for _, ev := range events {
			_ = cw.Write([]string{
				strconv.FormatInt(ev.Seq, 10),
				ev.EventID,
				ev.Timestamp,
				sanitizeAuditCSVCell(ev.ActorID),
				sanitizeAuditCSVCell(ev.ActorRole),
				sanitizeAuditCSVCell(ev.Action),
				sanitizeAuditCSVCell(ev.ProjectID),
				sanitizeAuditCSVCell(ev.Target),
				sanitizeAuditCSVCell(ev.Outcome),
				ev.DetailsJSON,
				ev.PrevHash,
				ev.Hash,
			})
		}
		cw.Flush()
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="org-audit-log.csv"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_format"})
	}
}

// --- #159 Headless CI Service Tokens, LTS Pinning & OIDC/SSO/SCIM Hooks ---

// OrgCITokenRecord summarizes a stored CI service token without exposing its raw bearer secret.
type OrgCITokenRecord struct {
	TokenID       string   `json:"token_id"`
	OrgID         string   `json:"org_id"`
	Name          string   `json:"name"`
	Scopes        []string `json:"scopes"`
	PinnedVersion string   `json:"pinned_version,omitempty"`
	IssuedAt      string   `json:"issued_at"`
	ExpiresAt     string   `json:"expires_at"`
	RevokedAt     string   `json:"revoked_at,omitempty"`
	CreatedBy     string   `json:"created_by"`
}

func (s *Server) effectiveLTSPolicy() LTSPolicy {
	pol := s.cfg.LTSPolicy
	if pol.CurrentVersion == "" {
		pol.CurrentVersion = "1.29.0"
	}
	if pol.LTSChannel == "" {
		pol.LTSChannel = "2026.1-lts"
	}
	return pol
}

func (s *Server) handleGetCILTS(w http.ResponseWriter, _ *http.Request) {
	pol := s.effectiveLTSPolicy()
	w.Header().Set("X-Nullpunkt-LTS-Version", pol.CurrentVersion)
	writeJSON(w, http.StatusOK, pol)
}

func (s *Store) InsertOrgCIToken(ctx context.Context, rec OrgCITokenRecord) error {
	scopesRaw, err := json.Marshal(rec.Scopes)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO org_ci_tokens (token_id, org_id, name, scopes_json, pinned_version, issued_at, expires_at, revoked_at, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULL, ?)`,
		rec.TokenID, rec.OrgID, rec.Name, string(scopesRaw), rec.PinnedVersion, rec.IssuedAt, rec.ExpiresAt, rec.CreatedBy,
	)
	return err
}

func (s *Store) ListOrgCITokens(ctx context.Context, orgID string) ([]OrgCITokenRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT token_id, org_id, name, scopes_json, pinned_version, issued_at, expires_at, COALESCE(revoked_at,''), created_by
		FROM org_ci_tokens WHERE org_id = ? ORDER BY issued_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []OrgCITokenRecord{}
	for rows.Next() {
		var rec OrgCITokenRecord
		var scopesJSON string
		if err := rows.Scan(&rec.TokenID, &rec.OrgID, &rec.Name, &scopesJSON, &rec.PinnedVersion, &rec.IssuedAt, &rec.ExpiresAt, &rec.RevokedAt, &rec.CreatedBy); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(scopesJSON), &rec.Scopes)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) RevokeOrgCIToken(ctx context.Context, orgID, tokenID string, now time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE org_ci_tokens SET revoked_at = ? WHERE org_id = ? AND token_id = ? AND revoked_at IS NULL`,
		now.UTC().Format(time.RFC3339), orgID, strings.TrimSpace(tokenID),
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) IsCITokenRevoked(ctx context.Context, tokenID string) bool {
	var revoked sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT revoked_at FROM org_ci_tokens WHERE token_id = ?`, strings.TrimSpace(tokenID)).Scan(&revoked)
	if err != nil {
		return true
	}
	return revoked.Valid && strings.TrimSpace(revoked.String) != ""
}

func (s *Server) handleListOrgCITokens(w http.ResponseWriter, r *http.Request) {
	_, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	list, err := s.store.ListOrgCITokens(r.Context(), org.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": list})
}

func (s *Server) handleCreateOrgCIToken(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Name          string   `json:"name"`
		Scopes        []string `json:"scopes"`
		PinnedVersion string   `json:"pinned_version,omitempty"`
		TTLHours      int      `json:"ttl_hours,omitempty"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "ci-runner"
	}
	if len(req.Scopes) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "scopes_required"})
		return
	}
	ttlHours := req.TTLHours
	if ttlHours <= 0 {
		ttlHours = 24 * 30
	}
	if ttlHours > 24*365 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ttl_hours_exceeds_365d"})
		return
	}

	tokID, err := generatePrefixedID("cit_", 10)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	now := s.now().UTC()
	payload := CIServiceTokenPayload{
		TokenID:       tokID,
		OrgID:         org.ID,
		Scopes:        req.Scopes,
		PinnedVersion: strings.TrimSpace(req.PinnedVersion),
		IssuedAt:      now.Format(time.RFC3339),
		ExpiresAt:     now.Add(time.Duration(ttlHours) * time.Hour).Format(time.RFC3339),
	}
	signed, err := server.MintCIServiceToken(s.cfg.SigningKey, payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	rec := OrgCITokenRecord{
		TokenID:       tokID,
		OrgID:         org.ID,
		Name:          name,
		Scopes:        req.Scopes,
		PinnedVersion: payload.PinnedVersion,
		IssuedAt:      payload.IssuedAt,
		ExpiresAt:     payload.ExpiresAt,
		CreatedBy:     adminUser.ID,
	}
	if err := s.store.InsertOrgCIToken(r.Context(), rec); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	s.recordOrgAdminAudit(r.Context(), adminUser, org.ID, "ci_token.mint", tokID, map[string]string{
		"name":           name,
		"pinned_version": payload.PinnedVersion,
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":  signed,
		"record": rec,
	})
}

func (s *Server) handleRevokeOrgCIToken(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	tokID := strings.TrimSpace(r.PathValue("id"))
	if err := s.store.RevokeOrgCIToken(r.Context(), org.ID, tokID, s.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "ci_token_not_found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	s.recordOrgAdminAudit(r.Context(), adminUser, org.ID, "ci_token.revoke", tokID, nil)
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true, "token_id": tokID})
}

func (s *Server) verifyBearerCIToken(w http.ResponseWriter, r *http.Request, requiredScope string) (*CIServiceTokenPayload, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) <= 7 || !strings.EqualFold(auth[:7], "Bearer ") {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing_bearer_token"})
		return nil, false
	}
	rawTok := strings.TrimSpace(auth[7:])
	pub := s.cfg.SigningKey.Public().(ed25519.PublicKey)
	payload, err := server.VerifyCIServiceToken(rawTok, []ed25519.PublicKey{pub}, s.now().UTC(), func(id string) bool {
		return s.store.IsCITokenRevoked(r.Context(), id)
	})
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_ci_token", "message": err.Error()})
		return nil, false
	}
	if !server.HasCIScope(payload, requiredScope) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "insufficient_ci_scope", "required_scope": requiredScope})
		return nil, false
	}
	lts := s.effectiveLTSPolicy()
	w.Header().Set("X-Nullpunkt-LTS-Version", lts.CurrentVersion)
	clientVer := strings.TrimSpace(r.Header.Get(server.HeaderCIVersion))
	if err := server.CheckCIVersionPin(payload.PinnedVersion, clientVer, lts); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "ci_version_pin_mismatch", "message": err.Error()})
		return nil, false
	}
	return payload, true
}

func (s *Server) handleVerifyCIToken(w http.ResponseWriter, r *http.Request) {
	reqScope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if reqScope == "" {
		reqScope = server.CIScopeSweep
	}
	payload, ok := s.verifyBearerCIToken(w, r, reqScope)
	if !ok {
		return
	}
	lts := s.effectiveLTSPolicy()
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":          true,
		"token_id":       payload.TokenID,
		"org_id":         payload.OrgID,
		"scopes":         payload.Scopes,
		"pinned_version": payload.PinnedVersion,
		"expires_at":     payload.ExpiresAt,
		"lts_channel":    lts.LTSChannel,
		"server_version": lts.CurrentVersion,
	})
}

// --- Zero-Cloud-Lock-In SSO & SCIM 2.0 Directory Sync Implementation ---

func (s *Server) handleSSOCallback(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if s.cfg.SSOAssertionVerifier == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "sso_not_configured"})
		return
	}
	expectedAud := strings.TrimSpace(s.cfg.SSOExpectedAudience)
	if expectedAud == "" {
		expectedAud = strings.TrimSpace(s.cfg.PublicAPIBaseURL)
	}
	if expectedAud == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "sso_not_configured"})
		return
	}
	var req struct {
		Assertion string `json:"assertion"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	now := s.now().UTC()
	claims, err := s.cfg.SSOAssertionVerifier.VerifyAssertion(r.Context(), []byte(req.Assertion), expectedAud, now)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_sso_assertion"})
		return
	}
	email := normalizeEmail(claims.Email)
	if email == "" || !strings.Contains(email, "@") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sso_email_required"})
		return
	}
	u, _, err := s.store.UpsertUserByEmail(r.Context(), email, claims.DisplayName, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	mfaMethod := ""
	if claims.MFAVerified {
		mfaMethod = "sso"
	}
	sessTok, err := s.store.CreateSessionWithMFA(r.Context(), u.ID, "web", webSessionTTL, mfaMethod, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	s.setSessionCookie(w, r, sessTok)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"user_id": u.ID,
		"email":   u.Email,
	})
}

// UpsertSCIMUser implements SCIMDirectorySync on Store for zero-cloud Enterprise directory provisioning.
func (s *Store) UpsertSCIMUser(ctx context.Context, orgID string, res SCIMUserResource, now time.Time) (string, error) {
	if !res.Active {
		ident := firstNonEmpty(res.Email, res.UserName)
		return "", s.DeactivateSCIMUser(ctx, orgID, ident, now)
	}
	email := normalizeEmail(res.Email)
	if email != "" && strings.Contains(email, "@") {
		seat, err := s.AddOrgSeat(ctx, orgID, email, now)
		if err != nil {
			return "", err
		}
		_, _ = s.AppendOrgAuditEvent(ctx, orgID, "scim", "scim_sync", "scim.upsert_seat", seat.ID, "allow", map[string]string{"email": email}, now)
		return seat.ID, nil
	}
	uname := strings.ToLower(strings.TrimSpace(res.UserName))
	if !isValidManagedUsername(uname) {
		return "", errors.New("scim: valid email or managed username is required")
	}
	seats, _, _, err := s.BatchCreateManagedSeats(ctx, orgID, "https://nullpunkt.xenoo.dev", []string{uname}, 48, now)
	if err != nil {
		return "", err
	}
	_, _ = s.AppendOrgAuditEvent(ctx, orgID, "scim", "scim_sync", "scim.upsert_managed_seat", seats[0].ID, "allow", map[string]string{"handle": seats[0].LoginHandle}, now)
	return seats[0].ID, nil
}

// DeactivateSCIMUser implements SCIMDirectorySync on Store, removing the org seat and revoking active sessions.
func (s *Store) DeactivateSCIMUser(ctx context.Context, orgID, ident string, now time.Time) error {
	ident = strings.TrimSpace(ident)
	if ident == "" {
		return errors.New("scim: identifier is required")
	}
	var seatID, userID string
	_ = s.db.QueryRowContext(ctx, `
		SELECT id, COALESCE(user_id,'') FROM org_seats
		WHERE org_id = ? AND role = 'member' AND (LOWER(COALESCE(email,'')) = ? OR LOWER(COALESCE(login_handle,'')) = ? OR id = ?)
		LIMIT 1`, orgID, strings.ToLower(ident), strings.ToLower(ident), ident,
	).Scan(&seatID, &userID)
	if seatID == "" {
		return ErrNotFound
	}
	if err := s.RemoveOrgSeat(ctx, orgID, seatID, ""); err != nil {
		return err
	}
	if userID != "" {
		_ = s.RevokeAllUserSessions(ctx, userID)
	}
	_, _ = s.AppendOrgAuditEvent(ctx, orgID, "scim", "scim_sync", "scim.deactivate_seat", seatID, "allow", map[string]string{"ident": ident}, now)
	return nil
}

func (s *Server) authorizeOrgSCIM(w http.ResponseWriter, r *http.Request) (string, bool) {
	if strings.HasPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer "+server.CIServiceTokenPrefix) ||
		strings.HasPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "bearer "+server.CIServiceTokenPrefix) {
		p, ok := s.verifyBearerCIToken(w, r, server.CIScopeSCIMWrite)
		if !ok {
			return "", false
		}
		return p.OrgID, true
	}
	if !s.checkCSRF(w, r) {
		return "", false
	}
	_, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return "", false
	}
	return org.ID, true
}

func (s *Server) handleOrgSCIMUpsertUser(w http.ResponseWriter, r *http.Request) {
	orgID, ok := s.authorizeOrgSCIM(w, r)
	if !ok {
		return
	}
	var req SCIMUserResource
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	seatID, err := s.store.UpsertSCIMUser(r.Context(), orgID, req, s.now())
	if errors.Is(err, ErrSeatLimitReached) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "seat_limit_reached"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	req.ID = seatID
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleOrgSCIMPatchUser(w http.ResponseWriter, r *http.Request) {
	orgID, ok := s.authorizeOrgSCIM(w, r)
	if !ok {
		return
	}
	handle := strings.TrimSpace(r.PathValue("handle"))
	var req struct {
		Active bool `json:"active"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if !req.Active {
		if err := s.store.DeactivateSCIMUser(r.Context(), orgID, handle, s.now()); err != nil {
			if errors.Is(err, ErrNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "seat_not_found"})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"handle": handle, "active": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"handle": handle, "active": true})
}
