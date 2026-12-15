package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

type captureMailer struct {
	mu   sync.Mutex
	sent []MailMessage
}

func (m *captureMailer) Send(_ context.Context, msg MailMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return nil
}

func (m *captureMailer) Last() (MailMessage, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) == 0 {
		return MailMessage{}, false
	}
	return m.sent[len(m.sent)-1], true
}

func newAccountHarness(t *testing.T) (*testHarness, *captureMailer) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	clock := newTestClock(time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
	mp := &mockPaddleClient{}
	cm := &captureMailer{}
	secret := "pdl_ntfset_acct_test_2026" // gitleaks:allow synthetic test secret

	srv, err := NewServer(Config{
		DatabaseDSN:         filepath.Join(t.TempDir(), "np-acct.db"),
		SigningKey:          priv,
		SigningKID:          license.DefaultOnlineProKID,
		PaddleWebhookSecret: secret,
		PaddleClient:        mp,
		Mailer:              cm,
		PortalBaseURL:       "https://nullpunkt.xenoo.dev",
		PublicAPIBaseURL:    "https://api-sandbox.nullpunkt.xenoo.dev",
		CORSAllowedOrigins:  []string{"https://nullpunkt.xenoo.dev"},
		AllowLocalhostDev:   true,
		RefreshRatePerSec:   100.0,
		RefreshBurst:        200,
		RecoverRatePerSec:   100.0,
		RecoverBurst:        200,
		Now:                 clock.Now,
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	kr := license.Keyring{
		license.DefaultOnlineProKID: {
			KID: license.DefaultOnlineProKID, PubKey: pub, KeyClass: license.KeyClassOnlinePro,
		},
	}
	return &testHarness{t: t, srv: srv, clock: clock, paddle: mp, privKey: priv, pubKey: pub, keyring: kr, webhookSecret: secret}, cm
}

func doWithCookies(srv *Server, method, path string, body any, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if len(raw) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	req.RemoteAddr = "198.51.100.20:5555"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)
	return rr
}

func TestMagicLinkAutoTrialStudentAndDSGVODelete(t *testing.T) {
	h, cm := newAccountHarness(t)

	// 1. Request magic link — must NOT leak token/URL in HTTP response body!
	reqRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/magic-link/request",
		map[string]string{"email": "alice@example.com", "next": "/account.html"}, nil,
		map[string]string{"Origin": "https://nullpunkt.xenoo.dev"})
	if reqRR.Code != http.StatusOK {
		t.Fatalf("magic-link request = %d, body=%s", reqRR.Code, reqRR.Body.String())
	}
	if reqRR.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("expected Access-Control-Allow-Credentials: true, got %q", reqRR.Header().Get("Access-Control-Allow-Credentials"))
	}
	if strings.Contains(reqRR.Body.String(), "token=") || strings.Contains(reqRR.Body.String(), "dev_magic_link") {
		t.Fatalf("magic link leaked in HTTP response body: %s", reqRR.Body.String())
	}

	mailMsg, ok := cm.Last()
	if !ok || mailMsg.ActionURL == "" {
		t.Fatal("expected mailer to receive magic link action URL")
	}
	parsedURL, err := url.Parse(mailMsg.ActionURL)
	if err != nil {
		t.Fatalf("parse magic link url: %v", err)
	}

	// 2. Verify magic link -> sets np_session cookie and redirects.
	verRR := doWithCookies(h.srv, http.MethodGet, parsedURL.RequestURI(), nil, nil, nil)
	if verRR.Code != http.StatusFound {
		t.Fatalf("magic-link verify = %d, want 302", verRR.Code)
	}
	cookies := verRR.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName {
		t.Fatalf("expected np_session cookie, got %+v", cookies)
	}

	// Replay of single-use magic link must fail with 401.
	replayRR := doWithCookies(h.srv, http.MethodGet, parsedURL.RequestURI(), nil, nil, nil)
	if replayRR.Code != http.StatusUnauthorized {
		t.Fatalf("replayed magic link = %d, want 401", replayRR.Code)
	}

	// 3. GET /api/v1/me -> auto-started 14-day trial_pro with valid Ed25519 .nplic!
	meRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, cookies, nil)
	if meRR.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me = %d, body=%s", meRR.Code, meRR.Body.String())
	}
	var me struct {
		User struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
		Entitlement struct {
			Tier          string `json:"tier"`
			Status        string `json:"status"`
			DaysRemaining int    `json:"days_remaining"`
			LicenseNplic  string `json:"license_nplic"`
		} `json:"entitlement"`
		Student struct {
			Verified    bool              `json:"verified"`
			DiscountIDs map[string]string `json:"discount_ids"`
		} `json:"student"`
	}
	if err := json.Unmarshal(meRR.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if me.Entitlement.Tier != license.TierTrialPro || me.Entitlement.Status != "active" || me.Entitlement.DaysRemaining != 14 {
		t.Fatalf("unexpected auto-trial entitlement: %+v", me.Entitlement)
	}
	st := license.VerifyBytes([]byte(me.Entitlement.LicenseNplic), license.VerifyOptions{
		Now: h.clock.Now(), BuildTime: h.clock.Now().Add(-24 * time.Hour), Keyring: h.keyring,
	})
	if st.Code != license.CodeOK || !st.IsTrial() || !st.IsAccountBacked() || st.RequiresWatermark() {
		t.Fatalf("trial_pro .nplic verify failed: %+v", st)
	}

	// Strict 1x trial enforcement: second start returns 409.
	trRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/trial/start", map[string]string{"tier": "trial_pro"}, cookies, nil)
	if trRR.Code != http.StatusConflict {
		t.Fatalf("second trial start = %d, want 409", trRR.Code)
	}

	// 4. Student verification: gmail.com -> 422; tum.de -> 200 + confirm -> verified=true.
	badStu := doWithCookies(h.srv, http.MethodPost, "/api/v1/student/verify/request", map[string]string{"uni_email": "alice@gmail.com"}, cookies, nil)
	if badStu.Code != http.StatusUnprocessableEntity || !strings.Contains(badStu.Body.String(), "nullpunkt@xenoo.dev") {
		t.Fatalf("gmail student verify = %d, body=%s", badStu.Code, badStu.Body.String())
	}
	goodStu := doWithCookies(h.srv, http.MethodPost, "/api/v1/student/verify/request", map[string]string{"uni_email": "alice@tum.de"}, cookies, nil)
	if goodStu.Code != http.StatusOK {
		t.Fatalf("tum.de student verify = %d, body=%s", goodStu.Code, goodStu.Body.String())
	}
	stuMail, _ := cm.Last()
	stuURL, _ := url.Parse(stuMail.ActionURL)
	confRR := doWithCookies(h.srv, http.MethodGet, stuURL.RequestURI(), nil, nil, nil)
	if confRR.Code != http.StatusFound || !strings.Contains(confRR.Header().Get("Location"), "student=verified") {
		t.Fatalf("student confirm = %d loc=%q", confRR.Code, confRR.Header().Get("Location"))
	}

	me2RR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, cookies, nil)
	_ = json.Unmarshal(me2RR.Body.Bytes(), &me)
	if !me.Student.Verified || me.Student.DiscountIDs["monthly"] != DefaultDiscountStudentMonthlyID {
		t.Fatalf("expected verified student with sandbox discount id, got %+v", me.Student)
	}

	// 5. DSGVO DELETE /api/v1/me deletes user and invalidates session.
	delRR := doWithCookies(h.srv, http.MethodDelete, "/api/v1/me", nil, cookies, nil)
	if delRR.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/me = %d, body=%s", delRR.Code, delRR.Body.String())
	}
	afterDel := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, cookies, nil)
	if afterDel.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/me after delete = %d, want 401", afterDel.Code)
	}
}

func TestDesktopPKCEAndEnterpriseSeatLifecycle(t *testing.T) {
	h, _ := newAccountHarness(t)
	now := h.clock.Now()

	// Create admin user + MFA-verified session (v1.25 requires 2FA for Enterprise Org Admins).
	admin, _, err := h.srv.store.UpsertUserByEmail(context.Background(), "admin@acme.de", "Admin", now)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	if err := h.srv.store.EnableTOTP(context.Background(), admin.ID, "JBSWY3DPEHPK3PXP", now.Unix()/totpPeriodSeconds, now); err != nil {
		t.Fatalf("enable admin totp: %v", err)
	}
	adminSess, _ := h.srv.store.CreateSessionWithMFA(context.Background(), admin.ID, "web", webSessionTTL, "totp", now)
	adminCookies := []*http.Cookie{{Name: sessionCookieName, Value: adminSess}}

	// Simulate Paddle Enterprise webhook (4 seats, custom_data.user_id = admin.ID).
	entWH := map[string]any{
		"event_id":    "evt_ent_1",
		"event_type":  "transaction.completed",
		"occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_ent_1", "status": "completed", "subscription_id": "sub_ent_1",
			"customer_id": "ctm_ent_1", "currency_code": "EUR",
			"billed_at":   now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": admin.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "40000", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 4,
				"price":    map[string]any{"id": DefaultPriceEnterpriseMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(entWH, now); rr.Code != http.StatusOK {
		t.Fatalf("enterprise webhook = %d, body=%s", rr.Code, rr.Body.String())
	}

	// Admin invites member@acme.de via POST /api/v1/org/seats.
	addRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/seats", map[string]string{"email": "member@acme.de"}, adminCookies, nil)
	if addRR.Code != http.StatusCreated {
		t.Fatalf("add seat = %d, body=%s", addRR.Code, addRR.Body.String())
	}
	var addedSeat OrgSeat
	_ = json.Unmarshal(addRR.Body.Bytes(), &addedSeat)

	// Member signs up and gets auto-linked to the active org seat.
	member, _, err := h.srv.store.UpsertUserByEmail(context.Background(), "member@acme.de", "Member", now)
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	memberSess, _ := h.srv.store.CreateSession(context.Background(), member.ID, "web", webSessionTTL, now)
	memberCookies := []*http.Cookie{{Name: sessionCookieName, Value: memberSess}}

	// Desktop PKCE authorize -> exchange -> refresh for member (RFC 7636 verifier >= 43 chars).
	verifier := "test_pkce_verifier_0123456789abcdef_0123456789abcdef"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	redirURI := "http://127.0.0.1:41234/callback"

	authRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/authorize", map[string]string{
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
		"state":                 "st_999",
		"redirect_uri":          redirURI,
	}, memberCookies, nil)
	if authRR.Code != http.StatusOK {
		t.Fatalf("desktop authorize = %d, body=%s", authRR.Code, authRR.Body.String())
	}
	var authResp struct {
		Code        string `json:"code"`
		RedirectURL string `json:"redirect_url"`
	}
	_ = json.Unmarshal(authRR.Body.Bytes(), &authResp)

	// Bad PKCE verifier must be rejected.
	badEx := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/exchange", map[string]string{
		"code": authResp.Code, "code_verifier": "wrong_verifier", "redirect_uri": redirURI,
	}, nil, nil)
	if badEx.Code != http.StatusUnauthorized {
		t.Fatalf("bad pkce exchange = %d, want 401", badEx.Code)
	}

	// Valid PKCE exchange returns Enterprise .nplic + refresh token.
	exRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/exchange", map[string]string{
		"code": authResp.Code, "code_verifier": verifier, "redirect_uri": redirURI,
	}, nil, nil)
	if exRR.Code != http.StatusOK {
		t.Fatalf("desktop exchange = %d, body=%s", exRR.Code, exRR.Body.String())
	}
	var exResp struct {
		LicenseNplic string `json:"license_nplic"`
		RefreshToken string `json:"refresh_token"`
		Tier         string `json:"tier"`
		OrgID        string `json:"org_id"`
	}
	_ = json.Unmarshal(exRR.Body.Bytes(), &exResp)
	if exResp.Tier != license.TierEnterprise || exResp.OrgID == "" || exResp.RefreshToken == "" {
		t.Fatalf("unexpected exchange response: %+v", exResp)
	}
	st := license.VerifyBytes([]byte(exResp.LicenseNplic), license.VerifyOptions{
		Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: h.keyring,
	})
	if st.Code != license.CodeOK || !st.Allows(license.FeatureCollabServer) {
		t.Fatalf("member enterprise .nplic failed verify: %+v", st)
	}

	// Admin revokes member's seat -> next desktop refresh returns 403!
	delSeat := doWithCookies(h.srv, http.MethodDelete, "/api/v1/org/seats/"+addedSeat.ID, nil, adminCookies, nil)
	if delSeat.Code != http.StatusOK {
		t.Fatalf("delete seat = %d, body=%s", delSeat.Code, delSeat.Body.String())
	}
	refRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + exResp.RefreshToken})
	if refRR.Code != http.StatusForbidden {
		t.Fatalf("revoked seat desktop refresh = %d, want 403 (body=%s)", refRR.Code, refRR.Body.String())
	}
}

func TestBrevoMailerWireAndDevMode(t *testing.T) {
	var gotKey string
	var gotPayload brevoEmailPayload
	brevoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("api-key")
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"messageId":"<test@brevo>"}`))
	}))
	defer brevoSrv.Close()

	m := NewBrevoMailer("xkeysib-test-key", "no-reply@auth.nullpunkt.xenoo.dev", "Nullpunkt Systems", false, slog.New(slog.NewTextHandler(io.Discard, nil))) // gitleaks:allow synthetic test key
	m.Endpoint = brevoSrv.URL
	if err := m.Send(context.Background(), MailMessage{
		ToEmail:     "user@tum.de",
		Subject:     "Test",
		TextContent: "Hello",
	}); err != nil {
		t.Fatalf("BrevoMailer.Send: %v", err)
	}
	if gotKey != "xkeysib-test-key" || len(gotPayload.To) != 1 || gotPayload.To[0].Email != "user@tum.de" { // gitleaks:allow synthetic test key
		t.Fatalf("unexpected brevo wire request: key=%q payload=%+v", gotKey, gotPayload)
	}

	devMailer := NewBrevoMailer("", "", "", true, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := devMailer.Send(context.Background(), MailMessage{
		ToEmail: "dev@example.com", Subject: "Dev", ActionURL: "http://127.0.0.1:8787/verify?token=abc",
	}); err != nil {
		t.Fatalf("DevMailLog mode should succeed without API key: %v", err)
	}
}

func TestSwotAcademicDomains(t *testing.T) {
	domCount, stopCount, tldCount := SwotStats()
	if domCount < 25000 || stopCount < 1000 || tldCount < 50 {
		t.Fatalf("expected full upstream JetBrains swot db embedded, got domains=%d stoplist=%d tlds=%d", domCount, stopCount, tldCount)
	}
	t.Logf("Embedded JetBrains swot database: domains=%d stoplist=%d tlds=%d", domCount, stopCount, tldCount)

	valid := []string{
		"alice@tum.de",
		"bob@cs.rwth-aachen.de",
		"carol@uni-stuttgart.de",
		"dave@mit.edu",
		"eve@ox.ac.uk",
		"frank@ethz.ch",
		"gina@hm.edu",
		"hiro@u-tokyo.ac.jp",
		"ines@polytechnique.edu",
	}
	for _, em := range valid {
		if inst, ok := IsAcademicEmail(em); !ok || inst == "" {
			t.Errorf("IsAcademicEmail(%q) = (%q, %v), want true", em, inst, ok)
		}
	}
	invalid := []string{"alice@gmail.com", "bob@proton.me", "carol@example.com", "not-an-email", ""}
	for _, em := range invalid {
		if inst, ok := IsAcademicEmail(em); ok {
			t.Errorf("IsAcademicEmail(%q) = (%q, true), want false", em, inst)
		}
	}
}

func TestOAuthPersonalEmailLinksSeparateUniversityEmail(t *testing.T) {
	h, cm := newAccountHarness(t)
	now := h.clock.Now()

	// User signed in via GitHub OAuth with a personal Gmail address.
	u, _, err := h.srv.store.UpsertOAuthUser(context.Background(), "github", "gh_personal_99", "dev@gmail.com", "Dev Student", now)
	if err != nil {
		t.Fatalf("UpsertOAuthUser: %v", err)
	}
	sessTok, err := h.srv.store.CreateSession(context.Background(), u.ID, "web", webSessionTTL, now)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	cookies := []*http.Cookie{{Name: sessionCookieName, Value: sessTok}}

	// Link & verify a separate university email (dev@tum.de) on that same OAuth account.
	reqRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/student/verify/request",
		map[string]string{"uni_email": "dev@tum.de"}, cookies,
		map[string]string{"Origin": "https://nullpunkt.xenoo.dev"})
	if reqRR.Code != http.StatusOK {
		t.Fatalf("student verify request = %d, body=%s", reqRR.Code, reqRR.Body.String())
	}
	mailMsg, ok := cm.Last()
	if !ok || mailMsg.ToEmail != "dev@tum.de" || mailMsg.ActionURL == "" {
		t.Fatalf("expected verification email sent to dev@tum.de, got %+v", mailMsg)
	}
	confirmURL, err := url.Parse(mailMsg.ActionURL)
	if err != nil {
		t.Fatalf("parse confirm url: %v", err)
	}
	confRR := doWithCookies(h.srv, http.MethodGet, confirmURL.RequestURI(), nil, nil, nil)
	if confRR.Code != http.StatusFound || !strings.Contains(confRR.Header().Get("Location"), "student=verified") {
		t.Fatalf("student confirm = %d loc=%q", confRR.Code, confRR.Header().Get("Location"))
	}

	// GET /api/v1/me on the same GitHub OAuth account now shows verified student discount eligibility.
	meRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, cookies, nil)
	if meRR.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me = %d, body=%s", meRR.Code, meRR.Body.String())
	}
	var me struct {
		User struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
		Providers []string `json:"providers"`
		Student   struct {
			Verified    bool              `json:"verified"`
			UniEmail    string            `json:"uni_email"`
			Institution string            `json:"institution"`
			DiscountIDs map[string]string `json:"discount_ids"`
		} `json:"student"`
	}
	if err := json.Unmarshal(meRR.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if me.User.Email != "dev@gmail.com" || !me.Student.Verified || me.Student.UniEmail != "dev@tum.de" || me.Student.Institution != "Technical University of Munich" {
		t.Fatalf("expected OAuth personal account (dev@gmail.com) linked to verified dev@tum.de, got %+v", me)
	}
	if me.Student.DiscountIDs["monthly"] != DefaultDiscountStudentMonthlyID || me.Student.DiscountIDs["annual"] != DefaultDiscountStudentAnnualID {
		t.Fatalf("unexpected student discount IDs: %+v", me.Student.DiscountIDs)
	}
}
