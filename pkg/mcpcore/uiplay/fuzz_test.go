package uiplay

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
)

func TestRunAdversarialPlaytestDetectsBugsAndRecoversPanics(t *testing.T) {
	// 1. Clean app passes multi-viewport fuzz playtest with 0 panics and 0 error issues.
	app := &testApp{}
	drv := NewHeadlessGioDriver(1440, 900, app.layout, WithWidgetsProvider(app.widgets))
	srv := mcpcore.NewServer(mcpcore.ServerConfig{Name: "fuzz-test", Version: "1.3.0"})
	if err := RegisterTools(srv, drv, ""); err != nil {
		t.Fatalf("RegisterTools: %v", err)
	}

	raw, err := srv.Registry().Call(context.Background(), "ui_fuzz_playtest", json.RawMessage(`{"max_actions":20}`))
	if err != nil {
		t.Fatalf("ui_fuzz_playtest failed: %v", err)
	}
	rep := raw.(*FuzzReport)
	if !rep.OK || len(rep.Panics) != 0 {
		t.Fatalf("expected clean FuzzReport, got %+v", rep)
	}
	if len(rep.ViewportsTested) != 2 {
		t.Fatalf("expected 2 viewports tested (1440x900, 1024x700), got %v", rep.ViewportsTested)
	}
	if rep.ActionsRun < 4 {
		t.Fatalf("expected >= 4 actions run, got %d", rep.ActionsRun)
	}

	// 2. Buggy app with overlapping & clipped widgets fails OK and reports issues.
	app.injectBugs = true
	bugRep, err := RunAdversarialPlaytest(context.Background(), drv, FuzzConfig{
		Viewports: [][2]int{{640, 480}},
	})
	if err != nil {
		t.Fatalf("RunAdversarialPlaytest buggy: %v", err)
	}
	if bugRep.OK {
		t.Fatalf("expected OK=false for buggy layout, got %+v", bugRep)
	}

	// 3. Panicking render callback is recovered cleanly into FuzzReport.Panics.
	panicCount := 0
	panicDrv := NewHeadlessGioDriver(640, 480, func(gtx layout.Context) layout.Dimensions {
		panicCount++
		if panicCount > 2 {
			panic("simulated UI crash on interaction")
		}
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}, WithWidgetsProvider(func() []WidgetInfo {
		return []WidgetInfo{
			{ID: "btn_boom", Label: "Boom", Role: "button", Rect: [4]int{20, 20, 100, 36}, Enabled: true, Visible: true},
		}
	}))
	pRep, err := RunAdversarialPlaytest(context.Background(), panicDrv, FuzzConfig{
		Viewports: [][2]int{{640, 480}},
	})
	if err != nil {
		t.Fatalf("RunAdversarialPlaytest panic: %v", err)
	}
	if pRep.OK || len(pRep.Panics) == 0 {
		t.Fatalf("expected recovered panic in FuzzReport, got %+v", pRep)
	}
}
