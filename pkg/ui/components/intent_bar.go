package components

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/codemode/aero"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// IntentBarAction reports user interaction triggered during an IntentBar or
// EngineeringDiffCard frame.
type IntentBarAction uint8

const (
	IntentBarNone IntentBarAction = iota
	IntentBarSubmit
	IntentBarApply
	IntentBarUndo
	IntentBarDismiss
)

// ActionSubmitted is an alias for IntentBarSubmit for caller ergonomics.
const ActionSubmitted = IntentBarSubmit

const maxIntentHistoryEntries = 16

// IntentDiffActions holds retained Gio interaction state for LayoutEngineeringDiffCard.
type IntentDiffActions struct {
	ApplyClk       widget.Clickable
	UndoClk        widget.Clickable
	DismissClk     widget.Clickable
	ToolsToggleClk widget.Clickable
	TelemetryList  widget.List
	ToolsList      widget.List
	ExpandedTools  bool
}

// IntentBarState holds retained Gio interaction state for the Aero Intent Bar
// and its optional structured EngineeringDiffCard popover/panel.
type IntentBarState struct {
	Editor      widget.Editor
	Hint        string
	RunClk      widget.Clickable
	Busy        bool
	Card        *aero.EngineeringDiffCard
	DiffActions IntentDiffActions

	history    []string // newest at end, capped at maxIntentHistoryEntries (16)
	histCursor int      // len(history) means editing live draft
	histDraft  string
}

// Prompt returns the trimmed text currently entered in the Intent Bar editor.
func (s *IntentBarState) Prompt() string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(s.Editor.Text())
}

// RecordHistory appends prompt to the 16-entry prompt history ring buffer,
// deduplicating consecutive identical entries, and resets the history cursor.
func (s *IntentBarState) RecordHistory(prompt string) {
	if s == nil {
		return
	}
	p := strings.TrimSpace(prompt)
	if p == "" {
		return
	}
	if len(s.history) == 0 || s.history[len(s.history)-1] != p {
		s.history = append(s.history, p)
		if len(s.history) > maxIntentHistoryEntries {
			copy(s.history, s.history[len(s.history)-maxIntentHistoryEntries:])
			s.history = s.history[:maxIntentHistoryEntries]
		}
	}
	s.histCursor = len(s.history)
	s.histDraft = ""
}

// History returns a copy of the stored prompt history entries (oldest to newest).
func (s *IntentBarState) History() []string {
	if s == nil || len(s.history) == 0 {
		return nil
	}
	cp := make([]string, len(s.history))
	copy(cp, s.history)
	return cp
}

// HistoryPrev steps backward (Up arrow) through prompt history, preserving the
// live draft text on first entry.
func (s *IntentBarState) HistoryPrev() bool {
	if s == nil || len(s.history) == 0 {
		return false
	}
	if s.histCursor > len(s.history) {
		s.histCursor = len(s.history)
	}
	if s.histCursor == len(s.history) {
		s.histDraft = s.Editor.Text()
	}
	if s.histCursor <= 0 {
		return false
	}
	s.histCursor--
	s.Editor.SetText(s.history[s.histCursor])
	return true
}

// HistoryNext steps forward (Down arrow) through prompt history, restoring the
// live draft text when moving past the newest history entry.
func (s *IntentBarState) HistoryNext() bool {
	if s == nil || len(s.history) == 0 {
		return false
	}
	if s.histCursor >= len(s.history) {
		return false
	}
	s.histCursor++
	if s.histCursor == len(s.history) {
		s.Editor.SetText(s.histDraft)
		return true
	}
	s.Editor.SetText(s.history[s.histCursor])
	return true
}

// LayoutIntentBar renders the industrial CAD Aero Intent Bar (0-2dp corners,
// >=12sp typography, Precision Dark & Technical Daylight tokens) plus its
// EngineeringDiffCard when state.Card is non-nil.
func LayoutIntentBar(gtx layout.Context, th *theme.Theme, state *IntentBarState) (layout.Dimensions, IntentBarAction) {
	if th == nil || state == nil {
		return layout.Dimensions{}, IntentBarNone
	}
	state.Editor.SingleLine = true
	state.Editor.Submit = true

	action := IntentBarNone
	for {
		ev, ok := state.Editor.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit && !state.Busy && state.Prompt() != "" {
			state.RecordHistory(state.Prompt())
			action = IntentBarSubmit
		}
	}
	for state.RunClk.Clicked(gtx) {
		if !state.Busy && state.Prompt() != "" {
			state.RecordHistory(state.Prompt())
			action = IntentBarSubmit
		}
	}
	// Up/Down cycles 16-entry prompt history; Esc dismisses an unapplied diff card
	// or clears the editor text when no card is open.
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameUpArrow},
			key.Filter{Name: key.NameDownArrow},
			key.Filter{Name: key.NameEscape},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NameUpArrow:
			if gtx.Focused(&state.Editor) {
				state.HistoryPrev()
			}
		case key.NameDownArrow:
			if gtx.Focused(&state.Editor) {
				state.HistoryNext()
			}
		case key.NameEscape:
			if state.Card != nil && !state.Card.Applied {
				action = IntentBarDismiss
			} else if state.Editor.Len() > 0 {
				state.Editor.SetText("")
				state.histCursor = len(state.history)
				state.histDraft = ""
			}
		}
	}

	hint := state.Hint
	if hint == "" {
		hint = "Enter engineering intent (e.g. Mach 1.8, < 65 C, 0.2 mm)..."
	}

	// Strict Signal Orange budget: Run uses AccentPrimary only when no
	// unapplied EngineeringDiffCard is open (otherwise Apply owns the CTA).
	runPrimary := state.Card == nil || state.Card.Abstained || state.Card.Applied || state.Card.Undone

	var cardAction IntentBarAction
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentSurfaceBox(gtx, th.Pal.BgPanel, th.Pal.BorderSubtle, func(gtx layout.Context) layout.Dimensions {
				barH := gtx.Dp(unit.Dp(36))
				return HRow(gtx, barH, unit.Dp(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return intentTag(gtx, th, "AERO", th.Pal.BgElevated, th.Pal.BorderSubtle, th.Pal.TextSecondary)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return TextInput(gtx, th, &state.Editor, hint, TextInputOpts{
							TextSize: unit.Sp(12),
							HeightDp: unit.Dp(26),
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := "Run"
						if state.Busy {
							lbl = "Running"
						}
						disabled := state.Busy || state.Prompt() == ""
						return intentButton(gtx, th, &state.RunClk, lbl, runPrimary && !disabled, disabled)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if state.Card == nil {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				var d layout.Dimensions
				d, cardAction = LayoutEngineeringDiffCard(gtx, th, state.Card, &state.DiffActions)
				return d
			})
		}),
	)

	if cardAction != IntentBarNone {
		action = cardAction
	}
	return dims, action
}

// LayoutEngineeringDiffCard renders an auditable Before/After engineering diff
// card with parsed target bounds, tabular telemetry deltas, executed tool steps,
// and Apply (sole Signal Orange CTA) / Undo (neutral graphite) actions.
func LayoutEngineeringDiffCard(
	gtx layout.Context,
	th *theme.Theme,
	card *aero.EngineeringDiffCard,
	actions *IntentDiffActions,
) (layout.Dimensions, IntentBarAction) {
	if th == nil || card == nil || actions == nil {
		return layout.Dimensions{}, IntentBarNone
	}
	actions.TelemetryList.Axis = layout.Vertical
	actions.ToolsList.Axis = layout.Vertical

	action := IntentBarNone
	for actions.ApplyClk.Clicked(gtx) {
		if !card.Abstained && !card.Applied && !card.Undone {
			action = IntentBarApply
		}
	}
	for actions.UndoClk.Clicked(gtx) {
		if card.UndoFn != nil && !card.Undone {
			action = IntentBarUndo
		}
	}
	for actions.DismissClk.Clicked(gtx) {
		action = IntentBarDismiss
	}
	for actions.ToolsToggleClk.Clicked(gtx) {
		actions.ExpandedTools = !actions.ExpandedTools
	}

	dims := intentSurfaceBox(gtx, th.Pal.BgPanel, th.Pal.BorderStrong, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layoutDiffCardHeader(gtx, th, card)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return intentHairlineH(gtx, th.Pal.BorderSubtle)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !card.Abstained {
					return layout.Dimensions{}
				}
				return layoutDiffAbstainBanner(gtx, th, card.AbstainReason)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if len(card.Bounds) == 0 {
					return layout.Dimensions{}
				}
				return layoutDiffBoundsStrip(gtx, th, card.Bounds)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if len(card.Telemetry) == 0 {
					return layout.Dimensions{}
				}
				return layoutDiffTelemetryTable(gtx, th, &actions.TelemetryList, card.Telemetry)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if len(card.ToolsRun) == 0 {
					return layout.Dimensions{}
				}
				return layoutDiffToolsSection(gtx, th, actions, card.ToolsRun)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return intentHairlineH(gtx, th.Pal.BorderSubtle)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layoutDiffCardFooter(gtx, th, card, actions)
			}),
		)
	})
	return dims, action
}

func layoutDiffCardHeader(gtx layout.Context, th *theme.Theme, card *aero.EngineeringDiffCard) layout.Dimensions {
	h := gtx.Dp(unit.Dp(28))
	title := "ENGINEERING DIFF"
	titleCol := th.Pal.TextPrimary
	if card.Abstained {
		title = "INTENT ABSTAINED"
		titleCol = th.Pal.StatusCritical
	} else if card.GuardrailViolated {
		title = "ENGINEERING DIFF (GUARDRAIL WARN)"
		titleCol = th.Pal.StatusCaution
	}

	latencyText := formatLatencyUS(card.TotalUS)
	confText := fmt.Sprintf("%.0f%% conf", card.Confidence*100)
	stepsText := fmt.Sprintf("%d steps", len(card.ToolsRun))

	return HRow(gtx, h, unit.Dp(10),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := Label(th, title)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.Color = titleCol
			lbl.MaxLines = 1
			return CenteredText(gtx, th, h, layout.W, lbl)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentMonoCell(gtx, th, h, latencyText, th.Pal.TextSecondary)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentHairlineV(gtx, th.Pal.BorderSubtle, gtx.Dp(unit.Dp(14)))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentMonoCell(gtx, th, h, confText, th.Pal.TextSecondary)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentHairlineV(gtx, th.Pal.BorderSubtle, gtx.Dp(unit.Dp(14)))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentMonoCell(gtx, th, h, stepsText, th.Pal.TextSecondary)
		}),
	)
}

func layoutDiffAbstainBanner(gtx layout.Context, th *theme.Theme, reason string) layout.Dimensions {
	msg := strings.TrimSpace(reason)
	if msg == "" {
		msg = "Prompt is outside direct engineering intent scope; no changes applied."
	}
	return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10), Top: unit.Dp(8), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return intentSurfaceBox(gtx, th.Pal.BgElevated, th.Pal.StatusCritical, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := Label(th, msg)
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.StatusCritical
				return lbl.Layout(gtx, th)
			})
		})
	})
}

func layoutDiffBoundsStrip(gtx layout.Context, th *theme.Theme, bounds []aero.BoundTarget) layout.Dimensions {
	parts := make([]string, 0, len(bounds))
	allSatisfied := true
	for _, b := range bounds {
		parts = append(parts, fmt.Sprintf("%s %s", b.GoalName, b.TargetString()))
		if !b.Satisfied {
			allSatisfied = false
		}
	}
	summary := "Targets: " + strings.Join(parts, " | ")
	col := th.Pal.TextSecondary
	if !allSatisfied {
		col = th.Pal.StatusCaution
	}
	h := gtx.Dp(unit.Dp(24))
	return HRow(gtx, h, unit.Dp(10),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := Label(th, summary)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Typeface = font.Typeface("monospace")
			lbl.Color = col
			lbl.MaxLines = 1
			return CenteredText(gtx, th, h, layout.W, lbl)
		}),
	)
}

func layoutDiffTelemetryTable(
	gtx layout.Context,
	th *theme.Theme,
	list *widget.List,
	rows []aero.TelemetryDelta,
) layout.Dimensions {
	hdrH := gtx.Dp(unit.Dp(22))
	rowH := gtx.Dp(unit.Dp(24))
	maxListH := gtx.Dp(unit.Dp(168))
	wantH := len(rows) * rowH
	if wantH > maxListH {
		wantH = maxListH
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentRectFill(gtx, th.Pal.BgHeader, func(gtx layout.Context) layout.Dimensions {
				return HRow(gtx, hdrH, unit.Dp(10),
					layout.Flexed(0.28, func(gtx layout.Context) layout.Dimensions {
						return intentTableHdrCell(gtx, th, hdrH, "METRIC", layout.W)
					}),
					layout.Flexed(0.15, func(gtx layout.Context) layout.Dimensions {
						return intentTableHdrCell(gtx, th, hdrH, "BEFORE", layout.E)
					}),
					layout.Flexed(0.17, func(gtx layout.Context) layout.Dimensions {
						return intentTableHdrCell(gtx, th, hdrH, "AFTER", layout.E)
					}),
					layout.Flexed(0.14, func(gtx layout.Context) layout.Dimensions {
						return intentTableHdrCell(gtx, th, hdrH, "DELTA", layout.E)
					}),
					layout.Flexed(0.16, func(gtx layout.Context) layout.Dimensions {
						return intentTableHdrCell(gtx, th, hdrH, "TARGET", layout.E)
					}),
					layout.Flexed(0.10, func(gtx layout.Context) layout.Dimensions {
						return intentTableHdrCell(gtx, th, hdrH, "STATE", layout.E)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lgtx := gtx
			lgtx.Constraints.Max.Y = wantH
			lgtx.Constraints.Min.Y = 0
			return ScrollList(lgtx, th, list, len(rows), func(gtx layout.Context, idx int) layout.Dimensions {
				r := rows[idx]
				bg := th.Pal.BgPanel
				if idx%2 == 1 {
					bg = th.Pal.BgRowAlt
				}
				return intentRectFill(gtx, bg, func(gtx layout.Context) layout.Dimensions {
					afterStr := formatMetric(r.After, r.Unit)
					if r.Sigma > 0 {
						afterStr = fmt.Sprintf("%.3g +/- %.2g", r.After, r.Sigma)
					}
					deltaStr := fmt.Sprintf("%+.3g", r.Delta)
					stateStr := "PASS"
					stateCol := th.Pal.TextSecondary
					if !r.WithinTarget {
						stateStr = "WARN"
						stateCol = th.Pal.StatusCaution
					} else if r.Guardrail {
						stateStr = "LOCK"
						stateCol = th.Pal.TextSecondary
					}
					return HRow(gtx, rowH, unit.Dp(10),
						layout.Flexed(0.28, func(gtx layout.Context) layout.Dimensions {
							lbl := Label(th, r.Label)
							lbl.TextSize = unit.Sp(12)
							lbl.Color = th.Pal.TextPrimary
							lbl.MaxLines = 1
							return CenteredText(gtx, th, rowH, layout.W, lbl)
						}),
						layout.Flexed(0.15, func(gtx layout.Context) layout.Dimensions {
							return intentMonoAlignCell(gtx, th, rowH, formatMetric(r.Before, r.Unit), th.Pal.TextSecondary, layout.E)
						}),
						layout.Flexed(0.17, func(gtx layout.Context) layout.Dimensions {
							return intentMonoAlignCell(gtx, th, rowH, afterStr, th.Pal.TextPrimary, layout.E)
						}),
						layout.Flexed(0.14, func(gtx layout.Context) layout.Dimensions {
							return intentMonoAlignCell(gtx, th, rowH, deltaStr, th.Pal.TextPrimary, layout.E)
						}),
						layout.Flexed(0.16, func(gtx layout.Context) layout.Dimensions {
							tgt := r.TargetText
							if tgt == "" {
								tgt = "-"
							}
							return intentMonoAlignCell(gtx, th, rowH, tgt, th.Pal.TextMuted, layout.E)
						}),
						layout.Flexed(0.10, func(gtx layout.Context) layout.Dimensions {
							lbl := Label(th, stateStr)
							lbl.TextSize = unit.Sp(12)
							lbl.Font.Weight = font.SemiBold
							lbl.Color = stateCol
							lbl.MaxLines = 1
							return CenteredText(gtx, th, rowH, layout.E, lbl)
						}),
					)
				})
			})
		}),
	)
}

func layoutDiffToolsSection(
	gtx layout.Context,
	th *theme.Theme,
	actions *IntentDiffActions,
	steps []aero.DiffToolStep,
) layout.Dimensions {
	toggleH := gtx.Dp(unit.Dp(24))
	prefix := "+ "
	if actions.ExpandedTools {
		prefix = "- "
	}
	title := fmt.Sprintf("%sTools executed (%d)", prefix, len(steps))

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return actions.ToolsToggleClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return HRow(gtx, toggleH, unit.Dp(10),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := Label(th, title)
						lbl.TextSize = unit.Sp(12)
						lbl.Color = th.Pal.TextSecondary
						lbl.MaxLines = 1
						return CenteredText(gtx, th, toggleH, layout.W, lbl)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !actions.ExpandedTools {
				return layout.Dimensions{}
			}
			rowH := gtx.Dp(unit.Dp(22))
			maxH := gtx.Dp(unit.Dp(110))
			wantH := len(steps) * rowH
			if wantH > maxH {
				wantH = maxH
			}
			lgtx := gtx
			lgtx.Constraints.Max.Y = wantH
			lgtx.Constraints.Min.Y = 0
			return ScrollList(lgtx, th, &actions.ToolsList, len(steps), func(gtx layout.Context, idx int) layout.Dimensions {
				st := steps[idx]
				line := fmt.Sprintf("%d. %s %s (%.0f%%)", st.Step, st.ToolName, string(st.ArgsJSON), st.Confidence*100)
				return HRow(gtx, rowH, unit.Dp(14),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := Label(th, line)
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Typeface = font.Typeface("monospace")
						lbl.Color = th.Pal.TextMuted
						lbl.MaxLines = 1
						return CenteredText(gtx, th, rowH, layout.W, lbl)
					}),
				)
			})
		}),
	)
}

func layoutDiffCardFooter(
	gtx layout.Context,
	th *theme.Theme,
	card *aero.EngineeringDiffCard,
	actions *IntentDiffActions,
) layout.Dimensions {
	h := gtx.Dp(unit.Dp(36))
	statusText := "Ready to apply"
	switch {
	case card.Abstained:
		statusText = "No changes executed"
	case card.Undone:
		statusText = "Reverted to pre-run snapshot"
	case card.Applied:
		statusText = "Changes applied"
	}

	canApply := !card.Abstained && !card.Applied && !card.Undone
	canUndo := card.UndoFn != nil && !card.Undone

	return HRow(gtx, h, unit.Dp(10),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := Label(th, statusText)
			lbl.TextSize = unit.Sp(12)
			lbl.Color = th.Pal.TextSecondary
			lbl.MaxLines = 1
			return CenteredText(gtx, th, h, layout.W, lbl)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentButton(gtx, th, &actions.DismissClk, "Dismiss", false, false)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentButton(gtx, th, &actions.UndoClk, "Undo", false, !canUndo)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return intentButton(gtx, th, &actions.ApplyClk, "Apply", canApply, !canApply)
		}),
	)
}

func intentButton(
	gtx layout.Context,
	th *theme.Theme,
	clk *widget.Clickable,
	text string,
	primary bool,
	disabled bool,
) layout.Dimensions {
	bg := th.Pal.BgElevated
	border := th.Pal.BorderStrong
	fg := th.Pal.TextPrimary

	if primary {
		bg = th.Pal.AccentPrimary
		border = th.Pal.AccentPrimary
		if th.Dark {
			fg = withAlpha(th.Pal.BgWindow, 0xFF)
		} else {
			fg = withAlpha(th.Pal.BgElevated, 0xFF)
		}
	} else if clk.Hovered() && !disabled {
		bg = th.Pal.BgHover
	}
	if disabled {
		bg = th.Pal.BgPanel
		border = th.Pal.BorderSubtle
		fg = th.Pal.TextMuted
	}

	h := gtx.Dp(unit.Dp(26))
	r := themeRadiusPx(gtx, th.RadiusButton, unit.Dp(10), h*3, h)

	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		macro := op.Record(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints.Min = image.Point{}
		dims := layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
			lbl := Label(th, text)
			lbl.TextSize = unit.Sp(12)
			lbl.Font.Weight = font.SemiBold
			lbl.Color = fg
			lbl.MaxLines = 1
			return CenteredText(gtx, th, h, layout.Center, lbl)
		})
		call := macro.Stop()

		rect := image.Rect(0, 0, dims.Size.X, h)
		rr := clip.UniformRRect(rect, r)
		paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: rect.Max}
	})
}

func intentTag(gtx layout.Context, th *theme.Theme, text string, bg, border, fg color.NRGBA) layout.Dimensions {
	h := gtx.Dp(unit.Dp(20))
	r := h / 2
	macro := op.Record(gtx.Ops)
	tgtx := gtx
	tgtx.Constraints.Min = image.Point{}
	dims := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(tgtx, func(gtx layout.Context) layout.Dimensions {
		lbl := Label(th, text)
		lbl.TextSize = unit.Sp(12)
		lbl.Font.Weight = font.SemiBold
		lbl.Color = fg
		lbl.MaxLines = 1
		return CenteredText(gtx, th, h, layout.Center, lbl)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, dims.Size.X, h)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

func intentSurfaceBox(gtx layout.Context, bg, border color.NRGBA, body layout.Widget) layout.Dimensions {
	r := gtx.Dp(unit.Dp(12))
	macro := op.Record(gtx.Ops)
	dims := body(gtx)
	call := macro.Stop()

	w := max(dims.Size.X, gtx.Constraints.Min.X)
	rect := image.Rect(0, 0, w, dims.Size.Y)
	rr := clip.UniformRRect(rect, r)
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

func intentRectFill(gtx layout.Context, bg color.NRGBA, body layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := body(gtx)
	call := macro.Stop()

	w := max(dims.Size.X, gtx.Constraints.Min.X)
	rect := image.Rect(0, 0, w, dims.Size.Y)
	paint.FillShape(gtx.Ops, bg, clip.Rect(rect).Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

func intentHairlineH(gtx layout.Context, col color.NRGBA) layout.Dimensions {
	w := gtx.Constraints.Max.X
	if w <= 0 {
		w = gtx.Constraints.Min.X
	}
	rect := image.Rect(0, 0, w, 1)
	paint.FillShape(gtx.Ops, col, clip.Rect(rect).Op())
	return layout.Dimensions{Size: rect.Max}
}

func intentHairlineV(gtx layout.Context, col color.NRGBA, h int) layout.Dimensions {
	return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		rect := image.Rect(0, 0, 1, h)
		paint.FillShape(gtx.Ops, col, clip.Rect(rect).Op())
		return layout.Dimensions{Size: rect.Max}
	})
}

func intentTableHdrCell(gtx layout.Context, th *theme.Theme, h int, text string, align layout.Direction) layout.Dimensions {
	lbl := Label(th, text)
	lbl.TextSize = unit.Sp(12)
	lbl.Font.Weight = font.SemiBold
	lbl.Color = th.Pal.TextMuted
	lbl.MaxLines = 1
	return CenteredText(gtx, th, h, align, lbl)
}

func intentMonoCell(gtx layout.Context, th *theme.Theme, h int, text string, col color.NRGBA) layout.Dimensions {
	return intentMonoAlignCell(gtx, th, h, text, col, layout.W)
}

func intentMonoAlignCell(gtx layout.Context, th *theme.Theme, h int, text string, col color.NRGBA, align layout.Direction) layout.Dimensions {
	lbl := Label(th, text)
	lbl.TextSize = unit.Sp(12)
	lbl.Font.Typeface = font.Typeface("monospace")
	lbl.Color = col
	lbl.MaxLines = 1
	return CenteredText(gtx, th, h, align, lbl)
}

func formatLatencyUS(us float64) string {
	if us >= 1000 {
		return fmt.Sprintf("%.2f ms", us/1000.0)
	}
	return fmt.Sprintf("%.0f us", us)
}

func formatMetric(v float64, u string) string {
	if u == "" {
		return fmt.Sprintf("%.4g", v)
	}
	return fmt.Sprintf("%.4g %s", v, u)
}
