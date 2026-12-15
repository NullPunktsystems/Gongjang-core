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
	var req2FA, blind int
	err := s.db.QueryRowContext(ctx, `
		SELECT o.id, o.name, COALESCE(o.slug,''), o.owner_user_id, o.paddle_sub_id, o.seat_limit,
		       COALESCE(o.require_2fa,0), COALESCE(o.blind_approval,0), o.tier, o.valid_until, o.status, os.role
		FROM organizations o
		JOIN org_seats os ON os.org_id = o.id
		WHERE os.user_id = ?
		ORDER BY CASE os.role WHEN 'admin' THEN 0 ELSE 1 END, o.created_at ASC
		LIMIT 1`, userID,
	).Scan(&org.ID, &org.Name, &org.Slug, &ownerID, &paddleSub, &org.SeatLimit, &req2FA, &blind, &org.Tier, &org.ValidUntil, &org.Status, &org.Role)
	if errors.Is(err, sql.ErrNoRows) {
		// Fallback: user may be owner_user_id even without an org_seats row.
		err = s.db.QueryRowContext(ctx, `
			SELECT o.id, o.name, COALESCE(o.slug,''), o.owner_user_id, o.paddle_sub_id, o.seat_limit,
			       COALESCE(o.require_2fa,0), COALESCE(o.blind_approval,0), o.tier, o.valid_until, o.status
			FROM organizations o
			WHERE o.owner_user_id = ?
			ORDER BY o.created_at ASC
			LIMIT 1`, userID,
		).Scan(&org.ID, &org.Name, &org.Slug, &ownerID, &paddleSub, &org.SeatLimit, &req2FA, &blind, &org.Tier, &org.ValidUntil, &org.Status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		org.Role = "admin"
	} else if err != nil {
		return nil, err
	}
	org.OwnerUserID = ownerID.String
	org.PaddleSubID = paddleSub.String
	org.Require2FA = req2FA != 0
	org.BlindApproval = blind != 0

	seats, err := s.ListOrgSeats(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	org.SeatsUsed = len(seats)
	for _, st := range seats {
		if st.Status == "pending_approval" {
			org.PendingApprovalCount++
		}
	}
	if org.Role == "admin" {
		org.Seats = seats
	}
	return &org, nil
}

// ListOrgSeats returns paid member seats for orgID (strictly excluding admin rows).
func (s *Store) ListOrgSeats(ctx context.Context, orgID string) ([]OrgSeat, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT os.id, os.org_id, COALESCE(os.email,''), COALESCE(os.login_handle,''),
		       COALESCE(os.seat_kind,'email'), COALESCE(os.user_id,''), os.role, os.status,
		       CASE
		         WHEN os.user_id IS NOT NULL AND os.user_id != '' AND (
		           COALESCE(u.totp_enabled, 0) != 0 OR
		           EXISTS (SELECT 1 FROM webauthn_credentials wc WHERE wc.user_id = os.user_id)
		         ) THEN 1
		         ELSE 0
		       END AS mfa_enrolled,
		       os.created_at
		FROM org_seats os
		LEFT JOIN users u ON u.id = os.user_id
		WHERE os.org_id = ? AND os.role = 'member'
		ORDER BY os.created_at ASC`, orgID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	seats := []OrgSeat{}
	for rows.Next() {
		var seat OrgSeat
		var mfaInt int
		if err := rows.Scan(&seat.ID, &seat.OrgID, &seat.Email, &seat.LoginHandle, &seat.SeatKind, &seat.UserID, &seat.Role, &seat.Status, &mfaInt, &seat.CreatedAt); err != nil {
			return nil, err
		}
		seat.MFAEnrolled = mfaInt != 0
		seats = append(seats, seat)
	}
	return seats, rows.Err()
}

// AddOrgSeat adds a member seat to orgID if member seats_used < seat_limit.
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
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM org_seats WHERE org_id = ? AND role = 'member'`, orgID).Scan(&used); err != nil {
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
		`INSERT INTO org_seats (id, org_id, email, seat_kind, user_id, role, status, created_at) VALUES (?, ?, ?, 'email', ?, 'member', ?, ?)`,
		seatID, orgID, email, existingUserID, status, nowStr,
	); err != nil {
		return nil, fmt.Errorf("insert org seat: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &OrgSeat{
		ID: seatID, OrgID: orgID, Email: email, SeatKind: "email", UserID: existingUserID.String, Role: "member", Status: status, CreatedAt: nowStr,
	}, nil
}

// RemoveOrgSeat removes a member seat by seat ID or email inside orgID.
func (s *Store) RemoveOrgSeat(ctx context.Context, orgID, seatID, email string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var targetUserID, seatKind string
	if strings.TrimSpace(seatID) != "" {
		_ = tx.QueryRowContext(ctx, `SELECT COALESCE(user_id,''), COALESCE(seat_kind,'email') FROM org_seats WHERE org_id = ? AND id = ? AND role = 'member'`, orgID, strings.TrimSpace(seatID)).Scan(&targetUserID, &seatKind)
	} else {
		_ = tx.QueryRowContext(ctx, `SELECT COALESCE(user_id,''), COALESCE(seat_kind,'email') FROM org_seats WHERE org_id = ? AND LOWER(email) = ? AND role = 'member'`, orgID, normalizeEmail(email)).Scan(&targetUserID, &seatKind)
	}

	var res sql.Result
	if strings.TrimSpace(seatID) != "" {
		res, err = tx.ExecContext(ctx, `DELETE FROM org_seats WHERE org_id = ? AND id = ? AND role = 'member'`, orgID, strings.TrimSpace(seatID))
	} else {
		res, err = tx.ExecContext(ctx, `DELETE FROM org_seats WHERE org_id = ? AND LOWER(email) = ? AND role = 'member'`, orgID, normalizeEmail(email))
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if seatKind == "managed" && targetUserID != "" {
		_, _ = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, targetUserID)
		_, _ = tx.ExecContext(ctx, `DELETE FROM desktop_auth_codes WHERE user_id = ?`, targetUserID)
		_, _ = tx.ExecContext(ctx, `UPDATE users SET account_status = 'disabled' WHERE id = ?`, targetUserID)
	}
	return tx.Commit()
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
		slug, err := generatePrefixedID("org-", 3)
		if err != nil {
			return "", err
		}
		resolvedID = id
		ownerNull := sql.NullString{String: ownerUserID, Valid: ownerUserID != ""}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO organizations (id, name, slug, owner_user_id, paddle_sub_id, seat_limit, tier, valid_until, status, created_at, updated_at)
			 VALUES (?, 'Enterprise Workspace', ?, ?, ?, ?, 'enterprise', ?, ?, ?, ?)`,
			resolvedID, slug, ownerNull, paddleSubID, seatLimit, validUntil, status, nowStr, nowStr,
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

	// Ensure owner has an admin seat (portal-only; excluded from paid member seat counts).
	if ownerUserID != "" {
		var ownerEmail string
		if tx.QueryRowContext(ctx, `SELECT COALESCE(email,'') FROM users WHERE id = ?`, ownerUserID).Scan(&ownerEmail) == nil && ownerEmail != "" {
			seatID, _ := generatePrefixedID("seat_", 10)
			_, _ = tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO org_seats (id, org_id, email, seat_kind, user_id, role, status, created_at)
				 VALUES (?, ?, ?, 'email', ?, 'admin', 'active', ?)`,
				seatID, resolvedID, ownerEmail, ownerUserID, nowStr,
			)
		}
	}
	return resolvedID, nil
}

// UpsertAccountEntitlement records or updates a per-app license entitlement for userID
// without overwriting entitlements for other apps on the same account.
func (s *Store) UpsertAccountEntitlement(ctx context.Context, ent UserEntitlement, paddleSubID string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := upsertAccountEntitlementTx(ctx, tx, ent, paddleSubID, now); err != nil {
		return err
	}
	return tx.Commit()
}

func upsertAccountEntitlementTx(ctx context.Context, tx *sql.Tx, ent UserEntitlement, paddleSubID string, now time.Time) error {
	userID := strings.TrimSpace(ent.AccountID)
	if userID == "" {
		return nil
	}
	appID := strings.TrimSpace(ent.AppID)
	if appID == "" {
		appID = license.BundleStandard
	}
	id, err := generatePrefixedID("ent_", 10)
	if err != nil {
		return err
	}
	nowStr := now.UTC().Format(time.RFC3339)
	orgNull := sql.NullString{String: strings.TrimSpace(ent.OrgID), Valid: strings.TrimSpace(ent.OrgID) != ""}
	subNull := sql.NullString{String: strings.TrimSpace(paddleSubID), Valid: strings.TrimSpace(paddleSubID) != ""}
	var perpNull sql.NullString
	if ent.PerpetualMaxBuildDate != nil && strings.TrimSpace(*ent.PerpetualMaxBuildDate) != "" {
		perpNull = sql.NullString{String: strings.TrimSpace(*ent.PerpetualMaxBuildDate), Valid: true}
	}
	seats := ent.Seats
	if seats < 1 {
		seats = 1
	}
	srvInt := 0
	if ent.ServerEnabled {
		srvInt = 1
	}
	status := strings.TrimSpace(ent.Status)
	if status == "" {
		status = "active"
	}
	billingInterval := strings.ToLower(strings.TrimSpace(ent.BillingInterval))
	_, err = tx.ExecContext(ctx, `
		INSERT INTO account_entitlements (
			id, user_id, org_id, app_id, tier, status, paddle_sub_id,
			paid_months_total, billing_interval, valid_until, perpetual_max_build_date,
			grace_until, grace_email_sent_at,
			seats, server_enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', ?, ?, ?, ?)
		ON CONFLICT(user_id, app_id) DO UPDATE SET
			org_id = COALESCE(excluded.org_id, account_entitlements.org_id),
			tier = excluded.tier,
			status = excluded.status,
			paddle_sub_id = COALESCE(excluded.paddle_sub_id, account_entitlements.paddle_sub_id),
			paid_months_total = excluded.paid_months_total,
			billing_interval = excluded.billing_interval,
			valid_until = excluded.valid_until,
			perpetual_max_build_date = excluded.perpetual_max_build_date,
			grace_until = '',
			grace_email_sent_at = '',
			seats = excluded.seats,
			server_enabled = excluded.server_enabled,
			updated_at = excluded.updated_at`,
		id, userID, orgNull, appID, ent.Tier, status, subNull,
		ent.PaidMonthsTotal, billingInterval, ent.ValidUntil, perpNull,
		seats, srvInt, nowStr, nowStr,
	)
	return err
}

// ListUserEntitlements returns all entitlements attached to userID across
// bundle:standard (Enterprise org seat / Pro / Trial) and any standalone app entitlements.
func (s *Store) ListUserEntitlements(ctx context.Context, userID string, now time.Time) ([]UserEntitlement, error) {
	nowUTC := now.UTC()
	byApp := make(map[string]UserEntitlement)
	order := []string{}
	put := func(e UserEntitlement) {
		if e.AppID == "" {
			e.AppID = license.BundleStandard
		}
		if len(e.Apps) == 0 {
			e.Apps = []string{e.AppID}
		}
		if _, exists := byApp[e.AppID]; !exists {
			order = append(order, e.AppID)
		}
		byApp[e.AppID] = e
	}

	// Load explicit account_entitlements rows first.
	rows, err := s.db.QueryContext(ctx, `
		SELECT COALESCE(ae.org_id,''), ae.app_id, ae.tier, ae.status, ae.paid_months_total,
		       COALESCE(NULLIF(ae.billing_interval,''), s.billing_interval, ''),
		       ae.valid_until, COALESCE(ae.perpetual_max_build_date,''),
		       COALESCE(ae.grace_until,''), COALESCE(s.management_update_url,''),
		       ae.infinite, ae.seats, ae.server_enabled
		FROM account_entitlements ae
		LEFT JOIN subscriptions s ON s.paddle_sub_id = ae.paddle_sub_id
		WHERE ae.user_id = ?
		ORDER BY ae.created_at ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var orgID, appID, tier, status, billingInterval, validUntil, perpStr, graceUntil, updURL string
		var paidMonths, infInt, seats, srvInt int
		if err := rows.Scan(&orgID, &appID, &tier, &status, &paidMonths, &billingInterval, &validUntil, &perpStr, &graceUntil, &updURL, &infInt, &seats, &srvInt); err != nil {
			return nil, err
		}
		isInf := infInt != 0
		effStatus := status
		payStatus := ""
		daysRem := 0
		var perp *string
		if perpStr != "" {
			v := perpStr
			perp = &v
		}
		if isInf {
			rollingExp := nowUTC.Add(365 * 24 * time.Hour)
			validUntil = rollingExp.Format(time.RFC3339)
			v := validUntil
			perp = &v
			effStatus = "active"
			daysRem = 365
		} else {
			exp, pErr := time.Parse(time.RFC3339, validUntil)
			switch status {
			case "active":
				if pErr == nil && !nowUTC.After(exp) {
					daysRem = ceilDaysRemaining(nowUTC, exp)
				} else {
					effStatus = "expired"
				}
			case "past_due":
				payStatus = "past_due"
				if gExp, gErr := time.Parse(time.RFC3339, graceUntil); gErr == nil && !nowUTC.After(gExp) {
					effStatus = "active"
					daysRem = ceilDaysRemaining(nowUTC, gExp)
				} else {
					effStatus = "expired"
				}
			}
		}
		put(UserEntitlement{
			AppID:                 appID,
			Apps:                  []string{appID},
			Tier:                  tier,
			Status:                effStatus,
			PaymentStatus:         payStatus,
			GraceUntil:            graceUntil,
			UpdatePaymentURL:      updURL,
			ValidUntil:            validUntil,
			DaysRemaining:         daysRem,
			PaidMonthsTotal:       paidMonths,
			BillingInterval:       billingInterval,
			PerpetualMaxBuildDate: perp,
			ServerEnabled:         srvInt != 0,
			Seats:                 max(1, seats),
			AccountID:             userID,
			OrgID:                 orgID,
			Infinite:              isInf,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Merge canonical bundle:standard resolution (Enterprise seat > Pro sub > Trial).
	stdEnt, err := s.ResolveUserEntitlement(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	if stdEnt != nil && stdEnt.Status != "none" {
		existing, has := byApp[license.BundleStandard]
		if !has || (!existing.Infinite && (existing.Status != "active" || stdEnt.Tier == license.TierEnterprise)) {
			put(*stdEnt)
		}
	}

	// Attach latest unacknowledged license gift metadata per app_id.
	out := make([]UserEntitlement, 0, len(order))
	for _, k := range order {
		e := byApp[k]
		if g, gErr := s.GetPendingGift(ctx, userID, e.AppID); gErr == nil && g != nil {
			e.GiftID = g.ID
			e.GiftMessage = g.Message
			e.GiftDays = g.DurationDays
		}
		out = append(out, e)
	}
	return out, nil
}

// ResolveUserEntitlementForApp resolves the entitlement authorizing appID.
// Standalone non-bundle apps require an explicit active account_entitlements row
// for appID and are NEVER unlocked by bundle:standard.
func (s *Store) ResolveUserEntitlementForApp(ctx context.Context, userID, appID string, inStandardBundle bool, now time.Time) (*UserEntitlement, error) {
	reqApp := strings.TrimSpace(appID)
	all, err := s.ListUserEntitlements(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	if reqApp != "" && reqApp != license.BundleStandard {
		for i := range all {
			if all[i].AppID == reqApp {
				cp := all[i]
				return &cp, nil
			}
		}
		if !inStandardBundle {
			return &UserEntitlement{
				AppID:     reqApp,
				Apps:      []string{reqApp},
				Tier:      "none",
				Status:    "none",
				AccountID: userID,
			}, nil
		}
	}
	for i := range all {
		if all[i].AppID == license.BundleStandard {
			cp := all[i]
			return &cp, nil
		}
	}
	return s.ResolveUserEntitlement(ctx, userID, now)
}

// ResolveUserEntitlement evaluates live bundle:standard entitlement priority:
//  1. Active Enterprise organization seat
//  2. Active individual Pro subscription linked to user_id
//  3. Active or expired Trial record
//  4. None
func (s *Store) ResolveUserEntitlement(ctx context.Context, userID string, now time.Time) (*UserEntitlement, error) {
	nowUTC := now.UTC()

	// 1. Check active Enterprise organization member seat (strictly role = 'member' AND status = 'active').
	var orgID, orgValidUntil, orgStatus, orgBillingInterval string
	var seatLimit int
	err := s.db.QueryRowContext(ctx, `
		SELECT o.id, o.seat_limit, o.valid_until, o.status, COALESCE(s.billing_interval,'')
		FROM organizations o
		JOIN org_seats os ON os.org_id = o.id
		LEFT JOIN subscriptions s ON s.paddle_sub_id = o.paddle_sub_id
		WHERE os.user_id = ? AND os.role = 'member' AND os.status = 'active' AND o.status = 'active'
		ORDER BY o.valid_until DESC
		LIMIT 1`, userID,
	).Scan(&orgID, &seatLimit, &orgValidUntil, &orgStatus, &orgBillingInterval)
	if err == nil && orgID != "" {
		if exp, pErr := time.Parse(time.RFC3339, orgValidUntil); pErr == nil && !nowUTC.After(exp) {
			return &UserEntitlement{
				AppID:           license.BundleStandard,
				Apps:            []string{license.BundleStandard},
				Tier:            license.TierEnterprise,
				Status:          "active",
				ValidUntil:      orgValidUntil,
				DaysRemaining:   ceilDaysRemaining(nowUTC, exp),
				BillingInterval: orgBillingInterval,
				ServerEnabled:   true,
				Seats:           max(1, seatLimit),
				AccountID:       userID,
				OrgID:           orgID,
			}, nil
		}
	}

	// 2. Check individual Pro subscription linked to user_id (standard bundle).
	var subTier, subStatus, subBillingInterval, subValidUntil, subGraceUntil, subUpdURL string
	var paidMonths int
	err = s.db.QueryRowContext(ctx, `
		SELECT tier, status, COALESCE(billing_interval,''), valid_until, COALESCE(grace_until,''), COALESCE(management_update_url,''), paid_months_total
		FROM subscriptions
		WHERE user_id = ? AND status != 'revoked' AND tier != 'enterprise'
		ORDER BY valid_until DESC
		LIMIT 1`, userID,
	).Scan(&subTier, &subStatus, &subBillingInterval, &subValidUntil, &subGraceUntil, &subUpdURL, &paidMonths)
	if err == nil && subValidUntil != "" {
		var perp *string
		if paidMonths >= 12 {
			v := subValidUntil
			perp = &v
		}
		if subStatus == "past_due" {
			if gExp, gErr := time.Parse(time.RFC3339, subGraceUntil); gErr == nil && !nowUTC.After(gExp) {
				return &UserEntitlement{
					AppID:                 license.BundleStandard,
					Apps:                  []string{license.BundleStandard},
					Tier:                  subTier,
					Status:                "active",
					PaymentStatus:         "past_due",
					GraceUntil:            subGraceUntil,
					UpdatePaymentURL:      subUpdURL,
					ValidUntil:            subValidUntil,
					DaysRemaining:         ceilDaysRemaining(nowUTC, gExp),
					PaidMonthsTotal:       paidMonths,
					BillingInterval:       subBillingInterval,
					PerpetualMaxBuildDate: perp,
					ServerEnabled:         subTier == license.TierEnterprise,
					Seats:                 1,
					AccountID:             userID,
				}, nil
			}
		} else if exp, pErr := time.Parse(time.RFC3339, subValidUntil); pErr == nil && !nowUTC.After(exp) && subStatus == "active" {
			return &UserEntitlement{
				AppID:                 license.BundleStandard,
				Apps:                  []string{license.BundleStandard},
				Tier:                  subTier,
				Status:                "active",
				ValidUntil:            subValidUntil,
				DaysRemaining:         ceilDaysRemaining(nowUTC, exp),
				PaidMonthsTotal:       paidMonths,
				BillingInterval:       subBillingInterval,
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
				AppID:         license.BundleStandard,
				Apps:          []string{license.BundleStandard},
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
			AppID:      license.BundleStandard,
			Apps:       []string{license.BundleStandard},
			Tier:       tr.Tier,
			Status:     "expired",
			ValidUntil: tr.ExpiresAt,
			AccountID:  userID,
			LicenseID:  tr.LicenseID,
		}, nil
	}

	return &UserEntitlement{
		AppID:     license.BundleStandard,
		Apps:      []string{license.BundleStandard},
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
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(email,'') FROM users WHERE id = ?`, userID).Scan(&email)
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

type PaymentFailureOutcome struct {
	Duplicate        bool
	Found            bool
	ShouldSendEmail  bool
	UserEmail        string
	GraceUntil       string
	UpdatePaymentURL string
}

// RecordPaymentFailure marks a subscription past_due, initializes a single 72-hour
// grace_until window if not already set, atomically guards 1x email notification
// via grace_email_sent_at, and re-signs the cached .nplic with grace claims.
func (s *Store) RecordPaymentFailure(
	ctx context.Context,
	eventID, paddleSubID, txnID, updateURL string,
	now time.Time,
	signFn func(tier, validUntil, graceUntil, userID, orgID string, paidMonths, seats int) (string, error),
) (*PaymentFailureOutcome, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if tx.QueryRowContext(ctx, `SELECT 1 FROM processed_webhooks WHERE event_id = ?`, eventID).Scan(&exists) == nil {
		return &PaymentFailureOutcome{Duplicate: true}, nil
	}
	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `INSERT INTO processed_webhooks (event_id, txn_id, processed_at) VALUES (?, NULL, ?)`, eventID, nowStr); err != nil {
		return nil, err
	}

	var subID, tier, validUntil, curUpd, graceUntil, emailSentAt, userID, orgID string
	var paidMonths int
	found := false
	lookup := func(col, val string) error {
		if val == "" || found {
			return nil
		}
		q := `SELECT paddle_sub_id, tier, valid_until, COALESCE(management_update_url,''), COALESCE(grace_until,''), COALESCE(grace_email_sent_at,''), COALESCE(user_id,''), COALESCE(org_id,''), paid_months_total FROM subscriptions WHERE ` + col + ` = ?`
		qErr := tx.QueryRowContext(ctx, q, val).Scan(&subID, &tier, &validUntil, &curUpd, &graceUntil, &emailSentAt, &userID, &orgID, &paidMonths)
		if qErr == nil {
			found = true
			return nil
		}
		if errors.Is(qErr, sql.ErrNoRows) {
			return nil
		}
		return qErr
	}
	if err := lookup("paddle_sub_id", paddleSubID); err != nil {
		return nil, err
	}
	if err := lookup("last_txn_id", txnID); err != nil {
		return nil, err
	}
	if !found {
		return &PaymentFailureOutcome{Found: false}, tx.Commit()
	}

	if strings.TrimSpace(graceUntil) == "" {
		graceUntil = now.UTC().Add(license.PaymentGraceDuration).Format(time.RFC3339)
	}
	if vu, vuErr := time.Parse(time.RFC3339, validUntil); vuErr == nil {
		maxGrace := vu.UTC().Add(96 * time.Hour)
		if gu, guErr := time.Parse(time.RFC3339, graceUntil); guErr == nil && gu.After(maxGrace) {
			graceUntil = maxGrace.Format(time.RFC3339)
		}
	}
	shouldSend := strings.TrimSpace(emailSentAt) == ""
	if shouldSend {
		emailSentAt = nowStr
	}
	effUpdURL := firstNonEmpty(updateURL, curUpd)

	seats := 1
	if orgID != "" {
		var seatLimit int
		if sErr := tx.QueryRowContext(ctx, `SELECT seat_limit FROM organizations WHERE id = ?`, orgID).Scan(&seatLimit); sErr == nil && seatLimit > 0 {
			seats = seatLimit
		}
	}
	if seats <= 1 {
		var entSeats int
		if sErr := tx.QueryRowContext(ctx, `SELECT seats FROM account_entitlements WHERE paddle_sub_id = ? LIMIT 1`, subID).Scan(&entSeats); sErr == nil && entSeats > 0 {
			seats = entSeats
		}
	}

	var signedNplic string
	if signFn != nil {
		if nplic, sErr := signFn(tier, validUntil, graceUntil, userID, orgID, paidMonths, seats); sErr == nil && nplic != "" {
			signedNplic = nplic
		}
	}

	if signedNplic != "" {
		_, err = tx.ExecContext(ctx,
			`UPDATE subscriptions SET status = 'past_due', grace_until = ?, grace_email_sent_at = ?, management_update_url = ?, last_signed_nplic = ?, updated_at = ? WHERE paddle_sub_id = ?`,
			graceUntil, emailSentAt, effUpdURL, signedNplic, nowStr, subID,
		)
	} else {
		_, err = tx.ExecContext(ctx,
			`UPDATE subscriptions SET status = 'past_due', grace_until = ?, grace_email_sent_at = ?, management_update_url = ?, updated_at = ? WHERE paddle_sub_id = ?`,
			graceUntil, emailSentAt, effUpdURL, nowStr, subID,
		)
	}
	if err != nil {
		return nil, err
	}
	_, _ = tx.ExecContext(ctx,
		`UPDATE account_entitlements SET status = 'past_due', grace_until = ?, grace_email_sent_at = ?, updated_at = ? WHERE paddle_sub_id = ?`,
		graceUntil, emailSentAt, nowStr, subID,
	)

	var userEmail string
	if userID != "" {
		_ = tx.QueryRowContext(ctx, `SELECT COALESCE(email,'') FROM users WHERE id = ?`, userID).Scan(&userEmail)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &PaymentFailureOutcome{
		Found:            true,
		ShouldSendEmail:  shouldSend,
		UserEmail:        userEmail,
		GraceUntil:       graceUntil,
		UpdatePaymentURL: effUpdURL,
	}, nil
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
