package uiplay

import (
	"context"
	"encoding/json"
	"image"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
)

type testApp struct {
	runBtn     widget.Clickable
	runActive  bool
	dragTag    int
	dragCount  int
	scrollSum  float32
	typedText  string
	lastKey    key.Name
	injectBugs bool
}

func (a *testApp) layout(gtx layout.Context) layout.Dimensions {
	// 1. Real Gio clickable button positioned at [20, 20, 120, 36].
	if a.runBtn.Clicked(gtx) {
		a.runActive = !a.runActive
	}
	off := op.Offset(image.Pt(20, 20)).Push(gtx.Ops)
	a.runBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(120, 36)}
	})
	off.Pop()

	// 2. Interactive canvas region at [20, 80, 400, 300] handling drag + scroll + keys.
	rCanv := clip.Rect(image.Rect(20, 80, 420, 380)).Push(gtx.Ops)
	event.Op(gtx.Ops, &a.dragTag)
	for {
		ev, ok := gtx.Event(
			pointer.Filter{
				Target:  &a.dragTag,
				Kinds:   pointer.Drag | pointer.Scroll,
				ScrollX: pointer.ScrollRange{Min: -10000, Max: 10000},
				ScrollY: pointer.ScrollRange{Min: -10000, Max: 10000},
			},
			key.Filter{},
		)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case pointer.Event:
			if e.Kind == pointer.Drag {
				a.dragCount++
			} else if e.Kind == pointer.Scroll {
				a.scrollSum += e.Scroll.Y
			}
		case key.EditEvent:
			a.typedText += e.Text
		case key.Event:
			if e.State == key.Press {
				a.lastKey = e.Name
			}
		}
	}
	rCanv.Pop()
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func (a *testApp) widgets() []WidgetInfo {
	ws := []WidgetInfo{
		{ID: "btn_run", Label: "Run Analysis", Role: "button", Rect: [4]int{20, 20, 120, 36}, Enabled: true, Visible: true, Active: a.runActive},
		{ID: "canvas_main", Label: "3D Viewport", Role: "canvas", Rect: [4]int{20, 80, 400, 300}, Enabled: true, Visible: true, Active: a.dragCount > 0},
	}
	if a.injectBugs {
		ws = append(ws,
			WidgetInfo{ID: "btn_overlap", Label: "Overlap", Role: "button", Rect: [4]int{100, 30, 80, 36}, Enabled: true, Visible: true},
			WidgetInfo{ID: "btn_clipped", Label: "Clipped", Role: "button", Rect: [4]int{600, 20, 100, 36}, Enabled: true, Visible: true},
		)
	}
	return ws
}

func TestUIPlayAll8ToolsAndBugDetection(t *testing.T) {
	app := &testApp{}
	drv := NewHeadlessGioDriver(640, 480, app.layout,
		WithWidgetsProvider(app.widgets),
		WithActiveViewProvider(func() string { return "viewport" }),
	)
	srv := mcpcore.NewServer(mcpcore.ServerConfig{Name: "uiplay-test", Version: "1.2.0"})
	if err := RegisterTools(srv, drv, ""); err != nil {
		t.Fatalf("RegisterTools failed: %v", err)
	}
	if got := srv.Registry().Len(); got != 9 {
		t.Fatalf("registered tools = %d, want 9", got)
	}

	ctx := context.Background()
	call := func(tool string, payload any) any {
		t.Helper()
		raw, _ := json.Marshal(payload)
		res, err := srv.Registry().Call(ctx, tool, raw)
		if err != nil {
			t.Fatalf("%s failed: %v", tool, err)
		}
		return res
	}

	// 1. ui_list_widgets (clean state).
	listRes := call("ui_list_widgets", map[string]any{}).(map[string]any)
	if len(listRes["issues"].([]VisualIssue)) != 0 {
		t.Fatalf("expected 0 issues in clean layout, got %v", listRes["issues"])
	}

	// 2. ui_click on real Gio button toggles state and changes pixels.
	clickRes := call("ui_click", ClickRequest{Widget: "Run Analysis"}).(*ActionResult)
	if !app.runActive || clickRes.ChangedPixels == 0 {
		t.Fatalf("ui_click did not activate button: runActive=%v changed=%d", app.runActive, clickRes.ChangedPixels)
	}

	// 3. ui_swipe across canvas delivers real interpolated Drag events.
	swipeRes := call("ui_swipe", SwipeRequest{FromWidget: "canvas_main", OffsetX: 80, OffsetY: 40, Steps: 6}).(*ActionResult)
	if app.dragCount < 5 || !swipeRes.OK {
		t.Fatalf("ui_swipe expected >=5 drag events, got %d", app.dragCount)
	}

	// 4. ui_scroll delivers real Scroll event.
	call("ui_scroll", ScrollRequest{Widget: "canvas_main", DY: -120})
	if app.scrollSum != -120 {
		t.Fatalf("ui_scroll scrollSum = %g, want -120", app.scrollSum)
	}

	// 5 & 6. ui_type & ui_key.
	call("ui_type", TypeRequest{Text: "hello", Submit: false})
	call("ui_key", KeyRequest{Key: "Ctrl+Z"})

	// 7. ui_screenshot writes safe PNG & detects injected overlap + clipping bugs.
	app.injectBugs = true
	shotPath := filepath.Join(t.TempDir(), "audit.png")
	shotRes := call("ui_screenshot", ScreenshotRequest{OutPath: shotPath}).(*ScreenshotResult)
	if shotRes.PNGBytesCount == 0 {
		t.Fatal("expected non-empty PNG output")
	}
	foundOverlap, foundClip := false, false
	for _, iss := range shotRes.Issues {
		if iss.Kind == "OVERLAPPING_WIDGET" {
			foundOverlap = true
		}
		if iss.Kind == "CLIPPED_WIDGET" {
			foundClip = true
		}
	}
	if !foundOverlap || !foundClip {
		t.Fatalf("expected OVERLAPPING_WIDGET & CLIPPED_WIDGET, got %+v", shotRes.Issues)
	}

	// 8. ui_playtest_journey runs multi-step flow cleanly.
	app.injectBugs = false
	rep := call("ui_playtest_journey", map[string]any{
		"steps": []JourneyStep{
			{Action: "assert_no_issues"},
			{Action: "assert_widget", Widget: "btn_run"},
			{Action: "click", Widget: "btn_run", RequireChanged: true},
			{Action: "screenshot"},
		},
	}).(*JourneyReport)
	if !rep.OK || rep.PassedSteps != 4 || rep.FailedSteps != 0 {
		t.Fatalf("journey failed: %+v", rep)
	}
}
