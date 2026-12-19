package licenseui

import (
	"image"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestStatusPillEditorVisibilityAndZeroIdleRedraws(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	valid14d := now.Add(14 * 24 * time.Hour).Format(time.RFC3339)
	valid30d := now.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	valid1y := now.Add(365 * 24 * time.Hour).Format(time.RFC3339)

	hiddenCases := []struct {
		name string
		st   license.Status
	}{
		{
			name: "active pro",
			st: license.Status{
				Code: license.CodeOK, Valid: true, Unlocked: true,
				Payload: &license.Payload{LicenseID: "LIC-PRO", Tier: license.TierPro, ValidUntil: valid1y, AccountID: "usr_1"},
			},
		},
		{
			name: "active enterprise",
			st: license.Status{
				Code: license.CodeOK, Valid: true, Unlocked: true,
				Payload: &license.Payload{LicenseID: "LIC-ENT", Tier: license.TierEnterprise, ValidUntil: valid1y, OrgID: "org_1"},
			},
		},
		{
			name: "infinite pro",
			st: license.Status{
				Code: license.CodeOK, Valid: true, Unlocked: true,
				Payload: &license.Payload{LicenseID: "LIC-INF-PRO", Tier: license.TierPro, ValidUntil: valid1y, AccountID: "usr_f", Infinite: true},
			},
		},
		{
			name: "infinite enterprise",
			st: license.Status{
				Code: license.CodeOK, Valid: true, Unlocked: true,
				Payload: &license.Payload{LicenseID: "LIC-INF-ENT", Tier: license.TierEnterprise, ValidUntil: valid1y, OrgID: "org_f", Infinite: true},
			},
		},
		{
			name: "offline nplic",
			st: license.Status{
				Code: license.CodeOK, Valid: true, Unlocked: true,
				Payload: &license.Payload{LicenseID: "LIC-OFF", Tier: license.TierPro, ValidUntil: valid1y},
			},
		},
	}

	shownCases := []struct {
		name string
		st   license.Status
	}{
		{name: "unlicensed", st: license.Status{Code: license.CodeNoLicense}},
		{
			name: "active trial_pro",
			st: license.Status{
				Code: license.CodeOK, Valid: true, Unlocked: true,
				Payload: &license.Payload{LicenseID: "LIC-TP", Tier: license.TierTrialPro, ValidUntil: valid14d, AccountID: "usr_t"},
			},
		},
		{
			name: "active trial_ent",
			st: license.Status{
				Code: license.CodeOK, Valid: true, Unlocked: true,
				Payload: &license.Payload{LicenseID: "LIC-TE", Tier: license.TierTrialEnt, ValidUntil: valid30d, OrgID: "org_t"},
			},
		},
		{name: "expired", st: license.Status{Code: license.CodeExpired, Message: "expired"}},
		{name: "revoked", st: license.Status{Code: license.CodeRevoked, Message: "revoked"}},
		{name: "bad signature", st: license.Status{Code: license.CodeBadSignature}},
		{name: "key scope violation", st: license.Status{Code: license.CodeKeyScopeViolation}},
		{name: "clock skew", st: license.Status{Code: license.CodeClockBeforeBuild}},
		{name: "perpetual cutoff exceeded", st: license.Status{Code: license.CodeBuildNewerThanPerpetual}},
		{name: "corrupt file", st: license.Status{Code: license.CodeCorruptFile}},
		{
			name: "payment grace 72h",
			st: license.Status{
				Code: license.CodeOK, Valid: true, Unlocked: true,
				Payload: &license.Payload{
					LicenseID:     "LIC-GRACE",
					Tier:          license.TierPro,
					ValidUntil:    now.Add(-2 * time.Hour).Format(time.RFC3339),
					GraceUntil:    now.Add(70 * time.Hour).Format(time.RFC3339),
					PaymentStatus: "past_due",
					AccountID:     "usr_g",
				},
			},
		},
	}

	th := theme.New()

	for _, tc := range hiddenCases {
		if ShouldShowInEditor(tc.st, now) {
			t.Errorf("%s: ShouldShowInEditor() = true, want false", tc.name)
		}
		if ShouldShowInEditorForApp(tc.st, "aperture", true, now) {
			t.Errorf("%s: ShouldShowInEditorForApp(aperture, true) = true, want false", tc.name)
		}

		pill := NewStatusPill()
		pill.SetAppIdentity("aperture", true)
		if pill.ShouldShowInEditor(tc.st, now) {
			t.Errorf("%s: pill.ShouldShowInEditor() = true, want false", tc.name)
		}

		// Simulate stale hover state to verify LayoutInEditor clears it without invalidating.
		pill.wasHovered = true

		var router input.Router
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(320, 48)},
		}
		dims, clicked := pill.LayoutInEditor(gtx, th, tc.st, now)
		router.Frame(&ops)
		if dims.Size != (image.Point{}) || clicked {
			t.Errorf("%s: LayoutInEditor() = (%+v, %v), want zero dims and false", tc.name, dims.Size, clicked)
		}
		if pill.wasHovered {
			t.Errorf("%s: LayoutInEditor() did not reset wasHovered", tc.name)
		}
		if wakeup, ok := router.WakeupTime(); ok {
			t.Errorf("%s: hidden LayoutInEditor scheduled redraw at %v, want zero invalidations", tc.name, wakeup)
		}

		// Positive control: Start Screen Layout MUST still render visible non-zero pill.
		var startOps op.Ops
		var startRouter input.Router
		startGtx := layout.Context{
			Ops:         &startOps,
			Source:      startRouter.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(320, 48)},
		}
		startDims, _ := pill.Layout(startGtx, th, tc.st, now)
		startRouter.Frame(&startOps)
		if startDims.Size.X <= 0 || startDims.Size.Y != 26 {
			t.Errorf("%s: Start Screen Layout() = %+v, want visible pill", tc.name, startDims.Size)
		}
		if tc.st.IsInfinite() {
			if _, ok := startRouter.WakeupTime(); !ok {
				t.Errorf("%s: Start Screen golden shimmer should schedule redraw", tc.name)
			}
		}
	}

	for _, tc := range shownCases {
		if !ShouldShowInEditor(tc.st, now) {
			t.Errorf("%s: ShouldShowInEditor() = false, want true", tc.name)
		}
		pill := NewStatusPill()
		pill.SetAppIdentity("aperture", true)
		if !pill.ShouldShowInEditor(tc.st, now) {
			t.Errorf("%s: pill.ShouldShowInEditor() = false, want true", tc.name)
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(320, 48)},
		}
		dims, _ := pill.LayoutInEditor(gtx, th, tc.st, now)
		if dims.Size.X <= 0 || dims.Size.Y != 26 {
			t.Errorf("%s: visible LayoutInEditor() = %+v, want non-zero 26dp pill", tc.name, dims.Size)
		}
	}

	// App-excluded license must show FREE PLAN in editor.
	stdOnly := hiddenCases[0].st
	if !ShouldShowInEditorForApp(stdOnly, "standalone-cfd", false, now) {
		t.Fatal("standalone app excluded from standard bundle must show StatusPill in editor")
	}
}
