package uiplay

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Resizer is optionally implemented by PlayDrivers that support live viewport resizing
// during adversarial multi-resolution playtesting.
type Resizer interface {
	Resize(width, height int)
}

// FuzzConfig controls RunAdversarialPlaytest behavior.
type FuzzConfig struct {
	MaxActions    int       `json:"max_actions,omitempty"`    // default 40 per viewport
	Viewports     [][2]int  `json:"viewports,omitempty"`      // default {{1440, 900}, {1024, 700}}
	TestHotkeys   []string  `json:"test_hotkeys,omitempty"`   // default Ctrl+Z, Ctrl+Y, Escape
	SwipeSteps    int       `json:"swipe_steps,omitempty"`    // default 6
	IncludeScroll *bool     `json:"include_scroll,omitempty"` // default true
}

// FuzzReport summarizes all panics, layout bugs, and non-responsive controls
// uncovered by RunAdversarialPlaytest.
type FuzzReport struct {
	OK                   bool          `json:"ok"`
	ActionsRun           int           `json:"actions_run"`
	WidgetsDiscovered    int           `json:"widgets_discovered"`
	ViewportsTested      [][2]int      `json:"viewports_tested"`
	Panics               []string      `json:"panics,omitempty"`
	NonResponsiveWidgets []string      `json:"non_responsive_widgets,omitempty"`
	Issues               []VisualIssue `json:"issues,omitempty"`
}

// RunAdversarialPlaytest automatically discovers interactive widgets across one or more
// viewports, clicks buttons/tabs, swipes canvases/sliders, scrolls, presses hotkeys,
// recovers any UI panics, and returns a structured FuzzReport.
func RunAdversarialPlaytest(ctx context.Context, drv PlayDriver, cfg FuzzConfig) (*FuzzReport, error) {
	if drv == nil {
		return nil, fmt.Errorf("uiplay: nil PlayDriver")
	}
	maxActions := cfg.MaxActions
	if maxActions <= 0 {
		maxActions = 40
	}
	swipeSteps := cfg.SwipeSteps
	if swipeSteps < 2 {
		swipeSteps = 6
	}
	includeScroll := true
	if cfg.IncludeScroll != nil {
		includeScroll = *cfg.IncludeScroll
	}
	hotkeys := cfg.TestHotkeys
	if len(hotkeys) == 0 {
		hotkeys = []string{"Ctrl+Z", "Ctrl+Y", "Escape"}
	}
	viewports := cfg.Viewports
	resizer, canResize := drv.(Resizer)
	if len(viewports) == 0 {
		if canResize {
			viewports = [][2]int{{1440, 900}, {1024, 700}}
		} else {
			viewports = [][2]int{{0, 0}}
		}
	} else if !canResize {
		viewports = viewports[:1]
	}

	rep := &FuzzReport{OK: true}
	issueSet := make(map[string]VisualIssue)
	nonRespSet := make(map[string]struct{})
	addIssue := func(iss VisualIssue) {
		key := iss.Severity + "|" + iss.Kind + "|" + iss.WidgetID + "|" + iss.Detail
		issueSet[key] = iss
		if iss.Severity == "error" {
			rep.OK = false
		}
	}
	safeCall := func(label string, fn func()) {
		defer func() {
			if r := recover(); r != nil {
				rep.OK = false
				rep.Panics = append(rep.Panics, fmt.Sprintf("%s: panic: %v", label, r))
			}
		}()
		fn()
	}

	for _, vp := range viewports {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if canResize && vp[0] >= 64 && vp[1] >= 64 {
			safeCall(fmt.Sprintf("resize(%dx%d)", vp[0], vp[1]), func() {
				resizer.Resize(vp[0], vp[1])
			})
		}

		var widgets []WidgetInfo
		var dims [2]int
		safeCall("list_widgets", func() {
			ws, d, err := drv.ListWidgets(ctx)
			if err != nil {
				addIssue(VisualIssue{Severity: "error", Kind: "DRIVER_ERROR", Detail: err.Error()})
				return
			}
			widgets, dims = ws, d
		})
		rep.ViewportsTested = append(rep.ViewportsTested, dims)
		if len(widgets) > rep.WidgetsDiscovered {
			rep.WidgetsDiscovered = len(widgets)
		}

		_, initIssues := AuditWidgets(widgets, dims[0], dims[1])
		for _, iss := range initIssues {
			addIssue(iss)
		}

		vpActions := 0
		for _, w := range widgets {
			if vpActions >= maxActions {
				break
			}
			if !w.Visible || !w.Enabled {
				continue
			}
			role := strings.ToLower(strings.TrimSpace(w.Role))
			switch role {
			case "button", "tab", "checkbox", "toggle", "dropdown", "menuitem":
				vpActions++
				rep.ActionsRun++
				safeCall("click("+w.ID+")", func() {
					res, err := drv.Click(ctx, ClickRequest{Widget: w.ID})
					if err != nil {
						addIssue(VisualIssue{Severity: "warning", Kind: "CLICK_ERROR", WidgetID: w.ID, Detail: err.Error()})
						return
					}
					for _, iss := range res.Issues {
						addIssue(iss)
						if iss.Kind == "NO_OP_INTERACTION" {
							nonRespSet[w.ID] = struct{}{}
						}
					}
				})
			case "canvas", "slider":
				vpActions++
				rep.ActionsRun++
				dx := max(12, w.Rect[2]/5)
				dy := 0
				if role == "canvas" {
					dy = max(12, w.Rect[3]/5)
				}
				safeCall("swipe("+w.ID+")", func() {
					res, err := drv.Swipe(ctx, SwipeRequest{
						FromWidget: w.ID,
						OffsetX:    dx,
						OffsetY:    dy,
						Steps:      swipeSteps,
					})
					if err != nil {
						addIssue(VisualIssue{Severity: "warning", Kind: "SWIPE_ERROR", WidgetID: w.ID, Detail: err.Error()})
						return
					}
					for _, iss := range res.Issues {
						addIssue(iss)
					}
				})
				if includeScroll && role == "canvas" && vpActions < maxActions {
					vpActions++
					rep.ActionsRun++
					safeCall("scroll("+w.ID+")", func() {
						res, err := drv.Scroll(ctx, ScrollRequest{Widget: w.ID, DY: -120})
						if err == nil && res != nil {
							for _, iss := range res.Issues {
								addIssue(iss)
							}
						}
					})
				}
			}
		}

		for _, hk := range hotkeys {
			if vpActions >= maxActions {
				break
			}
			vpActions++
			rep.ActionsRun++
			safeCall("key("+hk+")", func() {
				res, err := drv.Key(ctx, KeyRequest{Key: hk})
				if err == nil && res != nil {
					for _, iss := range res.Issues {
						addIssue(iss)
					}
				}
			})
		}

		safeCall("screenshot", func() {
			shot, err := drv.Screenshot(ctx, ScreenshotRequest{})
			if err == nil && shot != nil {
				for _, iss := range shot.Issues {
					addIssue(iss)
				}
			}
		})
	}

	keys := make([]string, 0, len(issueSet))
	for k := range issueSet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		rep.Issues = append(rep.Issues, issueSet[k])
	}
	for id := range nonRespSet {
		rep.NonResponsiveWidgets = append(rep.NonResponsiveWidgets, id)
	}
	sort.Strings(rep.NonResponsiveWidgets)
	return rep, nil
}
