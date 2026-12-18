package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/server"
)

func seedWave5EnterpriseOrg(t *testing.T, h *testHarness) (*User, []*http.Cookie, string) {
	t.Helper()
	now := h.clock.Now()
	admin, _, err := h.srv.store.UpsertUserByEmail(context.Background(), "admin@aero-enterprise.de", "Org Admin", now)
	if err != nil {
		t.Fatalf("UpsertUserByEmail: %v", err)
	}
	if err := h.srv.store.EnableTOTP(context.Background(), admin.ID, "JBSWY3DPEHPK3PXP", now.Unix()/totpPeriodSeconds, now); err != nil {
		t.Fatalf("EnableTOTP: %v", err)
	}
	adminSess, err := h.srv.store.CreateSessionWithMFA(context.Background(), admin.ID, "web", webSessionTTL, "totp", now)
	if err != nil {
		t.Fatalf("CreateSessionWithMFA: %v", err)
	}
	cookies := []*http.Cookie{{Name: sessionCookieName, Value: adminSess}}

	entWH := map[string]any{
		"event_id": "evt_w5_ent_1", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_w5_ent_1", "status": "completed", "subscription_id": "sub_w5_ent_1",
			"customer_id": "ctm_w5_1", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": admin.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "40000", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 4,
				"price":    map[string]any{"id": DefaultPriceEnterpriseMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(entWH, now); rr.Code != http.StatusOK {
		t.Fatalf("enterprise webhook = %d body=%s", rr.Code, rr.Body.String())
	}
	org, err := h.srv.store.GetUserOrganization(context.Background(), admin.ID)
	if err != nil {
		t.Fatalf("GetUserOrganization: %v", err)
	}
	return admin, cookies, org.ID
}

func TestWave5_OrgAuditExportAndPortalOnlySeparation(t *testing.T) {
	h, _ := newAccountHarness(t)
	_, adminCookies, orgID := seedWave5EnterpriseOrg(t, h)
	orig := map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}

	// Confirm 403 org_admin_portal_only desktop separation remains 100% preserved.
	trialRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/trial/start", map[string]string{"tier": "trial_pro"}, adminCookies, orig)
	if trialRR.Code != http.StatusForbidden {
		t.Fatalf("expected 403 org_admin_portal_only on trial start, got %d: %s", trialRR.Code, trialRR.Body.String())
	}

	// Perform org admin mutations (add seat, create managed seat, update settings) to populate hash-chained org_audit_log.
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/seats", map[string]string{"email": "eng1@aero-enterprise.de"}, adminCookies, orig); rr.Code != http.StatusCreated {
		t.Fatalf("add seat = %d: %s", rr.Code, rr.Body.String())
	}
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/managed-seats", map[string]any{"usernames": []string{"karl"}, "ttl_hours": 48}, adminCookies, orig); rr.Code != http.StatusCreated {
		t.Fatalf("create managed seat = %d: %s", rr.Code, rr.Body.String())
	}

	// Regular member seat cannot access /api/v1/org/audit/export -> 403 admin_role_required.
	member, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "eng1@aero-enterprise.de", "Eng 1", h.clock.Now())
	memberSess, _ := h.srv.store.CreateSessionWithMFA(context.Background(), member.ID, "web", webSessionTTL, "totp", h.clock.Now())
	memberCookies := []*http.Cookie{{Name: sessionCookieName, Value: memberSess}}
	if rr := doWithCookies(h.srv, http.MethodGet, "/api/v1/org/audit/export?format=json", nil, memberCookies, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 admin_role_required for member seat, got %d", rr.Code)
	}

	// Org Admin exports JSON audit log and verifies cryptographic SHA-256 hash chain.
	jsonRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/org/audit/export?format=json", nil, adminCookies, nil)
	if jsonRR.Code != http.StatusOK {
		t.Fatalf("JSON audit export = %d: %s", jsonRR.Code, jsonRR.Body.String())
	}
	var env server.AuditExportEnvelope
	if err := json.Unmarshal(jsonRR.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal audit export: %v", err)
	}
	if env.Schema != server.AuditExportSchema || !env.ChainValid || env.Count < 2 {
		t.Fatalf("unexpected audit envelope: %+v", env)
	}
	if err := server.VerifyAuditChain(env.Events); err != nil {
		t.Fatalf("VerifyAuditChain failed: %v", err)
	}
	if env.Events[0].ProjectID != orgID {
		t.Fatalf("expected org_id %s, got %s", orgID, env.Events[0].ProjectID)
	}

	// Org Admin exports CSV audit log.
	csvRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/org/audit/export?format=csv", nil, adminCookies, nil)
	if csvRR.Code != http.StatusOK {
		t.Fatalf("CSV audit export = %d: %s", csvRR.Code, csvRR.Body.String())
	}
	rows, err := csv.NewReader(bytes.NewReader(csvRR.Body.Bytes())).ReadAll()
	if err != nil || len(rows) < 3 || rows[0][0] != "seq" || rows[0][11] != "hash" {
		t.Fatalf("unexpected CSV rows (len=%d err=%v)", len(rows), err)
	}
}

func TestWave5_CIServiceTokensLTSPinAndSSOSCIMInLicenseAPI(t *testing.T) {
	h, _ := newAccountHarness(t)
	ssoPub, ssoPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h.srv.cfg.SSOAssertionVerifier = server.Ed25519SSOAssertionVerifier{
		ExpectedIssuer: "https://idp.aero.internal",
		PublicKey:      ssoPub,
	}
	h.srv.cfg.LTSPolicy = server.LTSPolicy{
		CurrentVersion:    "1.29.0",
		LTSChannel:        "2026.1-lts",
		SupportedVersions: []string{"1.29"},
	}

	_, adminCookies, _ := seedWave5EnterpriseOrg(t, h)
	orig := map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}

	// Mint CI service token with ci:sweep and scim:write scopes + LTS version pin 1.29.0.
	mintRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/ci-tokens", map[string]any{
		"name":           "gitlab-aero-runner",
		"scopes":         []string{"ci:sweep", "scim:write"},
		"pinned_version": "1.29.0",
		"ttl_hours":      48,
	}, adminCookies, orig)
	if mintRR.Code != http.StatusCreated {
		t.Fatalf("mint CI token = %d: %s", mintRR.Code, mintRR.Body.String())
	}
	var minted struct {
		Token  string           `json:"token"`
		Record OrgCITokenRecord `json:"record"`
	}
	if err := json.Unmarshal(mintRR.Body.Bytes(), &minted); err != nil {
		t.Fatal(err)
	}

	// Verify CI token with matching X-Nullpunkt-CI-Version -> 200 OK.
	verifyOK := doWithCookies(h.srv, http.MethodGet, "/api/v1/ci/verify", nil, nil, map[string]string{
		"Authorization":        "Bearer " + minted.Token,
		server.HeaderCIVersion: "1.29.0",
	})
	if verifyOK.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on CI verify, got %d: %s", verifyOK.Code, verifyOK.Body.String())
	}

	// Mismatched LTS version -> 409 Conflict.
	verifyBadVer := doWithCookies(h.srv, http.MethodGet, "/api/v1/ci/verify", nil, nil, map[string]string{
		"Authorization":        "Bearer " + minted.Token,
		server.HeaderCIVersion: "2.0.0",
	})
	if verifyBadVer.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on version pin mismatch, got %d", verifyBadVer.Code)
	}

	// Missing scope -> 403 Forbidden.
	verifyBadScope := doWithCookies(h.srv, http.MethodGet, "/api/v1/ci/verify?scope=signoff:verify", nil, nil, map[string]string{
		"Authorization":        "Bearer " + minted.Token,
		server.HeaderCIVersion: "1.29.0",
	})
	if verifyBadScope.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden on missing scope, got %d", verifyBadScope.Code)
	}

	// Use SCIM 2.0 hook with scim:write CI token to provision and then deprovision a user!
	scimHeaders := map[string]string{
		"Authorization":        "Bearer " + minted.Token,
		server.HeaderCIVersion: "1.29.0",
	}
	scimCreate := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/scim/v2/Users", server.SCIMUserResource{
		ExternalID:  "ext-42",
		UserName:    "scim.eng",
		DisplayName: "SCIM Engineer",
		Email:       "scim.eng@aero-enterprise.de",
		Active:      true,
	}, nil, scimHeaders)
	if scimCreate.Code != http.StatusCreated {
		t.Fatalf("SCIM create = %d: %s", scimCreate.Code, scimCreate.Body.String())
	}

	// Sign in via SSO assertion callback for scim.eng@aero-enterprise.de.
	now := h.clock.Now()
	wrongAudAssertion, err := server.MintEd25519SSOAssertion(ssoPriv, server.OIDCClaims{
		Issuer:    "https://idp.aero.internal",
		Audience:  "https://other-service.example",
		Subject:   "ext-42",
		Email:     "scim.eng@aero-enterprise.de",
		IssuedAt:  now.Format(time.RFC3339),
		ExpiresAt: now.Add(10 * time.Minute).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	ssoOriginHeaders := map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}
	if badRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/sso/callback", map[string]string{
		"assertion": string(wrongAudAssertion),
		"audience":  "https://other-service.example",
	}, nil, ssoOriginHeaders); badRR.Code != http.StatusUnauthorized {
		t.Fatalf("SEC-CORE-001: wrong audience must return 401, got %d: %s", badRR.Code, badRR.Body.String())
	}

	ssoAssertion, err := server.MintEd25519SSOAssertion(ssoPriv, server.OIDCClaims{
		Issuer:      "https://idp.aero.internal",
		Audience:    h.srv.cfg.PublicAPIBaseURL,
		Subject:     "ext-42",
		Email:       "scim.eng@aero-enterprise.de",
		DisplayName: "SCIM Engineer",
		IssuedAt:    now.Format(time.RFC3339),
		ExpiresAt:   now.Add(10 * time.Minute).Format(time.RFC3339),
		MFAVerified: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ssoRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/auth/sso/callback", map[string]string{
		"assertion": string(ssoAssertion),
	}, nil, ssoOriginHeaders)
	if ssoRR.Code != http.StatusOK || len(ssoRR.Result().Cookies()) == 0 {
		t.Fatalf("SSO callback = %d: %s", ssoRR.Code, ssoRR.Body.String())
	}
	ssoCookies := ssoRR.Result().Cookies()

	// Confirm user session works before SCIM deactivation.
	if meRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, ssoCookies, nil); meRR.Code != http.StatusOK {
		t.Fatalf("SSO /me before SCIM deactivate = %d", meRR.Code)
	}

	// SCIM PATCH active:false removes seat and kills active user sessions.
	scimDeact := doWithCookies(h.srv, http.MethodPatch, "/api/v1/org/scim/v2/Users/scim.eng@aero-enterprise.de", map[string]any{
		"active": false,
	}, nil, scimHeaders)
	if scimDeact.Code != http.StatusOK {
		t.Fatalf("SCIM deactivate = %d: %s", scimDeact.Code, scimDeact.Body.String())
	}
	if meRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, ssoCookies, nil); meRR.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after SCIM session revocation, got %d", meRR.Code)
	}

	// Revoke CI token -> subsequent verify returns 401.
	revRR := doWithCookies(h.srv, http.MethodDelete, "/api/v1/org/ci-tokens/"+minted.Record.TokenID, nil, adminCookies, orig)
	if revRR.Code != http.StatusOK {
		t.Fatalf("revoke CI token = %d: %s", revRR.Code, revRR.Body.String())
	}
	verifyRevoked := doWithCookies(h.srv, http.MethodGet, "/api/v1/ci/verify", nil, nil, scimHeaders)
	if verifyRevoked.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after CI token revocation, got %d", verifyRevoked.Code)
	}
}

func TestWave5_DelegatedEd25519PortalIssuanceAndChainVerification(t *testing.T) {
	h, _ := newAccountHarness(t)
	_, adminCookies, _ := seedWave5EnterpriseOrg(t, h)
	orig := map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}

	orgPub, orgPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, forgedPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	// Requesting max_seats > org.SeatLimit (4) must be rejected with 400.
	overCapRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/delegated-cert", map[string]any{
		"org_pub_key_b64": base64.StdEncoding.EncodeToString(orgPub),
		"max_seats":       5,
	}, adminCookies, orig)
	if overCapRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when max_seats > seat_limit, got %d: %s", overCapRR.Code, overCapRR.Body.String())
	}

	// Issue valid 2-seat air-gapped Master Org Certificate.
	issueRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/org/delegated-cert", map[string]any{
		"org_pub_key_b64": base64.StdEncoding.EncodeToString(orgPub),
		"max_seats":       2,
		"ttl_days":        30,
	}, adminCookies, orig)
	if issueRR.Code != http.StatusCreated {
		t.Fatalf("issue delegated cert = %d: %s", issueRR.Code, issueRR.Body.String())
	}
	var cert server.DelegatedOrgCert
	if err := json.Unmarshal(issueRR.Body.Bytes(), &cert); err != nil {
		t.Fatal(err)
	}

	rootPub := h.srv.cfg.SigningKey.Public().(ed25519.PublicKey)
	alloc, err := server.NewDelegatedSeatAllocator(cert, orgPriv, rootPub, h.clock.Now)
	if err != nil {
		t.Fatalf("NewDelegatedSeatAllocator: %v", err)
	}

	b1, err := alloc.AcquireLease("airgap-cad-01", 24*time.Hour)
	if err != nil {
		t.Fatalf("AcquireLease 1: %v", err)
	}
	if _, err := alloc.AcquireLease("airgap-cad-02", 24*time.Hour); err != nil {
		t.Fatalf("AcquireLease 2: %v", err)
	}
	// Seat N+1 (3rd concurrent workstation) rejected!
	if _, err := alloc.AcquireLease("airgap-cad-03", 24*time.Hour); !errors.Is(err, server.ErrDelegatedSeatCapExceeded) {
		t.Fatalf("expected ErrDelegatedSeatCapExceeded on seat 3, got %v", err)
	}

	// Verify valid bundle via HTTP endpoint.
	verOK := doWithCookies(h.srv, http.MethodPost, "/api/v1/delegated-seat/verify", map[string]any{"bundle": b1}, nil, nil)
	if verOK.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on valid bundle verify, got %d: %s", verOK.Code, verOK.Body.String())
	}

	// Tampered max_seats cap rejected (422).
	tamperedCap := b1
	tamperedCap.OrgCert.Claims.MaxSeats = 10
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/delegated-seat/verify", map[string]any{"bundle": tamperedCap}, nil, nil); rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on tampered max_seats, got %d", rr.Code)
	}

	// Forged intermediate key signature rejected (422).
	forgedBundle := b1
	badSig := ed25519.Sign(forgedPriv, []byte("forged"))
	forgedBundle.Lease.OrgSignatureB64 = base64.StdEncoding.EncodeToString(badSig)
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/delegated-seat/verify", map[string]any{"bundle": forgedBundle}, nil, nil); rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on forged intermediate key, got %d", rr.Code)
	}
}
