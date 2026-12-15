package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ManagedSeatCreated represents a newly provisioned managed seat returned once with its setup link.
type ManagedSeatCreated struct {
	ID          string `json:"id"`
	LoginHandle string `json:"login_handle"`
	Status      string `json:"status"`
	SeatKind    string `json:"seat_kind"`
	SetupToken  string `json:"setup_token"`
	SetupURL    string `json:"setup_url"`
	ExpiresAt   string `json:"expires_at"`
}

// SetupInspectResult is returned by POST /api/v1/auth/setup/inspect without creating a session.
type SetupInspectResult struct {
	LoginHandle   string `json:"login_handle"`
	OrgName       string `json:"org_name"`
	Require2FA    bool   `json:"require_2fa"`
	BlindApproval bool   `json:"blind_approval"`
	ExpiresAt     string `json:"expires_at"`
}

// SetupActivationResult is returned by Store.ActivateSetupToken.
type SetupActivationResult struct {
	UserID        string
	LoginHandle   string
	Status        string
	Require2FA    bool
	BlindApproval bool
}

// ResetAccessResult is returned by Store.ResetOrgSeatAccess.
type ResetAccessResult struct {
	SeatID      string `json:"seat_id"`
	LoginHandle string `json:"login_handle"`
	Status      string `json:"status"`
	SetupToken  string `json:"setup_token"`
	SetupURL    string `json:"setup_url"`
	ExpiresAt   string `json:"expires_at"`
}

func isAutoOrgSlug(slug string) bool {
	if len(slug) != 10 || !strings.HasPrefix(slug, "org-") {
		return false
	}
	for _, ch := range slug[4:] {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return false
		}
	}
	return true
}

func scanUserRow(rs rowScanner) (*User, error) {
	var u User
	var totpEnabled int
	err := rs.Scan(
		&u.ID, &u.Email, &u.LoginHandle, &u.Name, &u.PasswordHash,
		&u.TOTPSecret, &u.TOTPPendingSecret, &totpEnabled, &u.TOTPEnrolledAt, &u.TOTPLastStep,
		&u.AccountStatus, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.TOTPEnabled = totpEnabled != 0
	if u.AccountStatus == "" {
		u.AccountStatus = "active"
	}
	return &u, nil
}

const selectUserCols = `id, COALESCE(email,''), COALESCE(login_handle,''), name, COALESCE(password_hash,''),
	COALESCE(totp_secret,''), COALESCE(totp_pending_secret,''), COALESCE(totp_enabled,0),
	COALESCE(totp_enrolled_at,''), COALESCE(totp_last_step,0),
	COALESCE(NULLIF(account_status,''),'active'), created_at, updated_at`

func (s *Store) GetUserByLoginHandle(ctx context.Context, handle string) (*User, error) {
	return scanUserRow(s.db.QueryRowContext(ctx,
		`SELECT `+selectUserCols+` FROM users WHERE login_handle = ?`,
		strings.ToLower(strings.TrimSpace(handle)),
	))
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUserRow(s.db.QueryRowContext(ctx,
		`SELECT `+selectUserCols+` FROM users WHERE LOWER(email) = ?`,
		normalizeEmail(email),
	))
}

func (s *Store) GetUserByIdentifier(ctx context.Context, identifier string) (*User, error) {
	id := strings.ToLower(strings.TrimSpace(identifier))
	if id == "" {
		return nil, ErrNotFound
	}
	if strings.Contains(id, ":") {
		return s.GetUserByLoginHandle(ctx, id)
	}
	if strings.Contains(id, "@") {
		return s.GetUserByEmail(ctx, id)
	}
	return nil, ErrNotFound
}

// UpdateOrgSettings updates organization name, immutable slug (when eligible), require_2fa, and blind_approval.
func (s *Store) UpdateOrgSettings(
	ctx context.Context,
	orgID string,
	name, slug *string,
	require2FA, blindApproval *bool,
	now time.Time,
) (*Organization, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var curName, curSlug string
	var curReq2FA, curBlind int
	err = tx.QueryRowContext(ctx,
		`SELECT name, COALESCE(slug,''), COALESCE(require_2fa,0), COALESCE(blind_approval,0) FROM organizations WHERE id = ?`,
		orgID,
	).Scan(&curName, &curSlug, &curReq2FA, &curBlind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	nextName := curName
	if name != nil {
		if trimmed := strings.TrimSpace(*name); trimmed != "" {
			if len(trimmed) > 80 {
				trimmed = trimmed[:80]
			}
			nextName = trimmed
		}
	}

	nextSlug := curSlug
	if slug != nil {
		cand := strings.ToLower(strings.TrimSpace(*slug))
		if cand != "" && cand != curSlug {
			if !isValidOrgSlug(cand) {
				return nil, errors.New("invalid_org_slug")
			}
			var managedCount int
			_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM org_seats WHERE org_id = ? AND seat_kind = 'managed'`, orgID).Scan(&managedCount)
			if curSlug != "" && (!isAutoOrgSlug(curSlug) || managedCount > 0) {
				return nil, ErrOrgSlugImmutable
			}
			var clash int
			if tx.QueryRowContext(ctx, `SELECT 1 FROM organizations WHERE slug = ? AND id != ? LIMIT 1`, cand, orgID).Scan(&clash) == nil {
				return nil, ErrOrgSlugTaken
			}
			nextSlug = cand
		}
	}

	nextReq2FA := curReq2FA
	if require2FA != nil {
		if *require2FA {
			nextReq2FA = 1
		} else {
			nextReq2FA = 0
		}
	}
	nextBlind := curBlind
	if blindApproval != nil {
		if *blindApproval {
			nextBlind = 1
		} else {
			nextBlind = 0
		}
	}

	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`UPDATE organizations SET name = ?, slug = ?, require_2fa = ?, blind_approval = ?, updated_at = ? WHERE id = ?`,
		nextName, nextSlug, nextReq2FA, nextBlind, nowStr, orgID,
	); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrOrgSlugTaken
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Organization{
		ID:            orgID,
		Name:          nextName,
		Slug:          nextSlug,
		Require2FA:    nextReq2FA != 0,
		BlindApproval: nextBlind != 0,
	}, nil
}

// BatchCreateManagedSeats atomically provisions 1..20 mail-free managed seats with single-use setup links.
func (s *Store) BatchCreateManagedSeats(
	ctx context.Context,
	orgID, portalBaseURL string,
	usernames []string,
	ttlHours int,
	now time.Time,
) ([]ManagedSeatCreated, int, int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var slug string
	var seatLimit int
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(slug,''), seat_limit FROM organizations WHERE id = ?`, orgID).Scan(&slug, &seatLimit)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, 0, err
	}
	if !isValidOrgSlug(slug) {
		return nil, 0, 0, errors.New("organization_slug_not_configured")
	}

	var used int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM org_seats WHERE org_id = ? AND role = 'member'`, orgID).Scan(&used); err != nil {
		return nil, 0, 0, err
	}
	if used+len(usernames) > seatLimit {
		return nil, used, seatLimit, ErrSeatLimitReached
	}

	nowStr := now.UTC().Format(time.RFC3339)
	expStr := now.UTC().Add(time.Duration(ttlHours) * time.Hour).Format(time.RFC3339)
	baseURL := strings.TrimRight(portalBaseURL, "/")

	created := make([]ManagedSeatCreated, 0, len(usernames))
	for _, uname := range usernames {
		handle := slug + ":" + uname
		var exists int
		if tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE login_handle = ? LIMIT 1`, handle).Scan(&exists) == nil {
			return nil, 0, 0, fmt.Errorf("%w: %s", ErrHandleTaken, handle)
		}
		if tx.QueryRowContext(ctx, `SELECT 1 FROM org_seats WHERE login_handle = ? LIMIT 1`, handle).Scan(&exists) == nil {
			return nil, 0, 0, fmt.Errorf("%w: %s", ErrHandleTaken, handle)
		}

		userID, err := generatePrefixedID("usr_", 12)
		if err != nil {
			return nil, 0, 0, err
		}
		seatID, err := generatePrefixedID("seat_", 10)
		if err != nil {
			return nil, 0, 0, err
		}
		plainTok, tokHash, err := generateOpaqueToken()
		if err != nil {
			return nil, 0, 0, err
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO users (id, email, login_handle, name, account_status, created_at, updated_at)
			VALUES (?, NULL, ?, ?, 'pending_setup', ?, ?)`,
			userID, handle, uname, nowStr, nowStr,
		); err != nil {
			return nil, 0, 0, fmt.Errorf("insert managed user: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO org_seats (id, org_id, email, login_handle, seat_kind, user_id, role, status, created_at)
			VALUES (?, ?, NULL, ?, 'managed', ?, 'member', 'pending_setup', ?)`,
			seatID, orgID, handle, userID, nowStr,
		); err != nil {
			return nil, 0, 0, fmt.Errorf("insert managed seat: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO seat_setup_tokens (token_hash, seat_id, user_id, org_id, expires_at, used_at, created_at)
			VALUES (?, ?, ?, ?, ?, NULL, ?)`,
			tokHash, seatID, userID, orgID, expStr, nowStr,
		); err != nil {
			return nil, 0, 0, fmt.Errorf("insert setup token: %w", err)
		}

		created = append(created, ManagedSeatCreated{
			ID:          seatID,
			LoginHandle: handle,
			Status:      "pending_setup",
			SeatKind:    "managed",
			SetupToken:  plainTok,
			SetupURL:    baseURL + "/account.html#setup=" + plainTok,
			ExpiresAt:   expStr,
		})
	}

	if err := tx.Commit(); err != nil {
		return nil, 0, 0, err
	}
	return created, used + len(created), seatLimit, nil
}

// InspectSetupToken validates a setup token without consuming it or creating any session.
func (s *Store) InspectSetupToken(ctx context.Context, plainToken string, now time.Time) (*SetupInspectResult, error) {
	if strings.TrimSpace(plainToken) == "" {
		return nil, ErrTokenInvalid
	}
	hash := hashOpaqueToken(plainToken)
	var handle, orgName, expStr string
	var req2FA, blind int
	var usedAt sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(u.login_handle,''), o.name, COALESCE(o.require_2fa,0), COALESCE(o.blind_approval,0), t.expires_at, t.used_at
		FROM seat_setup_tokens t
		JOIN users u ON u.id = t.user_id
		JOIN organizations o ON o.id = t.org_id
		WHERE t.token_hash = ?`, hash,
	).Scan(&handle, &orgName, &req2FA, &blind, &expStr, &usedAt)
	if errors.Is(err, sql.ErrNoRows) || (usedAt.Valid && usedAt.String != "") {
		return nil, ErrTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	if exp, pErr := time.Parse(time.RFC3339, expStr); pErr != nil || now.UTC().After(exp) {
		return nil, ErrTokenInvalid
	}
	return &SetupInspectResult{
		LoginHandle:   handle,
		OrgName:       orgName,
		Require2FA:    req2FA != 0,
		BlindApproval: blind != 0,
		ExpiresAt:     expStr,
	}, nil
}

// ActivateSetupToken atomically burns the setup token, sets the password hash, and transitions seat status.
func (s *Store) ActivateSetupToken(ctx context.Context, plainToken, passwordHash, displayName string, now time.Time) (*SetupActivationResult, error) {
	if strings.TrimSpace(plainToken) == "" {
		return nil, ErrTokenInvalid
	}
	hash := hashOpaqueToken(plainToken)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var seatID, userID, handle, expStr string
	var req2FA, blind int
	var usedAt sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT t.seat_id, t.user_id, COALESCE(u.login_handle,''), COALESCE(o.require_2fa,0), COALESCE(o.blind_approval,0), t.expires_at, t.used_at
		FROM seat_setup_tokens t
		JOIN org_seats os ON os.id = t.seat_id
		JOIN users u ON u.id = t.user_id
		JOIN organizations o ON o.id = t.org_id
		WHERE t.token_hash = ? AND os.seat_kind = 'managed' AND (u.email IS NULL OR u.email = '')`, hash,
	).Scan(&seatID, &userID, &handle, &req2FA, &blind, &expStr, &usedAt)
	if errors.Is(err, sql.ErrNoRows) || (usedAt.Valid && usedAt.String != "") || handle == "" {
		return nil, ErrTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	if exp, pErr := time.Parse(time.RFC3339, expStr); pErr != nil || now.UTC().After(exp) {
		return nil, ErrTokenInvalid
	}

	nowStr := now.UTC().Format(time.RFC3339)
	res, err := tx.ExecContext(ctx,
		`UPDATE seat_setup_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL`,
		nowStr, hash,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, ErrTokenInvalid
	}

	nextStatus := "active"
	if blind != 0 {
		nextStatus = "pending_approval"
	}
	trimmedName := strings.TrimSpace(displayName)
	if len(trimmedName) > 80 {
		trimmedName = trimmedName[:80]
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE users
		SET password_hash = ?,
		    name = CASE WHEN ? != '' THEN ? ELSE name END,
		    account_status = ?,
		    updated_at = ?
		WHERE id = ?`,
		passwordHash, trimmedName, trimmedName, nextStatus, nowStr, userID,
	); err != nil {
		return nil, fmt.Errorf("activate managed user: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE org_seats SET status = ? WHERE id = ?`, nextStatus, seatID); err != nil {
		return nil, fmt.Errorf("activate managed seat: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &SetupActivationResult{
		UserID:        userID,
		LoginHandle:   handle,
		Status:        nextStatus,
		Require2FA:    req2FA != 0,
		BlindApproval: blind != 0,
	}, nil
}

// ApproveOrgSeat transitions a single pending_approval seat and its user to active.
func (s *Store) ApproveOrgSeat(ctx context.Context, orgID, seatID string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var userID, status string
	err = tx.QueryRowContext(ctx,
		`SELECT COALESCE(user_id,''), status FROM org_seats WHERE org_id = ? AND id = ? AND role = 'member' AND seat_kind = 'managed'`,
		orgID, strings.TrimSpace(seatID),
	).Scan(&userID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "pending_approval" {
		return errors.New("seat_not_pending_approval")
	}
	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `UPDATE org_seats SET status = 'active' WHERE id = ? AND org_id = ?`, strings.TrimSpace(seatID), orgID); err != nil {
		return err
	}
	if userID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET account_status = 'active', updated_at = ? WHERE id = ?`, nowStr, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ApproveAllOrgSeats transitions all pending_approval member seats in orgID to active.
func (s *Store) ApproveAllOrgSeats(ctx context.Context, orgID string, now time.Time) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `
		UPDATE users SET account_status = 'active', updated_at = ?
		WHERE id IN (SELECT user_id FROM org_seats WHERE org_id = ? AND role = 'member' AND seat_kind = 'managed' AND status = 'pending_approval' AND user_id IS NOT NULL)`,
		nowStr, orgID,
	); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE org_seats SET status = 'active' WHERE org_id = ? AND role = 'member' AND seat_kind = 'managed' AND status = 'pending_approval'`,
		orgID,
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(n), nil
}

// ResetOrgSeatAccess atomically revokes sessions, voids old setup links, wipes credentials (and MFA when requested),
// and mints a fresh single-use setup link.
func (s *Store) ResetOrgSeatAccess(
	ctx context.Context,
	orgID, seatID, portalBaseURL string,
	ttlHours int,
	resetMFA bool,
	now time.Time,
) (*ResetAccessResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var userID, handle string
	err = tx.QueryRowContext(ctx,
		`SELECT COALESCE(user_id,''), COALESCE(login_handle,'') FROM org_seats WHERE org_id = ? AND id = ? AND role = 'member' AND seat_kind = 'managed'`,
		orgID, strings.TrimSpace(seatID),
	).Scan(&userID, &handle)
	if errors.Is(err, sql.ErrNoRows) || userID == "" || handle == "" {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	nowStr := now.UTC().Format(time.RFC3339)
	expStr := now.UTC().Add(time.Duration(ttlHours) * time.Hour).Format(time.RFC3339)

	// Revoke all sessions and pending desktop auth codes.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM desktop_auth_codes WHERE user_id = ?`, userID); err != nil {
		return nil, err
	}
	// Void prior unused setup tokens.
	if _, err := tx.ExecContext(ctx, `UPDATE seat_setup_tokens SET used_at = ? WHERE user_id = ? AND used_at IS NULL`, nowStr, userID); err != nil {
		return nil, err
	}

	// Clear password and reset status to pending_setup.
	if resetMFA {
		if _, err := tx.ExecContext(ctx, `DELETE FROM webauthn_credentials WHERE user_id = ?`, userID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM webauthn_challenges WHERE user_id = ?`, userID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE users
			SET password_hash = '',
			    totp_secret = '',
			    totp_pending_secret = '',
			    totp_enabled = 0,
			    totp_enrolled_at = '',
			    totp_last_step = 0,
			    account_status = 'pending_setup',
			    updated_at = ?
			WHERE id = ?`, nowStr, userID,
		); err != nil {
			return nil, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			UPDATE users SET password_hash = '', account_status = 'pending_setup', updated_at = ? WHERE id = ?`,
			nowStr, userID,
		); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE org_seats SET status = 'pending_setup' WHERE id = ? AND org_id = ?`, strings.TrimSpace(seatID), orgID); err != nil {
		return nil, err
	}

	plainTok, tokHash, err := generateOpaqueToken()
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO seat_setup_tokens (token_hash, seat_id, user_id, org_id, expires_at, used_at, created_at)
		VALUES (?, ?, ?, ?, ?, NULL, ?)`,
		tokHash, strings.TrimSpace(seatID), userID, orgID, expStr, nowStr,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &ResetAccessResult{
		SeatID:      strings.TrimSpace(seatID),
		LoginHandle: handle,
		Status:      "pending_setup",
		SetupToken:  plainTok,
		SetupURL:    strings.TrimRight(portalBaseURL, "/") + "/account.html#setup=" + plainTok,
		ExpiresAt:   expStr,
	}, nil
}
