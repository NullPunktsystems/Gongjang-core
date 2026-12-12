// Package controls provides a vehicle-agnostic interactive cockpit, helm, and
// console control deck with hardware bus signal encoding, guarded switch
// interlocks, power-loss fail-safe outputs, and annunciator/gauge feedback.
package controls

import (
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/hwproto"
)

// Protocol constants extending hwproto.Protocol for vehicle control buses.
const (
	ProtocolCANFD    hwproto.Protocol = "can_fd"
	ProtocolNMEA2000 hwproto.Protocol = "nmea2000"
)

// ControlKind identifies the physical interaction model of a control widget.
type ControlKind string

const (
	ToggleSwitch  ControlKind = "toggle_switch"
	PushButton    ControlKind = "push_button"
	GuardedSwitch ControlKind = "guarded_switch"
	RotaryKnob    ControlKind = "rotary_knob"
	AnalogLever   ControlKind = "analog_lever"
	Axis2D        ControlKind = "axis_2d"
)

// AnnunciatorSeverity classifies warning lamp urgency.
type AnnunciatorSeverity string

const (
	SeverityOff      AnnunciatorSeverity = "OFF"
	SeverityNominal  AnnunciatorSeverity = "NOMINAL"
	SeverityAdvisory AnnunciatorSeverity = "ADVISORY"
	SeverityCaution  AnnunciatorSeverity = "CAUTION"
	SeverityWarning  AnnunciatorSeverity = "WARNING"
)

// Sentinel errors returned by ControlDeck operations.
var (
	ErrWidgetNotFound = errors.New("controls: widget not found")
	ErrInvalidKind    = errors.New("controls: operation incompatible with widget kind")
	ErrGuardClosed    = errors.New("controls: safety guard is closed")
	ErrNotGuarded     = errors.New("controls: widget does not have a safety guard")
	ErrInvalidDetent  = errors.New("controls: detent index out of range")
	ErrNonFiniteValue = errors.New("controls: value must be finite")
)

// ControlWidget represents a single physical switch, button, knob, lever, or
// 2-axis stick/helm bound to a hardware wire or bus channel.
type ControlWidget struct {
	ID            string           `json:"id"`
	Label         string           `json:"label"`
	Group         string           `json:"group"`
	Kind          ControlKind      `json:"kind"`
	Detents       []string         `json:"detents,omitempty"`
	Min           float64          `json:"min"`
	Max           float64          `json:"max"`
	MinY          float64          `json:"min_y,omitempty"`
	MaxY          float64          `json:"max_y,omitempty"`
	Value         float64          `json:"value"`
	ValueY        float64          `json:"value_y,omitempty"`
	BoolState     bool             `json:"bool_state"`
	Guarded       bool             `json:"guarded"`
	GuardOpen     bool             `json:"guard_open"`
	BusProtocol   hwproto.Protocol `json:"bus_protocol"`
	BusChannel    string           `json:"bus_channel"`
	BusChannelY   string           `json:"bus_channel_y,omitempty"`
	FailSafeValue float64          `json:"failsafe_value"`
	Powered       bool             `json:"powered"`
	AlwaysLive    bool             `json:"always_live,omitempty"`
}

// Annunciator represents a status or caution/warning indicator lamp.
type Annunciator struct {
	ID       string              `json:"id"`
	Label    string              `json:"label"`
	Severity AnnunciatorSeverity `json:"severity"`
	Lit      bool                `json:"lit"`
	Text     string              `json:"text"`
}

// GaugeReadout represents a numeric instrument readout with warning thresholds.
type GaugeReadout struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Unit     string  `json:"unit"`
	Value    float64 `json:"value"`
	Min      float64 `json:"min"`
	Max      float64 `json:"max"`
	WarnLow  float64 `json:"warn_low"`
	WarnHigh float64 `json:"warn_high"`
	CritHigh float64 `json:"crit_high"`
}

// DeckSnapshot is a thread-safe deep copy of a ControlDeck's current state.
type DeckSnapshot struct {
	Name         string          `json:"name"`
	BusPowered   bool            `json:"bus_powered"`
	Widgets      []ControlWidget `json:"widgets"`
	Annunciators []Annunciator   `json:"annunciators"`
	Gauges       []GaugeReadout  `json:"gauges"`
}

// ControlDeck manages thread-safe interactive control state, bus signal encoding,
// and instrument feedback for any vehicle cockpit, marine helm, or test rig.
type ControlDeck struct {
	mu           sync.RWMutex
	name         string
	busPowered   bool
	widgets      []ControlWidget
	widgetIdx    map[string]int
	annunciators []Annunciator
	annIdx       map[string]int
	gauges       []GaugeReadout
	gaugeIdx     map[string]int
}

// NewControlDeck constructs a ControlDeck with deep-copied widgets, annunciators,
// and gauges. Bus power defaults to true.
func NewControlDeck(
	name string,
	widgets []ControlWidget,
	annunciators []Annunciator,
	gauges []GaugeReadout,
) *ControlDeck {
	d := &ControlDeck{
		name:         name,
		busPowered:   true,
		widgets:      make([]ControlWidget, 0, len(widgets)),
		widgetIdx:    make(map[string]int, len(widgets)),
		annunciators: make([]Annunciator, 0, len(annunciators)),
		annIdx:       make(map[string]int, len(annunciators)),
		gauges:       make([]GaugeReadout, 0, len(gauges)),
		gaugeIdx:     make(map[string]int, len(gauges)),
	}

	for _, w := range widgets {
		if w.ID == "" {
			continue
		}
		cp := cloneWidget(w)
		if cp.Kind == GuardedSwitch {
			cp.Guarded = true
		}
		if cp.Kind == RotaryKnob && len(cp.Detents) > 0 && cp.Max == 0 && cp.Min == 0 {
			cp.Max = float64(len(cp.Detents) - 1)
		}
		if cp.Kind == Axis2D && cp.MinY == 0 && cp.MaxY == 0 {
			cp.MinY = cp.Min
			cp.MaxY = cp.Max
		}
		if idx, exists := d.widgetIdx[cp.ID]; exists {
			d.widgets[idx] = cp
			continue
		}
		d.widgetIdx[cp.ID] = len(d.widgets)
		d.widgets = append(d.widgets, cp)
	}

	for _, a := range annunciators {
		if a.ID == "" {
			continue
		}
		if idx, exists := d.annIdx[a.ID]; exists {
			d.annunciators[idx] = a
			continue
		}
		d.annIdx[a.ID] = len(d.annunciators)
		d.annunciators = append(d.annunciators, a)
	}

	for _, g := range gauges {
		if g.ID == "" {
			continue
		}
		if !isFinite(g.Value) {
			g.Value = 0
		}
		if idx, exists := d.gaugeIdx[g.ID]; exists {
			d.gauges[idx] = g
			continue
		}
		d.gaugeIdx[g.ID] = len(d.gauges)
		d.gauges = append(d.gauges, g)
	}

	return d
}

// SetBusPower sets the deck-wide electrical bus power state. When false, all
// non-AlwaysLive widgets output their fail-safe values on EncodeBusSignals.
func (d *ControlDeck) SetBusPower(powered bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.busPowered = powered
}

// SetWidgetPower sets the individual power state of a single control widget.
func (d *ControlDeck) SetWidgetPower(id string, powered bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx, ok := d.widgetIdx[id]
	if !ok {
		return fmt.Errorf("set widget power %q: %w", id, ErrWidgetNotFound)
	}
	d.widgets[idx].Powered = powered
	return nil
}

// LiftGuard opens or closes the physical safety guard on a guarded switch or button.
func (d *ControlDeck) LiftGuard(id string, open bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx, ok := d.widgetIdx[id]
	if !ok {
		return fmt.Errorf("lift guard %q: %w", id, ErrWidgetNotFound)
	}
	w := &d.widgets[idx]
	if !w.Guarded && w.Kind != GuardedSwitch {
		return fmt.Errorf("lift guard %q: %w", id, ErrNotGuarded)
	}
	w.GuardOpen = open
	return nil
}

// SetToggle sets the boolean state of a ToggleSwitch or GuardedSwitch.
// If the switch is guarded and its guard is closed, ErrGuardClosed is returned.
func (d *ControlDeck) SetToggle(id string, on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx, ok := d.widgetIdx[id]
	if !ok {
		return fmt.Errorf("set toggle %q: %w", id, ErrWidgetNotFound)
	}
	w := &d.widgets[idx]
	if w.Kind != ToggleSwitch && w.Kind != GuardedSwitch {
		return fmt.Errorf("set toggle %q (%s): %w", id, w.Kind, ErrInvalidKind)
	}
	if (w.Guarded || w.Kind == GuardedSwitch) && !w.GuardOpen {
		return fmt.Errorf("set toggle %q: %w", id, ErrGuardClosed)
	}
	w.BoolState = on
	if on {
		w.Value = 1
	} else {
		w.Value = 0
	}
	return nil
}

// PressButton sets the momentary pressed state of a PushButton.
// If the button is guarded and its guard is closed, ErrGuardClosed is returned.
func (d *ControlDeck) PressButton(id string, pressed bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx, ok := d.widgetIdx[id]
	if !ok {
		return fmt.Errorf("press button %q: %w", id, ErrWidgetNotFound)
	}
	w := &d.widgets[idx]
	if w.Kind != PushButton {
		return fmt.Errorf("press button %q (%s): %w", id, w.Kind, ErrInvalidKind)
	}
	if w.Guarded && !w.GuardOpen {
		return fmt.Errorf("press button %q: %w", id, ErrGuardClosed)
	}
	w.BoolState = pressed
	if pressed {
		w.Value = 1
	} else {
		w.Value = 0
	}
	return nil
}

// SetDetent selects a discrete detent position by 0-based index on a RotaryKnob.
func (d *ControlDeck) SetDetent(id string, index int) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx, ok := d.widgetIdx[id]
	if !ok {
		return fmt.Errorf("set detent %q: %w", id, ErrWidgetNotFound)
	}
	w := &d.widgets[idx]
	if w.Kind != RotaryKnob {
		return fmt.Errorf("set detent %q (%s): %w", id, w.Kind, ErrInvalidKind)
	}
	if index < 0 || index >= len(w.Detents) {
		return fmt.Errorf("set detent %q index %d: %w", id, index, ErrInvalidDetent)
	}
	w.Value = float64(index)
	w.BoolState = index > 0
	return nil
}

// SetAnalog sets a bounded finite scalar value on an AnalogLever or RotaryKnob.
func (d *ControlDeck) SetAnalog(id string, value float64) error {
	if !isFinite(value) {
		return fmt.Errorf("set analog %q: %w", id, ErrNonFiniteValue)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	idx, ok := d.widgetIdx[id]
	if !ok {
		return fmt.Errorf("set analog %q: %w", id, ErrWidgetNotFound)
	}
	w := &d.widgets[idx]
	if w.Kind != AnalogLever && w.Kind != RotaryKnob {
		return fmt.Errorf("set analog %q (%s): %w", id, w.Kind, ErrInvalidKind)
	}
	w.Value = clamp(value, w.Min, w.Max)
	w.BoolState = w.Value != 0
	return nil
}

// SetAxis2D sets bounded finite X and Y coordinates on an Axis2D control.
func (d *ControlDeck) SetAxis2D(id string, x, y float64) error {
	if !isFinite(x) || !isFinite(y) {
		return fmt.Errorf("set axis2d %q: %w", id, ErrNonFiniteValue)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	idx, ok := d.widgetIdx[id]
	if !ok {
		return fmt.Errorf("set axis2d %q: %w", id, ErrWidgetNotFound)
	}
	w := &d.widgets[idx]
	if w.Kind != Axis2D {
		return fmt.Errorf("set axis2d %q (%s): %w", id, w.Kind, ErrInvalidKind)
	}
	w.Value = clamp(x, w.Min, w.Max)
	w.ValueY = clamp(y, w.MinY, w.MaxY)
	w.BoolState = w.Value != 0 || w.ValueY != 0
	return nil
}

// EncodeBusSignals produces the live bus/wire signal map consumed by vehicle
// flight/helm computers and HIL benches. Unpowered controls emit their fail-safe
// values (default 0.0).
func (d *ControlDeck) EncodeBusSignals() map[string]float64 {
	d.mu.RLock()
	defer d.mu.RUnlock()

	signals := make(map[string]float64, len(d.widgets)+2)
	for _, w := range d.widgets {
		if w.BusChannel == "" && w.BusChannelY == "" {
			continue
		}
		powered := w.Powered && (d.busPowered || w.AlwaysLive)
		failSafe := sanitizeFinite(w.FailSafeValue, 0)

		if w.Kind == Axis2D {
			chX := w.BusChannel
			chY := w.BusChannelY
			if chY == "" && chX != "" {
				chY = chX + "_Y"
			}
			if !powered {
				if chX != "" {
					signals[chX] = failSafe
				}
				if chY != "" {
					signals[chY] = failSafe
				}
				continue
			}
			if chX != "" {
				signals[chX] = clamp(sanitizeFinite(w.Value, failSafe), w.Min, w.Max)
			}
			if chY != "" {
				signals[chY] = clamp(sanitizeFinite(w.ValueY, failSafe), w.MinY, w.MaxY)
			}
			continue
		}

		if w.BusChannel == "" {
			continue
		}
		if !powered {
			signals[w.BusChannel] = failSafe
			continue
		}

		switch w.Kind {
		case ToggleSwitch, GuardedSwitch, PushButton:
			if w.BoolState {
				signals[w.BusChannel] = 1.0
			} else {
				signals[w.BusChannel] = 0.0
			}
		case RotaryKnob, AnalogLever:
			signals[w.BusChannel] = clamp(sanitizeFinite(w.Value, failSafe), w.Min, w.Max)
		default:
			signals[w.BusChannel] = sanitizeFinite(w.Value, failSafe)
		}
	}

	return signals
}

// UpdateFeedback updates annunciator lamps and gauge readouts by ID, adding any
// previously unseen IDs. Non-finite gauge values are ignored.
func (d *ControlDeck) UpdateFeedback(annunciators []Annunciator, gauges []GaugeReadout) {
	d.mu.Lock()
	defer d.mu.Unlock()

	for _, a := range annunciators {
		if a.ID == "" {
			continue
		}
		if idx, exists := d.annIdx[a.ID]; exists {
			d.annunciators[idx] = a
		} else {
			d.annIdx[a.ID] = len(d.annunciators)
			d.annunciators = append(d.annunciators, a)
		}
	}

	for _, g := range gauges {
		if g.ID == "" || !isFinite(g.Value) {
			continue
		}
		if idx, exists := d.gaugeIdx[g.ID]; exists {
			d.gauges[idx] = g
		} else {
			d.gaugeIdx[g.ID] = len(d.gauges)
			d.gauges = append(d.gauges, g)
		}
	}
}

// Widget returns a copy of the named widget if present.
func (d *ControlDeck) Widget(id string) (ControlWidget, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	idx, ok := d.widgetIdx[id]
	if !ok {
		return ControlWidget{}, false
	}
	return cloneWidget(d.widgets[idx]), true
}

// Snapshot returns a thread-safe deep copy of the deck's complete state.
func (d *ControlDeck) Snapshot() DeckSnapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()

	widgets := make([]ControlWidget, len(d.widgets))
	for i, w := range d.widgets {
		widgets[i] = cloneWidget(w)
	}
	anns := make([]Annunciator, len(d.annunciators))
	copy(anns, d.annunciators)
	gauges := make([]GaugeReadout, len(d.gauges))
	copy(gauges, d.gauges)

	return DeckSnapshot{
		Name:         d.name,
		BusPowered:   d.busPowered,
		Widgets:      widgets,
		Annunciators: anns,
		Gauges:       gauges,
	}
}

// DefaultJetCockpitDeck builds a standard twin-engine jet cockpit control deck
// with electrical, fuel, propulsion, flight control, and utility bindings.
func DefaultJetCockpitDeck() *ControlDeck {
	widgets := []ControlWidget{
		{
			ID:          "master_batt",
			Label:       "Master Batt",
			Group:       "ELECTRICAL",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "BUS_MASTER_BATT",
			Powered:     true,
			AlwaysLive:  true,
		},
		{
			ID:          "avionics",
			Label:       "Avionics",
			Group:       "ELECTRICAL",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "BUS_AVIONICS",
			Powered:     true,
		},
		{
			ID:          "fuel_pump_l",
			Label:       "Fuel Pump L",
			Group:       "FUEL",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "FUEL_PUMP_L",
			Powered:     true,
		},
		{
			ID:          "fuel_pump_r",
			Label:       "Fuel Pump R",
			Group:       "FUEL",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "FUEL_PUMP_R",
			Powered:     true,
		},
		{
			ID:          "hyd_pump",
			Label:       "Hyd Pump",
			Group:       "SYSTEMS",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "HYD_PUMP",
			Powered:     true,
		},
		{
			ID:          "eng_start_l",
			Label:       "Eng Start L",
			Group:       "PROPULSION",
			Kind:        GuardedSwitch,
			Min:         0,
			Max:         1,
			Guarded:     true,
			BusProtocol: hwproto.ProtocolMIL1553B,
			BusChannel:  "ENG_START_L",
			Powered:     true,
		},
		{
			ID:          "eng_start_r",
			Label:       "Eng Start R",
			Group:       "PROPULSION",
			Kind:        GuardedSwitch,
			Min:         0,
			Max:         1,
			Guarded:     true,
			BusProtocol: hwproto.ProtocolMIL1553B,
			BusChannel:  "ENG_START_R",
			Powered:     true,
		},
		{
			ID:          "canopy",
			Label:       "Canopy",
			Group:       "SYSTEMS",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "CANOPY_CMD",
			Powered:     true,
		},
		{
			ID:          "gear",
			Label:       "Landing Gear",
			Group:       "SYSTEMS",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BoolState:   true,
			Value:       1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "GEAR_CMD",
			Powered:     true,
		},
		{
			ID:          "flaps",
			Label:       "Flaps",
			Group:       "FLIGHT_CONTROLS",
			Kind:        RotaryKnob,
			Detents:     []string{"UP", "15°", "30°"},
			Min:         0,
			Max:         2,
			BusProtocol: hwproto.ProtocolARINC429,
			BusChannel:  "FLAPS_DETENT",
			Powered:     true,
		},
		{
			ID:          "throttle_l",
			Label:       "Throttle L",
			Group:       "PROPULSION",
			Kind:        AnalogLever,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolARINC429,
			BusChannel:  "THROTTLE_L",
			Powered:     true,
		},
		{
			ID:          "throttle_r",
			Label:       "Throttle R",
			Group:       "PROPULSION",
			Kind:        AnalogLever,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolARINC429,
			BusChannel:  "THROTTLE_R",
			Powered:     true,
		},
		{
			ID:          "stick",
			Label:       "Stick Pitch/Roll",
			Group:       "FLIGHT_CONTROLS",
			Kind:        Axis2D,
			Min:         -1,
			Max:         1,
			MinY:        -1,
			MaxY:        1,
			BusProtocol: hwproto.ProtocolMIL1553B,
			BusChannel:  "STICK_ROLL",
			BusChannelY: "STICK_PITCH",
			Powered:     true,
		},
		{
			ID:          "rudder",
			Label:       "Rudder",
			Group:       "FLIGHT_CONTROLS",
			Kind:        AnalogLever,
			Min:         -1,
			Max:         1,
			BusProtocol: hwproto.ProtocolARINC429,
			BusChannel:  "RUDDER_CMD",
			Powered:     true,
		},
		{
			ID:          "brake",
			Label:       "Wheel Brake",
			Group:       "SYSTEMS",
			Kind:        AnalogLever,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "BRAKE_CMD",
			Powered:     true,
		},
	}

	annunciators := []Annunciator{
		{ID: "master_warn", Label: "MASTER WARN", Severity: SeverityOff, Text: "OK"},
		{ID: "master_caut", Label: "MASTER CAUT", Severity: SeverityOff, Text: "OK"},
		{ID: "hyd_low", Label: "HYD PRESS", Severity: SeverityCaution, Lit: true, Text: "LOW"},
		{ID: "canopy_open", Label: "CANOPY", Severity: SeverityAdvisory, Text: "CLOSED"},
	}

	gauges := []GaugeReadout{
		{ID: "bus_v", Label: "Bus Voltage", Unit: "V", Value: 28.0, Min: 0, Max: 32, WarnLow: 24, WarnHigh: 30, CritHigh: 31.5},
		{ID: "hyd_bar", Label: "Hyd Pressure", Unit: "bar", Value: 207.0, Min: 0, Max: 280, WarnLow: 140, WarnHigh: 240, CritHigh: 265},
		{ID: "rpm_l", Label: "Eng L N1", Unit: "%", Value: 0, Min: 0, Max: 110, WarnLow: 0, WarnHigh: 100, CritHigh: 105},
		{ID: "rpm_r", Label: "Eng R N1", Unit: "%", Value: 0, Min: 0, Max: 110, WarnLow: 0, WarnHigh: 100, CritHigh: 105},
	}

	return NewControlDeck("Jet Cockpit", widgets, annunciators, gauges)
}

// DefaultMarineHelmDeck builds a standard marine bridge/helm control deck with
// 48V electrical, navigation bus, bilge, ballast, propulsion, and helm controls.
func DefaultMarineHelmDeck() *ControlDeck {
	widgets := []ControlWidget{
		{
			ID:          "master_48v",
			Label:       "Master 48V",
			Group:       "ELECTRICAL",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "BUS_MASTER_48V",
			Powered:     true,
			AlwaysLive:  true,
		},
		{
			ID:          "nav_bus",
			Label:       "Nav / Bus",
			Group:       "ELECTRICAL",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: ProtocolNMEA2000,
			BusChannel:  "NAV_BUS_PWR",
			Powered:     true,
		},
		{
			ID:          "fuel_pump",
			Label:       "Fuel Pump",
			Group:       "FUEL",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "MARINE_FUEL_PUMP",
			Powered:     true,
		},
		{
			ID:          "bilge_pump",
			Label:       "Bilge Pump",
			Group:       "SYSTEMS",
			Kind:        ToggleSwitch,
			Min:         0,
			Max:         1,
			BusProtocol: hwproto.ProtocolDiscrete28V,
			BusChannel:  "BILGE_PUMP",
			Powered:     true,
		},
		{
			ID:          "ballast_trim",
			Label:       "Ballast Trim",
			Group:       "SYSTEMS",
			Kind:        AnalogLever,
			Min:         -1,
			Max:         1,
			BusProtocol: hwproto.ProtocolJ1939,
			BusChannel:  "BALLAST_TRIM",
			Powered:     true,
		},
		{
			ID:          "eng_start",
			Label:       "Engine Start",
			Group:       "PROPULSION",
			Kind:        GuardedSwitch,
			Min:         0,
			Max:         1,
			Guarded:     true,
			BusProtocol: hwproto.ProtocolJ1939,
			BusChannel:  "MARINE_ENG_START",
			Powered:     true,
		},
		{
			ID:          "bow_thruster",
			Label:       "Bow Thruster",
			Group:       "PROPULSION",
			Kind:        AnalogLever,
			Min:         -1,
			Max:         1,
			BusProtocol: ProtocolCANFD,
			BusChannel:  "BOW_THRUSTER",
			Powered:     true,
		},
		{
			ID:          "helm_wheel",
			Label:       "Helm Wheel",
			Group:       "HELM",
			Kind:        AnalogLever,
			Min:         -1,
			Max:         1,
			BusProtocol: ProtocolNMEA2000,
			BusChannel:  "HELM_WHEEL",
			Powered:     true,
		},
		{
			ID:          "throttle",
			Label:       "Throttle",
			Group:       "PROPULSION",
			Kind:        AnalogLever,
			Min:         -1,
			Max:         1,
			BusProtocol: hwproto.ProtocolJ1939,
			BusChannel:  "MARINE_THROTTLE",
			Powered:     true,
		},
		{
			ID:          "rudder_trim_tabs",
			Label:       "Rudder / Trim Tabs",
			Group:       "HELM",
			Kind:        Axis2D,
			Min:         -1,
			Max:         1,
			MinY:        -1,
			MaxY:        1,
			BusProtocol: ProtocolNMEA2000,
			BusChannel:  "RUDDER_CMD",
			BusChannelY: "TRIM_TABS_CMD",
			Powered:     true,
		},
	}

	annunciators := []Annunciator{
		{ID: "bilge_high", Label: "BILGE HIGH", Severity: SeverityOff, Text: "DRY"},
		{ID: "eng_temp", Label: "ENG TEMP", Severity: SeverityNominal, Lit: true, Text: "NORM"},
		{ID: "bus_48v_low", Label: "48V BUS", Severity: SeverityNominal, Lit: true, Text: "OK"},
	}

	gauges := []GaugeReadout{
		{ID: "bus_48v", Label: "48V Bus", Unit: "V", Value: 48.4, Min: 0, Max: 60, WarnLow: 42, WarnHigh: 56, CritHigh: 58.5},
		{ID: "eng_rpm", Label: "Engine RPM", Unit: "RPM", Value: 0, Min: 0, Max: 3600, WarnLow: 0, WarnHigh: 3100, CritHigh: 3400},
		{ID: "rudder_deg", Label: "Rudder", Unit: "deg", Value: 0, Min: -35, Max: 35, WarnLow: -35, WarnHigh: 35, CritHigh: 35},
	}

	return NewControlDeck("Marine Helm", widgets, annunciators, gauges)
}

func cloneWidget(w ControlWidget) ControlWidget {
	if len(w.Detents) > 0 {
		detents := make([]string, len(w.Detents))
		copy(detents, w.Detents)
		w.Detents = detents
	}
	return w
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func sanitizeFinite(v, fallback float64) float64 {
	if !isFinite(v) {
		return fallback
	}
	return v
}

func clamp(v, lo, hi float64) float64 {
	if lo > hi {
		lo, hi = hi, lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
