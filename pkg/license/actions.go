package license

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// LicenseActionsConfig configures a LicenseActions helper backing desktop
// UI license modals (Aperture, Trace, Keel, Camber).
type LicenseActionsConfig struct {
	Gate          *ProcessGate
	DefaultAPIURL string
	VerifyOpts    VerifyOptions
	HTTPClient    *http.Client
	OnLog         func(level, msg string)
	OnChange      func()
}

// LicenseActions wraps a ProcessGate with ready-to-bind UI callbacks for
// components.LicenseModalConfig (Status, FlagPath, ReloadFromDisk,
// ImportBytes, ImportFile, RefreshManual).
type LicenseActions struct {
	cfg LicenseActionsConfig
}

// NewLicenseActions constructs a LicenseActions controller.
func NewLicenseActions(cfg LicenseActionsConfig) *LicenseActions {
	if strings.TrimSpace(cfg.DefaultAPIURL) == "" {
		cfg.DefaultAPIURL = DefaultRefreshAPIURL
	}
	return &LicenseActions{cfg: cfg}
}

// Status returns the active ProcessGate status.
func (a *LicenseActions) Status() Status {
	if a == nil || a.cfg.Gate == nil {
		return Status{Code: CodeNoLicense}
	}
	return a.cfg.Gate.Active()
}

// FlagPath returns the explicit --license flag path configured on the gate.
func (a *LicenseActions) FlagPath() string {
	if a == nil || a.cfg.Gate == nil {
		return ""
	}
	return a.cfg.Gate.LicenseFlagPath()
}

// ReloadFromDisk re-runs license discovery from disk and notifies listeners.
func (a *LicenseActions) ReloadFromDisk() Status {
	if a == nil || a.cfg.Gate == nil {
		return Status{Code: CodeNoLicense}
	}
	st := a.cfg.Gate.InitFromDiscoveryWithOptions(a.cfg.Gate.LicenseFlagPath(), a.cfg.VerifyOpts)
	lbl, sev := FormatEditionBadge(st)
	if sev == "critical" || sev == "warn" {
		a.log("WARN", fmt.Sprintf("License disk check: %s (%s)", lbl, st.Message))
	} else {
		a.log("OK", fmt.Sprintf("License disk check: %s", lbl))
	}
	a.changed()
	return st
}

// ImportBytes verifies raw JSON or Base64 .nplic bytes, installs atomically
// when valid, updates the ProcessGate, and notifies listeners.
func (a *LicenseActions) ImportBytes(raw []byte) (Status, string, error) {
	dest := a.FlagPath()
	st, written, err := InstallLicenseBytes(raw, dest, a.cfg.VerifyOpts)
	if err != nil {
		a.log("WARN", err.Error())
		return st, "", err
	}
	if a.cfg.Gate != nil {
		a.cfg.Gate.SetStatus(st)
	}
	lbl, _ := FormatEditionBadge(st)
	a.log("OK", fmt.Sprintf("Installed %s license to %s", lbl, written))
	a.changed()
	return st, written, nil
}

// ImportFile reads and verifies a .nplic file from srcPath, installs atomically
// when valid, updates the ProcessGate, and notifies listeners.
func (a *LicenseActions) ImportFile(srcPath string) (Status, string, error) {
	dest := a.FlagPath()
	st, written, err := InstallLicenseFile(srcPath, dest, a.cfg.VerifyOpts)
	if err != nil {
		a.log("WARN", err.Error())
		return st, "", err
	}
	if a.cfg.Gate != nil {
		a.cfg.Gate.SetStatus(st)
	}
	lbl, _ := FormatEditionBadge(st)
	a.log("OK", fmt.Sprintf("Imported %s license to %s", lbl, written))
	a.changed()
	return st, written, nil
}

// RefreshManual performs a single explicit user-triggered Pro token refresh,
// updates the ProcessGate on success, and notifies listeners.
func (a *LicenseActions) RefreshManual(ctx context.Context, apiURL, token string) (*RefreshResult, error) {
	url := strings.TrimSpace(apiURL)
	if url == "" {
		url = a.cfg.DefaultAPIURL
	}
	res, err := RefreshFromAPI(ctx, a.cfg.HTTPClient, url, token, a.FlagPath(), a.cfg.VerifyOpts)
	if err != nil {
		a.log("WARN", err.Error())
		return nil, err
	}
	if a.cfg.Gate != nil {
		a.cfg.Gate.SetStatus(res.Status)
	}
	lbl, _ := FormatEditionBadge(res.Status)
	a.log("OK", fmt.Sprintf("Refreshed %s license to %s", lbl, res.DestPath))
	a.changed()
	return res, nil
}

func (a *LicenseActions) log(level, msg string) {
	if a != nil && a.cfg.OnLog != nil {
		a.cfg.OnLog(level, msg)
	}
}

func (a *LicenseActions) changed() {
	if a != nil && a.cfg.OnChange != nil {
		a.cfg.OnChange()
	}
}
