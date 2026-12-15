package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrOrgSlugImmutable = errors.New("organization slug is immutable")
	ErrOrgSlugTaken     = errors.New("organization slug already taken")
	ErrHandleTaken      = errors.New("login handle already exists")
	ErrCannotRemoveMFA  = errors.New("cannot remove last required MFA factor")
)

// SessionInfo holds metadata for an authenticated session row.
type SessionInfo struct {
	SessionID     string
	UserID        string
	Kind          string
	MFAVerifiedAt string
	MFAMethod     string
	ExpiresAt     string
}

// WebAuthnCredential represents a stored passkey/FIDO2 credential.
type WebAuthnCredential struct {
	ID           string `json:"id"`
	UserID       string `json:"-"`
	CredentialID string `json:"credential_id,omitempty"`
	Name         string `json:"name"`
	Alg          int    `json:"-"`
	PublicKeyB64 string `json:"-"`
	SignCount    uint32 `json:"-"`
	Transports   string `json:"transports"`
	CreatedAt    string `json:"created_at"`
	LastUsedAt   string `json:"last_used_at"`
}

// WebAuthnChallenge represents a single-use WebAuthn ceremony challenge.
type WebAuthnChallenge struct {
	ID           string
	UserID       string
	Kind         string
	ChallengeB64 string
	ExpiresAt    string
}

const v125NewTablesSQL = `
CREATE TABLE IF NOT EXISTS webauthn_credentials (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	credential_id TEXT UNIQUE NOT NULL,
	name TEXT NOT NULL,
	alg INTEGER NOT NULL,
	public_key_b64 TEXT NOT NULL,
	sign_count INTEGER NOT NULL DEFAULT 0,
	transports TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	last_used_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_webauthn_credentials_user_id ON webauthn_credentials(user_id);
CREATE TABLE IF NOT EXISTS webauthn_challenges (
	id TEXT PRIMARY KEY,
	user_id TEXT,
	kind TEXT NOT NULL CHECK(kind IN ('register','login')),
	challenge_b64 TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	used_at TEXT
);
CREATE TABLE IF NOT EXISTS recovery_codes (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	code_hash TEXT NOT NULL,
	used_at TEXT,
	created_at TEXT NOT NULL,
	UNIQUE(user_id, code_hash)
);
CREATE INDEX IF NOT EXISTS idx_recovery_codes_user_id ON recovery_codes(user_id);
CREATE TABLE IF NOT EXISTS seat_setup_tokens (
	token_hash TEXT PRIMARY KEY,
	seat_id TEXT NOT NULL REFERENCES org_seats(id) ON DELETE CASCADE,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	org_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
	expires_at TEXT NOT NULL,
	used_at TEXT,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_seat_setup_tokens_user_id ON seat_setup_tokens(user_id);
`

func tableColumnNotNull(db *sql.DB, table, col string) (exists bool, notNull bool, err error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid, nn, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &nn, &dflt, &pk); err != nil {
			return false, false, err
		}
		if strings.EqualFold(name, col) {
			return true, nn != 0, nil
		}
	}
	return false, false, rows.Err()
}

func migrateV125Schema(db *sql.DB) error {
	// 1. Rebuild users if email is NOT NULL.
	if exists, nn, err := tableColumnNotNull(db, "users", "email"); err != nil {
		return fmt.Errorf("inspect users.email: %w", err)
	} else if exists && nn {
		if err := rebuildUsersTableNullableEmail(db); err != nil {
			return err
		}
	}
	// Ensure all v1.25 columns exist on users.
	userCols := []struct {
		name string
		ddl  string
	}{
		{"login_handle", "TEXT"},
		{"password_hash", "TEXT NOT NULL DEFAULT ''"},
		{"totp_secret", "TEXT NOT NULL DEFAULT ''"},
		{"totp_pending_secret", "TEXT NOT NULL DEFAULT ''"},
		{"totp_enabled", "INTEGER NOT NULL DEFAULT 0"},
		{"totp_enrolled_at", "TEXT NOT NULL DEFAULT ''"},
		{"totp_last_step", "INTEGER NOT NULL DEFAULT 0"},
		{"account_status", "TEXT NOT NULL DEFAULT 'active'"},
	}
	for _, c := range userCols {
		has, err := tableHasColumn(db, "users", c.name)
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE users ADD COLUMN ` + c.name + ` ` + c.ddl); err != nil {
				return fmt.Errorf("alter users add %s: %w", c.name, err)
			}
		}
	}
	_, _ = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_login_handle ON users(login_handle) WHERE login_handle IS NOT NULL AND login_handle != ''`)

	// 2. Extend sessions with MFA columns.
	for _, col := range []string{"mfa_verified_at", "mfa_method"} {
		has, err := tableHasColumn(db, "sessions", col)
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE sessions ADD COLUMN ` + col + ` TEXT NOT NULL DEFAULT ''`); err != nil {
				return fmt.Errorf("alter sessions add %s: %w", col, err)
			}
		}
	}

	// 3. Extend organizations with slug, require_2fa, blind_approval.
	if has, err := tableHasColumn(db, "organizations", "slug"); err != nil {
		return err
	} else if !has {
		if _, err := db.Exec(`ALTER TABLE organizations ADD COLUMN slug TEXT`); err != nil {
			return fmt.Errorf("alter organizations add slug: %w", err)
		}
	}
	for _, col := range []string{"require_2fa", "blind_approval"} {
		has, err := tableHasColumn(db, "organizations", col)
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE organizations ADD COLUMN ` + col + ` INTEGER NOT NULL DEFAULT 0`); err != nil {
				return fmt.Errorf("alter organizations add %s: %w", col, err)
			}
		}
	}
	if _, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_organizations_slug ON organizations(slug) WHERE slug IS NOT NULL AND slug != ''`); err != nil {
		return fmt.Errorf("create idx_organizations_slug: %w", err)
	}
	if err := backfillOrganizationSlugs(db); err != nil {
		return err
	}

	// 4. Rebuild org_seats if email is NOT NULL or seat_kind is missing.
	seatExists, seatEmailNN, err := tableColumnNotNull(db, "org_seats", "email")
	if err != nil {
		return fmt.Errorf("inspect org_seats.email: %w", err)
	}
	hasSeatKind, err := tableHasColumn(db, "org_seats", "seat_kind")
	if err != nil {
		return err
	}
	if seatExists && (seatEmailNN || !hasSeatKind) {
		if err := rebuildOrgSeatsTable(db); err != nil {
			return err
		}
	}

	// 5. Create new v1.25 security & setup token tables.
	if _, err := db.Exec(v125NewTablesSQL); err != nil {
		return fmt.Errorf("init v125 security tables: %w", err)
	}
	return nil
}

func rebuildUsersTableNullableEmail(db *sql.DB) error {
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF;`); err != nil {
		return fmt.Errorf("disable foreign_keys for users rebuild: %w", err)
	}
	defer func() { _, _ = db.Exec(`PRAGMA foreign_keys=ON;`) }()

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`
		CREATE TABLE users_v125 (
			id TEXT PRIMARY KEY,
			email TEXT UNIQUE,
			login_handle TEXT UNIQUE,
			name TEXT NOT NULL DEFAULT '',
			password_hash TEXT NOT NULL DEFAULT '',
			totp_secret TEXT NOT NULL DEFAULT '',
			totp_pending_secret TEXT NOT NULL DEFAULT '',
			totp_enabled INTEGER NOT NULL DEFAULT 0,
			totp_enrolled_at TEXT NOT NULL DEFAULT '',
			totp_last_step INTEGER NOT NULL DEFAULT 0,
			account_status TEXT NOT NULL DEFAULT 'active' CHECK(account_status IN ('active','pending_setup','pending_approval','disabled')),
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			passkey_ready INTEGER NOT NULL DEFAULT 0
		)`); err != nil {
		return fmt.Errorf("create users_v125: %w", err)
	}
	if _, err := tx.Exec(`
		INSERT INTO users_v125 (id, email, name, created_at, updated_at, passkey_ready)
		SELECT id, email, name, created_at, updated_at, passkey_ready FROM users`); err != nil {
		return fmt.Errorf("copy users into users_v125: %w", err)
	}
	if _, err := tx.Exec(`DROP TABLE users`); err != nil {
		return fmt.Errorf("drop legacy users: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE users_v125 RENAME TO users`); err != nil {
		return fmt.Errorf("rename users_v125: %w", err)
	}
	return tx.Commit()
}

func rebuildOrgSeatsTable(db *sql.DB) error {
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF;`); err != nil {
		return fmt.Errorf("disable foreign_keys for org_seats rebuild: %w", err)
	}
	defer func() { _, _ = db.Exec(`PRAGMA foreign_keys=ON;`) }()

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`
		CREATE TABLE org_seats_v125 (
			id TEXT PRIMARY KEY,
			org_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
			email TEXT,
			login_handle TEXT UNIQUE,
			seat_kind TEXT NOT NULL DEFAULT 'email' CHECK(seat_kind IN ('email','managed')),
			user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			role TEXT NOT NULL DEFAULT 'member' CHECK(role IN ('admin','member')),
			status TEXT NOT NULL DEFAULT 'invited' CHECK(status IN ('active','invited','pending_setup','pending_approval')),
			created_at TEXT NOT NULL,
			UNIQUE(org_id, email)
		)`); err != nil {
		return fmt.Errorf("create org_seats_v125: %w", err)
	}
	if _, err := tx.Exec(`
		INSERT INTO org_seats_v125 (id, org_id, email, user_id, role, status, created_at)
		SELECT id, org_id, email, user_id, role, status, created_at FROM org_seats`); err != nil {
		return fmt.Errorf("copy org_seats into org_seats_v125: %w", err)
	}
	if _, err := tx.Exec(`DROP TABLE org_seats`); err != nil {
		return fmt.Errorf("drop legacy org_seats: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE org_seats_v125 RENAME TO org_seats`); err != nil {
		return fmt.Errorf("rename org_seats_v125: %w", err)
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_org_seats_email ON org_seats(email)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_org_seats_user_id ON org_seats(user_id)`); err != nil {
		return err
	}
	return tx.Commit()
}

func backfillOrganizationSlugs(db *sql.DB) error {
	rows, err := db.Query(`SELECT id FROM organizations WHERE slug IS NULL OR slug = ''`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	for _, id := range ids {
		slug, err := generatePrefixedID("org-", 3)
		if err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE organizations SET slug = ? WHERE id = ? AND (slug IS NULL OR slug = '')`, slug, id); err != nil {
			return fmt.Errorf("backfill org slug: %w", err)
		}
	}
	return nil
}

// LookupSession validates a session token and returns both the User and SessionInfo.
func (s *Store) LookupSession(ctx context.Context, plaintextToken, kind string, now time.Time) (*User, *SessionInfo, error) {
	if strings.TrimSpace(plaintextToken) == "" {
		return nil, nil, ErrNotFound
	}
	hash := hashOpaqueToken(plaintextToken)
	var sess SessionInfo
	err := s.db.QueryRowContext(ctx,
		`SELECT id, user_id, kind, COALESCE(mfa_verified_at,''), COALESCE(mfa_method,''), expires_at
		 FROM sessions WHERE token_hash = ? AND kind = ?`,
		hash, kind,
	).Scan(&sess.SessionID, &sess.UserID, &sess.Kind, &sess.MFAVerifiedAt, &sess.MFAMethod, &sess.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if exp, pErr := time.Parse(time.RFC3339, sess.ExpiresAt); pErr == nil && now.UTC().After(exp) {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hash)
		return nil, nil, ErrNotFound
	}
	u, err := s.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return nil, nil, err
	}
	return u, &sess, nil
}

// CreateSessionWithMFA inserts a session with optional MFA verification metadata.
func (s *Store) CreateSessionWithMFA(ctx context.Context, userID, kind string, ttl time.Duration, mfaMethod string, now time.Time) (string, error) {
	id, err := generatePrefixedID("ses_", 10)
	if err != nil {
		return "", err
	}
	plain, hash, err := generateOpaqueToken()
	if err != nil {
		return "", err
	}
	nowStr := now.UTC().Format(time.RFC3339)
	expStr := now.UTC().Add(ttl).Format(time.RFC3339)
	mfaAt := ""
	if strings.TrimSpace(mfaMethod) != "" {
		mfaAt = nowStr
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, user_id, token_hash, kind, expires_at, created_at, mfa_verified_at, mfa_method)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, hash, kind, expStr, nowStr, mfaAt, strings.TrimSpace(mfaMethod),
	); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return plain, nil
}

// MarkSessionMFAVerified updates mfa_verified_at and mfa_method on a session.
func (s *Store) MarkSessionMFAVerified(ctx context.Context, sessionID, method string, now time.Time) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET mfa_verified_at = ?, mfa_method = ? WHERE id = ?`,
		now.UTC().Format(time.RFC3339), strings.TrimSpace(method), sessionID,
	)
	return err
}

// RevokeAllUserSessions deletes all web/desktop sessions and pending desktop auth codes for userID.
func (s *Store) RevokeAllUserSessions(ctx context.Context, userID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM desktop_auth_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// IsEnterpriseOrgAdmin returns true if userID owns an organization or holds an admin seat.
func (s *Store) IsEnterpriseOrgAdmin(ctx context.Context, userID string) (bool, error) {
	var hit int
	err := s.db.QueryRowContext(ctx, `
		SELECT 1 FROM organizations WHERE owner_user_id = ?
		UNION
		SELECT 1 FROM org_seats WHERE user_id = ? AND role = 'admin'
		LIMIT 1`, userID, userID,
	).Scan(&hit)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return hit == 1, nil
}

// MemberOrgRequires2FA returns true if userID holds an active member seat in an org with require_2fa = 1.
func (s *Store) MemberOrgRequires2FA(ctx context.Context, userID string) (bool, error) {
	var hit int
	err := s.db.QueryRowContext(ctx, `
		SELECT 1
		FROM org_seats os
		JOIN organizations o ON o.id = os.org_id
		WHERE os.user_id = ? AND os.role = 'member' AND o.require_2fa = 1
		LIMIT 1`, userID,
	).Scan(&hit)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return hit == 1, nil
}

// --- WebAuthn Store Methods ---

func (s *Store) CreateWebAuthnChallenge(ctx context.Context, userID, kind, challengeB64 string, ttl time.Duration, now time.Time) (string, error) {
	id, err := generatePrefixedID("wac_", 12)
	if err != nil {
		return "", err
	}
	var userNull sql.NullString
	if strings.TrimSpace(userID) != "" {
		userNull = sql.NullString{String: strings.TrimSpace(userID), Valid: true}
	}
	expStr := now.UTC().Add(ttl).Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO webauthn_challenges (id, user_id, kind, challenge_b64, expires_at, used_at) VALUES (?, ?, ?, ?, ?, NULL)`,
		id, userNull, kind, challengeB64, expStr,
	); err != nil {
		return "", err
	}
	return id, nil
}

// ConsumeWebAuthnChallenge atomically verifies and burns a single-use WebAuthn challenge.
func (s *Store) ConsumeWebAuthnChallenge(ctx context.Context, challengeID, expectedKind string, now time.Time) (*WebAuthnChallenge, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var ch WebAuthnChallenge
	var userNull, usedAt sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT id, user_id, kind, challenge_b64, expires_at, used_at FROM webauthn_challenges WHERE id = ?`,
		strings.TrimSpace(challengeID),
	).Scan(&ch.ID, &userNull, &ch.Kind, &ch.ChallengeB64, &ch.ExpiresAt, &usedAt)
	if errors.Is(err, sql.ErrNoRows) || (usedAt.Valid && usedAt.String != "") || ch.Kind != expectedKind {
		return nil, ErrTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	if exp, pErr := time.Parse(time.RFC3339, ch.ExpiresAt); pErr != nil || now.UTC().After(exp) {
		return nil, ErrTokenInvalid
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE webauthn_challenges SET used_at = ? WHERE id = ? AND used_at IS NULL`,
		now.UTC().Format(time.RFC3339), ch.ID,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, ErrTokenInvalid
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	ch.UserID = userNull.String
	return &ch, nil
}

func (s *Store) InsertWebAuthnCredential(ctx context.Context, cred WebAuthnCredential) (*WebAuthnCredential, error) {
	if cred.ID == "" {
		id, err := generatePrefixedID("pk_", 10)
		if err != nil {
			return nil, err
		}
		cred.ID = id
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO webauthn_credentials (id, user_id, credential_id, name, alg, public_key_b64, sign_count, transports, created_at, last_used_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cred.ID, cred.UserID, cred.CredentialID, cred.Name, cred.Alg, cred.PublicKeyB64, int64(cred.SignCount), cred.Transports, cred.CreatedAt, cred.LastUsedAt,
	); err != nil {
		return nil, fmt.Errorf("insert webauthn credential: %w", err)
	}
	return &cred, nil
}

func (s *Store) ListUserWebAuthnCredentials(ctx context.Context, userID string) ([]WebAuthnCredential, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, credential_id, name, alg, public_key_b64, sign_count, transports, created_at, last_used_at
		FROM webauthn_credentials WHERE user_id = ? ORDER BY created_at ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []WebAuthnCredential{}
	for rows.Next() {
		var c WebAuthnCredential
		var sc int64
		if err := rows.Scan(&c.ID, &c.UserID, &c.CredentialID, &c.Name, &c.Alg, &c.PublicKeyB64, &sc, &c.Transports, &c.CreatedAt, &c.LastUsedAt); err != nil {
			return nil, err
		}
		if sc > 0 {
			c.SignCount = uint32(sc)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CountUserWebAuthnCredentials(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM webauthn_credentials WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

func (s *Store) GetWebAuthnCredentialByCredID(ctx context.Context, credID string) (*WebAuthnCredential, error) {
	var c WebAuthnCredential
	var sc int64
	err := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, credential_id, name, alg, public_key_b64, sign_count, transports, created_at, last_used_at
		FROM webauthn_credentials WHERE credential_id = ?`, strings.TrimSpace(credID),
	).Scan(&c.ID, &c.UserID, &c.CredentialID, &c.Name, &c.Alg, &c.PublicKeyB64, &sc, &c.Transports, &c.CreatedAt, &c.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if sc > 0 {
		c.SignCount = uint32(sc)
	}
	return &c, nil
}

func (s *Store) UpdateWebAuthnSignCount(ctx context.Context, id string, newSignCount uint32, now time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE webauthn_credentials
		 SET sign_count = ?, last_used_at = ?
		 WHERE id = ? AND ((sign_count = 0 AND ? = 0) OR sign_count < ?)`,
		int64(newSignCount), now.UTC().Format(time.RFC3339), id, int64(newSignCount), int64(newSignCount),
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errWebAuthnCloned
	}
	return nil
}

func (s *Store) DeleteWebAuthnCredential(ctx context.Context, userID, id string, mfaRequiredByPolicy bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if mfaRequiredByPolicy {
		var pkCount, totpEnabled int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM webauthn_credentials WHERE user_id = ?`, userID).Scan(&pkCount); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(totp_enabled,0) FROM users WHERE id = ?`, userID).Scan(&totpEnabled); err != nil {
			return err
		}
		if pkCount <= 1 && totpEnabled == 0 {
			return ErrCannotRemoveMFA
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM webauthn_credentials WHERE id = ? AND user_id = ?`, strings.TrimSpace(id), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// --- TOTP & Recovery Codes Store Methods ---

func (s *Store) SetPendingTOTPSecret(ctx context.Context, userID, secret string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET totp_pending_secret = ?, updated_at = ? WHERE id = ?`,
		secret, now.UTC().Format(time.RFC3339), userID,
	)
	return err
}

func (s *Store) EnableTOTP(ctx context.Context, userID, secret string, step int64, now time.Time) error {
	nowStr := now.UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET totp_secret = ?, totp_pending_secret = '', totp_enabled = 1, totp_enrolled_at = ?, totp_last_step = ?, updated_at = ? WHERE id = ?`,
		secret, nowStr, step, nowStr, userID,
	)
	return err
}

func (s *Store) UpdateTOTPLastStep(ctx context.Context, userID string, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`,
		step, userID, step,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) DisableTOTP(ctx context.Context, userID string, mfaRequiredByPolicy bool, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if mfaRequiredByPolicy {
		var pkCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM webauthn_credentials WHERE user_id = ?`, userID).Scan(&pkCount); err != nil {
			return err
		}
		if pkCount == 0 {
			return ErrCannotRemoveMFA
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET totp_secret = '', totp_pending_secret = '', totp_enabled = 0, totp_enrolled_at = '', totp_last_step = 0, updated_at = ? WHERE id = ?`,
		now.UTC().Format(time.RFC3339), userID,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CountUnusedRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&n)
	return n, err
}

func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, codeHashes []string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	nowStr := now.UTC().Format(time.RFC3339)
	for _, h := range codeHashes {
		id, err := generatePrefixedID("rc_", 10)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO recovery_codes (id, user_id, code_hash, used_at, created_at) VALUES (?, ?, ?, NULL, ?)`,
			id, userID, h, nowStr,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ConsumeRecoveryCode atomically burns a matching unused recovery code for userID.
func (s *Store) ConsumeRecoveryCode(ctx context.Context, userID, codeHash string, now time.Time) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
		now.UTC().Format(time.RFC3339), userID, codeHash,
	)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return 0, ErrTokenInvalid
	}
	var rem int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&rem); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return rem, nil
}
