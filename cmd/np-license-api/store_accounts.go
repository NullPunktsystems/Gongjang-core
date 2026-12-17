package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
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
	mfa_verified_at TEXT NOT NULL DEFAULT '',
	mfa_method TEXT NOT NULL DEFAULT '',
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
	slug TEXT,
	owner_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
	paddle_sub_id TEXT,
	seat_limit INTEGER NOT NULL DEFAULT 4,
	tier TEXT NOT NULL DEFAULT 'enterprise',
	valid_until TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'active',
	require_2fa INTEGER NOT NULL DEFAULT 0,
	blind_approval INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_organizations_paddle_sub_id ON organizations(paddle_sub_id);
CREATE TABLE IF NOT EXISTS org_seats (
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
);
CREATE INDEX IF NOT EXISTS idx_org_seats_email ON org_seats(email);
CREATE INDEX IF NOT EXISTS idx_org_seats_user_id ON org_seats(user_id);
CREATE TABLE IF NOT EXISTS magic_link_tokens (
	token_hash TEXT PRIMARY KEY,
	email TEXT NOT NULL,
	next_url TEXT NOT NULL DEFAULT '',
	expires_at TEXT NOT NULL,
	used_at TEXT
);
CREATE TABLE IF NOT EXISTS account_entitlements (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	org_id TEXT,
	app_id TEXT NOT NULL DEFAULT 'bundle:standard',
	tier TEXT NOT NULL,
	status TEXT NOT NULL,
	paddle_sub_id TEXT,
	paid_months_total INTEGER NOT NULL DEFAULT 0,
	billing_interval TEXT NOT NULL DEFAULT '',
	valid_until TEXT NOT NULL,
	perpetual_max_build_date TEXT,
	grace_until TEXT NOT NULL DEFAULT '',
	grace_email_sent_at TEXT NOT NULL DEFAULT '',
	infinite INTEGER NOT NULL DEFAULT 0,
	seats INTEGER NOT NULL DEFAULT 1,
	server_enabled INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	UNIQUE(user_id, app_id)
);
CREATE INDEX IF NOT EXISTS idx_account_entitlements_user_id ON account_entitlements(user_id);
CREATE TABLE IF NOT EXISTS license_gifts (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	app_id TEXT NOT NULL DEFAULT 'bundle:standard',
	tier TEXT NOT NULL,
	duration_days INTEGER NOT NULL,
	infinite INTEGER NOT NULL DEFAULT 0,
	message TEXT NOT NULL,
	granted_by TEXT NOT NULL,
	valid_until TEXT NOT NULL,
	acknowledged_at TEXT,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_license_gifts_user_id ON license_gifts(user_id);
CREATE TABLE IF NOT EXISTS admin_audit_log (
	id TEXT PRIMARY KEY,
	admin_user_id TEXT NOT NULL,
	admin_email TEXT NOT NULL,
	action TEXT NOT NULL,
	target_user_id TEXT,
	details_json TEXT NOT NULL,
	created_at TEXT NOT NULL
);`

func initAccountSchema(db *sql.DB) error {
	if _, err := db.Exec(accountSchemaSQL); err != nil {
		return fmt.Errorf("init account schema: %w", err)
	}
	for _, col := range []string{"user_id", "org_id", "grace_until", "grace_email_sent_at"} {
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
	for _, col := range []string{"grace_until", "grace_email_sent_at", "billing_interval"} {
		has, err := tableHasColumn(db, "account_entitlements", col)
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE account_entitlements ADD COLUMN ` + col + ` TEXT NOT NULL DEFAULT ''`); err != nil {
				return fmt.Errorf("alter account_entitlements add %s: %w", col, err)
			}
		}
	}
	if has, err := tableHasColumn(db, "account_entitlements", "infinite"); err != nil {
		return err
	} else if !has {
		if _, err := db.Exec(`ALTER TABLE account_entitlements ADD COLUMN infinite INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("alter account_entitlements add infinite: %w", err)
		}
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_subscriptions_user_id ON subscriptions(user_id)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_subscriptions_org_id ON subscriptions(org_id)`)
	if err := migrateV125Schema(db); err != nil {
		return err
	}
	return initWave5EnterpriseSchema(db)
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
	ID                string `json:"id"`
	Email             string `json:"email"`
	LoginHandle       string `json:"login_handle"`
	Name              string `json:"name"`
	PasswordHash      string `json:"-"`
	TOTPSecret        string `json:"-"`
	TOTPPendingSecret string `json:"-"`
	TOTPEnabled       bool   `json:"-"`
	TOTPEnrolledAt    string `json:"-"`
	TOTPLastStep      int64  `json:"-"`
	AccountStatus     string `json:"account_status"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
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
	ID          string `json:"id"`
	OrgID       string `json:"org_id,omitempty"`
	Email       string `json:"email"`
	LoginHandle string `json:"login_handle"`
	SeatKind    string `json:"seat_kind"`
	UserID      string `json:"user_id,omitempty"`
	Role        string `json:"role,omitempty"`
	Status      string `json:"status"`
	MFAEnrolled bool   `json:"mfa_enrolled"`
	CreatedAt   string `json:"created_at"`
}

// Organization represents a row in organizations plus seat stats.
type Organization struct {
	ID                   string    `json:"id"`
	Name                 string    `json:"name"`
	Slug                 string    `json:"slug"`
	OwnerUserID          string    `json:"-"`
	PaddleSubID          string    `json:"-"`
	Role                 string    `json:"role"`
	SeatLimit            int       `json:"seat_limit"`
	SeatsUsed            int       `json:"seats_used"`
	Require2FA           bool      `json:"require_2fa"`
	BlindApproval        bool      `json:"blind_approval"`
	PendingApprovalCount int       `json:"pending_approval_count"`
	Tier                 string    `json:"-"`
	ValidUntil           string    `json:"-"`
	Status               string    `json:"-"`
	Seats                []OrgSeat `json:"seats,omitempty"`
}

// UserEntitlement summarizes a user's entitlement for an app or bundle across
// Enterprise seats, individual Pro/standalone subscriptions, and trials.
type UserEntitlement struct {
	AppID                 string   `json:"app_id"`
	Apps                  []string `json:"apps,omitempty"`
	Tier                  string   `json:"tier"`
	Status                string   `json:"status"` // "active", "expired", "none"
	PaymentStatus         string   `json:"payment_status,omitempty"`
	GraceUntil            string   `json:"grace_until,omitempty"`
	UpdatePaymentURL      string   `json:"update_payment_url,omitempty"`
	ValidUntil            string   `json:"valid_until,omitempty"`
	DaysRemaining         int      `json:"days_remaining"`
	PaidMonthsTotal       int      `json:"paid_months_total"`
	BillingInterval       string   `json:"billing_interval,omitempty"`
	PerpetualMaxBuildDate *string  `json:"perpetual_max_build_date"`
	ServerEnabled         bool     `json:"server_enabled"`
	Seats                 int      `json:"seats"`
	AccountID             string   `json:"account_id,omitempty"`
	OrgID                 string   `json:"org_id,omitempty"`
	LicenseID             string   `json:"license_id,omitempty"`
	Infinite              bool     `json:"infinite"`
	GiftID                string   `json:"gift_id,omitempty"`
	GiftMessage           string   `json:"gift_message,omitempty"`
	GiftDays              int      `json:"gift_days,omitempty"`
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
	err = tx.QueryRowContext(ctx, `SELECT id, COALESCE(email,''), COALESCE(login_handle,''), name, COALESCE(NULLIF(account_status,''),'active'), created_at, updated_at FROM users WHERE email = ?`, email).
		Scan(&u.ID, &u.Email, &u.LoginHandle, &u.Name, &u.AccountStatus, &u.CreatedAt, &u.UpdatedAt)
	created := false
	if errors.Is(err, sql.ErrNoRows) {
		id, idErr := generatePrefixedID("usr_", 12)
		if idErr != nil {
			return nil, false, idErr
		}
		u = User{ID: id, Email: email, Name: strings.TrimSpace(name), AccountStatus: "active", CreatedAt: nowStr, UpdatedAt: nowStr}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO users (id, email, name, account_status, created_at, updated_at) VALUES (?, ?, ?, 'active', ?, ?)`,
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
	return scanUserRow(s.db.QueryRowContext(ctx, `SELECT `+selectUserCols+` FROM users WHERE id = ?`, userID))
}

func (s *Store) ListUserProviders(ctx context.Context, userID string) ([]string, error) {
	var email, handle string
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(email,''), COALESCE(login_handle,'') FROM users WHERE id = ?`, userID).Scan(&email, &handle)
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT provider FROM oauth_identities WHERE user_id = ? ORDER BY provider`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	if email != "" {
		out = append(out, "email")
	} else if handle != "" {
		out = append(out, "managed")
	}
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
	if storedRedirect != strings.TrimSpace(redirectURI) || len(codeVerifier) < 43 || len(codeVerifier) > 128 {
		return "", ErrTokenInvalid
	}
	sum := sha256.Sum256([]byte(codeVerifier))
	computedChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(computedChallenge), []byte(challenge)) != 1 {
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
// no paid subscription, no enterprise seat, and is not an Enterprise Org Admin.
func (s *Store) EnsureAutoTrial(ctx context.Context, userID string, now time.Time) error {
	if isOrgAdmin, err := s.IsEnterpriseOrgAdmin(ctx, userID); err == nil && isOrgAdmin {
		return nil
	}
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
