package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	pbkdf2Iterations = 600000
	pbkdf2SaltLen    = 16
	pbkdf2KeyLen     = 32
	minPasswordRunes = 12
	maxPasswordRunes = 128
)

// dummyPBKDF2Hash is used to equalize response timing when a handle does not exist.
const dummyPBKDF2Hash = "pbkdf2_sha256$600000$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func hashPasswordPBKDF2(password string) (string, error) {
	salt := make([]byte, pbkdf2SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("csprng salt: %w", err)
	}
	dk, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, pbkdf2KeyLen)
	if err != nil {
		return "", fmt.Errorf("pbkdf2 derive: %w", err)
	}
	return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s",
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk),
	), nil
}

func verifyPasswordPBKDF2(password, encoded string) bool {
	parts := strings.Split(strings.TrimSpace(encoded), "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters < 100000 || iters > 5000000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 16 {
		return false
	}
	wantDK, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(wantDK) < 16 {
		return false
	}
	gotDK, err := pbkdf2.Key(sha256.New, password, salt, iters, len(wantDK))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(gotDK, wantDK) == 1
}

func isValidOrgSlug(s string) bool {
	n := len(s)
	if n < 2 || n > 32 {
		return false
	}
	for i := 0; i < n; i++ {
		c := s[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 || i == n-1 {
			if !isAlnum {
				return false
			}
		} else if !isAlnum && c != '-' {
			return false
		}
	}
	return true
}

func isValidManagedUsername(s string) bool {
	n := len(s)
	if n < 1 || n > 64 {
		return false
	}
	for i := 0; i < n; i++ {
		c := s[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 || i == n-1 {
			if !isAlnum {
				return false
			}
		} else if !isAlnum && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func parseLoginHandle(raw string) (orgSlug, username, canonical string, ok bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || strings.Contains(s, "@") || strings.Count(s, ":") != 1 {
		return "", "", "", false
	}
	slug, user, _ := strings.Cut(s, ":")
	if !isValidOrgSlug(slug) || !isValidManagedUsername(user) {
		return "", "", "", false
	}
	return slug, user, slug + ":" + user, true
}

type handleLoginRequest struct {
	Handle   string `json:"handle"`
	Password string `json:"password"`
}

func (s *Server) handleHandleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if !s.checkRateLimit(w, r, s.recoverLimiter) {
		return
	}
	var req handleLoginRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	_, _, canonical, ok := parseLoginHandle(req.Handle)
	if !ok || req.Password == "" {
		_ = verifyPasswordPBKDF2(req.Password, dummyPBKDF2Hash)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_credentials"})
		return
	}

	u, err := s.store.GetUserByLoginHandle(r.Context(), canonical)
	if err != nil {
		_ = verifyPasswordPBKDF2(req.Password, dummyPBKDF2Hash)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_credentials"})
		return
	}
	if u.AccountStatus == "pending_setup" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "seat_setup_required"})
		return
	}
	if u.AccountStatus == "disabled" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "account_disabled"})
		return
	}
	if !verifyPasswordPBKDF2(req.Password, u.PasswordHash) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_credentials"})
		return
	}
	if u.AccountStatus == "pending_approval" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "seat_pending_approval"})
		return
	}

	now := s.now()
	sessTok, err := s.store.CreateSession(r.Context(), u.ID, "web", webSessionTTL, now)
	if err != nil {
		s.logger().Error("create handle login session failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	s.setSessionCookie(w, r, sessTok)

	pol, err := s.evaluateMFAPolicy(r.Context(), u, &SessionInfo{})
	if err != nil {
		s.logger().Error("evaluate mfa policy on handle login failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	methods := []string{}
	if pol.PasskeyCount > 0 {
		methods = append(methods, "passkey")
	}
	if pol.TOTPEnabled {
		methods = append(methods, "totp")
	}
	if pol.RecoveryCodesRemaining > 0 {
		methods = append(methods, "recovery")
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                      true,
		"mfa_required":            pol.MFAPending,
		"mfa_enrolled":            pol.MFAEnrolled,
		"mfa_enrollment_required": pol.MFAEnrollmentRequired,
		"methods":                 methods,
	})
}

type setupInspectRequest struct {
	Token string `json:"token"`
}

func (s *Server) handleSetupInspect(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.refreshLimiter) {
		return
	}
	var req setupInspectRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	res, err := s.store.InspectSetupToken(r.Context(), req.Token, s.now())
	if errors.Is(err, ErrTokenInvalid) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_setup_token"})
		return
	}
	if err != nil {
		s.logger().Error("inspect setup token failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type setupActivateRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

func (s *Server) handleSetupActivate(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if !s.checkRateLimit(w, r, s.recoverLimiter) {
		return
	}
	var req setupActivateRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if strings.TrimSpace(req.Token) == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_setup_token"})
		return
	}
	pwLen := utf8.RuneCountInString(req.Password)
	if pwLen < minPasswordRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password_too_short"})
		return
	}
	if pwLen > maxPasswordRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password_too_long"})
		return
	}

	pwHash, err := hashPasswordPBKDF2(req.Password)
	if err != nil {
		s.logger().Error("hash setup password failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	now := s.now()
	res, err := s.store.ActivateSetupToken(r.Context(), req.Token, pwHash, req.Name, now)
	if errors.Is(err, ErrTokenInvalid) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_setup_token"})
		return
	}
	if err != nil {
		s.logger().Error("activate setup token failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	if res.Status == "active" {
		sessTok, err := s.store.CreateSession(r.Context(), res.UserID, "web", webSessionTTL, now)
		if err != nil {
			s.logger().Error("create activated session failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
			return
		}
		s.setSessionCookie(w, r, sessTok)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"activated":    true,
		"status":       res.Status,
		"login_handle": res.LoginHandle,
		"require_2fa":  res.Require2FA,
	})
}
