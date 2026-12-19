// Package plugins provides the shared Industrial CAD Plugins Manager dockable
// Gio panel for Nullpunkt desktop apps (Aperture, Trace, Keel, Camber).
package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/userplugin"
)

// Panel is a dockable Plugins Manager workbench panel backed by userplugin.Manager.
type Panel struct {
	mgr          *userplugin.Manager
	scaffoldDir  string
	exportDir    string
	onStatus     func(msg string)
	onInvalidate func()
	modelJSONFn  func() json.RawMessage

	mu            sync.Mutex
	runningCmds   map[string]bool
	pendingStatus []string

	searchEd     widget.Editor
	filterTab    int // 0=All, 1=Built-In, 2=User, 3=Enabled
	filterBtns   [4]widget.Clickable
	reloadBtn    widget.Clickable
	presetBtn    widget.Clickable
	scaffoldBtn  widget.Clickable
	toggleBtn    widget.Clickable
	runCmdBtn    widget.Clickable
	cmdBtns      []widget.Clickable
	cmdList      layout.List
	resetBtn     widget.Clickable
	list         widget.List
	paramList    widget.List
	rowClicks    []widget.Clickable
	paramDecBtns []widget.Clickable
	paramIncBtns []widget.Clickable
	selectedID   string
	lastStatus   string
	scaffoldSeq  int
	presetIdx    int
}

// NewPanel creates a Plugins Manager dock.Panel bound to mgr.
func NewPanel(mgr *userplugin.Manager, scaffoldDir string, onStatus func(msg string)) *Panel {
	p := &Panel{
		mgr:         mgr,
		scaffoldDir: scaffoldDir,
		onStatus:    onStatus,
		presetIdx:   defaultPresetIndex(mgr),
		runningCmds: make(map[string]bool),
	}
	p.searchEd.SingleLine = true
	p.list.Axis = layout.Vertical
	p.paramList.Axis = layout.Vertical
	return p
}

// SetModelJSONProvider attaches a callback supplying the live host model JSON
// snapshot passed into plugin commands when clicked in the Plugins Manager.
func (p *Panel) SetModelJSONProvider(fn func() json.RawMessage) {
	p.modelJSONFn = fn
}

// SetExportDir configures the directory where plugin ExportArtifacts returned
// by Run Command are safely written.
func (p *Panel) SetExportDir(dir string) {
	p.mu.Lock()
	p.exportDir = strings.TrimSpace(dir)
	p.mu.Unlock()
}

// SetInvalidate registers a host window invalidation callback invoked when
// background plugin commands finish so the UI redraws immediately.
func (p *Panel) SetInvalidate(fn func()) {
	p.mu.Lock()
	p.onInvalidate = fn
	p.mu.Unlock()
}

// IsCommandRunning reports whether (pluginID, cmdID) is currently executing in
// the background.
func (p *Panel) IsCommandRunning(pluginID, cmdID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runningCmds[pluginID+":"+cmdID]
}

// RunningCount returns the number of plugin commands currently executing
// asynchronously.
func (p *Panel) RunningCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.runningCmds)
}

// RunCommandAsync executes cmdID for pluginID off the UI thread without
// blocking Gio layout/events. Returns false if the manager is nil or the same
// (pluginID, cmdID) is already running.
func (p *Panel) RunCommandAsync(pluginID, cmdID string) bool {
	if p == nil || p.mgr == nil || strings.TrimSpace(pluginID) == "" || strings.TrimSpace(cmdID) == "" {
		return false
	}
	key := pluginID + ":" + cmdID
	p.mu.Lock()
	if p.runningCmds == nil {
		p.runningCmds = make(map[string]bool)
	}
	if p.runningCmds[key] {
		p.mu.Unlock()
		return false
	}
	p.runningCmds[key] = true
	p.mu.Unlock()

	var modelJSON json.RawMessage
	if p.modelJSONFn != nil {
		modelJSON = p.modelJSONFn()
	}
	p.setStatus("Running " + cmdID + "...")

	go func() {
		res, err := p.mgr.RunCommand(context.Background(), pluginID, cmdID, modelJSON, nil)
		var msg string
		if err != nil {
			msg = "Command failed: " + err.Error()
		} else if res != nil && res.Export != nil && strings.TrimSpace(res.Export.Filename) != "" {
			savedName, nBytes, wErr := p.writeExportArtifact(res.Export)
			if wErr != nil {
				msg = "Export failed: " + wErr.Error()
			} else {
				msg = fmt.Sprintf("Saved %s (%d bytes)", savedName, nBytes)
			}
		} else if res != nil {
			msg = fmt.Sprintf("Ran %s (%d logs, %d findings)", cmdID, len(res.Logs), len(res.Findings))
		} else {
			msg = fmt.Sprintf("Ran %s", cmdID)
		}

		p.mu.Lock()
		delete(p.runningCmds, key)
		p.lastStatus = msg
		p.pendingStatus = append(p.pendingStatus, msg)
		inv := p.onInvalidate
		p.mu.Unlock()

		if inv != nil {
			inv()
		}
	}()
	return true
}

// SetFilterTab selects the active filter tab (0=All, 1=Built-In, 2=User, 3=Enabled).
func (p *Panel) SetFilterTab(idx int) {
	if idx < 0 || idx > 3 {
		idx = 0
	}
	p.filterTab = idx
}

// FilterTab returns the active filter tab index.
func (p *Panel) FilterTab() int {
	return p.filterTab
}

func defaultPresetIndex(mgr *userplugin.Manager) int {
	want := "material-pack"
	if mgr != nil {
		switch strings.ToLower(strings.TrimSpace(mgr.AppID())) {
		case "aperture":
			want = "aero-check"
		case "trace":
			want = "pcb-drc-hook"
		}
	}
	presets := userplugin.AvailablePresets()
	for i := 0; i < len(presets); i++ {
		if presets[i] == want {
			return i
		}
	}
	return 0
}

// ID implements dock.Panel.
func (p *Panel) ID() dock.PanelID { return "plugins_manager" }

// Title implements dock.Panel.
func (p *Panel) Title() string { return "Plugins" }

// SelectedID returns the currently inspected plugin ID.
func (p *Panel) SelectedID() string { return p.selectedID }

// LastStatus returns the most recent action status message.
func (p *Panel) LastStatus() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastStatus
}

func (p *Panel) drainPendingStatus() {
	p.mu.Lock()
	if len(p.pendingStatus) == 0 {
		p.mu.Unlock()
		return
	}
	msgs := p.pendingStatus
	p.pendingStatus = nil
	p.mu.Unlock()
	if p.onStatus != nil {
		for _, msg := range msgs {
			p.onStatus(msg)
		}
	}
}

func (p *Panel) activePreset() string {
	presets := userplugin.AvailablePresets()
	if len(presets) == 0 {
		return "aero-check"
	}
	return presets[p.presetIdx%len(presets)]
}

func (p *Panel) setStatus(msg string) {
	p.mu.Lock()
	p.lastStatus = msg
	p.mu.Unlock()
	if p.onStatus != nil {
		p.onStatus(msg)
	}
}

// Layout renders the Plugins Manager panel in Industrial CAD styling.
func (p *Panel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	p.drainPendingStatus()
	if p.RunningCount() > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(50 * time.Millisecond)})
	}
	if p.mgr == nil {
		lbl := material.Body2(th.Mat, "Plugin manager unavailable")
		lbl.Color = th.Pal.TextMuted
		lbl.TextSize = unit.Sp(12)
		return layout.UniformInset(unit.Dp(12)).Layout(gtx, lbl.Layout)
	}

	if p.reloadBtn.Clicked(gtx) {
		if err := p.mgr.Reload(); err != nil {
			p.setStatus("Reload failed: " + err.Error())
		} else {
			p.setStatus(fmt.Sprintf("Reloaded %d plugins", len(p.mgr.List())))
		}
	}
	if p.presetBtn.Clicked(gtx) {
		presets := userplugin.AvailablePresets()
		if len(presets) > 0 {
			p.presetIdx = (p.presetIdx + 1) % len(presets)
		}
	}
	if p.scaffoldBtn.Clicked(gtx) && p.scaffoldDir != "" {
		p.scaffoldSeq++
		preset := p.activePreset()
		id := fmt.Sprintf("%s-%d", preset, p.scaffoldSeq)
		if _, err := p.mgr.ScaffoldPreset(p.scaffoldDir, id, preset); err != nil {
			p.setStatus("Scaffold failed: " + err.Error())
		} else {
			_ = p.mgr.Reload()
			p.selectedID = id
			p.setStatus("Scaffolded " + id + " (" + preset + ")")
		}
	}

	all := p.mgr.List()
	query := strings.ToLower(strings.TrimSpace(p.searchEd.Text()))
	filtered := make([]userplugin.PluginRecord, 0, len(all))
	for i := 0; i < len(all); i++ {
		rec := all[i]
		if !p.matchesFilterTab(rec) {
			continue
		}
		if query == "" ||
			strings.Contains(strings.ToLower(rec.Manifest.ID), query) ||
			strings.Contains(strings.ToLower(rec.Manifest.Name), query) ||
			strings.Contains(strings.ToLower(string(rec.Manifest.Runtime)), query) {
			filtered = append(filtered, rec)
		}
	}
	selectedVisible := false
	for i := 0; i < len(filtered); i++ {
		if filtered[i].Manifest.ID == p.selectedID {
			selectedVisible = true
			break
		}
	}
	if !selectedVisible {
		if len(filtered) > 0 {
			p.selectedID = filtered[0].Manifest.ID
		} else {
			p.selectedID = ""
		}
	}

	for len(p.rowClicks) < len(filtered) {
		p.rowClicks = append(p.rowClicks, widget.Clickable{})
	}
	for i := 0; i < len(filtered); i++ {
		if p.rowClicks[i].Clicked(gtx) {
			p.selectedID = filtered[i].Manifest.ID
		}
	}

	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Op())

	return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.layoutToolbar(gtx, th, len(all))
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.layoutSearchBox(gtx, th)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.layoutFilterStrip(gtx, th)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Flexed(0.36, func(gtx layout.Context) layout.Dimensions {
				return p.layoutPluginList(gtx, th, filtered)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Flexed(0.64, func(gtx layout.Context) layout.Dimensions {
				return p.layoutInspector(gtx, th)
			}),
		)
	})
}

func (p *Panel) layoutToolbar(gtx layout.Context, th *theme.Theme, count int) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body1(th.Mat, fmt.Sprintf("USER PLUGINS (%d)", count))
			lbl.Color = th.Pal.TextPrimary
			lbl.TextSize = unit.Sp(13)
			lbl.Font.Weight = font.Bold
			return lbl.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutButton(gtx, th, &p.reloadBtn, "Reload", false)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutButton(gtx, th, &p.presetBtn, "Preset: "+p.activePreset(), false)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutButton(gtx, th, &p.scaffoldBtn, "+ Scaffold", true)
		}),
	)
}

func (p *Panel) layoutSearchBox(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	components.TrackEditorFocus(gtx, &p.searchEd)
	ed := material.Editor(th.Mat, &p.searchEd, "Filter plugins by ID, name, or runtime...")
	ed.Color = th.Pal.TextPrimary
	ed.HintColor = th.Pal.TextMuted
	ed.TextSize = unit.Sp(12)
	return drawBox(gtx, th.Pal.BgCanvas, th.Pal.BorderSubtle, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, ed.Layout)
	})
}

func (p *Panel) layoutFilterStrip(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	labels := []string{"All", "Built-In", "User", "Enabled"}
	return components.SegmentedControl(gtx, th, labels, p.filterTab, p.filterBtns[:], components.SegmentedOpts{HeightDp: unit.Dp(26)}, func(idx int) {
		p.filterTab = idx
	})
}

func (p *Panel) matchesFilterTab(rec userplugin.PluginRecord) bool {
	switch p.filterTab {
	case 1:
		return rec.Manifest.Runtime == userplugin.RuntimeBuiltin
	case 2:
		return rec.Manifest.Runtime != userplugin.RuntimeBuiltin
	case 3:
		return rec.Enabled
	default:
		return true
	}
}

func (p *Panel) layoutPluginList(gtx layout.Context, th *theme.Theme, items []userplugin.PluginRecord) layout.Dimensions {
	if len(items) == 0 {
		lbl := material.Body2(th.Mat, "No plugins discovered. Pick a preset and click + Scaffold.")
		lbl.Color = th.Pal.TextMuted
		lbl.TextSize = unit.Sp(12)
		return layout.UniformInset(unit.Dp(8)).Layout(gtx, lbl.Layout)
	}
	return material.List(th.Mat, &p.list).Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
		rec := items[i]
		selected := rec.Manifest.ID == p.selectedID
		bg := th.Pal.BgPanel
		if selected {
			bg = th.Pal.BgSelection
		}
		border := th.Pal.BorderSubtle
		if selected {
			border = th.Pal.AccentPrimary
		}
		statusLabel := "DISABLED"
		statusCol := th.Pal.TextMuted
		if rec.LoadError != "" {
			statusLabel = "ERROR"
			statusCol = th.Pal.StatusCritical
		} else if rec.Enabled {
			statusLabel = "ENABLED"
			statusCol = th.Pal.TextPrimary
		}
		return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return p.rowClicks[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return drawBox(gtx, bg, border, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Body2(th.Mat, fmt.Sprintf("%s  v%s  [%s]", rec.Manifest.Name, rec.Manifest.Version, rec.Manifest.Runtime))
								lbl.Color = th.Pal.TextPrimary
								lbl.TextSize = unit.Sp(12)
								return lbl.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								st := material.Body2(th.Mat, statusLabel)
								st.Color = statusCol
								st.TextSize = unit.Sp(12)
								st.Font.Weight = font.Bold
								return st.Layout(gtx)
							}),
						)
					})
				})
			})
		})
	})
}

func (p *Panel) layoutInspector(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	rec, ok := p.mgr.Get(p.selectedID)
	if !ok {
		return layout.Dimensions{}
	}
	if p.toggleBtn.Clicked(gtx) {
		if rec.Enabled {
			if err := p.mgr.Disable(rec.Manifest.ID); err != nil {
				p.setStatus("Disable failed: " + err.Error())
			} else {
				p.setStatus("Disabled " + rec.Manifest.ID)
			}
		} else {
			if err := p.mgr.Enable(rec.Manifest.ID); err != nil {
				p.setStatus("Enable failed: " + err.Error())
			} else {
				p.setStatus("Enabled " + rec.Manifest.ID)
			}
		}
		rec, _ = p.mgr.Get(p.selectedID)
	}
	if len(p.cmdBtns) < len(rec.Manifest.Commands) {
		grown := make([]widget.Clickable, len(rec.Manifest.Commands))
		copy(grown, p.cmdBtns)
		p.cmdBtns = grown
	}
	if p.runCmdBtn.Clicked(gtx) && len(rec.Manifest.Commands) > 0 {
		p.RunCommandAsync(rec.Manifest.ID, rec.Manifest.Commands[0].ID)
		gtx.Execute(op.InvalidateCmd{})
	}
	for ci, cmd := range rec.Manifest.Commands {
		if p.cmdBtns[ci].Clicked(gtx) {
			p.RunCommandAsync(rec.Manifest.ID, cmd.ID)
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if p.resetBtn.Clicked(gtx) && len(rec.Manifest.Params) > 0 {
		if err := p.mgr.ResetParams(rec.Manifest.ID); err != nil {
			p.setStatus("Reset failed: " + err.Error())
		} else {
			p.setStatus("Reset params for " + rec.Manifest.ID)
		}
	}

	toggleLabel := "Enable"
	if rec.Enabled {
		toggleLabel = "Disable"
	}
	shaText := "unpinned"
	if rec.Manifest.SHA256 != "" {
		shaText = rec.Manifest.SHA256[:min(16, len(rec.Manifest.SHA256))] + "..."
	}
	hookLabels := make([]string, 0, len(rec.Manifest.Hooks))
	for i := 0; i < len(rec.Manifest.Hooks); i++ {
		h := rec.Manifest.Hooks[i]
		hookLabels = append(hookLabels, fmt.Sprintf("%s → %s", h.Event, h.Command))
	}
	hooksText := "none"
	if len(hookLabels) > 0 {
		hooksText = strings.Join(hookLabels, ", ")
	}
	var summary string
	if rec.Manifest.Runtime == userplugin.RuntimeBuiltin {
		summary = fmt.Sprintf("ID: %s | Runtime: builtin (first-party) | Hooks: %s",
			rec.Manifest.ID, hooksText)
	} else {
		summary = fmt.Sprintf("ID: %s | Entry: %s | SHA256: %s | Hooks: %s",
			rec.Manifest.ID, rec.Manifest.Entrypoint, shaText, hooksText)
	}
	desc := strings.TrimSpace(rec.Manifest.Description)
	contributesText := ""
	if len(rec.Contributes) > 0 {
		contributesText = "Workspaces: " + strings.Join(rec.Contributes, ", ")
	}

	paramVals, _ := p.mgr.GetParams(rec.Manifest.ID)
	for len(p.paramDecBtns) < len(rec.Manifest.Params) {
		p.paramDecBtns = append(p.paramDecBtns, widget.Clickable{})
		p.paramIncBtns = append(p.paramIncBtns, widget.Clickable{})
	}

	actions := []layout.FlexChild{
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Body2(th.Mat, rec.Manifest.Name)
			lbl.Color = th.Pal.TextPrimary
			lbl.TextSize = unit.Sp(13)
			lbl.Font.Weight = font.Bold
			return lbl.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutButton(gtx, th, &p.toggleBtn, toggleLabel, false)
		}),
	}
	if len(rec.Manifest.Commands) == 1 {
		cmdID := rec.Manifest.Commands[0].ID
		btnLabel := "Run Command"
		if p.IsCommandRunning(rec.Manifest.ID, cmdID) {
			btnLabel = "Running..."
		}
		actions = append(actions,
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layoutButton(gtx, th, &p.runCmdBtn, btnLabel, false)
			}),
		)
	} else if len(rec.Manifest.Commands) > 1 {
		cmds := rec.Manifest.Commands
		pluginID := rec.Manifest.ID
		actions = append(actions,
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				p.cmdList.Axis = layout.Horizontal
				return p.cmdList.Layout(gtx, len(cmds), func(gtx layout.Context, idx int) layout.Dimensions {
					cmd := cmds[idx]
					btnLabel := strings.TrimSpace(cmd.Title)
					if btnLabel == "" {
						btnLabel = cmd.ID
					}
					if p.IsCommandRunning(pluginID, cmd.ID) {
						btnLabel = "Running " + btnLabel + "..."
					}
					inset := layout.Inset{}
					if idx > 0 {
						inset.Left = unit.Dp(6)
					}
					return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layoutButton(gtx, th, &p.cmdBtns[idx], btnLabel, false)
					})
				})
			}),
		)
	}
	if len(rec.Manifest.Params) > 0 {
		actions = append(actions,
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layoutButton(gtx, th, &p.resetBtn, "Reset", false)
			}),
		)
	}

	return drawBox(gtx, th.Pal.BgHeader, th.Pal.BorderSubtle, func(gtx layout.Context) layout.Dimensions {
		return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, actions...)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, summary)
					lbl.Color = th.Pal.TextSecondary
					lbl.TextSize = unit.Sp(12)
					return lbl.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if desc == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, desc)
						lbl.Color = th.Pal.TextSecondary
						lbl.TextSize = unit.Sp(12)
						return lbl.Layout(gtx)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if contributesText == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, contributesText)
						lbl.Color = th.Pal.TextPrimary
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Weight = font.Medium
						return lbl.Layout(gtx)
					})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return p.layoutParamRows(gtx, th, rec, paramVals)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					msg := p.LastStatus()
					if rec.LoadError != "" {
						msg = "Load Error: " + rec.LoadError
					}
					if msg == "" {
						return layout.Dimensions{}
					}
					lbl := material.Body2(th.Mat, msg)
					lbl.Color = th.Pal.TextMuted
					lbl.TextSize = unit.Sp(12)
					return lbl.Layout(gtx)
				}),
			)
		})
	})
}

func (p *Panel) layoutParamRows(gtx layout.Context, th *theme.Theme, rec userplugin.PluginRecord, vals map[string]any) layout.Dimensions {
	specs := rec.Manifest.Params
	if len(specs) == 0 {
		return layout.Dimensions{}
	}
	return material.List(th.Mat, &p.paramList).Layout(gtx, len(specs), func(gtx layout.Context, i int) layout.Dimensions {
		sp := specs[i]
		cur := vals[sp.Key]
		label := sp.Label
		if label == "" {
			label = sp.Key
		}

		switch sp.Type {
		case userplugin.ParamBool:
			b, _ := cur.(bool)
			if p.paramIncBtns[i].Clicked(gtx) {
				_ = p.mgr.SetParam(rec.Manifest.ID, sp.Key, !b)
				b = !b
			}
			state := "OFF"
			if b {
				state = "ON"
			}
			return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, label)
						l.Color = th.Pal.TextSecondary
						l.TextSize = unit.Sp(12)
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layoutButton(gtx, th, &p.paramIncBtns[i], state, false)
					}),
				)
			})

		case userplugin.ParamEnum:
			s, _ := cur.(string)
			if p.paramIncBtns[i].Clicked(gtx) && len(sp.Options) > 0 {
				next := sp.Options[0]
				for oi := 0; oi < len(sp.Options); oi++ {
					if sp.Options[oi] == s {
						next = sp.Options[(oi+1)%len(sp.Options)]
						break
					}
				}
				_ = p.mgr.SetParam(rec.Manifest.ID, sp.Key, next)
				s = next
			}
			return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, label)
						l.Color = th.Pal.TextSecondary
						l.TextSize = unit.Sp(12)
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layoutButton(gtx, th, &p.paramIncBtns[i], s, false)
					}),
				)
			})

		case userplugin.ParamNumber:
			f, _ := cur.(float64)
			step := 1.0
			if sp.Max != nil && sp.Min != nil && (*sp.Max-*sp.Min) <= 5.0 {
				step = 0.05
			}
			if p.paramDecBtns[i].Clicked(gtx) {
				_ = p.mgr.SetParam(rec.Manifest.ID, sp.Key, f-step)
				f -= step
			}
			if p.paramIncBtns[i].Clicked(gtx) {
				_ = p.mgr.SetParam(rec.Manifest.ID, sp.Key, f+step)
				f += step
			}
			return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th.Mat, fmt.Sprintf("%s: %.2f", label, f))
						l.Color = th.Pal.TextSecondary
						l.TextSize = unit.Sp(12)
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layoutButton(gtx, th, &p.paramDecBtns[i], "-", false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layoutButton(gtx, th, &p.paramIncBtns[i], "+", false)
					}),
				)
			})

		default:
			return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th.Mat, fmt.Sprintf("%s: %v", label, cur))
				l.Color = th.Pal.TextSecondary
				l.TextSize = unit.Sp(12)
				return l.Layout(gtx)
			})
		}
	})
}

func layoutButton(gtx layout.Context, th *theme.Theme, btn *widget.Clickable, text string, primary bool) layout.Dimensions {
	bg := th.Pal.BgElevated
	fg := th.Pal.TextPrimary
	border := th.Pal.BorderSubtle
	weight := font.Normal
	if primary {
		bg = th.Pal.AccentPrimary
		border = th.Pal.AccentPrimary
		weight = font.SemiBold
		if th.Dark {
			fg = color.NRGBA{R: 0x11, G: 0x12, B: 0x13, A: 0xFF}
		} else {
			fg = color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
		}
	}
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		btn.Update(gtx)
		if !primary && btn.Hovered() {
			bg = th.Pal.BgHover
			border = th.Pal.BorderStrong
		}
		dims := drawBox(gtx, bg, border, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, text)
				lbl.Color = fg
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Weight = weight
				return lbl.Layout(gtx)
			})
		})
		st := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		st.Pop()
		return dims
	})
}

func (p *Panel) writeExportArtifact(art *userplugin.ExportArtifact) (string, int, error) {
	if art == nil {
		return "", 0, fmt.Errorf("nil export artifact")
	}
	rawName := strings.TrimSpace(art.Filename)
	if rawName == "" || strings.ContainsRune(rawName, 0) {
		return "", 0, fmt.Errorf("invalid export filename")
	}
	base := filepath.Base(strings.ReplaceAll(rawName, "\\", "/"))
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
		return "", 0, fmt.Errorf("unsafe export filename %q", art.Filename)
	}
	p.mu.Lock()
	dir := p.exportDir
	p.mu.Unlock()
	if dir == "" {
		dir = p.scaffoldDir
	}
	if dir == "" {
		return "", 0, fmt.Errorf("no export directory configured")
	}
	if _, err := safeio.EnsureSafeDir(dir); err != nil {
		return "", 0, fmt.Errorf("prepare export dir: %w", err)
	}
	payload := []byte(art.Content)
	outPath := filepath.Join(dir, base)
	if err := safeio.WriteFileAtomic(outPath, payload, 0o600); err != nil {
		return "", 0, err
	}
	return base, len(payload), nil
}

func drawBox(gtx layout.Context, bg, border color.NRGBA, inner layout.Widget) layout.Dimensions {
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			r := clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(unit.Dp(2)))
			paint.FillShape(gtx.Ops, bg, r.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, border, clip.Stroke{Path: r.Path(gtx.Ops), Width: 1}.Op())
			return layout.Dimensions{Size: sz}
		},
		inner,
	)
}
