package licenseui

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/license/authclient"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/filedialog"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestStatusPillLabelsAllStates(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	valid14d := now.Add(14 * 24 * time.Hour).Format(time.RFC3339)
	valid30d := now.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	valid1y := now.Add(365 * 24 * time.Hour).Format(time.RFC3339)

	cases := []struct {
		name string
		st   license.Status
		want string
	}{
		{
			name: "trial_pro 14d",
			st: license.Status{
				Code:     license.CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload: &license.Payload{
					LicenseID:  "LIC-TP-1",
					Tier:       license.TierTrialPro,
					Seats:      1,
					ValidUntil: valid14d,
					AccountID:  "usr_001",
				},
			},
			want: "TRIAL · 14d left",
		},
		{
			name: "trial_ent 30d",
			st: license.Status{
				Code:     license.CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload: &license.Payload{
					LicenseID:     "LIC-TE-1",
					Tier:          license.TierTrialEnt,
					Seats:         4,
					ValidUntil:    valid30d,
					ServerEnabled: true,
					OrgID:         "org_001",
				},
			},
			want: "TRIAL · 30d left",
		},
		{
			name: "pro account-backed",
			st: license.Status{
				Code:     license.CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload: &license.Payload{
					LicenseID:  "LIC-PRO-1",
					Tier:       license.TierPro,
					Seats:      1,
					ValidUntil: valid1y,
					AccountID:  "usr_002",
				},
			},
			want: "PRO",
		},
		{
			name: "enterprise account-backed",
			st: license.Status{
				Code:     license.CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload: &license.Payload{
					LicenseID:     "LIC-ENT-1",
					Tier:          license.TierEnterprise,
					Seats:         12,
					ValidUntil:    valid1y,
					ServerEnabled: true,
					OrgID:         "org_002",
				},
			},
			want: "ENTERPRISE",
		},
		{
			name: "air-gapped static nplic",
			st: license.Status{
				Code:     license.CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload: &license.Payload{
					LicenseID:  "LIC-OFF-1",
					Tier:       license.TierPro,
					Seats:      1,
					ValidUntil: valid1y,
				},
			},
			want: "OFFLINE .NPLIC",
		},
		{
			name: "payment grace 3d",
			st: license.Status{
				Code:     license.CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload: &license.Payload{
					LicenseID:     "LIC-GRACE-1",
					Tier:          license.TierPro,
					Seats:         1,
					ValidUntil:    now.Add(-2 * time.Hour).Format(time.RFC3339),
					GraceUntil:    now.Add(70 * time.Hour).Format(time.RFC3339),
					PaymentStatus: "past_due",
					AccountID:     "usr_grace",
				},
			},
			want: "PAYMENT DUE · 3d",
		},
		{
			name: "expired",
			st: license.Status{
				Code:    license.CodeExpired,
				Message: "license expired",
			},
			want: "FREE PLAN",
		},
		{
			name: "unlicensed",
			st: license.Status{
				Code: license.CodeNoLicense,
			},
			want: "FREE PLAN",
		},
	}

	pill := NewStatusPill()
	for _, tc := range cases {
		if got := FormatPillLabel(tc.st, now); got != tc.want {
			t.Errorf("%s: FormatPillLabel() = %q, want %q", tc.name, got, tc.want)
		}
		for _, dark := range []bool{true, false} {
			th := theme.New()
			if !dark {
				th.ToggleTheme()
			}
			var ops op.Ops
			gtx := layout.Context{
				Ops:         &ops,
				Now:         now,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Constraints{Max: image.Pt(320, 48)},
			}
			dims, _ := pill.Layout(gtx, th, tc.st, now)
			if dims.Size.X <= 0 || dims.Size.Y != 26 {
				t.Errorf("%s (dark=%v): unexpected pill dims %+v", tc.name, dark, dims.Size)
			}
		}
	}
}

func TestActivationModalBlockingAndEsc(t *testing.T) {
	t.Parallel()

	modal := NewActivationModal(Config{
		AppName: "Workstation",
		Status:  func() license.Status { return license.Status{Code: license.CodeNoLicense} },
	})
	modal.Open()
	modal.SetBlocking(true)

	var router input.Router
	th := theme.New()
	render := func() layout.Dimensions {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)),
		}
		dims := modal.Layout(gtx, th)
		router.Frame(&ops)
		return dims
	}

	dims := render()
	if dims.Size != image.Pt(1280, 800) {
		t.Fatalf("modal dims = %+v, want (1280,800)", dims.Size)
	}
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	render()
	if !modal.IsOpen() {
		t.Fatalf("expected Esc to be ignored when blocking=true")
	}

	modal.SetBlocking(false)
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	render()
	if modal.IsOpen() {
		t.Fatalf("expected Esc to close modal when blocking=false")
	}
}

func TestActivationModalAsyncSignInLifecycle(t *testing.T) {
	t.Parallel()

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	validUntil := time.Now().UTC().Add(14 * 24 * time.Hour).Format(time.RFC3339)

	modal := NewActivationModal(Config{
		AppName: "Workstation",
		Status:  func() license.Status { return license.Status{Code: license.CodeNoLicense} },
		OnSignIn: func(ctx context.Context) (*authclient.LoginResult, error) {
			started <- struct{}{}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return &authclient.LoginResult{
					Status: license.Status{
						Code:     license.CodeOK,
						Valid:    true,
						Unlocked: true,
						Payload: &license.Payload{
							LicenseID:  "LIC-TRIAL-1",
							Tier:       license.TierTrialPro,
							ValidUntil: validUntil,
							AccountID:  "usr_async",
						},
					},
					DestPath: "/tmp/license.nplic",
				}, nil
			}
		},
	})
	modal.Open()
	modal.startSignIn()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnSignIn goroutine")
	}

	_, _, _, signingIn, _, _, _ := modal.stateSnapshot()
	if !signingIn {
		t.Fatalf("expected signingIn=true while OnSignIn is blocked")
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !modal.IsOpen() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected modal to auto-close after successful sign-in")
}

func TestActivationModalSignInCancelAndError(t *testing.T) {
	t.Parallel()

	modal := NewActivationModal(Config{
		AppName: "Workstation",
		OnSignIn: func(ctx context.Context) (*authclient.LoginResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	modal.Open()
	modal.startSignIn()
	modal.cancelActiveSignIn()

	_, _, _, signingIn, _, feedback, feedbackErr := modal.stateSnapshot()
	if signingIn {
		t.Fatalf("expected signingIn=false after cancel")
	}
	if feedbackErr || feedback != "Sign-in canceled." {
		t.Fatalf("unexpected cancel feedback: %q err=%v", feedback, feedbackErr)
	}

	errModal := NewActivationModal(Config{
		AppName: "Workstation",
		OnSignIn: func(context.Context) (*authclient.LoginResult, error) {
			return nil, errors.New("exchange failed")
		},
	})
	errModal.Open()
	errModal.startSignIn()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, _, _, busy, _, msg, isErr := errModal.stateSnapshot()
		if !busy && msg != "" {
			if !isErr || msg != "exchange failed" {
				t.Fatalf("unexpected error state: msg=%q isErr=%v", msg, isErr)
			}
			if !errModal.IsOpen() {
				t.Fatalf("modal should stay open on sign-in failure")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for error feedback")
}

func TestActivationModalTwoViewsAndOpaqueBlockingBackdrop(t *testing.T) {
	t.Parallel()

	modal := NewActivationModal(Config{
		AppName: "Workstation",
		Status:  func() license.Status { return license.Status{Code: license.CodeNoLicense} },
	})
	modal.SetBlocking(true)
	modal.Open()

	_, blocking, manualView, _, _, _, _ := modal.stateSnapshot()
	if !blocking || manualView {
		t.Fatalf("expected blocking=true manualView=false on initial Open, got blocking=%v manualView=%v", blocking, manualView)
	}

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		bg := modalBackdropColor(th, true)
		if bg != th.Pal.BgCanvas || bg.A != 0xFF {
			t.Fatalf("dark=%v blocking backdrop = %+v, want opaque BgCanvas %+v", dark, bg, th.Pal.BgCanvas)
		}
		overlay := modalBackdropColor(th, false)
		if overlay.A == 0xFF {
			t.Fatalf("dark=%v non-blocking backdrop should be translucent scrim, got alpha=255", dark)
		}

		for _, manual := range []bool{false, true} {
			modal.setManualView(manual)
			var ops op.Ops
			gtx := layout.Context{
				Ops:         &ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(1280, 800)),
			}
			dims := modal.Layout(gtx, th)
			if dims.Size != image.Pt(1280, 800) {
				t.Fatalf("dark=%v manual=%v dims=%+v, want (1280,800)", dark, manual, dims.Size)
			}
		}
	}

	modal.setManualView(true)
	_, _, manualView, _, _, _, _ = modal.stateSnapshot()
	if !manualView {
		t.Fatal("expected manualView=true after switching to manual view")
	}
	modal.setManualView(false)
	_, _, manualView, _, _, _, _ = modal.stateSnapshot()
	if manualView {
		t.Fatal("expected manualView=false after returning to sign-in view")
	}
}

func TestActivationModalFilePickerUnavailableExpandsFallback(t *testing.T) {
	orig := pickNplicFile
	pickNplicFile = func() (string, error) {
		return "", filedialog.ErrUnavailable
	}
	defer func() { pickNplicFile = orig }()

	modal := NewActivationModal(Config{
		AppName: "Workstation",
		OnImportFile: func(path string) (license.Status, string, error) {
			return license.Status{Code: license.CodeOK, Valid: true, Payload: &license.Payload{Tier: license.TierPro}}, path, nil
		},
	})
	modal.Open()
	modal.setManualView(true)
	modal.startFilePicker()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, _, manualView, _, picking, _, isErr := modal.stateSnapshot()
		if !picking && manualView && isErr {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for file picker unavailable feedback")
}

func TestAccountPopoverAirGappedNeverCallsNetworkRefresh(t *testing.T) {
	t.Parallel()

	var networkCalls atomic.Int32
	var diskReloads atomic.Int32
	offlineStatus := license.Status{
		Code:     license.CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload: &license.Payload{
			LicenseID:  "LIC-AIRGAP-1",
			Tier:       license.TierPro,
			Seats:      1,
			ValidUntil: time.Now().UTC().Add(180 * 24 * time.Hour).Format(time.RFC3339),
		},
	}

	pop := NewAccountPopover(Config{
		AppName:          "Workstation",
		PortalAccountURL: "https://nullpunkt.xenoo.dev/account.html",
		Status:           func() license.Status { return offlineStatus },
		HasDesktopAuth:   func() bool { return false },
		OnRefresh: func(context.Context) (*authclient.LoginResult, error) {
			networkCalls.Add(1)
			return nil, nil
		},
		OnReloadDisk: func() license.Status {
			diskReloads.Add(1)
			return offlineStatus
		},
	})
	pop.Toggle()
	if !pop.IsOpen() {
		t.Fatal("expected Toggle to open popover")
	}

	pop.handleRefresh(offlineStatus)
	if networkCalls.Load() != 0 {
		t.Fatalf("air-gapped refresh must never invoke OnRefresh; got %d calls", networkCalls.Load())
	}
	if diskReloads.Load() != 1 {
		t.Fatalf("expected 1 OnReloadDisk call, got %d", diskReloads.Load())
	}
}

func TestAccountPopoverActionsAndThemes(t *testing.T) {
	t.Parallel()

	var openedURL string
	var signedOut atomic.Bool
	var refreshed atomic.Bool

	entStatus := license.Status{
		Code:     license.CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload: &license.Payload{
			LicenseID:     "LIC-ENT-9",
			Tier:          license.TierEnterprise,
			Seats:         8,
			ValidUntil:    time.Now().UTC().Add(60 * 24 * time.Hour).Format(time.RFC3339),
			ServerEnabled: true,
			OrgID:         "org_acme",
		},
	}

	pop := NewAccountPopover(Config{
		AppName:          "Workstation",
		PortalAccountURL: "https://nullpunkt.xenoo.dev/account.html",
		PortalSeatsURL:   "https://nullpunkt.xenoo.dev/account.html#seats",
		Status:           func() license.Status { return entStatus },
		HasDesktopAuth:   func() bool { return true },
		OnRefresh: func(context.Context) (*authclient.LoginResult, error) {
			refreshed.Store(true)
			return &authclient.LoginResult{Status: entStatus}, nil
		},
		OnOpenURL: func(u string) error {
			openedURL = u
			return nil
		},
		OnSignOut: func() error {
			signedOut.Store(true)
			return nil
		},
	})
	pop.Open()

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now().UTC(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)),
		}
		dims := pop.Layout(gtx, th)
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("dark=%v popover dims = %+v, want (1280,800)", dark, dims.Size)
		}
	}

	pop.handleManagePortal(entStatus)
	if openedURL != "https://nullpunkt.xenoo.dev/account.html#seats" {
		t.Fatalf("expected enterprise portal URL to route to seats hash, got %q", openedURL)
	}

	pop.handleRefresh(entStatus)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !refreshed.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	if !refreshed.Load() {
		t.Fatal("expected account-backed refresh to call OnRefresh")
	}

	pop.handleSignOut()
	if !signedOut.Load() || pop.IsOpen() {
		t.Fatalf("expected Sign Out to invoke OnSignOut and close popover (signedOut=%v open=%v)", signedOut.Load(), pop.IsOpen())
	}
}

func TestAccountPopoverNilOnOpenURLUsesDefaultBrowserFallback(t *testing.T) {
	orig := openBrowserURL
	var launched string
	openBrowserURL = func(u string) error {
		launched = u
		return nil
	}
	defer func() { openBrowserURL = orig }()

	proStatus := license.Status{
		Code:     license.CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload: &license.Payload{
			LicenseID: "LIC-PRO-FALLBACK",
			Tier:      license.TierPro,
			AccountID: "usr_fallback",
		},
	}

	pop := NewAccountPopover(Config{
		AppName:          "Workstation",
		PortalAccountURL: "https://nullpunkt.xenoo.dev/account.html",
		PortalSeatsURL:   "https://nullpunkt.xenoo.dev/account.html#seats",
		Status:           func() license.Status { return proStatus },
	})
	pop.Open()
	pop.handleManagePortal(proStatus)

	if launched != "https://nullpunkt.xenoo.dev/account.html" {
		t.Fatalf("expected nil OnOpenURL to fall back to default browser with portal URL, got %q", launched)
	}
	_, _, _, msg, isErr := pop.stateSnapshot()
	if isErr || msg != "Opened account portal in browser." {
		t.Fatalf("unexpected feedback after default browser launch: msg=%q isErr=%v", msg, isErr)
	}

	if _, err := validateBrowserURL("https://nullpunkt.xenoo.dev/account.html#seats"); err != nil {
		t.Fatalf("expected valid https URL to pass validation: %v", err)
	}
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "ftp://example.com", "https://"} {
		if _, err := validateBrowserURL(bad); err == nil {
			t.Errorf("expected validateBrowserURL(%q) to fail", bad)
		}
	}
}

func TestAppIDScopingAndPaymentGraceModal(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	legacyStd := license.Status{
		Code:     license.CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload: &license.Payload{
			LicenseID:  "LIC-STD",
			Tier:       license.TierPro,
			ValidUntil: now.Add(30 * 24 * time.Hour).Format(time.RFC3339),
			AccountID:  "usr_std",
		},
	}

	if got := FormatPillLabelForApp(legacyStd, "std-app", true, now); got != "PRO" {
		t.Fatalf("standard bundle app should see PRO, got %q", got)
	}
	if got := FormatPillLabelForApp(legacyStd, "standalone-cfd", false, now); got != "FREE PLAN" {
		t.Fatalf("standalone app without explicit entitlement must see FREE PLAN, got %q", got)
	}

	standalone := license.Status{
		Code:     license.CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload: &license.Payload{
			LicenseID:  "LIC-CFD",
			Tier:       license.TierPro,
			ValidUntil: now.Add(30 * 24 * time.Hour).Format(time.RFC3339),
			AccountID:  "usr_cfd",
			Apps:       []string{"standalone-cfd"},
		},
	}
	if got := FormatPillLabelForApp(standalone, "standalone-cfd", false, now); got != "PRO" {
		t.Fatalf("standalone app with explicit app entitlement should see PRO, got %q", got)
	}

	graceStatus := license.Status{
		Code:     license.CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload: &license.Payload{
			LicenseID:     "LIC-GRACE-2",
			Tier:          license.TierPro,
			ValidUntil:    now.Add(-1 * time.Hour).Format(time.RFC3339),
			GraceUntil:    now.Add(48 * time.Hour).Format(time.RFC3339),
			PaymentStatus: "past_due",
			AccountID:     "usr_grace2",
		},
	}

	orig := openBrowserURL
	var openedURL string
	openBrowserURL = func(u string) error {
		openedURL = u
		return nil
	}
	defer func() { openBrowserURL = orig }()

	gm := NewPaymentGraceModal(Config{
		AppName:          "Workstation",
		AppID:            "std-app",
		InStandardBundle: true,
		PortalAccountURL: "https://nullpunkt.xenoo.dev/account.html",
		UpdatePaymentURL: "https://nullpunkt.xenoo.dev/account.html#billing",
		Status:           func() license.Status { return graceStatus },
	})
	gm.Open()
	if !gm.IsOpen() {
		t.Fatal("expected PaymentGraceModal to be open")
	}

	var router input.Router
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)),
		}
		dims := gm.Layout(gtx, th)
		router.Frame(&ops)
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("dark=%v grace modal dims=%+v, want (1280,800)", dark, dims.Size)
		}
	}

	gm.handleUpdatePayment()
	if openedURL != "https://nullpunkt.xenoo.dev/account.html#billing" {
		t.Fatalf("expected UpdatePaymentURL to open, got %q", openedURL)
	}

	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1280, 800)),
	}
	gm.Layout(gtx, theme.New())
	router.Frame(&ops)
	if gm.IsOpen() {
		t.Fatal("expected Esc to dismiss PaymentGraceModal")
	}
}

func TestInfinitePillAndGiftModalPersistence(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	valid1y := now.Add(365 * 24 * time.Hour).Format(time.RFC3339)

	infPro := license.Status{
		Code:     license.CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload: &license.Payload{
			LicenseID:   "LIC-INF-PRO",
			Tier:        license.TierPro,
			ValidUntil:  valid1y,
			AccountID:   "usr_founder",
			Infinite:    true,
			GiftID:      "gift_founder_1",
			GiftMessage: "Welcome founder. Lifetime access is active.",
		},
	}
	if got := FormatPillLabel(infPro, now); got != "PRO" {
		t.Fatalf("infinite Pro pill = %q, want %q", got, "PRO")
	}

	infEnt := license.Status{
		Code:     license.CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload: &license.Payload{
			LicenseID:  "LIC-INF-ENT",
			Tier:       license.TierEnterprise,
			ValidUntil: valid1y,
			OrgID:      "org_founder",
			Infinite:   true,
		},
	}
	if got := FormatPillLabel(infEnt, now); got != "ENTERPRISE" {
		t.Fatalf("infinite Enterprise pill = %q, want %q", got, "ENTERPRISE")
	}

	pill := NewStatusPill()
	pill.SetHeightDp(30)
	pop := NewAccountPopover(Config{
		AppName: "Workstation",
		Status:  func() license.Status { return infEnt },
	})
	pop.SetTopOffsetDp(54)
	pop.Open()
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)),
		}
		pDims, _ := pill.Layout(gtx, th, infEnt, now)
		if pDims.Size.X <= 0 || pDims.Size.Y != 30 {
			t.Fatalf("dark=%v golden pill dims = %+v, want Y=30", dark, pDims.Size)
		}
		popDims := pop.Layout(gtx, th)
		if popDims.Size != image.Pt(1280, 800) {
			t.Fatalf("dark=%v golden popover dims = %+v, want (1280,800)", dark, popDims.Size)
		}
	}

	tmpPath := filepath.Join(t.TempDir(), "seen_gifts.json")
	origPath := seenGiftsPath
	seenGiftsPath = func() (string, error) { return tmpPath, nil }
	defer func() { seenGiftsPath = origPath }()

	acked := make(chan string, 1)
	gm := NewGiftModal(Config{
		AppName: "Workstation",
		Status:  func() license.Status { return infPro },
		OnAckGift: func(_ context.Context, giftID string) error {
			acked <- giftID
			return nil
		},
	})
	if !gm.ShouldOpen(infPro) {
		t.Fatal("expected ShouldOpen=true for unseen gift")
	}
	gm.Open()

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)),
		}
		dims := gm.Layout(gtx, th)
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("dark=%v gift modal dims=%+v, want (1280,800)", dark, dims.Size)
		}
	}

	gm.handleAccept(infPro)
	if gm.IsOpen() {
		t.Fatal("expected GiftModal to close after handleAccept")
	}
	if !HasSeenGift("gift_founder_1") {
		t.Fatal("expected gift_founder_1 to be persisted in seen_gifts.json")
	}
	if gm.ShouldOpen(infPro) {
		t.Fatal("expected ShouldOpen=false after gift was marked seen")
	}
	info, err := os.Stat(tmpPath)
	if err != nil {
		t.Fatalf("stat seen_gifts.json: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("seen_gifts.json mode = %o, want 0600", perm)
	}
	select {
	case gotID := <-acked:
		if gotID != "gift_founder_1" {
			t.Fatalf("OnAckGift got %q, want gift_founder_1", gotID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnAckGift callback")
	}

	// Air-gapped gift must never call OnAckGift.
	var offlineAcks atomic.Int32
	airgapGift := license.Status{
		Code:     license.CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload: &license.Payload{
			LicenseID:   "LIC-OFF-GIFT",
			Tier:        license.TierPro,
			ValidUntil:  valid1y,
			GiftID:      "gift_airgap_1",
			GiftDays:    30,
			GiftMessage: "Offline gift.",
		},
	}
	offModal := NewGiftModal(Config{
		Status: func() license.Status { return airgapGift },
		OnAckGift: func(context.Context, string) error {
			offlineAcks.Add(1)
			return nil
		},
	})
	offModal.Open()
	offModal.handleAccept(airgapGift)
	time.Sleep(30 * time.Millisecond)
	if offlineAcks.Load() != 0 {
		t.Fatalf("air-gapped gift must never invoke OnAckGift; got %d calls", offlineAcks.Load())
	}
}
