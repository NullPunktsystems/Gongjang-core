package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

func TestAdminFailClosedAndGiftInfiniteLifecycle(t *testing.T) {
	h, cm := newAccountHarness(t)
	now := h.clock.Now()

	adminUser, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "founder@xenoo.dev", "Founder", now)
	normalUser, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "guest@example.com", "Guest", now)
	if err := h.srv.store.EnableTOTP(context.Background(), adminUser.ID, "JBSWY3DPEHPK3PXP", now.Unix()/totpPeriodSeconds, now); err != nil {
		t.Fatalf("enable super-admin totp: %v", err)
	}
	adminSess, _ := h.srv.store.CreateSessionWithMFA(context.Background(), adminUser.ID, "web", webSessionTTL, "totp", now)
	normalSess, _ := h.srv.store.CreateSession(context.Background(), normalUser.ID, "web", webSessionTTL, now)
	normalRef, _ := h.srv.store.CreateSession(context.Background(), normalUser.ID, "desktop_refresh", desktopRefreshTTL, now)
	founderRef, _ := h.srv.store.CreateSession(context.Background(), adminUser.ID, "desktop_refresh", desktopRefreshTTL, now)

	adminCookies := []*http.Cookie{{Name: sessionCookieName, Value: adminSess}}
	normalCookies := []*http.Cookie{{Name: sessionCookieName, Value: normalSess}}
	origHeaders := map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}

	// 1. Fail-closed when NP_ADMIN_EMAILS is empty: even founder@xenoo.dev gets 403!
	if rr := doWithCookies(h.srv, http.MethodGet, "/api/v1/admin/users", nil, adminCookies, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("empty AdminEmails must fail closed with 403, got %d", rr.Code)
	}

	// Enable founder@xenoo.dev as admin.
	h.srv.adminEmails["founder@xenoo.dev"] = struct{}{}

	// 2. Non-admin gets 403 on all admin routes and is_admin == false on /api/v1/me.
	if rr := doWithCookies(h.srv, http.MethodGet, "/api/v1/admin/users", nil, normalCookies, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("non-admin /admin/users = %d, want 403", rr.Code)
	}
	if rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/admin/users/"+normalUser.ID+"/gift",
		map[string]any{"tier": "pro", "duration_days": 30}, normalCookies, origHeaders); rr.Code != http.StatusForbidden {
		t.Fatalf("non-admin /admin/users/gift = %d, want 403", rr.Code)
	}
	if rr := doWithCookies(h.srv, http.MethodGet, "/api/v1/admin/audit", nil, normalCookies, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("non-admin /admin/audit = %d, want 403", rr.Code)
	}
	meNorm := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, normalCookies, nil)
	var meNormResp struct {
		IsAdmin bool `json:"is_admin"`
	}
	_ = json.Unmarshal(meNorm.Body.Bytes(), &meNormResp)
	if meNormResp.IsAdmin {
		t.Fatal("non-admin must have is_admin=false")
	}

	// 3. Admin grants +30d Pro gift with custom message + Brevo email to normalUser.
	giftRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/admin/users/"+normalUser.ID+"/gift", map[string]any{
		"app_id":        license.BundleStandard,
		"tier":          license.TierPro,
		"duration_days": 30,
		"infinite":      false,
		"message":       "Thanks for testing Nullpunkt!",
		"send_email":    true,
	}, adminCookies, origHeaders)
	if giftRR.Code != http.StatusOK {
		t.Fatalf("admin grant gift = %d, body=%s", giftRR.Code, giftRR.Body.String())
	}
	var giftResp struct {
		OK   bool       `json:"ok"`
		Gift GiftRecord `json:"gift"`
	}
	_ = json.Unmarshal(giftRR.Body.Bytes(), &giftResp)
	if !giftResp.OK || giftResp.Gift.ID == "" {
		t.Fatalf("unexpected gift response: %+v", giftResp)
	}
	if msg, ok := cm.Last(); !ok || msg.ToEmail != "guest@example.com" {
		t.Fatalf("expected gift notification email to guest@example.com, got %+v", msg)
	}

	// Desktop refresh delivers signed .nplic containing GiftID + GiftMessage + GiftDays.
	refRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + normalRef})
	if refRR.Code != http.StatusOK {
		t.Fatalf("guest desktop refresh = %d, body=%s", refRR.Code, refRR.Body.String())
	}
	var refBody struct {
		LicenseNplic string `json:"license_nplic"`
	}
	_ = json.Unmarshal(refRR.Body.Bytes(), &refBody)
	st := license.VerifyBytes([]byte(refBody.LicenseNplic), license.VerifyOptions{
		Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: h.keyring,
	})
	if st.Code != license.CodeOK || !st.HasGift() || st.Payload.GiftID != giftResp.Gift.ID || st.Payload.GiftMessage != "Thanks for testing Nullpunkt!" || st.Payload.GiftDays != 30 {
		t.Fatalf("gifted .nplic payload mismatch: %+v", st)
	}

	// Ack gift via desktop Bearer token -> clears pending_gift on /api/v1/me.
	ackRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/gifts/"+giftResp.Gift.ID+"/ack", nil, nil,
		map[string]string{"Authorization": "Bearer " + normalRef})
	if ackRR.Code != http.StatusOK {
		t.Fatalf("ack gift = %d, body=%s", ackRR.Code, ackRR.Body.String())
	}
	meAfterAck := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, normalCookies, nil)
	var meAckBody struct {
		PendingGift any `json:"pending_gift"`
	}
	_ = json.Unmarshal(meAfterAck.Body.Bytes(), &meAckBody)
	if meAckBody.PendingGift != nil {
		t.Fatalf("expected pending_gift=nil after ack, got %+v", meAckBody.PendingGift)
	}

	// 4. Founder self-grants Infinite Access -> survives +200d time travel on rolling 30d refresh.
	infRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/admin/users/"+adminUser.ID+"/gift", map[string]any{
		"app_id":   license.BundleStandard,
		"tier":     license.TierPro,
		"infinite": true,
		"message":  "Founder Lifetime Access",
	}, adminCookies, origHeaders)
	if infRR.Code != http.StatusOK {
		t.Fatalf("founder infinite grant = %d, body=%s", infRR.Code, infRR.Body.String())
	}
	future := h.clock.Advance(200 * 24 * time.Hour)
	// Refresh founder token (re-issue desktop_refresh since 90d TTL expired after 200d).
	founderRef2, _ := h.srv.store.CreateSession(context.Background(), adminUser.ID, "desktop_refresh", desktopRefreshTTL, future)
	_ = founderRef
	fRef := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + founderRef2})
	if fRef.Code != http.StatusOK {
		t.Fatalf("founder future refresh = %d, body=%s", fRef.Code, fRef.Body.String())
	}
	var fBody struct {
		LicenseNplic string `json:"license_nplic"`
	}
	_ = json.Unmarshal(fRef.Body.Bytes(), &fBody)
	stInf := license.VerifyBytes([]byte(fBody.LicenseNplic), license.VerifyOptions{
		Now: future, BuildTime: now, Keyring: h.keyring,
	})
	if stInf.Code != license.CodeOK || !stInf.IsInfinite() || stInf.Payload.PerpetualMaxBuildDate == nil {
		t.Fatalf("founder infinite rolling .nplic failed: %+v", stInf)
	}
	infValid, err := time.Parse(time.RFC3339, stInf.Payload.ValidUntil)
	if err != nil {
		t.Fatalf("parse infinite ValidUntil: %v", err)
	}
	if infValid.After(future.Add(30*24*time.Hour + time.Minute)) {
		t.Fatalf("infinite .nplic ValidUntil = %v exceeds 30d cap from %v", infValid, future)
	}
	if infPerp, err := time.Parse(time.RFC3339, *stInf.Payload.PerpetualMaxBuildDate); err != nil || infPerp.After(infValid) {
		t.Fatalf("infinite PerpetualMaxBuildDate = %q must be <= ValidUntil %q", *stInf.Payload.PerpetualMaxBuildDate, stInf.Payload.ValidUntil)
	}

	// 5. Admin revokes guest entitlement + audit log records all actions (re-auth admin session after +200d advance).
	adminSess2, _ := h.srv.store.CreateSessionWithMFA(context.Background(), adminUser.ID, "web", webSessionTTL, "totp", future)
	adminCookies2 := []*http.Cookie{{Name: sessionCookieName, Value: adminSess2}}
	revRR := doWithCookies(h.srv, http.MethodDelete, "/api/v1/admin/users/"+normalUser.ID+"/entitlement?app_id=bundle:standard", nil, adminCookies2, origHeaders)
	if revRR.Code != http.StatusOK {
		t.Fatalf("admin revoke entitlement = %d, body=%s", revRR.Code, revRR.Body.String())
	}
	audRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/admin/audit", nil, adminCookies2, nil)
	if audRR.Code != http.StatusOK {
		t.Fatalf("admin audit = %d", audRR.Code)
	}
	var audBody struct {
		Audit []AuditLogRecord `json:"audit"`
	}
	_ = json.Unmarshal(audRR.Body.Bytes(), &audBody)
	if len(audBody.Audit) < 3 {
		t.Fatalf("expected >= 3 audit log entries, got %d", len(audBody.Audit))
	}

	// 6. Verify GET /api/v1/admin/users emits strict snake_case JSON keys (app_id, tier, valid_until, infinite, trial.status).
	_ = h.srv.store.EnsureAutoTrial(context.Background(), normalUser.ID, future)
	usersRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/admin/users", nil, adminCookies2, nil)
	if usersRR.Code != http.StatusOK {
		t.Fatalf("admin list users = %d, body=%s", usersRR.Code, usersRR.Body.String())
	}
	var rawUsers struct {
		Users []struct {
			Email        string                   `json:"email"`
			Trial        map[string]any           `json:"trial"`
			Entitlements []map[string]any         `json:"entitlements"`
		} `json:"users"`
	}
	if err := json.Unmarshal(usersRR.Body.Bytes(), &rawUsers); err != nil {
		t.Fatalf("decode admin users: %v", err)
	}
	foundFounder, foundGuestTrial := false, false
	for _, u := range rawUsers.Users {
		if u.Email == "founder@xenoo.dev" && len(u.Entitlements) > 0 {
			ent := u.Entitlements[0]
			if _, ok := ent["AppID"]; ok {
				t.Fatalf("unexpected PascalCase AppID key in admin users entitlement: %+v", ent)
			}
			if ent["app_id"] != license.BundleStandard || ent["tier"] != license.TierPro || ent["infinite"] != true || ent["valid_until"] == "" {
				t.Fatalf("expected snake_case entitlement keys, got %+v", ent)
			}
			foundFounder = true
		}
		if u.Email == "guest@example.com" && u.Trial != nil {
			if u.Trial["status"] != "active" || u.Trial["tier"] != license.TierTrialPro {
				t.Fatalf("expected trial.status=active, got %+v", u.Trial)
			}
			foundGuestTrial = true
		}
	}
	if !foundFounder || !foundGuestTrial {
		t.Fatalf("missing expected users in /admin/users: foundFounder=%v foundGuestTrial=%v", foundFounder, foundGuestTrial)
	}
}

func TestCapOnlineNplicDates(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 500_000_000, time.UTC)
	nowSec := now.UTC().Truncate(time.Second)
	strPtr := func(s string) *string { return &s }
	daysFromNow := func(d int) string {
		return nowSec.Add(time.Duration(d) * 24 * time.Hour).Format(time.RFC3339)
	}

	cases := []struct {
		name            string
		validUntil      string
		perpMax         *string
		billingInterval string
		isInfinite      bool
		wantValid       string
		wantPerp        *string
	}{
		{
			name:            "annual_within_375d_keeps_full_paid_year_and_perpetual",
			validUntil:      daysFromNow(365),
			perpMax:         strPtr(daysFromNow(365)),
			billingInterval: "year",
			wantValid:       daysFromNow(365),
			wantPerp:        strPtr(daysFromNow(365)),
		},
		{
			name:            "annual_370d_alias_yearly_keeps_full_paid_year",
			validUntil:      daysFromNow(370),
			perpMax:         strPtr(daysFromNow(370)),
			billingInterval: "YEARLY",
			wantValid:       daysFromNow(370),
			wantPerp:        strPtr(daysFromNow(370)),
		},
		{
			name:            "annual_over_375d_clamped_strictly_to_375d",
			validUntil:      daysFromNow(450),
			perpMax:         strPtr(daysFromNow(450)),
			billingInterval: "annual",
			wantValid:       daysFromNow(375),
			wantPerp:        strPtr(daysFromNow(375)),
		},
		{
			name:            "monthly_within_30d_preserved",
			validUntil:      daysFromNow(25),
			perpMax:         nil,
			billingInterval: "month",
			wantValid:       daysFromNow(25),
			wantPerp:        nil,
		},
		{
			name:            "monthly_over_30d_clamped_to_30d_with_perpetual",
			validUntil:      daysFromNow(45),
			perpMax:         strPtr(daysFromNow(45)),
			billingInterval: "month",
			wantValid:       daysFromNow(30),
			wantPerp:        strPtr(daysFromNow(30)),
		},
		{
			name:            "online_infinite_clamped_to_30d_even_if_flagged_annual",
			validUntil:      daysFromNow(500),
			perpMax:         strPtr(daysFromNow(500)),
			billingInterval: "year",
			isInfinite:      true,
			wantValid:       daysFromNow(30),
			wantPerp:        strPtr(daysFromNow(30)),
		},
		{
			name:            "sentinel_9999_date_fails_closed_to_30d",
			validUntil:      "9999-12-31T23:59:59Z",
			perpMax:         strPtr("9999-12-31T23:59:59Z"),
			billingInterval: "year",
			wantValid:       daysFromNow(30),
			wantPerp:        strPtr(daysFromNow(30)),
		},
		{
			name:            "empty_valid_until_fails_closed_to_30d",
			validUntil:      "",
			perpMax:         nil,
			billingInterval: "year",
			wantValid:       daysFromNow(30),
			wantPerp:        nil,
		},
		{
			name:            "unknown_or_empty_interval_fails_closed_to_30d",
			validUntil:      daysFromNow(180),
			perpMax:         strPtr(daysFromNow(180)),
			billingInterval: "",
			wantValid:       daysFromNow(30),
			wantPerp:        strPtr(daysFromNow(30)),
		},
		{
			name:            "trial_14d_preserved_without_extending",
			validUntil:      daysFromNow(14),
			perpMax:         nil,
			billingInterval: "",
			wantValid:       daysFromNow(14),
			wantPerp:        nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotValid, gotPerp := capOnlineNplicDates(tc.validUntil, tc.perpMax, tc.billingInterval, tc.isInfinite, now)
			if gotValid != tc.wantValid {
				t.Fatalf("ValidUntil = %q, want %q", gotValid, tc.wantValid)
			}
			if tc.wantPerp == nil {
				if gotPerp != nil {
					t.Fatalf("PerpetualMaxBuildDate = %q, want nil", *gotPerp)
				}
			} else {
				if gotPerp == nil || *gotPerp != *tc.wantPerp {
					got := "<nil>"
					if gotPerp != nil {
						got = *gotPerp
					}
					t.Fatalf("PerpetualMaxBuildDate = %q, want %q", got, *tc.wantPerp)
				}
			}
		})
	}
}

func TestAnnualVsMonthlyAndInfiniteNplicCaps(t *testing.T) {
	h, _ := newAccountHarness(t)
	now := h.clock.Now()
	nowSec := now.UTC().Truncate(time.Second)

	verifyNplic := func(t *testing.T, raw string) *license.Payload {
		t.Helper()
		st := license.VerifyBytes([]byte(raw), license.VerifyOptions{
			Now: now, BuildTime: now, Keyring: h.keyring,
		})
		if st.Code != license.CodeOK || st.Payload == nil {
			t.Fatalf(".nplic verify failed: %+v", st)
		}
		return st.Payload
	}

	// 1. Paid annual subscription via Paddle webhook (300 EUR/yr) -> full 370d paid year + perpetual fallback
	// across checkout claim, legacy /api/v1/license/refresh, /api/v1/desktop/refresh, and /api/v1/me.
	annualUser, _, err := h.srv.store.UpsertUserByEmail(context.Background(), "annual@example.com", "Annual", now)
	if err != nil {
		t.Fatalf("create annual user: %v", err)
	}
	annWebhook := makeTxnWebhook("evt_ann_cap_1", "txn_ann_cap_1", "sub_ann_cap_1", "completed", "year", "30000", now)
	annWebhook["data"].(map[string]any)["custom_data"] = map[string]any{"user_id": annualUser.ID}
	if rr := h.postSignedWebhook(annWebhook, now); rr.Code != http.StatusOK {
		t.Fatalf("annual webhook = %d, body=%s", rr.Code, rr.Body.String())
	}

	claimRR := h.doJSON(http.MethodPost, "/api/v1/checkout/claim", map[string]any{"txn_id": "txn_ann_cap_1"}, nil, "")
	if claimRR.Code != http.StatusOK {
		t.Fatalf("annual claim = %d, body=%s", claimRR.Code, claimRR.Body.String())
	}
	var claimBody claimCheckoutResponse
	if err := json.Unmarshal(claimRR.Body.Bytes(), &claimBody); err != nil {
		t.Fatalf("decode annual claim: %v", err)
	}
	wantAnnualExp := nowSec.Add(370 * 24 * time.Hour).Format(time.RFC3339)
	claimPl := verifyNplic(t, claimBody.LicenseNplic)
	if claimPl.ValidUntil != wantAnnualExp {
		t.Fatalf("annual claim .nplic ValidUntil = %q, want %q", claimPl.ValidUntil, wantAnnualExp)
	}
	if claimPl.PerpetualMaxBuildDate == nil || *claimPl.PerpetualMaxBuildDate != wantAnnualExp {
		t.Fatalf("annual claim .nplic PerpetualMaxBuildDate = %v, want %q", claimPl.PerpetualMaxBuildDate, wantAnnualExp)
	}

	legacyRefRR := h.doJSON(http.MethodPost, "/api/v1/license/refresh", nil,
		map[string]string{"Authorization": "Bearer " + claimBody.Token}, "")
	if legacyRefRR.Code != http.StatusOK {
		t.Fatalf("annual legacy refresh = %d, body=%s", legacyRefRR.Code, legacyRefRR.Body.String())
	}
	var legacyRefBody licenseRefreshResponse
	if err := json.Unmarshal(legacyRefRR.Body.Bytes(), &legacyRefBody); err != nil {
		t.Fatalf("decode annual legacy refresh: %v", err)
	}
	legacyPl := verifyNplic(t, legacyRefBody.LicenseNplic)
	if legacyPl.ValidUntil != wantAnnualExp || legacyPl.PerpetualMaxBuildDate == nil || *legacyPl.PerpetualMaxBuildDate != wantAnnualExp {
		t.Fatalf("annual legacy refresh .nplic got valid=%q perp=%v, want %q", legacyPl.ValidUntil, legacyPl.PerpetualMaxBuildDate, wantAnnualExp)
	}

	annSess, _ := h.srv.store.CreateSession(context.Background(), annualUser.ID, "desktop_refresh", desktopRefreshTTL, now)
	deskRefRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + annSess})
	if deskRefRR.Code != http.StatusOK {
		t.Fatalf("annual desktop refresh = %d, body=%s", deskRefRR.Code, deskRefRR.Body.String())
	}
	var deskRefBody struct {
		LicenseNplic string `json:"license_nplic"`
	}
	if err := json.Unmarshal(deskRefRR.Body.Bytes(), &deskRefBody); err != nil {
		t.Fatalf("decode annual desktop refresh: %v", err)
	}
	deskPl := verifyNplic(t, deskRefBody.LicenseNplic)
	if deskPl.ValidUntil != wantAnnualExp || deskPl.PerpetualMaxBuildDate == nil || *deskPl.PerpetualMaxBuildDate != wantAnnualExp {
		t.Fatalf("annual desktop refresh .nplic got valid=%q perp=%v, want %q", deskPl.ValidUntil, deskPl.PerpetualMaxBuildDate, wantAnnualExp)
	}

	// 2. Annual entitlement exceeding 375d (450d) -> clamped strictly to 375d in signed .nplic,
	// while /api/v1/me preserves raw valid_until.
	overUser, _, err := h.srv.store.UpsertUserByEmail(context.Background(), "annual-over@example.com", "AnnualOver", now)
	if err != nil {
		t.Fatalf("create annual-over user: %v", err)
	}
	raw450 := nowSec.Add(450 * 24 * time.Hour).Format(time.RFC3339)
	if err := h.srv.store.UpsertAccountEntitlement(context.Background(), UserEntitlement{
		AccountID:             overUser.ID,
		AppID:                 license.BundleStandard,
		Tier:                  license.TierPro,
		Seats:                 1,
		Status:                "active",
		PaidMonthsTotal:       12,
		BillingInterval:       "year",
		ValidUntil:            raw450,
		PerpetualMaxBuildDate: &raw450,
	}, "sub_annual_over", now); err != nil {
		t.Fatalf("upsert annual-over entitlement: %v", err)
	}
	overSess, _ := h.srv.store.CreateSession(context.Background(), overUser.ID, "desktop_refresh", desktopRefreshTTL, now)
	overRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + overSess})
	if overRR.Code != http.StatusOK {
		t.Fatalf("annual-over desktop refresh = %d, body=%s", overRR.Code, overRR.Body.String())
	}
	var overBody struct {
		LicenseNplic string `json:"license_nplic"`
	}
	_ = json.Unmarshal(overRR.Body.Bytes(), &overBody)
	want375 := nowSec.Add(375 * 24 * time.Hour).Format(time.RFC3339)
	overPl := verifyNplic(t, overBody.LicenseNplic)
	if overPl.ValidUntil != want375 || overPl.PerpetualMaxBuildDate == nil || *overPl.PerpetualMaxBuildDate != want375 {
		t.Fatalf("annual >375d .nplic got valid=%q perp=%v, want %q", overPl.ValidUntil, overPl.PerpetualMaxBuildDate, want375)
	}

	webSess, _ := h.srv.store.CreateSession(context.Background(), overUser.ID, "web", webSessionTTL, now)
	meRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, []*http.Cookie{{Name: sessionCookieName, Value: webSess}}, nil)
	if meRR.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me = %d, body=%s", meRR.Code, meRR.Body.String())
	}
	var meBody struct {
		Entitlement struct {
			ValidUntil string `json:"valid_until"`
		} `json:"entitlement"`
	}
	_ = json.Unmarshal(meRR.Body.Bytes(), &meBody)
	if meBody.Entitlement.ValidUntil != raw450 {
		t.Fatalf("API entitlement valid_until = %q, want raw %q preserved", meBody.Entitlement.ValidUntil, raw450)
	}

	// 3. Paid monthly subscription (35d DB valid_until) -> strictly clamped to 30d rolling cap.
	monthlyUser, _, err := h.srv.store.UpsertUserByEmail(context.Background(), "monthly@example.com", "Monthly", now)
	if err != nil {
		t.Fatalf("create monthly user: %v", err)
	}
	moWebhook := makeTxnWebhook("evt_mo_cap_1", "txn_mo_cap_1", "sub_mo_cap_1", "completed", "month", "2500", now)
	moWebhook["data"].(map[string]any)["custom_data"] = map[string]any{"user_id": monthlyUser.ID}
	if rr := h.postSignedWebhook(moWebhook, now); rr.Code != http.StatusOK {
		t.Fatalf("monthly webhook = %d, body=%s", rr.Code, rr.Body.String())
	}
	moSess, _ := h.srv.store.CreateSession(context.Background(), monthlyUser.ID, "desktop_refresh", desktopRefreshTTL, now)
	moRefRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + moSess})
	if moRefRR.Code != http.StatusOK {
		t.Fatalf("monthly desktop refresh = %d, body=%s", moRefRR.Code, moRefRR.Body.String())
	}
	var moRefBody struct {
		LicenseNplic string `json:"license_nplic"`
	}
	_ = json.Unmarshal(moRefRR.Body.Bytes(), &moRefBody)
	want30 := nowSec.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	moPl := verifyNplic(t, moRefBody.LicenseNplic)
	if moPl.ValidUntil != want30 {
		t.Fatalf("monthly .nplic ValidUntil = %q, want 30d cap %q", moPl.ValidUntil, want30)
	}

	// 4. Unknown/empty billing interval fails closed to 30d rolling cap.
	unkUser, _, err := h.srv.store.UpsertUserByEmail(context.Background(), "unknown-iv@example.com", "Unknown", now)
	if err != nil {
		t.Fatalf("create unknown-iv user: %v", err)
	}
	if err := h.srv.store.UpsertAccountEntitlement(context.Background(), UserEntitlement{
		AccountID:  unkUser.ID,
		AppID:      license.BundleStandard,
		Tier:       license.TierPro,
		Seats:      1,
		Status:     "active",
		ValidUntil: nowSec.Add(365 * 24 * time.Hour).Format(time.RFC3339),
	}, "sub_unknown_iv", now); err != nil {
		t.Fatalf("upsert unknown-iv entitlement: %v", err)
	}
	unkSess, _ := h.srv.store.CreateSession(context.Background(), unkUser.ID, "desktop_refresh", desktopRefreshTTL, now)
	unkRefRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + unkSess})
	if unkRefRR.Code != http.StatusOK {
		t.Fatalf("unknown-iv desktop refresh = %d, body=%s", unkRefRR.Code, unkRefRR.Body.String())
	}
	var unkRefBody struct {
		LicenseNplic string `json:"license_nplic"`
	}
	_ = json.Unmarshal(unkRefRR.Body.Bytes(), &unkRefBody)
	unkPl := verifyNplic(t, unkRefBody.LicenseNplic)
	if unkPl.ValidUntil != want30 {
		t.Fatalf("unknown billing_interval .nplic ValidUntil = %q, want fail-closed 30d cap %q", unkPl.ValidUntil, want30)
	}
}
