package main

import (
	"bytes"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"time"
)

type emailTone string

const (
	emailToneDefault  emailTone = "default"
	emailToneInfinite emailTone = "infinite"
	emailToneCaution  emailTone = "caution"
)

type emailSpecRow struct {
	Label      string
	Value      string
	Mono       bool
	ValueTone  emailTone
	GoldPlate  bool
	IsLastItem bool
}

type emailTemplateData struct {
	Preheader        string
	Category         string
	Tone             emailTone
	Heading          string
	Lead             string
	Rows             []emailSpecRow
	NoteTitle        string
	NoteLines        []string
	CTALabel         string
	CTAURL           string
	FallbackIntro    string
	FooterNote       string
	PortalURL        string
	AccountURL       string
	PrivacyURL       string
	ImpressumURL     string
	ShowPortalFooter bool
}

var nullpunktEmailTmpl = template.Must(template.New("nullpunkt-email").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="dark">
<meta name="supported-color-schemes" content="dark">
<title>{{.Heading}} | Nullpunkt Systems</title>
<style>
:root { color-scheme: dark; supported-color-schemes: dark; }
html, body { margin: 0 !important; padding: 0 !important; background-color: #131415 !important; color: #F2F4F7 !important; }
a { color: #E86F3A; }
@media only screen and (max-width: 600px) {
  .np-outer-pad { padding: 16px 10px !important; }
  .np-pad { padding-left: 20px !important; padding-right: 20px !important; }
  .np-spec-label, .np-spec-value { display: block !important; width: 100% !important; text-align: left !important; }
  .np-spec-label { border-bottom: none !important; padding-bottom: 2px !important; }
  .np-spec-value { padding-top: 2px !important; }
}
</style>
</head>
<body bgcolor="#131415" style="margin:0;padding:0;background-color:#131415;color:#F2F4F7;-webkit-font-smoothing:antialiased;font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
<div style="display:none;max-height:0;overflow:hidden;opacity:0;font-size:1px;line-height:1px;color:#131415;mso-hide:all;">{{.Preheader}}&nbsp;&zwnj;&nbsp;&zwnj;&nbsp;&zwnj;&nbsp;&zwnj;&nbsp;&zwnj;&nbsp;&zwnj;&nbsp;&zwnj;&nbsp;&zwnj;</div>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" bgcolor="#131415" style="width:100%;background-color:#131415;border-collapse:collapse;">
  <tr>
    <td align="center" class="np-outer-pad" style="padding:32px 16px;background-color:#131415;">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" border="0" bgcolor="#1A1C1E" style="width:100%;max-width:560px;background-color:#1A1C1E;border:1px solid #2D3136;border-radius:2px;border-collapse:separate;border-spacing:0;overflow:hidden;">
        <tr>
          <td height="2" bgcolor="{{if eq .Tone "infinite"}}#D8A83C{{else if eq .Tone "caution"}}#D99B38{{else}}#E86F3A{{end}}" style="height:2px;line-height:2px;font-size:2px;mso-line-height-rule:exactly;background-color:{{if eq .Tone "infinite"}}#D8A83C{{else if eq .Tone "caution"}}#D99B38{{else}}#E86F3A{{end}};">&nbsp;</td>
        </tr>
        <tr>
          <td class="np-pad" bgcolor="#16181A" style="padding:18px 28px;background-color:#16181A;border-bottom:1px solid #2D3136;">
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="width:100%;border-collapse:collapse;">
              <tr>
                <td valign="middle" align="left">
                  <table role="presentation" cellpadding="0" cellspacing="0" border="0" style="border-collapse:collapse;">
                    <tr>
                      <td valign="middle" width="26" height="26" align="center" bgcolor="#000000" style="width:26px;height:26px;background-color:#000000;border:1px solid #2D3136;border-radius:5px;font-family:'IBM Plex Mono',ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace;font-size:11px;font-weight:700;line-height:24px;color:#E86F3A;letter-spacing:-0.06em;">(/)</td>
                      <td valign="middle" style="padding-left:10px;font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:15px;font-weight:600;color:#F2F4F7;letter-spacing:-0.01em;">NullPunkt</td>
                    </tr>
                  </table>
                </td>
                <td valign="middle" align="right" style="font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:12px;font-weight:500;color:#8F97A3;">{{.Category}}</td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td class="np-pad" bgcolor="#1A1C1E" style="padding:28px 28px 26px 28px;background-color:#1A1C1E;">
            <h1 style="margin:0 0 12px 0;font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:20px;line-height:1.3;font-weight:600;color:#F2F4F7;letter-spacing:-0.01em;">{{.Heading}}</h1>
            <p style="margin:0 0 22px 0;font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:14px;line-height:1.6;color:#BDC4CE;">{{.Lead}}</p>
            {{- if .Rows}}
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" bgcolor="#16181A" style="width:100%;background-color:#16181A;border:1px solid #2D3136;border-radius:2px;border-collapse:separate;border-spacing:0;margin:0 0 22px 0;">
              {{- range .Rows}}
              <tr>
                <td class="np-spec-label" valign="middle" style="padding:11px 14px;{{if not .IsLastItem}}border-bottom:1px solid #2D3136;{{end}}font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:12px;font-weight:500;color:#8F97A3;width:36%;">{{.Label}}</td>
                <td class="np-spec-value" valign="middle" align="right" style="padding:11px 14px;{{if not .IsLastItem}}border-bottom:1px solid #2D3136;{{end}}font-family:{{if .Mono}}'IBM Plex Mono',ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace{{else}}'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif{{end}};font-size:13px;font-weight:600;color:{{if eq .ValueTone "caution"}}#D99B38{{else}}#F2F4F7{{end}};font-variant-numeric:tabular-nums;overflow-wrap:break-word;word-break:break-word;">
                  {{- if .GoldPlate}}
                  <span style="display:inline-block;padding:3px 8px;background-color:#2A2110;border:1px solid #D8A83C;border-radius:2px;color:#F7DC88;font-family:'IBM Plex Mono',ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace;font-size:12px;font-weight:600;letter-spacing:0.02em;">{{.Value}}</span>
                  {{- else}}
                  {{.Value}}
                  {{- end}}
                </td>
              </tr>
              {{- end}}
            </table>
            {{- end}}
            {{- if .NoteLines}}
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" bgcolor="#222528" style="width:100%;background-color:#222528;border:1px solid #2D3136;border-left:2px solid {{if eq .Tone "infinite"}}#D8A83C{{else if eq .Tone "caution"}}#D99B38{{else}}#E86F3A{{end}};border-radius:2px;border-collapse:separate;border-spacing:0;margin:0 0 22px 0;">
              <tr>
                <td style="padding:13px 16px;">
                  {{- if .NoteTitle}}
                  <div style="margin:0 0 6px 0;font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:12px;font-weight:500;color:#8F97A3;">{{.NoteTitle}}</div>
                  {{- end}}
                  {{- range $i, $line := .NoteLines}}
                  <p style="margin:{{if gt $i 0}}8px{{else}}0{{end}} 0 0 0;font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:14px;line-height:1.55;color:#F2F4F7;overflow-wrap:break-word;word-break:break-word;">{{$line}}</p>
                  {{- end}}
                </td>
              </tr>
            </table>
            {{- end}}
            {{- if .CTAURL}}
            <table role="presentation" cellpadding="0" cellspacing="0" border="0" style="border-collapse:collapse;margin:0 0 22px 0;">
              <tr>
                <td align="center" bgcolor="#E86F3A" style="background-color:#E86F3A;border-radius:2px;">
                  <a href="{{.CTAURL}}" target="_blank" rel="noopener noreferrer" style="display:inline-block;padding:12px 22px;font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:14px;font-weight:600;line-height:1.2;color:#111213;text-decoration:none;border-radius:2px;background-color:#E86F3A;">{{.CTALabel}}</a>
                </td>
              </tr>
            </table>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" bgcolor="#16181A" style="width:100%;background-color:#16181A;border:1px solid #2D3136;border-radius:2px;border-collapse:separate;border-spacing:0;">
              <tr>
                <td style="padding:11px 14px;">
                  <div style="margin:0 0 5px 0;font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:12px;line-height:1.4;color:#8F97A3;">{{.FallbackIntro}}</div>
                  <div style="font-family:'IBM Plex Mono',ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace;font-size:12px;line-height:1.5;color:#BDC4CE;overflow-wrap:anywhere;word-break:break-word;">{{.CTAURL}}</div>
                </td>
              </tr>
            </table>
            {{- end}}
          </td>
        </tr>
        <tr>
          <td class="np-pad" bgcolor="#16181A" style="padding:16px 28px;background-color:#16181A;border-top:1px solid #2D3136;">
            <p style="margin:0 0 10px 0;font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:12px;line-height:1.55;color:#8F97A3;">{{.FooterNote}}</p>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="width:100%;border-collapse:collapse;">
              <tr>
                <td align="left" style="font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:12px;color:#8F97A3;">Nullpunkt Systems &middot; Engineered in Germany (EU)</td>
                {{- if .ShowPortalFooter}}
                <td align="right" style="font-family:'IBM Plex Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:12px;color:#8F97A3;">
                  <a href="{{.AccountURL}}" style="color:#8F97A3;text-decoration:underline;">Account</a>
                  &nbsp;&middot;&nbsp;
                  <a href="{{.PrivacyURL}}" style="color:#8F97A3;text-decoration:underline;">Privacy</a>
                  &nbsp;&middot;&nbsp;
                  <a href="{{.ImpressumURL}}" style="color:#8F97A3;text-decoration:underline;">Impressum</a>
                </td>
                {{- end}}
              </tr>
            </table>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>
`))

func normalizeHTTPURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return trimmed
}

func normalizePortalBaseURL(raw string) string {
	return strings.TrimRight(normalizeHTTPURL(raw), "/")
}

func sanitizeHeaderText(raw string) string {
	cleaned := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw)
	return strings.Join(strings.Fields(cleaned), " ")
}

func extractHostLabel(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "Nullpunkt Account Portal"
	}
	return u.Host
}

func splitNoteLines(raw string) []string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	rawLines := strings.Split(normalized, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func formatGraceTimestamp(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "72 hours from invoice notice"
	}
	if ts, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return ts.UTC().Format("2006-01-02 15:04 UTC")
	}
	return trimmed
}

func renderNullpunktEmailHTML(data emailTemplateData) string {
	if data.Tone == "" {
		data.Tone = emailToneDefault
	}
	if data.FallbackIntro == "" {
		data.FallbackIntro = "If the button does not open, copy this link into your browser:"
	}
	if len(data.Rows) > 0 {
		for i := range data.Rows {
			data.Rows[i].IsLastItem = (i == len(data.Rows)-1)
		}
	}
	data.CTAURL = normalizeHTTPURL(data.CTAURL)
	base := normalizePortalBaseURL(data.PortalURL)
	if base != "" {
		data.PortalURL = base
		data.AccountURL = base + "/account.html"
		data.PrivacyURL = base + "/privacy.html"
		data.ImpressumURL = base + "/impressum.html"
		data.ShowPortalFooter = true
	}

	var buf bytes.Buffer
	if err := nullpunktEmailTmpl.Execute(&buf, data); err != nil {
		// Template is static and compiled at init; fallback stays safe plain escaped text.
		return "<p>" + template.HTMLEscapeString(data.Heading) + "</p>"
	}
	return buf.String()
}

func buildMagicLinkEmail(verifyURL, portalBaseURL string) (subject, textBody, htmlBody string) {
	subject = "Sign in to Nullpunkt Systems"
	dest := extractHostLabel(firstNonEmpty(portalBaseURL, verifyURL))
	textBody = fmt.Sprintf(
		"Sign in to Nullpunkt Systems\n\n"+
			"Use the single-use sign-in link below to access your account. It expires automatically in 15 minutes.\n\n"+
			"Validity: 15 minutes (single-use)\n"+
			"Destination: %s\n\n"+
			"Sign in:\n%s\n\n"+
			"If you did not request this sign-in link, you can safely ignore this email.\n",
		dest, verifyURL,
	)
	htmlBody = renderNullpunktEmailHTML(emailTemplateData{
		Preheader: "Your single-use Nullpunkt Systems sign-in link (valid for 15 minutes).",
		Category:  "Account Sign-In",
		Tone:      emailToneDefault,
		Heading:   "Sign in to Nullpunkt Systems",
		Lead:      "Use the single-use link below to sign in to your Nullpunkt account. For your security, this link expires automatically after 15 minutes.",
		Rows: []emailSpecRow{
			{Label: "Validity", Value: "15 minutes (single-use)", Mono: true},
			{Label: "Destination", Value: dest, Mono: true},
		},
		CTALabel:   "Sign In to Nullpunkt",
		CTAURL:     verifyURL,
		FooterNote: "If you did not request this sign-in link, you can safely ignore this email. No changes were made to your account.",
		PortalURL:  portalBaseURL,
	})
	return subject, textBody, htmlBody
}

func buildLicenseGiftEmail(tier string, durationDays int, infinite bool, message, portalURL, portalBaseURL string) (subject, textBody, htmlBody string) {
	tierUpper := strings.ToUpper(sanitizeHeaderText(tier))
	if tierUpper == "" {
		tierUpper = "PRO"
	}
	dayUnit := "days"
	if durationDays == 1 {
		dayUnit = "day"
	}
	summary := fmt.Sprintf("+%d %s %s", durationDays, dayUnit, tierUpper)
	validity := fmt.Sprintf("+%d %s", durationDays, dayUnit)
	tone := emailToneDefault
	if infinite {
		summary = "Infinite " + tierUpper + " Access"
		validity = "Lifetime (auto-renewing)"
		tone = emailToneInfinite
	}
	subject = "You received a Nullpunkt license gift (" + summary + ")"

	noteLines := splitNoteLines(message)
	var tb strings.Builder
	fmt.Fprintf(&tb, "You received a Nullpunkt license gift (%s).\n\n", summary)
	fmt.Fprintf(&tb, "Entitlement: %s\n", summary)
	fmt.Fprintf(&tb, "Tier: %s\n", tierUpper)
	fmt.Fprintf(&tb, "Validity: %s\n", validity)
	if len(noteLines) > 0 {
		tb.WriteString("\nMessage from Nullpunkt:\n")
		for _, line := range noteLines {
			tb.WriteString(line + "\n")
		}
	}
	fmt.Fprintf(&tb, "\nOpen Account Portal or refresh your desktop application to activate:\n%s\n", portalURL)
	textBody = tb.String()

	htmlBody = renderNullpunktEmailHTML(emailTemplateData{
		Preheader: "A Nullpunkt license gift (" + summary + ") has been added to your account.",
		Category:  "License Gift",
		Tone:      tone,
		Heading:   "You received a Nullpunkt license gift",
		Lead:      "A Nullpunkt Systems license grant has been applied to your account. Open the Account Portal or refresh your desktop application to activate it.",
		Rows: []emailSpecRow{
			{Label: "Entitlement", Value: summary, Mono: true, GoldPlate: infinite},
			{Label: "Tier", Value: tierUpper, Mono: true},
			{Label: "Validity", Value: validity, Mono: true},
		},
		NoteTitle:  "Message",
		NoteLines:  noteLines,
		CTALabel:   "Open Account Portal",
		CTAURL:     portalURL,
		FooterNote: "Manage active entitlements and download offline .nplic license files anytime in your Account Portal.",
		PortalURL:  portalBaseURL,
	})
	return subject, textBody, htmlBody
}

func buildPaymentGraceEmail(updatePaymentURL, graceUntil, portalBaseURL string) (subject, textBody, htmlBody string) {
	subject = "Action required: update your Nullpunkt payment method (3-day grace period)"
	formattedGrace := formatGraceTimestamp(graceUntil)
	textBody = fmt.Sprintf(
		"Action required: update your Nullpunkt payment method\n\n"+
			"Your recent Nullpunkt subscription payment failed. Your workstation remains fully unlocked during a 3-day grace period until %s.\n\n"+
			"Status: Payment Due (3-day grace active)\n"+
			"Grace ends: %s\n\n"+
			"Update your payment method:\n%s\n\n"+
			"If you already updated your billing details, no further action is needed.\n",
		formattedGrace, formattedGrace, updatePaymentURL,
	)
	htmlBody = renderNullpunktEmailHTML(emailTemplateData{
		Preheader: "Your workstation stays unlocked during a 3-day grace period until " + formattedGrace + ".",
		Category:  "Payment Grace",
		Tone:      emailToneCaution,
		Heading:   "Action required: update your payment method",
		Lead:      "Your recent Nullpunkt subscription renewal could not be processed. Your workstation remains fully unlocked during the 3-day grace period so your work is not interrupted.",
		Rows: []emailSpecRow{
			{Label: "Status", Value: "Payment Due (Grace Active)", Mono: true, ValueTone: emailToneCaution},
			{Label: "Grace Ends", Value: formattedGrace, Mono: true},
			{Label: "Workstation", Value: "Unlocked during grace window"},
		},
		CTALabel:   "Update Payment Method",
		CTAURL:     updatePaymentURL,
		FooterNote: "If you have already updated your payment details, no further action is needed.",
		PortalURL:  portalBaseURL,
	})
	return subject, textBody, htmlBody
}

func buildStudentVerifyEmail(institution, confirmURL, portalBaseURL string) (subject, textBody, htmlBody string) {
	inst := sanitizeHeaderText(institution)
	subject = "Confirm your Nullpunkt student discount (" + inst + ")"
	textBody = fmt.Sprintf(
		"Confirm your Nullpunkt student discount\n\n"+
			"Verify your academic email address to activate the 50%% Nullpunkt Pro student discount for %s (valid for 12 months).\n\n"+
			"Institution: %s\n"+
			"Discount: 50%% off Nullpunkt Pro (12 months)\n\n"+
			"Confirm student status:\n%s\n\n"+
			"If you did not request student verification, you can safely ignore this email.\n",
		inst, inst, confirmURL,
	)
	htmlBody = renderNullpunktEmailHTML(emailTemplateData{
		Preheader: "Confirm your academic email for " + inst + " to unlock 50% off Nullpunkt Pro.",
		Category:  "Student Verification",
		Tone:      emailToneDefault,
		Heading:   "Confirm your student discount",
		Lead:      "Confirm your academic email address below to activate the 50% Nullpunkt Pro student discount on your account for 12 months.",
		Rows: []emailSpecRow{
			{Label: "Institution", Value: inst},
			{Label: "Discount", Value: "50% off Nullpunkt Pro (12 months)", Mono: true},
			{Label: "Scope", Value: "Monthly or Annual Pro"},
		},
		CTALabel:   "Confirm Student Status",
		CTAURL:     confirmURL,
		FooterNote: "If you did not request student discount verification for this email address, you can safely ignore this message.",
		PortalURL:  portalBaseURL,
	})
	return subject, textBody, htmlBody
}

func buildEnterpriseSeatEmail(orgName, portalURL, portalBaseURL string) (subject, textBody, htmlBody string) {
	org := sanitizeHeaderText(orgName)
	subject = "You have been assigned a Nullpunkt Enterprise seat"
	textBody = fmt.Sprintf(
		"Enterprise seat assigned\n\n"+
			"You have been assigned a Nullpunkt Enterprise seat in %s.\n\n"+
			"Organization: %s\n"+
			"Plan: Nullpunkt Enterprise\n\n"+
			"Sign in to the Account Portal to connect your desktop app or download your offline .nplic license:\n%s\n",
		org, org, portalURL,
	)
	htmlBody = renderNullpunktEmailHTML(emailTemplateData{
		Preheader: "You have been assigned a Nullpunkt Enterprise seat in " + org + ".",
		Category:  "Enterprise Seat",
		Tone:      emailToneDefault,
		Heading:   "Enterprise seat assigned",
		Lead:      "An organization administrator has assigned you a Nullpunkt Enterprise seat. Sign in to the Account Portal to connect your desktop IDE or download your offline .nplic license.",
		Rows: []emailSpecRow{
			{Label: "Organization", Value: org},
			{Label: "Plan", Value: "Nullpunkt Enterprise", Mono: true},
			{Label: "Activation", Value: "Desktop sign-in or offline .nplic"},
		},
		CTALabel:   "Open Account Portal",
		CTAURL:     portalURL,
		FooterNote: "Your seat is managed by your organization administrator in the Nullpunkt Account Portal.",
		PortalURL:  portalBaseURL,
	})
	return subject, textBody, htmlBody
}
