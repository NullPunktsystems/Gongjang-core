package controls_test

import (
	"errors"
	"math"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/controls"
	"github.com/NullPunktsystems/Gongjang-core/pkg/hwproto"
)

func TestControlDeck_GuardedSwitchInterlock(t *testing.T) {
	t.Parallel()

	deck := controls.DefaultJetCockpitDeck()

	if err := deck.SetToggle("eng_start_l", true); !errors.Is(err, controls.ErrGuardClosed) {
		t.Fatalf("expected ErrGuardClosed when guard is closed, got %v", err)
	}
	if sigs := deck.EncodeBusSignals(); sigs["ENG_START_L"] != 0 {
		t.Fatalf("expected ENG_START_L=0 while guard closed, got %v", sigs["ENG_START_L"])
	}

	if err := deck.LiftGuard("eng_start_l", true); err != nil {
		t.Fatalf("LiftGuard(true) failed: %v", err)
	}
	if err := deck.SetToggle("eng_start_l", true); err != nil {
		t.Fatalf("SetToggle(true) after lifting guard failed: %v", err)
	}
	if sigs := deck.EncodeBusSignals(); sigs["ENG_START_L"] != 1.0 {
		t.Fatalf("expected ENG_START_L=1.0 after guard open + toggle on, got %v", sigs["ENG_START_L"])
	}

	// Closing guard locks subsequent toggle changes.
	if err := deck.LiftGuard("eng_start_l", false); err != nil {
		t.Fatalf("LiftGuard(false) failed: %v", err)
	}
	if err := deck.SetToggle("eng_start_l", false); !errors.Is(err, controls.ErrGuardClosed) {
		t.Fatalf("expected ErrGuardClosed after closing guard, got %v", err)
	}

	// Lifting guard on unguarded control returns ErrNotGuarded.
	if err := deck.LiftGuard("avionics", true); !errors.Is(err, controls.ErrNotGuarded) {
		t.Fatalf("expected ErrNotGuarded on avionics toggle, got %v", err)
	}
}

func TestControlDeck_BusSignalEncodingAndBounds(t *testing.T) {
	t.Parallel()

	deck := controls.NewControlDeck(
		"Bench Rig",
		[]controls.ControlWidget{
			{
				ID:          "estop",
				Label:       "E-Stop",
				Group:       "SAFETY",
				Kind:        controls.PushButton,
				Min:         0,
				Max:         1,
				Guarded:     true,
				BusProtocol: hwproto.ProtocolDiscrete28V,
				BusChannel:  "ESTOP_CMD",
				Powered:     true,
			},
			{
				ID:          "mode",
				Label:       "Mode",
				Group:       "SYSTEMS",
				Kind:        controls.RotaryKnob,
				Detents:     []string{"OFF", "RUN", "START"},
				BusProtocol: controls.ProtocolCANFD,
				BusChannel:  "MODE_SEL",
				Powered:     true,
			},
			{
				ID:          "throttle",
				Label:       "Throttle",
				Group:       "PROPULSION",
				Kind:        controls.AnalogLever,
				Min:         0,
				Max:         1,
				BusProtocol: hwproto.ProtocolARINC429,
				BusChannel:  "THROTTLE_CMD",
				Powered:     true,
			},
			{
				ID:          "stick",
				Label:       "Stick",
				Group:       "FLIGHT_CONTROLS",
				Kind:        controls.Axis2D,
				Min:         -1,
				Max:         1,
				BusProtocol: hwproto.ProtocolMIL1553B,
				BusChannel:  "STICK_X",
				BusChannelY: "STICK_Y",
				Powered:     true,
			},
		},
		nil,
		nil,
	)

	if err := deck.PressButton("estop", true); !errors.Is(err, controls.ErrGuardClosed) {
		t.Fatalf("guarded push button should reject press while closed: %v", err)
	}
	if err := deck.LiftGuard("estop", true); err != nil {
		t.Fatalf("LiftGuard failed: %v", err)
	}
	if err := deck.PressButton("estop", true); err != nil {
		t.Fatalf("PressButton failed: %v", err)
	}

	if err := deck.SetDetent("mode", 2); err != nil {
		t.Fatalf("SetDetent failed: %v", err)
	}
	if err := deck.SetDetent("mode", 5); !errors.Is(err, controls.ErrInvalidDetent) {
		t.Fatalf("expected ErrInvalidDetent for out-of-range detent, got %v", err)
	}

	// Analog clamping and non-finite rejection.
	if err := deck.SetAnalog("throttle", 1.75); err != nil {
		t.Fatalf("SetAnalog clamp failed: %v", err)
	}
	if err := deck.SetAnalog("throttle", math.NaN()); !errors.Is(err, controls.ErrNonFiniteValue) {
		t.Fatalf("expected ErrNonFiniteValue for NaN, got %v", err)
	}
	if err := deck.SetAxis2D("stick", -2.5, 0.4); err != nil {
		t.Fatalf("SetAxis2D failed: %v", err)
	}
	if err := deck.SetAxis2D("stick", 0, math.Inf(1)); !errors.Is(err, controls.ErrNonFiniteValue) {
		t.Fatalf("expected ErrNonFiniteValue for Inf, got %v", err)
	}

	sigs := deck.EncodeBusSignals()
	if sigs["ESTOP_CMD"] != 1.0 {
		t.Errorf("ESTOP_CMD = %v, want 1.0", sigs["ESTOP_CMD"])
	}
	if sigs["MODE_SEL"] != 2.0 {
		t.Errorf("MODE_SEL = %v, want 2.0", sigs["MODE_SEL"])
	}
	if sigs["THROTTLE_CMD"] != 1.0 {
		t.Errorf("THROTTLE_CMD = %v, want 1.0 (clamped)", sigs["THROTTLE_CMD"])
	}
	if sigs["STICK_X"] != -1.0 || sigs["STICK_Y"] != 0.4 {
		t.Errorf("STICK = (%v, %v), want (-1.0, 0.4)", sigs["STICK_X"], sigs["STICK_Y"])
	}
}

func TestControlDeck_PowerLossFailSafe(t *testing.T) {
	t.Parallel()

	deck := controls.DefaultJetCockpitDeck()
	if err := deck.SetToggle("master_batt", true); err != nil {
		t.Fatal(err)
	}
	if err := deck.SetToggle("avionics", true); err != nil {
		t.Fatal(err)
	}
	if err := deck.SetAnalog("throttle_l", 0.85); err != nil {
		t.Fatal(err)
	}
	if err := deck.SetAxis2D("stick", 0.6, -0.4); err != nil {
		t.Fatal(err)
	}

	// Individual widget power loss drops only that channel to fail-safe (0).
	if err := deck.SetWidgetPower("throttle_l", false); err != nil {
		t.Fatal(err)
	}
	sigs := deck.EncodeBusSignals()
	if sigs["THROTTLE_L"] != 0 {
		t.Errorf("unpowered THROTTLE_L = %v, want 0", sigs["THROTTLE_L"])
	}
	if sigs["BUS_AVIONICS"] != 1.0 {
		t.Errorf("powered BUS_AVIONICS = %v, want 1.0", sigs["BUS_AVIONICS"])
	}

	// Deck-wide bus power loss forces all non-AlwaysLive channels to fail-safe.
	deck.SetBusPower(false)
	sigs = deck.EncodeBusSignals()
	if sigs["BUS_MASTER_BATT"] != 1.0 {
		t.Errorf("AlwaysLive BUS_MASTER_BATT = %v, want 1.0", sigs["BUS_MASTER_BATT"])
	}
	if sigs["BUS_AVIONICS"] != 0 {
		t.Errorf("bus-unpowered BUS_AVIONICS = %v, want 0", sigs["BUS_AVIONICS"])
	}
	if sigs["STICK_ROLL"] != 0 || sigs["STICK_PITCH"] != 0 {
		t.Errorf("bus-unpowered stick = (%v, %v), want (0, 0)", sigs["STICK_ROLL"], sigs["STICK_PITCH"])
	}
}

func TestControlDeck_JetAndMarinePresets(t *testing.T) {
	t.Parallel()

	jet := controls.DefaultJetCockpitDeck()
	jetRequired := []string{
		"master_batt", "avionics", "fuel_pump_l", "fuel_pump_r", "hyd_pump",
		"eng_start_l", "eng_start_r", "canopy", "gear", "flaps",
		"throttle_l", "throttle_r", "stick", "rudder", "brake",
	}
	for _, id := range jetRequired {
		if _, ok := jet.Widget(id); !ok {
			t.Errorf("DefaultJetCockpitDeck missing widget %q", id)
		}
	}
	if err := jet.SetDetent("flaps", 1); err != nil {
		t.Fatalf("jet flaps detent 15deg failed: %v", err)
	}
	if err := jet.SetDetent("flaps", 2); err != nil {
		t.Fatalf("jet flaps detent 30deg failed: %v", err)
	}

	marine := controls.DefaultMarineHelmDeck()
	marineRequired := []string{
		"master_48v", "nav_bus", "fuel_pump", "bilge_pump", "ballast_trim",
		"eng_start", "bow_thruster", "helm_wheel", "throttle", "rudder_trim_tabs",
	}
	for _, id := range marineRequired {
		if _, ok := marine.Widget(id); !ok {
			t.Errorf("DefaultMarineHelmDeck missing widget %q", id)
		}
	}
	if err := marine.SetToggle("eng_start", true); !errors.Is(err, controls.ErrGuardClosed) {
		t.Fatalf("marine eng_start should be guarded: %v", err)
	}
	if err := marine.LiftGuard("eng_start", true); err != nil {
		t.Fatal(err)
	}
	if err := marine.SetToggle("eng_start", true); err != nil {
		t.Fatal(err)
	}
	if err := marine.SetAxis2D("rudder_trim_tabs", 0.5, -0.25); err != nil {
		t.Fatal(err)
	}
	marineSigs := marine.EncodeBusSignals()
	if marineSigs["MARINE_ENG_START"] != 1.0 || marineSigs["RUDDER_CMD"] != 0.5 || marineSigs["TRIM_TABS_CMD"] != -0.25 {
		t.Errorf("unexpected marine bus signals: %+v", marineSigs)
	}
}

func TestControlDeck_UpdateFeedbackAndConcurrency(t *testing.T) {
	t.Parallel()

	deck := controls.DefaultMarineHelmDeck()
	deck.UpdateFeedback(
		[]controls.Annunciator{
			{ID: "bilge_high", Label: "BILGE HIGH", Severity: controls.SeverityWarning, Lit: true, Text: "FLOOD"},
		},
		[]controls.GaugeReadout{
			{ID: "eng_rpm", Label: "Engine RPM", Unit: "RPM", Value: 2450, Min: 0, Max: 3600},
			{ID: "bad_gauge", Label: "Bad", Unit: "V", Value: math.NaN()},
		},
	)

	snap := deck.Snapshot()
	foundBilge := false
	for _, a := range snap.Annunciators {
		if a.ID == "bilge_high" && a.Lit && a.Severity == controls.SeverityWarning {
			foundBilge = true
		}
	}
	if !foundBilge {
		t.Errorf("expected updated bilge_high warning annunciator in snapshot")
	}
	for _, g := range snap.Gauges {
		if g.ID == "bad_gauge" {
			t.Errorf("non-finite gauge should have been rejected")
		}
	}

	// Concurrent read/write race check.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = deck.SetAnalog("helm_wheel", float64(j%10-5)/5.0)
				_ = deck.EncodeBusSignals()
				_ = deck.Snapshot()
				deck.SetBusPower(idx%2 == 0)
			}
		}(i)
	}
	wg.Wait()
}
