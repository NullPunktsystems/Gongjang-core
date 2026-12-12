// Package bugreport implements Nullpunkt's privacy-preserving, secret-scrubbing
// bug report schema, validation, GitHub repository router, and explicit HTTP client.
package bugreport

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MinTitleRunes       = 5
	MaxTitleRunes       = 160
	MinDescriptionRunes = 10
	MaxDescriptionRunes = 8000
	MaxStepsRunes       = 4000
	MaxDiagnosticsRunes = 8192
	MaxContactRunes     = 160
)

// Request is the payload submitted to POST /api/v1/bug-report.
type Request struct {
	Product         string `json:"product"`
	Severity        string `json:"severity"`
	Source          string `json:"source,omitempty"`
	Title           string `json:"title"`
	Description     string `json:"description"`
	Steps           string `json:"steps,omitempty"`
	AppVersion      string `json:"app_version,omitempty"`
	OSArch          string `json:"os_arch,omitempty"`
	LicenseTier     string `json:"license_tier,omitempty"`
	Diagnostics     string `json:"diagnostics,omitempty"`
	Contact         string `json:"contact,omitempty"`
	WebsiteHoneypot string `json:"website_honeypot,omitempty"`
}

// Response is returned by POST /api/v1/bug-report.
type Response struct {
	ReportID    string `json:"report_id"`
	Status      string `json:"status"` // created | queued_local | accepted
	Repo        string `json:"repo,omitempty"`
	IssueNumber int    `json:"issue_number,omitempty"`
	IssueURL    string `json:"issue_url,omitempty"`
	Message     string `json:"message,omitempty"`
}

var (
	reMullvadToken   = regexp.MustCompile(`(?i)\bNP-PRO-[A-Z0-9-]{8,}\b`)
	rePaddleKey      = regexp.MustCompile(`\bpdl_(?:sdbx|live)_[A-Za-z0-9_]+\b`)
	rePaddleWebhook  = regexp.MustCompile(`\bpdl_ntfset_[A-Za-z0-9_]+\b`)
	rePEMBlock       = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+-----.*?-----END [A-Z0-9 ]+-----`)
	reHex128         = regexp.MustCompile(`\b[0-9a-fA-F]{128}\b`)
	reIBAN           = regexp.MustCompile(`\b[A-Z]{2}[0-9]{2}[A-Z0-9]{11,30}\b`)
	reAuthBearer     = regexp.MustCompile(`(?i)Authorization\s*:\s*Bearer\s+[^\s"']+`)
	reNplicSig       = regexp.MustCompile(`"sig_b64"\s*:\s*"[^"]+"`)
	reNplicPayload   = regexp.MustCompile(`"payload_b64"\s*:\s*"[^"]+"`)
	reLinuxHomePath  = regexp.MustCompile(`/home/[^/\s"'` + "`" + `]+/`)
	reMacHomePath    = regexp.MustCompile(`/Users/[^/\s"'` + "`" + `]+/`)
)

// SanitizeText redacts Nullpunkt tokens, .nplic signatures, Paddle secrets,
// PEM blocks, 128-hex private keys, IBANs, Authorization Bearer headers, and
// local home directory usernames before any network transmission or GitHub publish.
func SanitizeText(s string) string {
	if s == "" {
		return ""
	}
	out := strings.ReplaceAll(s, "\x00", "")
	out = rePEMBlock.ReplaceAllString(out, "[REDACTED-PEM]")
	out = reMullvadToken.ReplaceAllString(out, "[REDACTED-TOKEN]")
	out = rePaddleKey.ReplaceAllString(out, "[REDACTED-PADDLE-KEY]")
	out = rePaddleWebhook.ReplaceAllString(out, "[REDACTED-PADDLE-WEBHOOK]")
	out = reNplicSig.ReplaceAllString(out, `"sig_b64":"[REDACTED-NPLIC-SIG]"`)
	out = reNplicPayload.ReplaceAllString(out, `"payload_b64":"[REDACTED-NPLIC-PAYLOAD]"`)
	out = reAuthBearer.ReplaceAllString(out, "Authorization: Bearer [REDACTED]")
	out = reHex128.ReplaceAllString(out, "[REDACTED-HEX-KEY]")
	out = reIBAN.ReplaceAllString(out, "[REDACTED-IBAN]")
	out = reLinuxHomePath.ReplaceAllString(out, "~/")
	out = reMacHomePath.ReplaceAllString(out, "~/")
	return out
}

// SanitizeRequest returns a copy of req with all user-supplied text fields
// scrubbed via SanitizeText and normalized.
func SanitizeRequest(req Request) Request {
	req.Product = strings.ToLower(strings.TrimSpace(req.Product))
	req.Severity = strings.ToLower(strings.TrimSpace(req.Severity))
	req.Source = strings.ToLower(strings.TrimSpace(req.Source))
	if req.Source == "" {
		req.Source = "app"
	}
	req.Title = strings.TrimSpace(SanitizeText(req.Title))
	req.Description = strings.TrimSpace(SanitizeText(req.Description))
	req.Steps = strings.TrimSpace(SanitizeText(req.Steps))
	req.AppVersion = strings.TrimSpace(SanitizeText(req.AppVersion))
	req.OSArch = strings.TrimSpace(SanitizeText(req.OSArch))
	req.LicenseTier = strings.TrimSpace(SanitizeText(req.LicenseTier))
	req.Diagnostics = strings.TrimSpace(SanitizeText(req.Diagnostics))
	req.Contact = strings.TrimSpace(SanitizeText(req.Contact))
	return req
}

// Validate checks product, severity, source, and field length bounds.
func Validate(req Request) error {
	prod := strings.ToLower(strings.TrimSpace(req.Product))
	if _, _, ok := TargetGitHubRepo(prod); !ok {
		return fmt.Errorf("bugreport: unsupported product %q (expected aperture|trace|core|server|web)", req.Product)
	}
	switch strings.ToLower(strings.TrimSpace(req.Severity)) {
	case "bug", "crash", "ui", "feature":
	default:
		return fmt.Errorf("bugreport: unsupported severity %q (expected bug|crash|ui|feature)", req.Severity)
	}
	switch strings.ToLower(strings.TrimSpace(req.Source)) {
	case "", "app", "cli", "web":
	default:
		return fmt.Errorf("bugreport: unsupported source %q (expected app|cli|web)", req.Source)
	}

	titleLen := utf8.RuneCountInString(strings.TrimSpace(req.Title))
	if titleLen < MinTitleRunes || titleLen > MaxTitleRunes {
		return fmt.Errorf("bugreport: title must be %d to %d characters", MinTitleRunes, MaxTitleRunes)
	}
	descLen := utf8.RuneCountInString(strings.TrimSpace(req.Description))
	if descLen < MinDescriptionRunes || descLen > MaxDescriptionRunes {
		return fmt.Errorf("bugreport: description must be %d to %d characters", MinDescriptionRunes, MaxDescriptionRunes)
	}
	if utf8.RuneCountInString(req.Steps) > MaxStepsRunes {
		return fmt.Errorf("bugreport: steps exceeds %d character limit", MaxStepsRunes)
	}
	if utf8.RuneCountInString(req.Diagnostics) > MaxDiagnosticsRunes {
		return fmt.Errorf("bugreport: diagnostics exceeds %d character limit", MaxDiagnosticsRunes)
	}
	if utf8.RuneCountInString(req.Contact) > MaxContactRunes {
		return fmt.Errorf("bugreport: contact exceeds %d character limit", MaxContactRunes)
	}
	if strings.TrimSpace(req.WebsiteHoneypot) != "" {
		return errors.New("bugreport: honeypot field must be empty")
	}
	return nil
}

// TargetGitHubRepo maps a canonical Nullpunkt product slug to its GitHub
// repository owner and name.
func TargetGitHubRepo(product string) (owner, repo string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(product)) {
	case "aperture":
		return "NullPunktsystems", "Aperture", true
	case "trace":
		return "NullPunktsystems", "Trace", true
	case "core", "server":
		return "NullPunktsystems", "Gongjang-core", true
	case "web":
		return "NullPunktsystems", "Nullpunkt-web", true
	default:
		return "", "", false
	}
}
