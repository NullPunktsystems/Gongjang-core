package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const PaddleSignatureTolerance = 5 * time.Minute

var (
	ErrMissingPaddleSignature = errors.New("missing or malformed Paddle-Signature")
	ErrStalePaddleSignature   = errors.New("stale Paddle-Signature timestamp")
	ErrInvalidPaddleSignature = errors.New("invalid Paddle-Signature HMAC")
)

// VerifyPaddleSignature validates a Paddle Billing v2 "Paddle-Signature" header
// ("ts=<unix>;h1=<hex_hmac>") over ts + ":" + rawBody using constant-time
// hmac.Equal and a strict +/- 5-minute timestamp window.
func VerifyPaddleSignature(headerVal string, rawBody []byte, secret string, now time.Time) error {
	if secret == "" {
		return errors.New("paddle webhook secret not configured")
	}
	headerVal = strings.TrimSpace(headerVal)
	if headerVal == "" {
		return ErrMissingPaddleSignature
	}

	var tsStr string
	var candidates [][]byte
	for _, part := range strings.Split(headerVal, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "ts":
			tsStr = strings.TrimSpace(v)
		case "h1":
			if dec, err := hex.DecodeString(strings.TrimSpace(v)); err == nil && len(dec) == sha256.Size {
				candidates = append(candidates, dec)
			}
		}
	}
	if tsStr == "" || len(candidates) == 0 {
		return ErrMissingPaddleSignature
	}

	tsUnix, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil || tsUnix <= 0 {
		return ErrMissingPaddleSignature
	}
	tsTime := time.Unix(tsUnix, 0)
	if diff := now.Sub(tsTime); diff > PaddleSignatureTolerance || diff < -PaddleSignatureTolerance {
		return ErrStalePaddleSignature
	}

	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(tsStr))
	_, _ = mac.Write([]byte(":"))
	_, _ = mac.Write(rawBody)
	expected := mac.Sum(nil)

	matched := false
	for _, cand := range candidates {
		if hmac.Equal(cand, expected) {
			matched = true
		}
	}
	if !matched {
		return ErrInvalidPaddleSignature
	}
	return nil
}

// ComputePaddleSignature formats "ts=<unix>;h1=<hex>" for webhook verification tests.
func ComputePaddleSignature(rawBody []byte, secret string, ts time.Time) string {
	tsStr := strconv.FormatInt(ts.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(tsStr))
	_, _ = mac.Write([]byte(":"))
	_, _ = mac.Write(rawBody)
	return "ts=" + tsStr + ";h1=" + hex.EncodeToString(mac.Sum(nil))
}

// PaddleWebhookEnvelope represents the outer Paddle Billing v2 webhook notification.
type PaddleWebhookEnvelope struct {
	EventID    string          `json:"event_id"`
	EventType  string          `json:"event_type"`
	OccurredAt string          `json:"occurred_at"`
	Data       json.RawMessage `json:"data"`
}

// PaddleTransactionData represents the data object on transaction.* webhooks.
type PaddleTransactionData struct {
	ID              string `json:"id"`
	Status          string `json:"status"`
	SubscriptionID  string `json:"subscription_id"`
	CustomerID      string `json:"customer_id"`
	CurrencyCode    string `json:"currency_code"`
	CreatedAt       string `json:"created_at"`
	BilledAt        string `json:"billed_at"`
	BillingInterval string `json:"billing_interval"`
	AmountCents     *int64 `json:"amount_cents"`
	Details         struct {
		Totals struct {
			GrandTotal   string `json:"grand_total"`
			Total        string `json:"total"`
			CurrencyCode string `json:"currency_code"`
		} `json:"totals"`
	} `json:"details"`
	Items []struct {
		Quantity int `json:"quantity"`
		Price    struct {
			ID           string `json:"id"`
			BillingCycle *struct {
				Interval  string `json:"interval"`
				Frequency int    `json:"frequency"`
			} `json:"billing_cycle"`
		} `json:"price"`
	} `json:"items"`
	ManagementURLs struct {
		UpdatePaymentMethod string `json:"update_payment_method"`
		Cancel              string `json:"cancel"`
	} `json:"management_urls"`
	CustomData map[string]any `json:"custom_data"`
}

// CustomString extracts a trimmed string value from CustomData.
func (d *PaddleTransactionData) CustomString(key string) string {
	if d == nil || d.CustomData == nil {
		return ""
	}
	if v, ok := d.CustomData[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// FirstItemQuantity returns the quantity of the first line item (defaulting to 1).
func (d *PaddleTransactionData) FirstItemQuantity() int {
	if d != nil && len(d.Items) > 0 && d.Items[0].Quantity > 0 {
		return d.Items[0].Quantity
	}
	return 1
}

// HasPriceID reports whether any line item matches priceID.
func (d *PaddleTransactionData) HasPriceID(priceID string) bool {
	target := strings.TrimSpace(priceID)
	if d == nil || target == "" {
		return false
	}
	for _, it := range d.Items {
		if strings.TrimSpace(it.Price.ID) == target {
			return true
		}
	}
	return false
}

// IsPaidStatus returns true ONLY when Paddle transaction status is "completed" or "paid".
func (d *PaddleTransactionData) IsPaidStatus() bool {
	st := strings.ToLower(strings.TrimSpace(d.Status))
	return st == "completed" || st == "paid"
}

// EffectiveSubscriptionKey returns subscription_id, falling back to "txn:<id>" for one-off checkouts.
func (d *PaddleTransactionData) EffectiveSubscriptionKey() string {
	if id := strings.TrimSpace(d.SubscriptionID); id != "" {
		return id
	}
	return "txn:" + strings.TrimSpace(d.ID)
}

// ResolveBillingInterval inspects line-item billing cycles and custom_data, returning "year" or "month".
func (d *PaddleTransactionData) ResolveBillingInterval(annualPriceIDs ...string) string {
	for _, it := range d.Items {
		if bc := it.Price.BillingCycle; bc != nil {
			iv := strings.ToLower(strings.TrimSpace(bc.Interval))
			if iv == "year" || (iv == "month" && bc.Frequency == 12) {
				return "year"
			}
			if iv == "month" {
				return "month"
			}
		}
		pid := strings.TrimSpace(it.Price.ID)
		for _, ap := range annualPriceIDs {
			if pid != "" && pid == strings.TrimSpace(ap) {
				return "year"
			}
		}
	}
	raw := strings.ToLower(strings.TrimSpace(d.BillingInterval))
	if raw == "" && d.CustomData != nil {
		if v, ok := d.CustomData["billing_interval"].(string); ok {
			raw = strings.ToLower(strings.TrimSpace(v))
		}
	}
	if raw == "year" || raw == "annual" || raw == "yearly" {
		return "year"
	}
	return "month"
}

// ResolveAmountCents parses Paddle's lowest-denomination total string ("2000" -> 2000).
func (d *PaddleTransactionData) ResolveAmountCents() int64 {
	for _, s := range []string{d.Details.Totals.GrandTotal, d.Details.Totals.Total} {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			return v
		}
	}
	if d.AmountCents != nil {
		return *d.AmountCents
	}
	return 0
}

// ResolveCurrency returns the 3-letter ISO currency code (defaulting to EUR).
func (d *PaddleTransactionData) ResolveCurrency() string {
	c := firstNonEmpty(d.CurrencyCode, d.Details.Totals.CurrencyCode)
	if c == "" {
		return "EUR"
	}
	return strings.ToUpper(c)
}

// ResolvePurchaseDate returns the UTC purchase date formatted as YYYY-MM-DD.
func (d *PaddleTransactionData) ResolvePurchaseDate(occurredAt string, fallbackNow time.Time) string {
	for _, cand := range []string{d.BilledAt, d.CreatedAt, occurredAt} {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
			if t, err := time.Parse(layout, cand); err == nil {
				return t.UTC().Format("2006-01-02")
			}
		}
	}
	return fallbackNow.UTC().Format("2006-01-02")
}

// PaddleAdjustmentData represents the data object on adjustment.updated webhooks.
type PaddleAdjustmentData struct {
	ID             string `json:"id"`
	Action         string `json:"action"`
	Status         string `json:"status"`
	TransactionID  string `json:"transaction_id"`
	SubscriptionID string `json:"subscription_id"`
	CustomerID     string `json:"customer_id"`
}

// IsApprovedRevocable returns true when action is refund/chargeback/credit with status approved.
func (a *PaddleAdjustmentData) IsApprovedRevocable() bool {
	if strings.ToLower(strings.TrimSpace(a.Status)) != "approved" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(a.Action)) {
	case "refund", "chargeback", "credit":
		return true
	default:
		return false
	}
}

// PaddleSubscriptionData represents the data object on subscription.* lifecycle webhooks.
type PaddleSubscriptionData struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	Items          []struct {
		Quantity int `json:"quantity"`
		Price    struct {
			ID string `json:"id"`
		} `json:"price"`
	} `json:"items"`
	CustomData     map[string]any `json:"custom_data"`
	ManagementURLs struct {
		UpdatePaymentMethod string `json:"update_payment_method"`
		Cancel              string `json:"cancel"`
	} `json:"management_urls"`
}

// LoyaltyMilestoneTarget checks whether cumulative paid months crossed milestone 18
// (permanent 15.00 EUR/mo loyalty price ID).
func LoyaltyMilestoneTarget(prevMonths, newMonths int, price18Monthly string) (priceID string, milestone int, ok bool) {
	if prevMonths < 18 && newMonths >= 18 && strings.TrimSpace(price18Monthly) != "" {
		return strings.TrimSpace(price18Monthly), 18, true
	}
	return "", 0, false
}

// SubscriptionPriceUpdate describes a Paddle PATCH /subscriptions/{id} request.
type SubscriptionPriceUpdate struct {
	SubscriptionID string
	PriceID        string
	Quantity       int
	EffectiveFrom  string
	MilestoneMonth int
}

// PaddleClient abstracts asynchronous Paddle Billing API mutations for loyalty pricing.
type PaddleClient interface {
	UpdateSubscriptionPrice(ctx context.Context, req SubscriptionPriceUpdate) error
}

// HTTPPaddleClient implements PaddleClient against Paddle Billing API v2.
type HTTPPaddleClient struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

// NewHTTPPaddleClient builds a production/sandbox HTTP Paddle Billing v2 client.
func NewHTTPPaddleClient(baseURL, apiKey string) *HTTPPaddleClient {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "https://sandbox-api.paddle.com"
	}
	return &HTTPPaddleClient{
		BaseURL: baseURL,
		APIKey:  strings.TrimSpace(apiKey),
		HTTPClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

type paddlePatchSubPayload struct {
	ProrationBillingMode string               `json:"proration_billing_mode"`
	EffectiveFrom        string               `json:"effective_from"`
	Items                []paddlePatchSubItem `json:"items"`
}

type paddlePatchSubItem struct {
	PriceID  string `json:"price_id"`
	Quantity int    `json:"quantity"`
}

// UpdateSubscriptionPrice calls PATCH /subscriptions/{id} with effective_from="next_billing_period".
func (c *HTTPPaddleClient) UpdateSubscriptionPrice(ctx context.Context, req SubscriptionPriceUpdate) error {
	if c == nil || c.APIKey == "" {
		return nil
	}
	subID := strings.TrimSpace(req.SubscriptionID)
	if subID == "" || strings.HasPrefix(subID, "txn:") {
		return nil
	}
	qty := req.Quantity
	if qty < 1 {
		qty = 1
	}
	eff := req.EffectiveFrom
	if eff == "" {
		eff = "next_billing_period"
	}
	bodyBytes, err := json.Marshal(paddlePatchSubPayload{
		ProrationBillingMode: "do_not_bill",
		EffectiveFrom:        eff,
		Items: []paddlePatchSubItem{
			{PriceID: req.PriceID, Quantity: qty},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal paddle patch: %w", err)
	}

	endpoint := c.BaseURL + "/subscriptions/" + url.PathEscape(subID)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPatch, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("build paddle patch request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	hc := c.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := hc.Do(httpReq)
	if err != nil {
		return fmt.Errorf("execute paddle patch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("paddle patch %s returned HTTP %d: %s", subID, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return nil
}
