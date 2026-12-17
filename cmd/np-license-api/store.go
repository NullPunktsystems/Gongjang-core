package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound         = errors.New("record not found")
	ErrLicenseRevoked   = errors.New("license revoked")
	ErrRecoveryMismatch = errors.New("recovery verification mismatch")
)

const claimTTL = 24 * time.Hour

// Subscription mirrors a row in the subscriptions SQLite table.
type Subscription struct {
	PaddleSubID, PaddleCustomerID, TokenSHA256, TokenSuffix string
	Tier, BillingInterval, PerpetualUnlockedAt, Status      string
	ValidUntil, LastSignedNplic, LastTxnID                  string
	LastPurchaseDate, Currency                              string
	ManagementUpdateURL, ManagementCancelURL, UpdatedAt     string
	PaidMonthsTotal                                         int
	LastAmountCents                                         int64
}

// PerpetualMaxBuildDate returns &ValidUntil when paid_months_total >= 12, else nil.
func (s *Subscription) PerpetualMaxBuildDate() *string {
	if s == nil || s.PaidMonthsTotal < 12 || s.ValidUntil == "" {
		return nil
	}
	v := s.ValidUntil
	return &v
}

// Store wraps the pure-Go modernc SQLite WAL database.
type Store struct {
	db *sql.DB
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS subscriptions (
	paddle_sub_id TEXT PRIMARY KEY, paddle_customer_id TEXT,
	token_sha256 TEXT UNIQUE NOT NULL, token_suffix TEXT NOT NULL,
	tier TEXT NOT NULL, billing_interval TEXT NOT NULL,
	paid_months_total INTEGER NOT NULL DEFAULT 0, perpetual_unlocked_at TEXT,
	status TEXT NOT NULL, valid_until TEXT NOT NULL, last_signed_nplic TEXT NOT NULL,
	last_txn_id TEXT, last_purchase_date TEXT, last_amount_cents INTEGER, currency TEXT,
	management_update_url TEXT, management_cancel_url TEXT, updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_subscriptions_last_txn_id ON subscriptions(last_txn_id);
CREATE TABLE IF NOT EXISTS processed_webhooks (
	event_id TEXT PRIMARY KEY, txn_id TEXT UNIQUE, processed_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS checkout_claims (
	txn_id TEXT PRIMARY KEY, plaintext_token_once TEXT NOT NULL,
	signed_nplic TEXT NOT NULL, claimed_at TEXT, expires_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_checkout_claims_expires_at ON checkout_claims(expires_at);`

const selectSubCols = `paddle_sub_id, paddle_customer_id, token_sha256, token_suffix,
	tier, billing_interval, paid_months_total, perpetual_unlocked_at,
	status, valid_until, last_signed_nplic, last_txn_id,
	last_purchase_date, last_amount_cents, currency,
	management_update_url, management_cancel_url, updated_at`

// OpenStore opens or creates the SQLite database with WAL mode, foreign keys, and 5s busy timeout.
func OpenStore(dsn string) (*Store, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("empty sqlite dsn")
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", dsn, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	for _, p := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
	} {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("exec %s: %w", p, err)
		}
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init sqlite schema: %w", err)
	}
	if err := initAccountSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

type CompletedTxnInput struct {
	EventID, TxnID, PaddleSubID, PaddleCustomerID string
	UserID, OrgID, AppID                          string
	EnterpriseSeats                               int
	Tier, BillingInterval, PurchaseDate, Currency string
	ManagementUpdateURL, ManagementCancelURL      string
	AmountCents                                   int64
	Now                                           time.Time
}

type CompletedTxnOutcome struct {
	Duplicate, MintedNewToken                      bool
	PaddleSubID, BillingInterval, ValidUntil       string
	PrevMonths, NewMonths                          int
	PerpetualMaxBuildDate                          *string
}

// ProcessCompletedTransaction atomically enforces webhook idempotency, increments
// cumulative paid_months_total, signs a fresh .nplic, and records a 24h checkout claim.
func (s *Store) ProcessCompletedTransaction(
	ctx context.Context,
	in CompletedTxnInput,
	signFn func(validUntil string, perpetualMaxBuild *string, resolvedOrgID string) (string, error),
) (*CompletedTxnOutcome, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin completed txn: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM processed_webhooks WHERE event_id = ? OR (txn_id IS NOT NULL AND txn_id = ?) LIMIT 1`, in.EventID, in.TxnID).Scan(&exists)
	if err == nil {
		return &CompletedTxnOutcome{Duplicate: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("check webhook idempotency: %w", err)
	}

	nowStr := in.Now.UTC().Format(time.RFC3339)
	txnKey := sql.NullString{String: in.TxnID, Valid: in.TxnID != ""}
	if _, err := tx.ExecContext(ctx, `INSERT INTO processed_webhooks (event_id, txn_id, processed_at) VALUES (?, ?, ?)`, in.EventID, txnKey, nowStr); err != nil {
		return nil, fmt.Errorf("insert processed_webhooks: %w", err)
	}

	interval, monthsDelta, validDays := "month", 1, 35
	if in.BillingInterval == "year" {
		interval, monthsDelta, validDays = "year", 12, 370
	}

	var prevMonths int
	var existingPerpAt, existingCust, existingUpd, existingCan sql.NullString
	isExisting := false
	err = tx.QueryRowContext(ctx,
		`SELECT paid_months_total, perpetual_unlocked_at, paddle_customer_id, management_update_url, management_cancel_url FROM subscriptions WHERE paddle_sub_id = ?`,
		in.PaddleSubID,
	).Scan(&prevMonths, &existingPerpAt, &existingCust, &existingUpd, &existingCan)
	if err == nil {
		isExisting = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("load existing subscription: %w", err)
	}

	newMonths := prevMonths + monthsDelta
	validUntil := in.Now.UTC().Add(time.Duration(validDays) * 24 * time.Hour).Format(time.RFC3339)

	var perpUnlockedAt sql.NullString
	var perpMaxBuild *string
	if newMonths >= 12 {
		if existingPerpAt.Valid && existingPerpAt.String != "" {
			perpUnlockedAt = existingPerpAt
		} else {
			perpUnlockedAt = sql.NullString{String: nowStr, Valid: true}
		}
		vCopy := validUntil
		perpMaxBuild = &vCopy
	}

	resolvedOrgID := strings.TrimSpace(in.OrgID)
	if in.Tier == "enterprise" || in.EnterpriseSeats > 0 {
		var orgErr error
		resolvedOrgID, orgErr = upsertEnterpriseOrgTx(ctx, tx, resolvedOrgID, strings.TrimSpace(in.UserID), in.PaddleSubID, validUntil, "active", in.EnterpriseSeats, in.Now)
		if orgErr != nil {
			return nil, fmt.Errorf("upsert enterprise org: %w", orgErr)
		}
	}

	var signedNplic string
	if in.Tier != "enterprise" {
		signedNplic, err = signFn(validUntil, perpMaxBuild, resolvedOrgID)
		if err != nil {
			return nil, fmt.Errorf("sign license: %w", err)
		}
	}

	custID := firstNonEmpty(in.PaddleCustomerID, existingCust.String)
	updURL := firstNonEmpty(in.ManagementUpdateURL, existingUpd.String)
	cancURL := firstNonEmpty(in.ManagementCancelURL, existingCan.String)

	userNull := sql.NullString{String: strings.TrimSpace(in.UserID), Valid: strings.TrimSpace(in.UserID) != ""}
	orgNull := sql.NullString{String: resolvedOrgID, Valid: resolvedOrgID != ""}

	if !isExisting {
		plaintextToken, tokenSHA, tokenSuffix, err := GenerateMullvadToken()
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO subscriptions (
				paddle_sub_id, paddle_customer_id, token_sha256, token_suffix, tier, billing_interval,
				paid_months_total, perpetual_unlocked_at, status, valid_until, last_signed_nplic,
				last_txn_id, last_purchase_date, last_amount_cents, currency,
				management_update_url, management_cancel_url, updated_at, user_id, org_id
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			in.PaddleSubID, custID, tokenSHA, tokenSuffix, in.Tier, interval,
			newMonths, perpUnlockedAt, validUntil, signedNplic,
			in.TxnID, in.PurchaseDate, in.AmountCents, in.Currency, updURL, cancURL, nowStr, userNull, orgNull,
		); err != nil {
			return nil, fmt.Errorf("insert subscription: %w", err)
		}
		if in.Tier != "enterprise" {
			expiresAt := in.Now.UTC().Add(claimTTL).Format(time.RFC3339)
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO checkout_claims (txn_id, plaintext_token_once, signed_nplic, claimed_at, expires_at) VALUES (?, ?, ?, NULL, ?)`,
				in.TxnID, plaintextToken, signedNplic, expiresAt,
			); err != nil {
				return nil, fmt.Errorf("insert checkout_claims: %w", err)
			}
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`UPDATE subscriptions SET
				paddle_customer_id = ?, tier = ?, billing_interval = ?, paid_months_total = ?,
				perpetual_unlocked_at = ?, status = 'active', grace_until = '', grace_email_sent_at = '',
				valid_until = ?, last_signed_nplic = ?,
				last_txn_id = ?, last_purchase_date = ?, last_amount_cents = ?, currency = ?,
				management_update_url = ?, management_cancel_url = ?, updated_at = ?,
				user_id = COALESCE(?, user_id), org_id = COALESCE(?, org_id)
			 WHERE paddle_sub_id = ?`,
			custID, in.Tier, interval, newMonths, perpUnlockedAt, validUntil, signedNplic,
			in.TxnID, in.PurchaseDate, in.AmountCents, in.Currency, updURL, cancURL, nowStr, userNull, orgNull, in.PaddleSubID,
		); err != nil {
			return nil, fmt.Errorf("update subscription: %w", err)
		}
	}

	if strings.TrimSpace(in.UserID) != "" && in.Tier != "enterprise" {
		appID := strings.TrimSpace(in.AppID)
		if appID == "" {
			appID = "bundle:standard"
		}
		seats := max(1, in.EnterpriseSeats)
		if err := upsertAccountEntitlementTx(ctx, tx, UserEntitlement{
			AppID:                 appID,
			Tier:                  in.Tier,
			Status:                "active",
			ValidUntil:            validUntil,
			PaidMonthsTotal:       newMonths,
			BillingInterval:       interval,
			PerpetualMaxBuildDate: perpMaxBuild,
			ServerEnabled:         in.Tier == "enterprise",
			Seats:                 seats,
			AccountID:             strings.TrimSpace(in.UserID),
			OrgID:                 resolvedOrgID,
		}, in.PaddleSubID, in.Now); err != nil {
			return nil, fmt.Errorf("upsert account_entitlements: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit completed txn: %w", err)
	}
	return &CompletedTxnOutcome{
		PaddleSubID: in.PaddleSubID, PrevMonths: prevMonths, NewMonths: newMonths,
		BillingInterval: interval, ValidUntil: validUntil, PerpetualMaxBuildDate: perpMaxBuild, MintedNewToken: !isExisting,
	}, nil
}

type AdjustmentInput struct {
	EventID           string
	AdjustmentID      string
	TxnID             string
	PaddleSubID       string
	ApprovedRevocable bool
	Now               time.Time
}

type AdjustmentOutcome struct {
	Duplicate bool
	Ignored   bool
	Found     bool
	NewMonths int
}

// ProcessApprovedAdjustment revokes a refunded/chargebacked subscription,
// decrements wrongly credited months (clamped >= 0), and clears perpetual if < 12.
func (s *Store) ProcessApprovedAdjustment(ctx context.Context, in AdjustmentInput) (*AdjustmentOutcome, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin adjustment tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var dedupKey sql.NullString
	if in.ApprovedRevocable && in.AdjustmentID != "" {
		dedupKey = sql.NullString{String: "adj:" + in.AdjustmentID, Valid: true}
	}
	var exists int
	if dedupKey.Valid {
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM processed_webhooks WHERE event_id = ? OR txn_id = ? LIMIT 1`, in.EventID, dedupKey.String).Scan(&exists)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM processed_webhooks WHERE event_id = ? LIMIT 1`, in.EventID).Scan(&exists)
	}
	if err == nil {
		return &AdjustmentOutcome{Duplicate: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("check adjustment idempotency: %w", err)
	}

	nowStr := in.Now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `INSERT INTO processed_webhooks (event_id, txn_id, processed_at) VALUES (?, ?, ?)`, in.EventID, dedupKey, nowStr); err != nil {
		return nil, fmt.Errorf("record adjustment webhook: %w", err)
	}
	if !in.ApprovedRevocable {
		return &AdjustmentOutcome{Ignored: true}, tx.Commit()
	}

	var subID, interval string
	var paidMonths int
	var perpAt, lastTxnID sql.NullString
	found := false

	lookup := func(col, val string) error {
		if val == "" || found {
			return nil
		}
		q := `SELECT paddle_sub_id, billing_interval, paid_months_total, perpetual_unlocked_at, last_txn_id FROM subscriptions WHERE ` + col + ` = ?`
		qErr := tx.QueryRowContext(ctx, q, val).Scan(&subID, &interval, &paidMonths, &perpAt, &lastTxnID)
		if qErr == nil {
			found = true
			return nil
		}
		if errors.Is(qErr, sql.ErrNoRows) {
			return nil
		}
		return qErr
	}
	if err := lookup("paddle_sub_id", in.PaddleSubID); err != nil {
		return nil, err
	}
	if err := lookup("last_txn_id", in.TxnID); err != nil {
		return nil, err
	}
	if in.TxnID != "" {
		_, _ = tx.ExecContext(ctx, `DELETE FROM checkout_claims WHERE txn_id = ?`, in.TxnID)
	}
	if !found {
		return &AdjustmentOutcome{Found: false}, tx.Commit()
	}

	dec := 1
	if interval == "year" {
		dec = 12
	}
	newMonths := max(0, paidMonths-dec)
	if newMonths < 12 {
		perpAt = sql.NullString{}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE subscriptions SET status = 'revoked', paid_months_total = ?, perpetual_unlocked_at = ?, updated_at = ? WHERE paddle_sub_id = ?`,
		newMonths, perpAt, nowStr, subID,
	); err != nil {
		return nil, fmt.Errorf("revoke subscription: %w", err)
	}
	if newMonths < 12 {
		if _, err := tx.ExecContext(ctx,
			`UPDATE account_entitlements SET status = 'revoked', paid_months_total = ?, perpetual_max_build_date = NULL, grace_until = '', updated_at = ? WHERE paddle_sub_id = ?`,
			newMonths, nowStr, subID,
		); err != nil {
			return nil, fmt.Errorf("revoke account_entitlements: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`UPDATE account_entitlements SET status = 'revoked', paid_months_total = ?, grace_until = '', updated_at = ? WHERE paddle_sub_id = ?`,
			newMonths, nowStr, subID,
		); err != nil {
			return nil, fmt.Errorf("revoke account_entitlements: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE organizations SET status = 'revoked', updated_at = ? WHERE paddle_sub_id = ?`,
		nowStr, subID,
	); err != nil {
		return nil, fmt.Errorf("revoke organization: %w", err)
	}
	if lastTxnID.Valid && lastTxnID.String != "" {
		_, _ = tx.ExecContext(ctx, `DELETE FROM checkout_claims WHERE txn_id = ?`, lastTxnID.String)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit adjustment: %w", err)
	}
	return &AdjustmentOutcome{Found: true, NewMonths: newMonths}, nil
}

// RecordSubscriptionUpdate syncs subscription status/URLs (and enterprise org seat_limit/status) without resetting paid_months_total.
func (s *Store) RecordSubscriptionUpdate(ctx context.Context, eventID, paddleSubID, status, updateURL, cancelURL string, seatLimit int, now time.Time) error {
	if paddleSubID == "" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if tx.QueryRowContext(ctx, `SELECT 1 FROM processed_webhooks WHERE event_id = ?`, eventID).Scan(&exists) == nil {
		return nil
	}
	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `INSERT INTO processed_webhooks (event_id, txn_id, processed_at) VALUES (?, NULL, ?)`, eventID, nowStr); err != nil {
		return err
	}
	updateOrgStatus := func(orgStatus string) error {
		if orgStatus == "" || orgStatus == "revoked" {
			return nil
		}
		if seatLimit >= 4 {
			_, err := tx.ExecContext(ctx, `UPDATE organizations SET status = ?, seat_limit = ?, updated_at = ? WHERE paddle_sub_id = ? AND status != 'revoked'`, orgStatus, seatLimit, nowStr, paddleSubID)
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE organizations SET status = ?, updated_at = ? WHERE paddle_sub_id = ? AND status != 'revoked'`, orgStatus, nowStr, paddleSubID)
		return err
	}
	var curStatus string
	var curUpd, curCanc sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT status, management_update_url, management_cancel_url FROM subscriptions WHERE paddle_sub_id = ?`, paddleSubID).Scan(&curStatus, &curUpd, &curCanc)
	if errors.Is(err, sql.ErrNoRows) {
		if err := updateOrgStatus(status); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	if curStatus != "revoked" && status != "" {
		curStatus = status
		if err := updateOrgStatus(curStatus); err != nil {
			return err
		}
	}
	if curStatus == "active" {
		if _, err := tx.ExecContext(ctx,
			`UPDATE subscriptions SET status = ?, grace_until = '', grace_email_sent_at = '', management_update_url = ?, management_cancel_url = ?, updated_at = ? WHERE paddle_sub_id = ?`,
			curStatus, firstNonEmpty(updateURL, curUpd.String), firstNonEmpty(cancelURL, curCanc.String), nowStr, paddleSubID,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE account_entitlements SET status = 'active', grace_until = '', grace_email_sent_at = '', updated_at = ? WHERE paddle_sub_id = ? AND status != 'revoked'`, nowStr, paddleSubID); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`UPDATE subscriptions SET status = ?, management_update_url = ?, management_cancel_url = ?, updated_at = ? WHERE paddle_sub_id = ?`,
			curStatus, firstNonEmpty(updateURL, curUpd.String), firstNonEmpty(cancelURL, curCanc.String), nowStr, paddleSubID,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type ClaimResult struct {
	Token, LicenseNplic, Tier, Status, ValidUntil string
	AlreadyClaimed                                bool
	PaidMonthsTotal                               int
	PerpetualMaxBuildDate                         *string
}

// ClaimCheckout atomically returns and permanently wipes plaintext_token_once for txnID.
func (s *Store) ClaimCheckout(ctx context.Context, txnID string, confirm bool, now time.Time) (*ClaimResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin claim tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	nowUTC := now.UTC()
	nowStr := nowUTC.Format(time.RFC3339)
	_, _ = tx.ExecContext(ctx, `DELETE FROM checkout_claims WHERE expires_at <= ?`, nowStr)

	var tokenOnce, signedNplic, expiresAt string
	var claimedAt sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT plaintext_token_once, signed_nplic, claimed_at, expires_at FROM checkout_claims WHERE txn_id = ?`, txnID).
		Scan(&tokenOnce, &signedNplic, &claimedAt, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query checkout_claims: %w", err)
	}
	if expTime, pErr := time.Parse(time.RFC3339, expiresAt); pErr == nil && !nowUTC.Before(expTime) {
		_, _ = tx.ExecContext(ctx, `DELETE FROM checkout_claims WHERE txn_id = ?`, txnID)
		_ = tx.Commit()
		return nil, ErrNotFound
	}

	alreadyClaimed := tokenOnce == "" || (claimedAt.Valid && claimedAt.String != "")
	returnedToken := ""
	if !alreadyClaimed {
		returnedToken = tokenOnce
		if _, err := tx.ExecContext(ctx, `UPDATE checkout_claims SET plaintext_token_once = '', claimed_at = ? WHERE txn_id = ?`, nowStr, txnID); err != nil {
			return nil, fmt.Errorf("wipe plaintext_token_once: %w", err)
		}
	} else if confirm {
		_, _ = tx.ExecContext(ctx, `UPDATE checkout_claims SET plaintext_token_once = '' WHERE txn_id = ?`, txnID)
	}

	res := &ClaimResult{Token: returnedToken, AlreadyClaimed: alreadyClaimed, LicenseNplic: signedNplic, Tier: "pro", Status: "active"}
	var paidMonths int
	var tier, status, validUntil string
	if tx.QueryRowContext(ctx, `SELECT paid_months_total, tier, status, valid_until FROM subscriptions WHERE last_txn_id = ? LIMIT 1`, txnID).
		Scan(&paidMonths, &tier, &status, &validUntil) == nil {
		res.PaidMonthsTotal, res.Tier, res.Status, res.ValidUntil = paidMonths, tier, status, validUntil
		if paidMonths >= 12 && validUntil != "" {
			v := validUntil
			res.PerpetualMaxBuildDate = &v
		}
	} else {
		populateClaimDatesFromNplic(signedNplic, res)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit claim tx: %w", err)
	}
	return res, nil
}

func populateClaimDatesFromNplic(rawNplic string, out *ClaimResult) {
	var env struct {
		PayloadB64 string `json:"payload_b64"`
	}
	if json.Unmarshal([]byte(rawNplic), &env) != nil || env.PayloadB64 == "" {
		return
	}
	dec, err := base64.RawURLEncoding.DecodeString(env.PayloadB64)
	if err != nil {
		return
	}
	var p struct {
		Tier                  string  `json:"tier"`
		ValidUntil            string  `json:"valid_until"`
		PerpetualMaxBuildDate *string `json:"perpetual_max_build_date"`
	}
	if json.Unmarshal(dec, &p) == nil {
		if p.Tier != "" {
			out.Tier = p.Tier
		}
		out.ValidUntil = p.ValidUntil
		out.PerpetualMaxBuildDate = p.PerpetualMaxBuildDate
	}
}

type rowScanner interface{ Scan(dest ...any) error }

func scanSubRow(rs rowScanner) (*Subscription, error) {
	var sub Subscription
	var custID, perpAt, lastTxn, lastDate, curr, updURL, cancURL sql.NullString
	var lastAmount sql.NullInt64
	err := rs.Scan(
		&sub.PaddleSubID, &custID, &sub.TokenSHA256, &sub.TokenSuffix,
		&sub.Tier, &sub.BillingInterval, &sub.PaidMonthsTotal, &perpAt,
		&sub.Status, &sub.ValidUntil, &sub.LastSignedNplic, &lastTxn,
		&lastDate, &lastAmount, &curr, &updURL, &cancURL, &sub.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan subscription: %w", err)
	}
	sub.PaddleCustomerID, sub.PerpetualUnlockedAt = custID.String, perpAt.String
	sub.LastTxnID, sub.LastPurchaseDate = lastTxn.String, lastDate.String
	sub.LastAmountCents, sub.Currency = lastAmount.Int64, curr.String
	sub.ManagementUpdateURL, sub.ManagementCancelURL = updURL.String, cancURL.String
	return &sub, nil
}

// GetSubscriptionByTokenHash looks up a subscription by its SHA-256 token digest.
func (s *Store) GetSubscriptionByTokenHash(ctx context.Context, tokenSHA256 string) (*Subscription, error) {
	return scanSubRow(s.db.QueryRowContext(ctx, `SELECT `+selectSubCols+` FROM subscriptions WHERE token_sha256 = ?`, tokenSHA256))
}

type RecoverOutcome struct {
	PlaintextToken string
	TokenSuffix    string
	SignedNplic    string
	Sub            Subscription
}

// RecoverToken matches exact (txn_id, purchase_date, amount_cents) on a non-revoked
// subscription and rotates token_sha256 to a brand-new token.
func (s *Store) RecoverToken(
	ctx context.Context,
	txnID, purchaseDate string,
	amountCents int64,
	now time.Time,
	signFn func(sub *Subscription) (string, error),
) (*RecoverOutcome, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin recover tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	sub, err := scanSubRow(tx.QueryRowContext(ctx,
		`SELECT `+selectSubCols+` FROM subscriptions WHERE last_txn_id = ? AND last_purchase_date = ? AND last_amount_cents = ?`,
		txnID, purchaseDate, amountCents,
	))
	if errors.Is(err, ErrNotFound) {
		return nil, ErrRecoveryMismatch
	}
	if err != nil {
		return nil, err
	}
	if sub.Status == "revoked" {
		return nil, ErrRecoveryMismatch
	}
	if sub.Tier == "enterprise" {
		return nil, ErrForbidden
	}

	newPlaintext, newSHA, newSuffix, err := GenerateMullvadToken()
	if err != nil {
		return nil, err
	}
	signedNplic := sub.LastSignedNplic
	if signFn != nil {
		fresh, err := signFn(sub)
		if err != nil {
			return nil, fmt.Errorf("re-sign license on recovery: %w", err)
		}
		if fresh != "" {
			signedNplic = fresh
		}
	}

	nowStr := now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`UPDATE subscriptions SET token_sha256 = ?, token_suffix = ?, last_signed_nplic = ?, updated_at = ? WHERE paddle_sub_id = ?`,
		newSHA, newSuffix, signedNplic, nowStr, sub.PaddleSubID,
	); err != nil {
		return nil, fmt.Errorf("rotate token_sha256: %w", err)
	}
	_, _ = tx.ExecContext(ctx, `DELETE FROM checkout_claims WHERE txn_id = ?`, txnID)
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit recover tx: %w", err)
	}

	sub.TokenSHA256, sub.TokenSuffix, sub.LastSignedNplic, sub.UpdatedAt = newSHA, newSuffix, signedNplic, nowStr
	return &RecoverOutcome{PlaintextToken: newPlaintext, TokenSuffix: newSuffix, SignedNplic: signedNplic, Sub: *sub}, nil
}

// PurgeExpiredClaims deletes expired rows from checkout_claims.
func (s *Store) PurgeExpiredClaims(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM checkout_claims WHERE expires_at <= ?`, now.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
