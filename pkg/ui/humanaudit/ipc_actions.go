package humanaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// HumanActionSpec describes one synthetic human input command dispatched via
// ide.human_interact.
type HumanActionSpec struct {
	Action     string  `json:"action"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	X0         float64 `json:"x0"`
	Y0         float64 `json:"y0"`
	X1         float64 `json:"x1"`
	Y1         float64 `json:"y1"`
	Steps      int     `json:"steps"`
	Normalized *bool   `json:"normalized,omitempty"`
	ScrollY    float64 `json:"scroll_y"`
	Text       string  `json:"text,omitempty"`
	Key        string  `json:"key,omitempty"`
	Shift      bool    `json:"shift,omitempty"`
	TimeSec    float64 `json:"time_sec,omitempty"`
	Tab        string  `json:"tab,omitempty"`
	Theme      string  `json:"theme,omitempty"`
}

// HumanInteractParams is the parameter payload for ide.human_interact.
type HumanInteractParams struct {
	HumanActionSpec
	Actions           []HumanActionSpec `json:"actions,omitempty"`
	CaptureScreenshot bool              `json:"capture_screenshot,omitempty"`
	ScreenshotPath    string            `json:"screenshot_path,omitempty"`
	Width             int               `json:"width,omitempty"`
	Height            int               `json:"height,omitempty"`
}

// HumanAuditParams is the parameter payload for ide.human_usability_audit.
type HumanAuditParams struct {
	OutputDir string `json:"output_dir,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	Subject   string `json:"subject,omitempty"`
}

// ScreenshotParams is the parameter payload for ide.screenshot.
type ScreenshotParams struct {
	Path   string `json:"path,omitempty"`
	Step   string `json:"step,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// ValidateHumanAction checks that an action has a non-empty name and finite
// numeric arguments.
func ValidateHumanAction(act HumanActionSpec) error {
	name := strings.ToLower(strings.TrimSpace(act.Action))
	if name == "" {
		return errors.New("action name is required")
	}
	if !AllFinite(act.X, act.Y, act.X0, act.Y0, act.X1, act.Y1, act.ScrollY, act.TimeSec) {
		return fmt.Errorf("action %q contains non-finite numeric parameter", name)
	}
	return nil
}

// ResolveViewportDims resolves requested or driver-default viewport dimensions
// while enforcing maxHumanScreenshotDim and maxHumanScreenshotPx bounds.
func ResolveViewportDims(reqW, reqH int, driver SyntheticDriver) (int, int, string, error) {
	w, h := reqW, reqH
	if (w <= 0 || h <= 0) && driver != nil {
		dw, dh := driver.ViewportSize()
		if w <= 0 {
			w = dw
		}
		if h <= 0 {
			h = dh
		}
	}
	if w <= 0 {
		w = 1280
	}
	if h <= 0 {
		h = 800
	}
	if w < 64 || h < 64 {
		return 0, 0, "", fmt.Errorf("viewport dimensions %dx%d below minimum 64x64", w, h)
	}
	var warn string
	if w > maxHumanScreenshotDim || h > maxHumanScreenshotDim || w*h > maxHumanScreenshotPx {
		if w > maxHumanScreenshotDim {
			w = maxHumanScreenshotDim
		}
		if h > maxHumanScreenshotDim {
			h = maxHumanScreenshotDim
		}
		if w*h > maxHumanScreenshotPx {
			h = maxHumanScreenshotPx / w
		}
		warn = fmt.Sprintf("clamped viewport dimensions to %dx%d", w, h)
	}
	return w, h, warn, nil
}

// SanitizeScreenshotPath validates a requested PNG output path (rejecting
// directory traversal and non-.png extensions) or synthesizes a safe path in
// os.TempDir().
func SanitizeScreenshotPath(raw, prefix string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		dir := filepath.Join(os.TempDir(), "gongjang-human-audit")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("create screenshot dir: %w", err)
		}
		if prefix == "" {
			prefix = "shot"
		}
		return filepath.Join(dir, fmt.Sprintf("%s-%d.png", prefix, time.Now().UnixNano())), nil
	}
	if strings.ContainsRune(raw, 0) {
		return "", errors.New("screenshot path contains NUL byte")
	}
	clean := filepath.Clean(raw)
	for _, seg := range strings.Split(filepath.ToSlash(clean), "/") {
		if seg == ".." {
			return "", fmt.Errorf("screenshot path traversal rejected: %q", raw)
		}
	}
	if !strings.EqualFold(filepath.Ext(clean), ".png") {
		return "", fmt.Errorf("screenshot path must end with .png: %q", raw)
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
		return "", fmt.Errorf("create screenshot parent dir: %w", err)
	}
	return clean, nil
}

func (s *IPCServer) handleHumanInteract(_ context.Context, req RPCRequest) RPCResponse {
	resp := RPCResponse{JSONRPC: "2.0", ID: req.ID}
	if !s.humanEnabled() {
		return s.disabledError(req.ID)
	}

	var p HumanInteractParams
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: "invalid ide.human_interact params: " + err.Error()}
			return resp
		}
	}

	actions := p.Actions
	if len(actions) == 0 && strings.TrimSpace(p.Action) != "" {
		actions = []HumanActionSpec{p.HumanActionSpec}
	}
	if len(actions) == 0 {
		resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: "ide.human_interact requires action or non-empty actions array"}
		return resp
	}
	if len(actions) > maxHumanBatchSteps {
		resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: fmt.Sprintf("too many batch actions (%d > max %d)", len(actions), maxHumanBatchSteps)}
		return resp
	}

	wantsShot := p.CaptureScreenshot
	for i, act := range actions {
		if err := ValidateHumanAction(act); err != nil {
			resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: fmt.Sprintf("action[%d]: %v", i, err)}
			return resp
		}
		if strings.EqualFold(strings.TrimSpace(act.Action), "screenshot") {
			wantsShot = true
		}
	}

	physW, physH, dimWarn, err := ResolveViewportDims(p.Width, p.Height, s.hooks.Driver)
	if err != nil {
		resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: err.Error()}
		return resp
	}
	warnings := []string{}
	if dimWarn != "" {
		warnings = append(warnings, dimWarn)
	}

	var shotPath string
	if wantsShot {
		shotPath, err = SanitizeScreenshotPath(p.ScreenshotPath, "interact")
		if err != nil {
			resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: err.Error()}
			return resp
		}
	}

	var beforeCam *CameraSnapshot
	if s.hooks.CameraSnapshot != nil {
		beforeCam = s.hooks.CameraSnapshot()
	}

	tStart := time.Now()
	results := make([]ActionResult, 0, len(actions))
	mutated := false
	for _, act := range actions {
		res, didMutate, err := s.executeAction(act, physW, physH)
		if err != nil {
			resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: err.Error()}
			return resp
		}
		results = append(results, res)
		if didMutate {
			mutated = true
		}
	}
	if mutated && s.hooks.OnMutation != nil {
		s.hooks.OnMutation()
	}

	var (
		frameMs  float64
		backend  string
		shotInfo *ScreenshotInfo
		bboxes   []ScreenBBox
	)
	if s.hooks.Driver != nil {
		dark := true
		if s.hooks.DarkTheme != nil {
			dark = s.hooks.DarkTheme()
		}
		img, fms, bk := s.hooks.Driver.RenderFrame(physW, physH, dark)
		frameMs, backend = fms, bk
		bboxes = s.hooks.Driver.ScreenBBoxes(physW, physH)
		if wantsShot && img != nil {
			info, err := SaveAndAnalyzePNG(img, shotPath, "interact")
			if err != nil {
				warnings = append(warnings, "screenshot failed: "+err.Error())
			} else {
				shotInfo = &info
			}
		}
	}

	var afterCam *CameraSnapshot
	if s.hooks.CameraSnapshot != nil {
		afterCam = s.hooks.CameraSnapshot()
	}
	activeTab := ""
	if s.hooks.ActiveTab != nil {
		activeTab = s.hooks.ActiveTab()
	}
	var selected []string
	if s.hooks.SelectedIDs != nil {
		selected = s.hooks.SelectedIDs()
	}
	var metrics map[string]any
	if s.hooks.Metrics != nil {
		metrics = s.hooks.Metrics()
	}

	resp.Result = TelemetryReport{
		AppName:         s.hooks.AppName,
		BeforeCamera:    beforeCam,
		AfterCamera:     afterCam,
		ViewportWidth:   physW,
		ViewportHeight:  physH,
		ActiveTab:       activeTab,
		RendererBackend: backend,
		FrameTimeMs:     SanitizeFinite(frameMs),
		ActionLatencyMs: float64(time.Since(tStart).Microseconds()) / 1000.0,
		SelectedIDs:     selected,
		ScreenBBoxes:    bboxes,
		Warnings:        warnings,
		Metrics:         metrics,
		Screenshot:      shotInfo,
		ActionResults:   results,
	}
	return resp
}

func (s *IPCServer) executeAction(act HumanActionSpec, physW, physH int) (ActionResult, bool, error) {
	t0 := time.Now()
	name := strings.ToLower(strings.TrimSpace(act.Action))
	details := map[string]any{}
	mutated := false

	switch name {
	case "click":
		if s.hooks.Driver == nil {
			return ActionResult{}, false, errors.New("click requires configured SyntheticDriver")
		}
		px, py := ResolvePixelCoord(act.X, act.Y, act.Normalized, physW, physH)
		compID, isGizmo, axis := s.hooks.Driver.Click(px, py, physW, physH)
		details["x_px"] = px
		details["y_px"] = py
		details["comp_id"] = compID
		details["is_gizmo"] = isGizmo
		details["gizmo_axis"] = axis
	case "orbit_drag", "drag":
		if s.hooks.Driver == nil {
			return ActionResult{}, false, errors.New("orbit_drag requires configured SyntheticDriver")
		}
		x0, y0 := ResolveFloatCoord(act.X0, act.Y0, act.Normalized, physW, physH)
		x1, y1 := ResolveFloatCoord(act.X1, act.Y1, act.Normalized, physW, physH)
		steps := ClampDragSteps(act.Steps, maxHumanDragSteps)
		s.hooks.Driver.OrbitDrag(x0, y0, x1, y1, steps)
		details["steps"] = steps
	case "pan_drag":
		if s.hooks.Driver == nil {
			return ActionResult{}, false, errors.New("pan_drag requires configured SyntheticDriver")
		}
		x0, y0 := ResolveFloatCoord(act.X0, act.Y0, act.Normalized, physW, physH)
		x1, y1 := ResolveFloatCoord(act.X1, act.Y1, act.Normalized, physW, physH)
		steps := ClampDragSteps(act.Steps, maxHumanDragSteps)
		s.hooks.Driver.PanDrag(x0, y0, x1, y1, steps, physH)
		details["steps"] = steps
	case "scroll":
		if s.hooks.Driver == nil {
			return ActionResult{}, false, errors.New("scroll requires configured SyntheticDriver")
		}
		changed := s.hooks.Driver.ScrollZoom(float32(act.ScrollY))
		details["changed"] = changed
	case "marquee":
		if s.hooks.Driver == nil {
			return ActionResult{}, false, errors.New("marquee requires configured SyntheticDriver")
		}
		x0, y0 := ResolveFloatCoord(act.X0, act.Y0, act.Normalized, physW, physH)
		x1, y1 := ResolveFloatCoord(act.X1, act.Y1, act.Normalized, physW, physH)
		comps, items, latMs := s.hooks.Driver.MarqueeSelect(float32(x0), float32(y0), float32(x1), float32(y1), physW, physH)
		details["comp_ids"] = comps
		details["item_ids"] = items
		details["pick_latency_ms"] = latMs
	case "type":
		if s.hooks.TypeText == nil {
			return ActionResult{}, false, errors.New("type action not supported by host hooks")
		}
		if err := s.hooks.TypeText(act.Text); err != nil {
			return ActionResult{}, false, err
		}
		details["len"] = len(act.Text)
		mutated = true
	case "key":
		if s.hooks.SendKey == nil {
			return ActionResult{}, false, errors.New("key action not supported by host hooks")
		}
		if err := s.hooks.SendKey(act.Key, act.Shift); err != nil {
			return ActionResult{}, false, err
		}
		details["key"] = act.Key
		mutated = true
	case "keyframe":
		if s.hooks.SeekKeyframe == nil {
			return ActionResult{}, false, errors.New("keyframe action not supported by host hooks")
		}
		if err := s.hooks.SeekKeyframe(act.TimeSec); err != nil {
			return ActionResult{}, false, err
		}
		details["time_sec"] = act.TimeSec
		mutated = true
	case "tab":
		if s.hooks.SetTab == nil {
			return ActionResult{}, false, errors.New("tab action not supported by host hooks")
		}
		if err := s.hooks.SetTab(act.Tab); err != nil {
			return ActionResult{}, false, err
		}
		details["tab"] = act.Tab
	case "theme":
		if s.hooks.SetTheme == nil {
			return ActionResult{}, false, errors.New("theme action not supported by host hooks")
		}
		dark := !strings.EqualFold(strings.TrimSpace(act.Theme), "daylight") && !strings.EqualFold(strings.TrimSpace(act.Theme), "light")
		if err := s.hooks.SetTheme(dark); err != nil {
			return ActionResult{}, false, err
		}
		details["dark"] = dark
	case "screenshot":
		details["captured"] = true
	default:
		if s.hooks.CustomAction == nil {
			return ActionResult{}, false, fmt.Errorf("unsupported action %q", act.Action)
		}
		res, err := s.hooks.CustomAction(act)
		return res, true, err
	}

	return ActionResult{
		Action:    name,
		LatencyMs: float64(time.Since(t0).Microseconds()) / 1000.0,
		Details:   details,
	}, mutated, nil
}

func (s *IPCServer) handleScreenshot(_ context.Context, req RPCRequest) RPCResponse {
	resp := RPCResponse{JSONRPC: "2.0", ID: req.ID}
	if !s.humanEnabled() {
		return s.disabledError(req.ID)
	}
	if s.hooks.Driver == nil {
		resp.Error = &RPCError{Code: RPCErrInternal, Message: "no SyntheticDriver configured"}
		return resp
	}
	var p ScreenshotParams
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: err.Error()}
			return resp
		}
	}
	physW, physH, _, err := ResolveViewportDims(p.Width, p.Height, s.hooks.Driver)
	if err != nil {
		resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: err.Error()}
		return resp
	}
	path, err := SanitizeScreenshotPath(p.Path, "screenshot")
	if err != nil {
		resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: err.Error()}
		return resp
	}
	dark := true
	if s.hooks.DarkTheme != nil {
		dark = s.hooks.DarkTheme()
	}
	img, _, _ := s.hooks.Driver.RenderFrame(physW, physH, dark)
	step := p.Step
	if step == "" {
		step = "screenshot"
	}
	info, err := SaveAndAnalyzePNG(img, path, step)
	if err != nil {
		resp.Error = &RPCError{Code: RPCErrInternal, Message: err.Error()}
		return resp
	}
	resp.Result = info
	return resp
}

func (s *IPCServer) handleHumanAudit(ctx context.Context, req RPCRequest) RPCResponse {
	resp := RPCResponse{JSONRPC: "2.0", ID: req.ID}
	if !s.humanEnabled() {
		return s.disabledError(req.ID)
	}
	var p HumanAuditParams
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = &RPCError{Code: RPCErrInvalidParams, Message: err.Error()}
			return resp
		}
	}
	if s.hooks.RunAudit != nil {
		rep, err := s.hooks.RunAudit(ctx, p)
		if err != nil {
			resp.Error = &RPCError{Code: RPCErrInternal, Message: err.Error()}
			return resp
		}
		resp.Result = rep
		return resp
	}
	resp.Result = s.runDefaultAudit(p)
	return resp
}

func (s *IPCServer) runDefaultAudit(p HumanAuditParams) AuditReport {
	t0 := time.Now()
	physW, physH, _, err := ResolveViewportDims(p.Width, p.Height, s.hooks.Driver)
	if err != nil {
		physW, physH = 1280, 800
	}
	checks := []UsabilityCheck{}
	var shots []ScreenshotInfo
	var frameMs float64
	var backend string

	if s.hooks.Driver != nil {
		dark := true
		if s.hooks.DarkTheme != nil {
			dark = s.hooks.DarkTheme()
		}
		img, fms, bk := s.hooks.Driver.RenderFrame(physW, physH, dark)
		frameMs, backend = fms, bk
		stddev, distinct := AnalyzeImageVariance(img)
		nonBlank := stddev > 2.0 && distinct > 4
		checks = append(checks, UsabilityCheck{
			Name:    "render_non_blank",
			Status:  PassFail(nonBlank),
			Summary: fmt.Sprintf("stddev=%.2f distinct_colors=%d", stddev, distinct),
		})
		if p.OutputDir != "" && img != nil {
			if path, err := SanitizeScreenshotPath(filepath.Join(p.OutputDir, "audit_initial.png"), "audit"); err == nil {
				if info, err := SaveAndAnalyzePNG(img, path, "initial"); err == nil {
					shots = append(shots, info)
				}
			}
		}
	}

	if s.hooks.WidgetBounds != nil {
		la := AuditLayoutBounds(s.hooks.WidgetBounds(), physW, physH)
		checks = append(checks, UsabilityCheck{
			Name:    "layout_bounds",
			Status:  PassFail(la.Pass),
			Summary: fmt.Sprintf("%d widgets checked, %d findings", la.WidgetCount, len(la.Findings)),
		})
	}

	var metrics map[string]any
	if s.hooks.Metrics != nil {
		metrics = s.hooks.Metrics()
	}
	elapsedMs := float64(time.Since(t0).Microseconds()) / 1000.0
	return BuildAuditReport(s.hooks.AppName, p.Subject, backend, frameMs, elapsedMs, checks, metrics, shots)
}
