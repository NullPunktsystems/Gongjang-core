package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

var (
	ErrTrialAlreadyUsed = errors.New("trial already used for this account")
	ErrSeatLimitReached = errors.New("organization seat limit reached")
	ErrForbidden        = errors.New("forbidden")
	ErrTokenInvalid     = errors.New("token invalid or expired")
)

const accountSchemaSQL = `
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	email TEXT UNIQUE NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	passkey_ready INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS oauth_identities (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	provider TEXT NOT NULL CHECK(provider IN ('github','google')),
	provider_user_id TEXT NOT NULL,
	email TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	UNIQUE(provider, provider_user_id)
);
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	token_hash TEXT UNIQUE NOT NULL,
	kind TEXT NOT NULL CHECK(kind IN ('web','desktop_refresh')),
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id);
CREATE TABLE IF NOT EXISTS desktop_auth_codes (
	code_hash TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	code_challenge TEXT NOT NULL,
	redirect_uri TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	used_at TEXT
);
CREATE TABLE IF NOT EXISTS trials (
	user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	tier TEXT NOT NULL CHECK(tier IN ('trial_pro','trial_ent')),
	started_at TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	license_id TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS student_verifications (
	user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	uni_email TEXT NOT NULL,
	institution TEXT NOT NULL,
	verified_at TEXT NOT NULL,
	expires_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS student_verify_tokens (
	token_hash TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	uni_email TEXT NOT NULL,
	institution TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	used_at TEXT
);
CREATE TABLE IF NOT EXISTS organizations (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	owner_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
	paddle_sub_id TEXT,
	seat_limit INTEGER NOT NULL DEFAULT 4,
	tier TEXT NOT NULL DEFAULT 'enterprise',
	valid_until TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'active',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_organizations_paddle_sub_id ON organizations(paddle_sub_id);
CREATE TABLE IF NOT EXISTS org_seats (
	id TEXT PRIMARY KEY,
	org_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
	email TEXT NOT NULL,
	user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
	role TEXT NOT NULL DEFAULT 'member' CHECK(role IN ('admin','member')),
	status TEXT NOT NULL DEFAULT 'invited' CHECK(status IN ('active','invited')),
	created_at TEXT NOT NULL,
	UNIQUE(org_id, email)
);
CREATE INDEX IF NOT EXISTS idx_org_seats_email ON org_seats(email);
CREATE INDEX IF NOT EXISTS idx_org_seats_user_id ON org_seats(user_id);
CREATE TABLE IF NOT EXISTS magic_link_tokens (
	token_hash TEXT PRIMARY KEY,
	email TEXT NOT NULL,
	next_url TEXT NOT NULL DEFAULT '',
	expires_at TEXT NOT NULL,
	used_at TEXT
);`

func initAccountSchema(db *sql.DB) error {
	if _, err := db.Exec(accountSchemaSQL); err != nil {
		return fmt.Errorf("init account schema: %w", err)
	}
	for _, col := range []string{"user_id", "org_id"} {
		has, err := tableHasColumn(db, "subscriptions", col)
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE subscriptions ADD COLUMN ` + col + ` TEXT`); err != nil {
				return fmt.Errorf("alter subscriptions add %s: %w", col, err)
			}
		}
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_subscriptions_user_id ON subscriptions(user_id)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_subscriptions_org_id ON subscriptions(org_id)`)
	return nil
}

func tableHasColumn(db *sql.DB, table, col string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if strings.EqualFold(name, col) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func generatePrefixedID(prefix string, numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}

func generateOpaqueToken() (plaintext, sha256Hex string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	plaintext = base64.RawURLEncoding.EncodeToString(buf)
	return plaintext, hashOpaqueToken(plaintext), nil
}

func hashOpaqueToken(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:])
}

func normalizeEmail(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// User represents a row in the users table.
type User struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// TrialRecord represents a row in the trials table.
type TrialRecord struct {
	UserID    string
	Tier      string
	StartedAt string
	ExpiresAt string
	LicenseID string
}

// StudentRecord represents a row in the student_verifications table.
type StudentRecord struct {
	UserID      string
	UniEmail    string
	Institution string
	VerifiedAt  string
	ExpiresAt   string
}

// OrgSeat represents a seat assignment in org_seats.
type OrgSeat struct {
	ID        string `json:"id"`
	OrgID     string `json:"org_id,omitempty"`
	Email     string `json:"email"`
	UserID    string `json:"user_id,omitempty"`
	Role      string `json:"role,omitempty"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

// Organization represents a row in organizations plus seat stats.
type Organization struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	OwnerUserID string    `json:"-"`
	PaddleSubID string    `json:"-"`
	Role        string    `json:"role"`
	SeatLimit   int       `json:"seat_limit"`
	SeatsUsed   int       `json:"seats_used"`
	Tier        string    `json:"-"`
	ValidUntil  string    `json:"-"`
	Status      string    `json:"-"`
	Seats       []OrgSeat `json:"seats,omitempty"`
}

// UserEntitlement summarizes a user's highest active entitlement across Enterprise seat,
// Pro subscription, and 14/30-day trial.
type UserEntitlement struct {
	Tier                  string
	Status                string // "active", "expired", "none"
	ValidUntil            string
	DaysRemaining         int
	PaidMonthsTotal       int
	PerpetualMaxBuildDate *string
	ServerEnabled         bool
	Seats                 int
	AccountID             string
	OrgID                 string
	LicenseID             string
}

// UpsertUserByEmail creates or loads a user by normalized email, auto-linking any invited org_seats.
func (s *Store) UpsertUserByEmail(ctx context.Context, email, name string, now time.Time) (*User, bool, error) {
	email = normalizeEmail(email)
	if email == "" {
		return nil, false, errors.New("email is required")
	}
	nowStr := now.UTC().Format(time.RFC3339)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var u User
	err = tx.QueryRowContext(ctx, `SELECT id, email, name, created_at, updated_at FROM users WHERE email = ?`, email).
		Scan(&u.ID, &u.Email, &u.Name, &u.CreatedAt, &u.UpdatedAt)
	created := false
	if errors.Is(err, sql.ErrNoRows) {
		id, idErr := generatePrefixedID("usr_", 12)
		if idErr != nil {
			return nil, false, idErr
		}
		u = User{ID: id, Email: email, Name: strings.TrimSpace(name), CreatedAt: nowStr, UpdatedAt: nowStr}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO users (id, email, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			u.ID, u.Email, u.Name, u.CreatedAt, u.UpdatedAt,
		); err != nil {
			return nil, false, fmt.Errorf("insert user: %w", err)
		}
		created = true
	} else if err != nil {
		return nil, false, err
	} else if strings.TrimSpace(name) != "" && u.Name == "" {
		u.Name = strings.TrimSpace(name)
		u.UpdatedAt = nowStr
		_, _ = tx.ExecContext(ctx, `UPDATE users SET name = ?, updated_at = ? WHERE id = ?`, u.Name, u.UpdatedAt, u.ID)
	}

	// Activate any pending org seat invitations matching this email.
	_, _ = tx.ExecContext(ctx, `UPDATE org_seats SET user_id = ?, status = 'active' WHERE LOWER(email) = ? AND (user_id IS NULL OR user_id = '')`, u.ID, email)

	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return &u, created, nil
}

// UpsertOAuthUser links or creates a user via an OAuth provider identity.
func (s *Store) UpsertOAuthUser(ctx context.Context, provider, providerUserID, email, name string, now time.Time) (*User, bool, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	providerUserID = strings.TrimSpace(providerUserID)
	email = normalizeEmail(email)
	if provider != "github" && provider != "google" {
		return nil, false, fmt.Errorf("unsupported oauth provider %q", provider)
	}
	if providerUserID == "" || email == "" {
		return nil, false, errors.New("oauth provider_user_id and email are required")
	}
	nowStr := now.UTC().Format(time.RFC3339)

	var existingUserID string
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id FROM oauth_identities WHERE provider = ? AND provider_user_id = ?`,
		provider, providerUserID,
	).Scan(&existingUserID)
	if err == nil && existingUserID != "" {
		u, uErr := s.GetUserByID(ctx, existingUserID)
		if uErr == nil {
			return u, false, nil
		}
	}

	u, created, err := s.UpsertUserByEmail(ctx, email, name, now)
	if err != nil {
		return nil, false, err
	}
	id, err := generatePrefixedID("oid_", 10)
	if err != nil {
		return nil, false, err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO oauth_identities (id, user_id, provider, provider_user_id, email, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, u.ID, provider, providerUserID, email, nowStr,
	)
	if err != nil {
		return nil, false, fmt.Errorf("insert oauth identity: %w", err)
	}
	return u, created, nil
}

func (s *Store) GetUserByID(ctx context.Context, userID string) (*User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT id, email, name, created_at, updated_at FROM users WHERE id = ?`, userID).
		Scan(&u.ID, &u.Email, &u.Name, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) ListUserProviders(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT provider FROM oauth_identities WHERE user_id = ? ORDER BY provider`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{"email"}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreateSession inserts a hashed web or desktop_refresh session and returns the plaintext token.
func (s *Store) CreateSession(ctx context.Context, userID, kind string, ttl time.Duration, now time.Time) (string, error) {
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
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, user_id, token_hash, kind, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, userID, hash, kind, expStr, nowStr,
	); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return plain, nil
}

// LookupSessionUser validates a plaintext session token for kind ("web" or "desktop_refresh").
func (s *Store) LookupSessionUser(ctx context.Context, plaintextToken, kind string, now time.Time) (*User, error) {
	if strings.TrimSpace(plaintextToken) == "" {
		return nil, ErrNotFound
	}
	hash := hashOpaqueToken(plaintextToken)
	var userID, expiresAt string
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, expires_at FROM sessions WHERE token_hash = ? AND kind = ?`,
		hash, kind,
	).Scan(&userID, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if exp, pErr := time.Parse(time.RFC3339, expiresAt); pErr == nil && now.UTC().After(exp) {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hash)
		return nil, ErrNotFound
	}
	return s.GetUserByID(ctx, userID)
}

func (s *Store) RevokeSession(ctx context.Context, plaintextToken string) error {
	if strings.TrimSpace(plaintextToken) == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashOpaqueToken(plaintextToken))
	return err
}

// CreateMagicLinkToken creates a single-use 15-minute magic link token.
func (s *Store) CreateMagicLinkToken(ctx context.Context, email, nextURL string, now time.Time) (string, error) {
	plain, hash, err := generateOpaqueToken()
	if err != nil {
		return "", err
	}
	expStr := now.UTC().Add(15 * time.Minute).Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO magic_link_tokens (token_hash, email, next_url, expires_at, used_at) VALUES (?, ?, ?, ?, NULL)`,
		hash, normalizeEmail(email), strings.TrimSpace(nextURL), expStr,
	); err != nil {
		return "", err
	}
	return plain, nil
}

// ConsumeMagicLinkToken atomically verifies and marks a magic link token as used.
func (s *Store) ConsumeMagicLinkToken(ctx context.Context, plaintextToken string, now time.Time) (email, nextURL string, err error) {
	hash := hashOpaqueToken(plaintextToken)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = tx.Rollback() }()

	var expStr string
	var usedAt sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT email, next_url, expires_at, used_at FROM magic_link_tokens WHERE token_hash = ?`, hash,
	).Scan(&email, &nextURL, &expStr, &usedAt)
	if errors.Is(err, sql.ErrNoRows) || (usedAt.Valid && usedAt.String != "") {
		return "", "", ErrTokenInvalid
	}
	if err != nil {
		return "", "", err
	}
	if exp, pErr := time.Parse(time.RFC3339, expStr); pErr != nil || now.UTC().After(exp) {
		return "", "", ErrTokenInvalid
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE magic_link_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL`,
		now.UTC().Format(time.RFC3339), hash,
	)
	if err != nil {
		return "", "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", "", ErrTokenInvalid
	}
	if err := tx.Commit(); err != nil {
		return "", "", err
	}
	return email, nextURL, nil
}

// CreateDesktopAuthCode stores a 2-minute single-use PKCE desktop auth code.
func (s *Store) CreateDesktopAuthCode(ctx context.Context, userID, codeChallenge, redirectURI string, now time.Time) (string, error) {
	plain, hash, err := generateOpaqueToken()
	if err != nil {
		return "", err
	}
	expStr := now.UTC().Add(2 * time.Minute).Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO desktop_auth_codes (code_hash, user_id, code_challenge, redirect_uri, expires_at, used_at) VALUES (?, ?, ?, ?, ?, NULL)`,
		hash, userID, codeChallenge, redirectURI, expStr,
	); err != nil {
		return "", err
	}
	return plain, nil
}

// ConsumeDesktopAuthCode validates PKCE S256 verifier + redirect_uri and marks the code used atomically.
func (s *Store) ConsumeDesktopAuthCode(ctx context.Context, code, codeVerifier, redirectURI string, now time.Time) (string, error) {
	hash := hashOpaqueToken(code)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var userID, challenge, storedRedirect, expStr string
	var usedAt sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT user_id, code_challenge, redirect_uri, expires_at, used_at FROM desktop_auth_codes WHERE code_hash = ?`, hash,
	).Scan(&userID, &challenge, &storedRedirect, &expStr, &usedAt)
	if errors.Is(err, sql.ErrNoRows) || (usedAt.Valid && usedAt.String != "") {
		return "", ErrTokenInvalid
	}
	if err != nil {
		return "", err
	}
	if exp, pErr := time.Parse(time.RFC3339, expStr); pErr != nil || now.UTC().After(exp) {
		return "", ErrTokenInvalid
	}
	if storedRedirect != strings.TrimSpace(redirectURI) {
		return "", ErrTokenInvalid
	}
	sum := sha256.Sum256([]byte(codeVerifier))
	computedChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if computedChallenge != challenge {
		return "", ErrTokenInvalid
	}

	res, err := tx.ExecContext(ctx,
		`UPDATE desktop_auth_codes SET used_at = ? WHERE code_hash = ? AND used_at IS NULL`,
		now.UTC().Format(time.RFC3339), hash,
	)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", ErrTokenInvalid
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return userID, nil
}

// StartTrial enforces strict 1x trial per user. Returns ErrTrialAlreadyUsed if already started.
func (s *Store) StartTrial(ctx context.Context, userID, tier string, now time.Time) (*TrialRecord, error) {
	if tier != license.TierTrialPro && tier != license.TierTrialEnt {
		tier = license.TierTrialPro
	}
	dur := 14 * 24 * time.Hour
	if tier == license.TierTrialEnt {
		dur = 30 * 24 * time.Hour
	}
	licID, err := GenerateLicenseID()
	if err != nil {
		return nil, err
	}
	nowStr := now.UTC().Format(time.RFC3339)
	expStr := now.UTC().Add(dur).Format(time.RFC3339)

	res, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO trials (user_id, tier, started_at, expires_at, license_id) VALUES (?, ?, ?, ?, ?)`,
		userID, tier, nowStr, expStr, licID,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrTrialAlreadyUsed
	}
	return &TrialRecord{
		UserID:    userID,
		Tier:      tier,
		StartedAt: nowStr,
		ExpiresAt: expStr,
		LicenseID: licID,
	}, nil
}

// EnsureAutoTrial starts a 14-day trial_pro on first login if the user has no trial,
// no paid subscription, and no enterprise seat.
func (s *Store) EnsureAutoTrial(ctx context.Context, userID string, now time.Time) error {
	ent, err := s.ResolveUserEntitlement(ctx, userID, now)
	if err != nil {
		return err
	}
	if ent.Status != "none" {
		return nil
	}
	_, err = s.StartTrial(ctx, userID, license.TierTrialPro, now)
	if errors.Is(err, ErrTrialAlreadyUsed) {
		return nil
	}
	return err
}

// CreateStudentVerifyToken inserts a 24h single-use student email confirmation token.
func (s *Store) CreateStudentVerifyToken(ctx context.Context, userID, uniEmail, institution string, now time.Time) (string, error) {
	plain, hash, err := generateOpaqueToken()
	if err != nil {
		return "", err
	}
	expStr := now.UTC().Add(24 * time.Hour).Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO student_verify_tokens (token_hash, user_id, uni_email, institution, expires_at, used_at) VALUES (?, ?, ?, ?, ?, NULL)`,
		hash, userID, normalizeEmail(uniEmail), institution, expStr,
	); err != nil {
		return "", err
	}
	return plain, nil
}

// ConfirmStudentVerifyToken consumes the token and records a 12-month student verification.
func (s *Store) ConfirmStudentVerifyToken(ctx context.Context, plaintextToken string, now time.Time) (*StudentRecord, error) {
	hash := hashOpaqueToken(plaintextToken)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var userID, uniEmail, institution, expStr string
	var usedAt sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT user_id, uni_email, institution, expires_at, used_at FROM student_verify_tokens WHERE token_hash = ?`, hash,
	).Scan(&userID, &uniEmail, &institution, &expStr, &usedAt)
	if errors.Is(err, sql.ErrNoRows) || (usedAt.Valid && usedAt.String != "") {
		return nil, ErrTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	if exp, pErr := time.Parse(time.RFC3339, expStr); pErr != nil || now.UTC().After(exp) {
		return nil, ErrTokenInvalid
	}

	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `UPDATE student_verify_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL`, nowStr, hash); err != nil {
		return nil, err
	}
	validUntil := now.UTC().AddDate(1, 0, 0).Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO student_verifications (user_id, uni_email, institution, verified_at, expires_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(user_id) DO UPDATE SET uni_email=excluded.uni_email, institution=excluded.institution, verified_at=excluded.verified_at, expires_at=excluded.expires_at`,
		userID, uniEmail, institution, nowStr, validUntil,
	); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &StudentRecord{
		UserID: userID, UniEmail: uniEmail, Institution: institution, VerifiedAt: nowStr, ExpiresAt: validUntil,
	}, nil
}

func (s *Store) GetStudentVerification(ctx context.Context, userID string, now time.Time) (*StudentRecord, error) {
	var rec StudentRecord
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, uni_email, institution, verified_at, expires_at FROM student_verifications WHERE user_id = ?`, userID,
	).Scan(&rec.UserID, &rec.UniEmail, &rec.Institution, &rec.VerifiedAt, &rec.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if exp, pErr := time.Parse(time.RFC3339, rec.ExpiresAt); pErr == nil && now.UTC().After(exp) {
		return nil, ErrNotFound
	}
	return &rec, nil
}

// GetUserOrganization returns the organization the user belongs to (preferring admin role).
func (s *Store) GetUserOrganization(ctx context.Context, userID string) (*Organization, error) {
	var org Organization
	var ownerID, paddleSub sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT o.id, o.name, o.owner_user_id, o.paddle_sub_id, o.seat_limit, o.tier, o.valid_until, o.status, os.role
		FROM organizations o
		JOIN org_seats os ON os.org_id = o.id
		WHERE os.user_id = ?
		ORDER BY CASE os.role WHEN 'admin' THEN 0 ELSE 1 END, o.created_at ASC
		LIMIT 1`, userID,
	).Scan(&org.ID, &org.Name, &ownerID, &paddleSub, &org.SeatLimit, &org.Tier, &org.ValidUntil, &org.Status, &org.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	org.OwnerUserID = ownerID.String
	org.PaddleSubID = paddleSub.String

	seats, err := s.ListOrgSeats(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	org.SeatsUsed = len(seats)
	if org.Role == "admin" {
		org.Seats = seats
	}
	return &org, nil
}

func (s *Store) ListOrgSeats(ctx context.Context, orgID string) ([]OrgSeat, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, org_id, email, COALESCE(user_id,''), role, status, created_at FROM org_seats WHERE org_id = ? ORDER BY created_at ASC`, orgID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	seats := []OrgSeat{}
	for rows.Next() {
		var seat OrgSeat
		if err := rows.Scan(&seat.ID, &seat.OrgID, &seat.Email, &seat.UserID, &seat.Role, &seat.Status, &seat.CreatedAt); err != nil {
			return nil, err
		}
		seats = append(seats, seat)
	}
	return seats, rows.Err()
}

// AddOrgSeat adds a member seat to orgID if seats_used < seat_limit and caller is admin.
func (s *Store) AddOrgSeat(ctx context.Context, orgID, email string, now time.Time) (*OrgSeat, error) {
	email = normalizeEmail(email)
	if email == "" || !strings.Contains(email, "@") {
		return nil, errors.New("valid email is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var seatLimit, used int
	if err := tx.QueryRowContext(ctx, `SELECT seat_limit FROM organizations WHERE id = ?`, orgID).Scan(&seatLimit); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM org_seats WHERE org_id = ?`, orgID).Scan(&used); err != nil {
		return nil, err
	}
	if used >= seatLimit {
		return nil, ErrSeatLimitReached
	}

	var existingUserID sql.NullString
	_ = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE email = ?`, email).Scan(&existingUserID)

	status := "invited"
	if existingUserID.Valid && existingUserID.String != "" {
		status = "active"
	}
	seatID, err := generatePrefixedID("seat_", 10)
	if err != nil {
		return nil, err
	}
	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO org_seats (id, org_id, email, user_id, role, status, created_at) VALUES (?, ?, ?, ?, 'member', ?, ?)`,
		seatID, orgID, email, existingUserID, status, nowStr,
	); err != nil {
		return nil, fmt.Errorf("insert org seat: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &OrgSeat{
		ID: seatID, OrgID: orgID, Email: email, UserID: existingUserID.String, Role: "member", Status: status, CreatedAt: nowStr,
	}, nil
}

// RemoveOrgSeat removes a seat by seat ID or email inside orgID.
func (s *Store) RemoveOrgSeat(ctx context.Context, orgID, seatID, email string) error {
	var res sql.Result
	var err error
	if strings.TrimSpace(seatID) != "" {
		res, err = s.db.ExecContext(ctx, `DELETE FROM org_seats WHERE org_id = ? AND id = ?`, orgID, strings.TrimSpace(seatID))
	} else {
		res, err = s.db.ExecContext(ctx, `DELETE FROM org_seats WHERE org_id = ? AND LOWER(email) = ?`, orgID, normalizeEmail(email))
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpsertEnterpriseOrganization creates or updates an organization from a Paddle Enterprise webhook.
func (s *Store) UpsertEnterpriseOrganization(ctx context.Context, orgID, ownerUserID, paddleSubID, validUntil, status string, seatLimit int, now time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	resolvedID, err := upsertEnterpriseOrgTx(ctx, tx, orgID, ownerUserID, paddleSubID, validUntil, status, seatLimit, now)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return resolvedID, nil
}

func upsertEnterpriseOrgTx(ctx context.Context, tx *sql.Tx, orgID, ownerUserID, paddleSubID, validUntil, status string, seatLimit int, now time.Time) (string, error) {
	if seatLimit < 4 {
		seatLimit = 4
	}
	nowStr := now.UTC().Format(time.RFC3339)

	// Resolve existing org by orgID or paddleSubID.
	resolvedID := strings.TrimSpace(orgID)
	if resolvedID == "" && strings.TrimSpace(paddleSubID) != "" {
		_ = tx.QueryRowContext(ctx, `SELECT id FROM organizations WHERE paddle_sub_id = ?`, paddleSubID).Scan(&resolvedID)
	}
	if resolvedID == "" {
		id, err := generatePrefixedID("org_", 10)
		if err != nil {
			return "", err
		}
		resolvedID = id
		ownerNull := sql.NullString{String: ownerUserID, Valid: ownerUserID != ""}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO organizations (id, name, owner_user_id, paddle_sub_id, seat_limit, tier, valid_until, status, created_at, updated_at)
			 VALUES (?, 'Enterprise Workspace', ?, ?, ?, 'enterprise', ?, ?, ?, ?)`,
			resolvedID, ownerNull, paddleSubID, seatLimit, validUntil, status, nowStr, nowStr,
		); err != nil {
			return "", fmt.Errorf("insert organization: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`UPDATE organizations SET paddle_sub_id = COALESCE(NULLIF(?,''), paddle_sub_id), seat_limit = ?, valid_until = ?, status = ?, updated_at = ? WHERE id = ?`,
			paddleSubID, seatLimit, validUntil, status, nowStr, resolvedID,
		); err != nil {
			return "", fmt.Errorf("update organization: %w", err)
		}
	}

	// Ensure owner has an admin seat.
	if ownerUserID != "" {
		var ownerEmail string
		if tx.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, ownerUserID).Scan(&ownerEmail) == nil && ownerEmail != "" {
			seatID, _ := generatePrefixedID("seat_", 10)
			_, _ = tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO org_seats (id, org_id, email, user_id, role, status, created_at)
				 VALUES (?, ?, ?, ?, 'admin', 'active', ?)`,
				seatID, resolvedID, ownerEmail, ownerUserID, nowStr,
			)
		}
	}
	return resolvedID, nil
}

// ResolveUserEntitlement evaluates live entitlement priority:
//  1. Active Enterprise organization seat
//  2. Active individual Pro subscription linked to user_id
//  3. Active or expired Trial record
//  4. None
func (s *Store) ResolveUserEntitlement(ctx context.Context, userID string, now time.Time) (*UserEntitlement, error) {
	nowUTC := now.UTC()

	// 1. Check active Enterprise organization seat.
	var orgID, orgValidUntil, orgStatus string
	var seatLimit int
	err := s.db.QueryRowContext(ctx, `
		SELECT o.id, o.seat_limit, o.valid_until, o.status
		FROM organizations o
		JOIN org_seats os ON os.org_id = o.id
		WHERE os.user_id = ? AND o.status = 'active'
		ORDER BY o.valid_until DESC
		LIMIT 1`, userID,
	).Scan(&orgID, &seatLimit, &orgValidUntil, &orgStatus)
	if err == nil && orgID != "" {
		if exp, pErr := time.Parse(time.RFC3339, orgValidUntil); pErr == nil && !nowUTC.After(exp) {
			return &UserEntitlement{
				Tier:          license.TierEnterprise,
				Status:        "active",
				ValidUntil:    orgValidUntil,
				DaysRemaining: ceilDaysRemaining(nowUTC, exp),
				ServerEnabled: true,
				Seats:         max(1, seatLimit),
				AccountID:     userID,
				OrgID:         orgID,
			}, nil
		}
	}

	// 2. Check individual Pro subscription linked to user_id.
	var subTier, subStatus, subValidUntil string
	var paidMonths int
	err = s.db.QueryRowContext(ctx, `
		SELECT tier, status, valid_until, paid_months_total
		FROM subscriptions
		WHERE user_id = ? AND status != 'revoked'
		ORDER BY valid_until DESC
		LIMIT 1`, userID,
	).Scan(&subTier, &subStatus, &subValidUntil, &paidMonths)
	if err == nil && subValidUntil != "" {
		var perp *string
		if paidMonths >= 12 {
			v := subValidUntil
			perp = &v
		}
		if exp, pErr := time.Parse(time.RFC3339, subValidUntil); pErr == nil && !nowUTC.After(exp) && subStatus == "active" {
			return &UserEntitlement{
				Tier:                  subTier,
				Status:                "active",
				ValidUntil:            subValidUntil,
				DaysRemaining:         ceilDaysRemaining(nowUTC, exp),
				PaidMonthsTotal:       paidMonths,
				PerpetualMaxBuildDate: perp,
				ServerEnabled:         subTier == license.TierEnterprise,
				Seats:                 1,
				AccountID:             userID,
			}, nil
		}
	}

	// 3. Check Trial record.
	var tr TrialRecord
	err = s.db.QueryRowContext(ctx, `SELECT user_id, tier, started_at, expires_at, license_id FROM trials WHERE user_id = ?`, userID).
		Scan(&tr.UserID, &tr.Tier, &tr.StartedAt, &tr.ExpiresAt, &tr.LicenseID)
	if err == nil {
		exp, pErr := time.Parse(time.RFC3339, tr.ExpiresAt)
		if pErr == nil && !nowUTC.After(exp) {
			return &UserEntitlement{
				Tier:          tr.Tier,
				Status:        "active",
				ValidUntil:    tr.ExpiresAt,
				DaysRemaining: ceilDaysRemaining(nowUTC, exp),
				ServerEnabled: tr.Tier == license.TierTrialEnt,
				Seats:         1,
				AccountID:     userID,
				LicenseID:     tr.LicenseID,
			}, nil
		}
		return &UserEntitlement{
			Tier:       tr.Tier,
			Status:     "expired",
			ValidUntil: tr.ExpiresAt,
			AccountID:  userID,
			LicenseID:  tr.LicenseID,
		}, nil
	}

	return &UserEntitlement{
		Tier:      "none",
		Status:    "none",
		AccountID: userID,
	}, nil
}

// DeleteUser performs DSGVO self-serve deletion of a user and all personal auth data.
func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var email string
	_ = tx.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, userID).Scan(&email)
	if email != "" {
		_, _ = tx.ExecContext(ctx, `DELETE FROM magic_link_tokens WHERE LOWER(email) = ?`, normalizeEmail(email))
		_, _ = tx.ExecContext(ctx, `DELETE FROM org_seats WHERE user_id = ? OR LOWER(email) = ?`, userID, normalizeEmail(email))
	} else {
		_, _ = tx.ExecContext(ctx, `DELETE FROM org_seats WHERE user_id = ?`, userID)
	}
	_, _ = tx.ExecContext(ctx, `UPDATE subscriptions SET user_id = NULL WHERE user_id = ?`, userID)
	if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func ceilDaysRemaining(now, exp time.Time) int {
	rem := exp.Sub(now)
	if rem <= 0 {
		return 0
	}
	d := int((rem + 24*time.Hour - time.Nanosecond) / (24 * time.Hour))
	if d < 1 {
		return 1
	}
	return d
}
