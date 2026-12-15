package main

import (
	"html"
	"strings"
	"testing"
)

func TestTransactionalEmailTemplates(t *testing.T) {
	const portalBase = "https://nullpunkt.xenoo.dev"

	cases := []struct {
		name            string
		build           func() (subject, text, html string)
		wantSubjectPart string
		wantHTMLParts   []string
		forbidHTMLParts []string
	}{
		{
			name: "magic_link",
			build: func() (string, string, string) {
				return buildMagicLinkEmail("https://api-sandbox.nullpunkt.xenoo.dev/api/v1/auth/magic-link/verify?token=tok123&next=%2Faccount.html", portalBase)
			},
			wantSubjectPart: "Sign in to Nullpunkt Systems",
			wantHTMLParts: []string{
				"<!DOCTYPE html>",
				"bgcolor=\"#131415\"",
				"background-color:#1A1C1E",
				"background-color:#E86F3A",
				"color:#111213",
				"Account Sign-In",
				"15 minutes (single-use)",
				"Sign In to Nullpunkt",
				"https://nullpunkt.xenoo.dev/privacy.html",
				"https://nullpunkt.xenoo.dev/impressum.html",
			},
			forbidHTMLParts: []string{"ZgotmplZ", "<img", "fonts.googleapis.com", "\u2014", "gongjang"},
		},
		{
			name: "license_gift_infinite_with_note",
			build: func() (string, string, string) {
				return buildLicenseGiftEmail("pro", 0, true, "Welcome aboard.\nEnjoy Aperture.", portalBase+"/account.html", portalBase)
			},
			wantSubjectPart: "Infinite PRO Access",
			wantHTMLParts: []string{
				"License Gift",
				"#D8A83C",
				"#F7DC88",
				"#2A2110",
				"Infinite PRO Access",
				"Lifetime (auto-renewing)",
				"Welcome aboard.",
				"Enjoy Aperture.",
				"Open Account Portal",
			},
			forbidHTMLParts: []string{"ZgotmplZ", "<img", "fonts.googleapis.com", "\u2014", "gongjang"},
		},
		{
			name: "license_gift_fixed_without_note",
			build: func() (string, string, string) {
				return buildLicenseGiftEmail("pro", 30, false, "   \n  ", portalBase+"/account.html", portalBase)
			},
			wantSubjectPart: "+30 days PRO",
			wantHTMLParts: []string{
				"License Gift",
				"+30 days PRO",
				"+30 days",
				"Open Account Portal",
			},
			forbidHTMLParts: []string{"ZgotmplZ", "background-color:#222528", "#2A2110", "<img", "\u2014"},
		},
		{
			name: "payment_grace",
			build: func() (string, string, string) {
				return buildPaymentGraceEmail("https://checkout.paddle.com/update/sub_123", "2026-12-18T16:45:00Z", portalBase)
			},
			wantSubjectPart: "3-day grace period",
			wantHTMLParts: []string{
				"Payment Grace",
				"#D99B38",
				"Payment Due (Grace Active)",
				"2026-12-18 16:45 UTC",
				"Update Payment Method",
			},
			forbidHTMLParts: []string{"ZgotmplZ", "<img", "fonts.googleapis.com", "\u2014", "gongjang"},
		},
		{
			name: "student_verify",
			build: func() (string, string, string) {
				return buildStudentVerifyEmail("Technical University of Munich", "https://api-sandbox.nullpunkt.xenoo.dev/api/v1/student/verify/confirm?token=stu_1", portalBase)
			},
			wantSubjectPart: "Technical University of Munich",
			wantHTMLParts: []string{
				"Student Verification",
				"Technical University of Munich",
				"50% off Nullpunkt Pro (12 months)",
				"Confirm Student Status",
			},
			forbidHTMLParts: []string{"ZgotmplZ", "<img", "fonts.googleapis.com", "\u2014", "gongjang"},
		},
		{
			name: "enterprise_seat",
			build: func() (string, string, string) {
				return buildEnterpriseSeatEmail("AeroLabs GmbH", portalBase+"/account.html", portalBase)
			},
			wantSubjectPart: "Nullpunkt Enterprise seat",
			wantHTMLParts: []string{
				"Enterprise Seat",
				"AeroLabs GmbH",
				"Nullpunkt Enterprise",
				"Open Account Portal",
			},
			forbidHTMLParts: []string{"ZgotmplZ", "<img", "fonts.googleapis.com", "\u2014", "gongjang"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			subj, text, htmlBody := tc.build()
			if !strings.Contains(subj, tc.wantSubjectPart) {
				t.Fatalf("subject %q missing %q", subj, tc.wantSubjectPart)
			}
			if strings.TrimSpace(text) == "" {
				t.Fatal("expected non-empty plain-text fallback")
			}
			if strings.Contains(text, "\u2014") {
				t.Fatalf("plain-text body contains forbidden em-dash: %q", text)
			}
			unescaped := html.UnescapeString(htmlBody)
			for _, want := range tc.wantHTMLParts {
				if !strings.Contains(htmlBody, want) && !strings.Contains(unescaped, want) {
					t.Errorf("HTML missing expected fragment %q", want)
				}
			}
			for _, forbid := range tc.forbidHTMLParts {
				if strings.Contains(htmlBody, forbid) {
					t.Errorf("HTML contains forbidden fragment %q", forbid)
				}
			}
		})
	}
}

func TestTransactionalEmailHTMLEscaping(t *testing.T) {
	const xss = `<script>alert("xss")</script>`
	_, _, giftHTML := buildLicenseGiftEmail("pro", 14, false, xss, "https://nullpunkt.xenoo.dev/account.html", "https://nullpunkt.xenoo.dev")
	if strings.Contains(giftHTML, "<script>") {
		t.Fatal("license gift HTML failed to escape script tag in message")
	}
	if !strings.Contains(giftHTML, "&lt;script&gt;") {
		t.Fatal("license gift HTML missing escaped script text")
	}

	_, _, orgHTML := buildEnterpriseSeatEmail(`<b>Evil Org</b>`, "https://nullpunkt.xenoo.dev/account.html", "https://nullpunkt.xenoo.dev")
	if strings.Contains(orgHTML, "<b>Evil Org</b>") {
		t.Fatal("enterprise seat HTML failed to escape organization name")
	}

	_, _, stuHTML := buildStudentVerifyEmail(`<img src=x onerror=alert(1)>`, "https://api-sandbox.nullpunkt.xenoo.dev/verify?t=1", "https://nullpunkt.xenoo.dev")
	if strings.Contains(stuHTML, "<img src=x") {
		t.Fatal("student verify HTML failed to escape institution name")
	}

	// Unsafe portal URL scheme should not produce footer links.
	_, _, badPortalHTML := buildMagicLinkEmail("https://api-sandbox.nullpunkt.xenoo.dev/verify?t=1", "javascript:alert(1)")
	if strings.Contains(badPortalHTML, "javascript:") {
		t.Fatal("unsafe portal base URL leaked into HTML footer")
	}

	// Unsafe CTA URL scheme must not emit #ZgotmplZ or leak javascript: into fallback text.
	_, _, badCTAHTML := buildPaymentGraceEmail("javascript:alert(1)", "", "https://nullpunkt.xenoo.dev")
	if strings.Contains(badCTAHTML, "javascript:") || strings.Contains(badCTAHTML, "ZgotmplZ") {
		t.Fatal("unsafe CTA URL leaked into button or fallback box")
	}
	if !strings.Contains(badCTAHTML, "72 hours from invoice notice") {
		t.Fatal("expected empty grace timestamp fallback text")
	}

	// Non-RFC3339 grace timestamp preserves trimmed value cleanly.
	_, _, rawGraceHTML := buildPaymentGraceEmail("https://nullpunkt.xenoo.dev/account.html", "  Dec 20, 2026  ", "")
	if !strings.Contains(rawGraceHTML, "Dec 20, 2026") {
		t.Fatal("expected non-RFC3339 grace timestamp fallback")
	}

	// Singular day unit and CRLF header sanitization.
	oneDaySubj, oneDayText, oneDayHTML := buildLicenseGiftEmail("pro\r\nBcc:evil@example.com", 1, false, "", "https://nullpunkt.xenoo.dev/account.html", "https://nullpunkt.xenoo.dev")
	if strings.ContainsAny(oneDaySubj, "\r\n") {
		t.Fatalf("subject retained newline characters: %q", oneDaySubj)
	}
	if !strings.Contains(oneDaySubj, "+1 day ") || !strings.Contains(oneDayText, "+1 day ") {
		t.Fatalf("expected singular '+1 day' in subject/text, got %q", oneDaySubj)
	}
	if !strings.Contains(oneDayHTML, "mso-line-height-rule:exactly") || !strings.Contains(oneDayHTML, ".np-spec-label { border-bottom: none !important;") {
		t.Fatal("expected Outlook 2px rail and mobile spec stacking CSS guards")
	}
}

func TestSendPaymentGraceEmailLegacyWrapper(t *testing.T) {
	capMailer := &captureMailer{}
	if err := sendPaymentGraceEmail(t.Context(), capMailer, "user@example.com", "https://checkout.paddle.com/update/sub_1", "2026-12-18T16:45:00Z"); err != nil {
		t.Fatalf("sendPaymentGraceEmail failed: %v", err)
	}
	msg, ok := capMailer.Last()
	if !ok {
		t.Fatal("expected captured payment grace email")
	}
	if !strings.Contains(msg.HTMLContent, "<!DOCTYPE html>") || !strings.Contains(msg.HTMLContent, "#D99B38") {
		t.Fatal("expected Precision Dark HTML payment grace email")
	}
}
