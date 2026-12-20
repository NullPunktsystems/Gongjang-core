package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

// GiftRecord represents a row in the license_gifts table.
type GiftRecord struct {
	ID             string `json:"id"`
	UserID         string `json:"user_id"`
	AppID          string `json:"app_id"`
	Tier           string `json:"tier"`
	DurationDays   int    `json:"duration_days"`
	Infinite       bool   `json:"infinite"`
	Message        string `json:"message"`
	GrantedBy      string `json:"granted_by"`
	ValidUntil     string `json:"valid_until"`
	AcknowledgedAt string `json:"acknowledged_at,omitempty"`
	CreatedAt      string `json:"created_at"`
}

// AuditLogRecord represents an append-only row in admin_audit_log.
type AuditLogRecord struct {
	ID           string `json:"id"`
	AdminUserID  string `json:"admin_user_id"`
	AdminEmail   string `json:"admin_email"`
	Action       string `json:"action"`
	TargetUserID string `json:"target_user_id,omitempty"`
	DetailsJSON  string `json:"details_json"`
	CreatedAt    string `json:"created_at"`
}

// AdminUserSummary is returned by GET /api/v1/admin/users.
type AdminUserSummary struct {
	ID              string            `json:"id"`
	Email           string            `json:"email"`
	LoginHandle     string            `json:"login_handle,omitempty"`
	AccountStatus   string            `json:"account_status,omitempty"`
	Name            string            `json:"name"`
	Providers       []string          `json:"providers"`
	CreatedAt       string            `json:"created_at"`
	StudentVerified bool              `json:"student_verified"`
	Trial           *TrialSummary     `json:"trial,omitempty"`
	Entitlements    []UserEntitlement `json:"entitlements"`
	Gifts           []GiftRecord      `json:"gifts"`
}

type TrialSummary struct {
	Tier      string `json:"tier"`
	Status    string `json:"status"`
	StartedAt string `json:"started_at"`
	ExpiresAt string `json:"expires_at"`
}

// GrantLicenseGift atomically upserts account_entitlements, inserts a license_gifts row,
// and appends an admin_audit_log entry.
func (s *Store) GrantLicenseGift(
	ctx context.Context,
	adminUser *User,
	targetUserID, appID, tier, message string,
	durationDays int,
	infinite bool,
	now time.Time,
) (*GiftRecord, *UserEntitlement, error) {
	if adminUser == nil {
		return nil, nil, ErrForbidden
	}
	targetUserID = strings.TrimSpace(targetUserID)
	appID = strings.TrimSpace(appID)
	if appID == "" {
		appID = license.BundleStandard
	}
	tier = strings.TrimSpace(tier)
	if tier != license.TierPro && tier != license.TierEnterprise {
		return nil, nil, errors.New("tier must be pro or enterprise")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id = ?`, targetUserID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}

	nowUTC := now.UTC()
	nowStr := nowUTC.Format(time.RFC3339)

	var validUntilTime time.Time
	var perpMax *string
	infInt := 0
	if infinite {
		infInt = 1
		durationDays = 0
		validUntilTime = nowUTC.Add(365 * 24 * time.Hour)
		v := validUntilTime.Format(time.RFC3339)
		perpMax = &v
	} else {
		base := nowUTC
		var existingValid string
		if tx.QueryRowContext(ctx, `SELECT valid_until FROM account_entitlements WHERE user_id = ? AND app_id = ? AND status = 'active'`, targetUserID, appID).Scan(&existingValid) == nil {
			if t, pErr := time.Parse(time.RFC3339, existingValid); pErr == nil && t.After(base) {
				base = t
			}
		}
		validUntilTime = base.Add(time.Duration(durationDays) * 24 * time.Hour)
	}
	validUntilStr := validUntilTime.Format(time.RFC3339)

	entID, err := generatePrefixedID("ent_", 10)
	if err != nil {
		return nil, nil, err
	}
	srvInt := 0
	if tier == license.TierEnterprise {
		srvInt = 1
	}
	var perpNull sql.NullString
	if perpMax != nil {
		perpNull = sql.NullString{String: *perpMax, Valid: true}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO account_entitlements (
			id, user_id, org_id, app_id, tier, status, paddle_sub_id,
			paid_months_total, valid_until, perpetual_max_build_date,
			grace_until, grace_email_sent_at, infinite,
			seats, server_enabled, created_at, updated_at
		) VALUES (?, ?, NULL, ?, ?, 'active', NULL, 0, ?, ?, '', '', ?, 1, ?, ?, ?)
		ON CONFLICT(user_id, app_id) DO UPDATE SET
			tier = excluded.tier,
			status = 'active',
			valid_until = excluded.valid_until,
			perpetual_max_build_date = COALESCE(excluded.perpetual_max_build_date, account_entitlements.perpetual_max_build_date),
			grace_until = '',
			grace_email_sent_at = '',
			infinite = CASE WHEN excluded.infinite = 1 THEN 1 ELSE account_entitlements.infinite END,
			server_enabled = excluded.server_enabled,
			updated_at = excluded.updated_at`,
		entID, targetUserID, appID, tier, validUntilStr, perpNull, infInt, srvInt, nowStr, nowStr,
	); err != nil {
		return nil, nil, fmt.Errorf("upsert gift entitlement: %w", err)
	}

	giftID, err := generatePrefixedID("gift_", 10)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO license_gifts (
			id, user_id, app_id, tier, duration_days, infinite,
			message, granted_by, valid_until, acknowledged_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?)`,
		giftID, targetUserID, appID, tier, durationDays, infInt,
		strings.TrimSpace(message), adminUser.Email, validUntilStr, nowStr,
	); err != nil {
		return nil, nil, fmt.Errorf("insert license_gifts: %w", err)
	}

	details, _ := json.Marshal(map[string]any{
		"gift_id":       giftID,
		"app_id":        appID,
		"tier":          tier,
		"duration_days": durationDays,
		"infinite":      infinite,
		"valid_until":   validUntilStr,
	})
	auditID, err := generatePrefixedID("aud_", 10)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO admin_audit_log (id, admin_user_id, admin_email, action, target_user_id, details_json, created_at)
		VALUES (?, ?, ?, 'grant_gift', ?, ?, ?)`,
		auditID, adminUser.ID, adminUser.Email, targetUserID, string(details), nowStr,
	); err != nil {
		return nil, nil, fmt.Errorf("insert audit log: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}

	gift := &GiftRecord{
		ID:           giftID,
		UserID:       targetUserID,
		AppID:        appID,
		Tier:         tier,
		DurationDays: durationDays,
		Infinite:     infinite,
		Message:      strings.TrimSpace(message),
		GrantedBy:    adminUser.Email,
		ValidUntil:   validUntilStr,
		CreatedAt:    nowStr,
	}
	ent := &UserEntitlement{
		AppID:                 appID,
		Apps:                  []string{appID},
		Tier:                  tier,
		Status:                "active",
		ValidUntil:            validUntilStr,
		DaysRemaining:         ceilDaysRemaining(nowUTC, validUntilTime),
		PerpetualMaxBuildDate: perpMax,
		ServerEnabled:         tier == license.TierEnterprise,
		Seats:                 1,
		AccountID:             targetUserID,
		Infinite:              infinite,
		GiftID:                giftID,
		GiftMessage:           gift.Message,
		GiftDays:              durationDays,
	}
	return gift, ent, nil
}

// RevokeAccountEntitlement removes a user's app entitlement and appends an audit log entry.
func (s *Store) RevokeAccountEntitlement(ctx context.Context, adminUser *User, targetUserID, appID string, now time.Time) error {
	if adminUser == nil {
		return ErrForbidden
	}
	appID = strings.TrimSpace(appID)
	if appID == "" {
		appID = license.BundleStandard
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `DELETE FROM account_entitlements WHERE user_id = ? AND app_id = ?`, targetUserID, appID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	details, _ := json.Marshal(map[string]string{"app_id": appID})
	auditID, err := generatePrefixedID("aud_", 10)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO admin_audit_log (id, admin_user_id, admin_email, action, target_user_id, details_json, created_at)
		VALUES (?, ?, ?, 'revoke_entitlement', ?, ?, ?)`,
		auditID, adminUser.ID, adminUser.Email, targetUserID, string(details), now.UTC().Format(time.RFC3339),
	); err != nil {
		return err
	}
	return tx.Commit()
}

// GetPendingGift returns the latest unacknowledged gift for userID (optionally filtered by appID).
func (s *Store) GetPendingGift(ctx context.Context, userID, appID string) (*GiftRecord, error) {
	var q string
	var args []any
	if strings.TrimSpace(appID) != "" {
		q = `SELECT id, user_id, app_id, tier, duration_days, infinite, message, granted_by, valid_until, created_at
		     FROM license_gifts WHERE user_id = ? AND app_id = ? AND acknowledged_at IS NULL
		     ORDER BY created_at DESC LIMIT 1`
		args = []any{userID, strings.TrimSpace(appID)}
	} else {
		q = `SELECT id, user_id, app_id, tier, duration_days, infinite, message, granted_by, valid_until, created_at
		     FROM license_gifts WHERE user_id = ? AND acknowledged_at IS NULL
		     ORDER BY created_at DESC LIMIT 1`
		args = []any{userID}
	}
	var g GiftRecord
	var infInt int
	err := s.db.QueryRowContext(ctx, q, args...).Scan(
		&g.ID, &g.UserID, &g.AppID, &g.Tier, &g.DurationDays, &infInt, &g.Message, &g.GrantedBy, &g.ValidUntil, &g.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	g.Infinite = infInt != 0
	return &g, nil
}

// AckGift marks giftID as acknowledged if it belongs to userID.
func (s *Store) AckGift(ctx context.Context, userID, giftID string, now time.Time) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE license_gifts SET acknowledged_at = ? WHERE id = ? AND user_id = ? AND acknowledged_at IS NULL`,
		now.UTC().Format(time.RFC3339), strings.TrimSpace(giftID), strings.TrimSpace(userID),
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Check if it already exists for this user (idempotent ack) vs belongs to someone else.
		var owner string
		if s.db.QueryRowContext(ctx, `SELECT user_id FROM license_gifts WHERE id = ?`, strings.TrimSpace(giftID)).Scan(&owner) != nil {
			return ErrNotFound
		}
		if owner != strings.TrimSpace(userID) {
			return ErrForbidden
		}
	}
	return nil
}

// ListAdminUsers searches accounts for the Admin Panel.
func (s *Store) ListAdminUsers(ctx context.Context, query string, now time.Time) ([]AdminUserSummary, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	var rows *sql.Rows
	var err error
	if q == "" {
		rows, err = s.db.QueryContext(ctx, `SELECT id, COALESCE(email,''), COALESCE(login_handle,''), name, COALESCE(NULLIF(account_status,''),'active'), created_at FROM users ORDER BY created_at DESC LIMIT 200`)
	} else {
		like := "%" + q + "%"
		rows, err = s.db.QueryContext(ctx, `SELECT id, COALESCE(email,''), COALESCE(login_handle,''), name, COALESCE(NULLIF(account_status,''),'active'), created_at FROM users WHERE LOWER(COALESCE(email,'')) LIKE ? OR LOWER(COALESCE(login_handle,'')) LIKE ? OR LOWER(name) LIKE ? OR LOWER(id) LIKE ? ORDER BY created_at DESC LIMIT 200`, like, like, like, like)
	}
	if err != nil {
		return nil, err
	}
	var baseUsers []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.LoginHandle, &u.Name, &u.AccountStatus, &u.CreatedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		baseUsers = append(baseUsers, u)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}

	out := make([]AdminUserSummary, 0, len(baseUsers))
	for _, u := range baseUsers {
		providers, _ := s.ListUserProviders(ctx, u.ID)
		ents, _ := s.ListUserEntitlements(ctx, u.ID, now)
		_, stuErr := s.GetStudentVerification(ctx, u.ID, now)
		var tr *TrialSummary
		var tRow TrialSummary
		if s.db.QueryRowContext(ctx, `SELECT tier, started_at, expires_at FROM trials WHERE user_id = ?`, u.ID).Scan(&tRow.Tier, &tRow.StartedAt, &tRow.ExpiresAt) == nil {
			tRow.Status = "expired"
			if exp, pErr := time.Parse(time.RFC3339, tRow.ExpiresAt); pErr == nil && !now.UTC().After(exp) {
				tRow.Status = "active"
			}
			tr = &tRow
		}
		gifts := s.listUserGifts(ctx, u.ID)
		out = append(out, AdminUserSummary{
			ID:              u.ID,
			Email:           u.Email,
			LoginHandle:     u.LoginHandle,
			AccountStatus:   u.AccountStatus,
			Name:            u.Name,
			Providers:       providers,
			CreatedAt:       u.CreatedAt,
			StudentVerified: stuErr == nil,
			Trial:           tr,
			Entitlements:    ents,
			Gifts:           gifts,
		})
	}
	return out, nil
}

func (s *Store) listUserGifts(ctx context.Context, userID string) []GiftRecord {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, app_id, tier, duration_days, infinite, message, granted_by, valid_until, COALESCE(acknowledged_at,''), created_at
		FROM license_gifts WHERE user_id = ? ORDER BY created_at DESC LIMIT 20`, userID)
	if err != nil {
		return []GiftRecord{}
	}
	defer func() { _ = rows.Close() }()
	out := []GiftRecord{}
	for rows.Next() {
		var g GiftRecord
		var infInt int
		if rows.Scan(&g.ID, &g.UserID, &g.AppID, &g.Tier, &g.DurationDays, &infInt, &g.Message, &g.GrantedBy, &g.ValidUntil, &g.AcknowledgedAt, &g.CreatedAt) == nil {
			g.Infinite = infInt != 0
			out = append(out, g)
		}
	}
	return out
}

// ListAdminAuditLog returns the latest limit rows from admin_audit_log.
func (s *Store) ListAdminAuditLog(ctx context.Context, limit int) ([]AuditLogRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, admin_user_id, admin_email, action, COALESCE(target_user_id,''), details_json, created_at
		FROM admin_audit_log ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []AuditLogRecord{}
	for rows.Next() {
		var rec AuditLogRecord
		if err := rows.Scan(&rec.ID, &rec.AdminUserID, &rec.AdminEmail, &rec.Action, &rec.TargetUserID, &rec.DetailsJSON, &rec.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
