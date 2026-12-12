// Package uiplay provides a real-user GUI playtesting and visual bug-detection
// MCP tool pack for Nullpunkt Gio desktop applications. It supports both an
// in-process headless Gio driver and a live Unix-socket IPC driver.
package uiplay

import "context"

// WidgetInfo describes a rendered UI widget's bounds, role, and audit flags.
type WidgetInfo struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Role     string   `json:"role"` // button, tab, input, slider, checkbox, canvas, panel, label
	Rect     [4]int   `json:"rect"` // [x, y, width, height] in viewport pixels
	Enabled  bool     `json:"enabled"`
	Visible  bool     `json:"visible"`
	Active   bool     `json:"active,omitempty"`
	Clipped  bool     `json:"clipped,omitempty"`
	Overlaps []string `json:"overlaps,omitempty"`
}

// VisualIssue reports a deterministic layout, clipping, overlap, or responsiveness bug.
type VisualIssue struct {
	Severity string `json:"severity"` // "error" or "warning"
	Kind     string `json:"kind"`     // OVERLAPPING_WIDGET, CLIPPED_WIDGET, ZERO_AREA_WIDGET, NO_OP_INTERACTION, BLANK_VIEWPORT
	WidgetID string `json:"widget_id,omitempty"`
	Detail   string `json:"detail"`
}

// ActionResult summarizes the outcome and visual diff of a GUI interaction.
type ActionResult struct {
	OK             bool          `json:"ok"`
	ChangedPixels  int           `json:"changed_pixels"`
	DiffRatio      float64       `json:"diff_ratio"`
	BeforeHash     string        `json:"before_hash"`
	AfterHash      string        `json:"after_hash"`
	ActiveView     string        `json:"active_view,omitempty"`
	Warnings       []string      `json:"warnings,omitempty"`
	Issues         []VisualIssue `json:"issues,omitempty"`
	WidgetHit      *WidgetInfo   `json:"widget_hit,omitempty"`
	ScreenshotPath string        `json:"screenshot_path,omitempty"`
}

// ClickRequest targets either a widget (by ID/label) or explicit (X, Y) coordinates.
type ClickRequest struct {
	Widget         string   `json:"widget,omitempty"`
	X              int      `json:"x,omitempty"`
	Y              int      `json:"y,omitempty"`
	Button         string   `json:"button,omitempty"` // left (default), right, middle
	Double         bool     `json:"double,omitempty"`
	Modifiers      []string `json:"modifiers,omitempty"` // ctrl, shift, alt, super
	ScreenshotPath string   `json:"screenshot_path,omitempty"`
}

// SwipeRequest drags from (X1,Y1) to (X2,Y2) across Steps interpolated pointer moves.
type SwipeRequest struct {
	FromWidget     string   `json:"from_widget,omitempty"`
	ToWidget       string   `json:"to_widget,omitempty"`
	X1             int      `json:"x1,omitempty"`
	Y1             int      `json:"y1,omitempty"`
	X2             int      `json:"x2,omitempty"`
	Y2             int      `json:"y2,omitempty"`
	OffsetX        int      `json:"offset_x,omitempty"`
	OffsetY        int      `json:"offset_y,omitempty"`
	Steps          int      `json:"steps,omitempty"`  // default 10
	Button         string   `json:"button,omitempty"` // left (default), right, middle
	Modifiers      []string `json:"modifiers,omitempty"`
	ScreenshotPath string   `json:"screenshot_path,omitempty"`
}

// ScrollRequest injects a scroll wheel event at (X, Y) or the center of Widget.
type ScrollRequest struct {
	Widget         string   `json:"widget,omitempty"`
	X              int      `json:"x,omitempty"`
	Y              int      `json:"y,omitempty"`
	DX             float32  `json:"dx,omitempty"`
	DY             float32  `json:"dy"`
	Modifiers      []string `json:"modifiers,omitempty"`
	ScreenshotPath string   `json:"screenshot_path,omitempty"`
}

// TypeRequest types Text into the focused widget (optionally clicking Widget first).
type TypeRequest struct {
	Widget         string `json:"widget,omitempty"`
	Text           string `json:"text"`
	Submit         bool   `json:"submit,omitempty"` // press Enter after typing
	ScreenshotPath string `json:"screenshot_path,omitempty"`
}

// KeyRequest presses a key or shortcut such as "Ctrl+K", "Ctrl+Z", "Escape", "Enter".
type KeyRequest struct {
	Key            string   `json:"key"`
	Modifiers      []string `json:"modifiers,omitempty"`
	ScreenshotPath string   `json:"screenshot_path,omitempty"`
}

// ScreenshotRequest captures the current viewport and runs visual audits.
type ScreenshotRequest struct {
	OutPath string `json:"out_path,omitempty"`
}

// ScreenshotResult holds screenshot capture metadata and full visual audit findings.
type ScreenshotResult struct {
	Width         int           `json:"width"`
	Height        int           `json:"height"`
	FrameHash     string        `json:"frame_hash"`
	OutPath       string        `json:"out_path,omitempty"`
	WidgetCount   int           `json:"widget_count"`
	Issues        []VisualIssue `json:"issues"`
	PNGBytesCount int           `json:"png_bytes_count"`
}

// JourneyStep defines one scripted step in ui_playtest_journey.
type JourneyStep struct {
	Name   string `json:"name,omitempty"`
	Action string `json:"action"` // click, swipe, scroll, type, key, screenshot, assert_widget, assert_no_issues
	// Parameters for the chosen action.
	Widget         string   `json:"widget,omitempty"`
	FromWidget     string   `json:"from_widget,omitempty"`
	ToWidget       string   `json:"to_widget,omitempty"`
	X              int      `json:"x,omitempty"`
	Y              int      `json:"y,omitempty"`
	X1             int      `json:"x1,omitempty"`
	Y1             int      `json:"y1,omitempty"`
	X2             int      `json:"x2,omitempty"`
	Y2             int      `json:"y2,omitempty"`
	OffsetX        int      `json:"offset_x,omitempty"`
	OffsetY        int      `json:"offset_y,omitempty"`
	Steps          int      `json:"steps,omitempty"`
	DX             float32  `json:"dx,omitempty"`
	DY             float32  `json:"dy,omitempty"`
	Text           string   `json:"text,omitempty"`
	Key            string   `json:"key,omitempty"`
	Button         string   `json:"button,omitempty"`
	Double         bool     `json:"double,omitempty"`
	Submit         bool     `json:"submit,omitempty"`
	Modifiers      []string `json:"modifiers,omitempty"`
	OutPath        string   `json:"out_path,omitempty"`
	RequireChanged bool     `json:"require_changed,omitempty"`
}

// JourneyStepResult records the outcome of one executed JourneyStep.
type JourneyStepResult struct {
	Index          int           `json:"index"`
	Name           string        `json:"name"`
	Action         string        `json:"action"`
	OK             bool          `json:"ok"`
	Error          string        `json:"error,omitempty"`
	ChangedPixels  int           `json:"changed_pixels,omitempty"`
	DiffRatio      float64       `json:"diff_ratio,omitempty"`
	Warnings       []string      `json:"warnings,omitempty"`
	Issues         []VisualIssue `json:"issues,omitempty"`
	ScreenshotPath string        `json:"screenshot_path,omitempty"`
}

// JourneyReport aggregates results and all detected visual bugs across a journey.
type JourneyReport struct {
	OK          bool                `json:"ok"`
	TotalSteps  int                 `json:"total_steps"`
	PassedSteps int                 `json:"passed_steps"`
	FailedSteps int                 `json:"failed_steps"`
	Steps       []JourneyStepResult `json:"steps"`
	Issues      []VisualIssue       `json:"issues"`
}

// PlayDriver executes real-user UI interactions against a Gio app (headless or live IPC).
type PlayDriver interface {
	ListWidgets(ctx context.Context) ([]WidgetInfo, [2]int, error)
	Click(ctx context.Context, req ClickRequest) (*ActionResult, error)
	Swipe(ctx context.Context, req SwipeRequest) (*ActionResult, error)
	Scroll(ctx context.Context, req ScrollRequest) (*ActionResult, error)
	Type(ctx context.Context, req TypeRequest) (*ActionResult, error)
	Key(ctx context.Context, req KeyRequest) (*ActionResult, error)
	Screenshot(ctx context.Context, req ScreenshotRequest) (*ScreenshotResult, error)
	PlaytestJourney(ctx context.Context, steps []JourneyStep) (*JourneyReport, error)
}
