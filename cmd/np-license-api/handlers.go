package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

const (
	maxWebhookBodyBytes = 1 << 20 // 1 MiB
	maxAPIBodyBytes     = 64 << 10 // 64 KiB
)

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	// Account auth & OAuth / magic link routes
	s.mux.HandleFunc("GET /api/v1/auth/github/start", s.handleGitHubStart)
	s.mux.HandleFunc("GET /api/v1/auth/github/callback", s.handleGitHubCallback)
	s.mux.HandleFunc("GET /api/v1/auth/google/start", s.handleGoogleStart)
	s.mux.HandleFunc("GET /api/v1/auth/google/callback", s.handleGoogleCallback)
	s.mux.HandleFunc("POST /api/v1/auth/magic-link/request", s.handleMagicLinkRequest)
	s.mux.HandleFunc("GET /api/v1/auth/magic-link/verify", s.handleMagicLinkVerify)
	s.mux.HandleFunc("POST /api/v1/auth/handle-login", s.handleHandleLogin)
	s.mux.HandleFunc("POST /api/v1/auth/setup/inspect", s.handleSetupInspect)
	s.mux.HandleFunc("POST /api/v1/auth/setup/activate", s.handleSetupActivate)
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	// Security: WebAuthn passkeys, TOTP, and recovery codes
	s.mux.HandleFunc("GET /api/v1/auth/security", s.handleGetSecurity)
	s.mux.HandleFunc("POST /api/v1/auth/passkey/register/begin", s.handlePasskeyRegisterBegin)
	s.mux.HandleFunc("POST /api/v1/auth/passkey/register/finish", s.handlePasskeyRegisterFinish)
	s.mux.HandleFunc("DELETE /api/v1/auth/passkey/{id}", s.handleDeletePasskey)
	s.mux.HandleFunc("POST /api/v1/auth/passkey/login/begin", s.handlePasskeyLoginBegin)
	s.mux.HandleFunc("POST /api/v1/auth/passkey/login/finish", s.handlePasskeyLoginFinish)
	s.mux.HandleFunc("POST /api/v1/auth/totp/setup", s.handleTOTPSetup)
	s.mux.HandleFunc("POST /api/v1/auth/totp/confirm", s.handleTOTPConfirm)
	s.mux.HandleFunc("POST /api/v1/auth/totp/verify", s.handleTOTPVerify)
	s.mux.HandleFunc("DELETE /api/v1/auth/totp", s.handleDeleteTOTP)
	s.mux.HandleFunc("POST /api/v1/auth/recovery/regenerate", s.handleRecoveryRegenerate)
	s.mux.HandleFunc("POST /api/v1/auth/recovery/verify", s.handleRecoveryVerify)
	// Account portal, trials, student verification, and Enterprise seats
	s.mux.HandleFunc("GET /api/v1/me", s.handleGetMe)
	s.mux.HandleFunc("DELETE /api/v1/me", s.handleDeleteMe)
	s.mux.HandleFunc("POST /api/v1/trial/start", s.handleStartTrial)
	s.mux.HandleFunc("POST /api/v1/student/verify/request", s.handleStudentVerifyRequest)
	s.mux.HandleFunc("GET /api/v1/student/verify/confirm", s.handleStudentVerifyConfirm)
	s.mux.HandleFunc("POST /api/v1/org/settings", s.handleUpdateOrgSettings)
	s.mux.HandleFunc("GET /api/v1/org/seats", s.handleListOrgSeats)
	s.mux.HandleFunc("POST /api/v1/org/seats", s.handleAddOrgSeat)
	s.mux.HandleFunc("DELETE /api/v1/org/seats", s.handleDeleteOrgSeat)
	s.mux.HandleFunc("DELETE /api/v1/org/seats/{id}", s.handleDeleteOrgSeat)
	s.mux.HandleFunc("POST /api/v1/org/managed-seats", s.handleCreateManagedSeats)
	s.mux.HandleFunc("POST /api/v1/org/seats/approve-all", s.handleApproveAllOrgSeats)
	s.mux.HandleFunc("POST /api/v1/org/seats/{id}/approve", s.handleApproveOrgSeat)
	s.mux.HandleFunc("POST /api/v1/org/seats/{id}/reset-access", s.handleResetOrgSeatAccess)
	// Desktop PKCE loopback auth & refresh
	s.mux.HandleFunc("POST /api/v1/desktop/authorize", s.handleDesktopAuthorize)
	s.mux.HandleFunc("POST /api/v1/desktop/exchange", s.handleDesktopExchange)
	s.mux.HandleFunc("POST /api/v1/desktop/refresh", s.handleDesktopRefresh)
	// Gift acknowledgement & Admin RBAC endpoints (fail-closed via NP_ADMIN_EMAILS)
	s.mux.HandleFunc("POST /api/v1/gifts/{id}/ack", s.handleAckGift)
	s.mux.HandleFunc("GET /api/v1/admin/users", s.handleAdminListUsers)
	s.mux.HandleFunc("POST /api/v1/admin/users/{id}/gift", s.handleAdminGrantGift)
	s.mux.HandleFunc("DELETE /api/v1/admin/users/{id}/entitlement", s.handleAdminRevokeEntitlement)
	s.mux.HandleFunc("GET /api/v1/admin/audit", s.handleAdminAuditLog)
	// Legacy & Paddle Billing webhook routes (preserved for backwards compatibility)
	s.mux.HandleFunc("POST /webhook/paddle", s.handlePaddleWebhook)
	s.mux.HandleFunc("POST /api/v1/checkout/claim", s.handleCheckoutClaim)
	s.mux.HandleFunc("POST /api/v1/license/refresh", s.handleLicenseRefresh)
	s.mux.HandleFunc("POST /api/v1/token/recover", s.handleTokenRecover)
	s.registerWave5EnterpriseRoutes()
}

func (s *Server) corsAndSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Cache-Control", "no-store")
		h.Add("Vary", "Origin")

		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" && origin != "*" && s.isAllowedOrigin(origin) {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept")
			h.Set("Access-Control-Max-Age", "86400")
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) isAllowedOrigin(origin string) bool {
	if origin == "" || origin == "*" {
		return false
	}
	if _, ok := s.allowedOrigins[origin]; ok {
		return true
	}
	if !s.allowLocalhost {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// checkCSRF enforces Origin / Sec-Fetch-Site and JSON Content-Type validation
// on cookie-authenticated state-changing (POST/DELETE) endpoints.
func (s *Server) checkCSRF(w http.ResponseWriter, r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		if !s.isAllowedOrigin(origin) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "csrf_origin_rejected"})
			return false
		}
	} else if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "csrf_fetch_site_rejected"})
		return false
	}
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if (r.ContentLength != 0 || ct != "") && !strings.HasPrefix(ct, "application/json") {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "json_content_type_required"})
			return false
		}
	}
	return true
}

func (s *Server) signOnlineProLicense(now time.Time, validUntil string, perpetualMaxBuild *string) (string, error) {
	licID, err := GenerateLicenseID()
	if err != nil {
		return "", err
	}
	raw, err := license.Sign(s.cfg.SigningKey, s.cfg.SigningKID, license.Payload{
		LicenseID:             licID,
		Tier:                  license.TierPro,
		Seats:                 1,
		IssuedAt:              now.UTC().Format(time.RFC3339),
		ValidUntil:            validUntil,
		PerpetualMaxBuildDate: perpetualMaxBuild,
		ServerEnabled:         false,
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":          "ok",
		"service":         "np-license-api",
		"build_timestamp": license.BuildTimestamp,
	})
}

func (s *Server) handlePaddleWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request_body"})
		return
	}

	now := s.now()
	if err := VerifyPaddleSignature(r.Header.Get("Paddle-Signature"), rawBody, s.cfg.PaddleWebhookSecret, now); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_paddle_signature"})
		return
	}

	var env PaddleWebhookEnvelope
	if err := json.Unmarshal(rawBody, &env); err != nil || strings.TrimSpace(env.EventID) == "" || strings.TrimSpace(env.EventType) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "malformed_webhook_envelope"})
		return
	}

	switch strings.TrimSpace(env.EventType) {
	case "transaction.completed", "transaction.paid":
		s.handlePaddleTransactionCompleted(w, r, env, now)
	case "transaction.payment_failed", "transaction.past_due":
		var txn PaddleTransactionData
		if err := json.Unmarshal(env.Data, &txn); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "malformed_transaction_data"})
			return
		}
		s.handlePaymentFailure(w, r, strings.TrimSpace(env.EventID), strings.TrimSpace(txn.SubscriptionID), strings.TrimSpace(txn.ID), txn.ManagementURLs.UpdatePaymentMethod, now)
	case "transaction.canceled", "transaction.updated":
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored_transaction_state"})
	case "adjustment.updated", "adjustment.created":
		s.handlePaddleAdjustment(w, r, env, now)
	case "subscription.past_due":
		var sub PaddleSubscriptionData
		if err := json.Unmarshal(env.Data, &sub); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "malformed_subscription_data"})
			return
		}
		s.handlePaymentFailure(w, r, strings.TrimSpace(env.EventID), strings.TrimSpace(sub.ID), "", sub.ManagementURLs.UpdatePaymentMethod, now)
	case "subscription.updated", "subscription.canceled", "subscription.paused", "subscription.activated", "subscription.resumed":
		var sub PaddleSubscriptionData
		if err := json.Unmarshal(env.Data, &sub); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "malformed_subscription_data"})
			return
		}
		seatLimit := 0
		for _, it := range sub.Items {
			if strings.TrimSpace(it.Price.ID) == s.cfg.PriceEnterpriseMonthlyID && it.Quantity > 0 {
				seatLimit = it.Quantity
				break
			}
		}
		if err := s.store.RecordSubscriptionUpdate(
			r.Context(),
			strings.TrimSpace(env.EventID),
			strings.TrimSpace(sub.ID),
			strings.ToLower(strings.TrimSpace(sub.Status)),
			sub.ManagementURLs.UpdatePaymentMethod,
			sub.ManagementURLs.Cancel,
			seatLimit,
			now,
		); err != nil {
			s.logger().Error("record subscription update failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "processed"})
	default:
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored_event_type"})
	}
}

func (s *Server) resolveAppIDForTransaction(txn *PaddleTransactionData) string {
	if txn != nil && len(s.cfg.PriceAppIDs) > 0 {
		for _, it := range txn.Items {
			if appID := strings.TrimSpace(s.cfg.PriceAppIDs[strings.TrimSpace(it.Price.ID)]); appID != "" {
				return appID
			}
		}
	}
	return license.BundleStandard
}

func (s *Server) handlePaddleTransactionCompleted(w http.ResponseWriter, r *http.Request, env PaddleWebhookEnvelope, now time.Time) {
	var txn PaddleTransactionData
	if err := json.Unmarshal(env.Data, &txn); err != nil || strings.TrimSpace(txn.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "malformed_transaction_data"})
		return
	}
	// Never mint or credit a license for declined, failed, past_due, or draft transactions.
	if !txn.IsPaidStatus() {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored_unpaid_transaction"})
		return
	}

	annualIDs := append([]string{s.cfg.PriceProAnnualID}, s.cfg.AnnualPriceIDs...)
	interval := txn.ResolveBillingInterval(annualIDs...)
	userID := txn.CustomString("user_id")
	orgID := txn.CustomString("org_id")
	appID := s.resolveAppIDForTransaction(&txn)
	tier := license.TierPro
	seats := 1
	isEnterprise := txn.HasPriceID(s.cfg.PriceEnterpriseMonthlyID)
	if isEnterprise {
		tier = license.TierEnterprise
		seats = max(4, txn.FirstItemQuantity())
	} else {
		orgID = ""
	}

	entSeats := 0
	if isEnterprise {
		entSeats = seats
	}
	outcome, err := s.store.ProcessCompletedTransaction(
		r.Context(),
		CompletedTxnInput{
			EventID:             strings.TrimSpace(env.EventID),
			TxnID:               strings.TrimSpace(txn.ID),
			PaddleSubID:         txn.EffectiveSubscriptionKey(),
			PaddleCustomerID:    strings.TrimSpace(txn.CustomerID),
			UserID:              userID,
			OrgID:               orgID,
			AppID:               appID,
			EnterpriseSeats:     entSeats,
			Tier:                tier,
			BillingInterval:     interval,
			PurchaseDate:        txn.ResolvePurchaseDate(env.OccurredAt, now),
			AmountCents:         txn.ResolveAmountCents(),
			Currency:            txn.ResolveCurrency(),
			ManagementUpdateURL: txn.ManagementURLs.UpdatePaymentMethod,
			ManagementCancelURL: txn.ManagementURLs.Cancel,
			Now:                 now,
		},
		func(validUntil string, perpetualMaxBuild *string, resolvedOrgID string) (string, error) {
			signedValidUntil, signedPerp := capOnlineNplicDates(validUntil, perpetualMaxBuild, interval, false, now)
			if isEnterprise {
				licID, idErr := GenerateLicenseID()
				if idErr != nil {
					return "", idErr
				}
				raw, signErr := license.Sign(s.cfg.SigningKey, s.cfg.SigningKID, license.Payload{
					LicenseID:     licID,
					Tier:          license.TierEnterprise,
					Seats:         seats,
					IssuedAt:      now.UTC().Format(time.RFC3339),
					ValidUntil:    signedValidUntil,
					ServerEnabled: true,
					AccountID:     userID,
					OrgID:         resolvedOrgID,
					Apps:          []string{appID},
				})
				if signErr != nil {
					return "", signErr
				}
				return strings.TrimSpace(string(raw)), nil
			}
			if userID != "" {
				licID, idErr := GenerateLicenseID()
				if idErr != nil {
					return "", idErr
				}
				raw, signErr := license.Sign(s.cfg.SigningKey, s.cfg.SigningKID, license.Payload{
					LicenseID:             licID,
					Tier:                  license.TierPro,
					Seats:                 1,
					IssuedAt:              now.UTC().Format(time.RFC3339),
					ValidUntil:            signedValidUntil,
					PerpetualMaxBuildDate: signedPerp,
					ServerEnabled:         false,
					AccountID:             userID,
					Apps:                  []string{appID},
				})
				if signErr != nil {
					return "", signErr
				}
				return strings.TrimSpace(string(raw)), nil
			}
			return s.signOnlineProLicense(now, signedValidUntil, signedPerp)
		},
	)
	if err != nil {
		s.logger().Error("process completed transaction failed", "txn_id", txn.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	if !outcome.Duplicate && !isEnterprise && s.paddle != nil && !strings.HasPrefix(outcome.PaddleSubID, "txn:") {
		if priceID, milestone, ok := LoyaltyMilestoneTarget(
			outcome.PrevMonths,
			outcome.NewMonths,
			s.cfg.Loyalty18MonthlyPriceID,
		); ok {
			s.dispatchLoyaltyPriceUpdate(outcome.PaddleSubID, priceID, milestone)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "processed",
		"duplicate":         outcome.Duplicate,
		"paid_months_total": outcome.NewMonths,
	})
}

func (s *Server) dispatchLoyaltyPriceUpdate(subID, priceID string, milestone int) {
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ctx, cancel := context.WithTimeout(s.bgCtx, 10*time.Second)
		defer cancel()
		if err := s.paddle.UpdateSubscriptionPrice(ctx, SubscriptionPriceUpdate{
			SubscriptionID: subID,
			PriceID:        priceID,
			Quantity:       1,
			EffectiveFrom:  "next_billing_period",
			MilestoneMonth: milestone,
		}); err != nil {
			s.logger().Warn("paddle loyalty price update failed", "sub_id", subID, "milestone", milestone, "err", err)
		}
	}()
}

func (s *Server) handlePaymentFailure(w http.ResponseWriter, r *http.Request, eventID, paddleSubID, txnID, updateURL string, now time.Time) {
	out, err := s.store.RecordPaymentFailure(r.Context(), eventID, paddleSubID, txnID, updateURL, now, func(tier, validUntil, graceUntil, userID, orgID string, paidMonths, seats int) (string, error) {
		var perp *string
		if tier == license.TierPro && paidMonths >= 12 && validUntil != "" {
			v := validUntil
			perp = &v
		}
		signedValid, signedPerp := capOnlineNplicDates(validUntil, perp, "", false, now)
		licID, idErr := GenerateLicenseID()
		if idErr != nil {
			return "", idErr
		}
		raw, signErr := license.Sign(s.cfg.SigningKey, s.cfg.SigningKID, license.Payload{
			LicenseID:             licID,
			Tier:                  tier,
			Seats:                 max(1, seats),
			IssuedAt:              now.UTC().Format(time.RFC3339),
			ValidUntil:            signedValid,
			PerpetualMaxBuildDate: signedPerp,
			ServerEnabled:         tier == license.TierEnterprise,
			AccountID:             userID,
			OrgID:                 orgID,
			Apps:                  []string{license.BundleStandard},
			GraceUntil:            graceUntil,
			PaymentStatus:         "past_due",
		})
		if signErr != nil {
			return "", signErr
		}
		return strings.TrimSpace(string(raw)), nil
	})
	if err != nil {
		s.logger().Error("record payment failure failed", "sub_id", paddleSubID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if !out.Duplicate && out.Found && out.ShouldSendEmail && out.UserEmail != "" && s.mailer != nil {
		link := firstNonEmpty(out.UpdatePaymentURL, strings.TrimRight(s.cfg.PortalBaseURL, "/")+"/account.html")
		if mailErr := sendPaymentGraceEmailWithPortal(r.Context(), s.mailer, out.UserEmail, link, out.GraceUntil, s.cfg.PortalBaseURL); mailErr != nil {
			s.logger().Warn("payment grace email failed", "err", mailErr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "processed",
		"duplicate":  out.Duplicate,
		"grace_mode": out.Found,
	})
}

func (s *Server) handlePaddleAdjustment(w http.ResponseWriter, r *http.Request, env PaddleWebhookEnvelope, now time.Time) {
	var adj PaddleAdjustmentData
	if err := json.Unmarshal(env.Data, &adj); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "malformed_adjustment_data"})
		return
	}
	out, err := s.store.ProcessApprovedAdjustment(r.Context(), AdjustmentInput{
		EventID:           strings.TrimSpace(env.EventID),
		AdjustmentID:      strings.TrimSpace(adj.ID),
		TxnID:             strings.TrimSpace(adj.TransactionID),
		PaddleSubID:       strings.TrimSpace(adj.SubscriptionID),
		ApprovedRevocable: adj.IsApprovedRevocable(),
		Now:               now,
	})
	if err != nil {
		s.logger().Error("process adjustment failed", "adj_id", adj.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "processed",
		"duplicate":         out.Duplicate,
		"ignored":           out.Ignored,
		"revoked":           out.Found,
		"paid_months_total": out.NewMonths,
	})
}

type claimCheckoutRequest struct {
	TxnID   string `json:"txn_id"`
	Confirm bool   `json:"confirm"`
}

type claimCheckoutResponse struct {
	Token                 string  `json:"token,omitempty"`
	AlreadyClaimed        bool    `json:"already_claimed"`
	LicenseNplic          string  `json:"license_nplic"`
	PaidMonthsTotal       int     `json:"paid_months_total"`
	Tier                  string  `json:"tier"`
	Status                string  `json:"status"`
	ValidUntil            string  `json:"valid_until"`
	PerpetualMaxBuildDate *string `json:"perpetual_max_build_date"`
}

func (s *Server) handleCheckoutClaim(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.refreshLimiter) {
		return
	}
	var req claimCheckoutRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	txnID := strings.TrimSpace(req.TxnID)
	if txnID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_txn_id"})
		return
	}

	res, err := s.store.ClaimCheckout(r.Context(), txnID, req.Confirm, s.now())
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "claim_not_found"})
		return
	}
	if err != nil {
		s.logger().Error("claim checkout failed", "txn_id", txnID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, claimCheckoutResponse{
		Token:                 res.Token,
		AlreadyClaimed:        res.AlreadyClaimed,
		LicenseNplic:          res.LicenseNplic,
		PaidMonthsTotal:       res.PaidMonthsTotal,
		Tier:                  res.Tier,
		Status:                res.Status,
		ValidUntil:            res.ValidUntil,
		PerpetualMaxBuildDate: res.PerpetualMaxBuildDate,
	})
}

type managementURLsResponse struct {
	UpdatePaymentMethod string `json:"update_payment_method"`
	Cancel              string `json:"cancel"`
}

type licenseRefreshResponse struct {
	LicenseNplic          string                 `json:"license_nplic"`
	PaidMonthsTotal       int                    `json:"paid_months_total"`
	Tier                  string                 `json:"tier"`
	BillingInterval       string                 `json:"billing_interval"`
	TokenSuffix           string                 `json:"token_suffix"`
	Status                string                 `json:"status"`
	ValidUntil            string                 `json:"valid_until"`
	PerpetualMaxBuildDate *string                `json:"perpetual_max_build_date"`
	PerpetualUnlockedAt   string                 `json:"perpetual_unlocked_at,omitempty"`
	ManagementURLs        managementURLsResponse `json:"management_urls"`
}

func (s *Server) handleLicenseRefresh(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.refreshLimiter) {
		return
	}

	rawToken, ok := extractBearerOrBodyToken(w, r)
	if !ok || !strings.HasPrefix(CanonicalizeToken(rawToken), TokenPrefix) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return
	}

	sub, err := s.store.GetSubscriptionByTokenHash(r.Context(), HashTokenSHA256(rawToken))
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return
	}
	if err != nil {
		s.logger().Error("refresh lookup failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if sub.Status == "revoked" {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error":  "license_revoked",
			"status": "revoked",
		})
		return
	}
	if sub.Tier == license.TierEnterprise {
		writeOrgAdminPortalOnly(w)
		return
	}

	nplicOut := sub.LastSignedNplic
	if sub.Status == "active" {
		now := s.now()
		signedValid, signedPerp := capOnlineNplicDates(sub.ValidUntil, sub.PerpetualMaxBuildDate(), sub.BillingInterval, false, now)
		if sub.LastSignedNplic != "" {
			if pub, ok := s.cfg.SigningKey.Public().(ed25519.PublicKey); ok {
				st := license.VerifyBytes([]byte(sub.LastSignedNplic), license.VerifyOptions{
					Now:       now,
					BuildTime: now,
					Keyring: license.Keyring{
						s.cfg.SigningKID: {KID: s.cfg.SigningKID, PubKey: pub, KeyClass: license.KeyClassOnlinePro},
					},
				})
				if st.Payload != nil {
					pl := *st.Payload
					if pl.Infinite {
						signedValid, signedPerp = capOnlineNplicDates(sub.ValidUntil, sub.PerpetualMaxBuildDate(), sub.BillingInterval, true, now)
					}
					pl.IssuedAt = now.UTC().Format(time.RFC3339)
					pl.ValidUntil = signedValid
					pl.PerpetualMaxBuildDate = signedPerp
					if licID, idErr := GenerateLicenseID(); idErr == nil {
						pl.LicenseID = licID
					}
					if raw, sErr := license.Sign(s.cfg.SigningKey, s.cfg.SigningKID, pl); sErr == nil {
						nplicOut = strings.TrimSpace(string(raw))
					}
				}
			}
		} else if sub.Tier == license.TierPro {
			if raw, sErr := s.signOnlineProLicense(now, signedValid, signedPerp); sErr == nil {
				nplicOut = raw
			}
		}
	}

	writeJSON(w, http.StatusOK, licenseRefreshResponse{
		LicenseNplic:          nplicOut,
		PaidMonthsTotal:       sub.PaidMonthsTotal,
		Tier:                  sub.Tier,
		BillingInterval:       sub.BillingInterval,
		TokenSuffix:           sub.TokenSuffix,
		Status:                sub.Status,
		ValidUntil:            sub.ValidUntil,
		PerpetualMaxBuildDate: sub.PerpetualMaxBuildDate(),
		PerpetualUnlockedAt:   sub.PerpetualUnlockedAt,
		ManagementURLs: managementURLsResponse{
			UpdatePaymentMethod: sub.ManagementUpdateURL,
			Cancel:              sub.ManagementCancelURL,
		},
	})
}

type recoverTokenRequest struct {
	TxnID        string   `json:"txn_id"`
	PurchaseDate string   `json:"purchase_date"`
	AmountCents  *int64   `json:"amount_cents"`
	AmountEUR    *float64 `json:"amount_eur"`
}

type recoverTokenResponse struct {
	Token                 string  `json:"token"`
	TokenSuffix           string  `json:"token_suffix"`
	LicenseNplic          string  `json:"license_nplic"`
	PaidMonthsTotal       int     `json:"paid_months_total"`
	Tier                  string  `json:"tier"`
	Status                string  `json:"status"`
	ValidUntil            string  `json:"valid_until"`
	PerpetualMaxBuildDate *string `json:"perpetual_max_build_date"`
}

func (s *Server) handleTokenRecover(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.recoverLimiter) {
		return
	}
	var req recoverTokenRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	txnID := strings.TrimSpace(req.TxnID)
	purchaseDate := strings.TrimSpace(req.PurchaseDate)
	if txnID == "" || purchaseDate == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_recovery_fields"})
		return
	}
	if _, err := time.Parse("2006-01-02", purchaseDate); err != nil || len(purchaseDate) != 10 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "recovery_verification_failed"})
		return
	}

	var amountCents int64
	switch {
	case req.AmountCents != nil:
		amountCents = *req.AmountCents
	case req.AmountEUR != nil:
		amountCents = int64(math.Round(*req.AmountEUR * 100))
	}
	if amountCents <= 0 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "recovery_verification_failed"})
		return
	}

	now := s.now()
	out, err := s.store.RecoverToken(r.Context(), txnID, purchaseDate, amountCents, now, func(sub *Subscription) (string, error) {
		validTime, parseErr := time.Parse(time.RFC3339, sub.ValidUntil)
		if parseErr == nil && !validTime.Before(now) {
			signedValid, signedPerp := capOnlineNplicDates(sub.ValidUntil, sub.PerpetualMaxBuildDate(), sub.BillingInterval, false, now)
			return s.signOnlineProLicense(now, signedValid, signedPerp)
		}
		return sub.LastSignedNplic, nil
	})
	if errors.Is(err, ErrForbidden) {
		writeOrgAdminPortalOnly(w)
		return
	}
	if errors.Is(err, ErrRecoveryMismatch) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "recovery_verification_failed"})
		return
	}
	if err != nil {
		s.logger().Error("recover token failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	writeJSON(w, http.StatusOK, recoverTokenResponse{
		Token:                 out.PlaintextToken,
		TokenSuffix:           out.TokenSuffix,
		LicenseNplic:          out.SignedNplic,
		PaidMonthsTotal:       out.Sub.PaidMonthsTotal,
		Tier:                  out.Sub.Tier,
		Status:                out.Sub.Status,
		ValidUntil:            out.Sub.ValidUntil,
		PerpetualMaxBuildDate: out.Sub.PerpetualMaxBuildDate(),
	})
}

func (s *Server) checkRateLimit(w http.ResponseWriter, r *http.Request, lim *IPRateLimiter) bool {
	if lim == nil {
		return true
	}
	allowed, retryAfter := lim.Allow(ClientIP(r, s.cfg.TrustProxy))
	if !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":               "rate_limit_exceeded",
			"retry_after_seconds": retryAfter,
		})
		return false
	}
	return true
}

func extractBearerOrBodyToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if auth != "" {
		if len(auth) <= 7 || !strings.EqualFold(auth[:7], "Bearer ") {
			return "", false
		}
		tok := strings.TrimSpace(auth[7:])
		if tok == "" || strings.ContainsAny(tok, " \t\r\n") {
			return "", false
		}
		return tok, true
	}
	if r.Body == nil || r.ContentLength == 0 {
		return "", false
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		return "", false
	}
	tok := strings.TrimSpace(body.Token)
	if tok == "" || strings.ContainsAny(tok, " \t\r\n") {
		return "", false
	}
	return tok, true
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxAPIBodyBytes)
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
