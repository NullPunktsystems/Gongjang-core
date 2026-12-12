package components

import (
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bugreport"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestBugReportModalLayoutSubmitAndEsc(t *testing.T) {
	t.Parallel()

	doneCh := make(chan *bugreport.Response, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(bugreport.Response{
			ReportID:    "BR-UI-001",
			Status:      "created",
			Repo:        "NullPunktsystems/Aperture",
			IssueNumber: 17,
		})
	}))
	defer srv.Close()

	modal := NewBugReportModal(BugReportModalConfig{
		AppName:       "Aperture",
		Product:       "aperture",
		AppVersion:    "1.0.0",
		DefaultAPIURL: srv.URL,
		HTTPClient:    srv.Client(),
		OnSubmitted: func(res *bugreport.Response) {
			doneCh <- res
		},
	})
	modal.Open()
	if !modal.IsOpen() {
		t.Fatalf("expected modal open")
	}

	// Render in Precision Dark & Technical Daylight.
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.Dark = false
			th.Pal = theme.TechnicalDaylight()
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1440, 900)),
		}
		dims := modal.Layout(gtx, th)
		if dims.Size != image.Pt(1440, 900) {
			t.Fatalf("dark=%v: got %+v, want (1440,900)", dark, dims.Size)
		}
	}

	// Trigger submit with valid inputs.
	modal.titleEd.SetText("Airfoil panel clips on 1024px")
	modal.descEd.SetText("Opening the airfoil inspector on 1024x700 clips the right edge.")
	modal.handleSubmit()

	select {
	case res := <-doneCh:
		if res.ReportID != "BR-UI-001" || res.IssueNumber != 17 {
			t.Fatalf("unexpected submitted response: %+v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for async bug report submit")
	}

	msg, isErr, _ := modal.feedbackState()
	if isErr || !strings.Contains(msg, "BR-UI-001") || !strings.Contains(msg, "#17") {
		t.Fatalf("unexpected feedback: msg=%q isErr=%v", msg, isErr)
	}

	// Esc closes the modal.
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
		t.Fatalf("expected Esc to close BugReportModal")
	}
}
