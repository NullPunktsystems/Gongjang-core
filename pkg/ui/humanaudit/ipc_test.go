package humanaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

type stubDriver struct {
	w, h        int
	clicks      int
	orbits      int
	pans        int
	scrolls     int
	marquees    int
}

func (d *stubDriver) ViewportSize() (int, int) { return d.w, d.h }
func (d *stubDriver) RenderFrame(physW, physH int, _ bool) (*image.RGBA, float64, string) {
	img := image.NewRGBA(image.Rect(0, 0, physW, physH))
	for y := 0; y < physH; y++ {
		for x := 0; x < physW; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: uint8((x + y) % 256), A: 255})
		}
	}
	return img, 4.5, "stub-sw"
}
func (d *stubDriver) Click(_, _, _, _ int) (uint32, bool, int) {
	d.clicks++
	return 7, false, -1
}
func (d *stubDriver) OrbitDrag(_, _, _, _ float64, _ int) { d.orbits++ }
func (d *stubDriver) PanDrag(_, _, _, _ float64, _, _ int) { d.pans++ }
func (d *stubDriver) ScrollZoom(_ float32) bool {
	d.scrolls++
	return true
}
func (d *stubDriver) MarqueeSelect(_, _, _, _ float32, _, _ int) ([]uint32, []string, float64) {
	d.marquees++
	return []uint32{7}, []string{"part-a"}, 1.2
}
func (d *stubDriver) ScreenBBoxes(_, _ int) []ScreenBBox {
	return []ScreenBBox{{CompID: 7, ID: "part-a", Visible: true}}
}

func TestIPCServerOptInGateAndActions(t *testing.T) {
	t.Parallel()

	enabled := false
	drv := &stubDriver{w: 320, h: 200}
	var typed, keySent string
	var kfSec float64

	srv := NewIPCServer(AppHooks{
		AppName:       "TestApp",
		AllowHumanMCP: func() bool { return enabled },
		Driver:        drv,
		TypeText:      func(s string) error { typed = s; return nil },
		SendKey:       func(k string, _ bool) error { keySent = k; return nil },
		SeekKeyframe:  func(sec float64) error { kfSec = sec; return nil },
		WidgetBounds: func() []WidgetBounds {
			return []WidgetBounds{
				{ID: "btn1", Kind: "button", MinX: 10, MinY: 10, MaxX: 90, MaxY: 36, Visible: true, Interactive: true},
				{ID: "btn2", Kind: "button", MinX: 100, MinY: 10, MaxX: 180, MaxY: 36, Visible: true, Interactive: true},
			}
		},
	})

	// Disabled by default -> RPCErrHumanDisabled
	resp := srv.HandleRequest(context.Background(), RPCRequest{JSONRPC: "2.0", ID: 1, Method: "ide.widget_bounds"})
	if resp.Error == nil || resp.Error.Code != RPCErrHumanDisabled {
		t.Fatalf("expected RPCErrHumanDisabled, got %+v", resp.Error)
	}

	enabled = true
	shotPath := filepath.Join(t.TempDir(), "out.png")
	params, _ := json.Marshal(HumanInteractParams{
		CaptureScreenshot: true,
		ScreenshotPath:    shotPath,
		Actions: []HumanActionSpec{
			{Action: "click", X: 0.5, Y: 0.5},
			{Action: "orbit_drag", X0: 0.2, Y0: 0.2, X1: 0.6, Y1: 0.4, Steps: 5},
			{Action: "pan_drag", X0: 0.3, Y0: 0.3, X1: 0.5, Y1: 0.5, Steps: 4},
			{Action: "scroll", ScrollY: -2},
			{Action: "marquee", X0: 0.1, Y0: 0.1, X1: 0.9, Y1: 0.9},
			{Action: "type", Text: "hello"},
			{Action: "key", Key: "Escape"},
			{Action: "keyframe", TimeSec: 2.5},
		},
	})

	resp = srv.HandleRequest(context.Background(), RPCRequest{
		JSONRPC: "2.0",
		ID:      2,
		Method:  "ide.human_interact",
		Params:  params,
	})
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", resp.Error)
	}
	rep, ok := resp.Result.(TelemetryReport)
	if !ok {
		t.Fatalf("expected TelemetryReport result, got %T", resp.Result)
	}
	if len(rep.ActionResults) != 8 || drv.clicks != 1 || drv.orbits != 1 || drv.pans != 1 || drv.scrolls != 1 || drv.marquees != 1 {
		t.Fatalf("unexpected driver counts: %+v", drv)
	}
	if typed != "hello" || keySent != "Escape" || kfSec != 2.5 {
		t.Fatalf("unexpected text/key/keyframe hooks: %q %q %v", typed, keySent, kfSec)
	}
	if rep.Screenshot == nil || !rep.Screenshot.NonBlank {
		t.Fatalf("expected non-blank screenshot, got %+v", rep.Screenshot)
	}

	// HTTP JSON-RPC round-trip for ide.human_usability_audit
	reqBody, _ := json.Marshal(RPCRequest{JSONRPC: "2.0", ID: 3, Method: "ide.human_usability_audit"})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/rpc", bytes.NewReader(reqBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	var rpcResp RPCResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &rpcResp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if rpcResp.Error != nil {
		t.Fatalf("unexpected audit error: %+v", rpcResp.Error)
	}
}

func TestAuditLayoutBoundsAndSanitizePath(t *testing.T) {
	t.Parallel()

	rep := AuditLayoutBounds([]WidgetBounds{
		{ID: "a", MinX: 0, MinY: 0, MaxX: 100, MaxY: 40, Visible: true, Interactive: true},
		{ID: "b", MinX: 80, MinY: 10, MaxX: 180, MaxY: 40, Visible: true, Interactive: true}, // overlaps a
		{ID: "c", MinX: 1200, MinY: 0, MaxX: 1350, MaxY: 40, Visible: true, Interactive: false}, // clipped
	}, 1280, 720)
	if rep.Pass || len(rep.Findings) != 2 {
		t.Fatalf("expected 2 layout audit findings, got pass=%v findings=%+v", rep.Pass, rep.Findings)
	}

	if _, err := SanitizeScreenshotPath("../escape.png", "x"); err == nil {
		t.Fatalf("expected path traversal error")
	}
	if _, err := SanitizeScreenshotPath("/tmp/bad.jpg", "x"); err == nil {
		t.Fatalf("expected non-png extension error")
	}
}
