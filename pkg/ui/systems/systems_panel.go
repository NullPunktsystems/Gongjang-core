package systems

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/controls"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// SystemsPanel implements a generic, vehicle-agnostic Gio inspector for
// interactive cockpit/console control decks, electrical power buses & circuit
// breakers, fluid/fuel/coolant piping, and propulsion/mechanism readouts.
type SystemsPanel struct {
	title    string
	provider func() Snapshot
	cb       PlantCallbacks

	list widget.List

	btnColdDark    widget.Clickable
	btnQuickStart  widget.Clickable
	btnStep1s      widget.Clickable
	btnAutoSim     widget.Clickable
	btnRepairFault widget.Clickable

	switchClicks  map[string]*widget.Clickable
	detentClicks  map[string][]widget.Clickable
	analogSliders map[string]*widget.Float
	axisYSliders  map[string]*widget.Float
	breakerClicks map[string]*widget.Clickable
	faultClicks   map[string]*widget.Clickable

	lastStepAt time.Time
}

// NewSystemsPanel constructs a SystemsPanel backed by a snapshot provider and callbacks.
func NewSystemsPanel(title string, provider func() Snapshot, cb PlantCallbacks) *SystemsPanel {
	if title == "" {
		title = "Vehicle & Plant Systems"
	}
	return &SystemsPanel{
		title:         title,
		provider:      provider,
		cb:            cb,
		list:          widget.List{List: layout.List{Axis: layout.Vertical}},
		switchClicks:  make(map[string]*widget.Clickable),
		detentClicks:  make(map[string][]widget.Clickable),
		analogSliders: make(map[string]*widget.Float),
		axisYSliders:  make(map[string]*widget.Float),
		breakerClicks: make(map[string]*widget.Clickable),
		faultClicks:   make(map[string]*widget.Clickable),
	}
}

// NewSystemsPanelFromPlant constructs a SystemsPanel wired directly to a LivePlant.
func NewSystemsPanelFromPlant(title string, plant *LivePlant) *SystemsPanel {
	if plant == nil {
		plant = DefaultDemoPlant()
	}
	return NewSystemsPanel(title, plant.Snapshot, plant.Callbacks())
}

// ID implements dock.Panel.
func (p *SystemsPanel) ID() dock.PanelID { return "vehicle_systems" }

// Title implements dock.Panel.
func (p *SystemsPanel) Title() string { return p.title }

func (p *SystemsPanel) switchClick(id string) *widget.Clickable {
	c, ok := p.switchClicks[id]
	if !ok {
		c = new(widget.Clickable)
		p.switchClicks[id] = c
	}
	return c
}

func (p *SystemsPanel) detentClickSlice(id string, n int) []widget.Clickable {
	s, ok := p.detentClicks[id]
	if !ok || len(s) != n {
		s = make([]widget.Clickable, n)
		p.detentClicks[id] = s
	}
	return s
}

func (p *SystemsPanel) analogSlider(id string) *widget.Float {
	f, ok := p.analogSliders[id]
	if !ok {
		f = new(widget.Float)
		p.analogSliders[id] = f
	}
	return f
}

func (p *SystemsPanel) axisYSlider(id string) *widget.Float {
	f, ok := p.axisYSliders[id]
	if !ok {
		f = new(widget.Float)
		p.axisYSliders[id] = f
	}
	return f
}

func (p *SystemsPanel) breakerClick(id string) *widget.Clickable {
	c, ok := p.breakerClicks[id]
	if !ok {
		c = new(widget.Clickable)
		p.breakerClicks[id] = c
	}
	return c
}

func (p *SystemsPanel) faultClick(id string) *widget.Clickable {
	c, ok := p.faultClicks[id]
	if !ok {
		c = new(widget.Clickable)
		p.faultClicks[id] = c
	}
	return c
}

// Layout renders the full Vehicle & Plant Systems Inspector panel.
func (p *SystemsPanel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	var snap Snapshot
	if p.provider != nil {
		snap = p.provider()
	}
	if snap.AutoSim && !gtx.Now.IsZero() && p.cb.OnStep != nil {
		if p.lastStepAt.IsZero() {
			p.lastStepAt = gtx.Now
		} else if dt := gtx.Now.Sub(p.lastStepAt); dt >= 100*time.Millisecond {
			stepSec := dt.Seconds()
			if stepSec > 0.25 {
				stepSec = 0.25
			}
			p.cb.OnStep(stepSec)
			p.lastStepAt = gtx.Now
			if p.provider != nil {
				snap = p.provider()
			}
		}
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	}

	paint.FillShape(gtx.Ops, th.Pal.BgPanel, clip.Rect{Max: gtx.Constraints.Max}.Op())

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutTopActionBar(gtx, th, snap)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Divider(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutAnnunciatorBar(gtx, th, snap)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Divider(gtx, th)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(th.Mat, &p.list).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(12), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if gtx.Constraints.Max.X >= gtx.Dp(unit.Dp(820)) {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx,
							layout.Flexed(0.50, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return p.layoutControlDeckCard(gtx, th, snap)
									}),
									layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return p.layoutPowerCard(gtx, th, snap)
									}),
								)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Flexed(0.50, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return p.layoutFluidCard(gtx, th, snap)
									}),
									layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return p.layoutPropulsionAndMechanismsCard(gtx, th, snap)
									}),
								)
							}),
						)
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return p.layoutControlDeckCard(gtx, th, snap)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return p.layoutPowerCard(gtx, th, snap)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return p.layoutFluidCard(gtx, th, snap)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return p.layoutPropulsionAndMechanismsCard(gtx, th, snap)
						}),
					)
				})
			})
		}),
	)
}

func (p *SystemsPanel) layoutTopActionBar(gtx layout.Context, th *theme.Theme, snap Snapshot) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		compact := gtx.Constraints.Max.X < gtx.Dp(unit.Dp(760))
		autoLabel := "Auto-Sim: OFF"
		if snap.AutoSim {
			autoLabel = "Auto-Sim: ON"
		}
		if compact {
			if snap.AutoSim {
				autoLabel = "Auto: ON"
			} else {
				autoLabel = "Auto: OFF"
			}
		}
		quickLabel := "Quick-Start"

		meshLabel := "MESH: LOCAL"
		meshAccent := th.Pal.BorderStrong
		if snap.Mesh.HILActive {
			meshLabel = "HIL: LIVE"
			meshAccent = th.Pal.AccentPrimary
			if snap.Mesh.HILFaultActive {
				meshLabel = "HIL: FAULT"
				meshAccent = th.Pal.StatusCritical
			}
		} else if snap.Mesh.Connected {
			meshLabel = fmt.Sprintf("MESH: %d PEERS", snap.Mesh.PeerCount)
			meshAccent = th.Pal.AccentPrimary
		}

		clockText := fmt.Sprintf("T=%.1fs  •  %s", snap.SimTimeSec, snap.LastActionMsg)
		if compact || snap.LastActionMsg == "" {
			clockText = fmt.Sprintf("T=%.1fs", snap.SimTimeSec)
		}

		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &p.btnColdDark, "Cold & Dark", false, func() {
					if p.cb.OnColdDark != nil {
						p.cb.OnColdDark()
					}
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &p.btnQuickStart, quickLabel, snap.ControllerOnline, func() {
					if p.cb.OnQuickStart != nil {
						p.cb.OnQuickStart()
					}
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &p.btnStep1s, "Step +1s", false, func() {
					if p.cb.OnStep != nil {
						p.cb.OnStep(1.0)
					}
				})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &p.btnAutoSim, autoLabel, snap.AutoSim, func() {
					if p.cb.OnSetAutoSim != nil {
						p.cb.OnSetAutoSim(!snap.AutoSim)
					}
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, clockText)
					lbl.TextSize = unit.Sp(12)
					lbl.Color = th.Pal.TextMuted
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return statusBadge(gtx, th, meshLabel, meshAccent)
			}),
		)
	})
}

func (p *SystemsPanel) layoutAnnunciatorBar(gtx layout.Context, th *theme.Theme, snap Snapshot) layout.Dimensions {
	anns := snap.Annunciators
	if len(anns) == 0 {
		anns = []controls.Annunciator{
			{ID: "MASTER_WARN", Label: "MASTER WARN", Severity: controls.SeverityWarning},
			{ID: "BUS_ONLINE", Label: "BUS ONLINE", Severity: controls.SeverityNominal, Lit: snap.ControllerOnline},
		}
	}
	limit := min(len(anns), 6)
	children := make([]layout.FlexChild, 0, limit*2)
	for i := 0; i < limit; i++ {
		a := anns[i]
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
		}
		accent := th.Pal.AccentPrimary
		switch a.Severity {
		case controls.SeverityWarning:
			accent = th.Pal.StatusCritical
		case controls.SeverityCaution:
			accent = th.Pal.StatusCaution
		}
		label := a.Label
		if label == "" {
			label = strings.ToUpper(a.ID)
		}
		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return annunciatorTile(gtx, th, label, a.Lit, accent)
		}))
	}
	return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

func (p *SystemsPanel) layoutControlDeckCard(gtx layout.Context, th *theme.Theme, snap Snapshot) layout.Dimensions {
	var switches []controls.ControlWidget
	var detents []controls.ControlWidget
	var analogs []controls.ControlWidget

	for i := 0; i < len(snap.Deck.Widgets); i++ {
		w := snap.Deck.Widgets[i]
		switch w.Kind {
		case controls.ToggleSwitch, controls.GuardedSwitch, controls.PushButton:
			switches = append(switches, w)
		case controls.RotaryKnob:
			if len(w.Detents) > 0 {
				detents = append(detents, w)
			} else {
				analogs = append(analogs, w)
			}
		case controls.AnalogLever, controls.Axis2D:
			analogs = append(analogs, w)
		}
	}

	deckTitle := "CONSOLE / COCKPIT SWITCH DECK"
	if snap.Deck.Name != "" {
		deckTitle = strings.ToUpper(snap.Deck.Name)
	}
	sub := fmt.Sprintf("%d Switches • %d Detents • %d Axes", len(switches), len(detents), len(analogs))

	return sectionCard(gtx, th, deckTitle, sub, func(gtx layout.Context) layout.Dimensions {
		rows := make([]layout.FlexChild, 0, 16)

		// Render switches in fixed 3-column rows (max 12 switches).
		maxSw := min(len(switches), 12)
		const swCols = 3
		for r := 0; r < maxSw; r += swCols {
			start := r
			end := min(r+swCols, maxSw)
			if start > 0 {
				rows = append(rows, layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout))
			}
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				cols := make([]layout.FlexChild, 0, swCols*2)
				for c := start; c < end; c++ {
					w := switches[c]
					if c > start {
						cols = append(cols, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
					}
					clk := p.switchClick(w.ID)
					lbl := w.Label
					if lbl == "" {
						lbl = strings.ToUpper(w.ID)
					}
					cols = append(cols, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return switchButton(gtx, th, clk, lbl, w.BoolState, w.Guarded, w.GuardOpen, func() {
							if w.Guarded && !w.GuardOpen {
								if p.cb.OnLiftGuard != nil {
									p.cb.OnLiftGuard(w.ID, true)
								}
								return
							}
							if p.cb.OnToggleSwitch != nil {
								p.cb.OnToggleSwitch(w.ID, !w.BoolState)
							}
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, cols...)
			}))
		}

		// Render rotary detents (max 3).
		maxDet := min(len(detents), 3)
		for i := 0; i < maxDet; i++ {
			w := detents[i]
			activeIdx := int(w.Value + 0.5)
			if activeIdx < 0 {
				activeIdx = 0
			}
			if activeIdx >= len(w.Detents) {
				activeIdx = len(w.Detents) - 1
			}
			clicks := p.detentClickSlice(w.ID, len(w.Detents))
			rows = append(rows,
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Body2(th.Mat, strings.ToUpper(w.Label))
							lbl.TextSize = unit.Sp(12)
							lbl.Font.Weight = font.SemiBold
							lbl.Color = th.Pal.TextMuted
							return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, lbl.Layout)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return components.SegmentedControl(gtx, th, w.Detents, activeIdx, clicks, components.SegmentedOpts{FullWidth: true}, func(idx int) {
								if p.cb.OnSetDetent != nil {
									p.cb.OnSetDetent(w.ID, idx)
								}
							})
						}),
					)
				}),
			)
		}

		// Render analog levers & 2D axes (max 5).
		maxAn := min(len(analogs), 5)
		for i := 0; i < maxAn; i++ {
			w := analogs[i]
			lo, hi := w.Min, w.Max
			if hi <= lo {
				lo, hi = 0, 1
			}
			sl := p.analogSlider(w.ID)
			rows = append(rows,
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, strings.ToUpper(w.Label), fmt.Sprintf("%+.2f", w.Value), sl, w.Value, lo, hi)
					if ev.Changed {
						val := ev.Value
						if w.Kind == controls.Axis2D && p.cb.OnSetAxis2D != nil {
							p.cb.OnSetAxis2D(w.ID, val, w.ValueY)
						} else if p.cb.OnSetAnalog != nil {
							p.cb.OnSetAnalog(w.ID, val)
						}
					}
					return dims
				}),
			)
			if w.Kind == controls.Axis2D {
				loY, hiY := w.MinY, w.MaxY
				if hiY <= loY {
					loY, hiY = -1, 1
				}
				slY := p.axisYSlider(w.ID)
				rows = append(rows,
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, strings.ToUpper(w.Label)+" Y", fmt.Sprintf("%+.2f", w.ValueY), slY, w.ValueY, loY, hiY)
						if ev.Changed && p.cb.OnSetAxis2D != nil {
							p.cb.OnSetAxis2D(w.ID, w.Value, ev.Value)
						}
						return dims
					}),
				)
			}
		}

		if len(rows) == 0 {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, "No control deck widgets configured.")
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.TextMuted
				return lbl.Layout(gtx)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (p *SystemsPanel) layoutPowerCard(gtx layout.Context, th *theme.Theme, snap Snapshot) layout.Dimensions {
	var totalGenW, totalLoadW, maxDropMV float64
	var busIDs, batIDs, brkIDs []string
	if snap.Power != nil {
		totalGenW = snap.Power.TotalGenerationW
		totalLoadW = snap.Power.TotalLoadW
		for id := range snap.Power.Buses {
			busIDs = append(busIDs, id)
		}
		sort.Strings(busIDs)
		for id := range snap.Power.Batteries {
			batIDs = append(batIDs, id)
		}
		sort.Strings(batIDs)
		for id := range snap.Power.Breakers {
			brkIDs = append(brkIDs, id)
		}
		sort.Strings(brkIDs)
		for _, cab := range snap.Power.Cables {
			if mv := cab.VoltageDropV * 1000.0; mv > maxDropMV {
				maxDropMV = mv
			}
		}
	}

	sub := fmt.Sprintf("Gen %.0f W  •  Load %.0f W", totalGenW, totalLoadW)
	return sectionCard(gtx, th, "POWER BUS & BATTERY MONITOR", sub, func(gtx layout.Context) layout.Dimensions {
		if snap.Power == nil {
			lbl := material.Body2(th.Mat, "No powernet snapshot connected.")
			lbl.TextSize = unit.Sp(12)
			lbl.Color = th.Pal.TextMuted
			return lbl.Layout(gtx)
		}

		rows := make([]layout.FlexChild, 0, 8)

		// Up to 3 electrical bus voltage tiles.
		busLimit := min(len(busIDs), 3)
		if busLimit > 0 {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				cols := make([]layout.FlexChild, 0, busLimit*2)
				for i := 0; i < busLimit; i++ {
					b := snap.Power.Buses[busIDs[i]]
					if i > 0 {
						cols = append(cols, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
					}
					cols = append(cols, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return metricCell(gtx, th, strings.ToUpper(strings.ReplaceAll(b.ID, "_", " ")), fmt.Sprintf("%.2f V", b.VoltageV), b.Energized && !b.UnderVoltage)
					}))
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, cols...)
			}))
			rows = append(rows, layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout))
		}

		// Battery SoC, Temp, and Max Cable Drop row.
		var battSoC, battTempC float64
		if len(batIDs) > 0 {
			b := snap.Power.Batteries[batIDs[0]]
			battSoC = b.SoC * 100.0
			battTempC = b.TempC
		}
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return metricCell(gtx, th, "BATT SoC", fmt.Sprintf("%.1f%%", battSoC), battSoC >= 25.0)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return metricCell(gtx, th, "BATT TEMP", fmt.Sprintf("%.1f °C", battTempC), battTempC < 55.0)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return metricCell(gtx, th, "MAX CABLE DROP", fmt.Sprintf("%.1f mV", maxDropMV), maxDropMV < 500.0)
				}),
			)
		}))

		// Interactive circuit breakers (up to 10 in rows of 5).
		if len(brkIDs) > 0 {
			rows = append(rows,
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, "CIRCUIT BREAKERS (CLICK TO POP / RESET)")
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextMuted
					return lbl.Layout(gtx)
				}),
			)
			maxBrk := min(len(brkIDs), 10)
			for r := 0; r < maxBrk; r += 5 {
				start := r
				end := min(r+5, maxBrk)
				rows = append(rows,
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						cols := make([]layout.FlexChild, 0, 10)
						for i := start; i < end; i++ {
							id := brkIDs[i]
							brk := snap.Power.Breakers[id]
							if i > start {
								cols = append(cols, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
							}
							clk := p.breakerClick(id)
							cols = append(cols, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return breakerButton(gtx, th, clk, id, brk.Tripped, brk.CurrentA, func() {
									if p.cb.OnToggleBreaker != nil {
										p.cb.OnToggleBreaker(id)
									}
								})
							}))
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, cols...)
					}),
				)
			}
		}

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (p *SystemsPanel) layoutFluidCard(gtx layout.Context, th *theme.Theme, snap Snapshot) layout.Dimensions {
	cgStr := "CG (0.00, 0.00, 0.00) m"
	if snap.Fluid != nil {
		cg := snap.Fluid.FluidCGM
		cgStr = fmt.Sprintf("Mass %.0f kg  •  CG (%.2f, %.2f, %.2f) m", snap.Fluid.TotalFluidMassKg, cg[0], cg[1], cg[2])
	}
	return sectionCard(gtx, th, "FLUID / FUEL / COOLANT PLUMBING", cgStr, func(gtx layout.Context) layout.Dimensions {
		if snap.Fluid == nil {
			lbl := material.Body2(th.Mat, "No fluidnet snapshot connected.")
			lbl.TextSize = unit.Sp(12)
			lbl.Color = th.Pal.TextMuted
			return lbl.Layout(gtx)
		}

		var tankIDs []string
		for id := range snap.Fluid.Tanks {
			tankIDs = append(tankIDs, id)
		}
		sort.Strings(tankIDs)

		var maxPressBar, totalFlowLPM float64
		for _, pm := range snap.Fluid.Pumps {
			if pm.OutletBar > maxPressBar {
				maxPressBar = pm.OutletBar
			}
			totalFlowLPM += pm.CurrentFlowLPM
		}

		rows := make([]layout.FlexChild, 0, 8)
		tankLimit := min(len(tankIDs), 3)
		if tankLimit > 0 {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				cols := make([]layout.FlexChild, 0, tankLimit*2)
				for i := 0; i < tankLimit; i++ {
					tk := snap.Fluid.Tanks[tankIDs[i]]
					if i > 0 {
						cols = append(cols, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
					}
					cols = append(cols, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return metricCell(gtx, th, strings.ToUpper(strings.ReplaceAll(tk.ID, "_", " ")), fmt.Sprintf("%.0f kg (%.0f%%)", tk.MassKg(), tk.FillFraction()*100), tk.FillFraction() > 0.15)
					}))
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, cols...)
			}))
			rows = append(rows, layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout))
		}

		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return metricCell(gtx, th, "MANIFOLD PRESS", fmt.Sprintf("%.2f bar", maxPressBar), maxPressBar >= 1.0 && !snap.Fluid.AnyBurstWarning)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return metricCell(gtx, th, "PUMP FLOW", fmt.Sprintf("%.1f LPM", totalFlowLPM), totalFlowLPM > 0 && !snap.Fluid.AnyCavitating)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					state := "NOMINAL"
					ok := !snap.Fluid.AnyStarved && !snap.Fluid.AnyCavitating && !snap.Fluid.AnyBurstWarning
					if snap.Fluid.AnyStarved {
						state = "STARVED"
					} else if snap.Fluid.AnyCavitating {
						state = "CAVITATING"
					} else if snap.Fluid.AnyBurstWarning {
						state = "OVERPRESS"
					}
					return metricCell(gtx, th, "LINE STATUS", state, ok)
				}),
			)
		}))

		if len(snap.Faults) > 0 {
			rows = append(rows,
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, "FAULT INJECTION (LIVE PHYSICAL RESPONSE)")
					lbl.TextSize = unit.Sp(12)
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.TextMuted
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					limit := min(len(snap.Faults), 3)
					cols := make([]layout.FlexChild, 0, limit*2+2)
					for i := 0; i < limit; i++ {
						f := snap.Faults[i]
						if i > 0 {
							cols = append(cols, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
						}
						clk := p.faultClick(f.ID)
						cols = append(cols, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return faultButton(gtx, th, clk, f.Label, f.Active, func() {
								if p.cb.OnInjectFault != nil {
									p.cb.OnInjectFault(f.ID)
								}
							})
						}))
					}
					cols = append(cols,
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.ToolButton(gtx, th, &p.btnRepairFault, "Repair", false, func() {
								if p.cb.OnRepairFaults != nil {
									p.cb.OnRepairFaults()
								}
							})
						}),
					)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, cols...)
				}),
			)
		}

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (p *SystemsPanel) layoutPropulsionAndMechanismsCard(gtx layout.Context, th *theme.Theme, snap Snapshot) layout.Dimensions {
	sub := fmt.Sprintf("%d Units  •  %d Mechanisms", len(snap.Propulsion), len(snap.Mechanisms))
	return sectionCard(gtx, th, "PROPULSION, MECHANISMS & SYSTEM EVENTS", sub, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, 8)

		if len(snap.Propulsion) > 0 {
			limit := min(len(snap.Propulsion), 2)
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				cols := make([]layout.FlexChild, 0, limit*2)
				for i := 0; i < limit; i++ {
					u := snap.Propulsion[i]
					if i > 0 {
						cols = append(cols, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
					}
					accent := th.Pal.BorderStrong
					if u.Fault {
						accent = th.Pal.StatusCritical
					} else if u.Running {
						accent = th.Pal.AccentPrimary
					} else if u.Starting {
						accent = th.Pal.StatusCaution
					}
					cols = append(cols, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return propulsionTile(gtx, th, u, accent)
					}))
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, cols...)
			}))
			children = append(children, layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout))
		}

		if len(snap.Mechanisms) > 0 {
			tableRows := make([][]components.TableCell, 0, len(snap.Mechanisms))
			for i := 0; i < len(snap.Mechanisms); i++ {
				m := snap.Mechanisms[i]
				tone := components.ToneNeutral
				if m.Active {
					tone = components.ToneAccent
				}
				tableRows = append(tableRows, []components.TableCell{
					{Text: m.Name},
					{Text: m.Value, Tone: tone},
				})
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.DenseGridTable(gtx, th, []string{"Mechanism / Joint", "Position / State"}, []float32{0.58, 0.42}, tableRows)
			}))
		}

		if len(snap.Events) > 0 {
			evts := append([]string(nil), snap.Events...)
			sort.Strings(evts)
			if len(evts) > 3 {
				evts = evts[:3]
			}
			evtText := strings.Join(evts, "  |  ")
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Body2(th.Mat, "EVENTS: "+evtText)
					lbl.TextSize = unit.Sp(12)
					lbl.Color = th.Pal.StatusCaution
					lbl.MaxLines = 2
					return lbl.Layout(gtx)
				}),
			)
		}

		if len(children) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, "All subsystems nominal. Use Fault Injection or Breakers to verify physical response.")
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.TextSecondary
				return lbl.Layout(gtx)
			}))
		}

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}
