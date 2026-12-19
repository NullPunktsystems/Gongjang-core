package components

import (
	"context"
	"image"
	"strings"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestLicenseModalAllStatusesAndThemes(t *testing.T) {
	t.Parallel()

	statuses := []license.Status{
		{Code: license.CodeNoLicense},
		{Code: license.CodeOK, Valid: true, Unlocked: true, Payload: &license.Payload{LicenseID: "LIC-PRO", Tier: license.TierPro, Seats: 1, ValidUntil: "2027-01-01T00:00:00Z"}},
		{Code: license.CodeOK, Valid: true, Unlocked: true, PerpetualFallback: true, Payload: &license.Payload{LicenseID: "LIC-PERP", Tier: license.TierPro, Seats: 1}},
		{Code: license.CodeOK, Valid: true, Unlocked: true, Payload: &license.Payload{LicenseID: "LIC-TRIAL", Tier: license.TierEvalEnt, Seats: 5}},
		{Code: license.CodeOK, Valid: true, Unlocked: true, Payload: &license.Payload{LicenseID: "LIC-ENT", Tier: license.TierEnterprise, Seats: 25, ServerEnabled: true}},
		{Code: license.CodeExpired, Message: "expired"},
		{Code: license.CodeBuildNewerThanPerpetual, Message: "build newer"},
		{Code: license.CodeClockBeforeBuild, Message: "clock skew"},
		{Code: license.CodeRevoked, Message: "revoked"},
		{Code: license.CodeBadSignature, Message: "bad sig"},
		{Code: license.CodeCorruptFile, Message: "corrupt"},
		{Code: license.CodeKeyScopeViolation, Message: "scope violation"},
	}

	for _, st := range statuses {
		headline, hint := licenseStatusCopy(st)
		for _, s := range []string{headline, hint} {
			if strings.Contains(s, "—") || strings.Contains(s, "–") || strings.Contains(s, "--") {
				t.Errorf("status %s copy contains forbidden dash: %q", st.Code, s)
			}
		}

		cur := st
		modal := NewLicenseModal(LicenseModalConfig{
			AppName:       "Aperture",
			DefaultAPIURL: "https://api.nullpunkt.dev",
			Status:        func() license.Status { return cur },
			FeaturesSummary: func(s license.Status) string {
				if s.Valid {
					return "MCP, Neural, OEM Catalog unlocked"
				}
				return "Evaluation mode active"
			},
			OnManualRefresh: func(_ context.Context, _, _ string) (*license.RefreshResult, error) {
				return &license.RefreshResult{Status: cur, DestPath: "/tmp/license.nplic"}, nil
			},
		})
		modal.Open()

		for _, dark := range []bool{true, false} {
			th := theme.New()
			if !dark {
				th.Dark = false
				th.Pal = theme.TechnicalDaylight()
			}
			for _, tab := range []int{0, 1} {
				modal.activeTab = tab
				var ops op.Ops
				gtx := layout.Context{
					Ops:         &ops,
					Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
					Constraints: layout.Exact(image.Pt(1440, 900)),
				}
				dims := modal.Layout(gtx, th)
				if dims.Size != image.Pt(1440, 900) {
					t.Fatalf("code=%s dark=%v tab=%d: got %+v, want (1440,900)", st.Code, dark, tab, dims.Size)
				}
			}
		}
	}
}

func TestLicenseModalEscDismissAndHandlers(t *testing.T) {
	t.Parallel()

	reloaded := false
	modal := NewLicenseModal(LicenseModalConfig{
		AppName: "Trace",
		Status:  func() license.Status { return license.Status{Code: license.CodeNoLicense} },
		OnReloadDisk: func() license.Status {
			reloaded = true
			return license.Status{Code: license.CodeOK, Valid: true, Payload: &license.Payload{Tier: license.TierPro}}
		},
	})
	modal.Toggle()
	if !modal.IsOpen() {
		t.Fatalf("Toggle should open modal")
	}

	modal.handleReloadDisk()
	if !reloaded {
		t.Fatalf("expected OnReloadDisk callback to run")
	}

	var router input.Router
	th := theme.New()
	render := func() {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1440, 900)),
		}
		modal.Layout(gtx, th)
		router.Frame(&ops)
	}
	render()
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	render()
	if modal.IsOpen() {
		t.Fatalf("expected Esc key to close LicenseModal")
	}
}
