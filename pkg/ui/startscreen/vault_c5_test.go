package startscreen

import (
	"errors"
	"image"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func renderFrame(router *input.Router, sz image.Point, now time.Time, fn func(layout.Context) layout.Dimensions) layout.Dimensions {
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
	}
	dims := fn(gtx)
	router.Frame(&ops)
	return dims
}

func TestVaultLockModalEscAutoFocusEnterAdvanceAndValidation(t *testing.T) {
	t.Parallel()

	target := ProjectEntry{Name: "WingVault", Path: "/work/wing.aperture", Encrypted: false}
	th := theme.New()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	// 1. Validate live passphrase warning helper.
	if err := validateLockPassphrase("short", ""); !errors.Is(err, ErrPasswordShort) {
		t.Fatalf("validateLockPassphrase(short) = %v, want ErrPasswordShort", err)
	}
	if err := validateLockPassphrase("LongPass123", "LongPass999"); !errors.Is(err, ErrPasswordMismatch) {
		t.Fatalf("validateLockPassphrase(mismatch) = %v, want ErrPasswordMismatch", err)
	}
	if err := validateLockPassphrase("LongPass123", "LongPass123"); err != nil {
		t.Fatalf("validateLockPassphrase(valid) = %v, want nil", err)
	}

	// 2. OpenLockModal sets auto-focus on modalPassEd, Enter advances focus to modalConfirmEd, Esc dismisses.
	hub := New(Config{AppName: "APERTURE"})
	hub.OpenLockModal(target, false)

	var router input.Router
	renderFrame(&router, image.Pt(1024, 720), now, func(gtx layout.Context) layout.Dimensions {
		return hub.LayoutLockModal(gtx, th)
	})

	// Type short password + Enter in modalPassEd -> should advance focus to modalConfirmEd without closing.
	hub.modalPassEd.SetText("abc")
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	renderFrame(&router, image.Pt(1024, 720), now.Add(16*time.Millisecond), func(gtx layout.Context) layout.Dimensions {
		return hub.LayoutLockModal(gtx, th)
	})
	if !hub.IsLockModalOpen() {
		t.Fatal("lock modal must stay open after Enter on password field")
	}

	// Submit with mismatched passphrase in modalConfirmEd -> sets modalErr and stays open.
	hub.modalPassEd.SetText("StrongPass1!")
	hub.modalConfirmEd.SetText("Different1!")
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	renderFrame(&router, image.Pt(1024, 720), now.Add(32*time.Millisecond), func(gtx layout.Context) layout.Dimensions {
		return hub.LayoutLockModal(gtx, th)
	})
	if !hub.IsLockModalOpen() {
		t.Fatal("lock modal must stay open when passphrases do not match")
	}
	hub.mu.Lock()
	errText := hub.modalErr
	hub.mu.Unlock()
	if errText != ErrPasswordMismatch.Error() {
		t.Fatalf("modalErr = %q, want %q", errText, ErrPasswordMismatch.Error())
	}

	// Esc dismisses lock modal and wipes editors.
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	renderFrame(&router, image.Pt(1024, 720), now.Add(48*time.Millisecond), func(gtx layout.Context) layout.Dimensions {
		return hub.LayoutLockModal(gtx, th)
	})
	if hub.IsLockModalOpen() {
		t.Fatal("expected Esc to dismiss vault lock modal")
	}
	if hub.HasDraftSecrets() {
		t.Fatal("expected Esc dismissal to wipe passphrase editors")
	}
}

func TestAsyncVaultUnlockNonBlockingAndInvalidate(t *testing.T) {
	t.Parallel()

	target := ProjectEntry{Name: "Classified", Path: "/work/secret.aperture", Encrypted: true}
	started := make(chan struct{})
	release := make(chan struct{})
	var unlockCalls atomic.Int32
	var invalidations atomic.Int32

	hub := New(Config{
		AppName: "APERTURE",
		OnUnlock: func(entry ProjectEntry, password string) error {
			unlockCalls.Add(1)
			close(started)
			<-release
			if password != "CorrectHorse99!" {
				return errors.New("wrong passphrase")
			}
			return nil
		},
		OnInvalidate: func() {
			invalidations.Add(1)
		},
	})
	hub.SetProjects([]ProjectEntry{target})
	hub.OpenUnlockPrompt(target, "")

	th := theme.New()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	var router input.Router

	// First frame focuses unlockPassEd.
	renderFrame(&router, image.Pt(1200, 760), now, func(gtx layout.Context) layout.Dimensions {
		return hub.Layout(gtx, th)
	})

	// Enter passphrase and press Return; Layout MUST return immediately without blocking on release.
	hub.unlockPassEd.SetText("CorrectHorse99!")
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})

	t0 := time.Now()
	renderFrame(&router, image.Pt(1200, 760), now.Add(16*time.Millisecond), func(gtx layout.Context) layout.Dimensions {
		return hub.Layout(gtx, th)
	})
	elapsed := time.Since(t0)
	if elapsed > 200*time.Millisecond {
		t.Fatalf("Hub.Layout blocked on PBKDF2 unlock for %v", elapsed)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("OnUnlock goroutine did not start")
	}

	if !hub.IsBusy() {
		t.Fatal("expected hub.IsBusy() == true while OnUnlock is in flight")
	}
	if hub.HasDraftSecrets() {
		t.Fatal("expected unlock passphrase editor to be wiped immediately on submit")
	}

	// Render while busy: must remain responsive and schedule redraw.
	renderFrame(&router, image.Pt(1200, 760), now.Add(32*time.Millisecond), func(gtx layout.Context) layout.Dimensions {
		return hub.Layout(gtx, th)
	})
	if _, ok := router.WakeupTime(); !ok {
		t.Fatal("expected busy Hub.Layout to schedule redraw wakeup")
	}

	// Release background PBKDF2 worker and verify completion + invalidation.
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for hub.IsBusy() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if hub.IsBusy() {
		t.Fatal("expected hub.IsBusy() == false after OnUnlock completed")
	}
	if unlockCalls.Load() != 1 {
		t.Fatalf("unlockCalls = %d, want 1", unlockCalls.Load())
	}
	if invalidations.Load() < 2 {
		t.Fatalf("expected OnInvalidate on start & finish (>=2), got %d", invalidations.Load())
	}

	hub.mu.Lock()
	stillOpen := hub.unlockTarget != nil
	hub.mu.Unlock()
	if stillOpen {
		t.Fatal("expected unlock prompt to close after successful async unlock")
	}
}

func TestAsyncVaultLockNonBlocking(t *testing.T) {
	t.Parallel()

	target := ProjectEntry{Name: "WingVault", Path: "/work/wing.aperture"}
	started := make(chan struct{})
	release := make(chan struct{})
	var invalidations atomic.Int32

	hub := New(Config{
		AppName: "APERTURE",
		OnLock: func(entry ProjectEntry, password string) error {
			close(started)
			<-release
			return nil
		},
		OnInvalidate: func() {
			invalidations.Add(1)
		},
	})
	hub.OpenLockModal(target, false)

	th := theme.New()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	var router input.Router

	// Focus pass field, advance with Enter to confirm field, then submit valid passphrase.
	renderFrame(&router, image.Pt(1024, 720), now, func(gtx layout.Context) layout.Dimensions {
		return hub.LayoutLockModal(gtx, th)
	})
	hub.modalPassEd.SetText("StrongPass123!")
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	renderFrame(&router, image.Pt(1024, 720), now.Add(16*time.Millisecond), func(gtx layout.Context) layout.Dimensions {
		return hub.LayoutLockModal(gtx, th)
	})
	hub.modalConfirmEd.SetText("StrongPass123!")
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press})

	t0 := time.Now()
	renderFrame(&router, image.Pt(1024, 720), now.Add(32*time.Millisecond), func(gtx layout.Context) layout.Dimensions {
		return hub.LayoutLockModal(gtx, th)
	})
	if time.Since(t0) > 200*time.Millisecond {
		t.Fatal("LayoutLockModal blocked on OnLock")
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("OnLock goroutine did not start")
	}
	if !hub.IsBusy() {
		t.Fatal("expected hub.IsBusy() == true while OnLock is running")
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for hub.IsBusy() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if hub.IsBusy() {
		t.Fatal("expected hub.IsBusy() == false after OnLock completed")
	}
	if hub.IsLockModalOpen() {
		t.Fatal("expected lock modal to close after successful async seal")
	}
	if invalidations.Load() < 2 {
		t.Fatalf("expected OnInvalidate on start & finish (>=2), got %d", invalidations.Load())
	}
}
