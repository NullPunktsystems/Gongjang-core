package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- RFC 6238 standard TOTP uses HMAC-SHA1
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	totpPeriodSeconds = 30
	totpDigits        = 6
	recoveryCodeCount = 10
	recoveryAlphabet  = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
)

// MFAPolicy captures the complete 2FA state and policy enforcement status for a user session.
type MFAPolicy struct {
	PasskeyCount           int    `json:"passkey_count"`
	TOTPEnabled            bool   `json:"totp_enabled"`
	TOTPEnrolledAt         string `json:"-"`
	RecoveryCodesRemaining int    `json:"recovery_codes_remaining"`
	MFAEnrolled            bool   `json:"mfa_enrolled"`
	MFAVerified            bool   `json:"mfa_verified"`
	MFAPending             bool   `json:"mfa_pending"`
	MFARequiredByPolicy    bool   `json:"mfa_required_by_policy"`
	MFAEnrollmentRequired  bool   `json:"mfa_enrollment_required"`
	PolicyReason           string `json:"policy_reason"`
}

func (s *Server) evaluateMFAPolicy(ctx context.Context, u *User, sess *SessionInfo) (MFAPolicy, error) {
	passkeyCount, err := s.store.CountUserWebAuthnCredentials(ctx, u.ID)
	if err != nil {
		return MFAPolicy{}, err
	}
	recoveryRem, err := s.store.CountUnusedRecoveryCodes(ctx, u.ID)
	if err != nil {
		return MFAPolicy{}, err
	}
	isOrgAdmin, err := s.store.IsEnterpriseOrgAdmin(ctx, u.ID)
	if err != nil {
		return MFAPolicy{}, err
	}
	memberOrgReq2FA, err := s.store.MemberOrgRequires2FA(ctx, u.ID)
	if err != nil {
		return MFAPolicy{}, err
	}

	enrolled := passkeyCount > 0 || u.TOTPEnabled
	verified := sess != nil && strings.TrimSpace(sess.MFAVerifiedAt) != ""

	reason := ""
	switch {
	case s.isAdminEmail(u.Email):
		reason = "super_admin"
	case isOrgAdmin:
		reason = "org_admin"
	case memberOrgReq2FA:
		reason = "org_policy"
	}
	requiredByPolicy := reason != ""

	return MFAPolicy{
		PasskeyCount:           passkeyCount,
		TOTPEnabled:            u.TOTPEnabled,
		TOTPEnrolledAt:         u.TOTPEnrolledAt,
		RecoveryCodesRemaining: recoveryRem,
		MFAEnrolled:            enrolled,
		MFAVerified:            verified,
		MFAPending:             enrolled && !verified,
		MFARequiredByPolicy:    requiredByPolicy,
		MFAEnrollmentRequired:  requiredByPolicy && !enrolled,
		PolicyReason:           reason,
	}, nil
}

// enforceMFANotPending blocks sessions that have enrolled 2FA but have not completed step-up verification.
func (s *Server) enforceMFANotPending(w http.ResponseWriter, r *http.Request, u *User, sess *SessionInfo) (MFAPolicy, bool) {
	pol, err := s.evaluateMFAPolicy(r.Context(), u, sess)
	if err != nil {
		s.logger().Error("evaluate mfa policy failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return MFAPolicy{}, false
	}
	if pol.MFAPending {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "mfa_verification_required"})
		return pol, false
	}
	return pol, true
}

// enforceMFAPolicy blocks both unverified MFA sessions and policy-required unenrolled users.
func (s *Server) enforceMFAPolicy(w http.ResponseWriter, r *http.Request, u *User, sess *SessionInfo) (MFAPolicy, bool) {
	pol, err := s.evaluateMFAPolicy(r.Context(), u, sess)
	if err != nil {
		s.logger().Error("evaluate mfa policy failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return MFAPolicy{}, false
	}
	if pol.MFAPending {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "mfa_verification_required"})
		return pol, false
	}
	if pol.MFAEnrollmentRequired {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error":         "mfa_enrollment_required",
			"policy_reason": pol.PolicyReason,
		})
		return pol, false
	}
	return pol, true
}

// --- RFC 6238 TOTP (HMAC-SHA1) ---

func generateTOTPSecret() (string, error) {
	var raw [20]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[:]), nil
}

func computeTOTPCode(secretBase32 string, step int64) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSpace(secretBase32)))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	codeInt := (int(sum[offset]&0x7f) << 24) |
		(int(sum[offset+1]&0xff) << 16) |
		(int(sum[offset+2]&0xff) << 8) |
		int(sum[offset+3]&0xff)
	return fmt.Sprintf("%06d", codeInt%1000000), nil
}

func verifyTOTPCode(secretBase32, rawCode string, now time.Time) (int64, bool) {
	code := strings.ReplaceAll(strings.TrimSpace(rawCode), " ", "")
	if len(code) != totpDigits {
		return 0, false
	}
	curStep := now.UTC().Unix() / totpPeriodSeconds
	for _, delta := range []int64{-1, 0, 1} {
		step := curStep + delta
		if step < 0 {
			continue
		}
		want, err := computeTOTPCode(secretBase32, step)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(code), []byte(want)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// --- Recovery Codes ---

func canonicalizeRecoveryCode(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, " ", "")
	return s
}

func hashRecoveryCode(raw string) string {
	sum := sha256.Sum256([]byte(canonicalizeRecoveryCode(raw)))
	return hex.EncodeToString(sum[:])
}

func generateRecoveryCodes(count int) (plain []string, hashes []string, err error) {
	plain = make([]string, 0, count)
	hashes = make([]string, 0, count)
	for i := 0; i < count; i++ {
		var buf [12]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return nil, nil, err
		}
		var b strings.Builder
		b.Grow(14)
		for j := 0; j < 12; j++ {
			if j == 4 || j == 8 {
				b.WriteByte('-')
			}
			b.WriteByte(recoveryAlphabet[int(buf[j])%len(recoveryAlphabet)])
		}
		code := b.String()
		plain = append(plain, code)
		hashes = append(hashes, hashRecoveryCode(code))
	}
	return plain, hashes, nil
}

func (s *Server) ensureInitialRecoveryCodes(ctx context.Context, userID string, now time.Time) ([]string, error) {
	rem, err := s.store.CountUnusedRecoveryCodes(ctx, userID)
	if err != nil {
		return nil, err
	}
	if rem > 0 {
		return nil, nil
	}
	plain, hashes, err := generateRecoveryCodes(recoveryCodeCount)
	if err != nil {
		return nil, err
	}
	if err := s.store.ReplaceRecoveryCodes(ctx, userID, hashes, now); err != nil {
		return nil, err
	}
	return plain, nil
}

// --- HTTP Handlers ---

func (s *Server) handleGetSecurity(w http.ResponseWriter, r *http.Request) {
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	pol, err := s.evaluateMFAPolicy(r.Context(), u, sess)
	if err != nil {
		s.logger().Error("evaluate mfa policy failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	creds, err := s.store.ListUserWebAuthnCredentials(r.Context(), u.ID)
	if err != nil {
		s.logger().Error("list passkeys failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	passkeys := make([]map[string]any, 0, len(creds))
	for _, c := range creds {
		passkeys = append(passkeys, map[string]any{
			"id":           c.ID,
			"name":         c.Name,
			"transports":   c.Transports,
			"created_at":   c.CreatedAt,
			"last_used_at": c.LastUsedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"passkeys":                 passkeys,
		"totp_enabled":             pol.TOTPEnabled,
		"totp_enrolled_at":         pol.TOTPEnrolledAt,
		"recovery_codes_remaining": pol.RecoveryCodesRemaining,
		"mfa_enrolled":             pol.MFAEnrolled,
		"mfa_verified":             pol.MFAVerified,
		"mfa_pending":              pol.MFAPending,
		"mfa_required_by_policy":   pol.MFARequiredByPolicy,
		"mfa_enrollment_required":  pol.MFAEnrollmentRequired,
		"policy_reason":            pol.PolicyReason,
	})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if _, ok := s.enforceMFANotPending(w, r, u, sess); !ok {
		return
	}
	secret, err := generateTOTPSecret()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if err := s.store.SetPendingTOTPSecret(r.Context(), u.ID, secret, s.now()); err != nil {
		s.logger().Error("save pending totp secret failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	accountLabel := firstNonEmpty(u.Email, u.LoginHandle, u.ID)
	uri := fmt.Sprintf("otpauth://totp/Nullpunkt:%s?secret=%s&issuer=Nullpunkt&algorithm=SHA1&digits=6&period=30",
		url.PathEscape(accountLabel), url.QueryEscape(secret))

	writeJSON(w, http.StatusOK, map[string]any{
		"secret":      secret,
		"otpauth_uri": uri,
	})
}

type totpCodeRequest struct {
	Code string `json:"code"`
}

func (s *Server) handleTOTPConfirm(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if !s.checkRateLimit(w, r, s.recoverLimiter) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if _, ok := s.enforceMFANotPending(w, r, u, sess); !ok {
		return
	}
	if strings.TrimSpace(u.TOTPPendingSecret) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "totp_setup_not_started"})
		return
	}
	var req totpCodeRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	now := s.now()
	step, ok := verifyTOTPCode(u.TOTPPendingSecret, req.Code, now)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_totp_code"})
		return
	}
	if err := s.store.EnableTOTP(r.Context(), u.ID, u.TOTPPendingSecret, step, now); err != nil {
		s.logger().Error("enable totp failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	_ = s.store.MarkSessionMFAVerified(r.Context(), sess.SessionID, "totp", now)
	recoveryCodes, err := s.ensureInitialRecoveryCodes(r.Context(), u.ID, now)
	if err != nil {
		s.logger().Error("generate initial recovery codes failed", "err", err)
	}

	resp := map[string]any{
		"ok":           true,
		"totp_enabled": true,
	}
	if len(recoveryCodes) > 0 {
		resp["recovery_codes"] = recoveryCodes
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTOTPVerify(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if !s.checkRateLimit(w, r, s.recoverLimiter) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if !u.TOTPEnabled || strings.TrimSpace(u.TOTPSecret) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "totp_not_enabled"})
		return
	}
	var req totpCodeRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	now := s.now()
	step, ok := verifyTOTPCode(u.TOTPSecret, req.Code, now)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_totp_code"})
		return
	}
	updated, err := s.store.UpdateTOTPLastStep(r.Context(), u.ID, step)
	if err != nil {
		s.logger().Error("update totp last step failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if !updated {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "totp_code_already_used"})
		return
	}
	if err := s.store.MarkSessionMFAVerified(r.Context(), sess.SessionID, "totp", now); err != nil {
		s.logger().Error("mark session mfa verified failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"mfa_verified": true,
	})
}

func (s *Server) handleDeleteTOTP(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	pol, ok := s.enforceMFANotPending(w, r, u, sess)
	if !ok {
		return
	}
	if err := s.store.DisableTOTP(r.Context(), u.ID, pol.MFARequiredByPolicy, s.now()); err != nil {
		if errors.Is(err, ErrCannotRemoveMFA) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "cannot_remove_last_required_mfa"})
			return
		}
		s.logger().Error("disable totp failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"disabled": true})
}

func (s *Server) handleRecoveryRegenerate(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	pol, ok := s.enforceMFANotPending(w, r, u, sess)
	if !ok {
		return
	}
	if !pol.MFAEnrolled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mfa_not_enrolled"})
		return
	}
	plain, hashes, err := generateRecoveryCodes(recoveryCodeCount)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if err := s.store.ReplaceRecoveryCodes(r.Context(), u.ID, hashes, s.now()); err != nil {
		s.logger().Error("replace recovery codes failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"recovery_codes": plain,
	})
}

type recoveryVerifyRequest struct {
	Code string `json:"code"`
}

func (s *Server) handleRecoveryVerify(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if !s.checkRateLimit(w, r, s.recoverLimiter) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	var req recoveryVerifyRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if len(canonicalizeRecoveryCode(req.Code)) < 8 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_recovery_code"})
		return
	}
	now := s.now()
	rem, err := s.store.ConsumeRecoveryCode(r.Context(), u.ID, hashRecoveryCode(req.Code), now)
	if errors.Is(err, ErrTokenInvalid) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_recovery_code"})
		return
	}
	if err != nil {
		s.logger().Error("consume recovery code failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if err := s.store.MarkSessionMFAVerified(r.Context(), sess.SessionID, "recovery", now); err != nil {
		s.logger().Error("mark session mfa verified failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                       true,
		"mfa_verified":             true,
		"recovery_codes_remaining": rem,
	})
}
