package engpanels

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/kinematics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Canonical joint preset identifiers.
const (
	KinPresetRetracted    = "Retracted"
	KinPresetIntermediate = "Intermediate"
	KinPresetDeployed     = "Deployed"
)

var kinematicsPresetLabels = []string{
	KinPresetRetracted,
	KinPresetIntermediate,
	KinPresetDeployed,
}

// KinematicsBinding describes what subsystems are present in the active host model.
type KinematicsBinding struct {
	HasMechanism  bool
	MechanismID   string
	HasActuator   bool
	ActuatorID    string
	ActuatorCount int
	MaxForceN     float64
	PrimaryDiaM   float64
	SecondaryDiaM float64
	BaseMassKg    float64
	BaseCGCAD     math3d.Vec3
	Rig           *kinematics.KinematicRig
}

// MechanismSliderInputs holds normalized [0,1] mechanism articulation commands.
type MechanismSliderInputs struct {
	PrimaryNorm   float64
	SecondaryNorm float64
	TertiaryNorm  float64
}

// MechanismMetrics holds evaluated mechanism geometry, mass, inertia, and envelope readouts.
type MechanismMetrics struct {
	PrimaryAngleDeg   float64
	SecondaryAngleDeg float64
	TertiaryDimM      float64
	ProjectedSpanM    float64
	AspectRatio       float64
	TotalMassKg       float64
	TotalCGCAD        math3d.Vec3
	RefChordM         float64
	CenterShiftXM     float64
	StowageLengthM    float64
	StowageWidthM     float64
	StowageHeightM    float64
	InertiaDiag       [3]float64
}

// VectoringSliderInputs holds gimbal/tilt actuator commands.
type VectoringSliderInputs struct {
	TiltDeg        float64
	GimbalPitchDeg float64
	GimbalYawDeg   float64
	ForceN         float64
}

// VectoringMetrics holds evaluated 3D force-moment wrench and equilibrium residuals.
type VectoringMetrics struct {
	UnitDirBody        math3d.Vec3
	ForceBodyN         math3d.Vec3
	MomentBodyNm       math3d.Vec3
	ForceResidualNormN float64
	IsBalanced         bool
}

// RotorSliderInputs holds ducted/coaxial actuator operating parameters.
type RotorSliderInputs struct {
	FlowSpeedMS       float64
	LipRadiusRatio    float64
	DiffuserRatio     float64
	TipClearanceRatio float64
	CoaxSpacingRatio  float64
	AutoBalanceTorque bool
}

// RotorMetrics holds evaluated ducted and coaxial actuator performance readouts.
type RotorMetrics struct {
	NetForceN          float64
	Augmentation       float64
	LipSharePct        float64
	FigureOfMerit      float64
	CrossoverSpeedMS   float64
	CoaxTotalForceN    float64
	CoaxNetTorqueNm    float64
	CoaxInterference   float64
	CoaxContraction    float64
	CoaxBalancedPitchD float64
}

// KinematicsLabels customizes domain-specific slider/section titles without leaking domain code.
type KinematicsLabels struct {
	MechanismSection string
	MechanismEmpty   string
	BoundMechLabel   string
	PrimarySlider    string
	SecondarySlider  string
	TertiarySlider   string
	VectoringSection string
	VectoringEmpty   string
	BoundActLabel    string
	RotorSection     string
	RotorEmpty       string
}

func defaultKinematicsLabels() KinematicsLabels {
	return KinematicsLabels{
		MechanismSection: "Articulated Linkages & Stowage",
		MechanismEmpty:   "No articulated mechanism bound to active model.",
		BoundMechLabel:   "Bound Assembly",
		PrimarySlider:    "Primary Articulation",
		SecondarySlider:  "Secondary Fold",
		TertiarySlider:   "Tertiary Stowage",
		VectoringSection: "Tilt & 2-Axis Vectoring Actuator",
		VectoringEmpty:   "No vectoring actuator bound to active model.",
		BoundActLabel:    "Bound Actuator",
		RotorSection:     "Shrouded & Coaxial Actuator Inspector",
		RotorEmpty:       "No shrouded or coaxial actuator bound to active model.",
	}
}

// KinematicsHooks connects KinematicsPanel to a host application's model and solvers.
type KinematicsHooks struct {
	Labels        KinematicsLabels
	SyncModel     func() (rev string, binding KinematicsBinding, ok bool)
	EvalMechanism func(in MechanismSliderInputs) (MechanismMetrics, error)
	EvalVectoring func(in VectoringSliderInputs, mech MechanismMetrics) (VectoringMetrics, error)
	EvalRotor     func(in RotorSliderInputs) (RotorMetrics, error)
	OnSceneDirty  func()
}

// KinematicsPanel renders interactive 3D joint presets, articulation mass/inertia readouts,
// 2-axis vectoring force-moment metrics, and shrouded/coaxial actuator tables.
type KinematicsPanel struct {
	hooks        KinematicsHooks
	labels       KinematicsLabels
	inited       bool
	lastModelRev string
	hasModel     bool

	scrollList   widget.List
	presetIdx    int
	presetClicks [3]widget.Clickable

	mechOpen     bool
	mechHdrClick widget.Clickable
	tvcOpen      bool
	tvcHdrClick  widget.Clickable
	edfOpen      bool
	edfHdrClick  widget.Clickable

	PrimaryNorm   float64
	SecondaryNorm float64
	TertiaryNorm  float64
	primarySld    widget.Float
	secondarySld  widget.Float
	tertiarySld   widget.Float

	TiltDeg        float64
	GimbalPitchDeg float64
	GimbalYawDeg   float64
	ForceN         float64
	forceTouched   bool
	tiltSlider     widget.Float
	pitchSlider    widget.Float
	yawSlider      widget.Float
	forceSlider    widget.Float

	FlowSpeedMS       float64
	LipRadiusRatio    float64
	DiffuserRatio     float64
	TipClearanceRatio float64
	CoaxSpacingRatio  float64
	AutoBalanceTorque bool
	speedSlider       widget.Float
	lipSlider         widget.Float
	diffuserSlider    widget.Float
	tipGapSlider      widget.Float
	coaxSpacingSlider widget.Float
	balanceTorqueBtn  widget.Clickable
	togShow3D         widget.Clickable

	OnSceneDirty func()
	showKin3D    bool

	binding     KinematicsBinding
	dirty       bool
	cachedMech  MechanismMetrics
	cachedVec   VectoringMetrics
	cachedRotor RotorMetrics
	cachedRig   *kinematics.KinematicSnapshot
	evalErr     string
}

// NewKinematicsPanel constructs a domain-agnostic KinematicsPanel.
func NewKinematicsPanel(hooks KinematicsHooks) *KinematicsPanel {
	lbl := defaultKinematicsLabels()
	if hooks.Labels.MechanismSection != "" {
		lbl.MechanismSection = hooks.Labels.MechanismSection
	}
	if hooks.Labels.MechanismEmpty != "" {
		lbl.MechanismEmpty = hooks.Labels.MechanismEmpty
	}
	if hooks.Labels.BoundMechLabel != "" {
		lbl.BoundMechLabel = hooks.Labels.BoundMechLabel
	}
	if hooks.Labels.PrimarySlider != "" {
		lbl.PrimarySlider = hooks.Labels.PrimarySlider
	}
	if hooks.Labels.SecondarySlider != "" {
		lbl.SecondarySlider = hooks.Labels.SecondarySlider
	}
	if hooks.Labels.TertiarySlider != "" {
		lbl.TertiarySlider = hooks.Labels.TertiarySlider
	}
	if hooks.Labels.VectoringSection != "" {
		lbl.VectoringSection = hooks.Labels.VectoringSection
	}
	if hooks.Labels.VectoringEmpty != "" {
		lbl.VectoringEmpty = hooks.Labels.VectoringEmpty
	}
	if hooks.Labels.BoundActLabel != "" {
		lbl.BoundActLabel = hooks.Labels.BoundActLabel
	}
	if hooks.Labels.RotorSection != "" {
		lbl.RotorSection = hooks.Labels.RotorSection
	}
	if hooks.Labels.RotorEmpty != "" {
		lbl.RotorEmpty = hooks.Labels.RotorEmpty
	}

	p := &KinematicsPanel{
		hooks:        hooks,
		labels:       lbl,
		OnSceneDirty: hooks.OnSceneDirty,
	}
	p.ensureInit()
	return p
}

// ID implements dock.Panel.
func (p *KinematicsPanel) ID() dock.PanelID { return "kinematics" }

// Title implements dock.Panel.
func (p *KinematicsPanel) Title() string { return "Kinematics" }

// SetOnSceneDirty registers the viewport scene-rebuild callback.
func (p *KinematicsPanel) SetOnSceneDirty(fn func()) {
	if p != nil {
		p.OnSceneDirty = fn
	}
}

// ShowKinematics reports whether the 3D kinematics overlay is active.
func (p *KinematicsPanel) ShowKinematics() bool {
	return p != nil && p.showKin3D
}

// SetShowKinematics toggles the 3D kinematics overlay and notifies OnSceneDirty.
func (p *KinematicsPanel) SetShowKinematics(on bool) {
	if p == nil {
		return
	}
	p.showKin3D = on
	if p.OnSceneDirty != nil {
		p.OnSceneDirty()
	}
}

func (p *KinematicsPanel) ensureInit() {
	if !p.inited {
		p.scrollList.Axis = layout.Vertical
		p.mechOpen = true
		p.tvcOpen = true
		p.edfOpen = true
		p.LipRadiusRatio = 0.08
		p.DiffuserRatio = 1.10
		p.TipClearanceRatio = 0.004
		p.CoaxSpacingRatio = 0.18
		p.AutoBalanceTorque = true
		p.dirty = true
		p.inited = true
	}
	p.syncFromHost()
	if p.dirty {
		p.recompute()
	}
}

func (p *KinematicsPanel) syncFromHost() {
	if p.hooks.SyncModel == nil {
		return
	}
	rev, bind, ok := p.hooks.SyncModel()
	if !ok {
		if p.hasModel {
			p.hasModel = false
			p.lastModelRev = ""
			p.binding = KinematicsBinding{}
			p.cachedMech = MechanismMetrics{}
			p.cachedVec = VectoringMetrics{}
			p.cachedRotor = RotorMetrics{}
			p.cachedRig = nil
			p.dirty = true
		}
		return
	}
	if p.hasModel && rev == p.lastModelRev {
		return
	}
	p.hasModel = true
	p.lastModelRev = rev
	p.binding = bind
	if bind.HasActuator && (!p.forceTouched || p.ForceN <= 0 || p.ForceN > bind.MaxForceN) {
		p.ForceN = 0.80 * max(bind.MaxForceN, 100.0)
	}
	p.dirty = true
}

// ApplyPreset sets the joint sliders to Retracted (0), Intermediate (0.5), or Deployed (1).
func (p *KinematicsPanel) ApplyPreset(presetName string) {
	p.ensureInit()
	switch presetName {
	case KinPresetRetracted:
		p.presetIdx = 0
		p.PrimaryNorm, p.SecondaryNorm, p.TertiaryNorm = 0.0, 0.0, 0.0
	case KinPresetIntermediate:
		p.presetIdx = 1
		p.PrimaryNorm, p.SecondaryNorm, p.TertiaryNorm = 0.5, 0.5, 0.5
	case KinPresetDeployed:
		p.presetIdx = 2
		p.PrimaryNorm, p.SecondaryNorm, p.TertiaryNorm = 1.0, 1.0, 1.0
	default:
		return
	}
	p.dirty = true
	p.recompute()
}

// MechanismSnapshot returns the latest evaluated mechanism metrics.
func (p *KinematicsPanel) MechanismSnapshot() MechanismMetrics {
	p.ensureInit()
	return p.cachedMech
}

// VectoringSnapshot returns the latest evaluated vectoring force-moment metrics.
func (p *KinematicsPanel) VectoringSnapshot() VectoringMetrics {
	p.ensureInit()
	return p.cachedVec
}

// RotorSnapshot returns the latest evaluated shrouded/coaxial actuator metrics.
func (p *KinematicsPanel) RotorSnapshot() RotorMetrics {
	p.ensureInit()
	return p.cachedRotor
}

func (p *KinematicsPanel) recompute() {
	p.evalErr = ""

	if p.binding.Rig != nil {
		snap, err := StepRigForPanel(p.binding.Rig, p.PrimaryNorm, p.SecondaryNorm, p.TertiaryNorm)
		if err != nil {
			p.evalErr = err.Error()
		} else {
			p.cachedRig = snap
		}
	}

	if p.binding.HasMechanism && p.hooks.EvalMechanism != nil {
		mech, err := p.hooks.EvalMechanism(MechanismSliderInputs{
			PrimaryNorm:   p.PrimaryNorm,
			SecondaryNorm: p.SecondaryNorm,
			TertiaryNorm:  p.TertiaryNorm,
		})
		if err != nil {
			p.evalErr = err.Error()
			p.dirty = false
			return
		}
		p.cachedMech = mech
	} else {
		p.cachedMech = MechanismMetrics{
			TotalMassKg: p.binding.BaseMassKg,
			TotalCGCAD:  p.binding.BaseCGCAD,
		}
	}

	if p.binding.HasActuator && p.hooks.EvalVectoring != nil {
		vec, err := p.hooks.EvalVectoring(VectoringSliderInputs{
			TiltDeg:        p.TiltDeg,
			GimbalPitchDeg: p.GimbalPitchDeg,
			GimbalYawDeg:   p.GimbalYawDeg,
			ForceN:         p.ForceN,
		}, p.cachedMech)
		if err != nil {
			p.evalErr = err.Error()
			p.dirty = false
			return
		}
		p.cachedVec = vec
	} else {
		p.cachedVec = VectoringMetrics{}
	}

	if p.binding.HasActuator && p.hooks.EvalRotor != nil {
		rot, err := p.hooks.EvalRotor(RotorSliderInputs{
			FlowSpeedMS:       p.FlowSpeedMS,
			LipRadiusRatio:    p.LipRadiusRatio,
			DiffuserRatio:     p.DiffuserRatio,
			TipClearanceRatio: p.TipClearanceRatio,
			CoaxSpacingRatio:  p.CoaxSpacingRatio,
			AutoBalanceTorque: p.AutoBalanceTorque,
		})
		if err != nil {
			p.evalErr = err.Error()
			p.dirty = false
			return
		}
		p.cachedRotor = rot
	} else {
		p.cachedRotor = RotorMetrics{}
	}

	p.dirty = false
	if p.inited && p.OnSceneDirty != nil {
		p.OnSceneDirty()
	}
}

// Layout renders the KinematicsPanel using core industrial UI primitives.
func (p *KinematicsPanel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	p.ensureInit()

	sections := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions { return p.layoutPresetHeader(gtx, th) },
		func(gtx layout.Context) layout.Dimensions { return p.layoutMechanismsSection(gtx, th) },
		func(gtx layout.Context) layout.Dimensions { return p.layoutVectoringSection(gtx, th) },
		func(gtx layout.Context) layout.Dimensions { return p.layoutRotorSection(gtx, th) },
	}

	return panelScrollList(gtx, th, &p.scrollList, len(sections), func(gtx layout.Context, idx int) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, sections[idx])
	})
}

func (p *KinematicsPanel) layoutPresetHeader(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return components.Card(gtx, th, "3D Joint State Presets", func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.SegmentedControl(
					gtx, th,
					kinematicsPresetLabels,
					p.presetIdx,
					p.presetClicks[:],
					components.SegmentedOpts{FullWidth: true, HeightDp: unit.Dp(26)},
					func(idx int) {
						if idx >= 0 && idx < len(kinematicsPresetLabels) {
							p.ApplyPreset(kinematicsPresetLabels[idx])
						}
					},
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					on := p.ShowKinematics()
					return components.ToolButton(gtx, th, &p.togShow3D, "3D Kinematics Overlay", on, func() {
						p.SetShowKinematics(!on)
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.evalErr == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, p.evalErr)
					lbl.TextSize = minPanelTextSize
					lbl.Color = th.Pal.StatusCritical
					return lbl.Layout(gtx, th)
				})
			}),
		)
	})
}

func (p *KinematicsPanel) layoutEmptyState(gtx layout.Context, th *theme.Theme, msg string) layout.Dimensions {
	return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := components.Label(th, msg)
		lbl.TextSize = minPanelTextSize
		lbl.Color = th.Pal.TextSecondary
		return lbl.Layout(gtx, th)
	})
}

func (p *KinematicsPanel) layoutMechanismsSection(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return components.Card(gtx, th, "", func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CategoryHeader(gtx, th, &p.mechHdrClick, p.labels.MechanismSection, p.mechOpen, func() {
					p.mechOpen = !p.mechOpen
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !p.mechOpen {
					return layout.Dimensions{}
				}
				if !p.binding.HasMechanism {
					return p.layoutEmptyState(gtx, th, p.labels.MechanismEmpty)
				}
				m := p.cachedMech
				kpis := []components.KPI{
					{
						Label: "Projected Span",
						Value: fmt.Sprintf("%.2f m (AR %.1f)", m.ProjectedSpanM, m.AspectRatio),
						Badge: fmt.Sprintf("%.0f deg", m.PrimaryAngleDeg),
						Tone:  components.ToneAccent,
					},
					{
						Label: "Total CG (CAD)",
						Value: fmt.Sprintf("(%.2f, %.2f, %.2f) m", m.TotalCGCAD.X, m.TotalCGCAD.Y, m.TotalCGCAD.Z),
						Badge: fmt.Sprintf("%.0f kg", m.TotalMassKg),
						Tone:  components.ToneNominal,
					},
					{
						Label: "Ref Chord / dX",
						Value: fmt.Sprintf("%.2f m / %+.2f m", m.RefChordM, m.CenterShiftXM),
					},
					{
						Label: "Stowage Box (LxWxH)",
						Value: fmt.Sprintf("%.2fx%.2fx%.2f m", m.StowageLengthM, m.StowageWidthM, m.StowageHeightM),
					},
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, p.labels.BoundMechLabel, p.binding.MechanismID, false)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, p.labels.PrimarySlider, fmt.Sprintf("%.1f deg", m.PrimaryAngleDeg),
							&p.primarySld, p.PrimaryNorm, 0.0, 1.0,
						)
						if ev.Changed {
							p.PrimaryNorm = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, p.labels.SecondarySlider, fmt.Sprintf("%.1f deg", m.SecondaryAngleDeg),
							&p.secondarySld, p.SecondaryNorm, 0.0, 1.0,
						)
						if ev.Changed {
							p.SecondaryNorm = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, p.labels.TertiarySlider, fmt.Sprintf("D %.2f m", m.TertiaryDimM),
							&p.tertiarySld, p.TertiaryNorm, 0.0, 1.0,
						)
						if ev.Changed {
							p.TertiaryNorm = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.KPIGrid(gtx, th, 2, kpis)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(
							gtx, th,
							"Inertia Ixx / Iyy / Izz",
							fmt.Sprintf("%.0f / %.0f / %.0f kg*m2", m.InertiaDiag[0], m.InertiaDiag[1], m.InertiaDiag[2]),
							false,
						)
					}),
				)
			}),
		)
	})
}

func (p *KinematicsPanel) layoutVectoringSection(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return components.Card(gtx, th, "", func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CategoryHeader(gtx, th, &p.tvcHdrClick, p.labels.VectoringSection, p.tvcOpen, func() {
					p.tvcOpen = !p.tvcOpen
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !p.tvcOpen {
					return layout.Dimensions{}
				}
				if !p.binding.HasActuator {
					return p.layoutEmptyState(gtx, th, p.labels.VectoringEmpty)
				}
				w := p.cachedVec
				trimTone := components.ToneCaution
				trimLabel := fmt.Sprintf("RESIDUAL %.0f N", w.ForceResidualNormN)
				if w.IsBalanced {
					trimTone = components.ToneNominal
					trimLabel = "EQUILIBRIUM"
				}
				maxF := max(p.binding.MaxForceN, 100.0)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, p.labels.BoundActLabel, fmt.Sprintf("%s (%d unit)", p.binding.ActuatorID, max(p.binding.ActuatorCount, 1)), false)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, "Mount Tilt", fmt.Sprintf("%.1f deg", p.TiltDeg),
							&p.tiltSlider, p.TiltDeg, -15.0, 105.0,
						)
						if ev.Changed {
							p.TiltDeg = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, "Gimbal Pitch", fmt.Sprintf("%+.1f deg", p.GimbalPitchDeg),
							&p.pitchSlider, p.GimbalPitchDeg, -20.0, 20.0,
						)
						if ev.Changed {
							p.GimbalPitchDeg = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, "Gimbal Yaw", fmt.Sprintf("%+.1f deg", p.GimbalYawDeg),
							&p.yawSlider, p.GimbalYawDeg, -20.0, 20.0,
						)
						if ev.Changed {
							p.GimbalYawDeg = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, "Actuator Force", fmt.Sprintf("%.0f N", p.ForceN),
							&p.forceSlider, p.ForceN, 0.0, maxF,
						)
						if ev.Changed {
							p.ForceN = ev.Value
							p.forceTouched = true
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "Unit Vector u_body", fmt.Sprintf("(%.3f, %.3f, %.3f)", w.UnitDirBody.X, w.UnitDirBody.Y, w.UnitDirBody.Z), false)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "Force F_body", fmt.Sprintf("(%.0f, %.0f, %.0f) N", w.ForceBodyN.X, w.ForceBodyN.Y, w.ForceBodyN.Z), true)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "Moment M_body", fmt.Sprintf("(%.0f, %.0f, %.0f) N*m", w.MomentBodyNm.X, w.MomentBodyNm.Y, w.MomentBodyNm.Z), false)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(4), Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.Badge(gtx, th, trimLabel, trimTone)
						})
					}),
				)
			}),
		)
	})
}

func (p *KinematicsPanel) layoutRotorSection(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return components.Card(gtx, th, "", func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.CategoryHeader(gtx, th, &p.edfHdrClick, p.labels.RotorSection, p.edfOpen, func() {
					p.edfOpen = !p.edfOpen
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !p.edfOpen {
					return layout.Dimensions{}
				}
				if !p.binding.HasActuator {
					return p.layoutEmptyState(gtx, th, p.labels.RotorEmpty)
				}
				r := p.cachedRotor
				augTone := components.ToneNominal
				if r.Augmentation < 1.0 {
					augTone = components.ToneCaution
				}
				rows := [][]components.TableCell{
					{
						{Text: fmt.Sprintf("Shrouded (D %.2fm)", p.binding.PrimaryDiaM)},
						{Text: fmt.Sprintf("%.1f N", r.NetForceN)},
						{Text: fmt.Sprintf("%.2fx (Lip %.0f%%)", r.Augmentation, r.LipSharePct), IsBadge: true, Tone: augTone},
						{Text: fmt.Sprintf("FM %.2f / V* %.0f m/s", r.FigureOfMerit, r.CrossoverSpeedMS)},
					},
					{
						{Text: fmt.Sprintf("Coaxial (D %.2fm)", p.binding.SecondaryDiaM)},
						{Text: fmt.Sprintf("%.1f N", r.CoaxTotalForceN)},
						{Text: fmt.Sprintf("dQ %+.2f N*m", r.CoaxNetTorqueNm), IsBadge: true, Tone: coaxialTorqueTone(r.CoaxNetTorqueNm)},
						{Text: fmt.Sprintf("k_int %.2f / A %.2f", r.CoaxInterference, r.CoaxContraction)},
					},
				}
				balanceLabel := "Torque Balance: OFF"
				if p.AutoBalanceTorque {
					balanceLabel = fmt.Sprintf("Torque Balance: ON (Lower %.1f deg)", r.CoaxBalancedPitchD)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, "Flow Speed V0", fmt.Sprintf("%.1f m/s", p.FlowSpeedMS),
							&p.speedSlider, p.FlowSpeedMS, 0.0, 110.0,
						)
						if ev.Changed {
							p.FlowSpeedMS = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, "Inlet Lip r_lip/D", fmt.Sprintf("%.3f", p.LipRadiusRatio),
							&p.lipSlider, p.LipRadiusRatio, 0.005, 0.16,
						)
						if ev.Changed {
							p.LipRadiusRatio = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, "Diffuser A_exit/A_d", fmt.Sprintf("%.2f", p.DiffuserRatio),
							&p.diffuserSlider, p.DiffuserRatio, 0.85, 1.30,
						)
						if ev.Changed {
							p.DiffuserRatio = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, "Tip Clearance gap/D", fmt.Sprintf("%.4f", p.TipClearanceRatio),
							&p.tipGapSlider, p.TipClearanceRatio, 0.001, 0.025,
						)
						if ev.Changed {
							p.TipClearanceRatio = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						dims, ev := components.FlyoutSliderRowCoalesced(
							gtx, th, "Coaxial Spacing h/D", fmt.Sprintf("%.2f", p.CoaxSpacingRatio),
							&p.coaxSpacingSlider, p.CoaxSpacingRatio, 0.08, 0.45,
						)
						if ev.Changed {
							p.CoaxSpacingRatio = ev.Value
							p.dirty = true
						}
						return dims
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(6), Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.ToolButton(gtx, th, &p.balanceTorqueBtn, balanceLabel, p.AutoBalanceTorque, func() {
								p.AutoBalanceTorque = !p.AutoBalanceTorque
								p.dirty = true
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.DenseGridTable(
							gtx, th,
							[]string{"Unit", "Net Force", "Augment / Torque", "Efficiency"},
							[]float32{1.2, 0.85, 1.25, 1.2},
							rows,
						)
					}),
				)
			}),
		)
	})
}

func coaxialTorqueTone(netTorqueNm float64) components.Tone {
	if math.Abs(netTorqueNm) < 0.5 {
		return components.ToneNominal
	}
	return components.ToneCaution
}
