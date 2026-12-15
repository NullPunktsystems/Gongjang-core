package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

const (
	sessionCookieName    = "np_session"
	oauthStateCookieName = "np_oauth_state"
	webSessionTTL        = 30 * 24 * time.Hour
	desktopRefreshTTL    = 90 * 24 * time.Hour
)

func (s *Server) isSecureRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(s.cfg.PublicAPIBaseURL), "https://")
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(webSessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) authenticateWebSessionFull(r *http.Request) (*User, *SessionInfo, string, error) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return nil, nil, "", ErrNotFound
	}
	u, sess, err := s.store.LookupSession(r.Context(), c.Value, "web", s.now())
	if err != nil {
		return nil, nil, "", err
	}
	return u, sess, c.Value, nil
}

func (s *Server) authenticateWebSession(r *http.Request) (*User, string, error) {
	u, _, tok, err := s.authenticateWebSessionFull(r)
	return u, tok, err
}

func writeOrgAdminPortalOnly(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]string{
		"error":   "org_admin_portal_only",
		"message": "Enterprise Org Admin accounts are Portal & Billing only (0 seats consumed, no .nplic). Create a managed seat (e.g. org:admin) to use desktop software.",
	})
}

func (s *Server) checkDesktopAccountEligible(w http.ResponseWriter, r *http.Request, u *User) bool {
	isOrgAdmin, err := s.store.IsEnterpriseOrgAdmin(r.Context(), u.ID)
	if err != nil {
		s.logger().Error("check org admin failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return false
	}
	if isOrgAdmin {
		writeOrgAdminPortalOnly(w)
		return false
	}
	switch u.AccountStatus {
	case "", "active":
	case "pending_approval":
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "seat_pending_approval"})
		return false
	default:
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "account_inactive"})
		return false
	}
	req2FA, err := s.store.MemberOrgRequires2FA(r.Context(), u.ID)
	if err != nil {
		s.logger().Error("check org 2fa policy failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return false
	}
	if req2FA {
		pkCount, err := s.store.CountUserWebAuthnCredentials(r.Context(), u.ID)
		if err != nil {
			s.logger().Error("count user passkeys failed", "user_id", u.ID, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
			return false
		}
		if pkCount == 0 && !u.TOTPEnabled {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "mfa_enrollment_required", "policy_reason": "org_policy"})
			return false
		}
	}
	return true
}

// sanitizeNextURL validates redirect targets to prevent open redirects.
// Accepts relative paths ("/account.html...") or origins in allowedOrigins / PortalBaseURL / localhost (dev).
func (s *Server) sanitizeNextURL(raw string) string {
	fallback := strings.TrimRight(s.cfg.PortalBaseURL, "/") + "/account.html"
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		return strings.TrimRight(s.cfg.PortalBaseURL, "/") + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fallback
	}
	origin := u.Scheme + "://" + u.Host
	if s.isAllowedOrigin(origin) || strings.HasPrefix(raw, strings.TrimRight(s.cfg.PortalBaseURL, "/")+"/") || raw == strings.TrimRight(s.cfg.PortalBaseURL, "/") {
		return raw
	}
	return fallback
}

func isValidLoopbackRedirect(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Host == "" || u.Port() == "" {
		return false
	}
	if u.Path != "/callback" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func (s *Server) setOAuthStateCookie(w http.ResponseWriter, r *http.Request, state, nextURL string) {
	val := state + "|" + url.QueryEscape(nextURL)
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName,
		Value:    val,
		Path:     "/api/v1/auth/",
		MaxAge:   600,
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) verifyAndClearOAuthState(w http.ResponseWriter, r *http.Request, gotState string) (string, bool) {
	c, err := r.Cookie(oauthStateCookieName)
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName,
		Value:    "",
		Path:     "/api/v1/auth/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})
	if err != nil || strings.TrimSpace(c.Value) == "" || strings.TrimSpace(gotState) == "" {
		return "", false
	}
	expectedState, escapedNext, ok := strings.Cut(c.Value, "|")
	if !ok || subtle.ConstantTimeCompare([]byte(expectedState), []byte(gotState)) != 1 {
		return "", false
	}
	nextURL, _ := url.QueryUnescape(escapedNext)
	return s.sanitizeNextURL(nextURL), true
}

func (s *Server) handleGitHubStart(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(s.cfg.GitHubClientID) == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "github_oauth_not_configured"})
		return
	}
	state, _, err := generateOpaqueToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	nextURL := s.sanitizeNextURL(r.URL.Query().Get("next"))
	s.setOAuthStateCookie(w, r, state, nextURL)

	callbackURL := strings.TrimRight(s.cfg.PublicAPIBaseURL, "/") + "/api/v1/auth/github/callback"
	authBase := strings.TrimRight(s.cfg.GitHubOAuthBaseURL, "/")
	q := url.Values{
		"client_id":    {s.cfg.GitHubClientID},
		"redirect_uri": {callbackURL},
		"scope":        {"read:user user:email"},
		"state":        {state},
	}
	http.Redirect(w, r, authBase+"/login/oauth/authorize?"+q.Encode(), http.StatusFound)
}

func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	nextURL, ok := s.verifyAndClearOAuthState(w, r, r.URL.Query().Get("state"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_oauth_state"})
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_oauth_code"})
		return
	}

	accessToken, err := s.exchangeGitHubCode(r.Context(), code)
	if err != nil {
		s.logger().Warn("github oauth exchange failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "oauth_exchange_failed"})
		return
	}
	providerID, email, name, err := s.fetchGitHubProfile(r.Context(), accessToken)
	if err != nil {
		s.logger().Warn("github profile fetch failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "oauth_profile_failed"})
		return
	}

	s.finishWebLogin(w, r, "github", providerID, email, name, nextURL)
}

func (s *Server) handleGoogleStart(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(s.cfg.GoogleClientID) == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "google_oauth_not_configured"})
		return
	}
	state, _, err := generateOpaqueToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	nextURL := s.sanitizeNextURL(r.URL.Query().Get("next"))
	s.setOAuthStateCookie(w, r, state, nextURL)

	callbackURL := strings.TrimRight(s.cfg.PublicAPIBaseURL, "/") + "/api/v1/auth/google/callback"
	authURL := strings.TrimRight(s.cfg.GoogleOAuthBaseURL, "/") + "/o/oauth2/v2/auth"
	q := url.Values{
		"client_id":     {s.cfg.GoogleClientID},
		"redirect_uri":  {callbackURL},
		"response_type": {"code"},
		"scope":         {"openid email profile"},
		"state":         {state},
	}
	http.Redirect(w, r, authURL+"?"+q.Encode(), http.StatusFound)
}

func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	nextURL, ok := s.verifyAndClearOAuthState(w, r, r.URL.Query().Get("state"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_oauth_state"})
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_oauth_code"})
		return
	}

	accessToken, err := s.exchangeGoogleCode(r.Context(), code)
	if err != nil {
		s.logger().Warn("google oauth exchange failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "oauth_exchange_failed"})
		return
	}
	providerID, email, name, err := s.fetchGoogleProfile(r.Context(), accessToken)
	if err != nil {
		s.logger().Warn("google profile fetch failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "oauth_profile_failed"})
		return
	}

	s.finishWebLogin(w, r, "google", providerID, email, name, nextURL)
}

func (s *Server) finishWebLogin(w http.ResponseWriter, r *http.Request, provider, providerID, email, name, nextURL string) {
	now := s.now()
	var (
		u   *User
		err error
	)
	if provider == "" {
		u, _, err = s.store.UpsertUserByEmail(r.Context(), email, name, now)
	} else {
		u, _, err = s.store.UpsertOAuthUser(r.Context(), provider, providerID, email, name, now)
	}
	if err != nil {
		s.logger().Error("upsert user failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if err := s.store.EnsureAutoTrial(r.Context(), u.ID, now); err != nil {
		s.logger().Warn("auto trial failed", "user_id", u.ID, "err", err)
	}
	sessTok, err := s.store.CreateSession(r.Context(), u.ID, "web", webSessionTTL, now)
	if err != nil {
		s.logger().Error("create web session failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	s.setSessionCookie(w, r, sessTok)
	http.Redirect(w, r, s.sanitizeNextURL(nextURL), http.StatusFound)
}

type magicLinkRequest struct {
	Email string `json:"email"`
	Next  string `json:"next"`
}

func (s *Server) handleMagicLinkRequest(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.recoverLimiter) {
		return
	}
	var req magicLinkRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(req.Email))
	if err != nil || addr == nil || !strings.Contains(addr.Address, "@") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_email"})
		return
	}
	email := normalizeEmail(addr.Address)
	nextURL := s.sanitizeNextURL(req.Next)

	plainToken, err := s.store.CreateMagicLinkToken(r.Context(), email, nextURL, s.now())
	if err != nil {
		s.logger().Error("create magic link token failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	verifyURL := strings.TrimRight(s.cfg.PublicAPIBaseURL, "/") + "/api/v1/auth/magic-link/verify?token=" + url.QueryEscape(plainToken) + "&next=" + url.QueryEscape(nextURL)
	if err := s.mailer.Send(r.Context(), MailMessage{
		ToEmail:     email,
		Subject:     "Sign in to Nullpunkt Systems",
		TextContent: "Click the single-use link below to sign in to Nullpunkt Systems (expires in 15 minutes):\n\n" + verifyURL + "\n",
		HTMLContent: `<p>Click the single-use link below to sign in to Nullpunkt Systems (expires in 15 minutes):</p><p><a href="` + verifyURL + `">Sign in to Nullpunkt Systems</a></p>`,
		ActionURL:   verifyURL,
	}); err != nil {
		s.logger().Error("send magic link email failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "mail_delivery_failed"})
		return
	}

	// Never return the magic link token/URL in the HTTP response body.
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "Check your email for the sign-in link.",
	})
}

func (s *Server) handleMagicLinkVerify(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_token"})
		return
	}
	email, storedNext, err := s.store.ConsumeMagicLinkToken(r.Context(), token, s.now())
	if errors.Is(err, ErrTokenInvalid) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_magic_link"})
		return
	}
	if err != nil {
		s.logger().Error("consume magic link failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	nextURL := firstNonEmpty(r.URL.Query().Get("next"), storedNext)
	s.finishWebLogin(w, r, "", "", email, "", nextURL)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		_ = s.store.RevokeSession(r.Context(), c.Value)
	}
	s.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type desktopAuthorizeRequest struct {
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	State               string `json:"state"`
	RedirectURI         string `json:"redirect_uri"`
}

func (s *Server) handleDesktopAuthorize(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if _, ok := s.enforceMFAPolicy(w, r, u, sess); !ok {
		return
	}
	if !s.checkDesktopAccountEligible(w, r, u) {
		return
	}
	var req desktopAuthorizeRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if strings.TrimSpace(req.CodeChallenge) == "" || !strings.EqualFold(strings.TrimSpace(req.CodeChallengeMethod), "S256") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_pkce_challenge"})
		return
	}
	if !isValidLoopbackRedirect(req.RedirectURI) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_loopback_redirect_uri"})
		return
	}
	code, err := s.store.CreateDesktopAuthCode(r.Context(), u.ID, strings.TrimSpace(req.CodeChallenge), strings.TrimSpace(req.RedirectURI), s.now())
	if err != nil {
		s.logger().Error("create desktop auth code failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	redir, _ := url.Parse(strings.TrimSpace(req.RedirectURI))
	q := redir.Query()
	q.Set("code", code)
	if strings.TrimSpace(req.State) != "" {
		q.Set("state", strings.TrimSpace(req.State))
	}
	redir.RawQuery = q.Encode()

	writeJSON(w, http.StatusOK, map[string]string{
		"code":         code,
		"redirect_url": redir.String(),
	})
}

type desktopExchangePayload struct {
	Code             string `json:"code"`
	CodeVerifier     string `json:"code_verifier"`
	RedirectURI      string `json:"redirect_uri"`
	AppID            string `json:"app_id,omitempty"`
	InStandardBundle bool   `json:"in_standard_bundle,omitempty"`
}

func (s *Server) handleDesktopExchange(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.refreshLimiter) {
		return
	}
	var req desktopExchangePayload
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if strings.TrimSpace(req.Code) == "" || strings.TrimSpace(req.CodeVerifier) == "" || !isValidLoopbackRedirect(req.RedirectURI) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_exchange_request"})
		return
	}
	now := s.now()
	userID, err := s.store.ConsumeDesktopAuthCode(r.Context(), req.Code, req.CodeVerifier, req.RedirectURI, now)
	if errors.Is(err, ErrTokenInvalid) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_code"})
		return
	}
	if err != nil {
		s.logger().Error("consume desktop auth code failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	u, err := s.store.GetUserByID(r.Context(), userID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "user_not_found"})
		return
	}
	if !s.checkDesktopAccountEligible(w, r, u) {
		return
	}
	reqAppID := strings.TrimSpace(req.AppID)
	inStd := req.InStandardBundle || reqAppID == "" || reqAppID == license.BundleStandard
	if inStd {
		_ = s.store.EnsureAutoTrial(r.Context(), u.ID, now)
	}

	ent, err := s.store.ResolveUserEntitlementForApp(r.Context(), u.ID, reqAppID, inStd, now)
	if err != nil {
		s.logger().Error("resolve entitlement failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if ent.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "entitlement_required", "status": ent.Status, "app_id": reqAppID})
		return
	}
	nplic, err := s.mintEntitlementNplic(ent, now)
	if err != nil {
		s.logger().Error("mint desktop license failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	refreshTok, err := s.store.CreateSession(r.Context(), u.ID, "desktop_refresh", desktopRefreshTTL, now)
	if err != nil {
		s.logger().Error("create desktop refresh session failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"license_nplic": nplic,
		"refresh_token": refreshTok,
		"account_id":    u.ID,
		"email":         u.Email,
		"org_id":        ent.OrgID,
		"app_id":        ent.AppID,
		"apps":          ent.Apps,
		"tier":          ent.Tier,
		"valid_until":   ent.ValidUntil,
	})
}

func (s *Server) handleDesktopRefresh(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.refreshLimiter) {
		return
	}
	rawTok, ok := extractBearerOrBodyToken(w, r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing_refresh_token"})
		return
	}
	var scopeReq struct {
		AppID            string `json:"app_id"`
		InStandardBundle bool   `json:"in_standard_bundle"`
	}
	if strings.TrimSpace(r.Header.Get("Authorization")) != "" && r.Body != nil && r.ContentLength != 0 {
		_ = decodeJSONBody(w, r, &scopeReq)
	}
	now := s.now()
	u, err := s.store.LookupSessionUser(r.Context(), rawTok, "desktop_refresh", now)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_refresh_token"})
		return
	}
	if !s.checkDesktopAccountEligible(w, r, u) {
		return
	}
	reqAppID := strings.TrimSpace(scopeReq.AppID)
	inStd := scopeReq.InStandardBundle || reqAppID == "" || reqAppID == license.BundleStandard
	ent, err := s.store.ResolveUserEntitlementForApp(r.Context(), u.ID, reqAppID, inStd, now)
	if err != nil {
		s.logger().Error("resolve entitlement on refresh failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if ent.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "entitlement_required", "status": ent.Status, "app_id": reqAppID})
		return
	}
	nplic, err := s.mintEntitlementNplic(ent, now)
	if err != nil {
		s.logger().Error("mint refresh license failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"license_nplic": nplic,
		"account_id":    u.ID,
		"email":         u.Email,
		"org_id":        ent.OrgID,
		"app_id":        ent.AppID,
		"apps":          ent.Apps,
		"tier":          ent.Tier,
		"valid_until":   ent.ValidUntil,
	})
}

const (
	maxOnlineNplicWindow       = 30 * 24 * time.Hour
	maxOnlineAnnualNplicWindow = license.MaxOnlineProDuration // 375d (365d + 10d grace)
)

func isAnnualBillingInterval(interval string) bool {
	switch strings.ToLower(strings.TrimSpace(interval)) {
	case "year", "annual", "yearly":
		return true
	default:
		return false
	}
}

// capOnlineNplicDates enforces the online signing blast-radius cap:
//   - Paid annual subscriptions receive their full paid year up to 375d (matching KeyClassOnlinePro).
//   - Monthly subscriptions, online-infinite passes, and unknown/empty billing intervals fail closed to 30d.
//   - PerpetualMaxBuildDate is always clamped to <= signed ValidUntil.
func capOnlineNplicDates(validUntil string, perpetualMaxBuild *string, billingInterval string, isInfinite bool, now time.Time) (string, *string) {
	nowUTC := now.UTC().Truncate(time.Second)
	maxRolling := nowUTC.Add(maxOnlineNplicWindow)
	if isInfinite {
		v := maxRolling.Format(time.RFC3339)
		vCopy := v
		return v, &vCopy
	}
	cappedValid := maxRolling.Format(time.RFC3339)
	if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(validUntil)); err == nil && parsed.Year() < 9999 {
		window := maxOnlineNplicWindow
		if isAnnualBillingInterval(billingInterval) {
			window = maxOnlineAnnualNplicWindow
		}
		maxAllowed := nowUTC.Add(window)
		if parsed.After(maxAllowed) {
			cappedValid = maxAllowed.Format(time.RFC3339)
		} else {
			cappedValid = parsed.UTC().Format(time.RFC3339)
		}
	}
	cappedPerp := perpetualMaxBuild
	if cappedPerp != nil && strings.TrimSpace(*cappedPerp) != "" {
		if pTime, err := time.Parse(time.RFC3339, strings.TrimSpace(*cappedPerp)); err == nil {
			if cvTime, cvErr := time.Parse(time.RFC3339, cappedValid); cvErr == nil && pTime.After(cvTime) {
				v := cappedValid
				cappedPerp = &v
			}
		}
	}
	return cappedValid, cappedPerp
}

func (s *Server) mintEntitlementNplic(ent *UserEntitlement, now time.Time) (string, error) {
	if ent == nil || ent.Status != "active" {
		return "", errors.New("entitlement is not active")
	}
	licID := ent.LicenseID
	if licID == "" {
		var err error
		licID, err = GenerateLicenseID()
		if err != nil {
			return "", err
		}
	}
	seats := ent.Seats
	if seats < 1 {
		seats = 1
	}
	apps := ent.Apps
	if len(apps) == 0 {
		appID := strings.TrimSpace(ent.AppID)
		if appID == "" {
			appID = license.BundleStandard
		}
		apps = []string{appID}
	}
	validUntil, perpMax := capOnlineNplicDates(ent.ValidUntil, ent.PerpetualMaxBuildDate, ent.BillingInterval, ent.Infinite, now)
	raw, err := license.Sign(s.cfg.SigningKey, s.cfg.SigningKID, license.Payload{
		LicenseID:             licID,
		Tier:                  ent.Tier,
		Seats:                 seats,
		IssuedAt:              now.UTC().Format(time.RFC3339),
		ValidUntil:            validUntil,
		PerpetualMaxBuildDate: perpMax,
		ServerEnabled:         ent.ServerEnabled,
		AccountID:             ent.AccountID,
		OrgID:                 ent.OrgID,
		Apps:                  apps,
		GraceUntil:            ent.GraceUntil,
		PaymentStatus:         ent.PaymentStatus,
		GiftID:                ent.GiftID,
		GiftMessage:           ent.GiftMessage,
		GiftDays:              ent.GiftDays,
		Infinite:              ent.Infinite,
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func (s *Server) exchangeGitHubCode(ctx context.Context, code string) (string, error) {
	form := url.Values{
		"client_id":     {s.cfg.GitHubClientID},
		"client_secret": {s.cfg.GitHubClientSecret},
		"code":          {code},
	}
	endpoint := strings.TrimRight(s.cfg.GitHubOAuthBaseURL, "/") + "/login/oauth/access_token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.oauthHTTPClient().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("github token missing: %s", out.Error)
	}
	return out.AccessToken, nil
}

func (s *Server) fetchGitHubProfile(ctx context.Context, accessToken string) (id, email, name string, err error) {
	apiBase := strings.TrimRight(s.cfg.GitHubAPIBaseURL, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/user", nil)
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := s.oauthHTTPClient().Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var u struct {
		ID    int64  `json:"id"`
		Email string `json:"email"`
		Name  string `json:"name"`
		Login string `json:"login"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&u); err != nil {
		return "", "", "", err
	}
	// Always verify email ownership via /user/emails (never trust unverified /user.email).
	emailReq, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/user/emails", nil)
	if err != nil {
		return "", "", "", err
	}
	emailReq.Header.Set("Authorization", "Bearer "+accessToken)
	emailReq.Header.Set("Accept", "application/json")
	eResp, err := s.oauthHTTPClient().Do(emailReq)
	if err != nil {
		return "", "", "", err
	}
	defer func() { _ = eResp.Body.Close() }()
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.NewDecoder(io.LimitReader(eResp.Body, 64<<10)).Decode(&emails); err != nil {
		return "", "", "", err
	}
	for _, em := range emails {
		if em.Primary && em.Verified {
			email = normalizeEmail(em.Email)
			break
		}
	}
	if email == "" {
		for _, em := range emails {
			if em.Verified {
				email = normalizeEmail(em.Email)
				break
			}
		}
	}
	if u.ID == 0 || email == "" {
		return "", "", "", errors.New("github profile missing id or verified email")
	}
	return fmt.Sprintf("%d", u.ID), email, firstNonEmpty(u.Name, u.Login), nil
}

func (s *Server) exchangeGoogleCode(ctx context.Context, code string) (string, error) {
	callbackURL := strings.TrimRight(s.cfg.PublicAPIBaseURL, "/") + "/api/v1/auth/google/callback"
	form := url.Values{
		"client_id":     {s.cfg.GoogleClientID},
		"client_secret": {s.cfg.GoogleClientSecret},
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {callbackURL},
	}
	endpoint := strings.TrimRight(s.cfg.GoogleTokenURL, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.oauthHTTPClient().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("google token missing: %s", out.Error)
	}
	return out.AccessToken, nil
}

func (s *Server) fetchGoogleProfile(ctx context.Context, accessToken string) (id, email, name string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.GoogleUserInfoURL, nil)
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := s.oauthHTTPClient().Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var u struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&u); err != nil {
		return "", "", "", err
	}
	if u.Sub == "" || normalizeEmail(u.Email) == "" || !u.EmailVerified {
		return "", "", "", errors.New("google profile missing sub or verified email")
	}
	return u.Sub, normalizeEmail(u.Email), strings.TrimSpace(u.Name), nil
}

func (s *Server) oauthHTTPClient() *http.Client {
	if s.cfg.OAuthHTTPClient != nil {
		return s.cfg.OAuthHTTPClient
	}
	return &http.Client{Timeout: 10 * time.Second}
}
