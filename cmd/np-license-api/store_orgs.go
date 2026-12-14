package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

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

	// Verify untrusted orgID ownership/admin or subscription match before reusing it.
	resolvedID := strings.TrimSpace(orgID)
	if resolvedID != "" {
		var existingOwner, existingSub sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT owner_user_id, paddle_sub_id FROM organizations WHERE id = ?`, resolvedID).Scan(&existingOwner, &existingSub)
		authorized := false
		if err == nil {
			if paddleSubID != "" && existingSub.Valid && existingSub.String == paddleSubID {
				authorized = true
			} else if ownerUserID != "" && existingOwner.Valid && existingOwner.String == ownerUserID {
				authorized = true
			} else if ownerUserID != "" {
				var isAdmin int
				if tx.QueryRowContext(ctx, `SELECT 1 FROM org_seats WHERE org_id = ? AND user_id = ? AND role = 'admin' LIMIT 1`, resolvedID, ownerUserID).Scan(&isAdmin) == nil {
					authorized = true
				}
			}
		}
		if !authorized {
			resolvedID = ""
		}
	}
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
