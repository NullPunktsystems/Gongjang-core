package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock(initial time.Time) *testClock { return &testClock{t: initial.UTC()} }
func (c *testClock) Now() time.Time             { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Set(next time.Time)         { c.mu.Lock(); defer c.mu.Unlock(); c.t = next.UTC() }
func (c *testClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
	return c.t
}

type mockPaddleClient struct {
	mu      sync.Mutex
	updates []SubscriptionPriceUpdate
}

func (m *mockPaddleClient) UpdateSubscriptionPrice(_ context.Context, req SubscriptionPriceUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updates = append(m.updates, req)
	return nil
}

func (m *mockPaddleClient) Snapshot() []SubscriptionPriceUpdate {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]SubscriptionPriceUpdate, len(m.updates))
	copy(out, m.updates)
	return out
}

type testHarness struct {
	t             *testing.T
	srv           *Server
	clock         *testClock
	paddle        *mockPaddleClient
	privKey       ed25519.PrivateKey
	pubKey        ed25519.PublicKey
	keyring       license.Keyring
	webhookSecret string
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	clock := newTestClock(time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC))
	mp := &mockPaddleClient{}
	secret := "pdl_ntfset_test_secret_2026" // gitleaks:allow synthetic test webhook secret

	srv, err := NewServer(Config{
		DatabaseDSN:             filepath.Join(t.TempDir(), "np-license-wal.db"),
		SigningKey:              priv,
		SigningKID:              license.DefaultOnlineProKID,
		PaddleWebhookSecret:     secret,
		PaddleClient:            mp,
		Loyalty18MonthlyPriceID: "pri_test_15eur_mo",
		Loyalty36AnnualPriceID:  "pri_test_120eur_yr",
		CORSAllowedOrigins:      []string{"https://nullpunkt.xenoo.dev"},
		AllowLocalhostDev:       true,
		RefreshRatePerSec:       100.0,
		RefreshBurst:            200,
		RecoverRatePerSec:       0.01,
		RecoverBurst:            3,
		Now:                     clock.Now,
		Logger:                  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	kr := license.Keyring{
		license.DefaultOnlineProKID: {
			KID: license.DefaultOnlineProKID, PubKey: pub, KeyClass: license.KeyClassOnlinePro, MinEpoch: 0,
		},
	}
	return &testHarness{t: t, srv: srv, clock: clock, paddle: mp, privKey: priv, pubKey: pub, keyring: kr, webhookSecret: secret}
}

func (h *testHarness) doJSON(method, path string, body any, headers map[string]string, remoteAddr string) *httptest.ResponseRecorder {
	h.t.Helper()
	var raw []byte
	if body != nil {
		switch v := body.(type) {
		case []byte:
			raw = v
		case string:
			raw = []byte(v)
		default:
			var err error
			if raw, err = json.Marshal(v); err != nil {
				h.t.Fatalf("marshal body: %v", err)
			}
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if len(raw) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if remoteAddr == "" {
		remoteAddr = "198.51.100.10:4242"
	}
	req.RemoteAddr = remoteAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h.srv.ServeHTTP(rr, req)
	return rr
}

func (h *testHarness) postSignedWebhook(payload any, sigTime time.Time) *httptest.ResponseRecorder {
	h.t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		h.t.Fatalf("marshal webhook: %v", err)
	}
	sig := ComputePaddleSignature(raw, h.webhookSecret, sigTime)
	return h.doJSON(http.MethodPost, "/webhook/paddle", raw, map[string]string{"Paddle-Signature": sig}, "203.0.113.5:9000")
}

func makeTxnWebhook(eventID, txnID, subID, status, interval, amountStr string, billedAt time.Time) map[string]any {
	return map[string]any{
		"event_id":    eventID,
		"event_type":  "transaction.completed",
		"occurred_at": billedAt.UTC().Format(time.RFC3339),
		"data": map[string]any{
			"id": txnID, "status": status, "subscription_id": subID,
			"customer_id": "ctm_test_01", "currency_code": "EUR",
			"billed_at": billedAt.UTC().Format(time.RFC3339),
			"details":   map[string]any{"totals": map[string]any{"grand_total": amountStr, "currency_code": "EUR"}},
			"items": []map[string]any{{
				"quantity": 1,
				"price":    map[string]any{"id": "pri_pro_base", "billing_cycle": map[string]any{"interval": interval, "frequency": 1}},
			}},
			"management_urls": map[string]any{
				"update_payment_method": "https://checkout.paddle.com/update/sub_1",
				"cancel":                "https://checkout.paddle.com/cancel/sub_1",
			},
		},
	}
}

// Scenario 1: Valid purchase webhook -> instant POST /api/v1/checkout/claim ->
// valid .nplic verifies CodeOK -> subsequent claim hides plaintext token.
func TestPurchaseClaimVerifyAndOneTimeHide(t *testing.T) {
	h := newTestHarness(t)

	hz := h.doJSON(http.MethodGet, "/healthz", nil, map[string]string{"Origin": "https://nullpunkt.xenoo.dev"}, "")
	if hz.Code != http.StatusOK || hz.Header().Get("Access-Control-Allow-Origin") != "https://nullpunkt.xenoo.dev" {
		t.Fatalf("/healthz or CORS failed: code=%d origin=%q", hz.Code, hz.Header().Get("Access-Control-Allow-Origin"))
	}
	evil := h.doJSON(http.MethodOptions, "/api/v1/license/refresh", nil, map[string]string{"Origin": "https://attacker.example"}, "")
	if evil.Code != http.StatusNoContent || evil.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("untrusted CORS origin leaked header: %q", evil.Header().Get("Access-Control-Allow-Origin"))
	}

	now := h.clock.Now()
	if wh := h.postSignedWebhook(makeTxnWebhook("evt_1", "txn_valid_1", "sub_valid_1", "completed", "month", "2000", now), now); wh.Code != http.StatusOK {
		t.Fatalf("webhook status = %d, body = %s", wh.Code, wh.Body.String())
	}

	claim1 := h.doJSON(http.MethodPost, "/api/v1/checkout/claim", map[string]any{"txn_id": "txn_valid_1"}, nil, "")
	if claim1.Code != http.StatusOK {
		t.Fatalf("first claim status = %d, body = %s", claim1.Code, claim1.Body.String())
	}
	var c1 claimCheckoutResponse
	if err := json.Unmarshal(claim1.Body.Bytes(), &c1); err != nil {
		t.Fatalf("decode claim1: %v", err)
	}
	if !strings.HasPrefix(c1.Token, "NP-PRO-") || len(c1.Token) < len("NP-PRO-")+32 {
		t.Fatalf("unexpected Mullvad token format: %q", c1.Token)
	}
	if c1.AlreadyClaimed || c1.PaidMonthsTotal != 1 || c1.PerpetualMaxBuildDate != nil {
		t.Fatalf("unexpected claim1 metadata: %+v", c1)
	}

	st := license.VerifyBytes([]byte(c1.LicenseNplic), license.VerifyOptions{
		Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: h.keyring,
	})
	if st.Code != license.CodeOK || st.Payload == nil || st.Payload.Tier != license.TierPro || st.Payload.Seats != 1 || st.Payload.ServerEnabled {
		t.Fatalf("VerifyBytes failed: %+v", st)
	}

	claim2 := h.doJSON(http.MethodPost, "/api/v1/checkout/claim", map[string]any{"txn_id": "txn_valid_1", "confirm": true}, nil, "")
	if claim2.Code != http.StatusOK {
		t.Fatalf("second claim status = %d", claim2.Code)
	}
	var c2 claimCheckoutResponse
	_ = json.Unmarshal(claim2.Body.Bytes(), &c2)
	if c2.Token != "" || !c2.AlreadyClaimed {
		t.Fatalf("expected plaintext token hidden on subsequent claim, got token=%q already_claimed=%v", c2.Token, c2.AlreadyClaimed)
	}

	var storedHash, storedSuffix, wipedPlaintext string
	if err := h.srv.store.db.QueryRow(`SELECT token_sha256, token_suffix FROM subscriptions WHERE paddle_sub_id = 'sub_valid_1'`).Scan(&storedHash, &storedSuffix); err != nil {
		t.Fatalf("query subscriptions: %v", err)
	}
	if storedHash != HashTokenSHA256(c1.Token) || len(storedSuffix) != 4 || storedHash == c1.Token {
		t.Fatalf("stored hash/suffix mismatch: hash=%q suffix=%q", storedHash, storedSuffix)
	}
	if err := h.srv.store.db.QueryRow(`SELECT plaintext_token_once FROM checkout_claims WHERE txn_id = 'txn_valid_1'`).Scan(&wipedPlaintext); err != nil || wipedPlaintext != "" {
		t.Fatalf("plaintext_token_once not wiped in SQLite: err=%v val=%q", err, wipedPlaintext)
	}

	ref := h.doJSON(http.MethodPost, "/api/v1/license/refresh", nil, map[string]string{"Authorization": "Bearer " + c1.Token}, "")
	if ref.Code != http.StatusOK {
		t.Fatalf("refresh status = %d, body = %s", ref.Code, ref.Body.String())
	}
	var refResp licenseRefreshResponse
	_ = json.Unmarshal(ref.Body.Bytes(), &refResp)
	if refResp.PaidMonthsTotal != 1 || refResp.ManagementURLs.Cancel == "" {
		t.Fatalf("unexpected refresh response: %+v", refResp)
	}
}

// Scenario 2: Declined / failed / past_due transaction -> zero license minted (claim returns 404).
func TestDeclinedAndFailedTransactionsMintZeroLicenses(t *testing.T) {
	h := newTestHarness(t)
	now := h.clock.Now()

	for i, badStatus := range []string{"declined", "failed", "past_due", "canceled", "draft"} {
		txnID := fmt.Sprintf("txn_bad_%d", i)
		wh := h.postSignedWebhook(makeTxnWebhook(fmt.Sprintf("evt_bad_%d", i), txnID, "sub_bad", badStatus, "month", "2000", now), now)
		if wh.Code != http.StatusOK {
			t.Fatalf("status %q webhook HTTP = %d", badStatus, wh.Code)
		}
		if claim := h.doJSON(http.MethodPost, "/api/v1/checkout/claim", map[string]any{"txn_id": txnID}, nil, ""); claim.Code != http.StatusNotFound {
			t.Fatalf("status %q minted a claimable license: HTTP = %d", badStatus, claim.Code)
		}
	}
	var subCount int
	_ = h.srv.store.db.QueryRow(`SELECT COUNT(*) FROM subscriptions`).Scan(&subCount)
	if subCount != 0 {
		t.Fatalf("expected 0 subscriptions after declined webhooks, got %d", subCount)
	}
}

// Scenario 3: Refund/chargeback adjustment.updated -> status='revoked',
// POST /api/v1/license/refresh returns 403, months decremented & perpetual cleared.
func TestRefundAndChargebackRevocation(t *testing.T) {
	h := newTestHarness(t)
	now := h.clock.Now()

	if wh := h.postSignedWebhook(makeTxnWebhook("evt_ann_1", "txn_ann_1", "sub_rev_1", "completed", "year", "24000", now), now); wh.Code != http.StatusOK {
		t.Fatalf("annual webhook status = %d", wh.Code)
	}
	claim := h.doJSON(http.MethodPost, "/api/v1/checkout/claim", map[string]any{"txn_id": "txn_ann_1"}, nil, "")
	var c claimCheckoutResponse
	_ = json.Unmarshal(claim.Body.Bytes(), &c)
	if c.PaidMonthsTotal != 12 || c.PerpetualMaxBuildDate == nil {
		t.Fatalf("expected annual 12 months + perpetual unlock, got %+v", c)
	}

	adjResp := h.postSignedWebhook(map[string]any{
		"event_id": "evt_adj_cb_1", "event_type": "adjustment.updated",
		"data": map[string]any{
			"id": "adj_01", "action": "chargeback", "status": "approved",
			"transaction_id": "txn_ann_1", "subscription_id": "sub_rev_1",
		},
	}, now)
	if adjResp.Code != http.StatusOK {
		t.Fatalf("adjustment webhook status = %d", adjResp.Code)
	}

	ref := h.doJSON(http.MethodPost, "/api/v1/license/refresh", nil, map[string]string{"Authorization": "Bearer " + c.Token}, "")
	if ref.Code != http.StatusForbidden {
		t.Fatalf("revoked token refresh status = %d, want 403", ref.Code)
	}
	sub, err := h.srv.store.GetSubscriptionByTokenHash(context.Background(), HashTokenSHA256(c.Token))
	if err != nil || sub.Status != "revoked" || sub.PaidMonthsTotal != 0 || sub.PerpetualUnlockedAt != "" {
		t.Fatalf("expected revoked/0-months/cleared-perpetual, err=%v sub=%+v", err, sub)
	}
}

// Scenario 4: 5x duplicate identical transaction.completed webhooks -> paid_months_total == 1 (NOT 5!).
func TestFiveDuplicateWebhooksIdempotent(t *testing.T) {
	h := newTestHarness(t)
	now := h.clock.Now()
	payload := makeTxnWebhook("evt_dup_1", "txn_dup_1", "sub_dup_1", "completed", "month", "2000", now)

	for i := 0; i < 5; i++ {
		if rr := h.postSignedWebhook(payload, now); rr.Code != http.StatusOK {
			t.Fatalf("delivery %d failed: %d", i+1, rr.Code)
		}
	}
	sameTxnNewEvt := makeTxnWebhook("evt_dup_different_id", "txn_dup_1", "sub_dup_1", "paid", "month", "2000", now)
	if rr := h.postSignedWebhook(sameTxnNewEvt, now); rr.Code != http.StatusOK {
		t.Fatalf("same-txn different-event webhook failed: %d", rr.Code)
	}

	claim := h.doJSON(http.MethodPost, "/api/v1/checkout/claim", map[string]any{"txn_id": "txn_dup_1"}, nil, "")
	var c claimCheckoutResponse
	_ = json.Unmarshal(claim.Body.Bytes(), &c)
	if c.PaidMonthsTotal != 1 {
		t.Fatalf("paid_months_total = %d after 5x duplicates, want 1", c.PaidMonthsTotal)
	}
}

// Scenario 5: Time-travel month 11 -> month 12 unlocks perpetual_max_build_date;
// expired valid_until STILL passes license.VerifyBytes on older BuildTimestamp
// but returns ERR_BUILD_NEWER_THAN_PERPETUAL on newer BuildTimestamp!
func TestPerpetualFallbackUnlockMonth11To12TimeTravel(t *testing.T) {
	h := newTestHarness(t)
	var userToken string

	for month := 1; month <= 11; month++ {
		now := h.clock.Now()
		txnID := fmt.Sprintf("txn_m_%02d", month)
		if rr := h.postSignedWebhook(makeTxnWebhook(fmt.Sprintf("evt_m_%02d", month), txnID, "sub_perp_1", "completed", "month", "2000", now), now); rr.Code != http.StatusOK {
			t.Fatalf("month %d webhook status = %d", month, rr.Code)
		}
		if month == 1 {
			claim := h.doJSON(http.MethodPost, "/api/v1/checkout/claim", map[string]any{"txn_id": txnID}, nil, "")
			var c claimCheckoutResponse
			_ = json.Unmarshal(claim.Body.Bytes(), &c)
			userToken = c.Token
		}
		h.clock.Advance(30 * 24 * time.Hour)
	}

	ref11 := h.doJSON(http.MethodPost, "/api/v1/license/refresh", nil, map[string]string{"Authorization": "Bearer " + userToken}, "")
	var r11 licenseRefreshResponse
	_ = json.Unmarshal(ref11.Body.Bytes(), &r11)
	if r11.PaidMonthsTotal != 11 || r11.PerpetualMaxBuildDate != nil {
		t.Fatalf("month 11 expected nil perpetual, got months=%d perp=%v", r11.PaidMonthsTotal, r11.PerpetualMaxBuildDate)
	}

	m12Time := h.clock.Now()
	if rr := h.postSignedWebhook(makeTxnWebhook("evt_m_12", "txn_m_12", "sub_perp_1", "completed", "month", "2000", m12Time), m12Time); rr.Code != http.StatusOK {
		t.Fatalf("month 12 webhook status = %d", rr.Code)
	}

	ref12 := h.doJSON(http.MethodPost, "/api/v1/license/refresh", nil, map[string]string{"Authorization": "Bearer " + userToken}, "")
	var r12 licenseRefreshResponse
	_ = json.Unmarshal(ref12.Body.Bytes(), &r12)
	if r12.PaidMonthsTotal != 12 || r12.PerpetualMaxBuildDate == nil || *r12.PerpetualMaxBuildDate != r12.ValidUntil || r12.PerpetualUnlockedAt == "" {
		t.Fatalf("month 12 expected perpetual_max_build_date == valid_until, got %+v", r12)
	}
	firstUnlockAt := r12.PerpetualUnlockedAt

	m13Time := h.clock.Advance(30 * 24 * time.Hour)
	_ = h.postSignedWebhook(makeTxnWebhook("evt_m_13", "txn_m_13", "sub_perp_1", "completed", "month", "2000", m13Time), m13Time)
	ref13 := h.doJSON(http.MethodPost, "/api/v1/license/refresh", nil, map[string]string{"Authorization": "Bearer " + userToken}, "")
	var r13 licenseRefreshResponse
	_ = json.Unmarshal(ref13.Body.Bytes(), &r13)
	if r13.PerpetualUnlockedAt != firstUnlockAt {
		t.Fatalf("perpetual_unlocked_at overwritten: got %q, want %q", r13.PerpetualUnlockedAt, firstUnlockAt)
	}

	cutoff, err := time.Parse(time.RFC3339, *r12.PerpetualMaxBuildDate)
	if err != nil {
		t.Fatalf("parse cutoff: %v", err)
	}
	twoYearsAfterExpiry := cutoff.Add(730 * 24 * time.Hour)

	stOld := license.VerifyBytes([]byte(r12.LicenseNplic), license.VerifyOptions{
		Now: twoYearsAfterExpiry, BuildTime: cutoff.Add(-48 * time.Hour), Keyring: h.keyring,
	})
	if stOld.Code != license.CodeOK || !stOld.PerpetualFallback {
		t.Fatalf("older build failed perpetual fallback after expiry: %+v", stOld)
	}

	stNew := license.VerifyBytes([]byte(r12.LicenseNplic), license.VerifyOptions{
		Now: twoYearsAfterExpiry, BuildTime: cutoff.Add(24 * time.Hour), Keyring: h.keyring,
	})
	if string(stNew.Code) != "ERR_BUILD_NEWER_THAN_PERPETUAL" {
		t.Fatalf("newer build code = %q, want ERR_BUILD_NEWER_THAN_PERPETUAL", stNew.Code)
	}
}

// Scenario 6: Loyalty milestones: month 18 triggers Paddle PATCH to €15/mo price ID;
// month 36 triggers Paddle PATCH to €120/yr price ID (+ HTTPPaddleClient wire test).
func TestLoyaltyMilestonesMonth18AndMonth36(t *testing.T) {
	h := newTestHarness(t)

	for month := 1; month <= 36; month++ {
		now := h.clock.Now()
		rr := h.postSignedWebhook(makeTxnWebhook(fmt.Sprintf("evt_loy_%02d", month), fmt.Sprintf("txn_loy_%02d", month), "sub_loyalty_1", "completed", "month", "2000", now), now)
		if rr.Code != http.StatusOK {
			t.Fatalf("month %d webhook status = %d", month, rr.Code)
		}
		h.srv.WaitAsync()

		updates := h.paddle.Snapshot()
		switch {
		case month < 18 && len(updates) != 0:
			t.Fatalf("month %d triggered premature loyalty PATCH: %+v", month, updates)
		case month >= 18 && month < 36:
			if len(updates) != 1 || updates[0].PriceID != "pri_test_15eur_mo" || updates[0].EffectiveFrom != "next_billing_period" || updates[0].MilestoneMonth != 18 {
				t.Fatalf("month %d expected 1 loyalty PATCH (15eur/mo), got %+v", month, updates)
			}
		case month == 36:
			if len(updates) != 2 || updates[1].PriceID != "pri_test_120eur_yr" || updates[1].EffectiveFrom != "next_billing_period" || updates[1].MilestoneMonth != 36 {
				t.Fatalf("month 36 expected second loyalty PATCH (120eur/yr), got %+v", updates)
			}
		}
		h.clock.Advance(30 * 24 * time.Hour)
	}

	var gotMethod, gotPath, gotAuth, gotEff, gotPrice string
	paddleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		var body paddlePatchSubPayload
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotEff = body.EffectiveFrom
		if len(body.Items) == 1 {
			gotPrice = body.Items[0].PriceID
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"id":"sub_wire_1"}}`))
	}))
	defer paddleSrv.Close()

	hc := NewHTTPPaddleClient(paddleSrv.URL, "pdl_live_apikey_test") // gitleaks:allow synthetic test key
	if err := hc.UpdateSubscriptionPrice(context.Background(), SubscriptionPriceUpdate{
		SubscriptionID: "sub_wire_1", PriceID: "pri_test_15eur_mo", Quantity: 1, EffectiveFrom: "next_billing_period", MilestoneMonth: 18,
	}); err != nil {
		t.Fatalf("HTTPPaddleClient.UpdateSubscriptionPrice: %v", err)
	}
	if gotMethod != http.MethodPatch || gotPath != "/subscriptions/sub_wire_1" || gotAuth != "Bearer pdl_live_apikey_test" || gotEff != "next_billing_period" || gotPrice != "pri_test_15eur_mo" { // gitleaks:allow synthetic test key
		t.Fatalf("unexpected Paddle HTTP PATCH wire request: %s %s %s %s %s", gotMethod, gotPath, gotAuth, gotEff, gotPrice)
	}
}

// Scenario 7: Lost-token recovery (POST /api/v1/token/recover): wrong date/amount
// rejected; exact match rotates token so old token gets 401 and new token gets 200.
func TestLostTokenRecoveryRotationAndRateLimit(t *testing.T) {
	h := newTestHarness(t)
	purchaseTime := time.Date(2026, 12, 12, 15, 30, 0, 0, time.UTC)
	h.clock.Set(purchaseTime)

	if rr := h.postSignedWebhook(makeTxnWebhook("evt_rec_1", "txn_rec_1", "sub_rec_1", "completed", "month", "2000", purchaseTime), purchaseTime); rr.Code != http.StatusOK {
		t.Fatalf("webhook failed: %d", rr.Code)
	}
	claim := h.doJSON(http.MethodPost, "/api/v1/checkout/claim", map[string]any{"txn_id": "txn_rec_1"}, nil, "")
	var c claimCheckoutResponse
	_ = json.Unmarshal(claim.Body.Bytes(), &c)
	oldToken := c.Token

	badDate := h.doJSON(http.MethodPost, "/api/v1/token/recover", map[string]any{"txn_id": "txn_rec_1", "purchase_date": "2026-12-11", "amount_cents": 2000}, nil, "192.0.2.50:1234")
	if badDate.Code != http.StatusUnauthorized {
		t.Fatalf("wrong date status = %d, want 401", badDate.Code)
	}

	badAmt := h.doJSON(http.MethodPost, "/api/v1/token/recover", map[string]any{"txn_id": "txn_rec_1", "purchase_date": "2026-12-12", "amount_cents": 1999}, nil, "192.0.2.50:1234")
	if badAmt.Code != http.StatusUnauthorized {
		t.Fatalf("wrong amount status = %d, want 401", badAmt.Code)
	}

	goodRec := h.doJSON(http.MethodPost, "/api/v1/token/recover", map[string]any{"txn_id": "txn_rec_1", "purchase_date": "2026-12-12", "amount_cents": 2000}, nil, "192.0.2.50:1234")
	if goodRec.Code != http.StatusOK {
		t.Fatalf("exact recovery status = %d, body = %s", goodRec.Code, goodRec.Body.String())
	}
	var recResp recoverTokenResponse
	_ = json.Unmarshal(goodRec.Body.Bytes(), &recResp)
	if recResp.Token == "" || recResp.Token == oldToken || !strings.HasPrefix(recResp.Token, "NP-PRO-") {
		t.Fatalf("invalid rotated token: %q (old=%q)", recResp.Token, oldToken)
	}

	rateLimited := h.doJSON(http.MethodPost, "/api/v1/token/recover", map[string]any{"txn_id": "txn_rec_1", "purchase_date": "2026-12-12", "amount_cents": 2000}, nil, "192.0.2.50:1234")
	if rateLimited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 rate limit on 4th recovery attempt, got %d", rateLimited.Code)
	}

	if oldRef := h.doJSON(http.MethodPost, "/api/v1/license/refresh", nil, map[string]string{"Authorization": "Bearer " + oldToken}, ""); oldRef.Code != http.StatusUnauthorized {
		t.Fatalf("old rotated-out token returned %d, want 401", oldRef.Code)
	}
	if newRef := h.doJSON(http.MethodPost, "/api/v1/license/refresh", nil, map[string]string{"Authorization": "Bearer " + recResp.Token}, ""); newRef.Code != http.StatusOK {
		t.Fatalf("new recovered token returned %d, want 200", newRef.Code)
	}
}

// Scenario 8: Bad Paddle-Signature or stale timestamp (>5m) rejected with 401.
func TestWebhookBadSignatureAndStaleTimestampRejected(t *testing.T) {
	h := newTestHarness(t)
	now := h.clock.Now()
	raw, _ := json.Marshal(makeTxnWebhook("evt_sig_1", "txn_sig_1", "sub_sig_1", "completed", "month", "2000", now))

	if rr := h.doJSON(http.MethodPost, "/webhook/paddle", raw, nil, ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("missing signature status = %d, want 401", rr.Code)
	}
	wrongSig := ComputePaddleSignature(raw, "wrong_secret", now)
	if rr := h.doJSON(http.MethodPost, "/webhook/paddle", raw, map[string]string{"Paddle-Signature": wrongSig}, ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("wrong secret status = %d, want 401", rr.Code)
	}
	validSig := ComputePaddleSignature(raw, h.webhookSecret, now)
	tampered := bytes.Replace(raw, []byte("2000"), []byte("1"), 1)
	if rr := h.doJSON(http.MethodPost, "/webhook/paddle", tampered, map[string]string{"Paddle-Signature": validSig}, ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("tampered body status = %d, want 401", rr.Code)
	}
	staleOld := ComputePaddleSignature(raw, h.webhookSecret, now.Add(-6*time.Minute))
	if rr := h.doJSON(http.MethodPost, "/webhook/paddle", raw, map[string]string{"Paddle-Signature": staleOld}, ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("stale (-6m) signature status = %d, want 401", rr.Code)
	}
	staleFuture := ComputePaddleSignature(raw, h.webhookSecret, now.Add(6*time.Minute))
	if rr := h.doJSON(http.MethodPost, "/webhook/paddle", raw, map[string]string{"Paddle-Signature": staleFuture}, ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("future (+6m) signature status = %d, want 401", rr.Code)
	}

	seedHex := hex.EncodeToString(h.privKey.Seed())
	if parsedKey, err := ParseEd25519PrivateKey(seedHex); err != nil || !bytes.Equal(parsedKey, h.privKey) {
		t.Fatalf("ParseEd25519PrivateKey failed: err=%v", err)
	}
}
