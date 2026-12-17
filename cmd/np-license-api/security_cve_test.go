package main

import (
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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

func TestCVE001_UntrustedOrgIDBlocked(t *testing.T) {
	h, _ := newAccountHarness(t)
	now := h.clock.Now()

	victim, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "victim@corp.de", "Victim", now)
	attacker, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "attacker@evil.example", "Attacker", now)

	// Victim purchases legitimate Enterprise org.
	victimWH := map[string]any{
		"event_id": "evt_cve1_v", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_cve1_v", "status": "completed", "subscription_id": "sub_cve1_v",
			"customer_id": "ctm_v", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": victim.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "40000", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 4,
				"price":    map[string]any{"id": DefaultPriceEnterpriseMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(victimWH, now); rr.Code != http.StatusOK {
		t.Fatalf("victim enterprise webhook failed: %d", rr.Code)
	}
	victimOrg, err := h.srv.store.GetUserOrganization(context.Background(), victim.ID)
	if err != nil {
		t.Fatalf("victim org missing: %v", err)
	}

	// 1. Attacker buys 25 EUR Pro while injecting victim's org_id in custom_data -> must stay Pro, NOT Enterprise!
	proAttackWH := map[string]any{
		"event_id": "evt_cve1_p", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_cve1_p", "status": "completed", "subscription_id": "sub_cve1_p",
			"customer_id": "ctm_a", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": attacker.ID, "org_id": victimOrg.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "2500", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 1,
				"price":    map[string]any{"id": DefaultPriceProMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(proAttackWH, now); rr.Code != http.StatusOK {
		t.Fatalf("pro webhook failed: %d", rr.Code)
	}
	entA, _ := h.srv.store.ResolveUserEntitlement(context.Background(), attacker.ID, now)
	if entA.Tier != license.TierPro || entA.OrgID != "" || entA.ServerEnabled {
		t.Fatalf("CVE-001 bypass: Pro checkout with org_id escalated to %+v", entA)
	}

	// 2. Attacker buys Enterprise while injecting victim's org_id -> must NOT hijack victim's org!
	entAttackWH := map[string]any{
		"event_id": "evt_cve1_e", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_cve1_e", "status": "completed", "subscription_id": "sub_cve1_e",
			"customer_id": "ctm_a", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": attacker.ID, "org_id": victimOrg.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "40000", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 4,
				"price":    map[string]any{"id": DefaultPriceEnterpriseMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(entAttackWH, now); rr.Code != http.StatusOK {
		t.Fatalf("attacker enterprise webhook failed: %d", rr.Code)
	}
	attackerOrg, err := h.srv.store.GetUserOrganization(context.Background(), attacker.ID)
	if err != nil {
		t.Fatalf("attacker org missing: %v", err)
	}
	if attackerOrg.ID == victimOrg.ID {
		t.Fatalf("CVE-001 hijack: attacker took over victim org %s", victimOrg.ID)
	}
}

func TestCVE003_CSRFAndCORSHardening(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	srv, err := NewServer(Config{
		DatabaseDSN:         filepath.Join(t.TempDir(), "csrf.db"),
		SigningKey:          priv,
		PaddleWebhookSecret: "pdl_ntfset_csrf_test", // gitleaks:allow synthetic test secret
		CORSAllowedOrigins:  []string{"*", "https://nullpunkt.xenoo.dev"},
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	// 1. Wildcard "*" in CORSAllowedOrigins must NOT reflect arbitrary origin with credentials.
	rrWild := doWithCookies(srv, http.MethodGet, "/healthz", nil, nil, map[string]string{"Origin": "https://evil.example"})
	if rrWild.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("CVE-003: wildcard CORS reflected untrusted origin %q", rrWild.Header().Get("Access-Control-Allow-Origin"))
	}
	// 2. AllowLocalhostDev defaults to false!
	rrLocal := doWithCookies(srv, http.MethodGet, "/healthz", nil, nil, map[string]string{"Origin": "http://localhost:3000"})
	if rrLocal.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("CVE-003: localhost CORS allowed by default: %q", rrLocal.Header().Get("Access-Control-Allow-Origin"))
	}

	// 3. CSRF guard rejects cross-origin, cross-site Sec-Fetch-Site, and non-JSON text/plain POSTs.
	u, _, _ := srv.store.UpsertUserByEmail(context.Background(), "csrf@example.com", "CSRF", time.Now().UTC())
	tok, _ := srv.store.CreateSession(context.Background(), u.ID, "web", webSessionTTL, time.Now().UTC())
	cookies := []*http.Cookie{{Name: sessionCookieName, Value: tok}}

	badOrig := doWithCookies(srv, http.MethodDelete, "/api/v1/me", nil, cookies, map[string]string{"Origin": "https://sub.xenoo.dev"})
	if badOrig.Code != http.StatusForbidden {
		t.Fatalf("CVE-003: untrusted Origin DELETE /me = %d, want 403", badOrig.Code)
	}
	badSFS := doWithCookies(srv, http.MethodDelete, "/api/v1/me", nil, cookies, map[string]string{"Sec-Fetch-Site": "same-site"})
	if badSFS.Code != http.StatusForbidden {
		t.Fatalf("CVE-003: same-site Sec-Fetch-Site DELETE /me = %d, want 403", badSFS.Code)
	}
	reqPlain := httptest.NewRequest(http.MethodPost, "/api/v1/trial/start", strings.NewReader(`{"tier":"trial_pro"}`))
	reqPlain.Header.Set("Origin", "https://nullpunkt.xenoo.dev")
	reqPlain.Header.Set("Content-Type", "text/plain")
	reqPlain.AddCookie(cookies[0])
	rrPlain := httptest.NewRecorder()
	srv.ServeHTTP(rrPlain, reqPlain)
	if rrPlain.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("CVE-003: text/plain POST /trial/start = %d, want 415", rrPlain.Code)
	}
}

func TestCVE004_OAuthUnverifiedEmailRejected(t *testing.T) {
	mockOAuth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/userinfo":
			_, _ = w.Write([]byte(`{"sub":"g123","email":"victim@corp.de","email_verified":false,"name":"Spoof"}`))
		case "/user":
			_, _ = w.Write([]byte(`{"id":42,"email":"victim@corp.de","login":"spoof"}`))
		case "/user/emails":
			_, _ = w.Write([]byte(`[{"email":"victim@corp.de","primary":true,"verified":false}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockOAuth.Close()

	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	srv, err := NewServer(Config{
		DatabaseDSN:         filepath.Join(t.TempDir(), "oauth.db"),
		SigningKey:          priv,
		PaddleWebhookSecret: "pdl_ntfset_oauth_test", // gitleaks:allow synthetic test secret
		GitHubAPIBaseURL:    mockOAuth.URL,
		GoogleUserInfoURL:   mockOAuth.URL + "/userinfo",
		OAuthHTTPClient:     mockOAuth.Client(),
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	if _, _, _, err := srv.fetchGoogleProfile(context.Background(), "tok"); err == nil {
		t.Fatal("CVE-004: Google profile with email_verified=false must be rejected")
	}
	if _, _, _, err := srv.fetchGitHubProfile(context.Background(), "tok"); err == nil {
		t.Fatal("CVE-004: GitHub profile with unverified /user/emails must be rejected")
	}
}

func TestCVE005_LoopbackRedirectAndPKCEBounds(t *testing.T) {
	badRedirects := []string{
		"http://127.0.0.1/callback",
		"http://user:pass@127.0.0.1:8080/callback",
		"http://127.0.0.1:8080/other",
		"http://127.0.0.1:8080/callback?foo=bar",
		"http://127.0.0.1:8080/callback#frag",
		"https://127.0.0.1:8080/callback",
		"http://evil.com:8080/callback",
	}
	for _, r := range badRedirects {
		if isValidLoopbackRedirect(r) {
			t.Errorf("CVE-005: isValidLoopbackRedirect(%q) = true, want false", r)
		}
	}
	if !isValidLoopbackRedirect("http://127.0.0.1:41234/callback") {
		t.Error("valid loopback redirect rejected")
	}

	h, _ := newAccountHarness(t)
	now := h.clock.Now()
	u, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "pkce@example.com", "PKCE", now)
	shortVerifier := "short_verifier"
	sum := sha256.Sum256([]byte(shortVerifier))
	chal := base64.RawURLEncoding.EncodeToString(sum[:])
	code, err := h.srv.store.CreateDesktopAuthCode(context.Background(), u.ID, chal, "http://127.0.0.1:5000/callback", now)
	if err != nil {
		t.Fatalf("CreateDesktopAuthCode: %v", err)
	}
	if _, err := h.srv.store.ConsumeDesktopAuthCode(context.Background(), code, shortVerifier, "http://127.0.0.1:5000/callback", now); err == nil {
		t.Fatal("CVE-005: verifier shorter than 43 chars must be rejected")
	}
}

func TestAuditF01_AdjustmentRevokesAccountEntitlementAndOrg(t *testing.T) {
	h, _ := newAccountHarness(t)
	now := h.clock.Now()
	ctx := context.Background()

	// 1. Account-linked Pro annual subscription -> refund must revoke account_entitlements too.
	proUser, _, _ := h.srv.store.UpsertUserByEmail(ctx, "refund-pro@example.com", "Pro", now)
	proWH := map[string]any{
		"event_id": "evt_f01_pro", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_f01_pro", "status": "completed", "subscription_id": "sub_f01_pro",
			"customer_id": "ctm_f01_p", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": proUser.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "24000", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 1,
				"price":    map[string]any{"id": DefaultPriceProAnnualID, "billing_cycle": map[string]any{"interval": "year", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(proWH, now); rr.Code != http.StatusOK {
		t.Fatalf("pro webhook = %d", rr.Code)
	}
	entBefore, err := h.srv.store.ResolveUserEntitlementForApp(ctx, proUser.ID, license.BundleStandard, true, now)
	if err != nil || entBefore.Status != "active" || entBefore.PaidMonthsTotal != 12 || entBefore.PerpetualMaxBuildDate == nil {
		t.Fatalf("expected active 12m perpetual entitlement before refund, got err=%v ent=%+v", err, entBefore)
	}

	proAdj := map[string]any{
		"event_id": "evt_f01_pro_adj", "event_type": "adjustment.updated", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "adj_f01_pro", "action": "refund", "status": "approved",
			"transaction_id": "txn_f01_pro", "subscription_id": "sub_f01_pro",
		},
	}
	if rr := h.postSignedWebhook(proAdj, now); rr.Code != http.StatusOK {
		t.Fatalf("pro refund webhook = %d", rr.Code)
	}
	entAfter, err := h.srv.store.ResolveUserEntitlementForApp(ctx, proUser.ID, license.BundleStandard, true, now)
	if err != nil {
		t.Fatalf("ResolveUserEntitlementForApp after refund: %v", err)
	}
	if entAfter.Status != "revoked" || entAfter.PaidMonthsTotal != 0 || entAfter.PerpetualMaxBuildDate != nil {
		t.Fatalf("F-01 bypass: refunded Pro account_entitlements stayed %+v", entAfter)
	}

	// 2. Enterprise org subscription -> chargeback must revoke organizations row so members lose access.
	owner, _, _ := h.srv.store.UpsertUserByEmail(ctx, "owner-f01@corp.de", "Owner", now)
	member, _, _ := h.srv.store.UpsertUserByEmail(ctx, "member-f01@corp.de", "Member", now)
	entWH := map[string]any{
		"event_id": "evt_f01_ent", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_f01_ent", "status": "completed", "subscription_id": "sub_f01_ent",
			"customer_id": "ctm_f01_e", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": owner.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "40000", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 4,
				"price":    map[string]any{"id": DefaultPriceEnterpriseMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(entWH, now); rr.Code != http.StatusOK {
		t.Fatalf("enterprise webhook = %d", rr.Code)
	}
	org, err := h.srv.store.GetUserOrganization(ctx, owner.ID)
	if err != nil {
		t.Fatalf("GetUserOrganization: %v", err)
	}
	if _, err := h.srv.store.AddOrgSeat(ctx, org.ID, member.Email, now); err != nil {
		t.Fatalf("AddOrgSeat: %v", err)
	}
	memBefore, err := h.srv.store.ResolveUserEntitlement(ctx, member.ID, now)
	if err != nil || memBefore.Tier != license.TierEnterprise || memBefore.Status != "active" {
		t.Fatalf("expected active enterprise member before chargeback, got err=%v ent=%+v", err, memBefore)
	}

	entAdj := map[string]any{
		"event_id": "evt_f01_ent_adj", "event_type": "adjustment.updated", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "adj_f01_ent", "action": "chargeback", "status": "approved",
			"transaction_id": "txn_f01_ent", "subscription_id": "sub_f01_ent",
		},
	}
	if rr := h.postSignedWebhook(entAdj, now); rr.Code != http.StatusOK {
		t.Fatalf("enterprise chargeback webhook = %d", rr.Code)
	}
	memAfter, err := h.srv.store.ResolveUserEntitlement(ctx, member.ID, now)
	if err != nil {
		t.Fatalf("ResolveUserEntitlement after chargeback: %v", err)
	}
	if memAfter.Status == "active" || memAfter.Tier == license.TierEnterprise {
		t.Fatalf("F-01 bypass: enterprise member kept active entitlement after chargeback: %+v", memAfter)
	}

	// F-02: Delayed subscription.updated with status=active must NOT un-revoke the organization.
	subUpd := map[string]any{
		"event_id": "evt_f02_sub_upd", "event_type": "subscription.updated", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "sub_f01_ent", "status": "active",
			"items": []map[string]any{{
				"quantity": 10,
				"price":    map[string]any{"id": DefaultPriceEnterpriseMonthlyID},
			}},
		},
	}
	if rr := h.postSignedWebhook(subUpd, now); rr.Code != http.StatusOK {
		t.Fatalf("delayed subscription.updated = %d", rr.Code)
	}
	memAfterDelayed, err := h.srv.store.ResolveUserEntitlement(ctx, member.ID, now)
	if err != nil {
		t.Fatalf("ResolveUserEntitlement after delayed update: %v", err)
	}
	if memAfterDelayed.Status == "active" || memAfterDelayed.Tier == license.TierEnterprise {
		t.Fatalf("F-02 bypass: delayed subscription.updated un-revoked org: %+v", memAfterDelayed)
	}
}

func TestAuditF03_PaymentFailureCapsOnlineNplicDates(t *testing.T) {
	h, _ := newAccountHarness(t)
	now := h.clock.Now()

	// Create a monthly Pro subscription (DB valid_until = now + 35d, > 30d online cap).
	initWH := map[string]any{
		"event_id": "evt_f03_init", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_f03_init", "status": "completed", "subscription_id": "sub_f03_1",
			"customer_id": "ctm_f03", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"details": map[string]any{"totals": map[string]any{"grand_total": "2500", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 1,
				"price":    map[string]any{"id": DefaultPriceProMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(initWH, now); rr.Code != http.StatusOK {
		t.Fatalf("init webhook = %d", rr.Code)
	}
	claimRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/checkout/claim",
		map[string]any{"txn_id": "txn_f03_init", "confirm": true}, nil, nil)
	if claimRR.Code != http.StatusOK {
		t.Fatalf("claim = %d body=%s", claimRR.Code, claimRR.Body.String())
	}
	var claimResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(claimRR.Body.Bytes(), &claimResp)

	// Trigger subscription.past_due -> handlePaymentFailure re-signs last_signed_nplic.
	failWH := map[string]any{
		"event_id": "evt_f03_fail", "event_type": "subscription.past_due", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{"id": "sub_f03_1", "status": "past_due"},
	}
	if rr := h.postSignedWebhook(failWH, now); rr.Code != http.StatusOK {
		t.Fatalf("past_due webhook = %d", rr.Code)
	}

	refRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/license/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + claimResp.Token})
	if refRR.Code != http.StatusOK {
		t.Fatalf("license refresh = %d body=%s", refRR.Code, refRR.Body.String())
	}
	var refResp struct {
		LicenseNplic string `json:"license_nplic"`
	}
	_ = json.Unmarshal(refRR.Body.Bytes(), &refResp)

	st := license.VerifyBytes([]byte(refResp.LicenseNplic), license.VerifyOptions{
		Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: h.keyring,
	})
	if st.Code != license.CodeOK || st.Payload == nil {
		t.Fatalf("expected valid past_due .nplic, got %+v", st)
	}
	if st.Payload.PaymentStatus != "past_due" {
		t.Fatalf("expected PaymentStatus=past_due, got %q", st.Payload.PaymentStatus)
	}
	validTime, err := time.Parse(time.RFC3339, st.Payload.ValidUntil)
	if err != nil {
		t.Fatalf("parse ValidUntil: %v", err)
	}
	maxExpected := now.UTC().Truncate(time.Second).Add(maxOnlineNplicWindow)
	if validTime.After(maxExpected) {
		t.Fatalf("F-03 bypass: past_due .nplic ValidUntil=%s exceeds 30d cap %s", validTime.Format(time.RFC3339), maxExpected.Format(time.RFC3339))
	}
}
