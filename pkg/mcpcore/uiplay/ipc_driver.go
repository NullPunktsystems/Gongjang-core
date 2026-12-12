package uiplay

import (
	"context"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ipc/unixrpc"
)

// IPCDriver drives a live running Nullpunkt desktop window over its local Unix-domain
// JSON-RPC socket (`ide.widget_bounds`, `ide.human_interact`, `ide.screenshot`).
type IPCDriver struct {
	socketPath string
}

// NewIPCDriver returns a PlayDriver targeting socketPath.
func NewIPCDriver(socketPath string) *IPCDriver {
	return &IPCDriver{socketPath: socketPath}
}

func (d *IPCDriver) ListWidgets(ctx context.Context) ([]WidgetInfo, [2]int, error) {
	var resp struct {
		Width   int          `json:"width"`
		Height  int          `json:"height"`
		Widgets []WidgetInfo `json:"widgets"`
	}
	if err := unixrpc.CallInto(ctx, d.socketPath, "ide.widget_bounds", struct{}{}, &resp); err != nil {
		return nil, [2]int{}, fmt.Errorf("uiplay ipc list_widgets: %w", err)
	}
	audited, _ := AuditWidgets(resp.Widgets, resp.Width, resp.Height)
	return audited, [2]int{resp.Width, resp.Height}, nil
}

func (d *IPCDriver) Click(ctx context.Context, req ClickRequest) (*ActionResult, error) {
	var res ActionResult
	params := map[string]any{
		"action":          "click",
		"widget":          req.Widget,
		"x":               req.X,
		"y":               req.Y,
		"button":          req.Button,
		"double":          req.Double,
		"modifiers":       req.Modifiers,
		"screenshot_path": req.ScreenshotPath,
	}
	if err := unixrpc.CallInto(ctx, d.socketPath, "ide.human_interact", params, &res); err != nil {
		return nil, fmt.Errorf("uiplay ipc click: %w", err)
	}
	return &res, nil
}

func (d *IPCDriver) Swipe(ctx context.Context, req SwipeRequest) (*ActionResult, error) {
	var res ActionResult
	params := map[string]any{
		"action":          "swipe",
		"from_widget":     req.FromWidget,
		"to_widget":       req.ToWidget,
		"x1":              req.X1,
		"y1":              req.Y1,
		"x2":              req.X2,
		"y2":              req.Y2,
		"offset_x":        req.OffsetX,
		"offset_y":        req.OffsetY,
		"steps":           req.Steps,
		"button":          req.Button,
		"modifiers":       req.Modifiers,
		"screenshot_path": req.ScreenshotPath,
	}
	if err := unixrpc.CallInto(ctx, d.socketPath, "ide.human_interact", params, &res); err != nil {
		return nil, fmt.Errorf("uiplay ipc swipe: %w", err)
	}
	return &res, nil
}

func (d *IPCDriver) Scroll(ctx context.Context, req ScrollRequest) (*ActionResult, error) {
	var res ActionResult
	params := map[string]any{
		"action":          "scroll",
		"widget":          req.Widget,
		"x":               req.X,
		"y":               req.Y,
		"dx":              req.DX,
		"dy":              req.DY,
		"modifiers":       req.Modifiers,
		"screenshot_path": req.ScreenshotPath,
	}
	if err := unixrpc.CallInto(ctx, d.socketPath, "ide.human_interact", params, &res); err != nil {
		return nil, fmt.Errorf("uiplay ipc scroll: %w", err)
	}
	return &res, nil
}

func (d *IPCDriver) Type(ctx context.Context, req TypeRequest) (*ActionResult, error) {
	var res ActionResult
	params := map[string]any{
		"action":          "type",
		"widget":          req.Widget,
		"text":            req.Text,
		"submit":          req.Submit,
		"screenshot_path": req.ScreenshotPath,
	}
	if err := unixrpc.CallInto(ctx, d.socketPath, "ide.human_interact", params, &res); err != nil {
		return nil, fmt.Errorf("uiplay ipc type: %w", err)
	}
	return &res, nil
}

func (d *IPCDriver) Key(ctx context.Context, req KeyRequest) (*ActionResult, error) {
	var res ActionResult
	params := map[string]any{
		"action":          "key",
		"key":             req.Key,
		"modifiers":       req.Modifiers,
		"screenshot_path": req.ScreenshotPath,
	}
	if err := unixrpc.CallInto(ctx, d.socketPath, "ide.human_interact", params, &res); err != nil {
		return nil, fmt.Errorf("uiplay ipc key: %w", err)
	}
	return &res, nil
}

func (d *IPCDriver) Screenshot(ctx context.Context, req ScreenshotRequest) (*ScreenshotResult, error) {
	var res ScreenshotResult
	if err := unixrpc.CallInto(ctx, d.socketPath, "ide.screenshot", req, &res); err != nil {
		return nil, fmt.Errorf("uiplay ipc screenshot: %w", err)
	}
	return &res, nil
}

func (d *IPCDriver) PlaytestJourney(ctx context.Context, steps []JourneyStep) (*JourneyReport, error) {
	return runJourney(ctx, d, steps)
}

// runJourney executes an ordered list of JourneySteps against any PlayDriver.
func runJourney(ctx context.Context, drv PlayDriver, steps []JourneyStep) (*JourneyReport, error) {
	rep := &JourneyReport{
		OK:         true,
		TotalSteps: len(steps),
		Steps:      make([]JourneyStepResult, 0, len(steps)),
	}
	for i, st := range steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := st.Name
		if name == "" {
			name = fmt.Sprintf("step_%02d_%s", i+1, st.Action)
		}
		sr := JourneyStepResult{Index: i, Name: name, Action: st.Action, OK: true}

		var actRes *ActionResult
		var err error
		switch st.Action {
		case "click":
			actRes, err = drv.Click(ctx, ClickRequest{
				Widget: st.Widget, X: st.X, Y: st.Y, Button: st.Button,
				Double: st.Double, Modifiers: st.Modifiers, ScreenshotPath: st.OutPath,
			})
		case "swipe":
			actRes, err = drv.Swipe(ctx, SwipeRequest{
				FromWidget: st.FromWidget, ToWidget: st.ToWidget,
				X1: st.X1, Y1: st.Y1, X2: st.X2, Y2: st.Y2,
				OffsetX: st.OffsetX, OffsetY: st.OffsetY, Steps: st.Steps,
				Button: st.Button, Modifiers: st.Modifiers, ScreenshotPath: st.OutPath,
			})
		case "scroll":
			actRes, err = drv.Scroll(ctx, ScrollRequest{
				Widget: st.Widget, X: st.X, Y: st.Y, DX: st.DX, DY: st.DY,
				Modifiers: st.Modifiers, ScreenshotPath: st.OutPath,
			})
		case "type":
			actRes, err = drv.Type(ctx, TypeRequest{
				Widget: st.Widget, Text: st.Text, Submit: st.Submit, ScreenshotPath: st.OutPath,
			})
		case "key":
			actRes, err = drv.Key(ctx, KeyRequest{
				Key: st.Key, Modifiers: st.Modifiers, ScreenshotPath: st.OutPath,
			})
		case "screenshot":
			var shot *ScreenshotResult
			shot, err = drv.Screenshot(ctx, ScreenshotRequest{OutPath: st.OutPath})
			if err == nil && shot != nil {
				sr.Issues = shot.Issues
				sr.ScreenshotPath = shot.OutPath
				rep.Issues = append(rep.Issues, shot.Issues...)
			}
		case "assert_widget":
			var ws []WidgetInfo
			ws, _, err = drv.ListWidgets(ctx)
			if err == nil && FindWidget(ws, st.Widget) == nil {
				err = fmt.Errorf("expected widget %q not found", st.Widget)
			}
		case "assert_no_issues":
			var ws []WidgetInfo
			var dim [2]int
			ws, dim, err = drv.ListWidgets(ctx)
			if err == nil {
				_, iss := AuditWidgets(ws, dim[0], dim[1])
				sr.Issues = iss
				rep.Issues = append(rep.Issues, iss...)
				for _, it := range iss {
					if it.Severity == "error" {
						err = fmt.Errorf("visual error detected: %s (%s)", it.Kind, it.Detail)
						break
					}
				}
			}
		default:
			err = fmt.Errorf("unknown journey action %q", st.Action)
		}

		if err != nil {
			sr.OK = false
			sr.Error = err.Error()
		} else if actRes != nil {
			sr.ChangedPixels = actRes.ChangedPixels
			sr.DiffRatio = actRes.DiffRatio
			sr.Warnings = actRes.Warnings
			sr.Issues = actRes.Issues
			sr.ScreenshotPath = actRes.ScreenshotPath
			rep.Issues = append(rep.Issues, actRes.Issues...)
			if st.RequireChanged && actRes.ChangedPixels == 0 {
				sr.OK = false
				sr.Error = "step required visual change but ChangedPixels == 0"
			}
		}

		if sr.OK {
			rep.PassedSteps++
		} else {
			rep.FailedSteps++
			rep.OK = false
		}
		rep.Steps = append(rep.Steps, sr)
	}
	return rep, nil
}
