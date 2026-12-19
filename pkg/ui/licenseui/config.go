// Package licenseui provides reusable, domain-agnostic Gio UI controls for
// Nullpunkt hybrid account sign-in, trial status display, account management,
// and air-gapped .nplic license activation.
package licenseui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/license/authclient"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/filedialog"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Config wires a host desktop application's license state, browser loopback
// auth client, air-gapped .nplic importer, and portal URLs into licenseui
// modals and popovers.
type Config struct {
	AppName          string
	AppID            string
	InStandardBundle bool
	PortalAccountURL string
	PortalSeatsURL   string
	UpdatePaymentURL string
	Status           func() license.Status
	HasDesktopAuth   func() bool
	OnSignIn         func(ctx context.Context) (*authclient.LoginResult, error)
	OnRefresh        func(ctx context.Context) (*authclient.LoginResult, error)
	OnSignOut        func() error
	OnImportFile     func(path string) (license.Status, string, error)
	OnImportBytes    func(raw []byte) (license.Status, string, error)
	OnReloadDisk     func() license.Status
	OnOpenURL           func(url string) error
	OnAckGift           func(ctx context.Context, giftID string) error
	AllowFreeEvaluation bool
	OnContinueFree      func()
	// OnInvalidate optionally wakes the host Gio window (e.g. w.Invalidate) when
	// async OAuth sign-in, license refresh, or file-picker goroutines complete.
	OnInvalidate func()
}

// pickNplicFile is a package-level hook around filedialog.PickOpenFile so
// headless unit tests can exercise the 1-click picker path deterministically.
var pickNplicFile = func() (string, error) {
	return filedialog.PickOpenFile(
		"Load Air-Gapped .nplic License",
		"Nullpunkt License (*.nplic)",
		"*.nplic",
	)
}

// openBrowserURL is a package-level hook around defaultOpenBrowser so headless
// unit tests can exercise the nil-OnOpenURL fallback without launching a browser.
var openBrowserURL = defaultOpenBrowser

func validateBrowserURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid portal URL: %w", err)
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("unsupported portal URL scheme %q", u.Scheme)
	}
	return u.String(), nil
}

func defaultOpenBrowser(targetURL string) error {
	clean, err := validateBrowserURL(targetURL)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", clean)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", clean)
	default:
		cmd = exec.Command("xdg-open", clean)
	}
	return cmd.Start()
}

func currentStatus(cfg Config) license.Status {
	if cfg.Status != nil {
		return cfg.Status()
	}
	return license.Status{Code: license.CodeNoLicense}
}

func isActiveStatus(st license.Status) bool {
	return st.Code == license.CodeOK && st.Valid && st.Payload != nil
}

func isActiveStatusForConfig(cfg Config, st license.Status) bool {
	if cfg.AppID != "" {
		return st.AllowsApp(cfg.AppID, cfg.InStandardBundle)
	}
	return isActiveStatus(st)
}

func hasDesktopAuth(cfg Config) bool {
	return cfg.HasDesktopAuth != nil && cfg.HasDesktopAuth()
}

func formatTierTitle(st license.Status) string {
	if !isActiveStatus(st) {
		switch st.Code {
		case license.CodeExpired:
			return "Expired"
		case license.CodeRevoked:
			return "Revoked"
		case license.CodeBadSignature:
			return "Invalid Signature"
		case license.CodeKeyScopeViolation:
			return "Key Scope Violation"
		case license.CodeBuildNewerThanPerpetual:
			return "Perpetual Cutoff Exceeded"
		case license.CodeClockBeforeBuild:
			return "Clock Skew Detected"
		case license.CodeCorruptFile:
			return "Corrupt License File"
		default:
			return "Unlicensed"
		}
	}
	switch st.Payload.Tier {
	case license.TierTrialPro:
		return "Pro 14-Day Trial"
	case license.TierTrialEnt:
		return "Enterprise 30-Day Trial"
	case license.TierEvalEnt:
		return "Offline Enterprise Eval"
	case license.TierEnterprise:
		if st.IsInfinite() {
			return "Enterprise (Infinite)"
		}
		return "Enterprise"
	case license.TierPro:
		if st.IsInfinite() {
			return "Pro (Infinite)"
		}
		if st.PerpetualFallback {
			return "Pro (Perpetual Fallback)"
		}
		return "Pro"
	default:
		return "Active License"
	}
}

func formatModeLabel(st license.Status) string {
	if !isActiveStatus(st) {
		return "Not activated"
	}
	if st.IsAccountBacked() {
		return "Account-backed .nplic"
	}
	return "Air-Gapped .nplic"
}

func formatValidityLine(st license.Status, now time.Time) string {
	if !isActiveStatus(st) {
		if msg := strings.TrimSpace(st.Message); msg != "" {
			return msg
		}
		return "Sign in or load an air-gapped .nplic file."
	}
	if st.InPaymentGrace(now) {
		days := st.GraceRemainingDays(now)
		unitWord := "days"
		if days == 1 {
			unitWord = "day"
		}
		return fmt.Sprintf("Payment overdue: %d %s remaining in grace period", days, unitWord)
	}
	if st.IsInfinite() {
		return "Lifetime (auto-renewing)"
	}
	if st.IsAccountBacked() && (st.Payload.Tier == license.TierPro || st.Payload.Tier == license.TierEnterprise) {
		return "Active (auto-renewing)"
	}
	if st.PerpetualFallback && st.Payload.PerpetualMaxBuildDate != nil && *st.Payload.PerpetualMaxBuildDate != "" {
		return "Perpetual builds through " + shortDate(*st.Payload.PerpetualMaxBuildDate)
	}
	days := st.RemainingDays(now)
	until := shortDate(st.Payload.ValidUntil)
	if until != "" {
		return fmt.Sprintf("%d days remaining (until %s)", days, until)
	}
	return fmt.Sprintf("%d days remaining", days)
}

func shortDate(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = a
	return c
}

func layoutEditorBox(gtx layout.Context, th *theme.Theme, ed *widget.Editor, hint string, minH int) layout.Dimensions {
	e := material.Editor(th.Mat, ed, hint)
	e.Color = th.Pal.TextPrimary
	e.HintColor = th.Pal.TextMuted
	e.TextSize = unit.Sp(12)
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			if minH > 0 && sz.Y < minH {
				sz.Y = minH
			}
			r := clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(th.RadiusInput))
			paint.FillShape(gtx.Ops, th.Pal.BgControl, r.Op(gtx.Ops))
			if gtx.Focused(ed) {
				paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Stroke{Path: r.Path(gtx.Ops), Width: 1.5}.Op())
			}
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			if minH > 0 {
				gtx.Constraints.Min.Y = minH
			}
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, e.Layout)
		},
	)
}
