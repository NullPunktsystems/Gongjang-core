package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// CIServiceTokenPrefix identifies Wave 5 Contract C compact CI service tokens.
	CIServiceTokenPrefix = "npsvc."

	// HeaderCIVersion is the HTTP request header carrying the headless CI runner's CLI version.
	HeaderCIVersion = "X-Nullpunkt-CI-Version"

	// Common Contract C CI scopes.
	CIScopeSweep         = "ci:sweep"
	CIScopeSignOffVerify = "signoff:verify"
	CIScopeLibraryRead   = "library:read"
	CIScopeAuditRead     = "audit:read"
	CIScopeSCIMWrite     = "scim:write"

	ciClockSkewTolerance = 5 * time.Minute
)

var (
	ErrMalformedCIToken     = errors.New("ci_auth: malformed npsvc token")
	ErrInvalidCISignature   = errors.New("ci_auth: invalid Ed25519 signature on CI service token")
	ErrExpiredCIToken       = errors.New("ci_auth: CI service token is expired or not yet valid")
	ErrRevokedCIToken       = errors.New("ci_auth: CI service token has been revoked")
	ErrInsufficientCIScope  = errors.New("ci_auth: CI service token lacks required scope")
	ErrCIVersionPinMismatch = errors.New("ci_auth: CI client version does not match pinned LTS version")
)

// CIServiceTokenPayload implements Wave 5 Contract C (#159) compact token claims.
type CIServiceTokenPayload struct {
	TokenID       string   `json:"token_id"`
	OrgID         string   `json:"org_id"`
	Scopes        []string `json:"scopes"`
	PinnedVersion string   `json:"pinned_version,omitempty"`
	IssuedAt      string   `json:"issued_at"`
	ExpiresAt     string   `json:"expires_at"`
}

// LTSPolicy configures LTS release channel advertisement and optional CI version-pin enforcement.
type LTSPolicy struct {
	CurrentVersion       string   `json:"current_version"`
	LTSChannel           string   `json:"lts_channel"`
	SupportedVersions    []string `json:"supported_versions,omitempty"`
	RequireVersionHeader bool     `json:"require_version_header,omitempty"`
}

// MintCIServiceToken signs a Contract C compact token ("npsvc.<payload_rawurl_b64>.<ed25519_sig_rawurl_b64>").
func MintCIServiceToken(priv ed25519.PrivateKey, p CIServiceTokenPayload) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("ci_auth: invalid Ed25519 private key length")
	}
	p.TokenID = strings.TrimSpace(p.TokenID)
	p.OrgID = strings.TrimSpace(p.OrgID)
	p.PinnedVersion = strings.TrimSpace(p.PinnedVersion)
	if p.TokenID == "" || p.OrgID == "" {
		return "", errors.New("ci_auth: token_id and org_id are required")
	}
	if len(p.Scopes) == 0 {
		return "", errors.New("ci_auth: at least one scope is required")
	}
	iat, err := time.Parse(time.RFC3339, strings.TrimSpace(p.IssuedAt))
	if err != nil {
		return "", fmt.Errorf("ci_auth: invalid issued_at RFC3339: %w", err)
	}
	exp, err := time.Parse(time.RFC3339, strings.TrimSpace(p.ExpiresAt))
	if err != nil {
		return "", fmt.Errorf("ci_auth: invalid expires_at RFC3339: %w", err)
	}
	if !exp.After(iat) {
		return "", errors.New("ci_auth: expires_at must be after issued_at")
	}
	p.IssuedAt = iat.UTC().Format(time.RFC3339)
	p.ExpiresAt = exp.UTC().Format(time.RFC3339)

	rawPayload, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("ci_auth: marshal payload: %w", err)
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(rawPayload)
	signingInput := CIServiceTokenPrefix + payloadB64
	sig := ed25519.Sign(priv, []byte(signingInput))
	sigB64 := base64.RawURLEncoding.EncodeToString(sig)
	return signingInput + "." + sigB64, nil
}

// VerifyCIServiceToken verifies a Contract C compact token against one or more trusted Ed25519 public keys,
// checking time bounds and an optional revocation predicate.
func VerifyCIServiceToken(token string, trustedPubs []ed25519.PublicKey, now time.Time, isRevoked func(tokenID string) bool) (*CIServiceTokenPayload, error) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, CIServiceTokenPrefix) {
		return nil, ErrMalformedCIToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "npsvc" || parts[1] == "" || parts[2] == "" {
		return nil, ErrMalformedCIToken
	}
	if len(trustedPubs) == 0 {
		return nil, fmt.Errorf("%w: no trusted CI Ed25519 public keys configured", ErrInvalidCISignature)
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return nil, ErrMalformedCIToken
	}
	signingInput := []byte("npsvc." + parts[1])
	verified := false
	for _, pub := range trustedPubs {
		if len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, signingInput, sigBytes) {
			verified = true
			break
		}
	}
	if !verified {
		return nil, ErrInvalidCISignature
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrMalformedCIToken
	}
	var payload CIServiceTokenPayload
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		return nil, ErrMalformedCIToken
	}
	if strings.TrimSpace(payload.TokenID) == "" || strings.TrimSpace(payload.OrgID) == "" {
		return nil, ErrMalformedCIToken
	}
	iat, err := time.Parse(time.RFC3339, payload.IssuedAt)
	if err != nil {
		return nil, ErrMalformedCIToken
	}
	exp, err := time.Parse(time.RFC3339, payload.ExpiresAt)
	if err != nil || !exp.After(iat) {
		return nil, ErrMalformedCIToken
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if now.Before(iat.Add(-ciClockSkewTolerance)) || now.After(exp) {
		return nil, ErrExpiredCIToken
	}
	if isRevoked != nil && isRevoked(payload.TokenID) {
		return nil, ErrRevokedCIToken
	}
	return &payload, nil
}

// HasCIScope reports whether p grants requiredScope (exact match or wildcard "*").
func HasCIScope(p *CIServiceTokenPayload, requiredScope string) bool {
	if p == nil {
		return false
	}
	requiredScope = strings.TrimSpace(requiredScope)
	if requiredScope == "" {
		return true
	}
	for _, sc := range p.Scopes {
		sc = strings.TrimSpace(sc)
		if sc == requiredScope || sc == "*" {
			return true
		}
	}
	return false
}

// CheckCIVersionPin verifies that clientVersion satisfies tokenPinnedVersion and lts policy.
func CheckCIVersionPin(tokenPinnedVersion, clientVersion string, lts LTSPolicy) error {
	normPin := normalizeVersionTag(tokenPinnedVersion)
	normClient := normalizeVersionTag(clientVersion)

	if lts.RequireVersionHeader && normClient == "" {
		return fmt.Errorf("%w: missing %s header", ErrCIVersionPinMismatch, HeaderCIVersion)
	}
	if normPin != "" {
		if normClient == "" {
			return fmt.Errorf("%w: token pins version %q but %s header is missing", ErrCIVersionPinMismatch, tokenPinnedVersion, HeaderCIVersion)
		}
		if !versionMatchesPin(normClient, normPin) {
			return fmt.Errorf("%w: client %q does not match token pin %q", ErrCIVersionPinMismatch, clientVersion, tokenPinnedVersion)
		}
	}
	if len(lts.SupportedVersions) > 0 && normClient != "" {
		allowed := false
		for _, sup := range lts.SupportedVersions {
			if versionMatchesPin(normClient, normalizeVersionTag(sup)) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("%w: client %q is outside server supported LTS versions", ErrCIVersionPinMismatch, clientVersion)
		}
	}
	return nil
}

func normalizeVersionTag(v string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(v)), "v")
}

func versionMatchesPin(clientVer, pinVer string) bool {
	if clientVer == pinVer {
		return true
	}
	// Allow major.minor pin (e.g. "1.29" or "1.29.x") to match patch releases "1.29.0", "1.29.4".
	prefix := strings.TrimSuffix(pinVer, ".x")
	if strings.Count(prefix, ".") == 1 && strings.HasPrefix(clientVer, prefix+".") {
		return true
	}
	return false
}

type ciAuthState struct {
	mu         sync.RWMutex
	signingKey ed25519.PrivateKey
	pubKeys    []ed25519.PublicKey
	revoked    map[string]time.Time
	lts        LTSPolicy
	nowFn      func() time.Time
}

func newCIAuthState(signingKey ed25519.PrivateKey, pubKeys []ed25519.PublicKey, lts LTSPolicy, nowFn func() time.Time) *ciAuthState {
	if lts.CurrentVersion == "" {
		lts.CurrentVersion = ServerVersion
	}
	if lts.LTSChannel == "" {
		lts.LTSChannel = "2026.1-lts"
	}
	st := &ciAuthState{
		revoked: make(map[string]time.Time),
		lts:     lts,
		nowFn:   nowFn,
	}
	if len(signingKey) == ed25519.PrivateKeySize {
		st.signingKey = make(ed25519.PrivateKey, ed25519.PrivateKeySize)
		copy(st.signingKey, signingKey)
		if pub, ok := signingKey.Public().(ed25519.PublicKey); ok {
			cp := make(ed25519.PublicKey, ed25519.PublicKeySize)
			copy(cp, pub)
			st.pubKeys = append(st.pubKeys, cp)
		}
	}
	for _, pub := range pubKeys {
		if len(pub) == ed25519.PublicKeySize {
			cp := make(ed25519.PublicKey, ed25519.PublicKeySize)
			copy(cp, pub)
			st.pubKeys = append(st.pubKeys, cp)
		}
	}
	return st
}

func (st *ciAuthState) pubKeysSnapshot() []ed25519.PublicKey {
	st.mu.RLock()
	defer st.mu.RUnlock()
	out := make([]ed25519.PublicKey, len(st.pubKeys))
	copy(out, st.pubKeys)
	return out
}

func (st *ciAuthState) isRevoked(tokenID string) bool {
	st.mu.RLock()
	defer st.mu.RUnlock()
	_, ok := st.revoked[strings.TrimSpace(tokenID)]
	return ok
}

// RegisterCIPublicKey adds a trusted Ed25519 public key for verifying npsvc. CI service tokens.
func (s *Server) RegisterCIPublicKey(pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("server: invalid Ed25519 public key length")
	}
	cp := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(cp, pub)
	s.ciAuth.mu.Lock()
	s.ciAuth.pubKeys = append(s.ciAuth.pubKeys, cp)
	s.ciAuth.mu.Unlock()
	return nil
}

// RevokeCIToken adds tokenID to the server's CI service token revocation list.
func (s *Server) RevokeCIToken(tokenID string) {
	tokenID = strings.TrimSpace(tokenID)
	if tokenID == "" {
		return
	}
	s.ciAuth.mu.Lock()
	s.ciAuth.revoked[tokenID] = s.nowUTC()
	s.ciAuth.mu.Unlock()
}

// MintCIToken signs a Contract C CI service token using the server's configured CIServiceSigningKey.
func (s *Server) MintCIToken(p CIServiceTokenPayload) (string, error) {
	s.ciAuth.mu.RLock()
	priv := s.ciAuth.signingKey
	s.ciAuth.mu.RUnlock()
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("server: CIServiceSigningKey is not configured")
	}
	if p.TokenID == "" {
		tokID, err := randomHexToken("cit_", 8)
		if err != nil {
			return "", err
		}
		p.TokenID = tokID
	}
	return MintCIServiceToken(priv, p)
}

type ciContextKey struct{}

// CITokenFromContext retrieves the verified CIServiceTokenPayload attached by RequireCIScope.
func CITokenFromContext(ctx context.Context) (*CIServiceTokenPayload, bool) {
	p, ok := ctx.Value(ciContextKey{}).(*CIServiceTokenPayload)
	return p, ok && p != nil
}

type resolvedActor struct {
	User User
	CI   *CIServiceTokenPayload
}

// RequireCIScope is an HTTP guard enforcing a valid Contract C npsvc. bearer token,
// requiredScope, revocation status, and LTS version-pin matching.
func (s *Server) RequireCIScope(requiredScope string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := extractBearerToken(r, false)
		if tok == "" {
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "missing CI bearer token")
			return
		}
		payload, ok := s.verifyRequestCIToken(w, r, tok, requiredScope)
		if !ok {
			return
		}
		ctx := context.WithValue(r.Context(), ciContextKey{}, payload)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) verifyRequestCIToken(w http.ResponseWriter, r *http.Request, tok, requiredScope string) (*CIServiceTokenPayload, bool) {
	pubs := s.ciAuth.pubKeysSnapshot()
	s.ciAuth.mu.RLock()
	lts := s.ciAuth.lts
	s.ciAuth.mu.RUnlock()

	w.Header().Set("X-Nullpunkt-LTS-Version", lts.CurrentVersion)
	payload, err := VerifyCIServiceToken(tok, pubs, s.nowUTC(), s.ciAuth.isRevoked)
	if err != nil {
		code := "invalid_ci_token"
		if errors.Is(err, ErrExpiredCIToken) {
			code = "expired_ci_token"
		} else if errors.Is(err, ErrRevokedCIToken) {
			code = "revoked_ci_token"
		}
		s.recordAudit(User{ID: "ci_unverified", Role: RoleViewer}, "ci.auth", "", requiredScope, "deny", map[string]string{"error": code})
		writeAPIError(w, http.StatusUnauthorized, code, err.Error())
		return nil, false
	}
	if !HasCIScope(payload, requiredScope) {
		s.recordAudit(User{ID: "ci:" + payload.TokenID, Role: RoleViewer}, "ci.scope_guard", "", requiredScope, "deny", map[string]string{"org_id": payload.OrgID})
		writeAPIError(w, http.StatusForbidden, "insufficient_ci_scope", fmt.Sprintf("CI token %q lacks required scope %q", payload.TokenID, requiredScope))
		return nil, false
	}
	clientVer := strings.TrimSpace(r.Header.Get(HeaderCIVersion))
	if err := CheckCIVersionPin(payload.PinnedVersion, clientVer, lts); err != nil {
		s.recordAudit(User{ID: "ci:" + payload.TokenID, Role: RoleViewer}, "ci.version_pin", "", clientVer, "deny", map[string]string{"pinned_version": payload.PinnedVersion})
		writeAPIError(w, http.StatusConflict, "ci_version_pin_mismatch", err.Error())
		return nil, false
	}
	return payload, true
}

// authorizeUserOrCI accepts either an active user session or a Contract C npsvc. CI token with ciScope.
func (s *Server) authorizeUserOrCI(w http.ResponseWriter, r *http.Request, ciScope string, allowUser bool) (resolvedActor, bool) {
	tok := extractBearerToken(r, false)
	if tok == "" {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "missing bearer token")
		return resolvedActor{}, false
	}
	if strings.HasPrefix(tok, CIServiceTokenPrefix) {
		p, ok := s.verifyRequestCIToken(w, r, tok, ciScope)
		if !ok {
			return resolvedActor{}, false
		}
		return resolvedActor{
			User: User{ID: "ci:" + p.TokenID, Username: "ci:" + p.TokenID, Role: RoleViewer},
			CI:   p,
		}, true
	}
	if !allowUser {
		writeAPIError(w, http.StatusUnauthorized, "ci_token_required", "endpoint requires an npsvc. CI service token")
		return resolvedActor{}, false
	}
	now := s.nowUTC()
	s.authMu.RLock()
	sess, ok := s.sessions[tok]
	s.authMu.RUnlock()
	if !ok || now.After(sess.ExpiresAt) {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired session token")
		return resolvedActor{}, false
	}
	if !s.checkSeat(w, r, sess) {
		return resolvedActor{}, false
	}
	return resolvedActor{User: sess.User}, true
}

func (s *Server) handleGetCILTS(w http.ResponseWriter, _ *http.Request) {
	s.ciAuth.mu.RLock()
	lts := s.ciAuth.lts
	s.ciAuth.mu.RUnlock()
	w.Header().Set("X-Nullpunkt-LTS-Version", lts.CurrentVersion)
	writeJSON(w, http.StatusOK, lts)
}

func (s *Server) handleVerifyCITokenHTTP(w http.ResponseWriter, r *http.Request) {
	p, _ := CITokenFromContext(r.Context())
	s.ciAuth.mu.RLock()
	lts := s.ciAuth.lts
	s.ciAuth.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":          true,
		"token_id":       p.TokenID,
		"org_id":         p.OrgID,
		"scopes":         p.Scopes,
		"pinned_version": p.PinnedVersion,
		"expires_at":     p.ExpiresAt,
		"lts_channel":    lts.LTSChannel,
		"server_version": lts.CurrentVersion,
	})
}

func (s *Server) handleMintCIToken(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanApproveMain() {
		s.recordAudit(sess.User, "ci.token_mint", "", "", "deny", map[string]string{"reason": "lead_reviewer_required"})
		writeAPIError(w, http.StatusForbidden, "lead_reviewer_required", "minting CI service tokens requires Lead-Reviewer or Admin role")
		return
	}
	var req struct {
		OrgID         string   `json:"org_id"`
		Scopes        []string `json:"scopes"`
		PinnedVersion string   `json:"pinned_version,omitempty"`
		TTLHours      int      `json:"ttl_hours,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	ttl := req.TTLHours
	if ttl <= 0 {
		ttl = 24 * 30
	}
	if ttl > 24*365 {
		writeAPIError(w, http.StatusBadRequest, "invalid_ttl", "ttl_hours cannot exceed 8760 (365 days)")
		return
	}
	now := s.nowUTC()
	tokID, err := randomHexToken("cit_", 8)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	orgID := strings.TrimSpace(req.OrgID)
	if orgID == "" {
		orgID = "org_default"
	}
	payload := CIServiceTokenPayload{
		TokenID:       tokID,
		OrgID:         orgID,
		Scopes:        req.Scopes,
		PinnedVersion: strings.TrimSpace(req.PinnedVersion),
		IssuedAt:      now.Format(time.RFC3339),
		ExpiresAt:     now.Add(time.Duration(ttl) * time.Hour).Format(time.RFC3339),
	}
	signed, err := s.MintCIToken(payload)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "mint_failed", err.Error())
		return
	}
	s.recordAudit(sess.User, "ci.token_mint", "", payload.TokenID, "allow", map[string]string{
		"org_id":         payload.OrgID,
		"pinned_version": payload.PinnedVersion,
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":   signed,
		"payload": payload,
	})
}

func (s *Server) handleRevokeCIToken(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanApproveMain() {
		s.recordAudit(sess.User, "ci.token_revoke", "", r.PathValue("token_id"), "deny", map[string]string{"reason": "lead_reviewer_required"})
		writeAPIError(w, http.StatusForbidden, "lead_reviewer_required", "revoking CI service tokens requires Lead-Reviewer or Admin role")
		return
	}
	tokID := strings.TrimSpace(r.PathValue("token_id"))
	if tokID == "" {
		writeAPIError(w, http.StatusBadRequest, "missing_token_id", "token_id is required")
		return
	}
	s.RevokeCIToken(tokID)
	s.recordAudit(sess.User, "ci.token_revoke", "", tokID, "allow", nil)
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true, "token_id": tokID})
}

// --- Zero-Cloud-Lock-In OIDC, SSO Assertion, and SCIM 2.0 Hooks (#159) ---

// OIDCClaims represents normalized identity and group claims returned by an enterprise IdP.
type OIDCClaims struct {
	Issuer      string   `json:"iss"`
	Subject     string   `json:"sub"`
	Audience    string   `json:"aud,omitempty"`
	Email       string   `json:"email,omitempty"`
	Username    string   `json:"username,omitempty"`
	DisplayName string   `json:"name,omitempty"`
	OrgID       string   `json:"org_id,omitempty"`
	Groups      []string `json:"groups,omitempty"`
	Role        Role     `json:"role,omitempty"`
	IssuedAt    string   `json:"iat_rfc3339"`
	ExpiresAt   string   `json:"exp_rfc3339"`
	MFAVerified bool     `json:"mfa_verified"`
}

// OIDCProvider is a zero-cloud-lock-in Go interface for standard OpenID Connect Authorization Code + PKCE flows.
type OIDCProvider interface {
	IssuerURL() string
	AuthorizationURL(state, nonce, codeChallenge string) (string, error)
	ExchangeAndVerify(ctx context.Context, code, codeVerifier, expectedNonce string) (*OIDCClaims, error)
}

// SSOAssertionVerifier verifies signed enterprise SSO assertions (OIDC ID tokens, SAML-bridged envelopes, or self-hosted IdP assertions).
type SSOAssertionVerifier interface {
	VerifyAssertion(ctx context.Context, rawAssertion []byte, expectedAudience string, now time.Time) (*OIDCClaims, error)
}

// SCIMUserResource is a standard RFC 7644 SCIM 2.0 User payload for directory sync hooks.
type SCIMUserResource struct {
	Schemas     []string `json:"schemas,omitempty"`
	ID          string   `json:"id,omitempty"`
	ExternalID  string   `json:"externalId"`
	UserName    string   `json:"userName"`
	DisplayName string   `json:"displayName,omitempty"`
	Email       string   `json:"email,omitempty"`
	Active      bool     `json:"active"`
	Role        string   `json:"role,omitempty"`
}

// SCIMDirectorySync defines the zero-cloud-lock-in directory provisioning and deprovisioning contract.
type SCIMDirectorySync interface {
	UpsertSCIMUser(ctx context.Context, orgID string, user SCIMUserResource, now time.Time) (string, error)
	DeactivateSCIMUser(ctx context.Context, orgID, userNameOrExternalID string, now time.Time) error
}

// Ed25519SSOAssertionVerifier is a pure-Go stdlib SSOAssertionVerifier validating compact
// "npsso.<claims_rawurl_b64>.<ed25519_sig_rawurl_b64>" assertions from self-hosted IdP bridges.
type Ed25519SSOAssertionVerifier struct {
	ExpectedIssuer string
	PublicKey      ed25519.PublicKey
}

// MintEd25519SSOAssertion signs an OIDCClaims payload as "npsso.<claims_b64>.<sig_b64>".
func MintEd25519SSOAssertion(priv ed25519.PrivateKey, claims OIDCClaims) ([]byte, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("sso: invalid Ed25519 private key")
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return nil, err
	}
	b64 := base64.RawURLEncoding.EncodeToString(raw)
	in := "npsso." + b64
	sig := ed25519.Sign(priv, []byte(in))
	return []byte(in + "." + base64.RawURLEncoding.EncodeToString(sig)), nil
}

// VerifyAssertion validates the Ed25519 signature, issuer, audience, and expiry of rawAssertion.
func (v Ed25519SSOAssertionVerifier) VerifyAssertion(_ context.Context, rawAssertion []byte, expectedAudience string, now time.Time) (*OIDCClaims, error) {
	parts := strings.Split(strings.TrimSpace(string(rawAssertion)), ".")
	if len(parts) != 3 || parts[0] != "npsso" || len(v.PublicKey) != ed25519.PublicKeySize {
		return nil, errors.New("sso: malformed assertion")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, errors.New("sso: invalid assertion signature encoding")
	}
	if !ed25519.Verify(v.PublicKey, []byte("npsso."+parts[1]), sig) {
		return nil, errors.New("sso: assertion Ed25519 signature verification failed")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("sso: invalid assertion payload encoding")
	}
	var claims OIDCClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, err
	}
	if v.ExpectedIssuer != "" && claims.Issuer != v.ExpectedIssuer {
		return nil, fmt.Errorf("sso: unexpected issuer %q", claims.Issuer)
	}
	expectedAudience = strings.TrimSpace(expectedAudience)
	if expectedAudience == "" {
		return nil, errors.New("sso: expected audience is required")
	}
	if subtle.ConstantTimeCompare([]byte(claims.Audience), []byte(expectedAudience)) != 1 {
		return nil, fmt.Errorf("sso: audience mismatch %q", claims.Audience)
	}
	if strings.TrimSpace(claims.Subject) == "" {
		return nil, errors.New("sso: empty subject claim")
	}
	exp, err := time.Parse(time.RFC3339, claims.ExpiresAt)
	if err != nil || now.After(exp) {
		return nil, errors.New("sso: assertion expired")
	}
	return &claims, nil
}

// WebhookOIDCAdapter implements OIDCProvider over pure-Go stdlib net/http against any
// RFC-compliant self-hosted OIDC provider (Keycloak, Authentik, Dex, Kanidm) with zero cloud SDKs.
type WebhookOIDCAdapter struct {
	Issuer       string
	ClientID     string
	RedirectURI  string
	AuthEndpoint string
	VerifyURL    string
	BearerSecret string
	HTTPClient   *http.Client
}

func (a *WebhookOIDCAdapter) IssuerURL() string { return a.Issuer }

func (a *WebhookOIDCAdapter) AuthorizationURL(state, nonce, codeChallenge string) (string, error) {
	if strings.TrimSpace(a.AuthEndpoint) == "" || strings.TrimSpace(a.ClientID) == "" {
		return "", errors.New("oidc: AuthEndpoint and ClientID are required")
	}
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {a.ClientID},
		"redirect_uri":          {a.RedirectURI},
		"scope":                 {"openid profile email"},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {codeChallenge},
		"code_challenge_method": {"S256"},
	}
	return strings.TrimRight(a.AuthEndpoint, "?") + "?" + q.Encode(), nil
}

func (a *WebhookOIDCAdapter) ExchangeAndVerify(ctx context.Context, code, codeVerifier, expectedNonce string) (*OIDCClaims, error) {
	if strings.TrimSpace(a.VerifyURL) == "" {
		return nil, errors.New("oidc: VerifyURL is required")
	}
	hc := a.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	body, err := json.Marshal(map[string]string{
		"client_id":      a.ClientID,
		"redirect_uri":   a.RedirectURI,
		"code":           code,
		"code_verifier":  codeVerifier,
		"expected_nonce": expectedNonce,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.VerifyURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if a.BearerSecret != "" {
		req.Header.Set("Authorization", "Bearer "+a.BearerSecret)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc: verify webhook returned HTTP %d", resp.StatusCode)
	}
	var claims OIDCClaims
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&claims); err != nil {
		return nil, err
	}
	if a.Issuer != "" && subtle.ConstantTimeCompare([]byte(claims.Issuer), []byte(a.Issuer)) != 1 {
		return nil, fmt.Errorf("oidc: issuer mismatch %q", claims.Issuer)
	}
	return &claims, nil
}

func (s *Server) handleSSOLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg.SSOAssertionVerifier == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "sso_not_configured", "SSOAssertionVerifier is not configured on this server")
		return
	}
	expectedAud := strings.TrimSpace(s.cfg.SSOExpectedAudience)
	if expectedAud == "" {
		writeAPIError(w, http.StatusServiceUnavailable, "sso_not_configured", "SSOExpectedAudience is not configured on this server")
		return
	}
	var req struct {
		Assertion string `json:"assertion"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	now := s.nowUTC()
	claims, err := s.cfg.SSOAssertionVerifier.VerifyAssertion(r.Context(), []byte(req.Assertion), expectedAud, now)
	if err != nil {
		s.recordAudit(User{ID: "sso_unverified", Role: RoleViewer}, "sso.login", "", "", "deny", map[string]string{"error": err.Error()})
		writeAPIError(w, http.StatusUnauthorized, "invalid_sso_assertion", err.Error())
		return
	}
	role := NormalizeRole(claims.Role)
	if !role.IsValid() {
		role = RoleEngineer
	}
	uname := strings.TrimSpace(claims.Username)
	if uname == "" {
		uname = strings.TrimSpace(claims.Subject)
	}
	display := strings.TrimSpace(claims.DisplayName)
	if display == "" {
		display = uname
	}
	u := User{
		ID:          "usr_sso_" + sanitizeProjectID(claims.Subject),
		Username:    uname,
		DisplayName: display,
		Role:        role,
		ColorHex:    defaultUserPalette[0],
	}
	tok, err := randomHexToken("gj_tok_", 32)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to generate session token")
		return
	}
	sess := &Session{
		Token:     tok,
		User:      u,
		CreatedAt: now,
		ExpiresAt: now.Add(s.cfg.SessionTTL),
	}
	s.authMu.Lock()
	s.evictExpiredSessionsLocked(now)
	s.sessions[tok] = sess
	s.authMu.Unlock()

	s.recordAudit(u, "sso.login", "", claims.Issuer, "allow", nil)
	writeJSON(w, http.StatusOK, LoginResponse{
		Token:     sess.Token,
		User:      sess.User,
		ExpiresAt: sess.ExpiresAt,
	})
}

// UpsertSCIMUser implements SCIMDirectorySync on Server for zero-cloud directory provisioning.
func (s *Server) UpsertSCIMUser(_ context.Context, _ string, res SCIMUserResource, _ time.Time) (string, error) {
	uname := strings.TrimSpace(res.UserName)
	if uname == "" {
		return "", errors.New("scim: userName is required")
	}
	if !res.Active {
		return "usr_" + uname, s.DeactivateSCIMUser(context.Background(), "", uname, s.nowUTC())
	}
	role := NormalizeRole(Role(res.Role))
	if !role.IsValid() {
		role = RoleEngineer
	}
	display := strings.TrimSpace(res.DisplayName)
	if display == "" {
		display = uname
	}
	s.authMu.Lock()
	if existing, ok := s.users[uname]; ok {
		existing.User.DisplayName = display
		existing.User.Role = role
	} else {
		rndPass, _ := randomHexToken("scim_", 16)
		salt, _ := randomHexToken("", 16)
		s.users[uname] = &storedUser{
			User: User{
				ID:          "usr_" + uname,
				Username:    uname,
				DisplayName: display,
				Role:        role,
				ColorHex:    defaultUserPalette[len(s.users)%len(defaultUserPalette)],
			},
			SaltHex:  salt,
			PassHash: hashPassword(salt, rndPass),
		}
	}
	s.authMu.Unlock()
	return "usr_" + uname, nil
}

// DeactivateSCIMUser revokes all active sessions and removes directory login credentials for uname.
func (s *Server) DeactivateSCIMUser(_ context.Context, _, uname string, _ time.Time) error {
	uname = strings.TrimSpace(uname)
	if uname == "" {
		return errors.New("scim: userName is required")
	}
	s.authMu.Lock()
	delete(s.users, uname)
	for tok, sess := range s.sessions {
		if sess.User.Username == uname || sess.User.ID == "usr_"+uname {
			delete(s.sessions, tok)
		}
	}
	s.authMu.Unlock()
	return nil
}

func (s *Server) authorizeSCIMRequest(w http.ResponseWriter, r *http.Request) (resolvedActor, bool) {
	actor, ok := s.authorizeUserOrCI(w, r, CIScopeSCIMWrite, true)
	if !ok {
		return resolvedActor{}, false
	}
	if actor.CI == nil && !actor.User.Role.CanApproveMain() {
		writeAPIError(w, http.StatusForbidden, "lead_reviewer_required", "SCIM provisioning requires scim:write CI token or Admin/Lead-Reviewer role")
		return resolvedActor{}, false
	}
	return actor, true
}

func (s *Server) handleSCIMUpsertUser(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authorizeSCIMRequest(w, r)
	if !ok {
		return
	}
	var req SCIMUserResource
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	id, err := s.UpsertSCIMUser(r.Context(), "", req, s.nowUTC())
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "scim_invalid_user", err.Error())
		return
	}
	req.ID = id
	s.recordAudit(actor.User, "scim.upsert_user", "", req.UserName, "allow", map[string]string{"active": fmt.Sprintf("%t", req.Active)})
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleSCIMPatchUser(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authorizeSCIMRequest(w, r)
	if !ok {
		return
	}
	uname := strings.TrimSpace(r.PathValue("username"))
	var req struct {
		Active *bool  `json:"active,omitempty"`
		Role   string `json:"role,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.Active != nil && !*req.Active {
		if err := s.DeactivateSCIMUser(r.Context(), "", uname, s.nowUTC()); err != nil {
			writeAPIError(w, http.StatusBadRequest, "scim_deactivate_failed", err.Error())
			return
		}
		s.recordAudit(actor.User, "scim.deactivate_user", "", uname, "allow", nil)
		writeJSON(w, http.StatusOK, map[string]any{"userName": uname, "active": false})
		return
	}
	id, err := s.UpsertSCIMUser(r.Context(), "", SCIMUserResource{UserName: uname, Active: true, Role: req.Role}, s.nowUTC())
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "scim_patch_failed", err.Error())
		return
	}
	s.recordAudit(actor.User, "scim.patch_user", "", uname, "allow", nil)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "userName": uname, "active": true})
}
