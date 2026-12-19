package engpanels

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

var (
	reservoirMediumLabels = []string{"Jet-A", "Avgas 100LL", "LH2", "Water Ballast"}
	reservoirMediumIDs    = []string{"jet_a", "avgas_100ll", "lh2", "water_ballast"}
)

// ReservoirBoundsConfig stores user-authored conformal primary & body reservoir bounds.
type ReservoirBoundsConfig struct {
	PrimaryEtaIn    float64
	PrimaryEtaOut   float64
	FrontBoundFrac  float64
	RearBoundFrac   float64
	BodyXStartFrac  float64
	BodyXEndFrac    float64
	BodyFloorZFrac  float64
	BodyCeilZFrac   float64
	MediumID        string
}

// FluidBurnStep is one depletion step along a volumetric fluid-burn curve.
type FluidBurnStep struct {
	FillFraction float64
	VolumeLiters float64
	MassKg       float64
	CGCAD        math3d.Vec3
}

// FluidBurnSummary holds evaluated fluid-burn CG excursion metrics for the UI table.
type FluidBurnSummary struct {
	FullLiters float64
	FullMassKg float64
	CGTravelXM float64
	CGTravelYM float64
	CGTravelZM float64
	Steps      []FluidBurnStep
}

// ReferenceEnvelopeSummary describes an attached Keep-In or Keep-Out STEP/STL envelope.
type ReferenceEnvelopeSummary struct {
	ID          string
	Name        string
	IsKeepOut   bool
	VolumeM3    float64
	TriangleCnt int
}

type compositesAuxState struct {
	bounds       ReservoirBoundsConfig
	sloshRollDeg float64
	lastRoll     float64
	medIdx       int
	medClicks    [4]widget.Clickable

	slEtaIn     widget.Float
	slEtaOut    widget.Float
	slFrontFrac widget.Float
	slRearFrac  widget.Float
	slBodyX0    widget.Float
	slBodyX1    widget.Float
	slBodyZ0    widget.Float
	slBodyZ1    widget.Float
	slTankRoll  widget.Float

	envList        widget.List
	envDelClicks   map[string]*widget.Clickable
	btnClearEnvs   widget.Clickable
	togShowTanks3D widget.Clickable
	showTanks3D    bool
}

func defaultReservoirBoundsConfig() ReservoirBoundsConfig {
	return ReservoirBoundsConfig{
		PrimaryEtaIn:   0.12,
		PrimaryEtaOut:  0.78,
		FrontBoundFrac: 0.18,
		RearBoundFrac:  0.66,
		BodyXStartFrac: 0.30,
		BodyXEndFrac:   0.62,
		BodyFloorZFrac: 0.05,
		BodyCeilZFrac:  0.55,
		MediumID:       reservoirMediumIDs[0],
	}
}

func (p *CompositesPanel) initAux() {
	p.aux.bounds = defaultReservoirBoundsConfig()
	p.aux.sloshRollDeg = 0.0
	p.aux.medIdx = 0
	p.aux.envList.Axis = layout.Vertical
	p.aux.envDelClicks = make(map[string]*widget.Clickable)
}

func clampPanelFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// SetOnSceneDirty registers the viewport scene-rebuild callback.
func (p *CompositesPanel) SetOnSceneDirty(fn func()) {
	p.mu.Lock()
	p.OnSceneDirty = fn
	p.mu.Unlock()
}

// ShowConformalTanks reports whether the 3D conformal reservoir overlay is active.
func (p *CompositesPanel) ShowConformalTanks() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	on := p.aux.showTanks3D
	p.mu.Unlock()
	return on
}

// SetShowConformalTanks toggles the 3D conformal reservoir overlay and notifies OnSceneDirty.
func (p *CompositesPanel) SetShowConformalTanks(on bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.aux.showTanks3D = on
	p.mu.Unlock()
	p.notifySceneDirty()
}

func (p *CompositesPanel) notifySceneDirty() {
	p.mu.Lock()
	fn := p.OnSceneDirty
	p.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// ReservoirBounds returns the current user-authored conformal reservoir bounds.
func (p *CompositesPanel) ReservoirBounds() ReservoirBoundsConfig {
	p.ensureInit()
	return p.aux.bounds
}

// SetPrimaryReservoirBounds updates spanwise and chordwise primary reservoir bounds.
func (p *CompositesPanel) SetPrimaryReservoirBounds(etaIn, etaOut, frontFrac, rearFrac float64) {
	p.ensureInit()
	if !isFinite(etaIn) || !isFinite(etaOut) || !isFinite(frontFrac) || !isFinite(rearFrac) {
		return
	}
	in := clampPanelFloat(etaIn, 0.02, 0.70)
	out := clampPanelFloat(etaOut, in+0.05, 0.95)
	fs := clampPanelFloat(frontFrac, 0.10, 0.45)
	rs := clampPanelFloat(rearFrac, fs+0.08, 0.85)
	p.aux.bounds.PrimaryEtaIn = in
	p.aux.bounds.PrimaryEtaOut = out
	p.aux.bounds.FrontBoundFrac = fs
	p.aux.bounds.RearBoundFrac = rs
	p.burnDirty = true
	p.syncBoundsToHost()
	p.notifySceneDirty()
}

// SetBodyReservoirBounds updates axial and vertical body reservoir bounds.
func (p *CompositesPanel) SetBodyReservoirBounds(xStartFrac, xEndFrac, floorZFrac, ceilZFrac float64) {
	p.ensureInit()
	if !isFinite(xStartFrac) || !isFinite(xEndFrac) || !isFinite(floorZFrac) || !isFinite(ceilZFrac) {
		return
	}
	xs := clampPanelFloat(xStartFrac, 0.05, 0.75)
	xe := clampPanelFloat(xEndFrac, xs+0.08, 0.95)
	fz := clampPanelFloat(floorZFrac, 0.02, 0.60)
	cz := clampPanelFloat(ceilZFrac, fz+0.10, 0.95)
	p.aux.bounds.BodyXStartFrac = xs
	p.aux.bounds.BodyXEndFrac = xe
	p.aux.bounds.BodyFloorZFrac = fz
	p.aux.bounds.BodyCeilZFrac = cz
	p.burnDirty = true
	p.syncBoundsToHost()
	p.notifySceneDirty()
}

// SetReservoirMedium updates the fluid medium identifier for volumetric burn calculations.
func (p *CompositesPanel) SetReservoirMedium(medID string) {
	p.ensureInit()
	for i, mk := range reservoirMediumIDs {
		if mk == medID {
			p.aux.medIdx = i
			p.aux.bounds.MediumID = medID
			p.burnDirty = true
			p.syncBoundsToHost()
			p.notifySceneDirty()
			return
		}
	}
}

// SetSloshAttitude updates both Pitch and Roll attitude angles in degrees.
func (p *CompositesPanel) SetSloshAttitude(pitchDeg, rollDeg float64) {
	p.ensureInit()
	if !isFinite(pitchDeg) || !isFinite(rollDeg) {
		return
	}
	p.sloshPitchDeg = clampPanelFloat(pitchDeg, -20.0, 20.0)
	p.aux.sloshRollDeg = clampPanelFloat(rollDeg, -45.0, 45.0)
	p.burnDirty = true
	p.syncBoundsToHost()
}

// SloshAttitude returns the current (pitchDeg, rollDeg) slosh attitude.
func (p *CompositesPanel) SloshAttitude() (float64, float64) {
	p.ensureInit()
	return p.sloshPitchDeg, p.aux.sloshRollDeg
}

// BurnSummary refreshes calculations if needed and returns the current burn-curve summary.
func (p *CompositesPanel) BurnSummary() FluidBurnSummary {
	p.ensureInit()
	p.refreshCalculations()
	return p.burnCache
}

// DeleteEnvelope removes a Keep-In / Keep-Out reference envelope by ID via HostHooks.
func (p *CompositesPanel) DeleteEnvelope(id string) bool {
	p.ensureInit()
	if p.hooks.DeleteEnvelope == nil || id == "" {
		return false
	}
	removed := p.hooks.DeleteEnvelope(id)
	if removed {
		delete(p.aux.envDelClicks, id)
		if p.hooks.OnMarkDirty != nil {
			p.hooks.OnMarkDirty()
		}
		p.notifySceneDirty()
	}
	return removed
}

// ClearEnvelopesUndoable clears all Keep-In / Keep-Out envelopes via HostHooks.
func (p *CompositesPanel) ClearEnvelopesUndoable() int {
	p.ensureInit()
	if p.hooks.ClearEnvelopes == nil {
		return 0
	}
	n := p.hooks.ClearEnvelopes()
	if n > 0 {
		clear(p.aux.envDelClicks)
		if p.hooks.OnMarkDirty != nil {
			p.hooks.OnMarkDirty()
		}
		p.notifySceneDirty()
	}
	return n
}

func (p *CompositesPanel) syncBoundsToHost() {
	if p.hooks.OnBoundsChanged != nil {
		p.hooks.OnBoundsChanged(p.aux.bounds, p.sloshPitchDeg, p.aux.sloshRollDeg)
	}
	if p.hooks.OnMarkDirty != nil {
		p.hooks.OnMarkDirty()
	}
}

func (p *CompositesPanel) layoutVolumetricTanksCard(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	b := p.aux.bounds
	headers := []string{"Fill", "Vol (L)", "Mass (kg)", "X_CG (m)", "Y_CG (m)", "Z_CG (m)"}
	weights := []float32{0.13, 0.17, 0.18, 0.18, 0.17, 0.17}
	rows := make([][]components.TableCell, 0, len(p.burnCache.Steps))
	for _, st := range p.burnCache.Steps {
		rows = append(rows, []components.TableCell{
			{Text: fmt.Sprintf("%.0f%%", st.FillFraction*100.0)},
			{Text: fmt.Sprintf("%.1f", st.VolumeLiters)},
			{Text: fmt.Sprintf("%.1f", st.MassKg)},
			{Text: fmt.Sprintf("%.3f", st.CGCAD.X)},
			{Text: fmt.Sprintf("%+.3f", st.CGCAD.Y)},
			{Text: fmt.Sprintf("%+.3f", st.CGCAD.Z)},
		})
	}

	return components.Card(gtx, th, "Conformal Reservoir Bounds & Attitude Slosh (100% -> 0%)", func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					on := p.ShowConformalTanks()
					return components.ToolButton(gtx, th, &p.aux.togShowTanks3D, "Show 3D Conformal Reservoirs", on, func() {
						p.SetShowConformalTanks(!on)
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.SegmentedControl(gtx, th, reservoirMediumLabels, p.aux.medIdx, p.aux.medClicks[:], components.SegmentedOpts{
						FullWidth: true,
						HeightDp:  unit.Dp(24),
					}, func(idx int) {
						if idx >= 0 && idx < len(reservoirMediumIDs) {
							p.SetReservoirMedium(reservoirMediumIDs[idx])
						}
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Primary Eta In", fmt.Sprintf("%.2f", b.PrimaryEtaIn), &p.aux.slEtaIn, b.PrimaryEtaIn, 0.02, 0.70)
				if ev.Changed {
					p.SetPrimaryReservoirBounds(ev.Value, b.PrimaryEtaOut, b.FrontBoundFrac, b.RearBoundFrac)
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Primary Eta Out", fmt.Sprintf("%.2f", b.PrimaryEtaOut), &p.aux.slEtaOut, b.PrimaryEtaOut, 0.20, 0.95)
				if ev.Changed {
					p.SetPrimaryReservoirBounds(b.PrimaryEtaIn, ev.Value, b.FrontBoundFrac, b.RearBoundFrac)
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Front Bound x/c", fmt.Sprintf("%.2f", b.FrontBoundFrac), &p.aux.slFrontFrac, b.FrontBoundFrac, 0.10, 0.45)
				if ev.Changed {
					p.SetPrimaryReservoirBounds(b.PrimaryEtaIn, b.PrimaryEtaOut, ev.Value, b.RearBoundFrac)
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Rear Bound x/c", fmt.Sprintf("%.2f", b.RearBoundFrac), &p.aux.slRearFrac, b.RearBoundFrac, 0.40, 0.85)
				if ev.Changed {
					p.SetPrimaryReservoirBounds(b.PrimaryEtaIn, b.PrimaryEtaOut, b.FrontBoundFrac, ev.Value)
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Body X Start", fmt.Sprintf("%.0f%%", b.BodyXStartFrac*100.0), &p.aux.slBodyX0, b.BodyXStartFrac*100.0, 5.0, 75.0)
				if ev.Changed {
					p.SetBodyReservoirBounds(ev.Value/100.0, b.BodyXEndFrac, b.BodyFloorZFrac, b.BodyCeilZFrac)
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Body X End", fmt.Sprintf("%.0f%%", b.BodyXEndFrac*100.0), &p.aux.slBodyX1, b.BodyXEndFrac*100.0, 20.0, 95.0)
				if ev.Changed {
					p.SetBodyReservoirBounds(b.BodyXStartFrac, ev.Value/100.0, b.BodyFloorZFrac, b.BodyCeilZFrac)
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Body Floor Z", fmt.Sprintf("%.0f%%", b.BodyFloorZFrac*100.0), &p.aux.slBodyZ0, b.BodyFloorZFrac*100.0, 2.0, 60.0)
				if ev.Changed {
					p.SetBodyReservoirBounds(b.BodyXStartFrac, b.BodyXEndFrac, ev.Value/100.0, b.BodyCeilZFrac)
				}
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Body Ceiling Z", fmt.Sprintf("%.0f%%", b.BodyCeilZFrac*100.0), &p.aux.slBodyZ1, b.BodyCeilZFrac*100.0, 25.0, 95.0)
				if ev.Changed {
					p.SetBodyReservoirBounds(b.BodyXStartFrac, b.BodyXEndFrac, b.BodyFloorZFrac, ev.Value/100.0)
				}
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.Divider(gtx, th) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Pitch Attitude", fmt.Sprintf("%+.1f deg", p.sloshPitchDeg), &p.slTankPitch, p.sloshPitchDeg, -20.0, 20.0)
				if ev.Changed {
					p.SetSloshAttitude(ev.Value, p.aux.sloshRollDeg)
				}
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Roll Attitude (Bank)", fmt.Sprintf("%+.1f deg", p.aux.sloshRollDeg), &p.aux.slTankRoll, p.aux.sloshRollDeg, -45.0, 45.0)
				if ev.Changed {
					p.SetSloshAttitude(p.sloshPitchDeg, ev.Value)
				}
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(layout.Context) layout.Dimensions { return dims })
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				summary := fmt.Sprintf(
					"Slosh CG Travel: dX %.0f mm | dY %.0f mm | dZ %.0f mm (Full %.1f L / %.1f kg)",
					p.burnCache.CGTravelXM*1000.0,
					p.burnCache.CGTravelYM*1000.0,
					p.burnCache.CGTravelZM*1000.0,
					p.burnCache.FullLiters,
					p.burnCache.FullMassKg,
				)
				lbl := components.Label(th, summary)
				lbl.TextSize = minPanelTextSize
				lbl.Font.Weight = font.Medium
				lbl.Color = th.Pal.TextSecondary
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return lbl.Layout(gtx, th)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				maxH := gtx.Dp(unit.Dp(170))
				tgtx := gtx
				if tgtx.Constraints.Max.Y > maxH {
					tgtx.Constraints.Max.Y = maxH
				}
				tgtx.Constraints.Min.Y = 0
				return components.DataTableVirtual(tgtx, th, &p.burnList, headers, weights, rows)
			}),
		)
	})
}

func (p *CompositesPanel) layoutReferenceEnvelopesCard(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	var envs []ReferenceEnvelopeSummary
	if p.hooks.ReferenceEnvelopes != nil {
		envs = p.hooks.ReferenceEnvelopes()
	}

	activeIDs := make(map[string]struct{}, len(envs))
	for _, env := range envs {
		activeIDs[env.ID] = struct{}{}
		if _, ok := p.aux.envDelClicks[env.ID]; !ok {
			p.aux.envDelClicks[env.ID] = new(widget.Clickable)
		}
	}
	for id := range p.aux.envDelClicks {
		if _, ok := activeIDs[id]; !ok {
			delete(p.aux.envDelClicks, id)
		}
	}

	return components.Card(gtx, th, "Keep-In / Keep-Out Reference Envelopes", func(gtx layout.Context) layout.Dimensions {
		if len(envs) == 0 {
			lbl := components.Label(th, "No Keep-In or Keep-Out STEP/STL envelopes attached. Import via File -> Import Reference Envelope.")
			lbl.TextSize = minPanelTextSize
			lbl.Color = th.Pal.TextSecondary
			return lbl.Layout(gtx, th)
		}

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							lbl := components.Label(th, fmt.Sprintf("%d envelope(s) active (deletions are Undo-safe)", len(envs)))
							lbl.TextSize = minPanelTextSize
							lbl.Color = th.Pal.TextSecondary
							return lbl.Layout(gtx, th)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Button(gtx, th, &p.aux.btnClearEnvs, "Clear All", components.ButtonGhost, components.ButtonCompact, false, func() {
								p.ClearEnvelopesUndoable()
							})
						}),
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				maxH := gtx.Dp(unit.Dp(180))
				lgtx := gtx
				if lgtx.Constraints.Max.Y > maxH {
					lgtx.Constraints.Max.Y = maxH
				}
				lgtx.Constraints.Min.Y = 0
				return p.aux.envList.Layout(lgtx, len(envs), func(gtx layout.Context, idx int) layout.Dimensions {
					env := envs[idx]
					clk := p.aux.envDelClicks[env.ID]
					badgeTxt := "KEEP-IN"
					tone := components.ToneNominal
					if env.IsKeepOut {
						badgeTxt = "KEEP-OUT"
						tone = components.ToneCaution
					}
					name := env.Name
					if name == "" {
						name = env.ID
					}
					meta := fmt.Sprintf("%.3f m^3 | %d tris", env.VolumeM3, env.TriangleCnt)
					return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return components.Badge(gtx, th, badgeTxt, tone)
								})
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								lbl := components.Label(th, fmt.Sprintf("%s (%s)", name, meta))
								lbl.TextSize = minPanelTextSize
								lbl.MaxLines = 1
								return lbl.Layout(gtx, th)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								id := env.ID
								return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return components.Button(gtx, th, clk, "Delete", components.ButtonGhost, components.ButtonCompact, false, func() {
										p.DeleteEnvelope(id)
									})
								})
							}),
						)
					})
				})
			}),
		)
	})
}
