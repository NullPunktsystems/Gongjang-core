package licenseui

import (
	"context"
	"image"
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
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func renderModalFrame(m *ActivationModal, router *input.Router, th *theme.Theme) layout.Dimensions {
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1280, 800)),
	}
	dims := m.Layout(gtx, th)
	router.Frame(&ops)
	return dims
}

func TestActivationModalContinueInFreeEvaluationButton(t *testing.T) {
	t.Parallel()

	var continued atomic.Int32
	canceled := make(chan struct{}, 1)

	modal := NewActivationModal(Config{
		AppName:             "Workstation",
		Status:              func() license.Status { return license.Status{Code: license.CodeNoLicense} },
		AllowFreeEvaluation: true,
		OnContinueFree: func() {
			continued.Add(1)
		},
		OnSignIn: func(ctx context.Context) (*authclient.LoginResult, error) {
			<-ctx.Done()
			canceled <- struct{}{}
			return nil, ctx.Err()
		},
	})
	modal.SetBlocking(true)
	modal.Open()

	// Verify both Dark and Daylight themes render cleanly with the button enabled.
	var router input.Router
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		dims := renderModalFrame(modal, &router, th)
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("dark=%v dims=%+v, want (1280,800)", dark, dims.Size)
		}
	}

	// Start an in-flight sign-in, then click "Continue in Free Evaluation".
	modal.startSignIn()
	modal.continueFreeBtn.Click()
	renderModalFrame(modal, &router, theme.New())

	if modal.IsOpen() {
		t.Fatal("expected Continue in Free Evaluation button to close modal")
	}
	if got := continued.Load(); got != 1 {
		t.Fatalf("OnContinueFree call count = %d, want 1", got)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected Continue in Free Evaluation to cancel in-flight sign-in")
	}
}

func TestActivationModalBlockingAllowFreeEvaluationDismissPaths(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		trigger func(m *ActivationModal, router *input.Router)
	}{
		{
			name: "escape key",
			trigger: func(_ *ActivationModal, router *input.Router) {
				router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
			},
		},
		{
			name: "header close button",
			trigger: func(m *ActivationModal, _ *input.Router) {
				m.closeClk.Click()
			},
		},
		{
			name: "backdrop click",
			trigger: func(m *ActivationModal, _ *input.Router) {
				m.backdropClk.Click()
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var continued atomic.Int32
			modal := NewActivationModal(Config{
				AppName: "Workstation",
				Status:  func() license.Status { return license.Status{Code: license.CodeNoLicense} },
			})
			// Exercise ActivationModal field overrides as well as Config initialization.
			modal.AllowFreeEvaluation = true
			modal.OnContinueFree = func() {
				continued.Add(1)
			}
			modal.SetBlocking(true)
			modal.Open()

			var router input.Router
			th := theme.New()
			renderModalFrame(modal, &router, th)

			tc.trigger(modal, &router)
			renderModalFrame(modal, &router, th)

			if modal.IsOpen() {
				t.Fatalf("%s: expected modal to close when blocking=true and AllowFreeEvaluation=true", tc.name)
			}
			if got := continued.Load(); got != 1 {
				t.Fatalf("%s: OnContinueFree call count = %d, want 1", tc.name, got)
			}
		})
	}
}

func TestActivationModalBlockingDisallowsDismissWhenFreeEvalDisabled(t *testing.T) {
	t.Parallel()

	var continued atomic.Int32
	modal := NewActivationModal(Config{
		AppName:             "Workstation",
		Status:              func() license.Status { return license.Status{Code: license.CodeNoLicense} },
		AllowFreeEvaluation: false,
		OnContinueFree: func() {
			continued.Add(1)
		},
	})
	modal.SetBlocking(true)
	modal.Open()

	var router input.Router
	th := theme.New()
	renderModalFrame(modal, &router, th)

	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	renderModalFrame(modal, &router, th)
	if !modal.IsOpen() {
		t.Fatal("expected Esc to be ignored when blocking=true and AllowFreeEvaluation=false")
	}

	modal.closeClk.Click()
	renderModalFrame(modal, &router, th)
	if !modal.IsOpen() {
		t.Fatal("expected close button click to be ignored when blocking=true and AllowFreeEvaluation=false")
	}

	modal.backdropClk.Click()
	renderModalFrame(modal, &router, th)
	if !modal.IsOpen() {
		t.Fatal("expected backdrop click to be ignored when blocking=true and AllowFreeEvaluation=false")
	}

	if got := continued.Load(); got != 0 {
		t.Fatalf("OnContinueFree should not be called when AllowFreeEvaluation=false, got %d", got)
	}
}
