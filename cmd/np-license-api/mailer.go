package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const (
	defaultBrevoEndpoint = "https://api.brevo.com/v3/smtp/email"
	defaultMailFrom      = "no-reply@auth.nullpunkt.xenoo.dev"
	defaultMailFromName  = "Nullpunkt Systems"
)

// MailMessage describes a transactional email sent via Brevo (EU).
type MailMessage struct {
	ToEmail     string
	ToName      string
	Subject     string
	TextContent string
	HTMLContent string
	ActionURL   string // logged ONLY to stderr/slog when DevMailLog is enabled
}

// Mailer dispatches transactional authentication and seat-invite emails.
type Mailer interface {
	Send(ctx context.Context, msg MailMessage) error
}

// BrevoMailer sends EU-only transactional emails via Brevo v3 SMTP API.
type BrevoMailer struct {
	Endpoint   string
	APIKey     string
	FromEmail  string
	FromName   string
	DevMailLog bool
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// NewBrevoMailer creates a BrevoMailer configured from runtime env values.
func NewBrevoMailer(apiKey, fromEmail, fromName string, devMailLog bool, logger *slog.Logger) *BrevoMailer {
	if strings.TrimSpace(fromEmail) == "" {
		fromEmail = defaultMailFrom
	}
	if strings.TrimSpace(fromName) == "" {
		fromName = defaultMailFromName
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &BrevoMailer{
		Endpoint:   defaultBrevoEndpoint,
		APIKey:     strings.TrimSpace(apiKey),
		FromEmail:  strings.TrimSpace(fromEmail),
		FromName:   strings.TrimSpace(fromName),
		DevMailLog: devMailLog,
		HTTPClient: &http.Client{Timeout: 10 * time.Second},
		Logger:     logger,
	}
}

type brevoAddress struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

type brevoEmailPayload struct {
	Sender      brevoAddress   `json:"sender"`
	To          []brevoAddress `json:"to"`
	Subject     string         `json:"subject"`
	TextContent string         `json:"textContent,omitempty"`
	HTMLContent string         `json:"htmlContent,omitempty"`
}

// Send transmits msg via Brevo. When DevMailLog is true, the action URL is logged
// to the server logger (never returned in HTTP responses), and if BREVO_API_KEY
// is unset in local dev mode, Send succeeds without an external network call.
func (m *BrevoMailer) Send(ctx context.Context, msg MailMessage) error {
	if m == nil {
		return errors.New("mailer not configured")
	}
	toEmail := strings.TrimSpace(msg.ToEmail)
	if toEmail == "" || !strings.Contains(toEmail, "@") {
		return errors.New("valid recipient email is required")
	}

	if m.DevMailLog {
		m.Logger.Info("dev transactional mail",
			"to", toEmail,
			"subject", msg.Subject,
			"action_url", msg.ActionURL,
		)
		if m.APIKey == "" {
			return nil
		}
	}

	if m.APIKey == "" {
		return errors.New("BREVO_API_KEY is not configured")
	}

	endpoint := strings.TrimSpace(m.Endpoint)
	if endpoint == "" {
		endpoint = defaultBrevoEndpoint
	}

	payload := brevoEmailPayload{
		Sender:      brevoAddress{Email: m.FromEmail, Name: m.FromName},
		To:          []brevoAddress{{Email: toEmail, Name: strings.TrimSpace(msg.ToName)}},
		Subject:     msg.Subject,
		TextContent: msg.TextContent,
		HTMLContent: msg.HTMLContent,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal brevo payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("build brevo request: %w", err)
	}
	req.Header.Set("api-key", m.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	hc := m.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("brevo send failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("brevo returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return nil
}

// SendPaymentGraceEmail dispatches the single 3-day payment overstretch notice via BrevoMailer.
func (m *BrevoMailer) SendPaymentGraceEmail(ctx context.Context, toEmail, updatePaymentURL, graceUntil string) error {
	return sendPaymentGraceEmail(ctx, m, toEmail, updatePaymentURL, graceUntil)
}

func sendPaymentGraceEmail(ctx context.Context, m Mailer, toEmail, updatePaymentURL, graceUntil string) error {
	if m == nil {
		return errors.New("mailer not configured")
	}
	return m.Send(ctx, MailMessage{
		ToEmail:     toEmail,
		Subject:     "Action required: update your Nullpunkt payment method (3-day grace period)",
		TextContent: "Your recent Nullpunkt subscription payment failed. Your workstation remains fully unlocked during a 3-day grace period until " + graceUntil + ".\n\nPlease update your payment method here:\n" + updatePaymentURL + "\n",
		HTMLContent: `<p>Your recent Nullpunkt subscription payment failed. Your workstation remains fully unlocked during a 3-day grace period until <strong>` + graceUntil + `</strong>.</p><p><a href="` + updatePaymentURL + `">Update Payment Method</a></p>`,
		ActionURL:   updatePaymentURL,
	})
}
