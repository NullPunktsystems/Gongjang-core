package uiplay

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mcpcore/schema"
)

// RegisterTools registers all 9 real-user GUI playtest MCP tools onto srv:
// ui_list_widgets, ui_click, ui_swipe, ui_scroll, ui_type, ui_key,
// ui_screenshot, ui_playtest_journey, and ui_fuzz_playtest.
func RegisterTools(srv *mcpcore.Server, drv PlayDriver, prefix string) error {
	if srv == nil {
		return fmt.Errorf("uiplay: nil mcpcore.Server")
	}
	if drv == nil {
		return fmt.Errorf("uiplay: nil PlayDriver")
	}
	name := func(base string) string { return prefix + base }

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        name("ui_list_widgets"),
		Description: "List visible UI widgets with bounds and automatic overlap/clipping visual bug findings.",
		InputSchema: schema.Object().Build(),
	}, func(ctx context.Context, _ json.RawMessage) (any, error) {
		widgets, dims, err := drv.ListWidgets(ctx)
		if err != nil {
			return nil, err
		}
		audited, issues := AuditWidgets(widgets, dims[0], dims[1])
		return map[string]any{
			"width":   dims[0],
			"height":  dims[1],
			"widgets": audited,
			"issues":  issues,
		}, nil
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        name("ui_click"),
		Description: "Click a UI widget by ID/label or explicit (x, y) pixel coordinates and return pixel diff + visual audit.",
		InputSchema: schema.Object().
			String("widget", "Target widget ID or label substring").
			Integer("x", "Target X pixel coordinate").
			Integer("y", "Target Y pixel coordinate").
			String("button", "Mouse button", schema.Enum("left", "right", "middle"), schema.Default("left")).
			Boolean("double", "Perform a double-click").
			Array("modifiers", "Modifier keys", schema.StringItems()).
			String("screenshot_path", "Optional .png output path").
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		var req ClickRequest
		if len(args) > 0 {
			if err := json.Unmarshal(args, &req); err != nil {
				return nil, fmt.Errorf("ui_click invalid args: %w", err)
			}
		}
		return drv.Click(ctx, req)
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        name("ui_swipe"),
		Description: "Drag/swipe across a canvas, slider, gizmo, or splitter using interpolated pointer moves.",
		InputSchema: schema.Object().
			String("from_widget", "Start widget ID or label").
			String("to_widget", "End widget ID or label").
			Integer("x1", "Start X pixel").
			Integer("y1", "Start Y pixel").
			Integer("x2", "End X pixel").
			Integer("y2", "End Y pixel").
			Integer("offset_x", "Relative X drag delta [px]").
			Integer("offset_y", "Relative Y drag delta [px]").
			Integer("steps", "Interpolated drag steps", schema.Min(2), schema.Max(120), schema.Default(10)).
			String("button", "Mouse button", schema.Enum("left", "right", "middle"), schema.Default("left")).
			Array("modifiers", "Modifier keys", schema.StringItems()).
			String("screenshot_path", "Optional .png output path").
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		var req SwipeRequest
		if len(args) > 0 {
			if err := json.Unmarshal(args, &req); err != nil {
				return nil, fmt.Errorf("ui_swipe invalid args: %w", err)
			}
		}
		return drv.Swipe(ctx, req)
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        name("ui_scroll"),
		Description: "Inject a mouse wheel scroll/zoom event at (x, y) or a widget center.",
		InputSchema: schema.Object().
			String("widget", "Target widget ID or label").
			Integer("x", "Target X pixel").
			Integer("y", "Target Y pixel").
			Number("dx", "Horizontal scroll delta").
			Number("dy", "Vertical scroll delta", schema.IsRequired()).
			Array("modifiers", "Modifier keys", schema.StringItems()).
			String("screenshot_path", "Optional .png output path").
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		var req ScrollRequest
		if len(args) > 0 {
			if err := json.Unmarshal(args, &req); err != nil {
				return nil, fmt.Errorf("ui_scroll invalid args: %w", err)
			}
		}
		return drv.Scroll(ctx, req)
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        name("ui_type"),
		Description: "Type text into the focused input (optionally clicking widget first and pressing Enter).",
		InputSchema: schema.Object().
			String("widget", "Optional widget ID/label to click-focus first").
			String("text", "Text to type", schema.IsRequired()).
			Boolean("submit", "Press Enter after typing").
			String("screenshot_path", "Optional .png output path").
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		var req TypeRequest
		if len(args) > 0 {
			if err := json.Unmarshal(args, &req); err != nil {
				return nil, fmt.Errorf("ui_type invalid args: %w", err)
			}
		}
		return drv.Type(ctx, req)
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        name("ui_key"),
		Description: "Press a key or keyboard shortcut (e.g. Ctrl+K, Ctrl+Z, Escape, Enter, Tab).",
		InputSchema: schema.Object().
			String("key", "Key name or chord (e.g. Ctrl+Z, Escape, Enter)", schema.IsRequired()).
			Array("modifiers", "Additional modifier keys", schema.StringItems()).
			String("screenshot_path", "Optional .png output path").
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		var req KeyRequest
		if len(args) > 0 {
			if err := json.Unmarshal(args, &req); err != nil {
				return nil, fmt.Errorf("ui_key invalid args: %w", err)
			}
		}
		return drv.Key(ctx, req)
	}); err != nil {
		return err
	}

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        name("ui_screenshot"),
		Description: "Capture the live viewport PNG and run the full visual bug audit.",
		InputSchema: schema.Object().
			String("out_path", "Optional safe .png destination path").
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		var req ScreenshotRequest
		if len(args) > 0 {
			if err := json.Unmarshal(args, &req); err != nil {
				return nil, fmt.Errorf("ui_screenshot invalid args: %w", err)
			}
		}
		return drv.Screenshot(ctx, req)
	}); err != nil {
		return err
	}

	stepSchema := schema.Object().
		String("name", "Optional step label").
		String("action", "Step action", schema.IsRequired(), schema.Enum(
			"click", "swipe", "scroll", "type", "key", "screenshot", "assert_widget", "assert_no_issues",
		)).
		String("widget", "Target widget ID or label").
		String("from_widget", "Swipe start widget").
		String("to_widget", "Swipe end widget").
		Integer("x", "X pixel").
		Integer("y", "Y pixel").
		Integer("x1", "Swipe X1").
		Integer("y1", "Swipe Y1").
		Integer("x2", "Swipe X2").
		Integer("y2", "Swipe Y2").
		Integer("offset_x", "Relative X offset").
		Integer("offset_y", "Relative Y offset").
		Integer("steps", "Swipe steps").
		Number("dx", "Scroll DX").
		Number("dy", "Scroll DY").
		String("text", "Text to type").
		String("key", "Key chord").
		Boolean("submit", "Press Enter after typing").
		Boolean("require_changed", "Fail step if ChangedPixels == 0").
		String("out_path", "Optional .png output path")

	if err := srv.RegisterTool(mcpcore.ToolSpec{
		Name:        name("ui_playtest_journey"),
		Description: "Execute an ordered multi-step GUI user journey and return step outcomes and visual bug findings.",
		InputSchema: schema.Object().
			Array("steps", "Ordered journey steps", schema.ObjectItems(stepSchema), schema.IsRequired(), schema.MinItems(1)).
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		var req struct {
			Steps []JourneyStep `json:"steps"`
		}
		if err := json.Unmarshal(args, &req); err != nil {
			return nil, fmt.Errorf("ui_playtest_journey invalid args: %w", err)
		}
		return drv.PlaytestJourney(ctx, req.Steps)
	}); err != nil {
		return err
	}

	return srv.RegisterTool(mcpcore.ToolSpec{
		Name:        name("ui_fuzz_playtest"),
		Description: "Automatically discover widgets, click/swipe/scroll/hotkey across viewports, recover panics, and return a structured visual bug report.",
		InputSchema: schema.Object().
			Integer("max_actions", "Maximum interactive actions per viewport", schema.Min(1), schema.Max(200), schema.Default(40)).
			Integer("swipe_steps", "Interpolated drag steps for canvas/slider swipes", schema.Min(2), schema.Max(60), schema.Default(6)).
			Boolean("include_scroll", "Also test mouse-wheel scrolling on canvas widgets", schema.Default(true)).
			Array("test_hotkeys", "Keyboard shortcuts to exercise", schema.StringItems()).
			Build(),
	}, func(ctx context.Context, args json.RawMessage) (any, error) {
		var cfg FuzzConfig
		if len(args) > 0 {
			if err := json.Unmarshal(args, &cfg); err != nil {
				return nil, fmt.Errorf("ui_fuzz_playtest invalid args: %w", err)
			}
		}
		return RunAdversarialPlaytest(ctx, drv, cfg)
	})
}
