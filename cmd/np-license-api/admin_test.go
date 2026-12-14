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
	adminSess, _ := h.srv.store.CreateSession(context.Background(), adminUser.ID, "web", webSessionTTL, now)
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
	adminSess2, _ := h.srv.store.CreateSession(context.Background(), adminUser.ID, "web", webSessionTTL, future)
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

func TestAnnualSubscription30DayRollingNplicCap(t *testing.T) {
	h, _ := newAccountHarness(t)
	now := h.clock.Now()

	user, _, err := h.srv.store.UpsertUserByEmail(context.Background(), "annual@example.com", "Annual", now)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := h.srv.store.UpsertAccountEntitlement(context.Background(), UserEntitlement{
		AccountID:  user.ID,
		AppID:      license.BundleStandard,
		Tier:       license.TierPro,
		Seats:      1,
		Status:     "active",
		ValidUntil: now.Add(365 * 24 * time.Hour).Format(time.RFC3339),
	}, "sub_annual_1", now); err != nil {
		t.Fatalf("upsert annual entitlement: %v", err)
	}

	sessTok, _ := h.srv.store.CreateSession(context.Background(), user.ID, "desktop_refresh", desktopRefreshTTL, now)
	rr := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + sessTok})
	if rr.Code != http.StatusOK {
		t.Fatalf("desktop refresh = %d, body=%s", rr.Code, rr.Body.String())
	}
	var body struct {
		LicenseNplic string `json:"license_nplic"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode refresh response: %v", err)
	}
	st := license.VerifyBytes([]byte(body.LicenseNplic), license.VerifyOptions{
		Now: now, BuildTime: now, Keyring: h.keyring,
	})
	if st.Code != license.CodeOK || st.Payload == nil {
		t.Fatalf("annual .nplic verify failed: %+v", st)
	}
	nplicValid, err := time.Parse(time.RFC3339, st.Payload.ValidUntil)
	if err != nil {
		t.Fatalf("parse .nplic ValidUntil: %v", err)
	}
	if nplicValid.After(now.Add(30*24*time.Hour+time.Minute)) || nplicValid.Before(now.Add(29*24*time.Hour)) {
		t.Fatalf("annual .nplic ValidUntil = %v, want ~30d from %v", nplicValid, now)
	}

	webSess, _ := h.srv.store.CreateSession(context.Background(), user.ID, "web", webSessionTTL, now)
	meRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, []*http.Cookie{{Name: sessionCookieName, Value: webSess}}, nil)
	if meRR.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me = %d, body=%s", meRR.Code, meRR.Body.String())
	}
	var meBody struct {
		Entitlement struct {
			ValidUntil string `json:"valid_until"`
		} `json:"entitlement"`
	}
	if err := json.Unmarshal(meRR.Body.Bytes(), &meBody); err != nil {
		t.Fatalf("decode /api/v1/me response: %v", err)
	}
	entValid, err := time.Parse(time.RFC3339, meBody.Entitlement.ValidUntil)
	if err != nil {
		t.Fatalf("parse entitlement ValidUntil: %v", err)
	}
	if entValid.Before(now.Add(364 * 24 * time.Hour)) {
		t.Fatalf("API entitlement valid_until = %v, want +365d preserved", entValid)
	}
}
