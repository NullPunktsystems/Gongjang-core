package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

func TestMultiAppEntitlementsPerAccount(t *testing.T) {
	h, _ := newAccountHarness(t)
	const standalonePriceID = "pri_standalone_future_solver"
	h.srv.cfg.PriceAppIDs = map[string]string{
		standalonePriceID: "future-solver",
	}
	now := h.clock.Now()

	// Create two users: userA owns BOTH bundle:standard AND future-solver; userB owns ONLY bundle:standard.
	userA, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "multi@example.com", "Multi", now)
	userB, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "stdonly@example.com", "StdOnly", now)
	_ = h.srv.store.EnsureAutoTrial(context.Background(), userB.ID, now)

	// 1. userA buys standard Pro (bundle:standard).
	stdWH := map[string]any{
		"event_id": "evt_ma_std", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_ma_std", "status": "completed", "subscription_id": "sub_ma_std",
			"customer_id": "ctm_ma", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": userA.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "2500", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 1,
				"price":    map[string]any{"id": DefaultPriceProMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(stdWH, now); rr.Code != http.StatusOK {
		t.Fatalf("std webhook failed: %d", rr.Code)
	}

	// 2. userA also buys standalone "future-solver" (mapped strictly by server PriceAppIDs).
	solverWH := map[string]any{
		"event_id": "evt_ma_solver", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_ma_solver", "status": "completed", "subscription_id": "sub_ma_solver",
			"customer_id": "ctm_ma", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": userA.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "5000", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 1,
				"price":    map[string]any{"id": standalonePriceID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(solverWH, now); rr.Code != http.StatusOK {
		t.Fatalf("solver webhook failed: %d", rr.Code)
	}

	// 3. GET /api/v1/me for userA lists BOTH entitlements independently.
	sessA, _ := h.srv.store.CreateSession(context.Background(), userA.ID, "web", webSessionTTL, now)
	meRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, []*http.Cookie{{Name: sessionCookieName, Value: sessA}}, nil)
	if meRR.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/me = %d, body=%s", meRR.Code, meRR.Body.String())
	}
	var me struct {
		Entitlements []struct {
			AppID        string   `json:"app_id"`
			Apps         []string `json:"apps"`
			Tier         string   `json:"tier"`
			Status       string   `json:"status"`
			LicenseNplic string   `json:"license_nplic"`
		} `json:"entitlements"`
	}
	if err := json.Unmarshal(meRR.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if len(me.Entitlements) != 2 {
		t.Fatalf("expected 2 entitlements on userA, got %d: %+v", len(me.Entitlements), me.Entitlements)
	}

	// 4. Desktop refresh for userA succeeds for BOTH bundle:standard and future-solver with distinct Apps claims.
	refA, _ := h.srv.store.CreateSession(context.Background(), userA.ID, "desktop_refresh", desktopRefreshTTL, now)
	rStd := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh",
		map[string]any{"app_id": "std-app", "in_standard_bundle": true}, nil,
		map[string]string{"Authorization": "Bearer " + refA})
	if rStd.Code != http.StatusOK {
		t.Fatalf("userA std refresh = %d, body=%s", rStd.Code, rStd.Body.String())
	}
	rSolver := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh",
		map[string]any{"app_id": "future-solver", "in_standard_bundle": false}, nil,
		map[string]string{"Authorization": "Bearer " + refA})
	if rSolver.Code != http.StatusOK {
		t.Fatalf("userA future-solver refresh = %d, body=%s", rSolver.Code, rSolver.Body.String())
	}
	var solverResp struct {
		LicenseNplic string `json:"license_nplic"`
	}
	_ = json.Unmarshal(rSolver.Body.Bytes(), &solverResp)
	stSolver := license.VerifyBytes([]byte(solverResp.LicenseNplic), license.VerifyOptions{
		Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: h.keyring,
	})
	if stSolver.Code != license.CodeOK || !stSolver.AllowsApp("future-solver", false) || stSolver.AllowsApp("std-app", true) {
		t.Fatalf("future-solver .nplic app scoping mismatch: %+v", stSolver)
	}

	// 5. userB (ONLY bundle:standard) is REJECTED with 403 entitlement_required when requesting future-solver.
	refB, _ := h.srv.store.CreateSession(context.Background(), userB.ID, "desktop_refresh", desktopRefreshTTL, now)
	rDenied := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh",
		map[string]any{"app_id": "future-solver", "in_standard_bundle": false}, nil,
		map[string]string{"Authorization": "Bearer " + refB})
	if rDenied.Code != http.StatusForbidden {
		t.Fatalf("userB future-solver refresh = %d, want 403 (body=%s)", rDenied.Code, rDenied.Body.String())
	}
}

func TestPaymentGraceOneEmailAndRecovery(t *testing.T) {
	h, cm := newAccountHarness(t)
	now := h.clock.Now()

	u, _, _ := h.srv.store.UpsertUserByEmail(context.Background(), "grace@example.com", "Grace", now)
	sessTok, _ := h.srv.store.CreateSession(context.Background(), u.ID, "web", webSessionTTL, now)
	refTok, _ := h.srv.store.CreateSession(context.Background(), u.ID, "desktop_refresh", desktopRefreshTTL, now)
	cookies := []*http.Cookie{{Name: sessionCookieName, Value: sessTok}}

	// Initial Pro purchase.
	initWH := map[string]any{
		"event_id": "evt_gr_init", "event_type": "transaction.completed", "occurred_at": now.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_gr_1", "status": "completed", "subscription_id": "sub_gr_1",
			"customer_id": "ctm_gr", "currency_code": "EUR", "billed_at": now.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": u.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "2500", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 1,
				"price":    map[string]any{"id": DefaultPriceProMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
			"management_urls": map[string]any{"update_payment_method": "https://checkout.paddle.com/update/sub_gr_1"},
		},
	}
	if rr := h.postSignedWebhook(initWH, now); rr.Code != http.StatusOK {
		t.Fatalf("init webhook failed: %d", rr.Code)
	}

	// 1. First subscription.past_due sets 3-day grace and sends EXACTLY 1 email.
	fail1 := map[string]any{
		"event_id": "evt_gr_fail_1", "event_type": "subscription.past_due",
		"data": map[string]any{"id": "sub_gr_1", "status": "past_due"},
	}
	if rr := h.postSignedWebhook(fail1, now); rr.Code != http.StatusOK {
		t.Fatalf("fail1 webhook failed: %d", rr.Code)
	}
	cm.mu.Lock()
	sentAfterFail1 := len(cm.sent)
	cm.mu.Unlock()
	if sentAfterFail1 != 1 {
		t.Fatalf("expected 1 grace email after first past_due, got %d", sentAfterFail1)
	}

	// 2. Repeated past_due + transaction.payment_failed send 0 additional emails!
	fail2 := map[string]any{
		"event_id": "evt_gr_fail_2", "event_type": "subscription.past_due",
		"data": map[string]any{"id": "sub_gr_1", "status": "past_due"},
	}
	fail3 := map[string]any{
		"event_id": "evt_gr_fail_3", "event_type": "transaction.payment_failed",
		"data": map[string]any{"id": "txn_gr_fail_3", "subscription_id": "sub_gr_1", "status": "failed"},
	}
	_ = h.postSignedWebhook(fail2, now)
	_ = h.postSignedWebhook(fail3, now)
	cm.mu.Lock()
	sentAfterRepeats := len(cm.sent)
	cm.mu.Unlock()
	if sentAfterRepeats != 1 {
		t.Fatalf("repeated failure webhooks sent extra emails: got %d, want strictly 1", sentAfterRepeats)
	}

	// /api/v1/me exposes payment_grace.active=true and desktop refresh returns valid grace .nplic.
	meRR := doWithCookies(h.srv, http.MethodGet, "/api/v1/me", nil, cookies, nil)
	var me struct {
		PaymentGrace struct {
			Active           bool   `json:"active"`
			GraceUntil       string `json:"grace_until"`
			DaysRemaining    int    `json:"days_remaining"`
			UpdatePaymentURL string `json:"update_payment_url"`
		} `json:"payment_grace"`
	}
	_ = json.Unmarshal(meRR.Body.Bytes(), &me)
	if !me.PaymentGrace.Active || me.PaymentGrace.DaysRemaining != 3 || me.PaymentGrace.UpdatePaymentURL == "" {
		t.Fatalf("unexpected payment_grace in /me: %+v", me.PaymentGrace)
	}

	refRR := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + refTok})
	if refRR.Code != http.StatusOK {
		t.Fatalf("desktop refresh in grace = %d, body=%s", refRR.Code, refRR.Body.String())
	}
	var refResp struct {
		LicenseNplic string `json:"license_nplic"`
	}
	_ = json.Unmarshal(refRR.Body.Bytes(), &refResp)
	st := license.VerifyBytes([]byte(refResp.LicenseNplic), license.VerifyOptions{
		Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: h.keyring,
	})
	if st.Code != license.CodeOK || !st.InPaymentGrace(now) {
		t.Fatalf("expected valid grace .nplic, got %+v", st)
	}

	// 3. After 72h + 1s, desktop refresh refuses to issue paid .nplic (403).
	afterGrace := h.clock.Advance(license.PaymentGraceDuration + time.Second)
	expRef := doWithCookies(h.srv, http.MethodPost, "/api/v1/desktop/refresh", nil, nil,
		map[string]string{"Authorization": "Bearer " + refTok})
	if expRef.Code != http.StatusForbidden {
		t.Fatalf("desktop refresh after 72h+1s = %d, want 403", expRef.Code)
	}

	// 4. Recovery (transaction.completed) clears grace_until & grace_email_sent_at so a future episode sends 1 fresh email.
	recWH := map[string]any{
		"event_id": "evt_gr_rec", "event_type": "transaction.completed", "occurred_at": afterGrace.Format(time.RFC3339),
		"data": map[string]any{
			"id": "txn_gr_rec", "status": "completed", "subscription_id": "sub_gr_1",
			"customer_id": "ctm_gr", "currency_code": "EUR", "billed_at": afterGrace.Format(time.RFC3339),
			"custom_data": map[string]any{"user_id": u.ID},
			"details":     map[string]any{"totals": map[string]any{"grand_total": "2500", "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 1,
				"price":    map[string]any{"id": DefaultPriceProMonthlyID, "billing_cycle": map[string]any{"interval": "month", "frequency": 1}},
			}},
		},
	}
	if rr := h.postSignedWebhook(recWH, afterGrace); rr.Code != http.StatusOK {
		t.Fatalf("recovery webhook failed: %d", rr.Code)
	}
	failNext := map[string]any{
		"event_id": "evt_gr_fail_next", "event_type": "subscription.past_due",
		"data": map[string]any{"id": "sub_gr_1", "status": "past_due"},
	}
	if rr := h.postSignedWebhook(failNext, afterGrace); rr.Code != http.StatusOK {
		t.Fatalf("next episode fail webhook failed: %d", rr.Code)
	}
	cm.mu.Lock()
	sentAfterNextEpisode := len(cm.sent)
	cm.mu.Unlock()
	if sentAfterNextEpisode != 2 {
		t.Fatalf("expected 1 fresh email in new failure episode (total 2), got %d", sentAfterNextEpisode)
	}
}
