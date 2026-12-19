package systems

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/appmesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/controller"
	"github.com/NullPunktsystems/Gongjang-core/pkg/hwproto"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/plot"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/charts"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// IronBirdSource supplies live board/mesh telemetry, hardware control APIs,
// and optional firmware/peer-app hooks to IronBirdPanel.
type IronBirdSource struct {
	Title          string
	MeshNode       *appmesh.Node
	Telemetry      func() MeshTelemetry
	ControlAPIs    func() []hwproto.HardwareControlAPI
	BuildFirmware  func(prog *controller.Program) (*hwproto.FirmwareBundle, error)
	OnEditPCB      func()
	OnInspectWire  func()
	OnSyncBoard    func()
	OnPushEnv      func()
	OnLog          func(tag, msg string)
	ExportPrefix   string
}

// IronBirdPanel implements a generic Industrial Hardware Bus API, Iron-Bird
// Co-Simulation Bench, AppMesh Telemetry, and C99 HAL Firmware Studio panel.
type IronBirdPanel struct {
	src IronBirdSource

	activeSubTab int // 0=Hardware Bus APIs, 1=Controller & Iron-Bird, 2=C99 Firmware HAL
	subTabClicks [3]widget.Clickable

	filterIdx    int // 0=All, 1=Propulsion, 2=Fluid/Valves, 3=Actuators, 4=Avionics/Control
	filterClicks [5]widget.Clickable

	scenarioIdx    int
	scenarioClicks [5]widget.Clickable

	traceIdx    int // 0=Pitch Tracking, 1=28V Bus Voltage, 2=Board Temp & Current
	traceClicks [3]widget.Clickable

	scriptEditor widget.Editor
	scriptInit   bool

	btnRunBench       widget.Clickable
	btnResetCode      widget.Clickable
	btnExportC99      widget.Clickable
	btnWriteDisk      widget.Clickable
	btnEditPCB        widget.Clickable
	btnInspectHarness widget.Clickable
	btnSyncBoard      widget.Clickable
	btnPushEnv        widget.Clickable

	list widget.List

	lastSyncedBoardSeq uint64
	lastBench          *controller.BenchReport
	lastBenchErr       string
	lastExportPath     string
	lastExportErr      string
	lastFirmware       *hwproto.FirmwareBundle

	chartStates [3]charts.State
}

var ironBirdScenarios = []struct {
	label string
	id    string
}{
	{"Multi-Axis", "multi_axis_check"},
	{"Step Pitch", "step_pitch"},
	{"Step Roll", "step_roll"},
	{"Flap Sweep", "flap_sweep"},
	{"Brownout", "brownout_stress"},
}

// NewIronBirdPanel constructs an IronBirdPanel wired to Gongjang-core's
// controller, mechatronics, hwproto, appmesh, and GPU charts packages.
func NewIronBirdPanel(src IronBirdSource) *IronBirdPanel {
	if src.Title == "" {
		src.Title = "Iron-Bird & Bus Studio"
	}
	if src.ExportPrefix == "" {
		src.ExportPrefix = "gongjang_firmware_"
	}
	p := &IronBirdPanel{
		src:  src,
		list: widget.List{List: layout.List{Axis: layout.Vertical}},
	}
	p.ensureInitialized()
	return p
}

// ID implements dock.Panel.
func (p *IronBirdPanel) ID() dock.PanelID { return "ironbird_bus" }

// Title implements dock.Panel.
func (p *IronBirdPanel) Title() string { return p.src.Title }

// SetActiveSubTab selects sub-tab 0 (Bus APIs), 1 (Iron-Bird), or 2 (C99 HAL).
func (p *IronBirdPanel) SetActiveSubTab(idx int) {
	if idx < 0 || idx > 2 {
		return
	}
	p.ensureInitialized()
	p.activeSubTab = idx
	if idx == 2 {
		_, _ = p.buildCurrentFirmware()
	}
}

func (p *IronBirdPanel) ensureInitialized() {
	if !p.scriptInit {
		p.scriptEditor.SingleLine = false
		p.scriptEditor.Submit = false
		p.scriptEditor.SetText(controller.DefaultControlScript())
		p.scriptInit = true
		p.runIronBirdNow()
	}
}

// RunIronBird executes the current controller script against the mounted
// .np-board and kinematic actuators and stores the oscilloscope trace.
func (p *IronBirdPanel) RunIronBird() (*controller.BenchReport, error) {
	p.ensureInitialized()
	p.runIronBirdNow()
	if p.lastBenchErr != "" {
		return nil, fmt.Errorf("%s", p.lastBenchErr)
	}
	return p.lastBench, nil
}

// LastBenchReport returns the most recent Iron-Bird bench simulation report.
func (p *IronBirdPanel) LastBenchReport() *controller.BenchReport {
	return p.lastBench
}

// ExportFirmwareToDir writes np_hw_hal.h and np_vehicle_firmware.c to dir
// (or a temporary directory if dir is empty) and returns the output path.
func (p *IronBirdPanel) ExportFirmwareToDir(dir string) (string, error) {
	p.ensureInitialized()
	fw, err := p.buildCurrentFirmware()
	if err != nil {
		p.lastExportErr = err.Error()
		return "", err
	}
	if strings.TrimSpace(dir) == "" {
		tel := p.currentTelemetry()
		safeID := sanitizeFilenameToken(tel.Board.ID)
		dir = filepath.Join(os.TempDir(), p.src.ExportPrefix+safeID)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		p.lastExportErr = err.Error()
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "np_hw_hal.h"), []byte(fw.DriverHeader), 0o600); err != nil {
		p.lastExportErr = err.Error()
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "np_vehicle_firmware.c"), []byte(fw.FirmwareC), 0o600); err != nil {
		p.lastExportErr = err.Error()
		return "", err
	}
	p.lastExportPath = dir
	p.lastExportErr = ""
	if p.src.OnLog != nil {
		p.src.OnLog("FW", fmt.Sprintf("Exported C99 HAL firmware (%d devices, %d channels) to %s", fw.DeviceCount, fw.ChannelCount, dir))
	}
	return dir, nil
}

func (p *IronBirdPanel) currentTelemetry() MeshTelemetry {
	if p.src.Telemetry != nil {
		tel := p.src.Telemetry()
		if strings.TrimSpace(tel.Board.ID) == "" {
			tel.Board = mechatronics.DefaultFlightControllerBoard()
		}
		return tel
	}
	return SnapshotMeshTelemetry(p.src.MeshNode, mechatronics.DefaultFlightControllerBoard())
}

func (p *IronBirdPanel) runIronBirdNow() {
	src := strings.TrimSpace(p.scriptEditor.Text())
	if src == "" {
		src = controller.DefaultControlScript()
	}
	prog, err := controller.Compile(src)
	if err != nil {
		p.lastBenchErr = err.Error()
		return
	}
	tel := p.currentTelemetry()
	board := tel.Board
	p.lastSyncedBoardSeq = tel.BoardSeq

	sc := ironBirdScenarios[p.scenarioIdx].id
	rep, err := controller.RunIronBirdBench(prog, &board, sc, 4.0, 200)
	if err != nil {
		p.lastBenchErr = err.Error()
		return
	}
	p.lastBench = rep
	p.lastBenchErr = ""
	if p.src.OnLog != nil {
		status := "PASS"
		if !rep.Pass {
			status = "FAULT"
		}
		p.src.OnLog("BENCH", fmt.Sprintf("Iron-Bird [%s] %s | MinBus=%.2fV Peak=%.1fA Temp=%.1fC",
			sc, status, rep.MinBusVoltV, rep.PeakCurrentA, rep.PeakBoardTempC))
	}
}

func (p *IronBirdPanel) buildCurrentFirmware() (*hwproto.FirmwareBundle, error) {
	src := strings.TrimSpace(p.scriptEditor.Text())
	if src == "" {
		src = controller.DefaultControlScript()
	}
	prog, err := controller.Compile(src)
	if err != nil {
		return nil, err
	}
	if p.src.BuildFirmware != nil {
		fw, err := p.src.BuildFirmware(prog)
		if err != nil {
			return nil, err
		}
		p.lastFirmware = fw
		return fw, nil
	}
	apis := p.currentControlAPIs()
	chanCount := 0
	for i := 0; i < len(apis); i++ {
		chanCount += len(apis[i].Channels)
	}
	fw := &hwproto.FirmwareBundle{
		DeviceCount:  len(apis),
		ChannelCount: chanCount,
		DriverHeader: "/* Generated by Gongjang-core Iron-Bird HAL */\n#ifndef NP_HW_HAL_H\n#define NP_HW_HAL_H\n#include <stdint.h>\nvoid np_hal_step_400hz(float dt_s);\n#endif\n",
		FirmwareC:    "/* Generated by Gongjang-core Iron-Bird HAL (-std=c99) */\n#include \"np_hw_hal.h\"\nvoid np_hal_step_400hz(float dt_s) { (void)dt_s; }\n",
	}
	p.lastFirmware = fw
	return fw, nil
}

func (p *IronBirdPanel) currentControlAPIs() []hwproto.HardwareControlAPI {
	if p.src.ControlAPIs != nil {
		return p.src.ControlAPIs()
	}
	return defaultDemoControlAPIs()
}

// Layout renders the full Iron-Bird, Hardware Bus, AppMesh & C99 HAL panel.
func (p *IronBirdPanel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	p.ensureInitialized()
	tel := p.currentTelemetry()
	if tel.BoardSeq != 0 && tel.BoardSeq != p.lastSyncedBoardSeq {
		p.runIronBirdNow()
	}

	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: gtx.Constraints.Max}.Op())

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.SegmentedControl(
					gtx, th,
					[]string{"Hardware Bus APIs", "Controller & Iron-Bird", "C99 Firmware HAL"},
					p.activeSubTab,
					p.subTabClicks[:],
					components.SegmentedOpts{FullWidth: true},
					func(idx int) {
						p.activeSubTab = idx
						if idx == 2 {
							_, _ = p.buildCurrentFirmware()
						}
					},
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Divider(gtx, th)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(th.Mat, &p.list).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(12), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return p.layoutConnectedPCBStrip(gtx, th, tel)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							switch p.activeSubTab {
							case 0:
								return p.layoutBusAPIsTab(gtx, th, tel)
							case 1:
								return p.layoutIronBirdTab(gtx, th)
							default:
								return p.layoutFirmwareTab(gtx, th)
							}
						}),
					)
				})
			})
		}),
	)
}

func (p *IronBirdPanel) layoutConnectedPCBStrip(gtx layout.Context, th *theme.Theme, tel MeshTelemetry) layout.Dimensions {
	bp := tel.Board
	boardID := strings.TrimSpace(bp.ID)
	if boardID == "" {
		boardID = "np_fc_h7_v1"
	}

	busSagStr := "—"
	busTone := components.ToneNeutral
	tempStr := "—"
	if p.lastBench != nil {
		busSagStr = fmt.Sprintf("%.2f V", p.lastBench.MinBusVoltV)
		if p.lastBench.MinBusVoltV < 24.0 {
			busTone = components.ToneCritical
		}
		tempStr = fmt.Sprintf("%.1f °C", p.lastBench.PeakBoardTempC)
	}

	linkText := "LOCAL PCB"
	linkCol := th.Pal.TextMuted
	if tel.Connected {
		if tel.IsHost {
			linkText = fmt.Sprintf("APPMESH HOST (%d PEERS)", tel.PeerCount)
		} else {
			linkText = fmt.Sprintf("APPMESH LIVE (%d PEERS)", tel.PeerCount)
		}
		linkCol = th.Pal.TextPrimary
	} else if tel.Source != "" && tel.Source != "local" {
		linkText = strings.ToUpper(tel.Source)
		linkCol = th.Pal.AccentPrimary
	}

	harnessMassStr := "—"
	if tel.HarnessSeq > 0 {
		harnessMassStr = fmt.Sprintf("%.1f g (%d)", tel.HarnessMassG, tel.HarnessBundles)
	}

	hilStatusStr := "STANDBY"
	hilTone := components.ToneNeutral
	if tel.HILActive {
		coreLabel := strings.ToUpper(strings.TrimSpace(tel.HILArch))
		if coreLabel == "" {
			coreLabel = "MCU"
		}
		if tel.HILFaultActive {
			hilStatusStr = fmt.Sprintf("%s · %s (%.1fV)", coreLabel, tel.HILFaultKind, tel.HILBusVoltV)
			hilTone = components.ToneCritical
		} else {
			hilStatusStr = fmt.Sprintf("%s · OK (%.1fV)", coreLabel, tel.HILBusVoltV)
		}
	}

	kpis := []components.KPI{
		{Label: "Board ID", Value: boardID, Tone: components.ToneAccent},
		{Label: "Size (L×W)", Value: fmt.Sprintf("%.0f×%.0f mm", bp.LengthMM, bp.WidthMM), Tone: components.ToneNeutral},
		{Label: "Mass / M3", Value: fmt.Sprintf("%.1f g · %d×M3", tel.TotalBoardMassG, tel.StandoffCount), Tone: components.ToneNeutral},
		{Label: "3D Harness Mass", Value: harnessMassStr, Tone: components.ToneNeutral},
		{Label: "Virtual HIL", Value: hilStatusStr, Tone: hilTone},
		{Label: "28V Sag / Temp", Value: busSagStr + " · " + tempStr, Tone: busTone},
	}

	return components.Card(gtx, th, "CONNECTED PCB & APPMESH CO-SIM TELEMETRY", func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						title := strings.TrimSpace(bp.Name)
						if title == "" {
							title = boardID
						}
						if bp.Revision != "" {
							title += " · Rev " + bp.Revision
						}
						lbl := material.Body2(th.Mat, title)
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, linkText)
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Typeface = font.Typeface("monospace")
						lbl.Font.Weight = font.SemiBold
						lbl.Color = linkCol
						return lbl.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				cols := 6
				if gtx.Constraints.Max.X < gtx.Dp(unit.Dp(760)) {
					cols = 3
				}
				return components.KPIGrid(gtx, th, cols, kpis)
			}),
		}

		if p.src.OnEditPCB != nil || p.src.OnInspectWire != nil || p.src.OnSyncBoard != nil || p.src.OnPushEnv != nil {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					var btns []layout.FlexChild
					addBtn := func(clk *widget.Clickable, label string, fn func()) {
						if fn == nil {
							return
						}
						if len(btns) > 0 {
							btns = append(btns, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
						}
						btns = append(btns, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.ActionButton(gtx, th, clk, label, false, color.NRGBA{}, fn)
						}))
					}
					addBtn(&p.btnEditPCB, "Edit PCB…", p.src.OnEditPCB)
					addBtn(&p.btnInspectHarness, "Inspect Harness…", p.src.OnInspectWire)
					addBtn(&p.btnSyncBoard, "Sync Board", p.src.OnSyncBoard)
					addBtn(&p.btnPushEnv, "Push Bay Env", p.src.OnPushEnv)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, btns...)
				}),
			)
		}

		if tel.LastStatus != "" {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, tel.LastStatus)
					lbl.TextSize = unit.Sp(12)
					if tel.LastErr {
						lbl.Color = th.Pal.StatusCritical
					} else {
						lbl.Color = th.Pal.TextPrimary
					}
					return lbl.Layout(gtx)
				})
			}))
		}

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (p *IronBirdPanel) layoutBusAPIsTab(gtx layout.Context, th *theme.Theme, tel MeshTelemetry) layout.Dimensions {
	apis := p.currentControlAPIs()
	activeBus := 0
	protoSet := map[hwproto.Protocol]bool{}
	for i := 0; i < len(apis); i++ {
		if apis[i].PrimaryProtocol != hwproto.ProtocolPassive {
			activeBus++
			protoSet[apis[i].PrimaryProtocol] = true
		}
	}

	filtered := make([]hwproto.HardwareControlAPI, 0, len(apis))
	for i := 0; i < len(apis); i++ {
		a := apis[i]
		cat := strings.ToLower(a.Category)
		part := strings.ToLower(a.PartID)
		switch p.filterIdx {
		case 1:
			if !strings.Contains(cat, "engine") && !strings.Contains(cat, "prop") && !strings.Contains(cat, "motor") {
				continue
			}
		case 2:
			if !strings.Contains(cat, "fuel") && !strings.Contains(cat, "fluid") && !strings.Contains(part, "pump") && !strings.Contains(part, "valve") {
				continue
			}
		case 3:
			if !strings.Contains(cat, "gear") && !strings.Contains(cat, "actuat") && !strings.Contains(part, "actuator") && !strings.Contains(part, "servo") {
				continue
			}
		case 4:
			if !strings.Contains(cat, "avionics") && !strings.Contains(cat, "cockpit") && !strings.Contains(cat, "sensor") {
				continue
			}
		}
		filtered = append(filtered, a)
	}

	rows := make([][]components.TableCell, 0, len(filtered))
	for i := 0; i < len(filtered); i++ {
		a := filtered[i]
		addr := "—"
		rateStr := "—"
		if len(a.Channels) > 0 {
			addr = a.Channels[0].Address
			if a.Channels[0].RateHz > 0 {
				rateStr = fmt.Sprintf("%d Hz", a.Channels[0].RateHz)
			}
		}
		protoTone := components.ToneAccent
		if a.PrimaryProtocol == hwproto.ProtocolPassive {
			protoTone = components.ToneNeutral
		} else if a.PrimaryProtocol == hwproto.ProtocolMIL1553B || a.PrimaryProtocol == hwproto.ProtocolMIL1760E {
			protoTone = components.ToneCaution
		}
		name := a.DisplayName
		if len(name) > 28 {
			name = name[:27] + "…"
		}
		rows = append(rows, []components.TableCell{
			{Text: name},
			{Text: strings.ToUpper(string(a.PrimaryProtocol)), IsBadge: true, Tone: protoTone},
			{Text: addr},
			{Text: rateStr},
			{Text: a.FailSafeMode},
		})
	}
	if len(rows) == 0 {
		rows = append(rows, []components.TableCell{
			{Text: "No installed parts match this filter", Tone: components.ToneNeutral},
			{Text: "—"}, {Text: "—"}, {Text: "—"}, {Text: "—"},
		})
	}

	kpis := []components.KPI{
		{Label: "Installed Parts", Value: fmt.Sprintf("%d", len(apis)), Tone: components.ToneNeutral},
		{Label: "Active Bus Nodes", Value: fmt.Sprintf("%d", activeBus), Tone: components.ToneNeutral},
		{Label: "Wire Protocols", Value: fmt.Sprintf("%d", len(protoSet)), Tone: components.ToneAccent},
		{Label: "Mounted .np-board", Value: tel.Board.ID, Tone: components.ToneNeutral},
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.KPIGrid(gtx, th, 4, kpis)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.SegmentedControl(
				gtx, th,
				[]string{"All", "Propulsion", "Fluid & Valves", "Actuators", "Avionics"},
				p.filterIdx,
				p.filterClicks[:],
				components.SegmentedOpts{},
				func(idx int) { p.filterIdx = idx },
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DenseGridTable(
				gtx, th,
				[]string{"Component", "Protocol", "Primary Wire Addr", "Rate", "FailSafe"},
				[]float32{0.28, 0.18, 0.24, 0.10, 0.20},
				rows,
			)
		}),
	)
}

func (p *IronBirdPanel) layoutIronBirdTab(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	scenLabels := make([]string, len(ironBirdScenarios))
	for i := 0; i < len(ironBirdScenarios); i++ {
		scenLabels[i] = ironBirdScenarios[i].label
	}

	var kpis []components.KPI
	if p.lastBench != nil {
		verdict := "PASS"
		vTone := components.ToneNeutral
		if !p.lastBench.Pass {
			verdict = "FAULT"
			vTone = components.ToneCritical
		}
		kpis = []components.KPI{
			{Label: "Bench Verdict", Value: verdict, Tone: vTone},
			{Label: "Min 28V Bus", Value: fmt.Sprintf("%.2f V", p.lastBench.MinBusVoltV), Tone: components.ToneAccent},
			{Label: "Peak Load", Value: fmt.Sprintf("%.1f A", p.lastBench.PeakCurrentA), Tone: components.ToneNeutral},
			{Label: "Peak PCB Temp", Value: fmt.Sprintf("%.1f °C", p.lastBench.PeakBoardTempC), Tone: components.ToneNeutral},
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ActionButton(gtx, th, &p.btnRunBench, "Run Iron-Bird", true, color.NRGBA{}, func() {
						p.runIronBirdNow()
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ActionButton(gtx, th, &p.btnExportC99, "Build C99 + HAL", false, color.NRGBA{}, func() {
						_, _ = p.buildCurrentFirmware()
						p.activeSubTab = 2
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ActionButton(gtx, th, &p.btnResetCode, "Reset Script", false, color.NRGBA{}, func() {
						p.scriptEditor.SetText(controller.DefaultControlScript())
						p.runIronBirdNow()
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.SegmentedControl(gtx, th, scenLabels, p.scenarioIdx, p.scenarioClicks[:], components.SegmentedOpts{}, func(idx int) {
				p.scenarioIdx = idx
				p.runIronBirdNow()
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if len(kpis) == 0 {
				return layout.Dimensions{}
			}
			return components.KPIGrid(gtx, th, 4, kpis)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if p.lastBenchErr == "" {
				return layout.Dimensions{}
			}
			lbl := material.Body2(th.Mat, "Compile/Bench Error: "+p.lastBenchErr)
			lbl.TextSize = unit.Sp(12)
			lbl.Color = th.Pal.StatusCritical
			return lbl.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			boxH := gtx.Dp(unit.Dp(180))
			cgtx := gtx
			cgtx.Constraints.Min.Y = boxH
			cgtx.Constraints.Max.Y = boxH
			sz := image.Pt(cgtx.Constraints.Max.X, boxH)
			rect := image.Rect(0, 0, sz.X, sz.Y)
			rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(1)))
			paint.FillShape(gtx.Ops, th.Pal.BgCanvas, rr.Op(gtx.Ops))
			cl := clip.Rect(rect).Push(gtx.Ops)
			components.TrackEditorFocus(cgtx, &p.scriptEditor)
			ed := material.Editor(th.Mat, &p.scriptEditor, "# Controller script (200-1000 Hz)...")
			ed.TextSize = unit.Sp(12)
			ed.Color = th.Pal.TextPrimary
			ed.HintColor = th.Pal.TextMuted
			ed.Font.Typeface = font.Typeface("monospace")
			layout.UniformInset(unit.Dp(6)).Layout(cgtx, ed.Layout)
			cl.Pop()
			paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
			return layout.Dimensions{Size: sz}
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.SegmentedControl(
				gtx, th,
				[]string{"Pitch Tracking (deg)", "28V Bus Voltage (V)", "PCB Temp (C) & Current (A)"},
				p.traceIdx,
				p.traceClicks[:],
				components.SegmentedOpts{},
				func(idx int) { p.traceIdx = idx },
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutIronBirdPlot(gtx, th)
		}),
	)
}

func (p *IronBirdPanel) layoutIronBirdPlot(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if p.lastBench == nil || len(p.lastBench.Trace) < 2 {
		return layout.Dimensions{}
	}
	plotH := gtx.Dp(unit.Dp(180))
	pgtx := gtx
	pgtx.Constraints.Min.Y = plotH
	pgtx.Constraints.Max.Y = plotH

	n := len(p.lastBench.Trace)
	xs := make([]float64, n)
	var spec plot.PlotSpec
	switch p.traceIdx {
	case 0:
		cmdY := make([]float64, n)
		actY := make([]float64, n)
		for i := 0; i < n; i++ {
			s := p.lastBench.Trace[i]
			xs[i] = s.TimeS
			cmdY[i] = s.PitchCmdDeg
			actY[i] = s.PitchDeg
		}
		spec = plot.PlotSpec{
			Kind:  plot.KindLine,
			Title: fmt.Sprintf("Iron-Bird Closed-Loop Pitch (%s, %d Hz)", p.lastBench.Scenario, p.lastBench.RateHz),
			XAxis: plot.AxisSpec{Label: "Time", Unit: "s"},
			YAxis: plot.AxisSpec{Label: "Pitch", Unit: "deg"},
			Series: []plot.SeriesData{
				{Name: "Pitch Cmd", X: xs, Y: cmdY},
				{Name: "Pitch Actual", X: xs, Y: actY},
			},
		}
	case 1:
		vY := make([]float64, n)
		for i := 0; i < n; i++ {
			s := p.lastBench.Trace[i]
			xs[i] = s.TimeS
			vY[i] = s.BusVoltV
		}
		spec = plot.PlotSpec{
			Kind:   plot.KindLine,
			Title:  "Mounted .np-board 28V Rail Voltage Under Actuator Load",
			XAxis:  plot.AxisSpec{Label: "Time", Unit: "s"},
			YAxis:  plot.AxisSpec{Label: "Bus Voltage", Unit: "V"},
			Series: []plot.SeriesData{{Name: "28V Rail", X: xs, Y: vY}},
		}
	default:
		curY := make([]float64, n)
		tmpY := make([]float64, n)
		for i := 0; i < n; i++ {
			s := p.lastBench.Trace[i]
			xs[i] = s.TimeS
			curY[i] = s.TotalCurrA
			tmpY[i] = s.PeakBoardC
		}
		spec = plot.PlotSpec{
			Kind:  plot.KindLine,
			Title: "Actuator Load Current (A) & Peak MOSFET Temp (C)",
			XAxis: plot.AxisSpec{Label: "Time", Unit: "s"},
			YAxis: plot.AxisSpec{Label: "Value", Unit: "A / C"},
			Series: []plot.SeriesData{
				{Name: "Current (A)", X: xs, Y: curY},
				{Name: "Temp (C)", X: xs, Y: tmpY},
			},
		}
	}
	return charts.LayoutInteractive(pgtx, th, &p.chartStates[p.traceIdx], spec)
}

func (p *IronBirdPanel) layoutFirmwareTab(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if p.lastFirmware == nil {
		_, _ = p.buildCurrentFirmware()
	}
	fw := p.lastFirmware

	kpis := []components.KPI{
		{Label: "Bound Devices", Value: "0", Tone: components.ToneNeutral},
		{Label: "Wire Channels", Value: "0", Tone: components.ToneNeutral},
		{Label: "HAL Header", Value: "0 B", Tone: components.ToneAccent},
		{Label: "Vehicle C99", Value: "0 B", Tone: components.ToneAccent},
	}
	preview := "// Click 'Write C99 + HAL to Disk' to generate firmware."
	if fw != nil {
		kpis[0].Value = fmt.Sprintf("%d", fw.DeviceCount)
		kpis[1].Value = fmt.Sprintf("%d", fw.ChannelCount)
		kpis[2].Value = fmt.Sprintf("%.1f KB", float64(len(fw.DriverHeader))/1024.0)
		kpis[3].Value = fmt.Sprintf("%.1f KB", float64(len(fw.FirmwareC))/1024.0)
		lines := strings.Split(fw.FirmwareC, "\n")
		if len(lines) > 28 {
			lines = append(lines[:28], fmt.Sprintf("/* ... %d more lines of C99 HAL dispatch ... */", len(lines)-28))
		}
		preview = strings.Join(lines, "\n")
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.KPIGrid(gtx, th, 4, kpis)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ActionButton(gtx, th, &p.btnWriteDisk, "Write C99 + HAL to Disk", false, color.NRGBA{}, func() {
						_, _ = p.ExportFirmwareToDir("")
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					msg := "Generates zero-dependency np_hw_hal.h + np_vehicle_firmware.c (-std=c99 clean)"
					col := th.Pal.TextSecondary
					if p.lastExportErr != "" {
						msg = "Export failed: " + p.lastExportErr
						col = th.Pal.StatusCritical
					} else if p.lastExportPath != "" {
						msg = "Saved to " + p.lastExportPath
						col = th.Pal.TextPrimary
					}
					lbl := material.Body2(th.Mat, msg)
					lbl.TextSize = unit.Sp(12)
					lbl.Color = col
					return lbl.Layout(gtx)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Card(gtx, th, "GENERATED C99 VEHICLE DISPATCH PREVIEW", func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, preview)
				lbl.TextSize = unit.Sp(12)
				lbl.Font.Typeface = font.Typeface("monospace")
				lbl.Color = th.Pal.TextPrimary
				return lbl.Layout(gtx)
			})
		}),
	)
}

func defaultDemoControlAPIs() []hwproto.HardwareControlAPI {
	return []hwproto.HardwareControlAPI{
		{
			PartID: "prop_ecu_01", DisplayName: "Primary Propulsion ECU", Category: "propulsion",
			PrimaryProtocol: hwproto.ProtocolJ1939, FailSafeMode: "Idle Cut",
			Channels: []hwproto.ControlChannel{{Name: "throttle", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolJ1939, Address: "PGN 61444", RateHz: 100}},
		},
		{
			PartID: "pump_fuel_01", DisplayName: "Boost Fuel Pump", Category: "fluid",
			PrimaryProtocol: hwproto.ProtocolDiscrete28V, FailSafeMode: "Hold Last",
			Channels: []hwproto.ControlChannel{{Name: "enable", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolDiscrete28V, Address: "DO_28V_CH1", RateHz: 50}},
		},
		{
			PartID: "actuator_eha_01", DisplayName: "Primary Surface EHA", Category: "actuator",
			PrimaryProtocol: hwproto.ProtocolCANopen402, FailSafeMode: "Center Neutral",
			Channels: []hwproto.ControlChannel{{Name: "pos_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolCANopen402, Address: "0x607A", RateHz: 400}},
		},
		{
			PartID: "fc_h7_01", DisplayName: "Flight / Vehicle Controller", Category: "avionics",
			PrimaryProtocol: hwproto.ProtocolMIL1553B, FailSafeMode: "Dual Failover",
			Channels: []hwproto.ControlChannel{{Name: "bus_cmd", Direction: hwproto.DirCommand, Protocol: hwproto.ProtocolMIL1553B, Address: "RT1/SA2", RateHz: 400}},
		},
	}
}

func sanitizeFilenameToken(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "vehicle"
	}
	return b.String()
}
