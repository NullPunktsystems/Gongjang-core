package licenseui

import (
	"context"
	"image"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/license/authclient"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestShouldShowInEditor_FreeAndTrialVsPaidPro(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	valid14d := now.Add(14 * 24 * time.Hour).Format(time.RFC3339)
	valid1y := now.Add(365 * 24 * time.Hour).Format(time.RFC3339)

	freeSt := license.Status{Code: license.CodeNoLicense}
	trialPro := license.Status{
		Code: license.CodeOK, Valid: true, Unlocked: true,
		Payload: &license.Payload{LicenseID: "TRIAL-1", Tier: license.TierTrialPro, ValidUntil: valid14d, AccountID: "usr_1"},
	}
	trialEnt := license.Status{
		Code: license.CodeOK, Valid: true, Unlocked: true,
		Payload: &license.Payload{LicenseID: "TRIAL-2", Tier: license.TierTrialEnt, ValidUntil: valid14d, OrgID: "org_1"},
	}
	paidPro := license.Status{
		Code: license.CodeOK, Valid: true, Unlocked: true,
		Payload: &license.Payload{LicenseID: "PRO-1", Tier: license.TierPro, ValidUntil: valid1y, AccountID: "usr_2"},
	}

	if !ShouldShowInEditor(freeSt, now) {
		t.Fatal("FREE PLAN must show clickable pill in editor header")
	}
	if !ShouldShowInEditor(trialPro, now) {
		t.Fatal("active trial_pro must show clickable pill in editor header")
	}
	if !ShouldShowInEditor(trialEnt, now) {
		t.Fatal("active trial_ent must show clickable pill in editor header")
	}
	if ShouldShowInEditor(paidPro, now) {
		t.Fatal("active paid Pro must remain hidden in editor header")
	}
}

func TestActivationModalScrollableAtCompactViewport(t *testing.T) {
	t.Parallel()

	th := theme.New()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	modal := NewActivationModal(Config{
		AppName:             "Aperture",
		AllowFreeEvaluation: true,
		Status:              func() license.Status { return license.Status{Code: license.CodeNoLicense} },
	})
	modal.Open()

	// Compact 720x320 viewport where Manual view content exceeds available height.
	for _, manual := range []bool{false, true} {
		modal.setManualView(manual)
		var router input.Router
		var ops op.Ops
		sz := image.Pt(720, 320)
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(sz),
		}
		dims := modal.Layout(gtx, th)
		router.Frame(&ops)
		if dims.Size != sz {
			t.Fatalf("manual=%v modal dims = %v, want %v", manual, dims.Size, sz)
		}
	}
}

func TestActivationModalAsyncOAuthTriggersImmediateInvalidate(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	release := make(chan struct{})
	var invalidations atomic.Int32

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	valid1y := now.Add(365 * 24 * time.Hour).Format(time.RFC3339)

	modal := NewActivationModal(Config{
		AppName: "Aperture",
		Status:  func() license.Status { return license.Status{Code: license.CodeNoLicense} },
		OnSignIn: func(ctx context.Context) (*authclient.LoginResult, error) {
			close(started)
			<-release
			return &authclient.LoginResult{
				Status: license.Status{
					Code: license.CodeOK, Valid: true, Unlocked: true,
					Payload: &license.Payload{LicenseID: "PRO-9", Tier: license.TierPro, ValidUntil: valid1y, AccountID: "usr_9"},
				},
			}, nil
		},
		OnInvalidate: func() {
			invalidations.Add(1)
		},
	})
	modal.Open()
	modal.startSignIn()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("OnSignIn did not start")
	}

	th := theme.New()
	var router input.Router
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(900, 640)),
	}
	modal.Layout(gtx, th)
	router.Frame(&ops)
	if _, ok := router.WakeupTime(); !ok {
		t.Fatal("expected ActivationModal.Layout to schedule redraw wakeup while OAuth is in flight")
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for modal.IsOpen() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if modal.IsOpen() {
		t.Fatal("expected ActivationModal to close after successful async OAuth sign-in")
	}
	if invalidations.Load() < 2 {
		t.Fatalf("expected OnInvalidate on OAuth start and finish (>=2), got %d", invalidations.Load())
	}
}
